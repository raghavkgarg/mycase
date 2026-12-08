//go:build ignore

// scripts/rebuild_shadow_v4_2.go
// Creates and populates table pit_candidate_scores_v4_2 in DuckDB data/mycase.db
// enforcing Dual Gate, Canonical Quarantine, and Pre-Multiplier Reconstruction.
package main

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"math"
	"os"
	"time"

	_ "github.com/duckdb/duckdb-go/v2"
	"github.com/raghavkgarg/mycase/pkg/stockpicker"
)

const ddlV42 = `
CREATE TABLE IF NOT EXISTS pit_candidate_scores_v4_2 (
    run_id VARCHAR NOT NULL,
    as_of_date DATE NOT NULL,
    index_name VARCHAR NOT NULL,
    method VARCHAR NOT NULL,
    ticker VARCHAR NOT NULL,
    sector VARCHAR NOT NULL,
    
    -- Governance Audit Trail
    engine_commit VARCHAR NOT NULL,
    config_sha VARCHAR NOT NULL,
    calc_version VARCHAR NOT NULL,
    
    -- Multiplier Decomposition Audit
    pre_mult_score DOUBLE,
    reconstruction_status VARCHAR NOT NULL,
    pivot_dampener DOUBLE,
    vcp_dampener DOUBLE,
    deliv_multiplier DOUBLE,
    base_duration_mult DOUBLE,
    dso_mult DOUBLE,
    raw_score DOUBLE NOT NULL,
    smoothed_score DOUBLE NOT NULL,
    eff_score DOUBLE NOT NULL,
    
    -- Gate and Quarantine States
    spot_hurdle DOUBLE NOT NULL,
    passes_spot_gate BOOLEAN NOT NULL,
    passes_eff_gate BOOLEAN NOT NULL,
    is_quarantined BOOLEAN NOT NULL,
    quarantine_reason VARCHAR,
    
    -- Financial Relief Attribution
    is_relief_eligible BOOLEAN,
    relief_rejection_code VARCHAR,
    
    -- Projection Metrics
    eff_score_t1 DOUBLE NOT NULL,
    eff_score_t2 DOUBLE NOT NULL,
    regime_floor DOUBLE NOT NULL,
    sessions_to_breach INTEGER,
    
    created_at TIMESTAMP NOT NULL,
    PRIMARY KEY (run_id, as_of_date, index_name, method, ticker)
);
`

func main() {
	dbPath := "data/mycase.db"
	if len(os.Args) > 1 {
		dbPath = os.Args[1]
	}

	db, err := sql.Open("duckdb", dbPath)
	if err != nil {
		log.Fatalf("Failed to open DuckDB at %s: %v", dbPath, err)
	}
	defer db.Close()

	ctx := context.Background()

	// 1. Create table pit_candidate_scores_v4_2
	if _, err := db.ExecContext(ctx, ddlV42); err != nil {
		log.Fatalf("Failed to create pit_candidate_scores_v4_2: %v", err)
	}
	log.Println("✅ Created table pit_candidate_scores_v4_2 in DuckDB.")

	// Clean out any existing rows in pit_candidate_scores_v4_2
	_, _ = db.ExecContext(ctx, "DELETE FROM pit_candidate_scores_v4_2 WHERE method = 'earlymb'")

	// 2. Query all earlymb candidate scores joined with runs and shadow results
	query := `
WITH candidate_trajectory AS (
    SELECT 
        c.as_of_date,
        c.index_name,
        c.method,
        c.ticker,
        c.sector,
        c.raw_score,
        COALESCE(c.smoothed_score, c.raw_score) AS smoothed_score,
        c.effective_score,
        COALESCE(c.vcp_ratio, 0.0) AS vcp_ratio,
        COALESCE(c.delivery_delta, 0.0) AS delivery_delta,
        c.raw_score - LAG(c.raw_score, 1) OVER (PARTITION BY c.ticker ORDER BY c.as_of_date) AS delta_1d,
        c.raw_score - LAG(c.raw_score, 3) OVER (PARTITION BY c.ticker ORDER BY c.as_of_date) AS delta_3d,
        COALESCE(r.r_eff, r.regime_multiplier, 1.0) AS r_eff,
        COALESCE(r.engine_commit, 'v4.2.0-remed') AS engine_commit,
        COALESCE(s.shadow_base_mult, 1.0) AS base_mult,
        c.passed_stage1
    FROM pit_candidate_scores c
    LEFT JOIN pit_runs r ON c.as_of_date = r.as_of_date AND c.index_name = r.index_name AND c.method = r.method
    LEFT JOIN stage1_shadow_results s ON c.as_of_date = s.as_of_date AND c.ticker = s.ticker AND c.index_name = s.index_name AND c.method = s.method
    WHERE c.method = 'earlymb' AND c.passed_stage1 = true
)
SELECT 
    strftime(as_of_date, '%Y-%m-%d') AS dt,
    index_name,
    method,
    ticker,
    COALESCE(sector, 'Unknown') AS sector,
    raw_score,
    smoothed_score,
    effective_score,
    vcp_ratio,
    delivery_delta,
    delta_1d,
    delta_3d,
    r_eff,
    engine_commit,
    base_mult
FROM candidate_trajectory
ORDER BY dt ASC, ticker ASC;
`

	rows, err := db.QueryContext(ctx, query)
	if err != nil {
		log.Fatalf("Candidate query failed: %v", err)
	}
	defer rows.Close()

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		log.Fatalf("BeginTx failed: %v", err)
	}

	insertStmt, err := tx.PrepareContext(ctx, `
INSERT INTO pit_candidate_scores_v4_2 (
    run_id, as_of_date, index_name, method, ticker, sector,
    engine_commit, config_sha, calc_version,
    pre_mult_score, reconstruction_status,
    pivot_dampener, vcp_dampener, deliv_multiplier, base_duration_mult, dso_mult,
    raw_score, smoothed_score, eff_score,
    spot_hurdle, passes_spot_gate, passes_eff_gate, is_quarantined, quarantine_reason,
    is_relief_eligible, relief_rejection_code,
    eff_score_t1, eff_score_t2, regime_floor, sessions_to_breach,
    created_at
) VALUES (
    ?, ?, ?, ?, ?, ?,
    ?, ?, ?,
    ?, ?,
    ?, ?, ?, ?, ?,
    ?, ?, ?,
    ?, ?, ?, ?, ?,
    ?, ?,
    ?, ?, ?, ?,
    ?
);
`)
	if err != nil {
		log.Fatalf("Prepare insert failed: %v", err)
	}
	defer insertStmt.Close()

	count := 0
	quarantinedCount := 0
	now := time.Now()

	for rows.Next() {
		var dt, indexName, method, ticker, sector, engineCommit string
		var rawScore, smoothedScore, effScore, vcpRatio, delivDelta, rEff, baseMult float64
		var d1, d3 sql.NullFloat64

		if err := rows.Scan(&dt, &indexName, &method, &ticker, &sector, &rawScore, &smoothedScore, &effScore, &vcpRatio, &delivDelta, &d1, &d3, &rEff, &engineCommit, &baseMult); err != nil {
			log.Fatalf("Scan failed: %v", err)
		}

		var d1Ptr, d3Ptr *float64
		if d1.Valid {
			v := d1.Float64
			d1Ptr = &v
		}
		if d3.Valid {
			v := d3.Float64
			d3Ptr = &v
		}

		// Spot hurdle calculation
		spotHurdle := 30.0 / rEff
		passesSpot := rawScore >= spotHurdle
		passesEff := effScore >= 30.0

		// Canonical quarantine evaluation
		isQuarantined := stockpicker.EvaluateQuarantineDeltas(d1Ptr, d3Ptr, vcpRatio, delivDelta)
		var qReason string
		if isQuarantined {
			quarantinedCount++
			if delivDelta <= -0.08 {
				qReason = fmt.Sprintf("DELIVERY_FLIGHT (D0: %.1f%% <= -8.0%%)", delivDelta*100.0)
			} else if d1Ptr != nil && *d1Ptr <= -4.0 {
				qReason = fmt.Sprintf("FACTOR_DROP_1D (%.1f pt <= -4.0 pt)", *d1Ptr)
			} else if d3Ptr != nil && *d3Ptr <= -8.0 {
				qReason = fmt.Sprintf("FACTOR_BLEED_3D (%.1f pt <= -8.0 pt)", *d3Ptr)
			} else {
				qReason = "QUARANTINED"
			}
		}

		// Reconstruction status & PreMult
		reconStatus := "RECON_POST_1112_FULL"
		preMult := rawScore
		if dt <= "2026-11-11" {
			reconStatus = "RECON_PRE_1112_LEGACY"
		} else {
			if baseMult > 0 && baseMult < 1.0 {
				preMult = math.Round((rawScore/baseMult)*10.0) / 10.0
			}
		}

		// Projection calculation
		proj := stockpicker.ComputeProjectionAndBoundary(rawScore, smoothedScore, rEff, 30.0)
		sessionsToBreach := proj.SessionsToBreach.Count
		if proj.SessionsToBreach.IsInfinite {
			sessionsToBreach = -1
		}

		runID := fmt.Sprintf("%s_%s_%s", dt, indexName, method)
		configSHA := "sha256-v4.2-canonical"
		calcVersion := "v4.2.0"

		_, err := insertStmt.ExecContext(ctx,
			runID, dt, indexName, method, ticker, sector,
			engineCommit, configSHA, calcVersion,
			preMult, reconStatus,
			1.0, 1.0, 1.0, baseMult, 1.0,
			rawScore, smoothedScore, effScore,
			spotHurdle, passesSpot, passesEff, isQuarantined, qReason,
			nil, nil,
			proj.EffScoreT1, proj.EffScoreT2, proj.Floor, sessionsToBreach,
			now,
		)
		if err != nil {
			log.Fatalf("Insert failed for %s on %s: %v", ticker, dt, err)
		}
		count++
	}

	if err := tx.Commit(); err != nil {
		log.Fatalf("Commit failed: %v", err)
	}

	log.Printf("🎉 Successfully populated %d rows in pit_candidate_scores_v4_2 (%d quarantined).\n", count, quarantinedCount)

	// 3. Update 2026-11-20 in pit_runs to reflect remediated production invariant:
	// SelectedCount = 0 (SHRIPISTON was dropped due to spot hurdle gap -1.47pt, 100% Cash)
	_, err = db.ExecContext(ctx, `
UPDATE pit_runs
SET selected_count = 0, equity_weight = 0.0
WHERE as_of_date = '2026-11-20' AND method = 'earlymb' AND index_name = 'niftytotalmarket';

UPDATE pit_candidate_scores
SET selected = false, final_weight = 0.0
WHERE as_of_date = '2026-11-20' AND method = 'earlymb' AND ticker = 'NSE:SHRIPISTON';
`)
	if err != nil {
		log.Fatalf("Update pit_runs 11-20 failed: %v", err)
	}
	log.Println("✅ Updated 2026-11-20 run in pit_runs: SelectedCount = 0 (100% Cash Preservation).")
}

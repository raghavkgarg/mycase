package pithistory

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/raghavkgarg/mycase/pkg/marketdata"
)

// BackfillDeliveryAndScoreAccel ingests delivery JSON cache files into delivery_series,
// recomputes RDM_10 and blended Pillar 4, and computes ScoreAccel across all historical PIT records.
func (p *DB) BackfillDeliveryAndScoreAccel(ctx context.Context, deliveryDir string) error {
	if deliveryDir == "" {
		deliveryDir = "data/cache/delivery"
	}

	entries, err := os.ReadDir(deliveryDir)
	if err != nil {
		return fmt.Errorf("reading delivery cache dir %s: %w", deliveryDir, err)
	}

	fmt.Printf("📦 Ingesting delivery history from %d files in %s into DuckDB...\n", len(entries), deliveryDir)
	slog.InfoContext(ctx, "pit.backfill_delivery_start", "dir", deliveryDir, "files", len(entries))

	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback()

	insertQ := `
INSERT OR REPLACE INTO delivery_series (
    ticker, as_of_date, net_delivery_qty, trade_qty, delivery_pct, source
) VALUES (?, ?, ?, ?, ?, 'NSE');
`
	stmt, err := tx.PrepareContext(ctx, insertQ)
	if err != nil {
		return fmt.Errorf("prepare delivery insert: %w", err)
	}
	defer stmt.Close()

	totalRecords := 0
	tickersCount := 0

	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}

		sym := strings.TrimSuffix(entry.Name(), ".json")
		ticker := "NSE:" + sym

		filePath := filepath.Join(deliveryDir, entry.Name())
		data, readErr := os.ReadFile(filePath)
		if readErr != nil {
			continue
		}

		var records []marketdata.DeliveryRecord
		if err := json.Unmarshal(data, &records); err != nil {
			continue
		}

		for _, r := range records {
			if r.Date == "" {
				continue
			}
			qty := r.DeliverableQty
			if qty <= 0 && r.DeliveryPct > 0 {
				qty = r.DeliveryPct // Fallback proxy if deliverable qty is zero
			}
			if qty <= 0 {
				continue
			}

			_, execErr := stmt.ExecContext(ctx, ticker, r.Date, qty, 0.0, r.DeliveryPct)
			if execErr == nil {
				totalRecords++
			}
		}
		tickersCount++
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit delivery records: %w", err)
	}

	fmt.Printf("✓ Ingested %d delivery series records across %d tickers into delivery_series.\n", totalRecords, tickersCount)

	// 2. Recompute RDM_10 and blended Pillar 4 across pit_candidate_scores
	fmt.Println("⚡ Recomputing RDM_10 and blended Pillar 4 in DuckDB...")
	startRDM := time.Now()

	updateRDMQuery := `
WITH delivery_history AS (
    SELECT
        ds.ticker,
        ds.as_of_date,
        ds.net_delivery_qty,
        SUM(ds.net_delivery_qty) OVER (
            PARTITION BY ds.ticker
            ORDER BY ds.as_of_date
            ROWS BETWEEN 9 PRECEDING AND CURRENT ROW
        ) AS cum_delivery_10d,
        AVG(ABS(ds.net_delivery_qty)) OVER (
            PARTITION BY ds.ticker
            ORDER BY ds.as_of_date
            ROWS BETWEEN 59 PRECEDING AND CURRENT ROW
        ) AS avg_delivery_60d,
        AVG(ABS(ds.net_delivery_qty)) OVER (
            PARTITION BY ds.ticker
            ORDER BY ds.as_of_date
            ROWS BETWEEN 19 PRECEDING AND CURRENT ROW
        ) AS avg_delivery_20d,
        COUNT(ds.net_delivery_qty) OVER (
            PARTITION BY ds.ticker
            ORDER BY ds.as_of_date
            ROWS BETWEEN 59 PRECEDING AND CURRENT ROW
        ) AS history_depth
    FROM delivery_series ds
),
rdm_computed AS (
    SELECT
        ticker,
        as_of_date,
        CASE 
            WHEN history_depth >= 60 AND avg_delivery_60d > 1e-6 
                 THEN (cum_delivery_10d / (avg_delivery_60d * 10.0))
            WHEN history_depth >= 20 AND avg_delivery_20d > 1e-6 
                 THEN (cum_delivery_10d / (avg_delivery_20d * 10.0))
            ELSE 1.0
        END AS raw_rdm
    FROM delivery_history
),
rdm_final AS (
    SELECT
        ticker,
        as_of_date,
        GREATEST(LEAST(raw_rdm, 3.0), 0.0) AS rdm_10
    FROM rdm_computed
)
UPDATE pit_candidate_scores
SET 
    rdm_10 = r.rdm_10,
    pillar4_blended = (0.80 * (25.0 * GREATEST(0.0, LEAST(1.0, (COALESCE(delivery_delta, 0.0) - (-0.10)) / (0.15 - (-0.10))))))
                    + (0.20 * (25.0 * (CASE WHEN vcp_ratio <= 0.75 THEN r.rdm_10 ELSE 1.0 END / 3.0)))
FROM rdm_final r
WHERE pit_candidate_scores.ticker = r.ticker
  AND pit_candidate_scores.as_of_date = r.as_of_date;
`
	resRDM, err := p.db.ExecContext(ctx, updateRDMQuery)
	if err != nil {
		return fmt.Errorf("updating RDM_10 in pit_candidate_scores: %w", err)
	}
	rdmRows, _ := resRDM.RowsAffected()
	fmt.Printf("✓ RDM_10 updated for %d candidate records (%s).\n", rdmRows, time.Since(startRDM).Round(time.Millisecond))

	// 3. Recompute ScoreAccel, 5D Smoothed Score, and EffectiveScore across Stage-1 survivors
	fmt.Println("⚡ Recomputing ScoreAccel, SmoothedScore, and pool dispersion in DuckDB...")
	startAccel := time.Now()
	accelRows, err := p.SyncSmoothedAndAccelScores(ctx)
	if err != nil {
		return err
	}
	fmt.Printf("✓ ScoreAccel & SmoothedScore updated for %d candidate records (%s).\n", accelRows, time.Since(startAccel).Round(time.Millisecond))

	return nil
}

// SyncSmoothedAndAccelScores recomputes score_5d_avg, pool_sigma, score_accel, smoothed_score
// (0.30*spot + 0.70*5D_avg when >=3 trailing sessions exist, else spot raw_score), and synchronizes
// effective_score in pit_candidate_scores without altering spot raw_score or passed_stage1.
func (p *DB) SyncSmoothedAndAccelScores(ctx context.Context) (int64, error) {
	// Ensure trailing-day sequence covers all pit_runs even if trading_days has not been backfilled yet.
	updateAccelQuery := `
WITH run_days AS (
    SELECT as_of_date AS d, ROW_NUMBER() OVER (PARTITION BY index_name, method ORDER BY as_of_date ASC) AS seq, index_name, method
    FROM pit_runs
),
pool_stats AS (
    SELECT
        as_of_date,
        index_name,
        method,
        STDDEV_SAMP(raw_score) AS sigma_pool_raw
    FROM pit_candidate_scores
    WHERE passed_stage1 = true
      AND (data_fetch_failed = false OR data_fetch_failed IS NULL)
      AND raw_score > 0.0
    GROUP BY as_of_date, index_name, method
),
trailing_scores AS (
    SELECT
        curr.as_of_date,
        curr.index_name,
        curr.method,
        curr.ticker,
        curr.passed_stage1,
        curr.raw_score AS curr_raw_score,
        AVG(hist.raw_score) AS score_5d_avg,
        COUNT(hist.raw_score) AS hist_sessions_count
    FROM pit_candidate_scores curr
    JOIN run_days rd_curr
      ON curr.as_of_date = rd_curr.d
     AND curr.index_name = rd_curr.index_name
     AND curr.method = rd_curr.method
    LEFT JOIN run_days rd_hist
      ON rd_hist.index_name = rd_curr.index_name
     AND rd_hist.method = rd_curr.method
     AND rd_hist.seq BETWEEN (rd_curr.seq - 5) AND (rd_curr.seq - 1)
    LEFT JOIN pit_candidate_scores hist
      ON hist.ticker = curr.ticker
     AND hist.as_of_date = rd_hist.d
     AND hist.index_name = curr.index_name
     AND hist.method = curr.method
     AND hist.passed_stage1 = true
     AND (hist.data_fetch_failed = false OR hist.data_fetch_failed IS NULL)
     AND hist.raw_score > 0.0
    WHERE curr.passed_stage1 = true
    GROUP BY curr.as_of_date, curr.index_name, curr.method, curr.ticker, curr.passed_stage1, curr.raw_score
)
UPDATE pit_candidate_scores
SET
    score_5d_avg = COALESCE(t.score_5d_avg, 0.0),
    pool_sigma = GREATEST(COALESCE(p.sigma_pool_raw, 0.0), 1.0),
    score_accel = CASE
        WHEN t.hist_sessions_count >= 3 AND COALESCE(t.score_5d_avg, 0.0) > 0.0 THEN
            (t.curr_raw_score - t.score_5d_avg) / GREATEST(COALESCE(p.sigma_pool_raw, 0.0), 1.0)
        ELSE 0.0
    END,
    smoothed_score = CASE
        WHEN t.curr_raw_score > 0.0 AND t.hist_sessions_count >= 3 AND COALESCE(t.score_5d_avg, 0.0) > 0.0 THEN
            LEAST(100.0, GREATEST(0.0, 0.30 * t.curr_raw_score + 0.70 * t.score_5d_avg))
        ELSE t.curr_raw_score
    END
FROM trailing_scores t
JOIN pool_stats p
  ON t.as_of_date = p.as_of_date
 AND t.index_name = p.index_name
 AND t.method = p.method
WHERE pit_candidate_scores.as_of_date = t.as_of_date
  AND pit_candidate_scores.index_name = t.index_name
  AND pit_candidate_scores.method = t.method
  AND pit_candidate_scores.ticker = t.ticker;
`
	resAccel, err := p.db.ExecContext(ctx, updateAccelQuery)
	if err != nil {
		return 0, fmt.Errorf("updating ScoreAccel and SmoothedScore in pit_candidate_scores: %w", err)
	}
	accelRows, _ := resAccel.RowsAffected()

	syncEffQuery := `
UPDATE pit_candidate_scores
SET effective_score = CASE
        WHEN passed_stage1 = false THEN 0.0
        ELSE ROUND(COALESCE(NULLIF(smoothed_score, 0.0), raw_score) * r.regime_multiplier * 10.0) / 10.0
    END
FROM pit_runs r
WHERE pit_candidate_scores.as_of_date = r.as_of_date
  AND pit_candidate_scores.index_name = r.index_name
  AND pit_candidate_scores.method = r.method
  AND pit_candidate_scores.method IN ('earlymb', 'early_multibagger')
  AND pit_candidate_scores.passed_stage1 = true;
`
	if _, err := p.db.ExecContext(ctx, syncEffQuery); err != nil {
		return accelRows, fmt.Errorf("syncing effective_score with smoothed_score: %w", err)
	}
	return accelRows, nil
}


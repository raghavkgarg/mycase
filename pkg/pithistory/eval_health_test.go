package pithistory

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"
)

func TestRenderDataHealthReport_Synthetic(t *testing.T) {
	rep := &DataHealthReport{
		AsOfDate:              "2026-08-26",
		IndexName:             "niftytotalmarket",
		Method:                "earlymb",
		TotalCandidates:       50,
		PricesMaxDate:         "2026-08-26",
		PricesStaleCount:      0,
		DeliveryMaxDate:       "2026-08-26",
		DeliveryStaleCount:    2,
		DroppedHoldingsCount:  1,
		DroppedHoldingTickers: []string{"NSE:DROPPED_STOCK"},
		HealthStatus:          "WARNING",
	}

	latestRun := &RunSummaryRow{AsOfDate: "2026-08-26"}
	prevRun := &RunSummaryRow{AsOfDate: "2026-08-25"}

	var buf bytes.Buffer
	RenderDataHealthReport(&buf, rep, latestRun, prevRun, "niftytotalmarket", 100, 200)
	out := buf.String()

	if !strings.Contains(out, "DATA INTEGRITY & FRESHNESS SENTRY") {
		t.Errorf("expected health header, got:\n%s", out)
	}
	if !strings.Contains(out, "NSE:DROPPED_STOCK was previously selected, but was silently dropped") {
		t.Errorf("expected dropped stock alert, got:\n%s", out)
	}
}

func TestAuditDataHealth_Database(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "test_health.db")

	db, err := Open(dbPath)
	if err != nil {
		t.Fatalf("failed to open test db: %v", err)
	}
	defer db.Close()

	// Seed prices and fundamentals
	_, err = db.db.ExecContext(ctx, `
CREATE TABLE IF NOT EXISTS prices (
    date DATE,
    ticker VARCHAR,
    close DOUBLE,
    volume BIGINT
);
CREATE TABLE IF NOT EXISTS fundamentals (
    ticker VARCHAR,
    raw_json VARCHAR
);
INSERT INTO prices (date, ticker, close, volume)
VALUES ('2026-08-26', 'HEALTHY1', 100.0, 1000);

INSERT INTO fundamentals (ticker, raw_json)
VALUES ('HEALTHY1', '{"DeliveryDate":"2026-08-26"}');
`)
	if err != nil {
		t.Fatalf("seeding prices/fundamentals: %v", err)
	}

	// Seed candidate
	_, err = db.db.ExecContext(ctx, `
INSERT INTO pit_candidate_scores 
    (as_of_date, index_name, method, ticker, sector, passed_stage1, raw_score, effective_score, 
     composite_rs, vcp_ratio, rvol_z_score, decayed_pp, delivery_delta, selected, final_weight, rejection_reason, data_fetch_failed)
VALUES 
    ('2026-08-26', 'niftytotalmarket', 'earlymb', 'HEALTHY1', 'Tech', true, 45.0, 45.0, 0.25, 0.45, 1.2, 1.0, 0.10, true, 0.2, '', false),
    ('2026-08-26', 'niftytotalmarket', 'earlymb', 'NSE:BIRET', 'Real Estate', false, 0.0, 0.0, 0.0, 0.0, 0.0, 0.0, 0.0, false, 0.0, '', false),
    ('2026-08-26', 'niftytotalmarket', 'earlymb', 'NSE:BAGMANE', 'Real Estate', false, 0.0, 0.0, 0.0, 0.0, 0.0, 0.0, 0.0, false, 0.0, 'DATA_FETCH_FAILED: historical price bars unavailable', true),
    ('2026-08-26', 'niftytotalmarket', 'earlymb', 'CASH_RESERVE', 'Cash', false, 0.0, 0.0, 0.0, 0.0, 0.0, 0.0, 0.0, false, 0.0, 'DATA_FETCH_FAILED: historical price bars unavailable', false);
`)
	if err != nil {
		t.Fatalf("seeding candidates: %v", err)
	}

	rep, err := db.AuditDataHealth(ctx, "2026-08-26", "", "niftytotalmarket", "earlymb")
	if err != nil {
		t.Fatalf("AuditDataHealth failed: %v", err)
	}

	if rep.TotalCandidates != 4 {
		t.Errorf("expected 4 candidates, got %d", rep.TotalCandidates)
	}
	// NSE:BIRET and NSE:BAGMANE are exempt REITs, so stale and missing counts should be 0.
	if rep.PricesStaleCount != 0 {
		t.Errorf("expected 0 stale prices (REIT exempt), got %d", rep.PricesStaleCount)
	}
	if rep.DeliveryStaleCount != 0 {
		t.Errorf("expected 0 stale delivery (REIT exempt), got %d", rep.DeliveryStaleCount)
	}
	if rep.MissingDataCount != 0 {
		t.Errorf("expected 0 missing data (REIT exempt), got %d", rep.MissingDataCount)
	}
	if rep.PriceSpikeCount != 0 {
		t.Errorf("expected 0 price spikes in healthy seed, got %d", rep.PriceSpikeCount)
	}
}

func TestAuditDataHealth_PriceSpikeAlert(t *testing.T) {
	ctx := context.Background()
	db, err := Open(filepath.Join(t.TempDir(), "test_spike_health.db"))
	if err != nil {
		t.Fatalf("failed to open test db: %v", err)
	}
	defer db.Close()

	_, err = db.db.ExecContext(ctx, `
CREATE TABLE IF NOT EXISTS prices (
    date DATE,
    ticker VARCHAR,
    close DOUBLE,
    volume BIGINT
);
CREATE TABLE IF NOT EXISTS fundamentals (
    ticker VARCHAR,
    raw_json VARCHAR
);
INSERT INTO prices (date, ticker, close, volume) VALUES
    ('2026-08-24', 'NSE:SPIKER', 100.0, 10000),
    ('2026-08-25', 'NSE:SPIKER', 500.0, 0),
    ('2026-08-26', 'NSE:SPIKER', 100.0, 12000);
INSERT INTO fundamentals (ticker, raw_json) VALUES ('NSE:SPIKER', '{"DeliveryDate":"2026-08-26"}');
INSERT INTO pit_candidate_scores
    (as_of_date, index_name, method, ticker, sector, passed_stage1, raw_score, effective_score,
     composite_rs, vcp_ratio, rvol_z_score, decayed_pp, delivery_delta, selected, final_weight)
VALUES
    ('2026-08-26', 'niftytotalmarket', 'earlymb', 'NSE:SPIKER', 'Industrials', true, 30.0, 30.0, 0.2, 0.5, 1.0, 0.0, 0.05, false, 0.0);
`)
	if err != nil {
		t.Fatalf("seed db: %v", err)
	}

	rep, err := db.AuditDataHealth(ctx, "2026-08-26", "", "niftytotalmarket", "earlymb")
	if err != nil {
		t.Fatalf("AuditDataHealth: %v", err)
	}
	if rep.PriceSpikeCount != 2 {
		t.Errorf("expected 2 |1D return|>40%% spikes (+400%% and -80%%), got %d (%v)", rep.PriceSpikeCount, rep.PriceSpikeAlerts)
	}
	if rep.HealthStatus != "DEGRADED" {
		t.Errorf("expected HealthStatus=DEGRADED when spikes present, got %s", rep.HealthStatus)
	}

	var buf bytes.Buffer
	RenderDataHealthReport(&buf, rep, &RunSummaryRow{AsOfDate: "2026-08-26"}, nil, "niftytotalmarket", 0, 0)
	if !strings.Contains(buf.String(), "|1D return| > 40%") {
		t.Errorf("expected price spike alert in rendered report, got:\n%s", buf.String())
	}

	// Recording both dates in price_spike_exceptions clears alerts and restores OPTIMAL health.
	_, err = db.db.ExecContext(ctx, `
		INSERT INTO price_spike_exceptions (ticker, date, kind, note) VALUES
			('NSE:SPIKER', DATE '2026-08-25', 'DEMERGER', 'test exception 1'),
			('NSE:SPIKER', DATE '2026-08-26', 'DEMERGER', 'test exception 2')
	`)
	if err != nil {
		t.Fatalf("insert exceptions: %v", err)
	}
	rep2, err := db.AuditDataHealth(ctx, "2026-08-26", "", "niftytotalmarket", "earlymb")
	if err != nil {
		t.Fatalf("AuditDataHealth post-exception: %v", err)
	}
	if rep2.PriceSpikeCount != 0 || rep2.PriceSpikeExceptionCount != 2 {
		t.Errorf("expected 0 unverified spikes and 2 exceptions, got spikes=%d exceptions=%d", rep2.PriceSpikeCount, rep2.PriceSpikeExceptionCount)
	}
	if rep2.HealthStatus != "OPTIMAL" {
		t.Errorf("expected HealthStatus=OPTIMAL after exempting spikes, got %s", rep2.HealthStatus)
	}
}

func TestAuditDataHealth_ManualInterventions(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "test_manual.db")

	db, err := Open(dbPath)
	if err != nil {
		t.Fatalf("failed to open test db: %v", err)
	}
	defer db.Close()

	_, err = db.db.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS prices (date DATE, ticker VARCHAR, close DOUBLE, volume BIGINT);
		CREATE TABLE IF NOT EXISTS fundamentals (ticker VARCHAR, raw_json VARCHAR);
		INSERT INTO prices VALUES ('2026-11-09', 'NSE:CUPID', 100.0, 50000);
		INSERT INTO fundamentals VALUES ('NSE:CUPID', '{"DeliveryDate":"2026-11-09"}');
		INSERT INTO pit_candidate_scores
			(as_of_date, index_name, method, ticker, sector, passed_stage1, raw_score, effective_score,
			 composite_rs, vcp_ratio, rvol_z_score, decayed_pp, delivery_delta, selected, final_weight)
		VALUES
			('2026-11-09', 'niftytotalmarket', 'earlymb', 'NSE:CUPID', 'Healthcare', true, 69.0, 40.0, 1.9, 0.64, 1.1, 1.0, 0.116, true, 0.2);
		INSERT INTO manual_interventions (id, scope, severity, summary, action_hint, status) VALUES
			('chk-nse', 'NSE', 'WARN', 'Verify NSE demerger ratio', 'mycase db audit-prices', 'OPEN'),
			('chk-us',  'US',  'WARN', 'US anomaly ignored for NSE', '', 'OPEN');
	`)
	if err != nil {
		t.Fatalf("seed manual interventions db: %v", err)
	}

	rep, err := db.AuditDataHealth(ctx, "2026-11-09", "", "niftytotalmarket", "earlymb")
	if err != nil {
		t.Fatalf("AuditDataHealth: %v", err)
	}
	if len(rep.PendingManualActions) != 1 || !strings.Contains(rep.PendingManualActions[0], "chk-nse") {
		t.Fatalf("expected only NSE manual intervention, got %v", rep.PendingManualActions)
	}

	var buf bytes.Buffer
	RenderDataHealthReport(&buf, rep, &RunSummaryRow{AsOfDate: "2026-11-09"}, nil, "niftytotalmarket", 0, 0)
	if !strings.Contains(buf.String(), "chk-nse") || !strings.Contains(buf.String(), "mycase db checks --resolve chk-nse") {
		t.Errorf("expected manual intervention details in Section 6 output, got:\n%s", buf.String())
	}

	// Mark resolved -> cleared from PendingManualActions.
	if _, err := db.db.ExecContext(ctx, `UPDATE manual_interventions SET status = 'RESOLVED', resolved_at = CURRENT_TIMESTAMP WHERE id = 'chk-nse'`); err != nil {
		t.Fatalf("resolve chk-nse: %v", err)
	}
	repResolved, err := db.AuditDataHealth(ctx, "2026-11-09", "", "niftytotalmarket", "earlymb")
	if err != nil {
		t.Fatalf("AuditDataHealth after resolve: %v", err)
	}
	if len(repResolved.PendingManualActions) != 0 {
		t.Errorf("expected 0 pending manual actions after resolve, got %v", repResolved.PendingManualActions)
	}
}

func TestRenderDataHealthSectionD1_SpikeMismatchRegression(t *testing.T) {
	rep := &DataHealthReport{
		TotalCandidates:          100,
		PriceSpikeCount:          10,
		PriceSpikeExceptionCount: 3,
		HealthStatus:             "DEGRADED",
	}
	latestRun := &RunSummaryRow{AsOfDate: "2026-11-30"}
	var buf bytes.Buffer
	RenderDataHealthSectionD1(&buf, rep, latestRun, nil, "niftytotalmarket", 0, 0)
	out := buf.String()
	if strings.Contains(out, "0 unverified bars") {
		t.Errorf("D1 must not report 0 unverified bars when PriceSpikeCount=10; got:\n%s", out)
	}
	if !strings.Contains(out, "10 unverified bar(s)") || !strings.Contains(out, "3 verified exceptions") {
		t.Errorf("expected both 10 unverified and 3 verified exceptions in D1 output, got:\n%s", out)
	}
}

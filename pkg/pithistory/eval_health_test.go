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
     composite_rs, vcp_ratio, rvol_z_score, decayed_pp, delivery_delta, selected, final_weight)
VALUES 
    ('2026-08-26', 'niftytotalmarket', 'earlymb', 'HEALTHY1', 'Tech', true, 45.0, 45.0, 0.25, 0.45, 1.2, 1.0, 0.10, true, 0.2),
    ('2026-08-26', 'niftytotalmarket', 'earlymb', 'NSE:BIRET', 'Real Estate', false, 0.0, 0.0, 0.0, 0.0, 0.0, 0.0, 0.0, false, 0.0);
`)
	if err != nil {
		t.Fatalf("seeding candidates: %v", err)
	}

	rep, err := db.AuditDataHealth(ctx, "2026-08-26", "", "niftytotalmarket", "earlymb")
	if err != nil {
		t.Fatalf("AuditDataHealth failed: %v", err)
	}

	if rep.TotalCandidates != 2 {
		t.Errorf("expected 2 candidates, got %d", rep.TotalCandidates)
	}
	// NSE:BIRET has no price or delivery, but is an exempt REIT, so stale counts should be 0.
	if rep.PricesStaleCount != 0 {
		t.Errorf("expected 0 stale prices (REIT exempt), got %d", rep.PricesStaleCount)
	}
	if rep.DeliveryStaleCount != 0 {
		t.Errorf("expected 0 stale delivery (REIT exempt), got %d", rep.DeliveryStaleCount)
	}
}

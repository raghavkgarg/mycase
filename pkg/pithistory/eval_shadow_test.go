package pithistory

import (
	"context"
	"path/filepath"
	"testing"
)

func TestPrintShadowDivergence_Database(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "test_shadow.db")

	db, err := Open(dbPath)
	if err != nil {
		t.Fatalf("failed to open test db: %v", err)
	}
	defer db.Close()

	// 1. Seed pit_runs
	_, err = db.db.ExecContext(ctx, `
INSERT INTO pit_runs (as_of_date, index_name, method, regime_multiplier, total_constituents, stage1_survivors, selected_count, r_eff)
VALUES ('2026-08-26', 'niftytotalmarket', 'earlymb', 0.60, 10, 5, 2, 0.60);
`)
	if err != nil {
		t.Fatalf("seeding pit_runs: %v", err)
	}

	// 2. Seed stage1_shadow_results
	_, err = db.db.ExecContext(ctx, `
INSERT INTO stage1_shadow_results (
    as_of_date, index_name, method, ticker, sector,
    divergence_type, shadow_relief_channel, delivery_delta, composite_rs,
    vcp_ratio, shadow_base_mult, legacy_rejection_cause
) VALUES (
    '2026-08-26', 'niftytotalmarket', 'earlymb', 'RESCUED_TICKER', 'Tech',
    'RESCUED', 'ROCE_RELIEF', 0.12, 0.25, 0.45, 1.25, 'Low Capital Efficiency (ROCE < 12.0%)'
);
`)
	if err != nil {
		t.Fatalf("seeding stage1_shadow_results: %v", err)
	}

	err = db.PrintShadowDivergence(ctx, "2026-08-26", "niftytotalmarket", "earlymb")
	if err != nil {
		t.Fatalf("PrintShadowDivergence returned error: %v", err)
	}
}

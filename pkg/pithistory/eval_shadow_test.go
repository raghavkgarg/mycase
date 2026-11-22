package pithistory

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func captureStdout(t *testing.T, fn func() error) string {
	t.Helper()
	orig := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	os.Stdout = w
	fnErr := fn()
	_ = w.Close()
	os.Stdout = orig
	var buf bytes.Buffer
	_, _ = io.Copy(&buf, r)
	_ = r.Close()
	if fnErr != nil {
		t.Fatalf("captured fn error: %v", fnErr)
	}
	return buf.String()
}

func TestPrintShadowDivergence_Database(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "test_shadow.db")

	db, err := Open(dbPath)
	if err != nil {
		t.Fatalf("failed to open test db: %v", err)
	}
	defer db.Close()

	// 1. Seed pit_runs (R_eff = 0.60 >= 0.50 -> LIVE RELIEF ACTIVE) and R_eff = 0.35 < 0.50 -> SHADOW MODE ACTIVE
	_, err = db.db.ExecContext(ctx, `
INSERT INTO pit_runs (as_of_date, index_name, method, regime_multiplier, total_constituents, stage1_survivors, selected_count, r_eff)
VALUES
    ('2026-08-26', 'niftytotalmarket', 'earlymb', 0.60, 10, 5, 2, 0.60),
    ('2026-08-25', 'niftytotalmarket', 'earlymb', 0.35, 10, 5, 0, 0.35);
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
) VALUES
    ('2026-08-26', 'niftytotalmarket', 'earlymb', 'RESCUED_TICKER', 'Tech',
     'RESCUED', 'ROCE_RELIEF', 0.12, 0.25, 0.45, 1.25, 'Low Capital Efficiency (ROCE < 12.0%)'),
    ('2026-08-25', 'niftytotalmarket', 'earlymb', 'RESCUED_TICKER', 'Tech',
     'RESCUED', 'ROCE_RELIEF', 0.12, 0.25, 0.45, 1.25, 'Low Capital Efficiency (ROCE < 12.0%)');
`)
	if err != nil {
		t.Fatalf("seeding stage1_shadow_results: %v", err)
	}

	liveOut := captureStdout(t, func() error {
		return db.PrintShadowDivergence(ctx, "2026-08-26", "niftytotalmarket", "earlymb")
	})
	if !strings.Contains(liveOut, "LIVE RELIEF ACTIVE [R_eff = 0.60 >= 0.50]:") {
		t.Fatalf("expected LIVE RELIEF ACTIVE header, got:\n%s", liveOut)
	}
	if !strings.Contains(liveOut, "Operational Mode         : LIVE RELIEF ACTIVE") {
		t.Errorf("expected Operational Mode footer to reflect LIVE RELIEF ACTIVE when R_eff >= 0.50, got:\n%s", liveOut)
	}

	shadowOut := captureStdout(t, func() error {
		return db.PrintShadowDivergence(ctx, "2026-08-25", "niftytotalmarket", "earlymb")
	})
	if !strings.Contains(shadowOut, "SHADOW MODE ACTIVE [R_eff = 0.35 < 0.50") {
		t.Fatalf("expected SHADOW MODE ACTIVE header, got:\n%s", shadowOut)
	}
	if !strings.Contains(shadowOut, "Operational Mode         : SHADOW MODE ACTIVE") {
		t.Errorf("expected Operational Mode footer to reflect SHADOW MODE ACTIVE when R_eff < 0.50, got:\n%s", shadowOut)
	}
}

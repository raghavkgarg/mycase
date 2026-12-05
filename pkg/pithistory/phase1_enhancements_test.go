package pithistory

import (
	"context"
	"fmt"
	"math"
	"path/filepath"
	"strings"
	"testing"
)

func TestENH11_EvaluateRegimeFreeze(t *testing.T) {
	// 1. Floor saturation (0.20) exempt
	got := EvaluateRegimeFreeze(
		&RunSummaryRow{REff: 0.20, RRaw: 0.05, Stage1Survivors: 40},
		&RunSummaryRow{REff: 0.20, RRaw: 0.05, Stage1Survivors: 40},
	)
	if !strings.Contains(got, "SATURATED (0.20 floor") {
		t.Fatalf("expected 0.20 floor saturation, got %q", got)
	}

	// 2. Cap saturation (1.00) exempt
	got = EvaluateRegimeFreeze(
		&RunSummaryRow{REff: 1.00, RRaw: 1.00, Stage1Survivors: 132},
		&RunSummaryRow{REff: 1.00, RRaw: 1.00, Stage1Survivors: 132},
	)
	if !strings.Contains(got, "SATURATED (1.00 cap") {
		t.Fatalf("expected 1.00 cap saturation, got %q", got)
	}

	// 3. Slew-limit hold (R_eff identical, underlying components moved)
	got = EvaluateRegimeFreeze(
		&RunSummaryRow{REff: 0.72, RRaw: 0.88, Stage1Survivors: 110},
		&RunSummaryRow{REff: 0.72, RRaw: 0.80, Stage1Survivors: 105},
	)
	if !strings.Contains(got, "SLEW_HOLD") {
		t.Fatalf("expected SLEW_HOLD, got %q", got)
	}

	// 4. Stale freeze (R_eff & underlying components identical)
	got = EvaluateRegimeFreeze(
		&RunSummaryRow{REff: 0.72, RRaw: 0.80, Stage1Survivors: 105, BenchLastBar: "2026-12-01", BreadthLastBar: "2026-12-01"},
		&RunSummaryRow{REff: 0.72, RRaw: 0.80, Stage1Survivors: 105, BenchLastBar: "2026-12-01", BreadthLastBar: "2026-12-01"},
	)
	if !strings.Contains(got, "FROZEN_STALE") {
		t.Fatalf("expected FROZEN_STALE, got %q", got)
	}
}

func TestENH11_ProvenanceBackfillAndMix(t *testing.T) {
	ctx := context.Background()
	db, err := Open(filepath.Join(t.TempDir(), "test_enh11.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer db.Close()

	// Seed 1 UNKNOWN (null), 1 LIVE clean, 1 LIVE +dirty, 1 RECOMPUTED clean
	_, err = db.Conn().ExecContext(ctx, `
		INSERT INTO pit_runs (as_of_date, index_name, method, regime_multiplier, engine_commit, config_sha, capture_mode) VALUES
		('2026-11-01', 'niftytotalmarket', 'earlymb', 0.20, NULL, NULL, NULL),
		('2026-11-02', 'niftytotalmarket', 'earlymb', 0.20, 'abc1234', 'sha111', 'LIVE'),
		('2026-11-03', 'niftytotalmarket', 'earlymb', 0.50, 'def5678+dirty', 'sha222', 'LIVE'),
		('2026-11-04', 'niftytotalmarket', 'earlymb', 0.60, 'abc1234', 'sha111', 'RECOMPUTED');
	`)
	if err != nil {
		t.Fatalf("seed pit_runs: %v", err)
	}
	// Re-run initSchema migration to trigger UNKNOWN backfill
	if err := db.initSchema(ctx); err != nil {
		t.Fatalf("initSchema: %v", err)
	}

	prov, err := db.GetProvenanceSummary(ctx, "niftytotalmarket", "earlymb")
	if err != nil {
		t.Fatalf("GetProvenanceSummary: %v", err)
	}
	if prov.TotalRuns != 4 || prov.LiveCount != 2 || prov.RecomputedCount != 1 || prov.UnknownCount != 1 || prov.DirtyCount != 1 || prov.CleanLiveCount != 1 || prov.DistinctConfigSHAs != 2 {
		t.Fatalf("unexpected provenance summary: %+v", prov)
	}
}

func TestENH12_PolicySplitReadinessAndFloorAudit(t *testing.T) {
	var runs []PolicyRunInput
	matured := make(map[string]bool)

	// 10 Legacy Contraction runs (all matured)
	for i := 1; i <= 10; i++ {
		d := fmt.Sprintf("2026-09-%02d", i)
		runs = append(runs, PolicyRunInput{AsOfDate: d, SelectionPolicy: "LEGACY_LADDER", REff: 0.25})
		matured[d] = true
	}
	// 26 Binary Contraction runs (25 at 0.20 floor, 1 at 0.25), all matured
	for i := 1; i <= 26; i++ {
		d := fmt.Sprintf("2026-10-%02d", i)
		r := 0.20
		if i == 26 {
			r = 0.25
		}
		runs = append(runs, PolicyRunInput{AsOfDate: d, SelectionPolicy: "BINARY_SENTRY_V1", REff: r})
		matured[d] = true
	}
	// 1 Binary Expansion run matured (11-03), then 10 unmatured Expansion runs (11-06..11-15)
	runs = append(runs, PolicyRunInput{AsOfDate: "2026-11-03", SelectionPolicy: "BINARY_SENTRY_V1", REff: 0.60})
	matured["2026-11-03"] = true
	// Dip below 0.50 on 11-04 resets partial block
	runs = append(runs, PolicyRunInput{AsOfDate: "2026-11-04", SelectionPolicy: "BINARY_SENTRY_V1", REff: 0.45})
	for i := 6; i <= 15; i++ {
		d := fmt.Sprintf("2026-11-%02d", i)
		runs = append(runs, PolicyRunInput{AsOfDate: d, SelectionPolicy: "BINARY_SENTRY_V1", REff: 0.90})
	}

	leg, bin := ComputePolicyReadiness(runs, matured)
	if leg.ContractionDates != 10 || bin.ContractionDates != 26 || bin.ContractionAtFloor != 25 {
		t.Fatalf("unexpected contraction floor stats: leg=%+v bin=%+v", leg, bin)
	}
	if bin.MaturedT21Dates != 27 || bin.ExpansionMaturedT21Dates != 1 || bin.FullyMaturedExpBlocks != 0 || bin.RegimePolicySupported {
		t.Fatalf("expected 0 fully matured blocks and unsupported regime, got %+v", bin)
	}

	// Now mature 21 consecutive Expansion runs from 11-06..11-26 -> 1 full block -> supported
	for i := 16; i <= 26; i++ {
		d := fmt.Sprintf("2026-11-%02d", i)
		runs = append(runs, PolicyRunInput{AsOfDate: d, SelectionPolicy: "BINARY_SENTRY_V1", REff: 1.00})
	}
	for i := 6; i <= 26; i++ {
		matured[fmt.Sprintf("2026-11-%02d", i)] = true
	}
	_, bin2 := ComputePolicyReadiness(runs, matured)
	if bin2.FullyMaturedExpBlocks != 1 || !bin2.RegimePolicySupported {
		t.Fatalf("expected 1 fully matured block and supported=true, got %+v", bin2)
	}
}

func TestENH13_BlockDisplayAndTwoWayClustering(t *testing.T) {
	if got := DynamicNBlocks(45); got != 2 {
		t.Fatalf("DynamicNBlocks(45) = %d, want 2", got)
	}
	if s := FormatBlockStatsDisplay([]float64{1.0, -0.5}, 45); !strings.Contains(s, "NO BLOCK STATS (n_blocks=2)") {
		t.Fatalf("expected NO BLOCK STATS for <3 blocks, got %q", s)
	}
	if s := FormatBlockStatsDisplay([]float64{1.2, 0.8, -0.4}, 63); !strings.Contains(s, "PROVISIONAL (per-block, n_blocks=3)") || !strings.Contains(s, "2/3 +") {
		t.Fatalf("expected per-block provisional display for 3 blocks, got %q", s)
	}
	if s := FormatBlockStatsDisplay([]float64{1.0, 2.0, 1.5, 0.5, 1.2}, 105); !strings.Contains(s, "PROVISIONAL (boot, n_blocks=5") {
		t.Fatalf("expected provisional bootstrap CI for 5 blocks, got %q", s)
	}

	// Two-way clustering: 3 dates must return INSUFFICIENT CLUSTERS
	smallObs := []ClusterObs{
		{Date: "2026-11-01", Ticker: "A", Val: 5.0},
		{Date: "2026-11-02", Ticker: "B", Val: 4.0},
		{Date: "2026-11-03", Ticker: "C", Val: 3.0},
	}
	if _, _, _, ok, status := TwoWayClusteredMeanCI(smallObs, 10, 10); ok || !strings.Contains(status, "INSUFFICIENT CLUSTERS") {
		t.Fatalf("expected INSUFFICIENT CLUSTERS, got ok=%v status=%q", ok, status)
	}

	// 10 dates x 10 tickers -> valid clustered CI
	var validObs []ClusterObs
	for d := 1; d <= 10; d++ {
		for k := 1; k <= 10; k++ {
			validObs = append(validObs, ClusterObs{
				Date:   fmt.Sprintf("2026-10-%02d", d),
				Ticker: fmt.Sprintf("T%02d", k),
				Val:    2.0 + float64(d%3)*0.5,
			})
		}
	}
	mean, lo, hi, ok, _ := TwoWayClusteredMeanCI(validObs, 10, 10)
	if !ok || !(lo < mean && mean < hi) {
		t.Fatalf("expected valid two-way clustered CI, got ok=%v mean=%.2f [%.2f, %.2f]", ok, mean, lo, hi)
	}

	// BH FDR check
	q := ComputeBHFDR([]float64{0.01, 0.04, 0.20})
	if math.Abs(q[0]-0.03) > 1e-9 || math.Abs(q[1]-0.06) > 1e-9 || math.Abs(q[2]-0.20) > 1e-9 {
		t.Fatalf("unexpected BH FDR q-values: %v", q)
	}
}

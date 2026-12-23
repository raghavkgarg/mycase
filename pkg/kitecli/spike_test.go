package kitecli

import (
	"math"
	"testing"
	"time"
)

func makeCandle(dateStr string, closeP float64, vol int64) Candle {
	ts, _ := time.Parse("2006-01-02", dateStr)
	return Candle{Timestamp: ts, Open: closeP, High: closeP, Low: closeP, Close: closeP, Volume: vol}
}

func TestClassifySpike_HolidayPhantom(t *testing.T) {
	candles := []Candle{
		makeCandle("2026-10-01", 2275, 971440),
		makeCandle("2026-10-05", 2250, 836440),
	}
	got := ClassifySpike("NSE:BOSCHLTD", "2026-10-02", 2274, 45480, 0, candles)
	if got.Verdict != VerdictHolidayPhantom {
		t.Fatalf("verdict = %q, want %q (%+v)", got.Verdict, VerdictHolidayPhantom, got)
	}
}

func TestClassifySpike_SplitArtifact(t *testing.T) {
	candles := []Candle{
		makeCandle("2026-10-01", 2275, 971440),
		makeCandle("2026-10-05", 2250, 836440),
	}
	got := ClassifySpike("NSE:BOSCHLTD", "2026-10-05", 45480, 2248, 836440, candles)
	if got.Verdict != VerdictSplitArtifact {
		t.Fatalf("verdict = %q, want %q (%+v)", got.Verdict, VerdictSplitArtifact, got)
	}
	if math.Abs(got.SplitFactor-20.0) > 1e-6 {
		t.Fatalf("SplitFactor = %v, want 20", got.SplitFactor)
	}
	if math.Abs(got.KiteReturnPct-(-1.0989)) > 0.05 {
		t.Fatalf("KiteReturnPct = %v, want ~-1.10", got.KiteReturnPct)
	}
}

func TestClassifySpike_SplitArtifact2x(t *testing.T) {
	candles := []Candle{
		makeCandle("2025-11-28", 739.4, 2494292),
		makeCandle("2025-12-01", 745.4, 3054202),
	}
	got := ClassifySpike("NSE:TECHM", "2025-12-01", 1517.30, 764.75, 3054202, candles)
	if got.Verdict != VerdictSplitArtifact {
		t.Fatalf("verdict = %q, want %q (%+v)", got.Verdict, VerdictSplitArtifact, got)
	}
	if math.Abs(got.SplitFactor-2.0) > 1e-6 {
		t.Fatalf("SplitFactor = %v, want 2", got.SplitFactor)
	}
}

func TestClassifySpike_RealMove(t *testing.T) {
	candles := []Candle{
		makeCandle("2026-12-22", 100, 1000),
		makeCandle("2026-12-23", 155, 50000),
	}
	got := ClassifySpike("NSE:FOO", "2026-12-23", 100, 155, 50000, candles)
	if got.Verdict != VerdictRealMove {
		t.Fatalf("verdict = %q, want %q (%+v)", got.Verdict, VerdictRealMove, got)
	}
}

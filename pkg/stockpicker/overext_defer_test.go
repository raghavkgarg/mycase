package stockpicker

import (
	"math"
	"testing"

	"github.com/raghavkgarg/mycase/pkg/config"
	"github.com/raghavkgarg/mycase/pkg/selectiontracker"
	"github.com/raghavkgarg/mycase/pkg/yfinance"
)

func TestSelectTopNEarlyMultibagger_OverextDefer(t *testing.T) {
	// 25 bars: wide first 15 bars (95..105) then tight last 10 bars (100.0..100.5) so VCP <= 0.50.
	// AEROFLEX stays at 100.5 (Z <= 1.5); KMEW & SHREEJISPG spike to 120/125 (Z > 1.5).
	makeBaseHist := func(lastPx float64) *yfinance.HistoricalData {
		n := 25
		closes := make([]float64, n)
		opens := make([]float64, n)
		vols := make([]float64, n)
		for i := 0; i < n; i++ {
			var px float64
			if i < 15 {
				if i%2 == 0 {
					px = 95.0
				} else {
					px = 105.0
				}
			} else {
				if i%2 == 0 {
					px = 100.0
				} else {
					px = 100.5
				}
			}
			if i == n-1 {
				px = lastPx
			}
			closes[i] = px
			opens[i] = px
			vols[i] = 1000
		}
		return &yfinance.HistoricalData{Closes: closes, Opens: opens, Volumes: vols}
	}

	activeKeys := []string{"NSE:AEROFLEX", "NSE:KMEW", "NSE:SHREEJISPG"}
	scores := map[string]float64{
		"NSE:AEROFLEX":   36.3,
		"NSE:KMEW":       32.3,
		"NSE:SHREEJISPG": 32.0,
	}
	rawScores := map[string]float64{
		"NSE:AEROFLEX":   37.4,
		"NSE:KMEW":       33.3,
		"NSE:SHREEJISPG": 33.0,
	}
	fundamentals := map[string]yfinance.Fundamentals{
		"NSE:AEROFLEX":   {Sector: "Industrials"},
		"NSE:KMEW":       {Sector: "Industrials"},
		"NSE:SHREEJISPG": {Sector: "Industrials"},
	}
	fullHistory := map[string]*yfinance.HistoricalData{
		"NSE:AEROFLEX":   makeBaseHist(101.0), // tight around pivot
		"NSE:KMEW":       makeBaseHist(120.0), // extended Z > 1.5
		"NSE:SHREEJISPG": makeBaseHist(125.0), // extended Z > 1.5
	}

	hardFilters := &config.HardFilters{
		MaxStocksPerSector:             3,
		MaxStockWeightCap:              0.20,
		MaxSectorWeightCap:             0.25,
		AllowCashOnSectorCapExhaustion: true,
		MinEffectiveScoreThreshold:     30.0,
	}
	tracker := selectiontracker.New()

	selected := SelectTopNEarlyMultibaggerWithCooldown(
		activeKeys,
		scores,
		fundamentals,
		fullHistory,
		hardFilters,
		10,
		nil, // no existing holdings
		10,
		tracker,
		nil,
		0,
		0,
		SmartHysteresisConfig{
			Scores:           scores,
			RawScores:        rawScores,
			Fundamentals:     fundamentals,
			FullHistory:      fullHistory,
			RegimeMultiplier: 0.97,
		},
	)

	if len(selected) != 1 || selected[0] != "NSE:AEROFLEX" {
		t.Fatalf("expected only NSE:AEROFLEX selected after OVEREXT-DEFER, got %v", selected)
	}

	weights := NormalizeEarlyMultibaggerWeights(selected, scores, fundamentals, hardFilters, nil, 0)
	if math.Abs(weights["NSE:AEROFLEX"]-0.20) > 1e-6 {
		t.Fatalf("expected NSE:AEROFLEX to receive full 20.0%% stock cap (not 8.3%%), got %.4f", weights["NSE:AEROFLEX"])
	}
}

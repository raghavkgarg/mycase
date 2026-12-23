package kitecli

import (
	"math"
	"strings"
	"testing"
)

func TestCheckOrderLiquidity_HealthyBookNoWarnings(t *testing.T) {
	q := Quote{
		LastPrice:         1105.4,
		LowerCircuitLimit: 1006.3,
		UpperCircuitLimit: 1229.9,
		Depth: MarketDepth{
			Buy:  []DepthLevel{{Price: 1105.3, Quantity: 500}},
			Sell: []DepthLevel{{Price: 1105.5, Quantity: 500}},
		},
	}
	if w := CheckOrderLiquidity("BUY", 100, q); len(w) != 0 {
		t.Fatalf("expected no warnings, got %v", w)
	}
	if w := CheckOrderLiquidity("SELL", 100, q); len(w) != 0 {
		t.Fatalf("expected no warnings, got %v", w)
	}
}

func TestCheckOrderLiquidity_CircuitWarnings(t *testing.T) {
	qUC := Quote{
		LastPrice:         1228.0,
		UpperCircuitLimit: 1229.9,
		LowerCircuitLimit: 1006.3,
	}
	w := CheckOrderLiquidity("BUY", 10, qUC)
	if len(w) != 1 || !strings.Contains(w[0], "upper circuit") {
		t.Fatalf("expected upper circuit warning, got %v", w)
	}
	// SELL should NOT warn on upper circuit.
	if wSell := CheckOrderLiquidity("SELL", 10, qUC); len(wSell) != 0 {
		t.Fatalf("unexpected warning for SELL near upper circuit: %v", wSell)
	}

	qLC := Quote{
		LastPrice:         1007.0,
		UpperCircuitLimit: 1229.9,
		LowerCircuitLimit: 1006.3,
	}
	wSell := CheckOrderLiquidity("SELL", 10, qLC)
	if len(wSell) != 1 || !strings.Contains(wSell[0], "lower circuit") {
		t.Fatalf("expected lower circuit warning, got %v", wSell)
	}
}

func TestCheckOrderLiquidity_DepthWarnings(t *testing.T) {
	qThin := Quote{
		LastPrice:         500,
		LowerCircuitLimit: 450,
		UpperCircuitLimit: 550,
		Depth: MarketDepth{
			Sell: []DepthLevel{{Price: 500.1, Quantity: 20}, {Price: 500.2, Quantity: 15}},
			Buy:  []DepthLevel{{Price: 499.9, Quantity: 0}},
		},
	}

	wBuy := CheckOrderLiquidity("BUY", 100, qThin)
	if len(wBuy) != 1 || !strings.Contains(wBuy[0], "exceeds visible top-2 ask depth (35)") {
		t.Fatalf("expected thin ask depth warning, got %v", wBuy)
	}

	wSell := CheckOrderLiquidity("SELL", 10, qThin)
	if len(wSell) != 1 || !strings.Contains(wSell[0], "no visible bid depth") {
		t.Fatalf("expected empty bid depth warning, got %v", wSell)
	}
}

func TestCheckOrderLiquidity_ZeroInputsIgnored(t *testing.T) {
	if w := CheckOrderLiquidity("BUY", 0, Quote{LastPrice: 100}); len(w) != 0 {
		t.Fatalf("expected no warnings for zero qty, got %v", w)
	}
	if w := CheckOrderLiquidity("BUY", 10, Quote{LastPrice: 0}); len(w) != 0 {
		t.Fatalf("expected no warnings for zero price, got %v", w)
	}
}

func TestMarketableLimitPrice(t *testing.T) {
	q := &Quote{
		LastPrice:         1105.4,
		LowerCircuitLimit: 1006.3,
		UpperCircuitLimit: 1229.9,
		Depth: MarketDepth{
			Buy:  []DepthLevel{{Price: 1105.3, Quantity: 100}},
			Sell: []DepthLevel{{Price: 1105.5, Quantity: 100}},
		},
	}

	// BUY lifts bestAsk (1105.5) * 1.005 = 1111.0275 -> 1111.00 on 0.10 tick
	gotBuy := MarketableLimitPrice("BUY", 1100.0, q, 0.10, DefaultMarketableBufferPct)
	if math.Abs(gotBuy-1111.0) > 1e-6 {
		t.Fatalf("BUY marketable = %v, want 1111.0", gotBuy)
	}

	// SELL hits bestBid (1105.3) * 0.995 = 1099.7735 -> 1099.80 on 0.10 tick
	gotSell := MarketableLimitPrice("SELL", 1110.0, q, 0.10, DefaultMarketableBufferPct)
	if math.Abs(gotSell-1099.8) > 1e-6 {
		t.Fatalf("SELL marketable = %v, want 1099.8", gotSell)
	}

	// Clamped to upper circuit for BUY
	qNearUC := &Quote{
		LastPrice:         1228.0,
		UpperCircuitLimit: 1229.9,
		Depth:             MarketDepth{Sell: []DepthLevel{{Price: 1229.0, Quantity: 50}}},
	}
	gotUC := MarketableLimitPrice("BUY", 1228.0, qNearUC, 0.10, DefaultMarketableBufferPct)
	if math.Abs(gotUC-1229.9) > 1e-6 {
		t.Fatalf("BUY UC clamp = %v, want 1229.9", gotUC)
	}

	// Clamped to lower circuit for SELL
	qNearLC := &Quote{
		LastPrice:         1007.0,
		LowerCircuitLimit: 1006.3,
		Depth:             MarketDepth{Buy: []DepthLevel{{Price: 1007.0, Quantity: 50}}},
	}
	gotLC := MarketableLimitPrice("SELL", 1007.0, qNearLC, 0.10, DefaultMarketableBufferPct)
	if math.Abs(gotLC-1006.3) > 1e-6 {
		t.Fatalf("SELL LC clamp = %v, want 1006.3", gotLC)
	}

	// Fallback to fallbackLTP when quote is nil
	gotFallback := MarketableLimitPrice("BUY", 500.0, nil, 0.05, 0.004)
	if math.Abs(gotFallback-502.0) > 1e-6 {
		t.Fatalf("BUY nil-quote fallback = %v, want 502.0", gotFallback)
	}
}

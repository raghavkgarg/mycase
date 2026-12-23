package market

import (
	"math"
	"testing"
	"time"
)

func TestIsMarketOpen(t *testing.T) {
	loc, err := time.LoadLocation("Asia/Kolkata")
	if err != nil {
		loc = time.FixedZone("IST", int(5.5*3600))
	}

	tests := []struct {
		name     string
		t        time.Time
		expected bool
	}{
		{
			name:     "Weekday within trading hours (Wednesday 11:30 AM IST)",
			t:        time.Date(2026, time.September, 23, 11, 30, 0, 0, loc),
			expected: true,
		},
		{
			name:     "Weekday at market open exact (Wednesday 09:15 AM IST)",
			t:        time.Date(2026, time.September, 23, 9, 15, 0, 0, loc),
			expected: true,
		},
		{
			name:     "Weekday at market close exact (Wednesday 03:30 PM IST)",
			t:        time.Date(2026, time.September, 23, 15, 30, 0, 0, loc),
			expected: true,
		},
		{
			name:     "Weekday before market open (Wednesday 09:14 AM IST)",
			t:        time.Date(2026, time.September, 23, 9, 14, 0, 0, loc),
			expected: false,
		},
		{
			name:     "Weekday after market close (Wednesday 03:31 PM IST)",
			t:        time.Date(2026, time.September, 23, 15, 31, 0, 0, loc),
			expected: false,
		},
		{
			name:     "Weekend Saturday at 11:00 AM IST",
			t:        time.Date(2026, time.September, 26, 11, 0, 0, 0, loc),
			expected: false,
		},
		{
			name:     "Weekend Sunday at 02:00 PM IST",
			t:        time.Date(2026, time.September, 27, 14, 0, 0, 0, loc),
			expected: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := IsMarketOpen(tc.t)
			if got != tc.expected {
				t.Errorf("IsMarketOpen(%v) = %v; want %v", tc.t, got, tc.expected)
			}
		})
	}
}

func TestCheckMarketHours(t *testing.T) {
	// CheckMarketHours prints status and returns IsMarketOpen(time.Now())
	res := CheckMarketHours()
	expected := IsMarketOpen(time.Now())
	if res != expected {
		t.Errorf("CheckMarketHours() = %v; want %v", res, expected)
	}
}

func TestCalculateGTTParams(t *testing.T) {
	ltp := 1000.0

	// BUY order: trigger = 1000 * 1.003 = 1003.0, limit = 1000 + 2.0 = 1002.0
	triggerBuy, limitBuy := CalculateGTTParams(ltp, "BUY")
	if math.Abs(triggerBuy-1003.0) > 0.01 {
		t.Errorf("expected triggerBuy 1003.0, got %.2f", triggerBuy)
	}
	if math.Abs(limitBuy-1002.0) > 0.01 {
		t.Errorf("expected limitBuy 1002.0, got %.2f", limitBuy)
	}

	// SELL order: trigger = 1000 * 0.997 = 997.0, limit = 1000 - 2.0 = 998.0
	triggerSell, limitSell := CalculateGTTParams(ltp, "SELL")
	if math.Abs(triggerSell-997.0) > 0.01 {
		t.Errorf("expected triggerSell 997.0, got %.2f", triggerSell)
	}
	if math.Abs(limitSell-998.0) > 0.01 {
		t.Errorf("expected limitSell 998.0, got %.2f", limitSell)
	}
}

func TestCalculateBufferedLimitPrice(t *testing.T) {
	ltp := 500.0
	// bufferPrice = 500 * 1.03 = 515.0
	limitPrice := CalculateBufferedLimitPrice(ltp)
	if math.Abs(limitPrice-515.0) > 0.01 {
		t.Errorf("expected 515.0, got %.2f", limitPrice)
	}

	// Rounding check: 123.45 * 1.03 = 127.1535 -> 127.2
	ltp2 := 123.45
	limitPrice2 := CalculateBufferedLimitPrice(ltp2)
	expected2 := math.Round(123.45*1.03*10.0) / 10.0
	if math.Abs(limitPrice2-expected2) > 0.01 {
		t.Errorf("expected %.2f, got %.2f", expected2, limitPrice2)
	}
}

func TestRoundToTick(t *testing.T) {
	cases := []struct {
		name     string
		price    float64
		tickSize float64
		want     float64
	}{
		{"0.01 tick (ETFs / sub-₹100)", 117.584, 0.01, 117.58},
		{"0.05 tick round up", 100.13, 0.05, 100.15},
		{"0.05 tick round down", 100.12, 0.05, 100.10},
		{"0.10 tick", 1105.34, 0.10, 1105.30},
		{"zero tick defaults to 0.10", 1105.36, 0, 1105.40},
		{"negative tick defaults to 0.10", 1105.36, -0.05, 1105.40},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := RoundToTick(tc.price, tc.tickSize)
			if math.Abs(got-tc.want) > 1e-6 {
				t.Errorf("RoundToTick(%v, %v) = %v, want %v", tc.price, tc.tickSize, got, tc.want)
			}
		})
	}
}

func TestCalculateGTTParamsWithTick(t *testing.T) {
	// BUY on 0.05 tick: 117.58 * 1.003 = 117.93274 -> 117.95; limit = 119.58 -> 119.60
	triggerBuy, limitBuy := CalculateGTTParamsWithTick(117.58, "BUY", 0.05)
	if math.Abs(triggerBuy-117.95) > 1e-6 {
		t.Errorf("triggerBuy = %v, want 117.95", triggerBuy)
	}
	if math.Abs(limitBuy-119.60) > 1e-6 {
		t.Errorf("limitBuy = %v, want 119.60", limitBuy)
	}

	// SELL on 0.01 tick: 117.58 * 0.997 = 117.22726 -> 117.23; limit = 115.58
	triggerSell, limitSell := CalculateGTTParamsWithTick(117.58, "SELL", 0.01)
	if math.Abs(triggerSell-117.23) > 1e-6 {
		t.Errorf("triggerSell = %v, want 117.23", triggerSell)
	}
	if math.Abs(limitSell-115.58) > 1e-6 {
		t.Errorf("limitSell = %v, want 115.58", limitSell)
	}
}

func TestCalculateBufferedLimitPriceWithTick(t *testing.T) {
	// 123.45 * 1.03 = 127.1535 -> 0.01 tick: 127.15, 0.05 tick: 127.15, 0.10 tick: 127.20
	if got := CalculateBufferedLimitPriceWithTick(123.45, 0.01); math.Abs(got-127.15) > 1e-6 {
		t.Errorf("0.01 tick: got %v, want 127.15", got)
	}
	if got := CalculateBufferedLimitPriceWithTick(123.45, 0.05); math.Abs(got-127.15) > 1e-6 {
		t.Errorf("0.05 tick: got %v, want 127.15", got)
	}
	if got := CalculateBufferedLimitPriceWithTick(123.45, 0); math.Abs(got-127.20) > 1e-6 {
		t.Errorf("default tick: got %v, want 127.20", got)
	}
}

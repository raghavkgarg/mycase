package yfinance

import (
	"errors"
	"math"
	"testing"
	"time"

	"github.com/raghavkgarg/mycase/pkg/marketdata"
)

// helper to generate synthetic delivery records
func makeSyntheticDeliveryRecords(n int, baseQty float64, startDate time.Time) []marketdata.DeliveryRecord {
	var records []marketdata.DeliveryRecord
	for i := 0; i < n; i++ {
		d := startDate.AddDate(0, 0, i)
		records = append(records, marketdata.DeliveryRecord{
			Date:           d.Format("2006-01-02"),
			DeliverableQty: baseQty,
			DeliveryPct:    30.0,
		})
	}
	return records
}

func TestCalculateRDM10_Boundary_19_vs_20_Sessions(t *testing.T) {
	// 1. History depth = 19 sessions (Strictly < 20 sessions) -> Fallback neutral scale 1.0
	start19 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	records19 := makeSyntheticDeliveryRecords(19, 1000.0, start19)
	asOf19 := start19.AddDate(0, 0, 20) // within 10-day stale window

	res19, err := CalculateRDM10(records19, asOf19, 1)
	if err != nil {
		t.Fatalf("unexpected error for 19 sessions: %v", err)
	}
	if !res19.IsFallback {
		t.Errorf("expected IsFallback=true for 19 sessions, got false")
	}
	if res19.BaselineWindow != 0 {
		t.Errorf("expected BaselineWindow=0 for 19 sessions, got %d", res19.BaselineWindow)
	}
	if math.Abs(res19.RDM10-1.0) > 1e-6 {
		t.Errorf("expected RDM10=1.0 for fallback 19 sessions, got %f", res19.RDM10)
	}
	if res19.HistoryDepth != 19 {
		t.Errorf("expected HistoryDepth=19, got %d", res19.HistoryDepth)
	}

	// 2. History depth = 20 sessions (Exactly 20 sessions) -> Secondary Baseline (20D window)
	start20 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	// First 10 sessions: 1000 qty; Last 10 sessions: 2000 qty
	var records20 []marketdata.DeliveryRecord
	for i := 0; i < 10; i++ {
		records20 = append(records20, marketdata.DeliveryRecord{
			Date:           start20.AddDate(0, 0, i).Format("2006-01-02"),
			DeliverableQty: 1000.0,
		})
	}
	for i := 10; i < 20; i++ {
		records20 = append(records20, marketdata.DeliveryRecord{
			Date:           start20.AddDate(0, 0, i).Format("2006-01-02"),
			DeliverableQty: 2000.0,
		})
	}
	asOf20 := start20.AddDate(0, 0, 21)

	res20, err := CalculateRDM10(records20, asOf20, 1)
	if err != nil {
		t.Fatalf("unexpected error for 20 sessions: %v", err)
	}
	if res20.IsFallback {
		t.Errorf("expected IsFallback=false for 20 sessions, got true")
	}
	if res20.BaselineWindow != 20 {
		t.Errorf("expected BaselineWindow=20 for 20 sessions, got %d", res20.BaselineWindow)
	}
	// CumDelivery10D = 10 * 2000 = 20,000
	// Avg20D baseline = (10*1000 + 10*2000) / 20 = 1500
	// Denominator = 1500 * 10 = 15,000
	// RawRatio = 20,000 / 15,000 = 1.333333
	expectedRatio20 := 20000.0 / 15000.0
	if math.Abs(res20.RawRatio-expectedRatio20) > 1e-4 {
		t.Errorf("expected RawRatio=%f, got %f", expectedRatio20, res20.RawRatio)
	}
	if math.Abs(res20.RDM10-expectedRatio20) > 1e-4 {
		t.Errorf("expected RDM10=%f, got %f", expectedRatio20, res20.RDM10)
	}
}

func TestCalculateRDM10_Boundary_59_vs_60_Sessions(t *testing.T) {
	// 1. History depth = 59 sessions -> Secondary Baseline (20D window)
	start59 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	// Sessions 0..38: 500 qty (39 sessions)
	// Sessions 39..48: 1000 qty (10 sessions)
	// Sessions 49..58: 2000 qty (10 sessions)
	// Last 20 sessions are sessions 39..58 -> avg = (10*1000 + 10*2000)/20 = 1500
	var records59 []marketdata.DeliveryRecord
	for i := 0; i < 39; i++ {
		records59 = append(records59, marketdata.DeliveryRecord{
			Date:           start59.AddDate(0, 0, i).Format("2006-01-02"),
			DeliverableQty: 500.0,
		})
	}
	for i := 39; i < 49; i++ {
		records59 = append(records59, marketdata.DeliveryRecord{
			Date:           start59.AddDate(0, 0, i).Format("2006-01-02"),
			DeliverableQty: 1000.0,
		})
	}
	for i := 49; i < 59; i++ {
		records59 = append(records59, marketdata.DeliveryRecord{
			Date:           start59.AddDate(0, 0, i).Format("2006-01-02"),
			DeliverableQty: 2000.0,
		})
	}
	asOf59 := start59.AddDate(0, 0, 60)

	res59, err := CalculateRDM10(records59, asOf59, 1)
	if err != nil {
		t.Fatalf("unexpected error for 59 sessions: %v", err)
	}
	if res59.BaselineWindow != 20 {
		t.Errorf("expected BaselineWindow=20 for 59 sessions, got %d", res59.BaselineWindow)
	}
	expectedRatio59 := 20000.0 / 15000.0
	if math.Abs(res59.RDM10-expectedRatio59) > 1e-4 {
		t.Errorf("expected RDM10=%f, got %f", expectedRatio59, res59.RDM10)
	}

	// 2. History depth = 60 sessions -> Primary Baseline (60D window)
	// Add 1 more session at the beginning or end so total = 60 sessions
	var records60 []marketdata.DeliveryRecord
	// Let all 60 sessions be 1000.0, except last 10 sessions be 2500.0
	start60 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := 0; i < 50; i++ {
		records60 = append(records60, marketdata.DeliveryRecord{
			Date:           start60.AddDate(0, 0, i).Format("2006-01-02"),
			DeliverableQty: 1000.0,
		})
	}
	for i := 50; i < 60; i++ {
		records60 = append(records60, marketdata.DeliveryRecord{
			Date:           start60.AddDate(0, 0, i).Format("2006-01-02"),
			DeliverableQty: 2500.0,
		})
	}
	asOf60 := start60.AddDate(0, 0, 61)

	res60, err := CalculateRDM10(records60, asOf60, 1)
	if err != nil {
		t.Fatalf("unexpected error for 60 sessions: %v", err)
	}
	if res60.BaselineWindow != 60 {
		t.Errorf("expected BaselineWindow=60 for 60 sessions, got %d", res60.BaselineWindow)
	}
	// CumDelivery10D = 10 * 2500 = 25,000
	// Avg60D baseline = (50*1000 + 10*2500) / 60 = (50000 + 25000) / 60 = 75000 / 60 = 1250.0
	// Denominator = 1250 * 10 = 12,500
	// RawRatio = 25,000 / 12,500 = 2.0
	expectedRatio60 := 2.0
	if math.Abs(res60.RawRatio-expectedRatio60) > 1e-4 {
		t.Errorf("expected RawRatio=%f, got %f", expectedRatio60, res60.RawRatio)
	}
	if math.Abs(res60.RDM10-expectedRatio60) > 1e-4 {
		t.Errorf("expected RDM10=%f, got %f", expectedRatio60, res60.RDM10)
	}
}

func TestCalculateRDM10_ClampingInvariants(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	// 1. Extreme Accumulation (> 3.0) -> Clamped to 3.0
	var recordsHuge []marketdata.DeliveryRecord
	for i := 0; i < 50; i++ {
		recordsHuge = append(recordsHuge, marketdata.DeliveryRecord{
			Date:           start.AddDate(0, 0, i).Format("2006-01-02"),
			DeliverableQty: 100.0,
		})
	}
	for i := 50; i < 60; i++ {
		recordsHuge = append(recordsHuge, marketdata.DeliveryRecord{
			Date:           start.AddDate(0, 0, i).Format("2006-01-02"),
			DeliverableQty: 10000.0, // 100x surge
		})
	}
	asOf := start.AddDate(0, 0, 61)
	resHuge, err := CalculateRDM10(recordsHuge, asOf, 1)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resHuge.RawRatio <= 3.0 {
		t.Errorf("expected RawRatio > 3.0, got %f", resHuge.RawRatio)
	}
	if resHuge.RDM10 != 3.0 {
		t.Errorf("expected RDM10 clamped to 3.0, got %f", resHuge.RDM10)
	}

	// 2. Zero Net Delivery -> Clamped to 0.0
	var recordsZero []marketdata.DeliveryRecord
	for i := 0; i < 50; i++ {
		recordsZero = append(recordsZero, marketdata.DeliveryRecord{
			Date:           start.AddDate(0, 0, i).Format("2006-01-02"),
			DeliverableQty: 100.0,
		})
	}
	for i := 50; i < 60; i++ {
		recordsZero = append(recordsZero, marketdata.DeliveryRecord{
			Date:           start.AddDate(0, 0, i).Format("2006-01-02"),
			DeliverableQty: 0.0, // 0 delivery
		})
	}
	resZero, err := CalculateRDM10(recordsZero, asOf, 1)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resZero.RDM10 != 0.0 {
		t.Errorf("expected RDM10 clamped to 0.0, got %f", resZero.RDM10)
	}
}

func TestCalculateRDM10_ZeroDenominator_Safeguard(t *testing.T) {
	// Baseline has 0 deliverable qty across all 60 sessions
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	var records []marketdata.DeliveryRecord
	for i := 0; i < 60; i++ {
		records = append(records, marketdata.DeliveryRecord{
			Date:           start.AddDate(0, 0, i).Format("2006-01-02"),
			DeliverableQty: 0.0,
		})
	}
	asOf := start.AddDate(0, 0, 61)

	res, err := CalculateRDM10(records, asOf, 1)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// Denominator safeguard returns neutral 1.0 without panic or NaN
	if math.IsNaN(res.RDM10) || math.IsInf(res.RDM10, 0) {
		t.Fatalf("expected finite number, got %f", res.RDM10)
	}
	if res.RDM10 != 1.0 {
		t.Errorf("expected neutral RDM10=1.0 on zero denominator, got %f", res.RDM10)
	}
}

func TestCalculateRDM10_StaleRecords(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	records := makeSyntheticDeliveryRecords(30, 1000.0, start)
	// As-of is 20 days after last record -> must fail stale check
	asOfStale := start.AddDate(0, 0, 50)

	_, err := CalculateRDM10(records, asOfStale, 1)
	if !errors.Is(err, ErrStaleDeliveryHistory) {
		t.Errorf("expected ErrStaleDeliveryHistory, got %v", err)
	}
}

func TestCalculatePillar4Blended(t *testing.T) {
	// Target points = 25.0
	// 1. Max positive delivery with coiling base (VCP=0.50 <= 0.75): delivDelta = 0.15 (+15%), rdm10 = 3.0 -> 25.0 pts
	pMax := CalculatePillar4BlendedVCP(0.15, 3.0, 0.50, 25.0)
	if math.Abs(pMax-25.0) > 1e-4 {
		t.Errorf("expected max score 25.0, got %f", pMax)
	}

	// 2. Min negative delivery: delivDelta = -0.10 (-10%), rdm10 = 0.0 -> 0.0 pts
	pMin := CalculatePillar4BlendedVCP(-0.10, 0.0, 0.50, 25.0)
	if math.Abs(pMin-0.0) > 1e-4 {
		t.Errorf("expected min score 0.0, got %f", pMin)
	}

	// 3. Neutral delivery:
	// delivDelta = 0.025 (midpoint of [-0.10, 0.15] -> 12.5 pts)
	// rdm10 = 1.0 (1/3 scale -> 8.3333 pts)
	// 80/20 Blended = 0.80 * 12.5 + 0.20 * 8.3333 = 10.0 + 1.6667 = 11.6667 pts
	pNeutral := CalculatePillar4BlendedVCP(0.025, 1.0, 0.50, 25.0)
	expectedNeutral := (0.80 * 12.5) + (0.20 * (25.0 / 3.0))
	if math.Abs(pNeutral-expectedNeutral) > 1e-4 {
		t.Errorf("expected neutral score %f, got %f", expectedNeutral, pNeutral)
	}

	// 4. VCP loose base guard: VCP = 0.85 (> 0.75) clamps RDM bonus to neutral 1.0
	// delivDelta = 0.15 (25 pts), rdm10 = 3.0
	// Effective RDM clamped to 1.0 (8.3333 pts)
	// Score = 0.80 * 25.0 + 0.20 * 8.3333 = 20.0 + 1.6667 = 21.6667 pts
	pLoose := CalculatePillar4BlendedVCP(0.15, 3.0, 0.85, 25.0)
	expectedLoose := (0.80 * 25.0) + (0.20 * (25.0 / 3.0))
	if math.Abs(pLoose-expectedLoose) > 1e-4 {
		t.Errorf("expected loose base score %f, got %f", expectedLoose, pLoose)
	}
}

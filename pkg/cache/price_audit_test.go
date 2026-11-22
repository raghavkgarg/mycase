package cache

import (
	"testing"
	"time"
)

func TestAuditAndSanitizeZeroVolPriceSpikes(t *testing.T) {
	c := openTestCache(t)

	ts := func(d string) int64 {
		parsed, err := time.Parse("2006-01-02", d)
		if err != nil {
			t.Fatalf("parse date: %v", err)
		}
		return parsed.Unix()
	}

	records := []PriceRecord{
		{Timestamp: ts("2026-09-11"), Open: 580.0, Close: 573.84, Volume: 466765, Source: "yahoo"},
		{Timestamp: ts("2026-09-14"), Open: 2869.20, Close: 2869.20, Volume: 0, Source: "yahoo"}, // phantom +400% holiday bar
		{Timestamp: ts("2026-09-15"), Open: 573.84, Close: 546.10, Volume: 392060, Source: "yahoo"},
		{Timestamp: ts("2026-09-16"), Open: 542.00, Close: 541.74, Volume: 1204725, Source: "yahoo"},
	}
	if err := c.StorePrices(ctx, "NSE:KMEW", "1y", records); err != nil {
		t.Fatalf("StorePrices: %v", err)
	}

	spikes, err := c.AuditPriceSpikes(ctx, 0.40, "", "NSE:KMEW")
	if err != nil {
		t.Fatalf("AuditPriceSpikes: %v", err)
	}
	if len(spikes) != 2 {
		t.Fatalf("expected 2 spike rows (phantom +400%% and rebound -81%%), got %d: %+v", len(spikes), spikes)
	}
	if spikes[1].Date != "2026-09-14" || !spikes[1].IsZeroVolPhantom {
		t.Errorf("expected 2026-09-14 flagged as zero-vol phantom, got %+v", spikes[1])
	}

	deleted, err := c.SanitizeZeroVolPriceSpikes(ctx, 0.40, "NSE:KMEW")
	if err != nil {
		t.Fatalf("SanitizeZeroVolPriceSpikes: %v", err)
	}
	if deleted != 1 {
		t.Errorf("expected 1 deleted phantom row, got %d", deleted)
	}

	remaining, err := c.AuditPriceSpikes(ctx, 0.40, "", "NSE:KMEW")
	if err != nil {
		t.Fatalf("AuditPriceSpikes post-clean: %v", err)
	}
	if len(remaining) != 0 {
		t.Errorf("expected 0 spikes after removing phantom zero-vol bar, got %+v", remaining)
	}
}

func TestRescalePreSplitPrices(t *testing.T) {
	c := openTestCache(t)

	ts := func(d string) int64 {
		parsed, _ := time.Parse("2006-01-02", d)
		return parsed.Unix()
	}

	records := []PriceRecord{
		{Timestamp: ts("2025-11-03"), Open: 1443.80, Close: 1469.70, Volume: 56016, Source: "yahoo"},
		{Timestamp: ts("2025-11-04"), Open: 734.85, Close: 727.45, Volume: 40758, Source: "yahoo"},
	}
	if err := c.StorePrices(ctx, "NSE:CONCORDBIO", "2y", records); err != nil {
		t.Fatalf("StorePrices: %v", err)
	}

	updated, err := c.RescalePreSplitPrices(ctx, "NSE:CONCORDBIO", "2025-11-04", 2.0)
	if err != nil {
		t.Fatalf("RescalePreSplitPrices: %v", err)
	}
	if updated != 1 {
		t.Errorf("expected 1 rescaled pre-split row, got %d", updated)
	}

	spikes, err := c.AuditPriceSpikes(ctx, 0.40, "", "NSE:CONCORDBIO")
	if err != nil {
		t.Fatalf("AuditPriceSpikes: %v", err)
	}
	if len(spikes) != 0 {
		t.Errorf("expected 0 spikes after rescaling 2:1 split, got %+v", spikes)
	}
}

func TestPriceSpikeExceptions_SuppressesAudit(t *testing.T) {
	c := openTestCache(t)

	ts := func(d string) int64 {
		parsed, _ := time.Parse("2006-01-02", d)
		return parsed.Unix()
	}

	records := []PriceRecord{
		{Timestamp: ts("2026-09-01"), Open: 1110.0, Close: 1111.70, Volume: 100000, Source: "yahoo"},
		{Timestamp: ts("2026-09-02"), Open: 225.0, Close: 236.20, Volume: 115189, Source: "yahoo"}, // 3-way demerger -78.8%
	}
	if err := c.StorePrices(ctx, "NSE:INDIAGLYCO", "1y", records); err != nil {
		t.Fatalf("StorePrices: %v", err)
	}

	spikes, err := c.AuditPriceSpikes(ctx, 0.40, "", "NSE:INDIAGLYCO")
	if err != nil {
		t.Fatalf("AuditPriceSpikes: %v", err)
	}
	if len(spikes) != 1 {
		t.Fatalf("expected 1 unexempted spike before exception, got %d", len(spikes))
	}

	if err := c.AddPriceSpikeException(ctx, "NSE:INDIAGLYCO", "2026-09-02", "DEMERGER", "3-way split"); err != nil {
		t.Fatalf("AddPriceSpikeException: %v", err)
	}

	exList, err := c.ListPriceSpikeExceptions(ctx)
	if err != nil {
		t.Fatalf("ListPriceSpikeExceptions: %v", err)
	}
	if len(exList) != 1 || exList[0].Ticker != "NSE:INDIAGLYCO" || exList[0].Kind != "DEMERGER" {
		t.Fatalf("unexpected exceptions list: %+v", exList)
	}

	after, err := c.AuditPriceSpikes(ctx, 0.40, "", "NSE:INDIAGLYCO")
	if err != nil {
		t.Fatalf("AuditPriceSpikes after exception: %v", err)
	}
	if len(after) != 0 {
		t.Errorf("expected 0 spikes after recording exception, got %+v", after)
	}
}


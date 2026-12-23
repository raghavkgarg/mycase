package yfinance

import (
	"context"
	"encoding/json"
	"time"

	"github.com/raghavkgarg/mycase/pkg/cache"
)

var globalCache *cache.Cache

// sourceYahoo is the provenance tag for data this package caches (Yahoo Finance).
const sourceYahoo = "yahoo"

// SetCache wires a DuckDB cache into the yfinance package for transparent
// price/fundamentals caching. Also sets the global cache singleton.
func SetCache(c *cache.Cache) {
	globalCache = c
	cache.SetGlobal(c)
}

// GetCache removed (Phase 10a): had zero callers. Non-yfinance code uses cache.GetDB().

func getCache() *cache.Cache {
	if globalCache != nil {
		return globalCache
	}
	return cache.GetDB()
}

func checkPriceCache(ctx context.Context, ticker, rangeKey string) (*HistoricalData, bool) {
	c := getCache()
	if c == nil {
		return nil, false
	}
	records, fresh, err := c.GetPrices(ctx, ticker, rangeKey)
	if err != nil || !fresh || len(records) == 0 {
		return nil, false
	}
	hist := &HistoricalData{
		Timestamps: make([]int64, len(records)),
		Closes:     make([]float64, len(records)),
		Opens:      make([]float64, len(records)),
		Volumes:    make([]float64, len(records)),
	}
	for i, r := range records {
		hist.Timestamps[i] = r.Timestamp
		hist.Closes[i] = r.Close
		hist.Opens[i] = r.Open
		hist.Volumes[i] = r.Volume
	}
	return hist, true
}

func storePriceCache(ctx context.Context, ticker, rangeKey string, hist *HistoricalData) {
	c := getCache()
	if c == nil || hist == nil {
		return
	}
	records := make([]cache.PriceRecord, len(hist.Timestamps))
	for i, ts := range hist.Timestamps {
		records[i] = cache.PriceRecord{
			Timestamp: ts,
			Close:     hist.Closes[i],
			Open:      hist.Opens[i],
			Volume:    hist.Volumes[i],
			Source:    sourceYahoo,
		}
	}
	_ = c.StorePrices(ctx, ticker, rangeKey, records)
}

func checkDateRangeCache(ctx context.Context, ticker string, from, to time.Time) (*HistoricalData, bool) {
	c := getCache()
	if c == nil {
		return nil, false
	}
	records, fresh, err := c.GetPricesByDateRange(ctx, ticker, from, to)
	if err != nil || !fresh || len(records) == 0 {
		return nil, false
	}
	hist := &HistoricalData{
		Timestamps: make([]int64, len(records)),
		Closes:     make([]float64, len(records)),
		Opens:      make([]float64, len(records)),
		Volumes:    make([]float64, len(records)),
	}
	for i, r := range records {
		hist.Timestamps[i] = r.Timestamp
		hist.Closes[i] = r.Close
		hist.Opens[i] = r.Open
		hist.Volumes[i] = r.Volume
	}
	return hist, true
}

func storeDateRangeCache(ctx context.Context, ticker string, from, to time.Time, hist *HistoricalData) {
	c := getCache()
	if c == nil || hist == nil {
		return
	}
	records := make([]cache.PriceRecord, len(hist.Timestamps))
	for i, ts := range hist.Timestamps {
		records[i] = cache.PriceRecord{
			Timestamp: ts,
			Close:     hist.Closes[i],
			Open:      hist.Opens[i],
			Volume:    hist.Volumes[i],
			Source:    sourceYahoo,
		}
	}
	_ = c.StorePricesByDateRange(ctx, ticker, from, to, records)
}

func checkFundamentalsCache(ctx context.Context, ticker string) (*Fundamentals, time.Time, bool) {
	c := getCache()
	if c == nil {
		return nil, time.Time{}, false
	}
	data, fetchedAt, fresh, err := c.GetFundamentalsJSONWithTime(ctx, ticker)
	if err != nil || !fresh {
		return nil, time.Time{}, false
	}
	var f Fundamentals
	if json.Unmarshal(data, &f) != nil {
		return nil, time.Time{}, false
	}
	return &f, fetchedAt, true
}

func loadCachedFundamentalsAnyAge(ctx context.Context, ticker string) *Fundamentals {
	c := getCache()
	if c == nil {
		return nil
	}
	data, _, _, err := c.GetFundamentalsJSONWithTime(ctx, ticker)
	if err != nil || len(data) == 0 {
		return nil
	}
	var f Fundamentals
	if json.Unmarshal(data, &f) != nil {
		return nil
	}
	return &f
}

func storeFundamentalsCache(ctx context.Context, ticker string, f *Fundamentals) {
	c := getCache()
	if c == nil || f == nil {
		return
	}
	data, err := json.Marshal(f)
	if err != nil {
		return
	}
	_ = c.StoreFundamentalsJSON(ctx, ticker, data, sourceYahoo)
}

// StoreFundamentalsCache stores or updates a ticker's fundamentals JSON in the persistent DuckDB cache.
func StoreFundamentalsCache(ctx context.Context, ticker string, f *Fundamentals) {
	storeFundamentalsCache(ctx, ticker, f)
}

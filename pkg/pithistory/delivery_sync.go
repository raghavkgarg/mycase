package pithistory

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/raghavkgarg/mycase/pkg/stockpicker"
	"github.com/raghavkgarg/mycase/pkg/yfinance"
)

// Known structural exemptions that do not have standard equity delivery reports on NSE (REITs / InvITs).
var deliveryExemptions = map[string]bool{
	"NSE:BAGMANE": true,
	"NSE:BIRET":   true,
	"NSE:EMBASSY": true,
}

// SyncStaleDeliveryData detects tickers in a PIT snapshot whose delivery date is older than asOfDate,
// batch-fetches their latest delivery series from NSE, updates the fundamentals table in DuckDB,
// recomputes delivery delta in pit_candidate_scores, updates snapshots on disk,
// and refreshes the data health audit.
func (p *DB) SyncStaleDeliveryData(ctx context.Context, asOfDate, indexName string) (int, error) {
	if asOfDate == "" {
		row := p.db.QueryRowContext(ctx, "SELECT COALESCE(STRFTIME(MAX(as_of_date), '%Y-%m-%d'), '') FROM pit_runs WHERE index_name = ?", indexName)
		_ = row.Scan(&asOfDate)
		if asOfDate == "" {
			asOfDate = time.Now().Format("2006-01-02")
		}
	}

	// 1. Query for stale candidates (ignoring permanent REIT exemptions)
	query := `
WITH t_deliv AS (
    SELECT 
        c.ticker, 
        json_extract_string(f.raw_json, '$.DeliveryDate') as d_date
    FROM v_pit_candidate_scores c
    LEFT JOIN fundamentals f ON c.ticker = f.ticker
    WHERE c.as_of_date = ? AND c.index_name = ?
)
SELECT DISTINCT ticker 
FROM t_deliv 
WHERE (d_date IS NULL OR d_date < ?)
ORDER BY ticker;
`
	rows, err := p.db.QueryContext(ctx, query, asOfDate, indexName, asOfDate)
	if err != nil {
		return 0, fmt.Errorf("query stale delivery tickers: %w", err)
	}
	defer rows.Close()

	var staleTickers []string
	for rows.Next() {
		var t string
		if err := rows.Scan(&t); err == nil {
			if !deliveryExemptions[t] {
				staleTickers = append(staleTickers, t)
			}
		}
	}

	if len(staleTickers) == 0 {
		fmt.Printf("✓ All candidates in %s are already delivery-aligned for %s (0 stale). Nothing to sync.\n", indexName, asOfDate)
		return 0, nil
	}

	fmt.Printf("📦 Detected %d stale delivery candidates for %s (As-Of: %s). Syncing from NSE...\n", len(staleTickers), indexName, asOfDate)
	slog.InfoContext(ctx, "pit.delivery_sync_start", "count", len(staleTickers), "as_of", asOfDate, "index", indexName)

	// 2. Batch-fetch from NSE via Python script
	delSeries, err := yfinance.FetchNselibDeliveryDataSeriesForDate(ctx, staleTickers, asOfDate)
	if err != nil {
		return 0, fmt.Errorf("fetch delivery data: %w", err)
	}

	ist := time.FixedZone("IST", 5*3600+30*60)
	settledDate := time.Now().In(ist)
	if pt, err := time.Parse("2006-01-02", asOfDate); err == nil {
		settledDate = time.Date(pt.Year(), pt.Month(), pt.Day(), 16, 0, 0, 0, ist)
	}

	updatedCount := 0
	for _, t := range staleTickers {
		cleanSym := strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(t, "NSE:"), "BSE:"), ".NS")
		var series []yfinance.NSEDeliveryRecord
		if s, ok := delSeries[t]; ok {
			series = s
		} else if s, ok := delSeries[cleanSym]; ok {
			series = s
		}

		if len(series) == 0 {
			continue
		}

		// Verify that retrieved series is actually aligned to or past asOfDate
		if series[0].Date < asOfDate {
			slog.WarnContext(ctx, "pit.delivery_behind_as_of", "ticker", t, "series_date", series[0].Date, "as_of", asOfDate)
			continue
		}

		// Read existing fundamentals
		var rawJSON string
		err := p.db.QueryRowContext(ctx, "SELECT raw_json FROM fundamentals WHERE ticker = ?", t).Scan(&rawJSON)
		if err != nil {
			continue
		}

		var f yfinance.Fundamentals
		if err := json.Unmarshal([]byte(rawJSON), &f); err != nil {
			continue
		}

		f.DeliveryHistory = series
		f.DeliveryDate = series[0].Date
		f.DeliveryPct = series[0].DeliveryPct
		f.DeliverableQty = series[0].DeliverableQty

		newJSON, err := json.Marshal(f)
		if err != nil {
			continue
		}

		nowSec := time.Now().Unix()
		_, err = p.db.ExecContext(ctx, "UPDATE fundamentals SET raw_json = ?, fetched_at = ? WHERE ticker = ?", string(newJSON), nowSec, t)
		if err != nil {
			continue
		}
		updatedCount++

		// Recompute and update delivery delta in candidate scores
		if delivDelta, _, _, dErr := yfinance.GetDeliveryDelta(series, settledDate, 0); dErr == nil {
			_, _ = p.db.ExecContext(ctx, "UPDATE pit_candidate_scores SET delivery_delta = ? WHERE ticker = ? AND as_of_date = ?", delivDelta, t, asOfDate)
		}
	}

	// 3. Update snapshots on disk if present
	cleanIndex := strings.NewReplacer(",", "_", " ", "_", "^", "").Replace(indexName)
	snapFiles, _ := filepath.Glob(filepath.Join(stockpicker.PITSnapshotDir, fmt.Sprintf("%s_*_%s.json", cleanIndex, asOfDate)))
	for _, snapPath := range snapFiles {
		if data, err := os.ReadFile(snapPath); err == nil {
			var snap stockpicker.PITRunSnapshot
			if err := json.Unmarshal(data, &snap); err == nil {
				changed := false
				for _, t := range staleTickers {
					if c, ok := snap.Candidates[t]; ok {
						cleanSym := strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(t, "NSE:"), "BSE:"), ".NS")
						var series []yfinance.NSEDeliveryRecord
						if s, ok := delSeries[t]; ok {
							series = s
						} else if s, ok := delSeries[cleanSym]; ok {
							series = s
						}
						if len(series) > 0 {
							if delivDelta, _, _, dErr := yfinance.GetDeliveryDelta(series, settledDate, 0); dErr == nil {
								c.DeliveryDelta = delivDelta
								snap.Candidates[t] = c
								changed = true
							}
						}
					}
				}
				if changed {
					if b, err := json.MarshalIndent(snap, "", "  "); err == nil {
						_ = os.WriteFile(snapPath, b, 0644)
					}
				}
			}
		}
	}

	// 4. Recompute data health for all methods on that date
	p.refreshDataHealth(ctx, asOfDate, indexName)

	fmt.Printf("✅ Successfully synced %d / %d delivery series for %s. Database and data health updated.\n", updatedCount, len(staleTickers), asOfDate)
	return updatedCount, nil
}

func (p *DB) refreshDataHealth(ctx context.Context, asOfDate, indexName string) {
	var methods []string
	if methodRows, err := p.db.QueryContext(ctx, "SELECT DISTINCT method FROM pit_runs WHERE as_of_date = ? AND index_name = ?", asOfDate, indexName); err == nil && methodRows != nil {
		for methodRows.Next() {
			var m string
			if err := methodRows.Scan(&m); err == nil && m != "" {
				methods = append(methods, m)
			}
		}
		methodRows.Close()
	}

	if len(methods) > 0 {
		var prevDate string
		_ = p.db.QueryRowContext(ctx, "SELECT as_of_date::VARCHAR FROM pit_runs WHERE as_of_date < ? AND index_name = ? ORDER BY as_of_date DESC LIMIT 1", asOfDate, indexName).Scan(&prevDate)
		for _, m := range methods {
			if rep, err := p.AuditDataHealth(ctx, asOfDate, prevDate, indexName, m); err == nil {
				_ = p.SaveDataHealth(ctx, rep)
			}
		}
	}
}

// HealStalePricesFromDelivery backfills missing settled OHLCV bars in DuckDB's prices
// table from NSE's official Bhavcopy / delivery cache (data/cache/delivery/*.json)
// when Yahoo Finance drops or returns null for a recent bar.
func (p *DB) HealStalePricesFromDelivery(ctx context.Context, asOfDate, indexName string) (int, error) {
	if asOfDate == "" {
		row := p.db.QueryRowContext(ctx, "SELECT COALESCE(STRFTIME(MAX(as_of_date), '%Y-%m-%d'), '') FROM pit_runs WHERE index_name = ?", indexName)
		_ = row.Scan(&asOfDate)
		if asOfDate == "" {
			asOfDate = time.Now().Format("2006-01-02")
		}
	}

	query := `
WITH t_prices AS (
    SELECT c.ticker, COALESCE(STRFTIME(MAX(p.date), '%Y-%m-%d'), '') as max_d
    FROM v_pit_candidate_scores c
    LEFT JOIN prices p ON c.ticker = p.ticker AND p.date <= ?
    WHERE c.as_of_date = ? AND c.index_name = ?
    GROUP BY c.ticker
)
SELECT ticker, max_d
FROM t_prices
WHERE max_d = '' OR max_d < ?
ORDER BY ticker;
`
	rows, err := p.db.QueryContext(ctx, query, asOfDate, asOfDate, indexName, asOfDate)
	if err != nil {
		return 0, fmt.Errorf("query stale price tickers: %w", err)
	}
	defer rows.Close()

	type staleItem struct {
		ticker  string
		maxDate string
	}
	var stale []staleItem
	for rows.Next() {
		var it staleItem
		if err := rows.Scan(&it.ticker, &it.maxDate); err == nil {
			if !deliveryExemptions[it.ticker] {
				stale = append(stale, it)
			}
		}
	}
	rows.Close()

	// Ensure cash-sweep ETF NSE:LIQUIDCASE is also healed from NSE bhavcopy for LiqRel (§D2/§D4/§D6)
	if !strings.EqualFold(indexName, "sp500") {
		var lcMax string
		_ = p.db.QueryRowContext(ctx, `SELECT COALESCE(STRFTIME(MAX(date), '%Y-%m-%d'), '') FROM prices WHERE ticker = 'NSE:LIQUIDCASE' AND date <= ?`, asOfDate).Scan(&lcMax)
		if lcMax == "" || lcMax < asOfDate {
			stale = append(stale, staleItem{ticker: "NSE:LIQUIDCASE", maxDate: lcMax})
		}
	}

	if len(stale) == 0 {
		return 0, nil
	}

	healedCount := 0
	for _, it := range stale {
		byDate := yfinance.LoadCachedDeliveryByDate(it.ticker)
		if len(byDate) == 0 {
			continue
		}
		inserted := false
		for dStr, rec := range byDate {
			if dStr <= it.maxDate || dStr > asOfDate || rec.ClosePrice <= 0 {
				continue
			}
			dt, pErr := time.Parse("2006-01-02", dStr)
			if pErr != nil {
				continue
			}
			// NSE 09:15 IST open = 03:45 UTC (matches Yahoo Finance daily bar timestamps)
			ts := time.Date(dt.Year(), dt.Month(), dt.Day(), 3, 45, 0, 0, time.UTC).Unix()
			_, execErr := p.db.ExecContext(ctx, `
				INSERT INTO prices (ticker, date, ts, close, open, volume, source)
				VALUES (?, ?, ?, ?, ?, ?, 'nse_bhavcopy')
				ON CONFLICT (ticker, date) DO UPDATE SET
					ts = EXCLUDED.ts, close = EXCLUDED.close,
					open = EXCLUDED.open, volume = EXCLUDED.volume, source = EXCLUDED.source`,
				it.ticker, dStr, ts, rec.ClosePrice, rec.OpenPrice, rec.TotalTradedQty,
			)
			if execErr == nil {
				inserted = true
			}
		}
		if inserted {
			healedCount++
		}
	}

	if healedCount > 0 {
		slog.InfoContext(ctx, "pit.prices_healed_from_bhavcopy", "count", healedCount, "stale_checked", len(stale), "as_of", asOfDate, "index", indexName)
		p.refreshDataHealth(ctx, asOfDate, indexName)
	}
	return healedCount, nil
}

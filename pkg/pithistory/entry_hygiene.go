package pithistory

import (
	"context"
	"fmt"
	"strings"

	"github.com/raghavkgarg/mycase/pkg/stockpicker"
)

// MaxEntryPivotZ is the upper pivot Z-score threshold for new entries,
// matching the PIVOT-OVEREXTENDED boundary in AttributeScoreShift.
const MaxEntryPivotZ = stockpicker.MaxEntryPivotZ

// EntryOverextStatus captures the T0 pivot extension check for a candidate entry.
type EntryOverextStatus struct {
	Ticker       string  `json:"ticker"`
	PivotZ       float64 `json:"pivot_z"`
	Overextended bool    `json:"overextended"`
}

// IsPivotOverextended evaluates whether (close - sma20) / atr10 exceeds MaxEntryPivotZ.
// Fails open (0, false) if close <= 0, sma20 <= 0, or atr10 <= 0.
func IsPivotOverextended(close, sma20, atr10 float64) (float64, bool) {
	return stockpicker.IsPivotOverextended(close, sma20, atr10)
}

// EvaluateEntryOverextension computes T0 pivot Z-scores for the given tickers at asOfDate
// using the canonical 20-day SMA / 10-day ATR window on prices.
// Tickers with insufficient price history (atr10 <= 0 or sma20 <= 0) fail open.
func (p *DB) EvaluateEntryOverextension(ctx context.Context, asOfDate string, tickers []string) map[string]EntryOverextStatus {
	out := make(map[string]EntryOverextStatus)
	if p == nil || p.db == nil || asOfDate == "" || len(tickers) == 0 {
		return out
	}

	seen := make(map[string]bool, len(tickers))
	unique := make([]string, 0, len(tickers))
	for _, t := range tickers {
		if t != "" && !seen[t] {
			seen[t] = true
			unique = append(unique, t)
		}
	}
	if len(unique) == 0 {
		return out
	}

	placeholders := make([]string, len(unique))
	args := make([]any, 0, len(unique)+2)
	args = append(args, asOfDate)
	for i, t := range unique {
		placeholders[i] = "?"
		args = append(args, t)
	}
	args = append(args, asOfDate)

	query := fmt.Sprintf(`
WITH p_lag AS (
	SELECT ticker, date, close,
	       LAG(close, 1) OVER (PARTITION BY ticker ORDER BY date) AS prev_close
	FROM prices
	WHERE date <= ? AND ticker IN (%s)
),
p_window AS (
	SELECT ticker, date, close,
	       AVG(close) OVER (PARTITION BY ticker ORDER BY date ROWS BETWEEN 19 PRECEDING AND CURRENT ROW) AS sma20,
	       AVG(ABS(close - prev_close)) OVER (PARTITION BY ticker ORDER BY date ROWS BETWEEN 9 PRECEDING AND CURRENT ROW) AS atr10
	FROM p_lag
)
SELECT ticker, COALESCE(close, 0.0), COALESCE(sma20, 0.0), COALESCE(atr10, 0.0)
FROM p_window
WHERE date = ?;
`, strings.Join(placeholders, ","))

	rows, err := p.db.QueryContext(ctx, query, args...)
	if err != nil {
		return out
	}
	defer rows.Close()

	for rows.Next() {
		var ticker string
		var closePx, sma20, atr10 float64
		if err := rows.Scan(&ticker, &closePx, &sma20, &atr10); err == nil {
			z, over := IsPivotOverextended(closePx, sma20, atr10)
			out[ticker] = EntryOverextStatus{
				Ticker:       ticker,
				PivotZ:       z,
				Overextended: over,
			}
		}
	}
	return out
}

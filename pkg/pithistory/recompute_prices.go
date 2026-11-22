package pithistory

import (
	"context"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/raghavkgarg/mycase/pkg/yfinance"
)

// PriceRecomputeResult summarizes changes from a price-only PIT recomputation.
type PriceRecomputeResult struct {
	ScannedRows    int
	UpdatedMetrics int
	RescoredRows   int64
	DryRun         bool
}

type historicalPriceSeries struct {
	timestamps []int64
	opens      []float64
	closes     []float64
	dates      []string
}

func (s *historicalPriceSeries) sliceUpTo(asOfDate string) ([]int64, []float64, []float64) {
	if s == nil || len(s.dates) == 0 {
		return nil, nil, nil
	}
	cut := len(s.dates)
	for cut > 0 && s.dates[cut-1] > asOfDate {
		cut--
	}
	return s.timestamps[:cut], s.opens[:cut], s.closes[:cut]
}

// RecomputePriceDerivedMetrics recomputes composite_rs (via CalculateCompositeRSAligned),
// vcp_ratio (via CalculateVCPTightness), and raw_score / effective_score strictly from
// cached prices with date <= as_of_date, leaving passed_stage1 and fundamentals untouched.
func (p *DB) RecomputePriceDerivedMetrics(ctx context.Context, indexName, method, benchSym, sinceDate string, dryRun bool) (*PriceRecomputeResult, error) {
	cleanIndex := NormalizeIndexName(indexName)
	if benchSym == "" {
		benchSym = "^NSEI"
		if strings.Contains(strings.ToLower(cleanIndex), "us") || strings.Contains(strings.ToLower(cleanIndex), "sp500") || strings.Contains(strings.ToLower(cleanIndex), "nasdaq") {
			benchSym = "^GSPC"
		}
	}

	// Load benchmark series ordered ascending cleanly from prices.
	benchSeries, err := p.loadPriceSeriesForTicker(ctx, benchSym)
	if err != nil || len(benchSeries.closes) < 2 {
		return nil, fmt.Errorf("benchmark %s prices unavailable in DB: %w", benchSym, err)
	}

	conds := []string{"(index_name = ? OR index_name = ?)", "method = ?", "passed_stage1 = true", "COALESCE(data_fetch_failed, false) = false"}
	args := []any{cleanIndex, indexName, method}
	if sinceDate != "" {
		conds = append(conds, "as_of_date >= ?")
		args = append(args, sinceDate)
	}

	q := fmt.Sprintf(`
		SELECT as_of_date::VARCHAR, index_name, ticker, composite_rs, vcp_ratio
		FROM pit_candidate_scores
		WHERE %s
		ORDER BY ticker ASC, as_of_date ASC
	`, strings.Join(conds, " AND "))

	rows, err := p.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("querying candidates for price recompute: %w", err)
	}

	type candidateRow struct {
		asOfDate string
		idx      string
		ticker   string
		oldRS    float64
		oldVCP   float64
	}
	var candidates []candidateRow
	for rows.Next() {
		var r candidateRow
		if err := rows.Scan(&r.asOfDate, &r.idx, &r.ticker, &r.oldRS, &r.oldVCP); err != nil {
			rows.Close()
			return nil, fmt.Errorf("scan score row: %w", err)
		}
		candidates = append(candidates, r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	// Close cursor before issuing per-ticker price queries on single-conn DBs (DuckDB).
	rows.Close()

	type rowUpdate struct {
		asOfDate string
		idx      string
		ticker   string
		compRS   float64
		vcp      float64
	}
	var updates []rowUpdate
	res := &PriceRecomputeResult{DryRun: dryRun, ScannedRows: len(candidates)}
	seriesCache := make(map[string]*historicalPriceSeries)

	for _, c := range candidates {
		ser, ok := seriesCache[c.ticker]
		if !ok {
			loaded, lErr := p.loadPriceSeriesForTicker(ctx, c.ticker)
			if lErr == nil {
				ser = loaded
			}
			seriesCache[c.ticker] = ser
		}
		if ser == nil {
			continue
		}

		// Strict AsOfDate gate: only inspect stock & benchmark bars with date <= c.asOfDate.
		sTS, sOpens, sCloses := ser.sliceUpTo(c.asOfDate)
		bTS, _, bCloses := benchSeries.sliceUpTo(c.asOfDate)
		if len(sCloses) < 60 || len(bCloses) < 2 {
			continue
		}

		newRS, _, _, _ := yfinance.CalculateCompositeRSAligned(sCloses, sTS, bCloses, bTS, c.ticker)
		newVCP, _ := yfinance.CalculateVCPTightness(sCloses, sOpens)
		if math.Abs(newRS-c.oldRS) > 1e-4 || math.Abs(newVCP-c.oldVCP) > 1e-4 {
			updates = append(updates, rowUpdate{
				asOfDate: c.asOfDate,
				idx:      c.idx,
				ticker:   c.ticker,
				compRS:   newRS,
				vcp:      newVCP,
			})
		}
	}

	res.UpdatedMetrics = len(updates)
	if dryRun {
		return res, nil
	}

	if len(updates) > 0 {
		tx, err := p.db.BeginTx(ctx, nil)
		if err != nil {
			return nil, err
		}
		defer tx.Rollback()

		stmt, err := tx.PrepareContext(ctx, `
		UPDATE pit_candidate_scores
		SET composite_rs = ?, vcp_ratio = ?
		WHERE as_of_date = ? AND index_name = ? AND method = ? AND ticker = ?
	`)
		if err != nil {
			return nil, err
		}
		defer stmt.Close()

		for _, u := range updates {
			if _, err := stmt.ExecContext(ctx, u.compRS, u.vcp, u.asOfDate, u.idx, method, u.ticker); err != nil {
				return nil, fmt.Errorf("update %s on %s: %w", u.ticker, u.asOfDate, err)
			}
		}
		if err := tx.Commit(); err != nil {
			return nil, err
		}

		rescored, err := p.RecomputeHistoricalScores(ctx, indexName, method)
		if err != nil {
			return nil, err
		}
		res.RescoredRows = rescored
	}

	// Synchronize 5D Score Smoothing, ScoreAccel, and effective_score (= smoothed * R_regime).
	syncedRows, err := p.SyncSmoothedAndAccelScores(ctx)
	if err != nil {
		return nil, fmt.Errorf("sync smoothed scores: %w", err)
	}
	if res.RescoredRows == 0 && syncedRows > 0 {
		res.RescoredRows = syncedRows
	}

	return res, nil
}

func (p *DB) loadPriceSeriesForTicker(ctx context.Context, ticker string) (*historicalPriceSeries, error) {
	rows, err := p.db.QueryContext(ctx, `
		SELECT date::VARCHAR, COALESCE(ts, 0), COALESCE(open, close), close
		FROM prices
		WHERE ticker = ? AND close > 0
		ORDER BY date ASC
	`, ticker)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	ser := &historicalPriceSeries{}
	for rows.Next() {
		var dt string
		var ts int64
		var op, cl float64
		if err := rows.Scan(&dt, &ts, &op, &cl); err != nil {
			return nil, err
		}
		if ts == 0 {
			if parsed, pErr := time.Parse("2006-01-02", dt); pErr == nil {
				ts = parsed.Add(9 * time.Hour).Unix()
			}
		}
		ser.dates = append(ser.dates, dt)
		ser.timestamps = append(ser.timestamps, ts)
		ser.opens = append(ser.opens, op)
		ser.closes = append(ser.closes, cl)
	}
	return ser, rows.Err()
}

package pithistory

import (
	"context"
	"database/sql"
	"time"
)

// PEADCandidate represents a price gainer evaluated for PEAD entry.
type PEADCandidate struct {
	Ticker    string
	PrevClose float64
	CurrClose float64
	GainPct   float64
	EarnInfo  string
}

// FetchSMA200 computes the 200-day Simple Moving Average from prices for a ticker on or before asOf.
func FetchSMA200(ctx context.Context, db *sql.DB, ticker, asOf string) (float64, error) {
	query := `
		SELECT AVG(close)
		FROM (
			SELECT close 
			FROM prices 
			WHERE ticker = ? AND date <= ? 
			ORDER BY date DESC 
			LIMIT 200
		)
	`
	var sma200 sql.NullFloat64
	err := db.QueryRowContext(ctx, query, ticker, asOf).Scan(&sma200)
	if err != nil || !sma200.Valid {
		return 0, err
	}
	return sma200.Float64, nil
}

// UpsertPEADEntries evaluates daily gainers and registers qualified post-earnings breakout episodes.
func UpsertPEADEntries(ctx context.Context, db *sql.DB, asOf string, candidates []PEADCandidate) error {
	asOfTime, err := time.Parse("2006-01-02", asOf)
	if err != nil {
		return err
	}

	for _, c := range candidates {
		// 1. Minimum gap threshold: +8.0%
		if c.GainPct < 8.0 {
			continue
		}
		// 2. Earnings event confirmation
		if !IsEarningsEvent(c.EarnInfo, asOfTime) {
			continue
		}
		// 3. Compute 200-Day SMA
		sma200, err := FetchSMA200(ctx, db, c.Ticker, asOf)
		if err != nil || sma200 <= 0 {
			continue
		}
		// Must close above 200-Day SMA on entry day
		if c.CurrClose < sma200 {
			continue
		}

		smaCross := c.PrevClose < sma200 && c.CurrClose >= sma200

		query := `
			INSERT INTO pead_episodes (
				ticker, entry_date, gap_pct, entry_price, sma200_at_entry, sma200_cross, earn_info, status
			) VALUES (?, ?, ?, ?, ?, ?, ?, 'TRACKING')
			ON CONFLICT (ticker, entry_date) DO NOTHING;
		`
		_, _ = db.ExecContext(ctx, query, c.Ticker, asOf, c.GainPct, c.CurrClose, sma200, smaCross, c.EarnInfo)
	}
	return nil
}

// AdvancePEADEpisodes evaluates state transitions for all active TRACKING episodes.
func AdvancePEADEpisodes(ctx context.Context, db *sql.DB, asOf, indexName, method string) error {
	rows, err := db.QueryContext(ctx, `
		SELECT p.ticker, CAST(p.entry_date AS VARCHAR), p.entry_price 
		FROM pead_episodes p 
		WHERE p.status = 'TRACKING'
	`)
	if err != nil {
		return err
	}
	defer rows.Close()

	type activeEp struct {
		ticker     string
		entryDate  string
		entryPrice float64
	}
	var active []activeEp
	for rows.Next() {
		var ep activeEp
		if err := rows.Scan(&ep.ticker, &ep.entryDate, &ep.entryPrice); err == nil {
			active = append(active, ep)
		}
	}
	rows.Close()

	for _, ep := range active {
		// 1. Calculate trading days elapsed using canonical trading_days table
		var sessionsElapsed int
		var seqDiff sql.NullInt64
		err := db.QueryRowContext(ctx, `
			SELECT (
				(SELECT seq FROM trading_days WHERE d = ?) - 
				(SELECT seq FROM trading_days WHERE d = ?)
			)
		`, asOf, ep.entryDate).Scan(&seqDiff)
		if err == nil && seqDiff.Valid {
			sessionsElapsed = int(seqDiff.Int64)
		} else {
			// Fallback: estimate trading days if trading_days not seeded
			tEntry, _ := time.Parse("2006-01-02", ep.entryDate)
			tAsOf, _ := time.Parse("2006-01-02", asOf)
			sessionsElapsed = int(tAsOf.Sub(tEntry).Hours() / 24.0)
		}

		// 2. Fetch current session price and 200-SMA directly from prices
		var currClose sql.NullFloat64
		_ = db.QueryRowContext(ctx, `SELECT close FROM prices WHERE ticker = ? AND date = ?`, ep.ticker, asOf).Scan(&currClose)
		if !currClose.Valid || currClose.Float64 <= 0 {
			continue // No price bar today (e.g. trading suspended)
		}
		sma200, _ := FetchSMA200(ctx, db, ep.ticker, asOf)

		// State Transition 1: Invalidation (Price breaks below 200-SMA)
		if sma200 > 0 && currClose.Float64 < sma200 {
			_, _ = db.ExecContext(ctx, `
				UPDATE pead_episodes 
				SET status = 'INVALIDATED', invalidated_date = ?, updated_at = CURRENT_TIMESTAMP
				WHERE ticker = ? AND entry_date = ?
			`, asOf, ep.ticker, ep.entryDate)
			continue
		}

		// 3. Fetch candidate metrics from v_pit_candidate_scores (only for survivors of SMA test)
		var vcpRatio, delivDelta, rawScore sql.NullFloat64
		_ = db.QueryRowContext(ctx, `
			SELECT vcp_ratio, delivery_delta, raw_score
			FROM v_pit_candidate_scores
			WHERE ticker = ? AND as_of_date = ? AND index_name = ? AND method = ?
		`, ep.ticker, asOf, indexName, method).Scan(&vcpRatio, &delivDelta, &rawScore)

		// State Transition 2: Graduation (Tightened: VCP <= 0.65 & Institutional Deliv >= +4.0% & Price >= SMA200)
		if vcpRatio.Valid && delivDelta.Valid && vcpRatio.Float64 <= 0.65 && delivDelta.Float64 >= 0.04 && currClose.Float64 >= sma200 {
			rawVal := 0.0
			if rawScore.Valid {
				rawVal = rawScore.Float64
			}
			_, _ = db.ExecContext(ctx, `
				UPDATE pead_episodes 
				SET status = 'GRADUATED', graduated_date = ?, graduated_score = ?, updated_at = CURRENT_TIMESTAMP
				WHERE ticker = ? AND entry_date = ?
			`, asOf, rawVal, ep.ticker, ep.entryDate)
			continue
		}

		// State Transition 3: Expiration (> 21 trading sessions)
		if sessionsElapsed > 21 {
			_, _ = db.ExecContext(ctx, `
				UPDATE pead_episodes 
				SET status = 'EXPIRED', expired_date = ?, updated_at = CURRENT_TIMESTAMP
				WHERE ticker = ? AND entry_date = ?
			`, asOf, ep.ticker, ep.entryDate)
			continue
		}
	}

	return nil
}

// UpsertPEADEntries wraps the package function on *DB.
func (p *DB) UpsertPEADEntries(ctx context.Context, asOf string, candidates []PEADCandidate) error {
	return UpsertPEADEntries(ctx, p.db, asOf, candidates)
}

// AdvancePEADEpisodes wraps the package function on *DB.
func (p *DB) AdvancePEADEpisodes(ctx context.Context, asOf, indexName, method string) error {
	return AdvancePEADEpisodes(ctx, p.db, asOf, indexName, method)
}

// BackfillPEADEpisodes iterates chronologically through all historical PIT runs to discover
// and advance PEAD episodes across the entire historical sequence.
func (p *DB) BackfillPEADEpisodes(ctx context.Context, indexName, method string) error {
	indexName = NormalizeIndexName(indexName)
	rows, err := p.db.QueryContext(ctx, `
		SELECT DISTINCT CAST(as_of_date AS VARCHAR)
		FROM pit_runs
		WHERE index_name = ? AND method = ?
		ORDER BY as_of_date ASC
	`, indexName, method)
	if err != nil {
		return err
	}
	defer rows.Close()

	var dates []string
	for rows.Next() {
		var d string
		if err := rows.Scan(&d); err == nil {
			dates = append(dates, d[:10])
		}
	}
	if len(dates) == 0 {
		return nil
	}

	for i, dateStr := range dates {
		// 1. Advance existing episodes
		_ = p.AdvancePEADEpisodes(ctx, dateStr, indexName, method)

		// 2. Discover new gainers on this date compared to previous session
		if i == 0 {
			continue
		}
		prevDate := dates[i-1]

		gainersQuery := `
			WITH ntm AS (
				SELECT DISTINCT ticker FROM v_pit_candidate_scores WHERE index_name = ?
			),
			curr AS (
				SELECT ticker, close as curr_close FROM prices WHERE date = ?
			),
			prev AS (
				SELECT ticker, close as prev_close FROM prices WHERE date = ?
			)
			SELECT 
				ntm.ticker,
				prev.prev_close,
				curr.curr_close,
				ROUND(((curr.curr_close - prev.prev_close) / prev.prev_close) * 100.0, 2) AS pct_gain,
				COALESCE(json_extract_string(f.raw_json, '$.ResultPrevComing'), '') AS earn_info
			FROM ntm
			JOIN curr ON ntm.ticker = curr.ticker
			JOIN prev ON ntm.ticker = prev.ticker
			LEFT JOIN fundamentals f ON ntm.ticker = f.ticker
			WHERE prev.prev_close > 0 AND ((curr.curr_close - prev.prev_close) / prev.prev_close) >= 0.08;
		`
		gRows, err := p.db.QueryContext(ctx, gainersQuery, indexName, dateStr, prevDate)
		if err != nil {
			continue
		}

		var candidates []PEADCandidate
		for gRows.Next() {
			var cand PEADCandidate
			if err := gRows.Scan(&cand.Ticker, &cand.PrevClose, &cand.CurrClose, &cand.GainPct, &cand.EarnInfo); err == nil {
				candidates = append(candidates, cand)
			}
		}
		gRows.Close()

		if len(candidates) > 0 {
			_ = p.UpsertPEADEntries(ctx, dateStr, candidates)
		}
	}

	return nil
}


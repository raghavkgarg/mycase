package cache

import (
	"context"
	"fmt"
	"strings"
)

// DefaultPriceSpikeThreshold flags single-session absolute returns above 40%.
const DefaultPriceSpikeThreshold = 0.40

// PriceSpikeRow represents a daily bar in the prices table whose 1-day return
// exceeds the configured anomaly threshold.
type PriceSpikeRow struct {
	Ticker           string
	Date             string
	PrevClose        float64
	Open             float64
	Close            float64
	Volume           float64
	ReturnPct        float64
	Source           string
	IsZeroVolPhantom bool
}

// PriceSpikeException represents a verified corporate-action or gap exception
// stored in DuckDB so known demergers/spin-offs are suppressed from spike alerts.
type PriceSpikeException struct {
	Ticker string
	Date   string
	Kind   string
	Note   string
}

// AddPriceSpikeException upserts a verified (ticker, date) price-spike exception.
func (c *Cache) AddPriceSpikeException(ctx context.Context, ticker, date, kind, note string) error {
	if ticker == "" || date == "" {
		return fmt.Errorf("price spike exception requires ticker and date")
	}
	if kind == "" {
		kind = "DEMERGER"
	}
	_, err := c.db.ExecContext(ctx, `
		INSERT INTO price_spike_exceptions (ticker, date, kind, note)
		VALUES (?, CAST(? AS DATE), ?, ?)
		ON CONFLICT (ticker, date) DO UPDATE SET
			kind = EXCLUDED.kind,
			note = EXCLUDED.note
	`, ticker, date, kind, note)
	if err != nil {
		return fmt.Errorf("upsert price spike exception (%s %s): %w", ticker, date, err)
	}
	return nil
}

// RemovePriceSpikeException deletes a stored price-spike exception by (ticker, date).
func (c *Cache) RemovePriceSpikeException(ctx context.Context, ticker, date string) error {
	_, err := c.db.ExecContext(ctx,
		`DELETE FROM price_spike_exceptions WHERE ticker = ? AND date = CAST(? AS DATE)`,
		ticker, date,
	)
	if err != nil {
		return fmt.Errorf("remove price spike exception (%s %s): %w", ticker, date, err)
	}
	return nil
}

// ListPriceSpikeExceptions returns all verified price-spike exceptions ordered newest first.
func (c *Cache) ListPriceSpikeExceptions(ctx context.Context) ([]PriceSpikeException, error) {
	rows, err := c.db.QueryContext(ctx, `
		SELECT ticker, date::VARCHAR, COALESCE(kind, 'DEMERGER'), COALESCE(note, '')
		FROM price_spike_exceptions
		ORDER BY date DESC, ticker ASC
	`)
	if err != nil {
		return nil, fmt.Errorf("list price spike exceptions: %w", err)
	}
	defer rows.Close()

	var out []PriceSpikeException
	for rows.Next() {
		var e PriceSpikeException
		if err := rows.Scan(&e.Ticker, &e.Date, &e.Kind, &e.Note); err != nil {
			return nil, fmt.Errorf("scan price spike exception: %w", err)
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// AuditPriceSpikes scans the prices table for unexempted bars where |1D return| > threshold
// (defaults to DefaultPriceSpikeThreshold when threshold <= 0).
// Optional sinceDate (YYYY-MM-DD) and tickers restrict the scan scope.
func (c *Cache) AuditPriceSpikes(ctx context.Context, threshold float64, sinceDate string, tickers ...string) ([]PriceSpikeRow, error) {
	if threshold <= 0 {
		threshold = DefaultPriceSpikeThreshold
	}

	var filters []string
	var args []any

	if len(tickers) > 0 {
		placeholders := make([]string, len(tickers))
		for i, t := range tickers {
			placeholders[i] = "?"
			args = append(args, t)
		}
		filters = append(filters, fmt.Sprintf("ticker IN (%s)", strings.Join(placeholders, ", ")))
	}

	innerWhere := ""
	if len(filters) > 0 {
		innerWhere = "WHERE " + strings.Join(filters, " AND ")
	}

	outerConds := []string{
		"e.ticker IS NULL",
		"o.prev_close > 0",
		"ABS((o.close - o.prev_close) / o.prev_close) > ?",
	}
	args = append(args, threshold)

	if sinceDate != "" {
		outerConds = append(outerConds, "o.dt >= ?")
		args = append(args, sinceDate)
	}

	query := fmt.Sprintf(`
		WITH ordered AS (
			SELECT
				ticker,
				date::VARCHAR AS dt,
				COALESCE(open, close) AS open,
				close,
				COALESCE(volume, 0) AS volume,
				COALESCE(source, '') AS source,
				LAG(close) OVER (PARTITION BY ticker ORDER BY date) AS prev_close
			FROM prices
			%s
		)
		SELECT
			o.ticker,
			o.dt,
			o.prev_close,
			o.open,
			o.close,
			o.volume,
			((o.close - o.prev_close) / o.prev_close) * 100.0 AS return_pct,
			o.source
		FROM ordered o
		LEFT JOIN price_spike_exceptions e
		  ON o.ticker = e.ticker AND o.dt = e.date::VARCHAR
		WHERE %s
		ORDER BY o.dt DESC, o.ticker ASC
	`, innerWhere, strings.Join(outerConds, " AND "))

	rows, err := c.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("audit price spikes: %w", err)
	}
	defer rows.Close()

	var out []PriceSpikeRow
	for rows.Next() {
		var r PriceSpikeRow
		if err := rows.Scan(&r.Ticker, &r.Date, &r.PrevClose, &r.Open, &r.Close, &r.Volume, &r.ReturnPct, &r.Source); err != nil {
			return nil, fmt.Errorf("scan price spike: %w", err)
		}
		r.IsZeroVolPhantom = !strings.HasPrefix(r.Ticker, "^") && r.Volume == 0
		out = append(out, r)
	}
	return out, rows.Err()
}

// SanitizeZeroVolPriceSpikes removes non-index synthetic zero-volume phantom bars
// whose close jumps more than threshold vs the preceding close (e.g. unadjusted
// holiday placeholder bars injected by upstream providers).
func (c *Cache) SanitizeZeroVolPriceSpikes(ctx context.Context, threshold float64, tickers ...string) (int64, error) {
	if threshold <= 0 {
		threshold = DefaultPriceSpikeThreshold
	}

	var args []any
	innerWhere := "WHERE ticker NOT LIKE '^%'"
	if len(tickers) > 0 {
		placeholders := make([]string, len(tickers))
		for i, t := range tickers {
			placeholders[i] = "?"
			args = append(args, t)
		}
		innerWhere += fmt.Sprintf(" AND ticker IN (%s)", strings.Join(placeholders, ", "))
	}
	args = append(args, threshold)

	findQuery := fmt.Sprintf(`
		WITH ordered AS (
			SELECT
				ticker,
				date::VARCHAR AS dt,
				close,
				COALESCE(volume, 0) AS volume,
				LAG(close) OVER (PARTITION BY ticker ORDER BY date) AS prev_close
			FROM prices
			%s
		)
		SELECT ticker, dt
		FROM ordered
		WHERE volume = 0
		  AND prev_close > 0
		  AND ABS((close - prev_close) / prev_close) > ?
		ORDER BY dt ASC, ticker ASC
	`, innerWhere)

	rows, err := c.db.QueryContext(ctx, findQuery, args...)
	if err != nil {
		return 0, fmt.Errorf("find zero-volume price spikes: %w", err)
	}
	type targetBar struct {
		ticker string
		dt     string
	}
	var targets []targetBar
	for rows.Next() {
		var b targetBar
		if err := rows.Scan(&b.ticker, &b.dt); err != nil {
			rows.Close()
			return 0, fmt.Errorf("scan zero-volume spike target: %w", err)
		}
		targets = append(targets, b)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, err
	}
	rows.Close()

	if len(targets) == 0 {
		return 0, nil
	}

	rebuiltTargets := make([][2]string, len(targets))
	for i, b := range targets {
		rebuiltTargets[i] = [2]string{b.ticker, b.dt}
	}
	// Rebuild `prices` excluding target phantom bars rather than row-by-row DELETE
	// so older DuckDB ART PK indexes ("Failed to delete all rows from index")
	// never invalidate the database handle and are healed atomically.
	return c.rebuildPricesExcluding(ctx, rebuiltTargets)
}

func (c *Cache) rebuildPricesExcluding(ctx context.Context, targets [][2]string) (int64, error) {
	conn, err := c.db.Conn(ctx)
	if err != nil {
		return 0, err
	}
	defer conn.Close()

	if _, err := conn.ExecContext(ctx, `DROP TABLE IF EXISTS _spike_targets`); err != nil {
		return 0, fmt.Errorf("drop temp spike targets: %w", err)
	}
	if _, err := conn.ExecContext(ctx, `CREATE TEMP TABLE _spike_targets (ticker VARCHAR NOT NULL, dt DATE NOT NULL)`); err != nil {
		return 0, fmt.Errorf("create temp spike targets: %w", err)
	}
	defer conn.ExecContext(ctx, `DROP TABLE IF EXISTS _spike_targets`)

	insStmt, err := conn.PrepareContext(ctx, `INSERT INTO _spike_targets VALUES (?, CAST(? AS DATE))`)
	if err != nil {
		return 0, err
	}
	for _, t := range targets {
		if _, err := insStmt.ExecContext(ctx, t[0], t[1]); err != nil {
			insStmt.Close()
			return 0, err
		}
	}
	insStmt.Close()

	if _, err := conn.ExecContext(ctx, `DROP TABLE IF EXISTS _prices_clean_backup`); err != nil {
		return 0, err
	}
	if _, err := conn.ExecContext(ctx, `
		CREATE TEMP TABLE _prices_clean_backup AS
		SELECT p.ticker, p.date, p.ts, p.close, p.open, p.volume, p.source
		FROM prices p
		LEFT JOIN _spike_targets s ON p.ticker = s.ticker AND p.date = s.dt
		WHERE s.ticker IS NULL
		QUALIFY ROW_NUMBER() OVER (PARTITION BY p.ticker, p.date ORDER BY p.ts DESC) = 1
	`); err != nil {
		return 0, fmt.Errorf("stage clean prices backup: %w", err)
	}
	defer conn.ExecContext(ctx, `DROP TABLE IF EXISTS _prices_clean_backup`)

	var beforeCount, afterCount int64
	if err := conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM prices`).Scan(&beforeCount); err != nil {
		return 0, fmt.Errorf("count original prices: %w", err)
	}
	if err := conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM _prices_clean_backup`).Scan(&afterCount); err != nil {
		return 0, fmt.Errorf("count staged clean prices: %w", err)
	}
	if beforeCount > 0 && afterCount == 0 && len(targets) < int(beforeCount) {
		return 0, fmt.Errorf("aborting prices rebuild: staged count is 0 (before=%d)", beforeCount)
	}

	// Execute DROP + CREATE + INSERT outside a multi-statement rename tx so DuckDB
	// builds a clean ART primary-key index directly from sorted rows.
	if _, err := conn.ExecContext(ctx, `DROP TABLE prices`); err != nil {
		return 0, fmt.Errorf("drop stale prices table: %w", err)
	}
	if _, err := conn.ExecContext(ctx, `
		CREATE TABLE prices (
			ticker  VARCHAR NOT NULL,
			date    DATE    NOT NULL,
			ts      BIGINT  NOT NULL,
			close   DOUBLE  NOT NULL,
			open    DOUBLE,
			volume  DOUBLE,
			source  VARCHAR,
			PRIMARY KEY (ticker, date)
		)
	`); err != nil {
		return 0, fmt.Errorf("recreate prices table: %w", err)
	}
	if _, err := conn.ExecContext(ctx, `
		INSERT INTO prices (ticker, date, ts, close, open, volume, source)
		SELECT ticker, date, ts, close, open, volume, source
		FROM _prices_clean_backup
		ORDER BY ticker ASC, date ASC
	`); err != nil {
		return 0, fmt.Errorf("restore clean rows into prices: %w", err)
	}
	_, _ = conn.ExecContext(ctx, `CHECKPOINT`)

	removed := beforeCount - afterCount
	if removed < 0 {
		removed = int64(len(targets))
	}
	return removed, nil
}

// RescalePreSplitPrices divides open/close and multiplies volume by factor for all
// cached bars strictly before exDate (YYYY-MM-DD), repairing unadjusted historical
// pre-split candles.
func (c *Cache) RescalePreSplitPrices(ctx context.Context, ticker, beforeDate string, factor float64) (int64, error) {
	if ticker == "" || beforeDate == "" || factor <= 1.0 {
		return 0, fmt.Errorf("invalid rescale params: ticker=%q beforeDate=%q factor=%v", ticker, beforeDate, factor)
	}

	res, err := c.db.ExecContext(ctx, `
		UPDATE prices
		SET open = CASE WHEN open IS NOT NULL THEN ROUND(open / ?, 4) ELSE NULL END,
		    close = ROUND(close / ?, 4),
		    volume = CASE WHEN volume IS NOT NULL THEN ROUND(volume * ?, 0) ELSE NULL END
		WHERE ticker = ? AND date < ?
	`, factor, factor, factor, ticker, beforeDate)
	if err != nil {
		return 0, fmt.Errorf("rescale pre-split prices for %s: %w", ticker, err)
	}
	affected, _ := res.RowsAffected()
	return affected, nil
}


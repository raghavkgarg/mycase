package pithistory

import (
	"context"
	"fmt"
	"io"
	"os"
)

// PrintGateChurnReport queries the day-to-day attrition and churn rate of Stage-1 survivors (Section 11).
func (p *DB) PrintGateChurnReport(ctx context.Context, indexName, method string, limit int) error {
	return p.RenderGateChurnSectionC3(ctx, indexName, method, limit, os.Stdout)
}

// RenderGateChurnSectionC3 renders Section C3 gate churn, boundary attribution, and flicker watchlist to an io.Writer.
func (p *DB) RenderGateChurnSectionC3(ctx context.Context, indexName, method string, limit int, w io.Writer) error {
	indexName = NormalizeIndexName(indexName)
	if limit <= 0 {
		limit = 10
	}

	fmt.Fprintln(w, "\n--- C3. GATE CHURN RATE, BOUNDARY ATTRIBUTION & FLICKER WATCHLIST (§6E) ---")

	// Fetch distinct dates and their Stage-1 survivor tickers
	q := `
SELECT strftime(as_of_date, '%Y-%m-%d') as dt, ticker
FROM pit_candidate_scores
WHERE index_name = ? AND method = ? AND passed_stage1 = true
ORDER BY as_of_date ASC, ticker ASC;
`
	rows, err := p.db.QueryContext(ctx, q, indexName, method)
	if err != nil {
		return fmt.Errorf("querying gate churn: %w", err)
	}
	defer rows.Close()

	dateMap := make(map[string]map[string]bool)
	var orderedDates []string
	for rows.Next() {
		var dt, ticker string
		if err := rows.Scan(&dt, &ticker); err != nil {
			continue
		}
		if _, exists := dateMap[dt]; !exists {
			dateMap[dt] = make(map[string]bool)
			orderedDates = append(orderedDates, dt)
		}
		dateMap[dt][ticker] = true
	}

	if len(orderedDates) < 2 {
		fmt.Fprintln(w, "  Insufficient multi-day history to compute gate churn (>= 2 runs required).")
		return nil
	}

	fmt.Fprintf(w, "  %-12s | %-15s | %-12s | %-12s | %-10s | %-14s\n",
		"Date", "Survivors (T)", "New Entrants", "Exits (T-1)", "Churn %", "Pool State")
	fmt.Fprintln(w, "  ---------------------------------------------------------------------------------------------")

	type churnEntry struct {
		date     string
		today    int
		entrants int
		exits    int
		churnPct float64
		state    string
	}
	var entries []churnEntry

	for i := len(orderedDates) - 1; i >= 1; i-- {
		currDate := orderedDates[i]
		prevDate := orderedDates[i-1]
		currSet := dateMap[currDate]
		prevSet := dateMap[prevDate]

		entrants := 0
		for t := range currSet {
			if !prevSet[t] {
				entrants++
			}
		}
		exits := 0
		for t := range prevSet {
			if !currSet[t] {
				exits++
			}
		}

		var churnPct float64
		if len(prevSet) > 0 {
			churnPct = float64(entrants+exits) * 100.0 / float64(len(prevSet))
		}

		state := "🟢 STABLE (<10%)"
		if churnPct > 25.0 {
			state = "🔴 UNSTABLE (>25%)"
		} else if churnPct >= 10.0 {
			state = "🟡 MODERATE (10-25%)"
		}

		entries = append(entries, churnEntry{
			date:     currDate,
			today:    len(currSet),
			entrants: entrants,
			exits:    exits,
			churnPct: churnPct,
			state:    state,
		})

		if limit > 0 && len(entries) >= limit {
			break
		}
	}

	for _, e := range entries {
		fmt.Fprintf(w, "  %-12s | %15d | %12d | %12d | %9.1f%% | %-14s\n",
			e.date, e.today, e.entrants, e.exits, e.churnPct, e.state)
	}

	// Boundary Churn Attribution (Oscillations between T-1 and T)
	if len(orderedDates) >= 2 {
		tCurr := orderedDates[len(orderedDates)-1]
		tPrev := orderedDates[len(orderedDates)-2]

		boundQ := `
WITH prev_survivors AS (
    SELECT ticker, raw_score AS prev_score
    FROM pit_candidate_scores 
    WHERE as_of_date = ? AND index_name = ? AND method = ? AND passed_stage1 = true
),
curr_scores AS (
    SELECT ticker, passed_stage1, rejection_reason, sector
    FROM pit_candidate_scores
    WHERE as_of_date = ? AND index_name = ? AND method = ?
)
SELECT 
    p.ticker,
    COALESCE(c.sector, 'Unknown') AS sec,
    p.prev_score,
    COALESCE(c.rejection_reason, 'Filtered') AS reason,
    COALESCE(TRY_CAST(f.raw_json->>'NetIncome' AS DOUBLE), 0.0) AS pat,
    COALESCE(TRY_CAST(f.raw_json->>'OperatingCashflow' AS DOUBLE), 0.0) AS ocf,
    COALESCE(TRY_CAST(f.raw_json->>'FreeCashflow' AS DOUBLE), 0.0) AS fcf,
    COALESCE(f.raw_json, '') AS raw_json,
    COUNT(*) OVER () AS total_exited
FROM prev_survivors p
JOIN curr_scores c ON p.ticker = c.ticker
LEFT JOIN fundamentals f ON p.ticker = f.ticker
WHERE c.passed_stage1 = false
ORDER BY p.prev_score DESC
LIMIT 8;
`
		bRows, bErr := p.db.QueryContext(ctx, boundQ, tPrev, indexName, method, tCurr, indexName, method)
		if bErr == nil {
			type boundEntry struct {
				ticker, sec, reason, rawJSON string
				rawScore, pat, ocf, fcf      float64
			}
			var bEntries []boundEntry
			var totalExited int
			for bRows.Next() {
				var be boundEntry
				var tot int
				if err := bRows.Scan(&be.ticker, &be.sec, &be.rawScore, &be.reason, &be.pat, &be.ocf, &be.fcf, &be.rawJSON, &tot); err == nil {
					bEntries = append(bEntries, be)
					totalExited = tot
				}
			}
			bRows.Close()

			if len(bEntries) > 0 {
				truncNote := ""
				if totalExited > len(bEntries) {
					truncNote = fmt.Sprintf(" (showing top %d of %d exits by prior raw score)", len(bEntries), totalExited)
				}
				fmt.Fprintf(w, "\n  Boundary Churn Attribution (%s -> %s | Exited Stage-1%s):\n", tPrev, tCurr, truncNote)
				fmt.Fprintf(w, "  %-15s | %-16s | %11s | %-11s | %s\n", "Ticker", "Sector", "Prior Score", "Exit Gate", "Detail")
				fmt.Fprintln(w, "  ----------------------------------------------------------------------------------------------------------")
				for _, be := range bEntries {
					bDetail := ClassifyBottleneckGate(be.reason, be.sec, be.pat, be.ocf, be.fcf, be.rawJSON)
					coloredGate := ColorizeGateCode(bDetail.Code, 11)
					fmt.Fprintf(w, "  %-15s | %-16s | %10.1fpt | %s | %s\n",
						be.ticker, formatConciseSector(be.sec), be.rawScore, coloredGate, bDetail.Detail)
				}
			}
		}

		// Persistent flicker list (candidates crossing the gate >= 2 times in 10 sessions)
		flickQ := `
WITH recent_dates AS (
    SELECT DISTINCT as_of_date FROM pit_runs WHERE index_name = ? AND method = ? ORDER BY as_of_date DESC LIMIT 10
),
cand_status AS (
    SELECT 
        s.ticker, 
        s.sector,
        s.as_of_date, 
        s.passed_stage1,
        LAG(s.passed_stage1) OVER (PARTITION BY s.ticker ORDER BY s.as_of_date) AS prev_passed
    FROM pit_candidate_scores s
    JOIN recent_dates r ON s.as_of_date = r.as_of_date
    WHERE s.index_name = ? AND s.method = ?
),
flickers AS (
    SELECT 
        ticker,
        COALESCE(NULLIF(MAX(sector), ''), 'Unknown') AS sec,
        COUNT(CASE WHEN passed_stage1 != prev_passed THEN 1 END) AS gate_crossings,
        MAX(CASE WHEN as_of_date = (SELECT MAX(as_of_date) FROM recent_dates) THEN passed_stage1 END) AS curr_in,
        STRING_AGG(strftime(as_of_date, '%m-%d') || ':' || CASE WHEN passed_stage1 THEN 'IN' ELSE 'OUT' END, ' -> ' ORDER BY as_of_date) AS trail
    FROM cand_status
    WHERE prev_passed IS NOT NULL
    GROUP BY ticker
    HAVING COUNT(CASE WHEN passed_stage1 != prev_passed THEN 1 END) >= 2
)
SELECT ticker, sec, gate_crossings, COALESCE(curr_in, false), trail
FROM flickers
ORDER BY gate_crossings DESC, ticker ASC
LIMIT 8;
`
		flickRows, fErr := p.db.QueryContext(ctx, flickQ, indexName, method, indexName, method)
		if fErr == nil {
			type flickItem struct {
				ticker, sec, trail string
				crossings          int
				currIn             bool
			}
			var fItems []flickItem
			for flickRows.Next() {
				var fi flickItem
				if err := flickRows.Scan(&fi.ticker, &fi.sec, &fi.crossings, &fi.currIn, &fi.trail); err == nil {
					fItems = append(fItems, fi)
				}
			}
			flickRows.Close()

			if len(fItems) > 0 {
				fmt.Fprintln(w, "\n  Persistent Gate Flicker Watchlist (>= 2 gate crossings in trailing 10 sessions | Hysteresis: 85% In / 82% Out):")
				fmt.Fprintf(w, "  %-15s | %-16s | %10s | %10s | %s\n", "Ticker", "Sector", "Crossings", "Status", "Trailing State History")
				fmt.Fprintln(w, "  ----------------------------------------------------------------------------------------------------------")
				for _, fi := range fItems {
					stStr := "     🔴 OUT"
					if fi.currIn {
						stStr = "      🟢 IN"
					}
					fmt.Fprintf(w, "  %-15s | %-16s | %10d | %s | %s\n",
						fi.ticker, formatConciseSector(fi.sec), fi.crossings, stStr, fi.trail)
				}
			}
		}
	}

	return nil
}

//go:build ignore

// scripts/replay_shadow_p90.go
// Replays EvaluateShadowAdaptiveHurdle across all historical R_eff >= 0.50 PIT runs
// in data/mycase.db and evaluates T+1 / T+5 / T+10 / T+21 realized forward returns.
package main

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"math"
	"os"
	"sort"
	"strings"

	"github.com/raghavkgarg/mycase/pkg/pithistory"
)

type runRow struct {
	asOfDate string
	rEff     float64
}

type candEvent struct {
	date      string
	rEff      float64
	ticker    string
	group     string // "STATIC" or "UNLOCKED"
	rawScore  float64
	effScore  float64
	compRS    float64
	vcp       float64
	deliv     float64
	ret1      *float64
	ret5      *float64
	ret10     *float64
	ret21     *float64
}

func main() {
	dbPath := "data/mycase.db"
	if len(os.Args) > 1 {
		dbPath = os.Args[1]
	}
	indexName := "niftytotalmarket"
	method := "earlymb"

	p, err := pithistory.OpenReadOnly(dbPath)
	if err != nil {
		log.Fatalf("open read-only: %v", err)
	}
	defer p.Close()

	ctx := context.Background()
	conn := p.Conn()

	rows, err := conn.QueryContext(ctx, `
		SELECT as_of_date, COALESCE(regime_multiplier, 0.0)
		FROM pit_runs
		WHERE index_name = ? AND method = ? AND regime_multiplier >= 0.50
		ORDER BY as_of_date ASC;
	`, indexName, method)
	if err != nil {
		log.Fatalf("query pit_runs: %v", err)
	}
	var runs []runRow
	for rows.Next() {
		var r runRow
		if err := rows.Scan(&r.asOfDate, &r.rEff); err == nil {
			runs = append(runs, r)
		}
	}
	rows.Close()

	fmt.Printf("=== SHADOW P90-ADAPTIVE HISTORICAL REPLAY (R_eff >= 0.50 | %d sessions) ===\n", len(runs))
	fmt.Printf("%-10s | %6s | %5s | %6s | %6s | %6s | %8s | %s\n",
		"Date", "R_eff", "P90", "Gate", "Floor", "Static", "Unlocked", "Unlocked Tickers")
	fmt.Println(strings.Repeat("-", 105))

	var events []candEvent
	for _, run := range runs {
		g := p.EvaluateShadowAdaptiveHurdle(ctx, run.asOfDate, indexName, method, run.rEff)
		unlockedSet := make(map[string]bool, len(g.UnlockedTickers))
		for _, t := range g.UnlockedTickers {
			unlockedSet[t] = true
		}
		fmt.Printf("%-10s | %6.4f | %5.1f | %6.2f | %6.2f | %6d | %8d | %s\n",
			run.asOfDate, run.rEff, g.P90, g.ShadowGate, g.SpotFloor,
			g.StaticCleared, len(g.UnlockedTickers), strings.Join(g.UnlockedTickers, ", "))

		cRows, err := conn.QueryContext(ctx, `
			SELECT c.ticker, c.raw_score, COALESCE(c.effective_score, 0.0),
			       COALESCE(c.composite_rs, 0.0), COALESCE(c.vcp_ratio, 0.0), COALESCE(c.delivery_delta, 0.0)
			FROM v_pit_candidate_scores c
			WHERE c.as_of_date = ? AND c.index_name = ? AND c.method = ?
			  AND c.passed_stage1 = true
			  AND (c.data_fetch_failed = false OR c.data_fetch_failed IS NULL);
		`, run.asOfDate, indexName, method)
		if err != nil {
			continue
		}
		var sessionEvents []candEvent
		for cRows.Next() {
			var ev candEvent
			ev.date = run.asOfDate
			ev.rEff = run.rEff
			if err := cRows.Scan(&ev.ticker, &ev.rawScore, &ev.effScore, &ev.compRS, &ev.vcp, &ev.deliv); err != nil {
				continue
			}
			staticSpot := 30.0 / run.rEff
			isStatic := ev.effScore >= 30.0 && ev.rawScore >= staticSpot
			if unlockedSet[ev.ticker] {
				ev.group = "UNLOCKED"
			} else if isStatic {
				ev.group = "STATIC"
			} else {
				continue
			}
			sessionEvents = append(sessionEvents, ev)
		}
		cRows.Close()

		for i := range sessionEvents {
			ev := &sessionEvents[i]
			ev.ret1 = queryFwdRet(ctx, conn, ev.ticker, ev.date, 1)
			ev.ret5 = queryFwdRet(ctx, conn, ev.ticker, ev.date, 5)
			ev.ret10 = queryFwdRet(ctx, conn, ev.ticker, ev.date, 10)
			ev.ret21 = queryFwdRet(ctx, conn, ev.ticker, ev.date, 21)
			events = append(events, *ev)
		}
	}

	fmt.Println("\n=== COHORT FORWARD RETURN SUMMARY (Realized %, Simple Return from T0 Close) ===")
	fmt.Printf("%-36s | %5s | %14s | %14s | %14s | %14s\n",
		"Cohort", "N_all", "T+1 Mean/Med", "T+5 Mean/Med", "T+10 Mean/Med", "T+21 Mean/Med")
	fmt.Println(strings.Repeat("-", 112))

	printCohort := func(label string, pred func(candEvent) bool) {
		var sub []candEvent
		for _, e := range events {
			if pred(e) {
				sub = append(sub, e)
			}
		}
		fmt.Printf("%-36s | %5d | %14s | %14s | %14s | %14s\n",
			label,
			len(sub),
			fmtHorizon(sub, func(e candEvent) *float64 { return e.ret1 }),
			fmtHorizon(sub, func(e candEvent) *float64 { return e.ret5 }),
			fmtHorizon(sub, func(e candEvent) *float64 { return e.ret10 }),
			fmtHorizon(sub, func(e candEvent) *float64 { return e.ret21 }),
		)
	}

	printCohort("Static Cleared (30.0 / R_eff)", func(e candEvent) bool { return e.group == "STATIC" })
	printCohort("Shadow Unlocked (All)", func(e candEvent) bool { return e.group == "UNLOCKED" })
	printCohort("Shadow Unlocked + CompRS > 0", func(e candEvent) bool { return e.group == "UNLOCKED" && e.compRS > 0 })
	printCohort("Shadow Unlocked + CompRS > 0 & VCP<=0.85", func(e candEvent) bool { return e.group == "UNLOCKED" && e.compRS > 0 && e.vcp <= 0.85 })
	printCohort("Shadow Unlocked + CompRS <= 0", func(e candEvent) bool { return e.group == "UNLOCKED" && e.compRS <= 0 })

	fmt.Println("\n=== UNLOCKED EVENTS DETAIL ===")
	fmt.Printf("%-10s %-14s | %5s %5s | %6s %5s %6s | %7s %7s %7s %7s\n",
		"Date", "Ticker", "Raw", "Eff", "CompRS", "VCP", "DelivD", "T+1", "T+5", "T+10", "T+21")
	fmt.Println(strings.Repeat("-", 96))
	for _, e := range events {
		if e.group != "UNLOCKED" {
			continue
		}
		fmt.Printf("%-10s %-14s | %5.1f %5.1f | %+5.1f%% %5.2f %+5.1f%% | %7s %7s %7s %7s\n",
			e.date, e.ticker, e.rawScore, e.effScore, e.compRS*100, e.vcp, e.deliv*100,
			fmtPct(e.ret1), fmtPct(e.ret5), fmtPct(e.ret10), fmtPct(e.ret21))
	}
}

func queryFwdRet(ctx context.Context, conn *sql.DB, ticker, startDate string, horizon int) *float64 {
	var ret float64
	err := conn.QueryRowContext(ctx, fmt.Sprintf(`
		WITH cp AS (
			SELECT d0.d AS s, dh.d AS e
			FROM trading_days d0
			JOIN trading_days dh ON dh.seq = d0.seq + %d
			WHERE d0.d = ?
		)
		SELECT (ph.close - p0.close) / p0.close * 100.0
		FROM cp
		JOIN prices p0 ON p0.ticker = ? AND p0.date = cp.s
		JOIN prices ph ON ph.ticker = ? AND ph.date = cp.e
		WHERE p0.close > 0 AND ph.close > 0;
	`, horizon), startDate, ticker, ticker).Scan(&ret)
	if err != nil {
		return nil
	}
	return &ret
}

func fmtPct(v *float64) string {
	if v == nil {
		return "   —   "
	}
	return fmt.Sprintf("%+6.2f%%", *v)
}

func fmtHorizon(sub []candEvent, pick func(candEvent) *float64) string {
	var vals []float64
	for _, e := range sub {
		if v := pick(e); v != nil && !math.IsNaN(*v) {
			vals = append(vals, *v)
		}
	}
	if len(vals) == 0 {
		return "n=0"
	}
	sort.Float64s(vals)
	var sum float64
	for _, v := range vals {
		sum += v
	}
	mean := sum / float64(len(vals))
	mid := len(vals) / 2
	med := vals[mid]
	if len(vals)%2 == 0 {
		med = (vals[mid-1] + vals[mid]) / 2.0
	}
	return fmt.Sprintf("%+.1f/%+.1f(%d)", mean, med, len(vals))
}

package pithistory

import (
	"context"
	"fmt"
	"io"
	"math"
	"sort"
	"strings"
	"time"
)

// EvaluatePEADHorizonReturns iterates through all recorded PEAD episodes and evaluates
// forward horizon excess returns against the equal-weight benchmark at T+5, T+10, T+21.
func (p *DB) EvaluatePEADHorizonReturns(ctx context.Context, indexName, method string) (int, error) {
	indexName = NormalizeIndexName(indexName)
	horizons := []int{5, 10, 21}

	query := `
SELECT 
    e.ticker,
    e.entry_date::VARCHAR,
    e.entry_price,
    e.gap_pct,
    e.sma200_cross,
    COALESCE(e.graduated_date::VARCHAR, '') AS grad_date,
    COALESCE(e.invalidated_date::VARCHAR, '') AS inv_date,
    COALESCE(e.expired_date::VARCHAR, '') AS exp_date,
    t0.seq AS t0_seq
FROM pead_episodes e
JOIN trading_days t0 ON e.entry_date = t0.d
ORDER BY e.entry_date, e.ticker;
`
	rows, err := p.db.QueryContext(ctx, query)
	if err != nil {
		return 0, fmt.Errorf("query pead episodes: %w", err)
	}
	defer rows.Close()

	type peadRec struct {
		ticker     string
		entryDate  string
		entryPrice float64
		gapPct     float64
		smaCross   bool
		gradDate   string
		invDate    string
		expDate    string
		t0Seq      int
	}

	var episodes []peadRec
	for rows.Next() {
		var ep peadRec
		if err := rows.Scan(
			&ep.ticker, &ep.entryDate, &ep.entryPrice, &ep.gapPct, &ep.smaCross,
			&ep.gradDate, &ep.invDate, &ep.expDate, &ep.t0Seq,
		); err == nil {
			episodes = append(episodes, ep)
		}
	}
	rows.Close()

	insertQuery := `
INSERT INTO pead_horizon_returns (
    ticker, entry_date, horizon, exit_date, entry_px, exit_px, ret,
    bench_ew_mean, bench_ew_median, bench_n, excess,
    stage_at_h, status_at_h, last_price_flag, computed_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP)
ON CONFLICT (ticker, entry_date, horizon) DO NOTHING;
`

	evaluatedCount := 0
	for _, ep := range episodes {
		if ep.entryPrice <= 0 {
			continue
		}

		for _, h := range horizons {
			// Check if already computed
			var exists bool
			_ = p.db.QueryRowContext(ctx, `
				SELECT true FROM pead_horizon_returns 
				WHERE ticker = ? AND entry_date = ? AND horizon = ?;
			`, ep.ticker, ep.entryDate, h).Scan(&exists)
			if exists {
				continue
			}

			// Find exit date at t0Seq + h
			var exitDate string
			err := p.db.QueryRowContext(ctx, "SELECT d::VARCHAR FROM trading_days WHERE seq = ? + ?;", ep.t0Seq, h).Scan(&exitDate)
			if err != nil || exitDate == "" {
				// Horizon has not matured yet
				continue
			}

			// Fetch exit price
			var exitPx float64
			var lastPriceFlag bool
			_ = p.db.QueryRowContext(ctx, "SELECT close FROM prices WHERE ticker = ? AND date = ?;", ep.ticker, exitDate).Scan(&exitPx)
			if exitPx <= 0 {
				_ = p.db.QueryRowContext(ctx, "SELECT close FROM prices WHERE ticker = ? AND date <= ? ORDER BY date DESC LIMIT 1;", ep.ticker, exitDate).Scan(&exitPx)
				lastPriceFlag = true
			}
			if exitPx <= 0 {
				continue
			}

			candRet := (exitPx / ep.entryPrice) - 1.0

			// Compute Equal-Weight benchmark return over exact window
			benchMean, benchMed, benchN := p.calculateBenchmarkReturn(ctx, ep.entryDate, ep.entryDate, exitDate, indexName)
			excess := candRet - benchMean

			// Determine status and stage at horizon
			statusAtH := "TRACKING"
			stageAtH := "Digesting"

			switch {
			case ep.gradDate != "" && ep.gradDate <= exitDate:
				statusAtH = "GRADUATED"
				stageAtH = "Coil-Ready"
			case ep.invDate != "" && ep.invDate <= exitDate:
				statusAtH = "INVALIDATED"
				stageAtH = "Invalidated"
			case ep.expDate != "" && ep.expDate <= exitDate:
				statusAtH = "EXPIRED"
				stageAtH = "Timed Out"
			default:
				// Query candidate metrics at or near exitDate
				var vcp, deliv float64
				err := p.db.QueryRowContext(ctx, `
					SELECT vcp_ratio, delivery_delta 
					FROM v_pit_candidate_scores 
					WHERE ticker = ? AND as_of_date <= ? AND index_name = ?
					ORDER BY as_of_date DESC 
					LIMIT 1;
				`, ep.ticker, exitDate, indexName).Scan(&vcp, &deliv)
				if err == nil {
					switch {
					case vcp <= 0.80 && deliv >= 0.04:
						stageAtH = "Coil-Ready"
					case vcp <= 0.80 && deliv < 0.04:
						stageAtH = "Coiling"
					case vcp > 0.80 && deliv >= 0.04:
						stageAtH = "Early Coil"
					case deliv < 0.0:
						stageAtH = "Distributing"
					default:
						stageAtH = "Digesting"
					}
				}
			}

			_, err = p.db.ExecContext(ctx, insertQuery,
				ep.ticker, ep.entryDate, h, exitDate, ep.entryPrice, exitPx, candRet,
				benchMean, benchMed, benchN, excess,
				stageAtH, statusAtH, lastPriceFlag,
			)
			if err == nil {
				evaluatedCount++
			}
		}
	}

	return evaluatedCount, nil
}

// projectFutureTradingDate iterates calendar days forward from startDate, skipping weekends
// and exchange holidays recorded in the database, until the required number of trading sessions is satisfied.
func (p *DB) projectFutureTradingDate(ctx context.Context, startDate string, sessionsNeeded int, exchange string) string {
	if sessionsNeeded <= 0 {
		return startDate
	}
	curr, err := time.Parse("2006-01-02", startDate)
	if err != nil {
		return startDate
	}

	// Fetch known exchange holidays on or after startDate
	holidayMap := make(map[string]bool)
	rows, err := p.db.QueryContext(ctx, `
		SELECT date FROM holidays WHERE exchange = ? AND date >= ?;
	`, exchange, startDate)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var d string
			if err := rows.Scan(&d); err == nil {
				holidayMap[d] = true
			}
		}
	}

	counted := 0
	for i := 0; i < 120; i++ {
		curr = curr.AddDate(0, 0, 1)
		if curr.Weekday() == time.Saturday || curr.Weekday() == time.Sunday {
			continue
		}
		dStr := curr.Format("2006-01-02")
		if holidayMap[dStr] {
			continue
		}
		counted++
		if counted == sessionsNeeded {
			return dStr
		}
	}
	return curr.Format("2006-01-02")
}

// RenderPEADAlphaAuditD4 renders Section D4 longitudinal PEAD alpha audit with side-by-side || stratification.
func (p *DB) RenderPEADAlphaAuditD4(ctx context.Context, indexName, method string, w io.Writer) error {
	indexName = NormalizeIndexName(indexName)
	_, _ = p.EvaluatePEADHorizonReturns(ctx, indexName, method)

	exchangeKey := "NSE"
	if indexName == "sp500" {
		exchangeKey = "NYSE"
	}

	fmt.Fprintln(w, "\n--- D4. LONGITUDINAL PEAD ALPHA AUDIT (Frozen Cohorts vs Equal-Weight Benchmark) ---")
	if prov, err := p.GetProvenanceSummary(ctx, indexName, method); err == nil && prov != nil {
		fmt.Fprintf(w, "  Provenance Mix : %s (Formal promotion requires clean LIVE only)\n", prov.MixLabel)
	}

	horizons := []int{5, 10, 21}
	fmt.Fprintf(w, "  %-7s | %-9s | %-5s | %-8s | %-9s | %-9s | %-8s | %-6s | %-20s | %-6s | %s\n",
		"Horizon", "Matured", "Dates", "Abs Ret", "Mean Exc", "LiqRel", "Median", "Hit %", "95% CI (Clustered)", "BH q", "Status / Posture")
	fmt.Fprintln(w, "  ---------------------------------------------------------------------------------------------------------------------------------------------------")

	type d4Row struct {
		h         int
		hdr       string
		nEp       int
		nDates    int
		meanAbs   float64
		meanExc   float64
		meanLiq   float64
		medExc    float64
		hitRate   float64
		ciStr     string
		pVal      float64
		qVal      float64
		statusStr string
		pending   string
	}
	var d4Rows []d4Row
	var pVals []float64
	var pValIndices []int
	peadCaution := false

	hasMaturedAny := false
	for _, h := range horizons {
		lcReturns := LookupLiquidCaseHorizonReturns(ctx, p.db, h)
		q := `
SELECT 
    r.ret,
    r.excess,
    r.entry_date::VARCHAR,
    r.ticker
FROM pead_horizon_returns r
WHERE r.horizon = ?;
`
		rows, err := p.db.QueryContext(ctx, q, h)
		if err != nil {
			continue
		}

		var abss, excesses, liqRels []float64
		var dates, tickers []string
		var clusterObs []ClusterObs
		for rows.Next() {
			var ab, ex float64
			var d, tkr string
			if err := rows.Scan(&ab, &ex, &d, &tkr); err == nil {
				abss = append(abss, ab)
				excesses = append(excesses, ex)
				dates = append(dates, d)
				tickers = append(tickers, tkr)
				if lc, ok := lcReturns[d]; ok {
					liqRels = append(liqRels, ab-lc)
				}
				clusterObs = append(clusterObs, ClusterObs{Date: d, Ticker: tkr, Val: ex * 100.0})
			}
		}
		rows.Close()

		dateSet := make(map[string]bool)
		for _, d := range dates {
			dateSet[d] = true
		}
		nDates := len(dateSet)
		nEpisodes := len(excesses)

		hdr := fmt.Sprintf("T+%d", h)
		if nEpisodes == 0 {
			var minSeq, maxSeq int
			var maxDate string
			_ = p.db.QueryRowContext(ctx, `
				SELECT 
					COALESCE(MIN(t.seq), 0),
					COALESCE((SELECT MAX(seq) FROM trading_days), 0),
					COALESCE((SELECT MAX(d)::VARCHAR FROM trading_days), '')
				FROM pead_episodes e 
				JOIN trading_days t ON e.entry_date = t.d;
			`).Scan(&minSeq, &maxSeq, &maxDate)

			var earliestDate string
			if minSeq > 0 {
				_ = p.db.QueryRowContext(ctx, `SELECT d::VARCHAR FROM trading_days WHERE seq = ? + ?;`, minSeq, h).Scan(&earliestDate)
			}
			if earliestDate == "" && minSeq > 0 && maxSeq > 0 {
				rem := (minSeq + h) - maxSeq
				if rem > 0 {
					projectedCalDate := p.projectFutureTradingDate(ctx, maxDate, rem, exchangeKey)
					earliestDate = fmt.Sprintf("%s (%d sessions)", projectedCalDate, rem)
				} else {
					earliestDate = "pending next session bar"
				}
			} else if earliestDate == "" {
				earliestDate = "pending session accumulation"
			}
			d4Rows = append(d4Rows, d4Row{h: h, hdr: hdr, pending: earliestDate})
			continue
		}

		hasMaturedAny = true
		meanAbs := 0.0
		meanExcess := 0.0
		wins := 0
		for i, ex := range excesses {
			meanAbs += abss[i]
			meanExcess += ex
			if ex > 0 {
				wins++
			}
		}
		meanAbs /= float64(nEpisodes)
		meanExcess /= float64(nEpisodes)
		hitRate := (float64(wins) / float64(nEpisodes)) * 100.0

		meanLiq := math.NaN()
		if len(liqRels) > 0 {
			sumL := 0.0
			for _, v := range liqRels {
				sumL += v
			}
			meanLiq = (sumL / float64(len(liqRels))) * 100.0
		}

		sortedExcess := make([]float64, len(excesses))
		copy(sortedExcess, excesses)
		sort.Float64s(sortedExcess)
		medianExcess := sortedExcess[len(sortedExcess)/2]

		_, ciLo, ciHi, clustOK, _ := TwoWayClusteredMeanCI(clusterObs, 10, 10)
		var ciStr string
		pVal := 1.0
		if clustOK {
			ciStr = fmt.Sprintf("[%+.1f%%, %+.1f%%]", ciLo, ciHi)
			se := (ciHi - ciLo) / (2.0 * 1.96)
			pVal = TwoSidedNormalPValue(meanExcess*100.0, se)
		} else {
			lowerCI, upperCI := BootstrapClusterCI(excesses, dates, 1000, 42)
			ciStr = fmt.Sprintf("[%+.1f%%,%+.1f%%]*", lowerCI*100.0, upperCI*100.0)
			if upperCI > lowerCI {
				se := ((upperCI - lowerCI) * 100.0) / (2.0 * 1.96)
				pVal = TwoSidedNormalPValue(meanExcess*100.0, se)
			}
		}

		statusStr := "🟢 MATURED"
		if (h == 5 || h == 10) && meanExcess < 0 {
			peadCaution = true
			statusStr = "⚠️ PEAD-CAUTION"
		} else if nEpisodes < 30 || nDates < 10 {
			statusStr = fmt.Sprintf("⚠️ n=%d [INSUFF_SAMPLE]", nEpisodes)
		}

		pValIndices = append(pValIndices, len(d4Rows))
		pVals = append(pVals, pVal)
		d4Rows = append(d4Rows, d4Row{
			h:         h,
			hdr:       hdr,
			nEp:       nEpisodes,
			nDates:    nDates,
			meanAbs:   meanAbs * 100.0,
			meanExc:   meanExcess * 100.0,
			meanLiq:   meanLiq,
			medExc:    medianExcess * 100.0,
			hitRate:   hitRate,
			ciStr:     ciStr,
			pVal:      pVal,
			statusStr: statusStr,
		})
	}
	if len(pVals) > 0 {
		qVals := ComputeBHFDR(pVals)
		for i, idx := range pValIndices {
			d4Rows[idx].qVal = qVals[i]
		}
	}
	for _, r := range d4Rows {
		if r.pending != "" {
			fmt.Fprintf(w, "  %-7s | %9d | %5d | %8s | %9s | %9s | %8s | %6s | %-20s | %-6s | [PENDING: matures %s]\n",
				r.hdr, 0, 0, "-", "-", "-", "-", "-", "-", "-", r.pending)
			continue
		}
		liqStr := "N/A"
		if !math.IsNaN(r.meanLiq) {
			liqStr = fmt.Sprintf("%+8.2f%%", r.meanLiq)
		}
		fmt.Fprintf(w, "  %-7s | %9d | %5d | %+7.2f%% | %+8.2f%% | %-9s | %+7.2f%% | %5.1f%% | %-20s | %6.3f | %s\n",
			r.hdr, r.nEp, r.nDates, r.meanAbs, r.meanExc, liqStr, r.medExc, r.hitRate, r.ciStr, r.qVal, r.statusStr)
	}
	if peadCaution {
		fmt.Fprintln(w, "  Posture Note: PEAD re-signed as PEAD-CAUTION due to negative T+5/T+10 excess returns (* = by-date bootstrap fallback when <10 ticker/date clusters).")
	}

	if hasMaturedAny {
		p.renderSideBySidePEADStratification(ctx, w)
	}

	return nil
}

type peadStratRow struct {
	Horizon  string
	Name     string
	Count    int
	MeanEx   float64
	MedEx    float64
	HitRate  float64
	IsSmall  bool
}

func (p *DB) getPEADHorizonStratRows(ctx context.Context, h int) []peadStratRow {
	var rowsOut []peadStratRow

	// 1. Stage stratification
	qStage := `
SELECT 
    CASE 
        WHEN r.status_at_h = 'GRADUATED' OR r.stage_at_h = 'Coil-Ready' THEN 'Coil-Ready/Grad'
        WHEN r.stage_at_h = 'Early Coil' THEN 'Early Coil'
        WHEN r.stage_at_h = 'Coiling' THEN 'Coiling'
        WHEN r.stage_at_h = 'Digesting' THEN 'Digesting'
        WHEN r.stage_at_h = 'Distributing' THEN 'Distributing'
        WHEN r.status_at_h = 'INVALIDATED' OR r.stage_at_h = 'Invalidated' THEN 'Invalidated'
        ELSE 'Other'
    END AS cohort_stage,
    COUNT(*) AS n,
    ROUND(AVG(r.excess) * 100.0, 2) AS mean_excess,
    ROUND(MEDIAN(r.excess) * 100.0, 2) AS median_excess,
    ROUND(COUNT(CASE WHEN r.excess > 0 THEN 1 END) * 100.0 / COUNT(*), 1) AS hit_rate
FROM pead_horizon_returns r
WHERE r.horizon = ?
GROUP BY cohort_stage
ORDER BY 
    CASE cohort_stage
        WHEN 'Coil-Ready/Grad' THEN 1
        WHEN 'Early Coil' THEN 2
        WHEN 'Coiling' THEN 3
        WHEN 'Digesting' THEN 4
        WHEN 'Distributing' THEN 5
        WHEN 'Invalidated' THEN 6
        ELSE 7
    END;
`
	if rows, err := p.db.QueryContext(ctx, qStage, h); err == nil {
		for rows.Next() {
			var stage string
			var count int
			var meanEx, medEx, hitRate float64
			if err := rows.Scan(&stage, &count, &meanEx, &medEx, &hitRate); err == nil {
				rowsOut = append(rowsOut, peadStratRow{
					Horizon: fmt.Sprintf("T+%d", h),
					Name:    stage,
					Count:   count,
					MeanEx:  meanEx,
					MedEx:   medEx,
					HitRate: hitRate,
					IsSmall: count < 5,
				})
			}
		}
		rows.Close()
	}

	// 2. Gap stratification
	qGap := `
SELECT 
    CASE 
        WHEN e.gap_pct < 12.0 THEN 'GAP 8% - 12%'
        WHEN e.gap_pct >= 12.0 AND e.gap_pct < 20.0 THEN 'GAP 12% - 20%'
        ELSE 'GAP > 20%'
    END AS gap_tier,
    COUNT(*) AS n,
    ROUND(AVG(r.excess) * 100.0, 2) AS mean_excess,
    ROUND(MEDIAN(r.excess) * 100.0, 2) AS median_excess,
    ROUND(COUNT(CASE WHEN r.excess > 0 THEN 1 END) * 100.0 / COUNT(*), 1) AS hit_rate
FROM pead_horizon_returns r
JOIN pead_episodes e ON r.ticker = e.ticker AND r.entry_date = e.entry_date
WHERE r.horizon = ?
GROUP BY gap_tier
ORDER BY 
    CASE gap_tier
        WHEN 'GAP 8% - 12%' THEN 1
        WHEN 'GAP 12% - 20%' THEN 2
        WHEN 'GAP > 20%' THEN 3
        ELSE 4
    END;
`
	if rows, err := p.db.QueryContext(ctx, qGap, h); err == nil {
		for rows.Next() {
			var tier string
			var count int
			var meanEx, medEx, hitRate float64
			if err := rows.Scan(&tier, &count, &meanEx, &medEx, &hitRate); err == nil {
				rowsOut = append(rowsOut, peadStratRow{
					Horizon: fmt.Sprintf("T+%d", h),
					Name:    tier,
					Count:   count,
					MeanEx:  meanEx,
					MedEx:   medEx,
					HitRate: hitRate,
					IsSmall: count < 5,
				})
			}
		}
		rows.Close()
	}

	return rowsOut
}

func (p *DB) renderSideBySidePEADStratification(ctx context.Context, w io.Writer) {
	leftList := p.getPEADHorizonStratRows(ctx, 5)
	rightList := p.getPEADHorizonStratRows(ctx, 10)

	if len(leftList) == 0 && len(rightList) == 0 {
		return
	}

	fmt.Fprintln(w, "\n  ▶ Stratification by Post-Gap Digestion Stage & Initial Gap Tier:")
	fmt.Fprintf(w, "  %-7s | %-17s | %-5s | %-11s | %-7s | %-6s || %-7s | %-17s | %-5s | %-11s | %-7s | %s\n",
		"Horizon", "Cohort / Gap Tier", "Count", "Mean Excess", "Median", "Hit %",
		"Horizon", "Cohort / Gap Tier", "Count", "Mean Excess", "Median", "Hit %")
	fmt.Fprintln(w, "  ---------------------------------------------------------------------||---------------------------------------------------------------------")

	maxLen := len(leftList)
	if len(rightList) > maxLen {
		maxLen = len(rightList)
	}

	for i := 0; i < maxLen; i++ {
		var leftStr, rightStr string
		if i < len(leftList) {
			r := leftList[i]
			hitStr := fmt.Sprintf("%.1f%%  ", r.HitRate)
			if r.IsSmall {
				hitStr = fmt.Sprintf(" %.1f%%† ", r.HitRate)
			}
			leftStr = fmt.Sprintf("  %-7s | %-17s | %5d | %+10.2f%% | %+6.2f%% | %s",
				r.Horizon, r.Name, r.Count, r.MeanEx, r.MedEx, hitStr)
		} else {
			leftStr = strings.Repeat(" ", 71)
		}

		if i < len(rightList) {
			r := rightList[i]
			hitStr := fmt.Sprintf("%.1f%%", r.HitRate)
			if r.IsSmall {
				if r.HitRate < 10.0 {
					hitStr = fmt.Sprintf(" %.1f%%†", r.HitRate)
				} else {
					hitStr = fmt.Sprintf("%.1f%%†", r.HitRate)
				}
			}
			rightStr = fmt.Sprintf(" %-7s | %-17s | %5d | %+10.2f%% | %+6.2f%% | %s",
				r.Horizon, r.Name, r.Count, r.MeanEx, r.MedEx, hitStr)
		} else {
			rightStr = "         |                   |       |             |         |"
		}

		fmt.Fprintf(w, "%s||%s\n", leftStr, rightStr)
	}
}

// PrintPEADAlphaAudit renders the fixed-horizon PEAD alpha audit with bootstrap CIs and stage stratifications.
func (p *DB) PrintPEADAlphaAudit(ctx context.Context, indexName, method string, w io.Writer) error {
	return p.RenderPEADAlphaAuditD4(ctx, indexName, method, w)
}

func (p *DB) printPEADStageStratification(ctx context.Context, w io.Writer) {
	q := `
SELECT 
    r.horizon,
    CASE 
        WHEN r.status_at_h = 'GRADUATED' OR r.stage_at_h = 'Coil-Ready' THEN 'Coil-Ready/Grad'
        WHEN r.stage_at_h = 'Early Coil' THEN 'Early Coil'
        WHEN r.stage_at_h = 'Coiling' THEN 'Coiling'
        WHEN r.stage_at_h = 'Digesting' THEN 'Digesting'
        WHEN r.stage_at_h = 'Distributing' THEN 'Distributing'
        WHEN r.status_at_h = 'INVALIDATED' OR r.stage_at_h = 'Invalidated' THEN 'Invalidated'
        ELSE 'Other'
    END AS cohort_stage,
    COUNT(*) AS n,
    ROUND(AVG(r.excess) * 100.0, 2) AS mean_excess,
    ROUND(MEDIAN(r.excess) * 100.0, 2) AS median_excess,
    ROUND(COUNT(CASE WHEN r.excess > 0 THEN 1 END) * 100.0 / COUNT(*), 1) AS hit_rate
FROM pead_horizon_returns r
GROUP BY r.horizon, cohort_stage
ORDER BY r.horizon, 
    CASE cohort_stage
        WHEN 'Coil-Ready/Grad' THEN 1
        WHEN 'Early Coil' THEN 2
        WHEN 'Coiling' THEN 3
        WHEN 'Digesting' THEN 4
        WHEN 'Distributing' THEN 5
        WHEN 'Invalidated' THEN 6
        ELSE 7
    END;
`
	rows, err := p.db.QueryContext(ctx, q)
	if err != nil {
		return
	}
	defer rows.Close()

	fmt.Fprintln(w, "\n  ▶ Stratification by Post-Gap Digestion Stage (Alpha Separation across Cohorts):")
	fmt.Fprintf(w, "  %-7s | %-16s | %-7s | %-12s | %-10s | %s\n",
		"Horizon", "Cohort Stage", "Count", "Mean Excess", "Median", "Hit Rate")
	fmt.Fprintln(w, "  ---------------------------------------------------------------------------------")
	found := false
	hasSmallSample := false
	for rows.Next() {
		found = true
		var h int
		var stage string
		var count int
		var meanEx, medEx, hitRate float64
		if err := rows.Scan(&h, &stage, &count, &meanEx, &medEx, &hitRate); err == nil {
			hitStr := fmt.Sprintf("%5.1f%%", hitRate)
			if count < 5 {
				hitStr = fmt.Sprintf("%5.1f%%†", hitRate)
				hasSmallSample = true
			}
			fmt.Fprintf(w, "  T+%-5d | %-16s | %7d | %+11.2f%% | %+9.2f%% | %7s\n",
				h, stage, count, meanEx, medEx, hitStr)
		}
	}
	if !found {
		fmt.Fprintln(w, "  No matured horizon states to stratify yet.")
	} else if hasSmallSample {
		fmt.Fprintln(w, "  † n < 5: sample insufficient for hit rate reliability")
	}
}

func (p *DB) printPEADGapStratification(ctx context.Context, w io.Writer) {
	q := `
SELECT 
    r.horizon,
    CASE 
        WHEN e.gap_pct < 12.0 THEN 'GAP 8% - 12%'
        WHEN e.gap_pct >= 12.0 AND e.gap_pct < 20.0 THEN 'GAP 12% - 20%'
        ELSE 'GAP > 20%'
    END AS gap_tier,
    COUNT(*) AS n,
    ROUND(AVG(r.excess) * 100.0, 2) AS mean_excess,
    ROUND(MEDIAN(r.excess) * 100.0, 2) AS median_excess,
    ROUND(COUNT(CASE WHEN r.excess > 0 THEN 1 END) * 100.0 / COUNT(*), 1) AS hit_rate
FROM pead_horizon_returns r
JOIN pead_episodes e ON r.ticker = e.ticker AND r.entry_date = e.entry_date
GROUP BY r.horizon, gap_tier
ORDER BY r.horizon, 
    CASE gap_tier
        WHEN 'GAP 8% - 12%' THEN 1
        WHEN 'GAP 12% - 20%' THEN 2
        WHEN 'GAP > 20%' THEN 3
        ELSE 4
    END;
`
	rows, err := p.db.QueryContext(ctx, q)
	if err != nil {
		return
	}
	defer rows.Close()

	fmt.Fprintln(w, "\n  ▶ Stratification by Initial Earnings Gap Size:")
	fmt.Fprintf(w, "  %-7s | %-16s | %-7s | %-12s | %-10s | %s\n",
		"Horizon", "Gap Tier", "Count", "Mean Excess", "Median", "Hit Rate")
	fmt.Fprintln(w, "  ---------------------------------------------------------------------------------")
	hasSmallSample := false
	for rows.Next() {
		var h int
		var tier string
		var count int
		var meanEx, medEx, hitRate float64
		if err := rows.Scan(&h, &tier, &count, &meanEx, &medEx, &hitRate); err == nil {
			hitStr := fmt.Sprintf("%5.1f%%", hitRate)
			if count < 5 {
				hitStr = fmt.Sprintf("%5.1f%%†", hitRate)
				hasSmallSample = true
			}
			fmt.Fprintf(w, "  T+%-5d | %-16s | %7d | %+11.2f%% | %+9.2f%% | %7s\n",
				h, tier, count, meanEx, medEx, hitStr)
		}
	}
	if hasSmallSample {
		fmt.Fprintln(w, "  † n < 5: sample insufficient for hit rate reliability")
	}
}

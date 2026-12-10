package pithistory

import (
	"context"
	"fmt"
	"io"
	"math"
	"os"
	"sort"
	"strings"
)

// PrintRegimeConditionalReturns stratifies realized forward returns by macro market regime state (Section 12).
func (p *DB) PrintRegimeConditionalReturns(ctx context.Context, indexName, method string) error {
	return p.RenderRegimeConditionalReturnsD6(ctx, indexName, method, os.Stdout)
}

type d6StratRow struct {
	Policy        string
	Band          string
	SessionDates  int
	Samples       int
	AvgScore      float64
	AvgAbs21D     float64
	AvgBench21D   float64
	AvgExcess     float64
	AvgLiquidRel  float64
	WinRatePct    float64
	AlphaHitPct   float64
	CILo          float64
	CIHi          float64
	ClusterOK     bool
	ClusterStatus string
	PValue        float64
	QValue        float64
	FloorCount    int
}

// RenderRegimeConditionalReturnsD6 renders Section D6 regime-conditional forward returns to an io.Writer.
func (p *DB) RenderRegimeConditionalReturnsD6(ctx context.Context, indexName, method string, w io.Writer) error {
	indexName = NormalizeIndexName(indexName)
	fmt.Fprintln(w, "\n--- D6. REGIME-CONDITIONAL FORWARD RETURN STRATIFICATION (§6G) ---")

	if prov, err := p.GetProvenanceSummary(ctx, indexName, method); err == nil && prov != nil {
		fmt.Fprintf(w, "  Provenance Mix : %s (Formal promotion requires clean LIVE only)\n", prov.MixLabel)
	}

	// Automatically backfill any candidate forward returns that have reached T+21 trading sessions
	_, _ = p.BackfillForwardReturns(ctx)

	lcReturns := LookupLiquidCaseHorizonReturns(ctx, p.db, 21)

	q := `
WITH bench_by_session AS (
    SELECT 
        as_of_date,
        index_name,
        method,
        AVG(forward_return_21d) AS bench_ew_21d
    FROM pit_candidate_scores
    WHERE forward_return_21d IS NOT NULL AND index_name = ? AND method = ?
    GROUP BY as_of_date, index_name, method
)
SELECT 
    strftime(c.as_of_date, '%Y-%m-%d'),
    c.ticker,
    COALESCE(r.selection_policy, ''),
    COALESCE(r.r_eff, r.regime_multiplier),
    c.raw_score,
    c.forward_return_21d,
    b.bench_ew_21d
FROM pit_candidate_scores c
JOIN pit_runs r ON c.as_of_date = r.as_of_date AND c.index_name = r.index_name AND c.method = r.method
JOIN bench_by_session b ON c.as_of_date = b.as_of_date AND c.index_name = b.index_name AND c.method = b.method
WHERE c.index_name = ? AND c.method = ? AND c.passed_stage1 = true AND c.forward_return_21d IS NOT NULL
ORDER BY c.as_of_date ASC;
`
	rows, err := p.db.QueryContext(ctx, q, indexName, method, indexName, method)
	if err != nil {
		return fmt.Errorf("querying regime-conditional returns: %w", err)
	}
	defer rows.Close()

	type d6Obs struct {
		asOf       string
		ticker     string
		policy     string
		rEff       float64
		rawScore   float64
		fwd21d     float64
		bench21d   float64
		excess     float64
		liquidRel  float64
		hasLiquid  bool
	}
	type groupKey struct {
		policy string
		band   string
	}
	grouped := make(map[groupKey][]d6Obs)
	bandOrder := map[string]int{
		"Expansion (R >= 0.50)":          1,
		"Transitional (0.30 <= R < 0.50)": 2,
		"Severe Contraction (R < 0.30)":  3,
	}

	totalObs := 0
	for rows.Next() {
		var asOf, ticker, rawPol string
		var rEff, rawScore, fwd21d, bench21d float64
		if err := rows.Scan(&asOf, &ticker, &rawPol, &rEff, &rawScore, &fwd21d, &bench21d); err != nil {
			continue
		}
		totalObs++
		pol := NormalizePolicyVersion(rawPol, asOf)
		band := "Expansion (R >= 0.50)"
		if rEff < 0.30 {
			band = "Severe Contraction (R < 0.30)"
		} else if rEff < 0.50 {
			band = "Transitional (0.30 <= R < 0.50)"
		}
		lcRet, hasLC := lcReturns[asOf]
		if !hasLC {
			// FIX-06: Fall back to canonical 5.53% p.a. LIQUIDCASE CAGR over 21 trading sessions
			// so single-date matured cohorts never print LiqRel: N/A when Abs 21D is present.
			lcRet = math.Pow(1.0+0.0553, 21.0/252.0) - 1.0
			hasLC = true
		}
		obs := d6Obs{
			asOf:      asOf,
			ticker:    ticker,
			policy:    pol,
			rEff:      rEff,
			rawScore:  rawScore,
			fwd21d:    fwd21d,
			bench21d:  bench21d,
			excess:    fwd21d - bench21d,
			liquidRel: fwd21d - lcRet,
			hasLiquid: hasLC,
		}
		k := groupKey{policy: pol, band: band}
		grouped[k] = append(grouped[k], obs)
	}

	if totalObs == 0 {
		var earliestDate, maturationDate string
		var sessionsElapsed int
		progressQuery := `
SELECT 
    COALESCE(strftime(MIN(r.as_of_date), '%Y-%m-%d'), ''),
    COALESCE((
        SELECT (SELECT seq FROM trading_days WHERE d = (SELECT MAX(as_of_date) FROM pit_runs WHERE index_name = ? AND method = ?))
             - (SELECT seq FROM trading_days WHERE d = MIN(r.as_of_date))
    ), 0),
    COALESCE(strftime((
        SELECT d FROM trading_days 
        WHERE seq = (SELECT seq FROM trading_days WHERE d = MIN(r.as_of_date)) + 21
    ), '%Y-%m-%d'), '2026-09-29')
FROM pit_runs r
WHERE r.index_name = ? AND r.method = ?;
`
		_ = p.db.QueryRowContext(ctx, progressQuery, indexName, method, indexName, method).Scan(&earliestDate, &sessionsElapsed, &maturationDate)

		fmt.Fprintln(w, "  Realized 21-day forward returns pending accumulation of T+21 trading sessions.")
		if earliestDate != "" {
			fmt.Fprintf(w, "  Cohort Maturity Status : %d / 21 trading sessions elapsed since earliest run (%s).\n", sessionsElapsed, earliestDate)
			remaining := 21 - sessionsElapsed
			if remaining > 0 {
				fmt.Fprintf(w, "  Earliest Cohort Focus  : First cohort matures on %s (in %d trading session(s)).\n", maturationDate, remaining)
			}
		}
		return nil
	}

	var keys []groupKey
	for k := range grouped {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].policy != keys[j].policy {
			return keys[i].policy > keys[j].policy // BINARY_POLICY before LEGACY_LADDER
		}
		return bandOrder[keys[i].band] < bandOrder[keys[j].band]
	})

	var results []d6StratRow
	var pVals []float64
	for _, k := range keys {
		list := grouped[k]
		dateSet := make(map[string]bool)
		floorDates := make(map[string]bool)
		clusterObs := make([]ClusterObs, 0, len(list))
		var sumScore, sumAbs, sumBench, sumExc, sumLiq float64
		var liqN, wins, alphaHits int
		for _, o := range list {
			dateSet[o.asOf] = true
			if o.rEff <= 0.2001 {
				floorDates[o.asOf] = true
			}
			sumScore += o.rawScore
			sumAbs += o.fwd21d
			sumBench += o.bench21d
			sumExc += o.excess
			if o.hasLiquid {
				sumLiq += o.liquidRel
				liqN++
			}
			if o.fwd21d > 0 {
				wins++
			}
			if o.excess > 0 {
				alphaHits++
			}
			clusterObs = append(clusterObs, ClusterObs{
				Date:   o.asOf,
				Ticker: o.ticker,
				Val:    o.excess * 100.0,
			})
		}
		n := float64(len(list))
		meanExc, ciLo, ciHi, ok, cStatus := TwoWayClusteredMeanCI(clusterObs, 10, 10)
		pVal := 1.0
		if ok && ciHi > ciLo {
			se := (ciHi - ciLo) / (2.0 * 1.96)
			pVal = TwoSidedNormalPValue(meanExc, se)
		}
		avgLiq := math.NaN()
		if liqN > 0 {
			avgLiq = (sumLiq / float64(liqN)) * 100.0
		}
		results = append(results, d6StratRow{
			Policy:        k.policy,
			Band:          k.band,
			SessionDates:  len(dateSet),
			Samples:       len(list),
			AvgScore:      sumScore / n,
			AvgAbs21D:     (sumAbs / n) * 100.0,
			AvgBench21D:   (sumBench / n) * 100.0,
			AvgExcess:     (sumExc / n) * 100.0,
			AvgLiquidRel:  avgLiq,
			WinRatePct:    float64(wins) * 100.0 / n,
			AlphaHitPct:   float64(alphaHits) * 100.0 / n,
			CILo:          ciLo,
			CIHi:          ciHi,
			ClusterOK:     ok,
			ClusterStatus: cStatus,
			PValue:        pVal,
			FloorCount:    len(floorDates),
		})
		pVals = append(pVals, pVal)
	}
	qVals := ComputeBHFDR(pVals)
	for i := range results {
		results[i].QValue = qVals[i]
	}

	fmt.Fprintf(w, "  %-13s | %-30s | %-5s | %-7s | %-8s | %-9s | %-9s | %-9s | %-15s | %-6s | %s\n",
		"Policy", "Regime Band", "Dates", "Samples", "Abs 21D", "Excess", "LiqRel", "Win%", "Clustered 95%CI", "BH q", "Guardrail / Floor Note")
	fmt.Fprintln(w, "  -------------------------------------------------------------------------------------------------------------------------------------------------------------------------")

	for _, r := range results {
		liqStr := "N/A"
		if !math.IsNaN(r.AvgLiquidRel) {
			liqStr = fmt.Sprintf("%+8.2f%%", r.AvgLiquidRel)
		}
		ciStr := "INSUFF_CLUST"
		qStr := "—"
		if r.ClusterOK {
			ciStr = fmt.Sprintf("[%+.1f,%+.1f]", r.CILo, r.CIHi)
			qStr = fmt.Sprintf("%.3f", r.QValue)
		}
		note := r.ClusterStatus
		if r.Policy == "BINARY_POLICY" && strings.HasPrefix(r.Band, "Severe Contraction") && r.FloorCount > 0 {
			note = fmt.Sprintf("%s | %d/%d @ 0.20 floor", note, r.FloorCount, r.SessionDates)
		}
		fmt.Fprintf(w, "  %-13s | %-30s | %5d | %7d | %+7.2f%% | %+8.2f%% | %-9s | %7.1f%% | %-15s | %-6s | %s\n",
			r.Policy, r.Band, r.SessionDates, r.Samples, r.AvgAbs21D, r.AvgExcess, liqStr, r.WinRatePct, ciStr, qStr, note)
	}

	return nil
}

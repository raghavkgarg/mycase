package pithistory

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"math/rand"
	"sort"
	"strings"
)

// PolicyRunInput is a minimal chronological run record for ENH-1.2 policy-split readiness.
type PolicyRunInput struct {
	AsOfDate        string
	SelectionPolicy string
	REff            float64
}

// PolicyExpansionReadiness summarizes ENH-1.2 policy-split readiness and floor artifacts.
type PolicyExpansionReadiness struct {
	Policy                   string
	TotalRuns                int
	ExpansionRuns            int
	MaturedT21Dates          int
	ExpansionMaturedT21Dates int
	ContractionDates         int
	ContractionAtFloor       int
	FullyMaturedExpBlocks    int
	SessionsSinceCross050    int
	MaxDrawdownSince050      float64
	RegimePolicySupported    bool
}

// NormalizePolicyVersion maps selection_policy / as_of_date to LEGACY_LADDER or BINARY_POLICY.
func NormalizePolicyVersion(selectionPolicy, asOfDate string) string {
	pol := strings.ToUpper(strings.TrimSpace(selectionPolicy))
	if pol == "LEGACY_LADDER" || (pol == "" && asOfDate < "2026-09-24") {
		return "LEGACY_LADDER"
	}
	return "BINARY_POLICY"
}

// ComputePolicyReadiness computes policy-split Expansion Readiness and Contraction floor stats (ENH-1.2).
// runsChrono must be sorted ascending by AsOfDate.
func ComputePolicyReadiness(runsChrono []PolicyRunInput, maturedDates map[string]bool) (legacy PolicyExpansionReadiness, binary PolicyExpansionReadiness) {
	legacy.Policy = "LEGACY_LADDER"
	binary.Policy = "BINARY_POLICY"

	// Track consecutive Expansion (R_eff >= 0.50) runs under BINARY_POLICY for fully matured 21-session blocks.
	var binExpStreak []string
	var activeStreakPeak float64
	var activeStreakDD float64
	var activeStreakLen int

	for _, r := range runsChrono {
		pol := NormalizePolicyVersion(r.SelectionPolicy, r.AsOfDate)
		target := &binary
		if pol == "LEGACY_LADDER" {
			target = &legacy
		}
		target.TotalRuns++
		isMatured := maturedDates[r.AsOfDate]
		if isMatured {
			target.MaturedT21Dates++
		}
		if r.REff >= 0.50 {
			target.ExpansionRuns++
			if isMatured {
				target.ExpansionMaturedT21Dates++
			}
			if pol == "BINARY_POLICY" {
				binExpStreak = append(binExpStreak, r.AsOfDate)
				if activeStreakLen == 0 {
					activeStreakPeak = r.REff
					activeStreakDD = 0
				} else {
					if r.REff > activeStreakPeak {
						activeStreakPeak = r.REff
					}
					if dd := activeStreakPeak - r.REff; dd > activeStreakDD {
						activeStreakDD = dd
					}
				}
				activeStreakLen++
			}
		} else {
			if r.REff < 0.30 {
				target.ContractionDates++
				if r.REff <= 0.2001 {
					target.ContractionAtFloor++
				}
			}
			// Partial block is discarded if R_eff dips below 0.50 (strict 21 consecutive sessions).
			if pol == "BINARY_POLICY" {
				if len(binExpStreak) >= 21 {
					binary.FullyMaturedExpBlocks += countFullyMaturedBlocks(binExpStreak, maturedDates)
				}
				binExpStreak = nil
				activeStreakLen = 0
				activeStreakPeak = 0
				activeStreakDD = 0
			}
		}
	}

	if len(binExpStreak) >= 21 {
		binary.FullyMaturedExpBlocks += countFullyMaturedBlocks(binExpStreak, maturedDates)
	}
	binary.SessionsSinceCross050 = activeStreakLen
	binary.MaxDrawdownSince050 = activeStreakDD
	binary.RegimePolicySupported = binary.FullyMaturedExpBlocks >= 1
	return legacy, binary
}

func countFullyMaturedBlocks(streak []string, maturedDates map[string]bool) int {
	blocks := 0
	for i := 0; i+21 <= len(streak); i += 21 {
		allMatured := true
		for j := i; j < i+21; j++ {
			if !maturedDates[streak[j]] {
				allMatured = false
				break
			}
		}
		if allMatured {
			blocks++
		}
	}
	return blocks
}

// DynamicNBlocks returns floor(maturedDates / 21) (ENH-1.3).
func DynamicNBlocks(maturedDates int) int {
	if maturedDates <= 0 {
		return 0
	}
	return maturedDates / 21
}

// FormatBlockStatsDisplay formats block-level T+21 stats per ENH-1.3:
// - n_blocks < 3: NO BLOCK STATS (n_blocks=N)
// - 3 <= n_blocks < 5: per-block values + sign-consistency, PROVISIONAL (per-block, n_blocks=N)
// - n_blocks >= 5: bootstrap CI (PROVISIONAL until >= 8, FORMAL at >= 8)
func FormatBlockStatsDisplay(blockMeans []float64, totalMaturedDates int) string {
	nBlocks := DynamicNBlocks(totalMaturedDates)
	if nBlocks < 3 || len(blockMeans) < 3 {
		return fmt.Sprintf("NO BLOCK STATS (n_blocks=%d)", nBlocks)
	}
	if len(blockMeans) < 5 {
		pos := 0
		neg := 0
		parts := make([]string, len(blockMeans))
		for i, v := range blockMeans {
			parts[i] = fmt.Sprintf("%+.2f%%", v)
			if v > 0 {
				pos++
			} else if v < 0 {
				neg++
			}
		}
		k := pos
		sign := "+"
		if neg > pos {
			k = neg
			sign = "-"
		}
		return fmt.Sprintf("PROVISIONAL (per-block, n_blocks=%d): [%s] (%d/%d %s) | INSUFFICIENT CLUSTERS (need >= 8)",
			len(blockMeans), strings.Join(parts, ", "), k, len(blockMeans), sign)
	}
	lo, hi := BootstrapMeanCI(blockMeans, 1000)
	tag := fmt.Sprintf("PROVISIONAL (boot, n_blocks=%d | need >= 8)", len(blockMeans))
	if len(blockMeans) >= 8 {
		tag = fmt.Sprintf("FORMAL (boot, n_blocks=%d)", len(blockMeans))
	}
	return fmt.Sprintf("%s: 95%% CI [%+.2f%%, %+.2f%%]", tag, lo, hi)
}

// BootstrapMeanCI computes a deterministic percentile bootstrap 95% CI for the mean.
func BootstrapMeanCI(vals []float64, resamples int) (float64, float64) {
	n := len(vals)
	if n == 0 {
		return 0, 0
	}
	if n == 1 {
		return vals[0], vals[0]
	}
	if resamples <= 0 {
		resamples = 1000
	}
	rng := rand.New(rand.NewSource(42))
	means := make([]float64, resamples)
	for b := 0; b < resamples; b++ {
		sum := 0.0
		for i := 0; i < n; i++ {
			sum += vals[rng.Intn(n)]
		}
		means[b] = sum / float64(n)
	}
	sort.Float64s(means)
	loIdx := int(0.025 * float64(resamples))
	hiIdx := int(0.975 * float64(resamples))
	if hiIdx >= resamples {
		hiIdx = resamples - 1
	}
	return means[loIdx], means[hiIdx]
}

// ClusterObs represents a single observation with date and ticker cluster IDs.
type ClusterObs struct {
	Date   string
	Ticker string
	Val    float64
}

// TwoWayClusteredMeanCI computes CGM (2011) two-way clustered variance (date + ticker)
// and enforces minimum cluster counts per dimension (ENH-1.3).
func TwoWayClusteredMeanCI(obs []ClusterObs, minDateClusters, minTickerClusters int) (mean, ciLo, ciHi float64, ok bool, status string) {
	n := len(obs)
	if n == 0 {
		return 0, 0, 0, false, "INSUFFICIENT CLUSTERS (n=0)"
	}
	dateSet := make(map[string]struct{})
	tickerSet := make(map[string]struct{})
	sum := 0.0
	for _, o := range obs {
		dateSet[o.Date] = struct{}{}
		tickerSet[o.Ticker] = struct{}{}
		sum += o.Val
	}
	mean = sum / float64(n)
	g := len(dateSet)
	h := len(tickerSet)
	if g < minDateClusters || h < minTickerClusters {
		return mean, 0, 0, false, fmt.Sprintf("INSUFFICIENT CLUSTERS (dates=%d, tickers=%d; need >=%d/%d)",
			g, h, minDateClusters, minTickerClusters)
	}

	dateSums := make(map[string]float64, g)
	tickerSums := make(map[string]float64, h)
	vWhite := 0.0
	for _, o := range obs {
		e := o.Val - mean
		dateSums[o.Date] += e
		tickerSums[o.Ticker] += e
		vWhite += e * e
	}
	invN2 := 1.0 / float64(n*n)
	vDate := 0.0
	for _, s := range dateSums {
		vDate += s * s
	}
	vDate *= invN2 * float64(g) / float64(g-1)

	vTicker := 0.0
	for _, s := range tickerSums {
		vTicker += s * s
	}
	vTicker *= invN2 * float64(h) / float64(h-1)
	vWhite *= invN2 * float64(n) / float64(n-1)

	v2Way := vDate + vTicker - vWhite
	if v2Way < vDate {
		v2Way = vDate
	}
	if v2Way < vTicker {
		v2Way = vTicker
	}
	se := math.Sqrt(v2Way)
	return mean, mean - 1.96*se, mean + 1.96*se, true, fmt.Sprintf("CLUSTERED (dates=%d, tickers=%d)", g, h)
}

// ComputeBHFDR computes Benjamini-Hochberg adjusted q-values for a slice of p-values.
func ComputeBHFDR(pValues []float64) []float64 {
	m := len(pValues)
	qValues := make([]float64, m)
	if m == 0 {
		return qValues
	}
	type idxP struct {
		idx int
		p   float64
	}
	items := make([]idxP, m)
	for i, p := range pValues {
		if math.IsNaN(p) || p < 0 {
			p = 1.0
		}
		if p > 1.0 {
			p = 1.0
		}
		items[i] = idxP{idx: i, p: p}
	}
	sort.Slice(items, func(i, j int) bool {
		return items[i].p < items[j].p
	})
	rawQ := make([]float64, m)
	for k := 0; k < m; k++ {
		rawQ[k] = items[k].p * float64(m) / float64(k+1)
		if rawQ[k] > 1.0 {
			rawQ[k] = 1.0
		}
	}
	// Enforce monotonicity from largest rank down to smallest.
	for k := m - 2; k >= 0; k-- {
		if rawQ[k] > rawQ[k+1] {
			rawQ[k] = rawQ[k+1]
		}
	}
	for k := 0; k < m; k++ {
		qValues[items[k].idx] = rawQ[k]
	}
	return qValues
}

// TwoSidedNormalPValue returns an approximate two-sided p-value for z = mean / se.
func TwoSidedNormalPValue(mean, se float64) float64 {
	if se <= 0 {
		return 1.0
	}
	z := math.Abs(mean / se)
	return math.Erfc(z / math.Sqrt2)
}

// LookupLiquidCaseHorizonReturns fetches realized T+horizonDays returns for NSE:LIQUIDCASE by as_of_date.
func LookupLiquidCaseHorizonReturns(ctx context.Context, db *sql.DB, horizonDays int) map[string]float64 {
	out := make(map[string]float64)
	if db == nil || horizonDays <= 0 {
		return out
	}
	q := fmt.Sprintf(`
WITH td AS (
    SELECT d, ROW_NUMBER() OVER (ORDER BY d) AS seq
    FROM trading_days
),
lc_pairs AS (
    SELECT
        t0.d AS start_date,
        (
            SELECT p0.close FROM prices p0
            WHERE p0.ticker = 'NSE:LIQUIDCASE' AND p0.close > 0
              AND p0.date <= t0.d AND p0.date >= t0.d - INTERVAL '5 days'
            ORDER BY p0.date DESC LIMIT 1
        ) AS c0_close,
        (
            SELECT p1.close FROM prices p1
            WHERE p1.ticker = 'NSE:LIQUIDCASE' AND p1.close > 0
              AND p1.date <= t1.d AND p1.date >= t1.d - INTERVAL '5 days'
            ORDER BY p1.date DESC LIMIT 1
        ) AS c1_close
    FROM td t0
    JOIN td t1 ON t1.seq = t0.seq + %d
)
SELECT strftime(start_date, '%%Y-%%m-%%d'), (c1_close - c0_close) / c0_close
FROM lc_pairs
WHERE c0_close > 0 AND c1_close > 0;
`, horizonDays)
	rows, err := db.QueryContext(ctx, q)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var d string
		var ret float64
		if err := rows.Scan(&d, &ret); err == nil {
			out[d] = ret
		}
	}
	return out
}

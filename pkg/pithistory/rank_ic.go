package pithistory

import (
	"context"
	"fmt"
	"math"
	"math/rand/v2"
	"sort"
)

// DailyRankIC represents the Spearman Rank IC on a single trading date.
type DailyRankIC struct {
	Date          string
	Horizon       int
	SampleN       int
	SpearmanRho   float64
	BenchEWReturn float64
}

// RankICSummary encapsulates the aggregated multi-date factor predictive efficacy.
type RankICSummary struct {
	Horizon        int
	CohortType     string // "Universe" or "Stage-1 Survivors"
	DatesEvaluated int
	MeanRho        float64
	StdDevRho      float64
	StandardError  float64
	TStatistic     float64
	BootT          float64
	BootCILo       float64
	BootCIHi       float64
	BootPVal       float64
	PositiveHitPct float64
	Status         string
	DailyICs       []DailyRankIC
}

// rankItem holds a value and its original index for ranking with tie handling.
type rankItem struct {
	val float64
	idx int
}

// computeRanks calculates fractional ranks (1-based, average rank for ties).
func computeRanks(values []float64) []float64 {
	n := len(values)
	ranks := make([]float64, n)
	if n == 0 {
		return ranks
	}

	items := make([]rankItem, n)
	for i, v := range values {
		items[i] = rankItem{val: v, idx: i}
	}

	sort.Slice(items, func(i, j int) bool {
		return items[i].val < items[j].val
	})

	i := 0
	for i < n {
		j := i
		for j < n-1 && items[j+1].val == items[j].val {
			j++
		}
		// Average rank for tied items (1-indexed)
		rankSum := 0.0
		for k := i; k <= j; k++ {
			rankSum += float64(k + 1)
		}
		avgRank := rankSum / float64(j-i+1)
		for k := i; k <= j; k++ {
			ranks[items[k].idx] = avgRank
		}
		i = j + 1
	}

	return ranks
}

// ComputeSpearmanCorrelation computes Pearson correlation on ranks, correctly handling ties.
func ComputeSpearmanCorrelation(x, y []float64) float64 {
	if len(x) != len(y) || len(x) < 3 {
		return 0.0
	}
	rx := computeRanks(x)
	ry := computeRanks(y)

	n := float64(len(rx))
	var sumX, sumY float64
	for i := 0; i < len(rx); i++ {
		sumX += rx[i]
		sumY += ry[i]
	}
	meanX := sumX / n
	meanY := sumY / n

	var num, denX, denY float64
	for i := 0; i < len(rx); i++ {
		dx := rx[i] - meanX
		dy := ry[i] - meanY
		num += dx * dy
		denX += dx * dx
		denY += dy * dy
	}

	den := math.Sqrt(denX * denY)
	if den <= 1e-12 {
		return 0.0
	}
	return num / den
}

// ComputeHorizonRankIC evaluates daily Spearman Rank IC across historical dates for a given horizon.
func (p *DB) ComputeHorizonRankIC(ctx context.Context, indexName, method string, horizon int, stage1Only bool) (*RankICSummary, error) {
	cohortType := "Stage-1 Survivors"
	if !stage1Only {
		cohortType = "Universe (NTM)"
	}

	// 1. Fetch distinct candidate score dates where horizon sessions exist in trading_days
	dateQuery := `
WITH calendar_pairs AS (
    SELECT 
        d0.d::VARCHAR AS start_date,
        dh.d::VARCHAR AS exit_date
    FROM trading_days d0
    JOIN trading_days dh ON dh.seq = d0.seq + ?
)
SELECT DISTINCT strftime(s.as_of_date, '%Y-%m-%d') as dt, cp.exit_date
FROM v_pit_candidate_scores s
JOIN calendar_pairs cp ON strftime(s.as_of_date, '%Y-%m-%d') = cp.start_date
WHERE s.index_name = ? AND s.method = ?
ORDER BY dt ASC;
`
	rows, err := p.db.QueryContext(ctx, dateQuery, horizon, indexName, method)
	if err != nil {
		return nil, fmt.Errorf("querying eligible dates for horizon %d: %w", horizon, err)
	}
	defer rows.Close()

	type datePair struct {
		startDate string
		exitDate  string
	}
	var pairs []datePair
	for rows.Next() {
		var dp datePair
		if err := rows.Scan(&dp.startDate, &dp.exitDate); err == nil {
			pairs = append(pairs, dp)
		}
	}

	summary := &RankICSummary{
		Horizon:    horizon,
		CohortType: cohortType,
	}

	if len(pairs) == 0 {
		summary.Status = fmt.Sprintf("[PENDING: requires %d forward sessions; 0 cohorts matured]", horizon)
		return summary, nil
	}

	var rhos []float64
	positiveCount := 0

	for _, dp := range pairs {
		// Fetch scores and prices for this date pair
		// Panel A (stage1Only=true): only Stage-1 survivors with raw_score > 0
		// Panel B (stage1Only=false): full universe including zero-score tied rejects
		candQuery := `
SELECT 
    s.ticker,
    COALESCE(NULLIF(s.smoothed_score, 0.0), s.raw_score) AS rank_score,
    p0.close AS p0_close,
    ph.close AS ph_close
FROM v_pit_candidate_scores s
JOIN prices p0 ON s.ticker = p0.ticker AND p0.date = ?
JOIN prices ph ON s.ticker = ph.ticker AND ph.date = ?
WHERE s.as_of_date = ? 
  AND s.index_name = ? 
  AND s.method = ?
  AND (? = false OR s.passed_stage1 = true)
  AND (s.data_fetch_failed = false OR s.data_fetch_failed IS NULL)
  AND (? = false OR s.raw_score > 0.0)
  AND p0.close > 0 AND ph.close > 0;
`
		candRows, cErr := p.db.QueryContext(ctx, candQuery, dp.startDate, dp.exitDate, dp.startDate, indexName, method, stage1Only, stage1Only)
		if cErr != nil {
			continue
		}

		var rawScores []float64
		var fwdReturns []float64
		var retSum float64

		for candRows.Next() {
			var ticker string
			var rawScore, p0Close, phClose float64
			if err := candRows.Scan(&ticker, &rawScore, &p0Close, &phClose); err == nil {
				fwdRet := (phClose - p0Close) / p0Close
				rawScores = append(rawScores, rawScore)
				fwdReturns = append(fwdReturns, fwdRet)
				retSum += fwdRet
			}
		}
		candRows.Close()

		n := len(rawScores)
		if n < 5 {
			continue
		}

		meanRet := retSum / float64(n)
		excessReturns := make([]float64, n)
		for i, r := range fwdReturns {
			excessReturns[i] = r - meanRet
		}

		rho := ComputeSpearmanCorrelation(rawScores, excessReturns)
		rhos = append(rhos, rho)
		if rho > 0 {
			positiveCount++
		}

		summary.DailyICs = append(summary.DailyICs, DailyRankIC{
			Date:          dp.startDate,
			Horizon:       horizon,
			SampleN:       n,
			SpearmanRho:   rho,
			BenchEWReturn: meanRet,
		})
	}

	summary.DatesEvaluated = len(rhos)
	if len(rhos) == 0 {
		summary.Status = fmt.Sprintf("[PENDING: requires %d forward sessions; 0 cohorts matured]", horizon)
		return summary, nil
	}

	// Compute Mean Rho
	var sumRho float64
	for _, r := range rhos {
		sumRho += r
	}
	summary.MeanRho = sumRho / float64(len(rhos))

	T := len(rhos)
	if T > 1 {
		// Newey-West variance estimator for overlapping return horizons:
		// Lag truncation L = horizon - 1
		L := horizon - 1
		if L >= T {
			L = T - 1
		}

		// gamma_0 (sample variance)
		var gamma0 float64
		for _, r := range rhos {
			diff := r - summary.MeanRho
			gamma0 += diff * diff
		}
		gamma0 /= float64(T)

		omega := gamma0
		for l := 1; l <= L; l++ {
			var gammaL float64
			for t := l; t < T; t++ {
				gammaL += (rhos[t] - summary.MeanRho) * (rhos[t-l] - summary.MeanRho)
			}
			gammaL /= float64(T)

			// Bartlett kernel weight
			wL := 1.0 - float64(l)/float64(L+1)
			omega += 2.0 * wL * gammaL
		}

		if omega <= 0 {
			omega = gamma0
		}

		// Newey-West standard error of the mean
		summary.StandardError = math.Sqrt(omega / float64(T))
		summary.StdDevRho = math.Sqrt(gamma0 * float64(T) / float64(T-1))
		if summary.StandardError > 1e-9 {
			summary.TStatistic = summary.MeanRho / summary.StandardError
		}
	}

	summary.PositiveHitPct = float64(positiveCount) * 100.0 / float64(len(rhos))
	summary.BootT, summary.BootCILo, summary.BootCIHi, summary.BootPVal = ComputeStationaryBlockBootstrap(rhos, horizon, 2000, 42)

	effSamples := float64(summary.DatesEvaluated) / float64(horizon)
	if summary.DatesEvaluated < 10 || effSamples < 2.0 {
		summary.Status = fmt.Sprintf("n = %d dates (eff indep = %.1f) [INSUFFICIENT SAMPLE]", summary.DatesEvaluated, effSamples)
	} else if math.Abs(summary.TStatistic) < 1.96 {
		summary.Status = fmt.Sprintf("UNCONFIRMED / NOISY (|t_NW| = %.2f < 1.96)", math.Abs(summary.TStatistic))
	} else {
		summary.Status = "CONFIRMED (p < 0.05, NW-adj)"
	}

	return summary, nil
}

// PillarICSummary encapsulates the IC metrics of an individual factor pillar.
type PillarICSummary struct {
	PillarName     string
	DatesEvaluated int
	MeanRho        float64
	StdDevRho      float64
	TStatistic     float64
	PositiveHitPct float64
	Status         string
	Interpretation string
}

func summarizePillarRhos(rhos []float64, horizon int, pillarName, interp string) PillarICSummary {
	T := len(rhos)
	res := PillarICSummary{
		PillarName:     pillarName,
		DatesEvaluated: T,
		Interpretation: interp,
	}
	if T == 0 {
		res.Status = fmt.Sprintf("[PENDING: %d sessions]", horizon)
		return res
	}

	var sum float64
	posCount := 0
	for _, r := range rhos {
		sum += r
		if r > 0 {
			posCount++
		}
	}
	res.MeanRho = sum / float64(T)
	res.PositiveHitPct = float64(posCount) * 100.0 / float64(T)

	if T > 1 {
		L := horizon - 1
		if L >= T {
			L = T - 1
		}
		var gamma0 float64
		for _, r := range rhos {
			diff := r - res.MeanRho
			gamma0 += diff * diff
		}
		gamma0 /= float64(T)

		omega := gamma0
		for l := 1; l <= L; l++ {
			var gammaL float64
			for t := l; t < T; t++ {
				gammaL += (rhos[t] - res.MeanRho) * (rhos[t-l] - res.MeanRho)
			}
			gammaL /= float64(T)
			wL := 1.0 - float64(l)/float64(L+1)
			omega += 2.0 * wL * gammaL
		}
		if omega <= 0 {
			omega = gamma0
		}
		se := math.Sqrt(omega / float64(T))
		res.StdDevRho = math.Sqrt(gamma0 * float64(T) / float64(T-1))
		if se > 1e-9 {
			res.TStatistic = res.MeanRho / se
		}
	}

	effSamples := float64(T) / float64(horizon)
	if T < 10 || effSamples < 2.0 {
		res.Status = fmt.Sprintf("n = %d (eff indep = %.1f) [INSUFFICIENT SAMPLE]", T, effSamples)
	} else if math.Abs(res.TStatistic) < 1.96 {
		res.Status = fmt.Sprintf("UNCONFIRMED (|t_NW| = %.2f < 1.96)", math.Abs(res.TStatistic))
	} else {
		res.Status = "CONFIRMED (p < 0.05, NW-adj)"
	}
	return res
}

// ComputePillarRankIC evaluates daily Spearman Rank IC for each factor pillar at a given horizon.
func (p *DB) ComputePillarRankIC(ctx context.Context, indexName, method string, horizon int) ([]PillarICSummary, error) {
	// 1. Fetch eligible dates where horizon sessions exist
	dateQuery := `
WITH calendar_pairs AS (
    SELECT 
        d0.d::VARCHAR AS start_date,
        dh.d::VARCHAR AS exit_date
    FROM trading_days d0
    JOIN trading_days dh ON dh.seq = d0.seq + ?
)
SELECT DISTINCT strftime(s.as_of_date, '%Y-%m-%d') as dt, cp.exit_date
FROM v_pit_candidate_scores s
JOIN calendar_pairs cp ON strftime(s.as_of_date, '%Y-%m-%d') = cp.start_date
WHERE s.index_name = ? AND s.method = ?
ORDER BY dt ASC;
`
	rows, err := p.db.QueryContext(ctx, dateQuery, horizon, indexName, method)
	if err != nil {
		return nil, fmt.Errorf("querying eligible dates for pillar horizon %d: %w", horizon, err)
	}
	defer rows.Close()

	type datePair struct {
		startDate string
		exitDate  string
	}
	var pairs []datePair
	for rows.Next() {
		var dp datePair
		if err := rows.Scan(&dp.startDate, &dp.exitDate); err == nil {
			pairs = append(pairs, dp)
		}
	}

	if len(pairs) == 0 {
		return nil, nil
	}

	var rhosRaw, rhosRS, rhosVCP, rhosRVOL, rhosDeliv, rhosRDM, rhosBlended []float64

	candQuery := `
SELECT 
    s.ticker,
    s.raw_score,
    s.composite_rs,
    (0.75 - s.vcp_ratio) AS vcp_tightness,
    s.rvol_z_score,
    s.delivery_delta,
    COALESCE(s.rdm_10, 1.0) AS rdm_10,
    COALESCE(s.pillar4_blended, 0.0) AS pillar4_blended,
    p0.close AS p0_close,
    ph.close AS ph_close
FROM v_pit_candidate_scores s
JOIN prices p0 ON s.ticker = p0.ticker AND p0.date = ?
JOIN prices ph ON s.ticker = ph.ticker AND ph.date = ?
WHERE s.as_of_date = ? 
  AND s.index_name = ? 
  AND s.method = ?
  AND s.passed_stage1 = true
  AND (s.data_fetch_failed = false OR s.data_fetch_failed IS NULL)
  AND s.raw_score > 0.0
  AND p0.close > 0 AND ph.close > 0;
`

	for _, dp := range pairs {
		candRows, cErr := p.db.QueryContext(ctx, candQuery, dp.startDate, dp.exitDate, dp.startDate, indexName, method)
		if cErr != nil {
			continue
		}

		var rawScores, rsVals, vcpVals, rvolVals, delivVals, rdmVals, blendedVals, fwdReturns []float64
		var retSum float64

		for candRows.Next() {
			var ticker string
			var rawScore, compRS, vcpTight, rvolZ, delivDelta, rdm10, p4Blended, p0Close, phClose float64
			if err := candRows.Scan(&ticker, &rawScore, &compRS, &vcpTight, &rvolZ, &delivDelta, &rdm10, &p4Blended, &p0Close, &phClose); err == nil {
				fwdRet := (phClose - p0Close) / p0Close
				rawScores = append(rawScores, rawScore)
				rsVals = append(rsVals, compRS)
				vcpVals = append(vcpVals, vcpTight)
				rvolVals = append(rvolVals, rvolZ)
				delivVals = append(delivVals, delivDelta)
				rdmVals = append(rdmVals, rdm10)
				blendedVals = append(blendedVals, p4Blended)
				fwdReturns = append(fwdReturns, fwdRet)
				retSum += fwdRet
			}
		}
		candRows.Close()

		n := len(rawScores)
		if n < 5 {
			continue
		}

		meanRet := retSum / float64(n)
		excessReturns := make([]float64, n)
		for i, r := range fwdReturns {
			excessReturns[i] = r - meanRet
		}

		rhosRaw = append(rhosRaw, ComputeSpearmanCorrelation(rawScores, excessReturns))
		rhosRS = append(rhosRS, ComputeSpearmanCorrelation(rsVals, excessReturns))
		rhosVCP = append(rhosVCP, ComputeSpearmanCorrelation(vcpVals, excessReturns))
		rhosRVOL = append(rhosRVOL, ComputeSpearmanCorrelation(rvolVals, excessReturns))
		rhosDeliv = append(rhosDeliv, ComputeSpearmanCorrelation(delivVals, excessReturns))
		rhosRDM = append(rhosRDM, ComputeSpearmanCorrelation(rdmVals, excessReturns))
		rhosBlended = append(rhosBlended, ComputeSpearmanCorrelation(blendedVals, excessReturns))
	}

	pillars := []PillarICSummary{
		summarizePillarRhos(rhosRS, horizon, "Pillar 1: Composite RS", "Primary Momentum Engine"),
		summarizePillarRhos(rhosVCP, horizon, "Pillar 2: VCP Base Tightness", "Volatility Coil Pre-Breakout"),
		summarizePillarRhos(rhosDeliv, horizon, "Pillar 4: Institutional Deliv Δ", "Single-Day Accumulation Spike"),
		summarizePillarRhos(rhosRVOL, horizon, "Pillar 3: RVOL Footprint", "Short-Term Shock / Exhaustion"),
		summarizePillarRhos(rhosRaw, horizon, "Integrated Raw Score (Spot)", "Unsmoothed Multi-Factor Model"),
	}

	return pillars, nil
}

// ScoreAccelICReport captures univariate and residualized IC evaluation for ScoreAccel.
type ScoreAccelICReport struct {
	Horizon        int
	DatesEvaluated int
	Univariate     PillarICSummary
	Residualized   PillarICSummary
}

// ComputeScoreAccelRankIC evaluates daily Spearman Rank IC for ScoreAccel:
// 1. Univariate IC: Daily Spearman rho(ScoreAccel, FwdExcessReturn).
// 2. Residualized (Incremental) IC: Cross-sectional OLS regression ScoreAccel = alpha + beta*RawScore + eps,
//    then computing Spearman rho(eps, FwdExcessReturn) to measure non-redundant signal orthogonal to score levels.
func (p *DB) ComputeScoreAccelRankIC(ctx context.Context, indexName, method string, horizon int) (*ScoreAccelICReport, error) {
	dateQuery := `
WITH calendar_pairs AS (
    SELECT 
        d0.d::VARCHAR AS start_date,
        dh.d::VARCHAR AS exit_date
    FROM trading_days d0
    JOIN trading_days dh ON dh.seq = d0.seq + ?
)
SELECT DISTINCT strftime(s.as_of_date, '%Y-%m-%d') as dt, cp.exit_date
FROM v_pit_candidate_scores s
JOIN calendar_pairs cp ON strftime(s.as_of_date, '%Y-%m-%d') = cp.start_date
WHERE s.index_name = ? AND s.method = ?
ORDER BY dt ASC;
`
	rows, err := p.db.QueryContext(ctx, dateQuery, horizon, indexName, method)
	if err != nil {
		return nil, fmt.Errorf("querying eligible dates for score_accel horizon %d: %w", horizon, err)
	}
	defer rows.Close()

	type datePair struct {
		startDate string
		exitDate  string
	}
	var pairs []datePair
	for rows.Next() {
		var dp datePair
		if err := rows.Scan(&dp.startDate, &dp.exitDate); err == nil {
			pairs = append(pairs, dp)
		}
	}
	if len(pairs) == 0 {
		return nil, nil
	}

	var rhosUnivariate, rhosResidualized []float64

	candQuery := `
SELECT 
    s.ticker,
    s.raw_score,
    COALESCE(s.score_accel, 0.0) AS score_accel,
    p0.close AS p0_close,
    ph.close AS ph_close
FROM v_pit_candidate_scores s
JOIN prices p0 ON s.ticker = p0.ticker AND p0.date = ?
JOIN prices ph ON s.ticker = ph.ticker AND ph.date = ?
WHERE s.as_of_date = ? 
  AND s.index_name = ? 
  AND s.method = ?
  AND s.passed_stage1 = true
  AND (s.data_fetch_failed = false OR s.data_fetch_failed IS NULL)
  AND s.raw_score > 0.0
  AND p0.close > 0 AND ph.close > 0;
`

	for _, dp := range pairs {
		candRows, cErr := p.db.QueryContext(ctx, candQuery, dp.startDate, dp.exitDate, dp.startDate, indexName, method)
		if cErr != nil {
			continue
		}

		var rawScores, accelScores, fwdReturns []float64
		var retSum, xSum, ySum float64

		for candRows.Next() {
			var ticker string
			var rawScore, scoreAccel, p0Close, phClose float64
			if err := candRows.Scan(&ticker, &rawScore, &scoreAccel, &p0Close, &phClose); err == nil {
				fwdRet := (phClose - p0Close) / p0Close
				rawScores = append(rawScores, rawScore)
				accelScores = append(accelScores, scoreAccel)
				fwdReturns = append(fwdReturns, fwdRet)
				retSum += fwdRet
				xSum += rawScore
				ySum += scoreAccel
			}
		}
		candRows.Close()

		n := len(rawScores)
		if n < 5 {
			continue
		}

		meanRet := retSum / float64(n)
		excessReturns := make([]float64, n)
		for i, r := range fwdReturns {
			excessReturns[i] = r - meanRet
		}

		// 1. Univariate IC: rho(ScoreAccel, ExcessReturn)
		rhosUnivariate = append(rhosUnivariate, ComputeSpearmanCorrelation(accelScores, excessReturns))

		// 2. Residualized (Incremental) IC via Cross-Sectional OLS:
		// Regress ScoreAccel (Y) on RawScore (X): ScoreAccel = alpha + beta*RawScore + eps
		meanX := xSum / float64(n)
		meanY := ySum / float64(n)
		var covXY, varX float64
		for i := 0; i < n; i++ {
			dx := rawScores[i] - meanX
			dy := accelScores[i] - meanY
			covXY += dx * dy
			varX += dx * dx
		}

		residuals := make([]float64, n)
		if varX > 1e-6 {
			beta := covXY / varX
			alpha := meanY - (beta * meanX)
			for i := 0; i < n; i++ {
				fitted := alpha + (beta * rawScores[i])
				residuals[i] = accelScores[i] - fitted
			}
		} else {
			for i := 0; i < n; i++ {
				residuals[i] = accelScores[i] - meanY
			}
		}

		rhosResidualized = append(rhosResidualized, ComputeSpearmanCorrelation(residuals, excessReturns))
	}

	report := &ScoreAccelICReport{
		Horizon:        horizon,
		DatesEvaluated: len(rhosUnivariate),
		Univariate:     summarizePillarRhos(rhosUnivariate, horizon, "ScoreAccel (Univariate)", "Raw Standardized Velocity"),
		Residualized:   summarizePillarRhos(rhosResidualized, horizon, "ScoreAccel (Residualized)", "Orthogonal Incremental Alpha"),
	}

	return report, nil
}

// ComputeStationaryBlockBootstrap performs a deterministic Politis-Romano stationary block bootstrap
// with geometric block length (mean = avgBlockLen) and returns (bootT, ciLo, ciHi, twoSidedP).
func ComputeStationaryBlockBootstrap(series []float64, avgBlockLen, nBoot int, seed uint64) (bootT, ciLo, ciHi, pVal float64) {
	T := len(series)
	if T < 3 || nBoot <= 0 {
		return 0, 0, 0, 1.0
	}
	if avgBlockLen < 1 {
		avgBlockLen = 1
	}
	p := 1.0 / float64(avgBlockLen)
	rng := rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15))

	var obsSum float64
	for _, v := range series {
		obsSum += v
	}
	obsMean := obsSum / float64(T)

	means := make([]float64, nBoot)
	var bootSum float64
	for b := 0; b < nBoot; b++ {
		pos := rng.IntN(T)
		var sum float64
		for t := 0; t < T; t++ {
			sum += series[pos]
			if rng.Float64() < p {
				pos = rng.IntN(T)
			} else {
				pos = (pos + 1) % T
			}
		}
		m := sum / float64(T)
		means[b] = m
		bootSum += m
	}

	bootMean := bootSum / float64(nBoot)
	var bootVar float64
	extreme := 0
	for _, m := range means {
		d := m - bootMean
		bootVar += d * d
		if math.Abs(d) >= math.Abs(obsMean) {
			extreme++
		}
	}
	bootSE := math.Sqrt(bootVar / float64(max(1, nBoot-1)))
	if bootSE > 1e-9 {
		bootT = obsMean / bootSE
	}
	pVal = float64(extreme) / float64(nBoot)

	sorted := make([]float64, nBoot)
	copy(sorted, means)
	sort.Float64s(sorted)
	loIdx := int(math.Floor(0.025 * float64(nBoot-1)))
	hiIdx := int(math.Ceil(0.975 * float64(nBoot-1)))
	ciLo = sorted[loIdx]
	ciHi = sorted[hiIdx]
	return bootT, ciLo, ciHi, pVal
}

// ComputeNormal2SidedP computes the two-sided p-value for a z/t statistic under N(0,1).
func ComputeNormal2SidedP(tVal float64) float64 {
	return math.Erfc(math.Abs(tVal) / math.Sqrt2)
}

// ComputeBenjaminiHochbergFDR converts raw p-values into step-up BH FDR q-values.
func ComputeBenjaminiHochbergFDR(pValues []float64) []float64 {
	m := len(pValues)
	if m == 0 {
		return nil
	}
	type idxP struct {
		idx int
		p   float64
	}
	items := make([]idxP, m)
	for i, p := range pValues {
		items[i] = idxP{idx: i, p: p}
	}
	sort.Slice(items, func(i, j int) bool {
		return items[i].p < items[j].p
	})
	q := make([]float64, m)
	prev := 1.0
	for r := m - 1; r >= 0; r-- {
		val := items[r].p * float64(m) / float64(r+1)
		if val < prev {
			prev = val
		}
		if prev > 1.0 {
			prev = 1.0
		}
		q[items[r].idx] = prev
	}
	return q
}

// BootstrapMedianCI computes a deterministic i.i.d. 95% percentile bootstrap CI for the sample median.
func BootstrapMedianCI(values []float64, nBoot int, seed uint64) (lo, hi float64) {
	n := len(values)
	if n == 0 || nBoot <= 0 {
		return 0, 0
	}
	if n == 1 {
		return values[0], values[0]
	}
	sortedIn := make([]float64, n)
	copy(sortedIn, values)
	sort.Float64s(sortedIn)

	rng := rand.New(rand.NewPCG(seed, seed^0x517cc1b727220a95))
	meds := make([]float64, nBoot)
	sample := make([]float64, n)
	for b := 0; b < nBoot; b++ {
		for i := 0; i < n; i++ {
			sample[i] = sortedIn[rng.IntN(n)]
		}
		sort.Float64s(sample)
		if n%2 == 1 {
			meds[b] = sample[n/2]
		} else {
			meds[b] = 0.5 * (sample[n/2-1] + sample[n/2])
		}
	}
	sort.Float64s(meds)
	loIdx := int(math.Floor(0.025 * float64(nBoot-1)))
	hiIdx := int(math.Ceil(0.975 * float64(nBoot-1)))
	return meds[loIdx], meds[hiIdx]
}

// RegimeRankICRow holds regime-conditioned Spearman Rank IC diagnostics for Stage-1 survivors.
type RegimeRankICRow struct {
	BandLabel    string
	Dates        int
	SmoothIC     float64
	SmoothTNW    float64
	SmoothBootT  float64
	SmoothHitPct float64
	RawIC        float64
	P1RS         float64
	P2VCP        float64
	P3RVOL       float64
	P4Deliv      float64
	AccelResidIC float64
	Status       string
}

// ComputeRegimeRankIC splits Stage-1 survivor Rank IC into Expansion (R_eff >= 0.50),
// Transitional (0.30 <= R_eff < 0.50), and Contraction (R_eff < 0.30) bands.
func (p *DB) ComputeRegimeRankIC(ctx context.Context, indexName, method string, horizon int) ([]RegimeRankICRow, error) {
	dateQuery := `
WITH calendar_pairs AS (
    SELECT 
        d0.d::VARCHAR AS start_date,
        dh.d::VARCHAR AS exit_date
    FROM trading_days d0
    JOIN trading_days dh ON dh.seq = d0.seq + ?
)
SELECT DISTINCT strftime(s.as_of_date, '%Y-%m-%d') AS dt, cp.exit_date, COALESCE(r.r_eff, r.regime_multiplier, 0.20) AS r_eff
FROM v_pit_candidate_scores s
JOIN calendar_pairs cp ON strftime(s.as_of_date, '%Y-%m-%d') = cp.start_date
JOIN v_pit_runs r ON s.as_of_date = r.as_of_date AND s.index_name = r.index_name AND s.method = r.method
WHERE s.index_name = ? AND s.method = ?
ORDER BY dt ASC;
`
	rows, err := p.db.QueryContext(ctx, dateQuery, horizon, indexName, method)
	if err != nil {
		return nil, fmt.Errorf("querying regime dates for horizon %d: %w", horizon, err)
	}
	defer rows.Close()

	type datePair struct {
		startDate string
		exitDate  string
		rEff      float64
	}
	var pairs []datePair
	for rows.Next() {
		var dp datePair
		if err := rows.Scan(&dp.startDate, &dp.exitDate, &dp.rEff); err == nil {
			pairs = append(pairs, dp)
		}
	}
	if len(pairs) == 0 {
		return nil, nil
	}

	candQuery := `
SELECT 
    COALESCE(NULLIF(s.smoothed_score, 0.0), s.raw_score) AS sm_score,
    s.raw_score,
    s.composite_rs,
    (0.75 - s.vcp_ratio) AS vcp_tight,
    s.rvol_z_score,
    s.delivery_delta,
    COALESCE(s.score_accel, 0.0) AS score_accel,
    p0.close AS p0_close,
    ph.close AS ph_close
FROM v_pit_candidate_scores s
JOIN prices p0 ON s.ticker = p0.ticker AND p0.date = ?
JOIN prices ph ON s.ticker = ph.ticker AND ph.date = ?
WHERE s.as_of_date = ?
  AND s.index_name = ?
  AND s.method = ?
  AND s.passed_stage1 = true
  AND (s.data_fetch_failed = false OR s.data_fetch_failed IS NULL)
  AND s.raw_score > 0.0
  AND p0.close > 0 AND ph.close > 0;
`
	type bandSeries struct {
		smooth, raw, p1, p2, p3, p4, accelRes []float64
	}
	bands := map[string]*bandSeries{
		"EXP":   {},
		"TRANS": {},
		"CONTR": {},
	}

	for _, dp := range pairs {
		cRows, cErr := p.db.QueryContext(ctx, candQuery, dp.startDate, dp.exitDate, dp.startDate, indexName, method)
		if cErr != nil {
			continue
		}
		var sm, raw, p1, p2, p3, p4, acc, fwd []float64
		var retSum, rawSum, accSum float64
		for cRows.Next() {
			var vSm, vRaw, vP1, vP2, vP3, vP4, vAcc, p0c, phc float64
			if err := cRows.Scan(&vSm, &vRaw, &vP1, &vP2, &vP3, &vP4, &vAcc, &p0c, &phc); err == nil {
				r := (phc - p0c) / p0c
				sm = append(sm, vSm)
				raw = append(raw, vRaw)
				p1 = append(p1, vP1)
				p2 = append(p2, vP2)
				p3 = append(p3, vP3)
				p4 = append(p4, vP4)
				acc = append(acc, vAcc)
				fwd = append(fwd, r)
				retSum += r
				rawSum += vRaw
				accSum += vAcc
			}
		}
		cRows.Close()

		n := len(sm)
		if n < 5 {
			continue
		}
		meanRet := retSum / float64(n)
		exc := make([]float64, n)
		for i, r := range fwd {
			exc[i] = r - meanRet
		}
		meanRaw := rawSum / float64(n)
		meanAcc := accSum / float64(n)
		var covXY, varX float64
		for i := 0; i < n; i++ {
			dx := raw[i] - meanRaw
			dy := acc[i] - meanAcc
			covXY += dx * dy
			varX += dx * dx
		}
		accRes := make([]float64, n)
		if varX > 1e-6 {
			beta := covXY / varX
			for i := 0; i < n; i++ {
				accRes[i] = acc[i] - (meanAcc + beta*(raw[i]-meanRaw))
			}
		} else {
			for i := 0; i < n; i++ {
				accRes[i] = acc[i] - meanAcc
			}
		}

		key := "CONTR"
		if dp.rEff >= 0.50 {
			key = "EXP"
		} else if dp.rEff >= 0.30 {
			key = "TRANS"
		}
		b := bands[key]
		b.smooth = append(b.smooth, ComputeSpearmanCorrelation(sm, exc))
		b.raw = append(b.raw, ComputeSpearmanCorrelation(raw, exc))
		b.p1 = append(b.p1, ComputeSpearmanCorrelation(p1, exc))
		b.p2 = append(b.p2, ComputeSpearmanCorrelation(p2, exc))
		b.p3 = append(b.p3, ComputeSpearmanCorrelation(p3, exc))
		b.p4 = append(b.p4, ComputeSpearmanCorrelation(p4, exc))
		b.accelRes = append(b.accelRes, ComputeSpearmanCorrelation(accRes, exc))
	}

	order := []struct {
		key, label string
	}{
		{"EXP", "Expansion (R_eff >= 0.50)"},
		{"TRANS", "Transitional (0.30..0.50)"},
		{"CONTR", "Contraction (R_eff < 0.30)"},
	}
	var out []RegimeRankICRow
	for _, o := range order {
		b := bands[o.key]
		if len(b.smooth) == 0 {
			continue
		}
		smSum := summarizePillarRhos(b.smooth, horizon, o.label, "")
		rawSum := summarizePillarRhos(b.raw, horizon, "", "")
		p1Sum := summarizePillarRhos(b.p1, horizon, "", "")
		p2Sum := summarizePillarRhos(b.p2, horizon, "", "")
		p3Sum := summarizePillarRhos(b.p3, horizon, "", "")
		p4Sum := summarizePillarRhos(b.p4, horizon, "", "")
		accSum := summarizePillarRhos(b.accelRes, horizon, "", "")
		bootT, _, _, _ := ComputeStationaryBlockBootstrap(b.smooth, horizon, 2000, 42)
		status := "OK"
		if len(b.smooth) < 10 {
			status = fmt.Sprintf("[INSUFFICIENT SAMPLE (n=%d < 10)]", len(b.smooth))
		} else if math.Abs(smSum.TStatistic) >= 1.96 {
			status = "CONFIRMED (|t_NW| >= 1.96)"
		} else {
			status = fmt.Sprintf("UNCONFIRMED (|t_NW|=%.2f < 1.96)", math.Abs(smSum.TStatistic))
		}
		out = append(out, RegimeRankICRow{
			BandLabel:    o.label,
			Dates:        len(b.smooth),
			SmoothIC:     smSum.MeanRho,
			SmoothTNW:    smSum.TStatistic,
			SmoothBootT:  bootT,
			SmoothHitPct: smSum.PositiveHitPct,
			RawIC:        rawSum.MeanRho,
			P1RS:         p1Sum.MeanRho,
			P2VCP:        p2Sum.MeanRho,
			P3RVOL:       p3Sum.MeanRho,
			P4Deliv:      p4Sum.MeanRho,
			AccelResidIC: accSum.MeanRho,
			Status:       status,
		})
	}
	return out, nil
}

// FamaMacBethFactorRow holds OLS and Rank Fama-MacBeth partial slope diagnostics for one factor.
type FamaMacBethFactorRow struct {
	FactorName string
	OLSSlope   float64
	OLSTNW     float64
	OLSBootT   float64
	OLSHitPct  float64
	RankBeta   float64
	RankTNW    float64
	RankHitPct float64
}

// FamaMacBethReport encapsulates 5-factor Fama-MacBeth cross-sectional regressions.
type FamaMacBethReport struct {
	Horizon        int
	DatesEvaluated int
	Factors        []FamaMacBethFactorRow
}

// solveLinearSystem solves A*x = b for small dense systems using partial-pivoting Gaussian elimination.
func solveLinearSystem(A [][]float64, b []float64) ([]float64, bool) {
	n := len(b)
	M := make([][]float64, n)
	rhs := make([]float64, n)
	for i := 0; i < n; i++ {
		M[i] = make([]float64, n)
		copy(M[i], A[i])
		rhs[i] = b[i]
	}
	for col := 0; col < n; col++ {
		pivot := col
		maxAbs := math.Abs(M[col][col])
		for row := col + 1; row < n; row++ {
			if v := math.Abs(M[row][col]); v > maxAbs {
				maxAbs = v
				pivot = row
			}
		}
		if maxAbs < 1e-10 {
			return nil, false
		}
		if pivot != col {
			M[col], M[pivot] = M[pivot], M[col]
			rhs[col], rhs[pivot] = rhs[pivot], rhs[col]
		}
		diag := M[col][col]
		for row := col + 1; row < n; row++ {
			factor := M[row][col] / diag
			if factor == 0 {
				continue
			}
			for k := col; k < n; k++ {
				M[row][k] -= factor * M[col][k]
			}
			rhs[row] -= factor * rhs[col]
		}
	}
	x := make([]float64, n)
	for row := n - 1; row >= 0; row-- {
		sum := rhs[row]
		for k := row + 1; k < n; k++ {
			sum -= M[row][k] * x[k]
		}
		x[row] = sum / M[row][row]
	}
	return x, true
}

func fitOLS5(features [5][]float64, target []float64) ([5]float64, bool) {
	var out [5]float64
	n := len(target)
	if n < 15 {
		return out, false
	}
	// Columns: [1, z0, z1, z2, z3, z4]
	cols := make([][]float64, 6)
	cols[0] = make([]float64, n)
	for i := 0; i < n; i++ {
		cols[0][i] = 1.0
	}
	for j := 0; j < 5; j++ {
		var sum float64
		for _, v := range features[j] {
			sum += v
		}
		mean := sum / float64(n)
		var sq float64
		for _, v := range features[j] {
			d := v - mean
			sq += d * d
		}
		sd := math.Sqrt(sq / float64(n))
		if sd <= 1e-9 {
			return out, false
		}
		z := make([]float64, n)
		for i, v := range features[j] {
			z[i] = (v - mean) / sd
		}
		cols[j+1] = z
	}
	A := make([][]float64, 6)
	b := make([]float64, 6)
	for r := 0; r < 6; r++ {
		A[r] = make([]float64, 6)
		var ySum float64
		for i := 0; i < n; i++ {
			ySum += cols[r][i] * target[i]
		}
		b[r] = ySum
		for c := r; c < 6; c++ {
			var xSum float64
			for i := 0; i < n; i++ {
				xSum += cols[r][i] * cols[c][i]
			}
			A[r][c] = xSum
		}
	}
	for r := 0; r < 6; r++ {
		for c := 0; c < r; c++ {
			A[r][c] = A[c][r]
		}
	}
	sol, ok := solveLinearSystem(A, b)
	if !ok {
		return out, false
	}
	for j := 0; j < 5; j++ {
		out[j] = sol[j+1]
	}
	return out, true
}

// ComputeFamaMacBeth runs daily 5-factor cross-sectional regressions (OLS %/SD & Rank beta)
// across Stage-1 survivors and aggregates slopes with Newey-West and Stationary Block Bootstrap.
func (p *DB) ComputeFamaMacBeth(ctx context.Context, indexName, method string, horizon int) (*FamaMacBethReport, error) {
	dateQuery := `
WITH calendar_pairs AS (
    SELECT d0.d::VARCHAR AS start_date, dh.d::VARCHAR AS exit_date
    FROM trading_days d0
    JOIN trading_days dh ON dh.seq = d0.seq + ?
)
SELECT DISTINCT strftime(s.as_of_date, '%Y-%m-%d') AS dt, cp.exit_date
FROM v_pit_candidate_scores s
JOIN calendar_pairs cp ON strftime(s.as_of_date, '%Y-%m-%d') = cp.start_date
WHERE s.index_name = ? AND s.method = ?
ORDER BY dt ASC;
`
	rows, err := p.db.QueryContext(ctx, dateQuery, horizon, indexName, method)
	if err != nil {
		return nil, fmt.Errorf("querying Fama-MacBeth dates for horizon %d: %w", horizon, err)
	}
	defer rows.Close()

	type datePair struct {
		startDate, exitDate string
	}
	var pairs []datePair
	for rows.Next() {
		var dp datePair
		if err := rows.Scan(&dp.startDate, &dp.exitDate); err == nil {
			pairs = append(pairs, dp)
		}
	}
	if len(pairs) == 0 {
		return nil, nil
	}

	candQuery := `
SELECT 
    s.composite_rs,
    (0.75 - s.vcp_ratio) AS vcp_tight,
    s.rvol_z_score,
    s.delivery_delta,
    COALESCE(s.score_accel, 0.0) AS score_accel,
    p0.close AS p0_close,
    ph.close AS ph_close
FROM v_pit_candidate_scores s
JOIN prices p0 ON s.ticker = p0.ticker AND p0.date = ?
JOIN prices ph ON s.ticker = ph.ticker AND ph.date = ?
WHERE s.as_of_date = ?
  AND s.index_name = ?
  AND s.method = ?
  AND s.passed_stage1 = true
  AND (s.data_fetch_failed = false OR s.data_fetch_failed IS NULL)
  AND s.raw_score > 0.0
  AND p0.close > 0 AND ph.close > 0;
`
	var olsBetas [5][]float64
	var rankBetas [5][]float64
	datesUsed := 0

	for _, dp := range pairs {
		cRows, cErr := p.db.QueryContext(ctx, candQuery, dp.startDate, dp.exitDate, dp.startDate, indexName, method)
		if cErr != nil {
			continue
		}
		var feats [5][]float64
		var fwd []float64
		var retSum float64
		for cRows.Next() {
			var v1, v2, v3, v4, v5, p0c, phc float64
			if err := cRows.Scan(&v1, &v2, &v3, &v4, &v5, &p0c, &phc); err == nil {
				r := (phc - p0c) / p0c
				feats[0] = append(feats[0], v1)
				feats[1] = append(feats[1], v2)
				feats[2] = append(feats[2], v3)
				feats[3] = append(feats[3], v4)
				feats[4] = append(feats[4], v5)
				fwd = append(fwd, r)
				retSum += r
			}
		}
		cRows.Close()

		n := len(fwd)
		if n < 15 {
			continue
		}
		meanRet := retSum / float64(n)
		excPct := make([]float64, n)
		for i, r := range fwd {
			excPct[i] = (r - meanRet) * 100.0
		}

		bOLS, okOLS := fitOLS5(feats, excPct)
		if !okOLS {
			continue
		}
		var rFeats [5][]float64
		for j := 0; j < 5; j++ {
			rFeats[j] = computeRanks(feats[j])
		}
		ry := computeRanks(excPct)
		var rySum float64
		for _, v := range ry {
			rySum += v
		}
		ryMean := rySum / float64(n)
		var rySq float64
		for _, v := range ry {
			d := v - ryMean
			rySq += d * d
		}
		rySD := math.Sqrt(rySq / float64(n))
		if rySD <= 1e-9 {
			continue
		}
		ryZ := make([]float64, n)
		for i, v := range ry {
			ryZ[i] = (v - ryMean) / rySD
		}
		bRank, okRank := fitOLS5(rFeats, ryZ)
		if !okRank {
			continue
		}

		datesUsed++
		for j := 0; j < 5; j++ {
			olsBetas[j] = append(olsBetas[j], bOLS[j])
			rankBetas[j] = append(rankBetas[j], bRank[j])
		}
	}

	if datesUsed == 0 {
		return nil, nil
	}

	names := [5]string{
		"Pillar 1: Composite RS",
		"Pillar 2: VCP Tightness",
		"Pillar 3: RVOL Z-Score",
		"Pillar 4: Deliv Delta",
		"ScoreAccel (5D Velocity)",
	}
	report := &FamaMacBethReport{
		Horizon:        horizon,
		DatesEvaluated: datesUsed,
	}
	for j := 0; j < 5; j++ {
		olsSum := summarizePillarRhos(olsBetas[j], horizon, names[j], "")
		rankSum := summarizePillarRhos(rankBetas[j], horizon, names[j], "")
		bootT, _, _, _ := ComputeStationaryBlockBootstrap(olsBetas[j], horizon, 2000, 42)
		report.Factors = append(report.Factors, FamaMacBethFactorRow{
			FactorName: names[j],
			OLSSlope:   olsSum.MeanRho,
			OLSTNW:     olsSum.TStatistic,
			OLSBootT:   bootT,
			OLSHitPct:  olsSum.PositiveHitPct,
			RankBeta:   rankSum.MeanRho,
			RankTNW:    rankSum.TStatistic,
			RankHitPct: rankSum.PositiveHitPct,
		})
	}
	return report, nil
}

// RVOLShadowAblationReport compares baseline Stage-1 survivor Rank IC against a shadow
// exhaustion-veto cohort (RVOL Z-Score <= 0.50) to isolate Pillar 3's incremental impact.
type RVOLShadowAblationReport struct {
	Horizon         int
	DatesEvaluated  int
	VetoZCutoff     float64
	BaselineIC      float64
	BaselineTNW     float64
	VetoedIC        float64
	VetoedTNW       float64
	DeltaIC         float64
	AvgRetAllPct    float64
	AvgRetVetoedPct float64
}

// ComputeRVOLShadowAblation evaluates Pillar 3 (RVOL Z-Score) strictly as an exhaustion veto (Z <= 0.50)
// across matured Stage-1 survivors at the given forward horizon.
func (p *DB) ComputeRVOLShadowAblation(ctx context.Context, indexName, method string, horizon int) (*RVOLShadowAblationReport, error) {
	dateQuery := `
WITH calendar_pairs AS (
    SELECT d0.d::VARCHAR AS start_date, dh.d::VARCHAR AS exit_date
    FROM trading_days d0
    JOIN trading_days dh ON dh.seq = d0.seq + ?
)
SELECT DISTINCT strftime(s.as_of_date, '%Y-%m-%d') AS dt, cp.exit_date
FROM v_pit_candidate_scores s
JOIN calendar_pairs cp ON strftime(s.as_of_date, '%Y-%m-%d') = cp.start_date
WHERE s.index_name = ? AND s.method = ?
ORDER BY dt ASC;
`
	rows, err := p.db.QueryContext(ctx, dateQuery, horizon, indexName, method)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type datePair struct{ startDate, exitDate string }
	var pairs []datePair
	for rows.Next() {
		var dp datePair
		if err := rows.Scan(&dp.startDate, &dp.exitDate); err == nil {
			pairs = append(pairs, dp)
		}
	}
	if len(pairs) == 0 {
		return nil, nil
	}

	candQuery := `
SELECT
    COALESCE(NULLIF(s.smoothed_score, 0.0), s.raw_score) AS score_val,
    COALESCE(s.rvol_z_score, 0.0) AS rvol_z,
    (ph.close - p0.close) / p0.close AS fwd_ret
FROM v_pit_candidate_scores s
JOIN prices p0 ON s.ticker = p0.ticker AND p0.date = ?
JOIN prices ph ON s.ticker = ph.ticker AND ph.date = ?
WHERE s.as_of_date = ?
  AND s.index_name = ?
  AND s.method = ?
  AND s.passed_stage1 = true
  AND (s.data_fetch_failed = false OR s.data_fetch_failed IS NULL)
  AND s.raw_score > 0.0
  AND p0.close > 0 AND ph.close > 0;
`
	const vetoZ = 0.50
	var baseRhos, vetoRhos []float64
	var sumAll, sumVeto float64
	var cntAll, cntVeto int
	datesUsed := 0

	for _, dp := range pairs {
		cRows, cErr := p.db.QueryContext(ctx, candQuery, dp.startDate, dp.exitDate, dp.startDate, indexName, method)
		if cErr != nil {
			continue
		}
		var scoresAll, retsAll []float64
		var scoresVeto, retsVeto []float64
		for cRows.Next() {
			var sc, rz, ret float64
			if err := cRows.Scan(&sc, &rz, &ret); err == nil {
				scoresAll = append(scoresAll, sc)
				retsAll = append(retsAll, ret)
				sumAll += ret * 100.0
				cntAll++
				if rz <= vetoZ {
					scoresVeto = append(scoresVeto, sc)
					retsVeto = append(retsVeto, ret)
					sumVeto += ret * 100.0
					cntVeto++
				}
			}
		}
		cRows.Close()
		if len(scoresAll) < 15 || len(scoresVeto) < 10 {
			continue
		}
		datesUsed++
		baseRhos = append(baseRhos, ComputeSpearmanCorrelation(scoresAll, retsAll))
		vetoRhos = append(vetoRhos, ComputeSpearmanCorrelation(scoresVeto, retsVeto))
	}
	if datesUsed == 0 {
		return nil, nil
	}

	baseSum := summarizePillarRhos(baseRhos, horizon, "Baseline", "")
	vetoSum := summarizePillarRhos(vetoRhos, horizon, "Vetoed", "")
	avgAll, avgVeto := 0.0, 0.0
	if cntAll > 0 {
		avgAll = sumAll / float64(cntAll)
	}
	if cntVeto > 0 {
		avgVeto = sumVeto / float64(cntVeto)
	}
	return &RVOLShadowAblationReport{
		Horizon:         horizon,
		DatesEvaluated:  datesUsed,
		VetoZCutoff:     vetoZ,
		BaselineIC:      baseSum.MeanRho,
		BaselineTNW:     baseSum.TStatistic,
		VetoedIC:        vetoSum.MeanRho,
		VetoedTNW:       vetoSum.TStatistic,
		DeltaIC:         vetoSum.MeanRho - baseSum.MeanRho,
		AvgRetAllPct:    avgAll,
		AvgRetVetoedPct: avgVeto,
	}, nil
}

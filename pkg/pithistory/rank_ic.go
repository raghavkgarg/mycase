package pithistory

import (
	"context"
	"fmt"
	"math"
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

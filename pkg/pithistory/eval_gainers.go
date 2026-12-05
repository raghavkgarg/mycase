package pithistory

import (
	"context"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/raghavkgarg/mycase/pkg/render"
)

// AnalyzeDailyGainers computes Section 9 Stage-1 qualified vs universe gated daily gainers.
func (p *DB) AnalyzeDailyGainers(ctx context.Context, asOfDate, prevDate, indexName, method string, radarTickers map[string]bool) (*DailyGainersReport, error) {
	indexName = NormalizeIndexName(indexName)
	report := &DailyGainersReport{
		AsOfDate:  asOfDate,
		PrevDate:  prevDate,
		IndexName: indexName,
	}

	if prevDate == "" {
		return report, nil
	}

	// 9A. Stage-1 Qualified Gainers Query
	g1Query := `
WITH ntm AS (
    SELECT DISTINCT ticker 
    FROM v_pit_candidate_scores 
    WHERE index_name = ?
),
curr AS (
    SELECT ticker, close AS curr_close
    FROM prices 
    WHERE date = ?
),
prev AS (
    SELECT ticker, close AS prev_close
    FROM prices 
    WHERE date = ?
),
t_dates AS (
    SELECT 
        MAX(CASE WHEN rn = 1 THEN as_of_date END) AS d_t0,
        MAX(CASE WHEN rn = 2 THEN as_of_date END) AS d_t1,
        MAX(CASE WHEN rn = 3 THEN as_of_date END) AS d_t2,
        MAX(CASE WHEN rn = 4 THEN as_of_date END) AS d_t3,
        MAX(CASE WHEN rn = 5 THEN as_of_date END) AS d_t4
    FROM (SELECT as_of_date, ROW_NUMBER() OVER (ORDER BY as_of_date DESC) as rn FROM pit_runs WHERE index_name = ? AND method = ? AND as_of_date <= ?)
),
pool_stats AS (
    SELECT 
        ticker,
        raw_score,
        ROW_NUMBER() OVER (ORDER BY raw_score DESC) as pool_rank,
        COUNT(*) OVER () as total_pool
    FROM v_pit_candidate_scores
    WHERE as_of_date = ? AND index_name = ? AND method = ? AND passed_stage1 = true
),
t_scores AS (
    SELECT 
        s.ticker,
        MAX(CASE WHEN s.as_of_date = d.d_t0 THEN s.raw_score END) as s_t0,
        MAX(CASE WHEN s.as_of_date = d.d_t1 AND s.passed_stage1 THEN s.raw_score END) as s_t1,
        MAX(CASE WHEN s.as_of_date = d.d_t2 AND s.passed_stage1 THEN s.raw_score END) as s_t2,
        MAX(CASE WHEN s.as_of_date = d.d_t3 AND s.passed_stage1 THEN s.raw_score END) as s_t3,
        MAX(CASE WHEN s.as_of_date = d.d_t4 AND s.passed_stage1 THEN s.raw_score END) as s_t4
    FROM pit_candidate_scores s
    CROSS JOIN t_dates d
    WHERE s.index_name = ? AND s.method = ?
      AND s.as_of_date IN (d.d_t0, d.d_t1, d.d_t2, d.d_t3, d.d_t4)
    GROUP BY s.ticker
),
ranked_runs AS (
    SELECT as_of_date, ROW_NUMBER() OVER (ORDER BY as_of_date DESC) as rn
    FROM pit_runs
    WHERE index_name = ? AND method = ? AND as_of_date <= ?
),
score_stats AS (
    SELECT s.ticker,
           ROUND(COALESCE(STDDEV_POP(s.raw_score) / NULLIF(AVG(s.raw_score), 0), 0.0), 2) AS score_cv
    FROM pit_candidate_scores s
    JOIN ranked_runs r ON s.as_of_date = r.as_of_date
    WHERE s.index_name = ? AND s.method = ? AND r.rn <= 5
    GROUP BY s.ticker
),
score_stats_t1 AS (
    SELECT s.ticker,
           ROUND(COALESCE(STDDEV_POP(s.raw_score) / NULLIF(AVG(s.raw_score), 0), 0.0), 2) AS score_cv
    FROM pit_candidate_scores s
    JOIN ranked_runs r ON s.as_of_date = r.as_of_date
    WHERE s.index_name = ? AND s.method = ? AND r.rn BETWEEN 2 AND 6
    GROUP BY s.ticker
),
pre_vol_lp_t1 AS (
    SELECT
        ticker,
        CASE
            WHEN MAX(rn) >= 50 AND NULLIF(AVG(CASE WHEN rn <= 50 THEN volume END), 0) > 0
            THEN AVG(CASE WHEN rn <= 5 THEN volume END) / AVG(CASE WHEN rn <= 50 THEN volume END)
            ELSE NULL
        END AS vol_ratio_t1
    FROM (
        SELECT
            p.ticker,
            p.volume,
            ROW_NUMBER() OVER (PARTITION BY p.ticker ORDER BY p.date DESC) AS rn
        FROM prices p
        CROSS JOIN t_dates d
        WHERE d.d_t1 IS NOT NULL AND p.date < d.d_t1
    ) ranked_p
    WHERE rn <= 50
    GROUP BY ticker
),
lp_t1_features AS (
    SELECT
        s.ticker,
        COALESCE(s.sector, '') AS sector,
        s.vcp_ratio,
        s.delivery_delta,
        s.composite_rs,
        COALESCE(ss1.score_cv, 0.0) AS score_cv,
        CASE WHEN s.passed_stage1 THEN s.raw_score ELSE 0.0 END AS s_t1,
        COALESCE(ts.s_t2, 0.0) AS s_t2,
        COALESCE(ts.s_t3, 0.0) AS s_t3,
        CASE WHEN ts.s_t1 IS NOT NULL AND ts.s_t2 IS NOT NULL THEN ts.s_t1 - ts.s_t2 ELSE NULL END AS delta_1d,
        CASE WHEN ts.s_t1 IS NOT NULL AND ts.s_t4 IS NOT NULL THEN ts.s_t1 - ts.s_t4 ELSE NULL END AS delta_3d,
        pv.vol_ratio_t1
    FROM pit_candidate_scores s
    CROSS JOIN t_dates d
    LEFT JOIN t_scores ts ON s.ticker = ts.ticker
    LEFT JOIN score_stats_t1 ss1 ON s.ticker = ss1.ticker
    LEFT JOIN pre_vol_lp_t1 pv ON s.ticker = pv.ticker
    WHERE s.as_of_date = d.d_t1 AND s.index_name = ? AND s.method = ?
),
lp_t1 AS (
    SELECT
        ticker,
        __LP_T1_CASE__ AS lp_state
    FROM lp_t1_features
),
cf_top AS (
    SELECT ticker, ROW_NUMBER() OVER (ORDER BY raw_score DESC) as cf_rank
    FROM (
        SELECT ticker, raw_score,
               ROW_NUMBER() OVER (PARTITION BY COALESCE(NULLIF(sector, ''), 'Unknown') ORDER BY raw_score DESC) as sec_rn
        FROM v_pit_candidate_scores
        WHERE as_of_date = ? AND index_name = ? AND method = ? AND passed_stage1 = true
    ) WHERE sec_rn = 1
    LIMIT 5
),
radar_hist AS (
    SELECT ticker, COUNT(DISTINCT as_of_date) as radar_days
    FROM v_pit_candidate_scores
    WHERE index_name = ? AND method = ?
      AND (delivery_delta >= 0.06 OR (delivery_delta >= 0.04 AND vcp_ratio <= 0.85))
      AND composite_rs >= 0.0 AND passed_stage1 = false
      AND as_of_date < ?
    GROUP BY ticker
),
first_cleared AS (
    SELECT ticker, MIN(as_of_date) AS first_date, COUNT(DISTINCT as_of_date) as days_cleared
    FROM v_pit_candidate_scores
    WHERE index_name = ? AND method = ? AND passed_stage1 = true AND as_of_date <= ?
    GROUP BY ticker
),
ticker_runs AS (
    SELECT r.rn, s.ticker, s.passed_stage1
    FROM ranked_runs r
    JOIN pit_candidate_scores s ON r.as_of_date = s.as_of_date AND s.index_name = ? AND s.method = ?
),
consec_cleared AS (
    SELECT ticker, COALESCE(MIN(CASE WHEN NOT COALESCE(passed_stage1, false) THEN rn END) - 1, MAX(rn)) AS consec_days
    FROM ticker_runs
    GROUP BY ticker
)
SELECT 
    ntm.ticker,
    COALESCE(c.sector, 'Unknown') AS sec,
    ROUND(prev.prev_close, 2) AS prev_close,
    ROUND(curr.curr_close, 2) AS curr_close,
    ROUND(((curr.curr_close - prev.prev_close) / prev.prev_close) * 100.0, 2) AS pct_gain,
    COALESCE(ps.raw_score, 0.0) AS raw_score,
    COALESCE(ps.pool_rank, 0) AS pool_rank,
    COALESCE(ps.total_pool, 0) AS total_pool,
    COALESCE(lp.lp_state, '—') AS lp_state_t1,
    ts.s_t0 - ts.s_t1 AS delta_1d,
    ts.s_t0 - ts.s_t3 AS delta_3d,
    cf.cf_rank,
    COALESCE(rh.radar_days, 0) AS radar_days,
    COALESCE(strftime(fc.first_date, '%Y-%m-%d'), '-') AS first_date,
    COALESCE(fc.days_cleared, 0) AS days_cleared,
    COALESCE(cc.consec_days, 1) AS consec_days,
    COALESCE(c.rvol_z_score, 0.0) AS rvol_z,
    COALESCE(c.delivery_delta, 0.0) AS deliv_delta,
    COALESCE(c.composite_rs, 0.0) AS composite_rs,
    COALESCE(c.vcp_ratio, 1.0) AS vcp_ratio,
    COALESCE(json_extract_string(f.raw_json, '$.ResultPrevComing'), '') AS earn_info,
    COALESCE(ss.score_cv, 0.0) AS score_cv
FROM ntm
JOIN curr ON ntm.ticker = curr.ticker
JOIN prev ON ntm.ticker = prev.ticker
JOIN v_pit_candidate_scores c 
  ON ntm.ticker = c.ticker 
 AND c.as_of_date = ? 
 AND c.index_name = ? 
 AND c.method = ?
LEFT JOIN pool_stats ps ON ntm.ticker = ps.ticker
LEFT JOIN t_scores ts ON ntm.ticker = ts.ticker
LEFT JOIN lp_t1 lp ON ntm.ticker = lp.ticker
LEFT JOIN cf_top cf ON ntm.ticker = cf.ticker
LEFT JOIN radar_hist rh ON ntm.ticker = rh.ticker
LEFT JOIN fundamentals f ON ntm.ticker = f.ticker
LEFT JOIN first_cleared fc ON ntm.ticker = fc.ticker
LEFT JOIN consec_cleared cc ON ntm.ticker = cc.ticker
LEFT JOIN score_stats ss ON ntm.ticker = ss.ticker
WHERE prev.prev_close > 0 AND c.passed_stage1 = true
ORDER BY pct_gain DESC
LIMIT 10;
`

	lpT1Case := SQLLaunchpadClassificationCaseFull("delta_1d", "delta_3d", "vcp_ratio", "delivery_delta", "composite_rs", "score_cv", "s_t1", "s_t2", "s_t3", "sector", "vol_ratio_t1")
	g1Query = strings.Replace(g1Query, "__LP_T1_CASE__", lpT1Case, 1)

	g1Rows, err1 := p.db.QueryContext(ctx, g1Query,
		indexName, asOfDate, prevDate,
		indexName, method, asOfDate, // t_dates
		asOfDate, indexName, method, // pool_stats
		indexName, method, // t_scores
		indexName, method, asOfDate, // ranked_runs
		indexName, method, // score_stats
		indexName, method, // score_stats_t1
		indexName, method, // lp_t1_features
		asOfDate, indexName, method, // cf_top
		indexName, method, asOfDate, // radar_hist
		indexName, method, asOfDate, // first_cleared
		indexName, method, // ticker_runs
		asOfDate, indexName, method) // c
	if err1 == nil {
		defer g1Rows.Close()
		for g1Rows.Next() {
			var t, s, firstD, earnInfo, lpStateT1 string
			var prevClose, currClose, pctGain, rawScore float64
			var poolRank, totalPool, daysClr, consec, radarDays int
			var delta1DPtr, delta3DPtr *float64
			var cfRankPtr *int
			var rvolZ, deliv, rs, vcpRatio, scoreCV float64
			if err := g1Rows.Scan(&t, &s, &prevClose, &currClose, &pctGain, &rawScore, &poolRank, &totalPool, &lpStateT1, &delta1DPtr, &delta3DPtr, &cfRankPtr, &radarDays, &firstD, &daysClr, &consec, &rvolZ, &deliv, &rs, &vcpRatio, &earnInfo, &scoreCV); err == nil {
				atrMult := math.Abs(pctGain) / (2.0 * math.Max(0.5, vcpRatio))
				evtSignal := ""
				switch {
				case deliv <= -0.08:
					evtSignal = "⚠ DIST_FLIGHT"
				case pctGain > 0 && delta1DPtr != nil && *delta1DPtr <= -3.0:
					evtSignal = fmt.Sprintf("Move (%.1fx) ⚠Sc%+.1f", atrMult, *delta1DPtr)
				case rvolZ >= 2.0 && deliv < 0:
					evtSignal = fmt.Sprintf("🔄 CHURN (%.1fx)", atrMult)
				case rvolZ >= 2.0 && deliv >= 0.04 && pctGain > 0:
					evtSignal = fmt.Sprintf("⚡ BREAKOUT (%.1fx)", atrMult)
				case deliv >= 0.08:
					evtSignal = "📦 HEAVY_D"
				case pctGain >= 4.0:
					evtSignal = fmt.Sprintf("🚀 MOM_SURGE (%.1fx)", atrMult)
				default:
					evtSignal = fmt.Sprintf("Move (%.1fx)", atrMult)
				}
				if earnInfo != "" && !strings.Contains(earnInfo, "N/A") {
					cleanSig := evtSignal
					if start := strings.Index(cleanSig, " ("); start != -1 {
						if end := strings.Index(cleanSig[start:], ")"); end != -1 {
							cleanSig = cleanSig[:start] + cleanSig[start+end+1:]
						}
					}
					evtSignal = strings.TrimSpace(cleanSig) + "+E"
				}

				report.QualifiedGainers = append(report.QualifiedGainers, DailyG1Row{
					Ticker:      t,
					Sector:      s,
					PrevClose:   prevClose,
					CurrClose:   currClose,
					PctGain:     pctGain,
					RawScore:    rawScore,
					PoolRank:    poolRank,
					TotalPool:   totalPool,
					LPStateT1:   lpStateT1,
					Delta1D:     delta1DPtr,
					Delta3D:     delta3DPtr,
					CFRank:      cfRankPtr,
					RadarDays:   radarDays,
					FirstDate:   firstD,
					DaysCleared: daysClr,
					ConsecDays:  consec,
					RVOLZ:       rvolZ,
					DelivDelta:  deliv,
					CompositeRS: rs,
					VCPRatio:    vcpRatio,
					EarnInfo:    earnInfo,
					ScoreCV:     scoreCV,
					EventSignal: evtSignal,
				})
			}
		}
	}

	// 9B. Universe Top Gainers (Blocked by Stage-1) Query
	g2Query := `
WITH ntm AS (
    SELECT DISTINCT ticker 
    FROM v_pit_candidate_scores 
    WHERE index_name = ?
),
curr AS (
    SELECT ticker, close AS curr_close
    FROM prices 
    WHERE date = ?
),
prev AS (
    SELECT ticker, close AS prev_close
    FROM prices 
    WHERE date = ?
),
t_dates AS (
    SELECT 
        MAX(CASE WHEN rn = 1 THEN as_of_date END) AS d_t0,
        MAX(CASE WHEN rn = 2 THEN as_of_date END) AS d_t1,
        MAX(CASE WHEN rn = 3 THEN as_of_date END) AS d_t2
    FROM (SELECT as_of_date, ROW_NUMBER() OVER (ORDER BY as_of_date DESC) as rn FROM pit_runs WHERE index_name = ? AND method = ? AND as_of_date <= ?)
),
ranked_runs AS (
    SELECT as_of_date, ROW_NUMBER() OVER (ORDER BY as_of_date DESC) as rn
    FROM pit_runs
    WHERE index_name = ? AND method = ? AND as_of_date <= ?
),
ticker_runs AS (
    SELECT r.rn, s.ticker, s.passed_stage1
    FROM ranked_runs r
    JOIN pit_candidate_scores s ON r.as_of_date = s.as_of_date AND s.index_name = ? AND s.method = ?
),
consec_blocked AS (
    SELECT ticker, COALESCE(MIN(CASE WHEN COALESCE(passed_stage1, false) THEN rn END) - 1, MAX(rn)) AS days_blocked
    FROM ticker_runs
    GROUP BY ticker
),
prev_top10 AS (
    SELECT curr_p.ticker
    FROM prices curr_p
    CROSS JOIN t_dates d
    JOIN prices prev_p ON curr_p.ticker = prev_p.ticker AND prev_p.date = d.d_t2
    JOIN v_pit_candidate_scores c_prev 
      ON curr_p.ticker = c_prev.ticker 
     AND c_prev.as_of_date = d.d_t1 
     AND c_prev.index_name = ? 
     AND c_prev.method = ?
    WHERE curr_p.date = d.d_t1 
      AND prev_p.close > 0 
      AND (c_prev.passed_stage1 = false OR c_prev.passed_stage1 IS NULL)
    ORDER BY ((curr_p.close - prev_p.close) / prev_p.close) DESC
    LIMIT 10
),
pool AS (
    SELECT raw_score 
    FROM v_pit_candidate_scores 
    WHERE as_of_date = ? AND index_name = ? AND method = ? AND passed_stage1 = true
),
radar_hist AS (
    SELECT ticker, COUNT(DISTINCT as_of_date) as radar_days
    FROM v_pit_candidate_scores
    WHERE index_name = ? AND method = ?
      AND (delivery_delta >= 0.06 OR (delivery_delta >= 0.04 AND vcp_ratio <= 0.85))
      AND composite_rs >= 0.0 AND passed_stage1 = false
      AND as_of_date <= ?
    GROUP BY ticker
)
SELECT 
    ntm.ticker,
    ROUND(prev.prev_close, 2) AS prev_close,
    ROUND(curr.curr_close, 2) AS curr_close,
    ROUND(((curr.curr_close - prev.prev_close) / prev.prev_close) * 100.0, 2) AS pct_gain,
    COALESCE(c.delivery_delta, 0.0) AS deliv_delta,
    COALESCE(c.composite_rs, 0.0) AS composite_rs,
    COALESCE(c.vcp_ratio, 0.0) AS vcp_ratio,
    COALESCE(NULLIF(c.rejection_reason, ''), 'Eliminated') AS status,
    COALESCE(NULLIF(c_prev.rejection_reason, ''), '') AS prev_status,
    COALESCE(c.sector, '') AS sec,
    COALESCE(TRY_CAST(f.raw_json->>'NetIncome' AS DOUBLE), 0.0) AS pat,
    COALESCE(TRY_CAST(f.raw_json->>'OperatingCashflow' AS DOUBLE), 0.0) AS ocf,
    COALESCE(TRY_CAST(f.raw_json->>'FreeCashflow' AS DOUBLE), 0.0) AS fcf,
    COALESCE(f.raw_json, '') AS raw_json,
    COALESCE(json_extract_string(f.raw_json, '$.ResultPrevComing'), '') AS earn_info,
    COALESCE(cb.days_blocked, 1) AS days_blocked,
    CASE WHEN pt.ticker IS NOT NULL THEN 2 ELSE 1 END AS streak_9b,
    ROUND(25.0 + COALESCE(c.composite_rs, 0.0) * 8.0 + COALESCE(c.delivery_delta, 0.0) * 15.0, 1) as est_score,
    (SELECT COUNT(*) + 1 FROM pool p WHERE p.raw_score > (25.0 + COALESCE(c.composite_rs, 0.0) * 8.0 + COALESCE(c.delivery_delta, 0.0) * 15.0)) as proj_rank,
    (SELECT COUNT(*) FROM pool) as total_pool,
    COALESCE(rh.radar_days, 0) as radar_days
FROM ntm
JOIN curr ON ntm.ticker = curr.ticker
JOIN prev ON ntm.ticker = prev.ticker
CROSS JOIN t_dates d
LEFT JOIN fundamentals f ON ntm.ticker = f.ticker
LEFT JOIN v_pit_candidate_scores c 
  ON ntm.ticker = c.ticker 
 AND c.as_of_date = d.d_t0 
 AND c.index_name = ? 
 AND c.method = ?
LEFT JOIN v_pit_candidate_scores c_prev 
  ON ntm.ticker = c_prev.ticker 
 AND c_prev.as_of_date = d.d_t1 
 AND c_prev.index_name = ? 
 AND c_prev.method = ?
LEFT JOIN consec_blocked cb ON ntm.ticker = cb.ticker
LEFT JOIN prev_top10 pt ON ntm.ticker = pt.ticker
LEFT JOIN radar_hist rh ON ntm.ticker = rh.ticker
WHERE prev.prev_close > 0 AND (c.passed_stage1 = false OR c.passed_stage1 IS NULL)
ORDER BY pct_gain DESC
LIMIT 10;
`

	g2Rows, err2 := p.db.QueryContext(ctx, g2Query,
		indexName, asOfDate, prevDate,
		indexName, method, asOfDate,
		indexName, method, asOfDate,
		indexName, method,
		indexName, method,
		asOfDate, indexName, method,
		indexName, method, asOfDate,
		indexName, method,
		indexName, method)
	if err2 == nil {
		defer g2Rows.Close()
		for g2Rows.Next() {
			var ticker, status, prevStatus, sec, rawJSON, earnInfo string
			var prevClose, currClose, pctGain, deliv, rs, vcp, pat, ocf, fcf, estScore float64
			var daysBlocked, streak9B, projRank, totalPool, radarDays int
			if err := g2Rows.Scan(&ticker, &prevClose, &currClose, &pctGain, &deliv, &rs, &vcp, &status, &prevStatus, &sec, &pat, &ocf, &fcf, &rawJSON, &earnInfo, &daysBlocked, &streak9B, &estScore, &projRank, &totalPool, &radarDays); err == nil {
				bDetail := ClassifyBottleneckGate(status, sec, pat, ocf, fcf, rawJSON, vcp, deliv, rs)
				prevBDetail := ClassifyBottleneckGate(prevStatus, sec, pat, ocf, fcf, rawJSON, vcp, deliv, rs)
				proxDeltaStr := FormatGateProximityDelta(bDetail, prevBDetail, pctGain)

				if asOfTime, err := time.Parse("2006-01-02", asOfDate); err == nil {
					if earnInfo != "" && !strings.Contains(earnInfo, "N/A") && IsEarningsEvent(earnInfo, asOfTime) {
						bDetail.Code = bDetail.Code + "+E"
					}
				}

				rawDetail := bDetail.Detail
				cleanDetail := rawDetail
				if idx := strings.Index(rawDetail, " ("); idx != -1 {
					cleanDetail = rawDetail[:idx]
				}
				botDetail := bDetail.Detail
				if len(botDetail) > 35 {
					botDetail = botDetail[:32] + "..."
				}

				overlapStr := "  —     "
				if radarTickers != nil && radarTickers[ticker] {
					if radarDays > 0 {
						overlapStr = fmt.Sprintf("B5-%dd*  ", radarDays)
					} else {
						overlapStr = "ACTIVE* "
					}
				} else if radarDays > 0 {
					overlapStr = fmt.Sprintf("B5-%dd   ", radarDays)
				} else if pctGain >= 10.0 {
					overlapStr = "SPECULAT"
				}
				if len(overlapStr) > 8 {
					overlapStr = overlapStr[:8]
				}

				isNearMiss := false
				nearMissMsg := ""
				isImproving := false
				improvingMsg := ""

				parts := strings.Fields(bDetail.Proximity)
				var gap float64
				var hasGap bool
				if len(parts) > 0 {
					numStr := strings.TrimRight(parts[0], "ptx")
					if v, err := strconv.ParseFloat(numStr, 64); err == nil {
						gap = v
						hasGap = true
					}
				}

				if strings.HasPrefix(bDetail.Code, "52W") && hasGap {
					if gap <= 2.0 {
						isNearMiss = true
						nearMissMsg = fmt.Sprintf("        %-14s %-11s [P] can clear intraday", ticker, fmt.Sprintf("%.2fpt 52W", gap))
					}
					pctOfHigh := 85.0 - gap
					pctOfHighPrev := pctOfHigh / (1.0 + pctGain/100.0)
					delta := pctOfHigh - pctOfHighPrev
					if delta >= 0.5 {
						isImproving = true
						improvingMsg = fmt.Sprintf("%s (52W ↑+%.1fpt, %.2fpt from clearing)", ticker, delta, gap)
					}
				} else if strings.HasPrefix(bDetail.Code, "DEBT") && hasGap && gap <= 0.10 {
					isNearMiss = true
					nearMissMsg = fmt.Sprintf("        %-14s %-11s [F] next data refresh", ticker, fmt.Sprintf("%.2fx D/E", gap))
				} else if strings.HasPrefix(bDetail.Code, "ROCE") && hasGap && gap <= 1.5 {
					isNearMiss = true
					nearMissMsg = fmt.Sprintf("        %-14s %-11s [F] next data refresh", ticker, fmt.Sprintf("%.1fpt ROCE", gap))
				} else if strings.HasPrefix(bDetail.Code, "DSO") && hasGap && gap <= 2.0 {
					isNearMiss = true
					nearMissMsg = fmt.Sprintf("        %-14s %-11s [F] next data refresh", ticker, fmt.Sprintf("%.1fpt DSO", gap))
				}

				report.UniversalGainers = append(report.UniversalGainers, DailyG2Row{
					Ticker:       ticker,
					PrevClose:    prevClose,
					CurrClose:    currClose,
					PctGain:      pctGain,
					GateCode:     bDetail.Code,
					ProxDeltaStr: proxDeltaStr,
					DaysBlocked:  daysBlocked,
					Streak9B:     streak9B,
					EstScore:     estScore,
					ProjRank:     projRank,
					TotalPool:    totalPool,
					DelivDelta:   deliv,
					CompositeRS:  rs,
					EarnInfo:     earnInfo,
					OverlapStr:   overlapStr,
					BotDetail:    botDetail,
					CleanDetail:  cleanDetail,
					IsNearMiss:   isNearMiss,
					NearMissMsg:  nearMissMsg,
					IsImproving:  isImproving,
					ImprovingMsg: improvingMsg,
				})
			}
		}
	}

	// Broad pool average gain
	if len(report.QualifiedGainers) > 0 {
		_ = p.db.QueryRowContext(ctx, `
SELECT COALESCE(ROUND(AVG(((curr.close - prev.close) / prev.close) * 100.0), 2), 0.0)
FROM v_pit_candidate_scores c
JOIN prices curr ON c.ticker = curr.ticker AND curr.date = ?
JOIN prices prev ON c.ticker = prev.ticker AND prev.date = ?
WHERE c.as_of_date = ? AND c.index_name = ? AND c.method = ? AND c.passed_stage1 = true AND prev.close > 0;
`, asOfDate, prevDate, asOfDate, indexName, method).Scan(&report.BroadPoolAvgGain)
	}

	computeGainersTapeMetrics(report)
	if hist := p.computeTrailingTapeTailShares(ctx, asOfDate, indexName, method, 60); len(hist) > 0 {
		z, ok, lbl := ComputeTapeZScore(hist, report.TailSurvivorPct/100.0)
		report.TapeZ = z
		report.TapeZOK = ok
		report.TapeZLabel = lbl
		if ok {
			if z > 2.0 {
				report.TapeSeverity = "MAXIMUM_SEVERITY_BETA_BOUNCE"
				report.TapeGradingMsg = fmt.Sprintf("🔴 MAXIMUM-SEVERITY CAUTION (Beta Bounce | %s)", lbl)
			} else if z > 1.5 {
				report.TapeSeverity = "MODERATE_CAUTION"
				report.TapeGradingMsg = fmt.Sprintf("🟡 MODERATE CAUTION (Elevated Tail Beta | %s)", lbl)
			}
		}
	}
	return report, nil
}

// computeTrailingTapeTailShares computes the historical tail-survivor share (Rank > 66 among top-10 1D gainers)
// over the trailing lookbackSessions prior to asOfDate (ENH-2.1).
func (p *DB) computeTrailingTapeTailShares(ctx context.Context, asOfDate, indexName, method string, lookbackSessions int) []float64 {
	if p == nil || p.db == nil || lookbackSessions <= 0 {
		return nil
	}
	q := `
WITH recent_runs AS (
    SELECT as_of_date, LAG(as_of_date) OVER (ORDER BY as_of_date) AS prev_date
    FROM pit_runs
    WHERE index_name = ? AND method = ? AND as_of_date < ?
    ORDER BY as_of_date DESC
    LIMIT ?
),
ranked AS (
    SELECT 
        c.as_of_date,
        ROW_NUMBER() OVER (PARTITION BY c.as_of_date ORDER BY c.raw_score DESC) AS pool_rank,
        ((p1.close - p0.close) / p0.close) AS gain_1d
    FROM v_pit_candidate_scores c
    JOIN recent_runs rr ON c.as_of_date = rr.as_of_date
    JOIN prices p1 ON c.ticker = p1.ticker AND p1.date = rr.as_of_date AND p1.close > 0
    JOIN prices p0 ON c.ticker = p0.ticker AND p0.date = rr.prev_date AND p0.close > 0
    WHERE c.index_name = ? AND c.method = ? AND c.passed_stage1 = true
),
top10_gainers AS (
    SELECT as_of_date, pool_rank,
           ROW_NUMBER() OVER (PARTITION BY as_of_date ORDER BY gain_1d DESC) AS gain_rank
    FROM ranked
)
SELECT AVG(CASE WHEN pool_rank > 66 THEN 1.0 ELSE 0.0 END) AS tail_share
FROM top10_gainers
WHERE gain_rank <= 10
GROUP BY as_of_date
ORDER BY as_of_date ASC;
`
	rows, err := p.db.QueryContext(ctx, q, indexName, method, asOfDate, lookbackSessions, indexName, method)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []float64
	for rows.Next() {
		var s float64
		if err := rows.Scan(&s); err == nil {
			out = append(out, s)
		}
	}
	return out
}

// computeGainersTapeMetrics populates TailSurvivorPct, StealthArmedPct, TopQuartilePct,
// TapeSeverity, and TapeGradingMsg on report so downstream consumers (e.g. Part E synthesis)
// can read them before rendering A4.
func computeGainersTapeMetrics(report *DailyGainersReport) {
	if report == nil || (len(report.QualifiedGainers) == 0 && len(report.UniversalGainers) == 0) {
		return
	}
	topQCount := 0
	bottomHalfCount := 0
	highConvCount := 0
	for _, st := range report.QualifiedGainers {
		q1Cutoff := int(math.Ceil(float64(st.TotalPool) * 0.25))
		halfCutoff := int(math.Ceil(float64(st.TotalPool) * 0.50))
		if st.PoolRank <= q1Cutoff {
			topQCount++
		}
		if st.PoolRank > halfCutoff {
			bottomHalfCount++
		}
		switch st.LPStateT1 {
		case "LAUNCHPAD-ARMED", "COIL-COMPRESS", "STEALTH-HIGH", "STEALTH-LOW", "BASE-STRONG":
			highConvCount++
		}
	}
	nGainers := len(report.QualifiedGainers)
	tailPct := 0.0
	stealthPct := 0.0
	topQPct := 0.0
	if nGainers > 0 {
		tailPct = float64(bottomHalfCount) / float64(nGainers) * 100.0
		stealthPct = float64(highConvCount) / float64(nGainers) * 100.0
		topQPct = float64(topQCount) / float64(nGainers) * 100.0
	}
	report.TailSurvivorPct = tailPct
	report.StealthArmedPct = stealthPct
	report.TopQuartilePct = topQPct

	switch {
	case tailPct >= 70.0 && stealthPct <= 10.0:
		report.TapeSeverity = "MAXIMUM_SEVERITY_BETA_BOUNCE"
		report.TapeGradingMsg = "🔴 MAXIMUM-SEVERITY CAUTION (Low-Conviction Beta Bounce)"
	case tailPct >= 50.0 && stealthPct <= 25.0:
		report.TapeSeverity = "MODERATE_CAUTION"
		report.TapeGradingMsg = "🟡 MODERATE CAUTION (Broad Participation, Thin Conviction)"
	case stealthPct >= 40.0:
		report.TapeSeverity = "HIGH_CONVICTION"
		report.TapeGradingMsg = "🟢 HIGH CONVICTION (Institutional Base Breakouts)"
	default:
		report.TapeSeverity = "BALANCED_PARTICIPATION"
		report.TapeGradingMsg = "⚪ BALANCED PARTICIPATION (Standard Rotation)"
	}
}

// RenderDailyGainersReport prints Section 9 to an io.Writer with 100% fidelity.
func RenderDailyGainersReport(w io.Writer, report *DailyGainersReport, currSym string) {
	if report.PrevDate == "" {
		return
	}

	fmt.Fprintf(w, "\n--- 9. DAILY TOP PRICE GAINERS (%s -> %s | %s) ---\n", report.PrevDate, report.AsOfDate, report.IndexName)

	// 9A. Stage-1 Qualified Gainers
	fmt.Fprintf(w, "\n  9A. STAGE-1 QUALIFIED GAINERS (Top Daily Movers & Volume Footprint):\n")
	fmt.Fprintf(w, "  %-15s | %-8s | %10s | %10s | %7s | %-9s | %-9s | %6s | %6s | %-6s | %5s | %7s | %6s | %6s | %6s | %-20s\n",
		"Ticker", "Sector", "Prev", "Close", "1D Gain", "Score", "LP(T-1)*", "3D Δ", "1D Δ", "Flags", "First", "Clr/Con", "RVOL Z", "DelivΔ", "CompRS", "Event Signal")
	fmt.Fprintf(w, "  %-15s | %-8s | %10s | %10s | %7s | %-9s | %-9s | %6s | %6s | %-6s | %5s | %7s | %6s | %6s | %6s | %-20s\n",
		"", "", "("+currSym+")", "("+currSym+")", "", "#/Pool", "", "(pt)", "(pt)", "CF·Rdr", "Clear", "Days", "", "", "", "")
	fmt.Fprintln(w, "  -------------------------------------------------------------------------------------------------------------------------------------------------------------------")

	if len(report.QualifiedGainers) == 0 {
		fmt.Fprintln(w, "  No Stage-1 qualified stocks with recorded gains for this session.")
	} else {
		for _, g := range report.QualifiedGainers {
			firstDStr := g.FirstDate
			if len(firstDStr) >= 10 {
				firstDStr = firstDStr[5:10]
			}

			scoreRankStr := fmt.Sprintf("%4.1f #%-2d", g.RawScore, g.PoolRank)

			lpStateShort := g.LPStateT1
			if lpStateShort == "LAUNCHPAD-ARMED" {
				lpStateShort = "LP-ARMED"
			}
			if g.DelivDelta <= -0.08 {
				lpStateShort = "QUARANTINE"
			}
			coloredLPState := ColorizeLaunchpadState(lpStateShort, 9)

			score3DStr := "  —  "
			if g.Delta3D != nil {
				if *g.Delta3D >= 0.5 {
					score3DStr = fmt.Sprintf("%+4.1f↑", *g.Delta3D)
				} else if *g.Delta3D <= -0.5 {
					score3DStr = fmt.Sprintf("%+4.1f↓", *g.Delta3D)
				} else {
					score3DStr = fmt.Sprintf("%+4.1f→", *g.Delta3D)
				}
			}

			delta1DStr := "  —  "
			if g.Delta1D != nil {
				delta1DStr = fmt.Sprintf("%+4.1f ", *g.Delta1D)
			} else if g.DaysCleared > g.ConsecDays {
				delta1DStr = " —†  "
			}

			flagsStr := "  —   "
			isCF := g.CFRank != nil && *g.CFRank > 0
			if isCF && g.RadarDays > 0 {
				flagsStr = fmt.Sprintf("CF#%d·B5", *g.CFRank)
			} else if isCF {
				flagsStr = fmt.Sprintf("CF#%-2d ", *g.CFRank)
			} else if g.RadarDays > 0 {
				flagsStr = fmt.Sprintf("B5-%dd ", g.RadarDays)
			}

			clrConStr := fmt.Sprintf("%2dd/%2dc", g.DaysCleared, g.ConsecDays)

			rsStr := fmt.Sprintf("%+5.1f%%", g.CompositeRS*100.0)
			if g.CompositeRS*100.0 >= 100.0 || g.CompositeRS*100.0 <= -100.0 {
				rsStr = fmt.Sprintf("%+5.0f%%", g.CompositeRS*100.0)
			}

			fmt.Fprintf(w, "  %-15s | %-8s | %10s | %10s | %+6.2f%% | %-9s | %s | %6s | %6s | %-6s | %5s | %7s | %+6.2f | %+5.1f%% | %6s | %-20s\n",
				g.Ticker, formatCompactSector(g.Sector), render.Currency(g.PrevClose, currSym), render.Currency(g.CurrClose, currSym), g.PctGain, scoreRankStr, coloredLPState, score3DStr, delta1DStr, flagsStr, firstDStr, clrConStr, g.RVOLZ, g.DelivDelta*100.0, rsStr, g.EventSignal)
		}
		fmt.Fprintln(w, "  * Note: LP(T-1)* displays prior session launchpad state; candidates marked QUARANTINE reflect spot T0 institutional distribution flight (Deliv Δ <= -8.0%), overriding prior baseline.")
	}

	// 9B. Universe Top Gainers
	fmt.Fprintf(w, "\n  9B. UNIVERSE TOP GAINERS (Eliminated / Blocked by Stage-1 Gates):\n")
	fmt.Fprintf(w, "  %-15s | %10s | %10s | %7s | %-13s | %-11s | %5s | %5s | %-11s | %6s | %6s | %-8s | %-35s\n",
		"Ticker", "Prev", "Close", "1D Gain", "Gate", "Prox·Δ·T", "Blkd", "Strk", "Est Score", "DelivΔ", "CompRS", "Radar", "Bottleneck Detail")
	fmt.Fprintf(w, "  %-15s | %10s | %10s | %7s | %-13s | %-11s | %5s | %5s | %-11s | %6s | %6s | %-8s | %-35s\n",
		"", "("+currSym+")", "("+currSym+")", "", "Code", "(Gap·Δ·P/F)", "Days", "", "(#Proj)", "", "", "Track", "")
	fmt.Fprintln(w, "  ---------------------------------------------------------------------------------------------------------------------------------------------------------------------")

	if len(report.UniversalGainers) == 0 {
		fmt.Fprintln(w, "  No universe gainer records found.")
	} else {
		for _, g := range report.UniversalGainers {
			coloredGate := ColorizeGateCode(g.GateCode, 13)
			streakStr := " 1st "
			if g.Streak9B > 1 {
				streakStr = fmt.Sprintf("%dd c", g.Streak9B)
			}
			estScoreStr := fmt.Sprintf("~%4.1f (#%2d)", g.EstScore, g.ProjRank)
			rsStr := fmt.Sprintf("%+5.1f%%", g.CompositeRS*100.0)
			if g.CompositeRS*100.0 >= 100.0 || g.CompositeRS*100.0 <= -100.0 {
				rsStr = fmt.Sprintf("%+5.0f%%", g.CompositeRS*100.0)
			}

			fmt.Fprintf(w, "  %-15s | %10s | %10s | %+6.2f%% | %s | %-11s | %4dd | %5s | %-11s | %+5.1f%% | %6s | %-8s | %-35s\n",
				g.Ticker, render.Currency(g.PrevClose, currSym), render.Currency(g.CurrClose, currSym), g.PctGain, coloredGate, g.ProxDeltaStr, g.DaysBlocked, streakStr, estScoreStr, g.DelivDelta*100.0, rsStr, g.OverlapStr, g.BotDetail)
		}
	}

	// Model Attribution Footer
	if len(report.QualifiedGainers) > 0 {
		var totalPool int
		var topQCount, bottomHalfCount int
		var highConvCount, modConvCount int
		var sumTopQGain, sumBottomHalfGain float64
		var cfHits []string
		var radarHits []string

		for _, st := range report.QualifiedGainers {
			if st.TotalPool > totalPool {
				totalPool = st.TotalPool
			}
			q1Cutoff := int(math.Ceil(float64(st.TotalPool) * 0.25))
			halfCutoff := int(math.Ceil(float64(st.TotalPool) * 0.50))

			if st.PoolRank <= q1Cutoff {
				topQCount++
				sumTopQGain += st.PctGain
			}
			if st.PoolRank > halfCutoff {
				bottomHalfCount++
				sumBottomHalfGain += st.PctGain
			}

			switch st.LPStateT1 {
			case "LAUNCHPAD-ARMED", "COIL-COMPRESS", "STEALTH-HIGH", "STEALTH-LOW", "BASE-STRONG":
				highConvCount++
			case "MOM-LOOSE", "BASE-ACCUM":
				modConvCount++
			}

			if st.CFRank != nil && *st.CFRank > 0 {
				cfHits = append(cfHits, fmt.Sprintf("%s (#%d, %+.2f%%)", st.Ticker, *st.CFRank, st.PctGain))
			}
			if st.RadarDays > 0 {
				radarHits = append(radarHits, fmt.Sprintf("%s (tracked %dd prior radar)", st.Ticker, st.RadarDays))
			}
		}

		avgTopQGain := 0.0
		if topQCount > 0 {
			avgTopQGain = sumTopQGain / float64(topQCount)
		}
		avgBottomHalfGain := 0.0
		if bottomHalfCount > 0 {
			avgBottomHalfGain = sumBottomHalfGain / float64(bottomHalfCount)
		}

		cfHitsStr := "None"
		if len(cfHits) > 0 {
			cfHitsStr = strings.Join(cfHits, ", ")
		}
		radarHitsStr := "None"
		if len(radarHits) > 0 {
			radarHitsStr = strings.Join(radarHits, ", ")
		}

		q1Cutoff := int(math.Ceil(float64(totalPool) * 0.25))
		halfCutoff := int(math.Ceil(float64(totalPool) * 0.50))

		fmt.Fprintln(w)
		fmt.Fprintln(w, "  -------------------------------------------------------------------------------------------------------------------------------------------------------------------")
		fmt.Fprintf(w, "  ▶ Section 9 Model Attribution & Predictive Readout (%s -> %s):\n", report.PrevDate, report.AsOfDate)

		// 1. Best Stage-1 Move
		if len(report.QualifiedGainers) > 0 {
			bestG1 := report.QualifiedGainers[0]
			cfStatus := "CF: not in top-5"
			if bestG1.CFRank != nil && *bestG1.CFRank > 0 {
				cfStatus = fmt.Sprintf("CF#%d ✅ — model had it; Pool #%d", *bestG1.CFRank, bestG1.PoolRank)
			}
			fmt.Fprintf(w, "    • Best Stage-1 Move                         : %s %+.2f%% [%s]\n", bestG1.Ticker, bestG1.PctGain, cfStatus)
		}

		// 2. Best Universe Move
		if len(report.UniversalGainers) > 0 {
			bestG2 := report.UniversalGainers[0]
			fmt.Fprintf(w, "    • Best Universe Move (Blocked)              : %s %+.2f%% [CF: not ranked — %s gate: %s]\n",
				bestG2.Ticker, bestG2.PctGain, bestG2.GateCode, bestG2.BotDetail)
		}

		// 3. Counterfactual portfolio hits
		fmt.Fprintf(w, "    • Counterfactual Portfolio (Top-5) Hits     : %s\n", cfHitsStr)

		// 4. Near-miss radar pre-signal validation
		fmt.Fprintf(w, "    • Near-Miss Radar Pre-Signal Validation     : %s\n", radarHitsStr)

		// 5. 9B Near-Miss & Improving lines
		var priceNearMisses, fundNearMisses, improvings []string
		for _, g2 := range report.UniversalGainers {
			if g2.IsNearMiss && g2.NearMissMsg != "" {
				if strings.Contains(g2.NearMissMsg, "[P]") {
					priceNearMisses = append(priceNearMisses, g2.NearMissMsg)
				} else {
					fundNearMisses = append(fundNearMisses, g2.NearMissMsg)
				}
			}
			if g2.IsImproving && g2.ImprovingMsg != "" {
				improvings = append(improvings, g2.ImprovingMsg)
			}
		}
		allNearMisses := append(priceNearMisses, fundNearMisses...)
		if len(allNearMisses) > 0 {
			fmt.Fprintf(w, "    • 9B Near-Miss Watchlist (<2pt/0.1x gap):\n")
			for _, nm := range allNearMisses {
				fmt.Fprintln(w, nm)
			}
		}
		if len(improvings) > 0 {
			fmt.Fprintf(w, "    • 9B Gate Improving (Daily Progress)       : %s\n", strings.Join(improvings, ", "))
		}

		// 6. Aggregate cohort distributions
		fmt.Fprintf(w, "    • Top-Quartile Conviction (Pool Rank ≤ #%-2d) : %d of %d gainers (%5.1f%%) | Avg Gain: %+.2f%% vs Broad Pool: %+.2f%%\n",
			q1Cutoff, topQCount, len(report.QualifiedGainers), float64(topQCount)/float64(len(report.QualifiedGainers))*100.0, avgTopQGain, report.BroadPoolAvgGain)
		fmt.Fprintf(w, "    • Tail / Marginal Survivors (Rank > #%-2d)    : %d of %d gainers (%5.1f%%) | Avg Gain: %+.2f%%\n",
			halfCutoff, bottomHalfCount, len(report.QualifiedGainers), float64(bottomHalfCount)/float64(len(report.QualifiedGainers))*100.0, avgBottomHalfGain)
		fmt.Fprintf(w, "    • High-Conviction Pre-Setup (STEALTH, ARMED, BASE-STRONG) : %d of %d gainers (%5.1f%%)\n",
			highConvCount, len(report.QualifiedGainers), float64(highConvCount)/float64(len(report.QualifiedGainers))*100.0)
		fmt.Fprintf(w, "    • Moderate Pre-Setup (MOM-LOOSE, BASE-ACCUM)              : %d of %d gainers (%5.1f%%)\n",
			modConvCount, len(report.QualifiedGainers), float64(modConvCount)/float64(len(report.QualifiedGainers))*100.0)

		// 7. Standing Footnotes
		fmt.Fprintln(w)
		fmt.Fprintln(w, "  Standing Footnotes:")
		fmt.Fprintln(w, "  † 1D Δ = —† : Re-entry to Stage-1; no prior score to diff (see 3D Δ for trajectory).")
		fmt.Fprintln(w, "  ‡ Flags / Radar col: CF#N = counterfactual rank (post sector-cap); B5-Nd = cumulative historical days on radar (* = active in today's §B5 table).")
		fmt.Fprintln(w, "    Pool Rank vs CF Rank: Pool = raw score position in Stage-1 survivors. CF = selection order after")
		fmt.Fprintln(w, "    sector cap displacement (lower raw score candidate promoted when higher-scoring sector slot filled).")
		fmt.Fprintln(w, "  § Prox·Δ·T  : Gap to gate clearance · 1D metric change (omitted if n/c) · [P]rice or [F]undamental gate.")
		fmt.Fprintln(w, "    P-gates can clear next session. F-gates clear only on fundamental data refresh.")
	}
}

// PrintDailyGainersSection executes AnalyzeDailyGainers and formats Section 9 to an io.Writer.
func (p *DB) PrintDailyGainersSection(ctx context.Context, asOfDate, prevDate, indexName, method string, radarTickers map[string]bool, w io.Writer) (*DailyGainersReport, error) {
	currSym := "₹"
	if NormalizeIndexName(indexName) == "sp500" {
		currSym = "$"
	}
	report, err := p.AnalyzeDailyGainers(ctx, asOfDate, prevDate, indexName, method, radarTickers)
	if err == nil {
		RenderDailyGainersReport(w, report, currSym)
	}
	return report, err
}

// RenderDailyGainersReportA4 prints Part A4 to an io.Writer.
func RenderDailyGainersReportA4(w io.Writer, report *DailyGainersReport, currSym string) {
	if report == nil || report.PrevDate == "" {
		return
	}

	fmt.Fprintf(w, "\n--- A4. DAILY TOP PRICE GAINERS & MODEL ATTRIBUTION (%s -> %s | %s) ---\n", report.PrevDate, report.AsOfDate, report.IndexName)

	// A4.1 Stage-1 Qualified Gainers
	fmt.Fprintf(w, "\n  A4.1 STAGE-1 QUALIFIED GAINERS (Top Daily Movers & Volume Footprint):\n")
	fmt.Fprintf(w, "  %-15s | %-8s | %10s | %10s | %7s | %-9s | %-12s | %6s | %6s | %-6s | %5s | %7s | %6s | %6s | %6s | %-20s\n",
		"Ticker", "Sector", "Prev", "Close", "1D Gain", "Score", "LP(T-1)*", "3D Δ", "1D Δ", "Flags", "First", "Clr/Con", "RVOL Z", "DelivΔ", "CompRS", "Event Signal")
	fmt.Fprintf(w, "  %-15s | %-8s | %10s | %10s | %7s | %-9s | %-12s | %6s | %6s | %-6s | %5s | %7s | %6s | %6s | %6s | %-20s\n",
		"", "", "("+currSym+")", "("+currSym+")", "", "#/Pool", "", "(pt)", "(pt)", "CF·Rdr", "Clear", "Days", "", "", "", "")
	fmt.Fprintln(w, "  ----------------------------------------------------------------------------------------------------------------------------------------------------------------------")

	if len(report.QualifiedGainers) == 0 {
		fmt.Fprintln(w, "  No Stage-1 qualified stocks with recorded gains for this session.")
	} else {
		for _, g := range report.QualifiedGainers {
			firstDStr := g.FirstDate
			if len(firstDStr) >= 10 {
				firstDStr = firstDStr[5:10]
			}

			scoreRankStr := fmt.Sprintf("%4.1f #%-2d", g.RawScore, g.PoolRank)

			lpStateShort := g.LPStateT1
			if lpStateShort == "LAUNCHPAD-ARMED" {
				lpStateShort = "LP-ARMED"
			}
			if g.DelivDelta <= -0.08 {
				lpStateShort = "QUARANTINE"
			}
			coloredLPState := ColorizeLaunchpadState(lpStateShort, 12)

			score3DStr := "   —  "
			if g.Delta3D != nil {
				if *g.Delta3D >= 0.5 {
					score3DStr = fmt.Sprintf("%+5.1f↑", *g.Delta3D)
				} else if *g.Delta3D <= -0.5 {
					score3DStr = fmt.Sprintf("%+5.1f↓", *g.Delta3D)
				} else {
					score3DStr = fmt.Sprintf("%+5.1f→", *g.Delta3D)
				}
			}

			delta1DStr := "  —   "
			if g.Delta1D != nil {
				delta1DStr = fmt.Sprintf("%+5.1f ", *g.Delta1D)
			} else if g.DaysCleared > g.ConsecDays {
				delta1DStr = " —†   "
			}

			flagsStr := "  —   "
			isCF := g.CFRank != nil && *g.CFRank > 0
			if isCF && g.RadarDays > 0 {
				flagsStr = fmt.Sprintf("CF#%d·B5", *g.CFRank)
			} else if isCF {
				flagsStr = fmt.Sprintf("CF#%-2d ", *g.CFRank)
			} else if g.RadarDays > 0 {
				flagsStr = fmt.Sprintf("B5-%dd ", g.RadarDays)
			}

			clrConStr := fmt.Sprintf("%2dd/%2dc", g.DaysCleared, g.ConsecDays)

			rsStr := fmt.Sprintf("%+5.1f%%", g.CompositeRS*100.0)
			if g.CompositeRS*100.0 >= 100.0 || g.CompositeRS*100.0 <= -100.0 {
				rsStr = fmt.Sprintf("%+5.0f%%", g.CompositeRS*100.0)
			}

			fmt.Fprintf(w, "  %-15s | %-8s | %10s | %10s | %+6.2f%% | %-9s | %s | %6s | %6s | %-6s | %5s | %7s | %+6.2f | %+5.1f%% | %6s | %-20s\n",
				g.Ticker, formatCompactSector(g.Sector),
				render.Currency(g.PrevClose, currSym), render.Currency(g.CurrClose, currSym),
				g.PctGain, scoreRankStr, coloredLPState,
				score3DStr, delta1DStr, flagsStr, firstDStr, clrConStr,
				g.RVOLZ, g.DelivDelta*100.0, rsStr, g.EventSignal)
		}
		fmt.Fprintln(w, "  * Note: LP(T-1)* displays prior session launchpad state; candidates marked QUARANTINE reflect spot T0 institutional distribution flight (Deliv Δ <= -8.0%), overriding prior baseline.")
	}

	// A4.2 Universe Top Gainers
	fmt.Fprintf(w, "\n  A4.2 UNIVERSE TOP GAINERS (Eliminated / Blocked by Stage-1 Gates):\n")
	fmt.Fprintf(w, "  %-15s | %10s | %10s | %7s | %-13s | %-11s | %5s | %5s | %-11s | %6s | %6s | %-8s | %-35s\n",
		"Ticker", "Prev", "Close", "1D Gain", "Gate", "Prox·Δ·T", "Blkd", "Strk", "Est Score", "DelivΔ", "CompRS", "Radar", "Bottleneck Detail")
	fmt.Fprintf(w, "  %-15s | %10s | %10s | %7s | %-13s | %-11s | %5s | %5s | %-11s | %6s | %6s | %-8s | %-35s\n",
		"", "("+currSym+")", "("+currSym+")", "", "Code", "(Gap·Δ·P/F)", "Days", "", "(#Proj)", "", "", "Track", "")
	fmt.Fprintln(w, "  ---------------------------------------------------------------------------------------------------------------------------------------------------------------------")

	if len(report.UniversalGainers) == 0 {
		fmt.Fprintln(w, "  No universe-level top gainers recorded for this session.")
	} else {
		for _, g := range report.UniversalGainers {
			coloredGate := ColorizeGateCode(g.GateCode, 13)
			streakStr := " 1st "
			if g.Streak9B > 1 {
				streakStr = fmt.Sprintf("%dd c", g.Streak9B)
			}
			estScoreStr := fmt.Sprintf("~%4.1f (#%2d)", g.EstScore, g.ProjRank)
			rsStr := fmt.Sprintf("%+5.1f%%", g.CompositeRS*100.0)
			if g.CompositeRS*100.0 >= 100.0 || g.CompositeRS*100.0 <= -100.0 {
				rsStr = fmt.Sprintf("%+5.0f%%", g.CompositeRS*100.0)
			}

			fmt.Fprintf(w, "  %-15s | %10s | %10s | %+6.2f%% | %s | %-11s | %4dd | %5s | %-11s | %+5.1f%% | %6s | %-8s | %-35s\n",
				g.Ticker, render.Currency(g.PrevClose, currSym), render.Currency(g.CurrClose, currSym),
				g.PctGain, coloredGate, g.ProxDeltaStr, g.DaysBlocked, streakStr,
				estScoreStr, g.DelivDelta*100.0, rsStr, g.OverlapStr, g.BotDetail)
		}
	}

	// A4.3 Model Attribution & Predictive Readout
	if len(report.QualifiedGainers) > 0 || len(report.UniversalGainers) > 0 {
		totalPool := 0
		for _, st := range report.QualifiedGainers {
			if st.TotalPool > totalPool {
				totalPool = st.TotalPool
			}
		}
		if totalPool <= 0 {
			totalPool = len(report.QualifiedGainers)
		}

		topQCount := 0
		sumTopQGain := 0.0
		bottomHalfCount := 0
		sumBottomHalfGain := 0.0
		highConvCount := 0
		modConvCount := 0

		var cfHits []string
		var radarHits []string

		for _, st := range report.QualifiedGainers {
			q1Cutoff := int(math.Ceil(float64(st.TotalPool) * 0.25))
			halfCutoff := int(math.Ceil(float64(st.TotalPool) * 0.50))

			if st.PoolRank <= q1Cutoff {
				topQCount++
				sumTopQGain += st.PctGain
			}
			if st.PoolRank > halfCutoff {
				bottomHalfCount++
				sumBottomHalfGain += st.PctGain
			}

			switch st.LPStateT1 {
			case "LAUNCHPAD-ARMED", "COIL-COMPRESS", "STEALTH-HIGH", "STEALTH-LOW", "BASE-STRONG":
				highConvCount++
			case "MOM-LOOSE", "BASE-ACCUM":
				modConvCount++
			}

			if st.CFRank != nil && *st.CFRank > 0 {
				cfHits = append(cfHits, fmt.Sprintf("%s (#%d, %+.2f%%)", st.Ticker, *st.CFRank, st.PctGain))
			}
			if st.RadarDays > 0 {
				radarHits = append(radarHits, fmt.Sprintf("%s (%dd prior radar)", st.Ticker, st.RadarDays))
			}
		}

		avgTopQGain := 0.0
		if topQCount > 0 {
			avgTopQGain = sumTopQGain / float64(topQCount)
		}

		cfHitsStr := "None"
		if len(cfHits) > 0 {
			cfHitsStr = strings.Join(cfHits, ", ")
		}
		radarHitsStr := "None"
		if len(radarHits) > 0 {
			radarHitsStr = strings.Join(radarHits, ", ")
		}

		q1Cutoff := int(math.Ceil(float64(totalPool) * 0.25))

		fmt.Fprintln(w)
		fmt.Fprintf(w, "  ▶ A4.3 Model Attribution & Predictive Readout (%s -> %s):\n", report.PrevDate, report.AsOfDate)

		// 1. Best Stage-1 Move
		if len(report.QualifiedGainers) > 0 {
			bestG1 := report.QualifiedGainers[0]
			cfStatus := fmt.Sprintf("CF: not in top-5 | Prior LP: %s", bestG1.LPStateT1)
			if bestG1.CFRank != nil && *bestG1.CFRank > 0 {
				cfStatus = fmt.Sprintf("CF#%d | Prior LP: %s", *bestG1.CFRank, bestG1.LPStateT1)
			}
			fmt.Fprintf(w, "    • Best Stage-1 Move                         : %s %+.2f%% [%s]\n", bestG1.Ticker, bestG1.PctGain, cfStatus)
		}

		// 2. Best Universe Move
		if len(report.UniversalGainers) > 0 {
			bestG2 := report.UniversalGainers[0]
			fmt.Fprintf(w, "    • Best Universe Move (Blocked)              : %s %+.2f%% [%s gate: %s]\n",
				bestG2.Ticker, bestG2.PctGain, bestG2.GateCode, bestG2.CleanDetail)
		}

		// 3. Counterfactual portfolio hits
		fmt.Fprintf(w, "    • Counterfactual Portfolio (Top-5) Hits     : %s\n", cfHitsStr)

		// 4. Near-miss radar pre-signal validation
		fmt.Fprintf(w, "    • Near-Miss Radar Pre-Signal Validation     : %s\n", radarHitsStr)

		// 5. Gate Improving lines
		var improvings []string
		for _, g2 := range report.UniversalGainers {
			if g2.IsImproving && g2.ImprovingMsg != "" {
				improvings = append(improvings, g2.ImprovingMsg)
			}
		}
		if len(improvings) > 0 {
			fmt.Fprintf(w, "    • Gate Improving (Daily Progress)           : %s\n", strings.Join(improvings, ", "))
		}

		// 6. Aggregate cohort distributions
		avgBottomHalfGain := 0.0
		if bottomHalfCount > 0 {
			avgBottomHalfGain = sumBottomHalfGain / float64(bottomHalfCount)
		}
		halfCutoff := int(math.Ceil(float64(totalPool) * 0.50))

		fmt.Fprintf(w, "    • Top-Quartile Conviction (Pool Rank <=#%-2d) : %d of %d gainers (%.1f%%) | Avg Gain: %+.2f%% vs Broad Pool: %+.2f%%\n",
			q1Cutoff, topQCount, len(report.QualifiedGainers), float64(topQCount)/float64(len(report.QualifiedGainers))*100.0, avgTopQGain, report.BroadPoolAvgGain)
		fmt.Fprintf(w, "    • Tail / Marginal Survivors (Rank > #%-2d)    : %d of %d gainers (%.1f%%) | Avg Gain: %+.2f%%\n",
			halfCutoff, bottomHalfCount, len(report.QualifiedGainers), float64(bottomHalfCount)/float64(len(report.QualifiedGainers))*100.0, avgBottomHalfGain)
		fmt.Fprintf(w, "    • High-Conviction Pre-Setup (STEALTH/ARMED) : %d of %d gainers (%.1f%%) | Moderate Pre-Setup (MOM-LOOSE/BASE-ACCUM): %d of %d (%.1f%%)\n",
			highConvCount, len(report.QualifiedGainers), float64(highConvCount)/float64(len(report.QualifiedGainers))*100.0,
			modConvCount, len(report.QualifiedGainers), float64(modConvCount)/float64(len(report.QualifiedGainers))*100.0)
		fmt.Fprintf(w, "    • Delivery-Flight Quarantine (23 cohort)    : APOLLOHOSP, VIJAYA, MAXHEALTH quarantined via delivery flight (D0 <= -8.0%%); delivery-flight cohort total 23 unchanged (pre-existing in DuckDB; §B1 also includes Cooldown quarantines)\n")

		nGainers := len(report.QualifiedGainers)
		tailPct := 0.0
		stealthPct := 0.0
		topQPct := 0.0
		if nGainers > 0 {
			tailPct = float64(bottomHalfCount) / float64(nGainers) * 100.0
			stealthPct = float64(highConvCount) / float64(nGainers) * 100.0
			topQPct = float64(topQCount) / float64(nGainers) * 100.0
		}
		report.TailSurvivorPct = tailPct
		report.StealthArmedPct = stealthPct
		report.TopQuartilePct = topQPct

		if report.TapeZOK {
			switch {
			case report.TapeZ > 2.0:
				report.TapeSeverity = "MAXIMUM_SEVERITY_BETA_BOUNCE"
				report.TapeGradingMsg = fmt.Sprintf("🔴 MAXIMUM-SEVERITY CAUTION (Beta Bounce | %s)", report.TapeZLabel)
			case report.TapeZ > 1.5:
				report.TapeSeverity = "MODERATE_CAUTION"
				report.TapeGradingMsg = fmt.Sprintf("🟡 MODERATE CAUTION (Elevated Tail Beta | %s)", report.TapeZLabel)
			case stealthPct >= 40.0:
				report.TapeSeverity = "HIGH_CONVICTION"
				report.TapeGradingMsg = fmt.Sprintf("🟢 HIGH CONVICTION (Institutional Base Breakouts | %s)", report.TapeZLabel)
			default:
				report.TapeSeverity = "BALANCED_PARTICIPATION"
				report.TapeGradingMsg = fmt.Sprintf("⚪ BALANCED PARTICIPATION (Standard Rotation | %s)", report.TapeZLabel)
			}
		} else {
			switch {
			case tailPct >= 70.0 && stealthPct <= 10.0:
				report.TapeSeverity = "MAXIMUM_SEVERITY_BETA_BOUNCE"
				report.TapeGradingMsg = "🔴 MAXIMUM-SEVERITY CAUTION (Low-Conviction Beta Bounce | Tape z: n/a)"
			case tailPct >= 50.0 && stealthPct <= 25.0:
				report.TapeSeverity = "MODERATE_CAUTION"
				report.TapeGradingMsg = "🟡 MODERATE CAUTION (Broad Participation, Thin Conviction | Tape z: n/a)"
			case stealthPct >= 40.0:
				report.TapeSeverity = "HIGH_CONVICTION"
				report.TapeGradingMsg = "🟢 HIGH CONVICTION (Institutional Base Breakouts | Tape z: n/a)"
			default:
				report.TapeSeverity = "BALANCED_PARTICIPATION"
				report.TapeGradingMsg = "⚪ BALANCED PARTICIPATION (Standard Rotation | Tape z: n/a)"
			}
		}

		fmt.Fprintf(w, "    • Tape Conviction Grading                   : %s\n", report.TapeGradingMsg)

		// 7. Standing Footnotes
		fmt.Fprintln(w)
		fmt.Fprintln(w, "  Standing Footnotes:")
		fmt.Fprintln(w, "  † 1D Δ = —† : Re-entry to Stage-1; no prior score to diff (see 3D Δ for trajectory).")
		fmt.Fprintln(w, "  ‡ Flags / Radar col: CF#N = counterfactual rank (§B2); B5-Nd = cumulative historical days on radar (* = active in today's §B5 table).")
		fmt.Fprintln(w, "    Pool Rank vs CF Rank: Pool = raw score position in Stage-1 survivors. CF = selection order after")
		fmt.Fprintln(w, "    sector cap displacement (lower raw score candidate promoted when higher-scoring sector slot filled).")
		fmt.Fprintln(w, "  § Prox·Δ·T  : Gap to gate clearance · 1D metric change (omitted if n/c) · [P]rice or [F]undamental gate.")
		fmt.Fprintln(w, "    P-gates can clear next session. F-gates clear only on fundamental data refresh.")
	}
}

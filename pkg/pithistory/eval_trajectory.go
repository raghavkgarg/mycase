package pithistory

import (
	"context"
	"fmt"
	"io"
	"sort"
)

// deriveShiftDriver analyzes component deltas to describe why a candidate's score shifted.
func deriveShiftDriver(diff, priceChg, vcp, prevVCP, rs, prevRS, deliv, prevDeliv float64) string {
	dDeliv := (deliv - prevDeliv) * 100.0
	dRS := (rs - prevRS) * 100.0
	dVCP := vcp - prevVCP // Curr - Prev: positive means loosening, negative means tightening

	if diff > 0 {
		// 1. Extreme delivery inflow
		if dDeliv >= 3.0 {
			if priceChg < 0 {
				return fmt.Sprintf("Accum on Dip (Deliv +%.1f%%)", dDeliv)
			}
			return fmt.Sprintf("Deliv Inflow (+%.1f%%)", dDeliv)
		}
		// 2. Base contraction / VCP tightening
		if dVCP <= -0.15 {
			return fmt.Sprintf("VCP Tight (%+.2f)", dVCP)
		}
		// 3. RS expansion
		if dRS >= 2.5 {
			return fmt.Sprintf("RS Surge (+%.1f%%)", dRS)
		}
		// 4. Direction-aware scoring check (gainers falling in price)
		if priceChg < 0 {
			if dDeliv > 0 {
				return fmt.Sprintf("Deliv Δ Lift (+%.1f%%)", dDeliv)
			}
			if dRS > 0 {
				return fmt.Sprintf("RS Outperf (+%.1f%%)", dRS)
			}
			if dVCP < 0 {
				return fmt.Sprintf("Base Tightening (%+.2f)", dVCP)
			}
			// Non-linear modifier inference: price dipped back into 20-SMA sweet spot
			if priceChg < -1.0 && priceChg >= -4.0 && deliv > -0.05 && dVCP >= 0 {
				return "Pivot Mean-Revert (+D_pivot)"
			}
		}
		if priceChg < -1.0 && priceChg >= -4.0 && deliv > -0.05 && dVCP >= 0 {
			return "Pivot Mean-Revert (+D_pivot)"
		}
		if dDeliv > 0 {
			return fmt.Sprintf("Deliv Δ Lift (+%.1f%%)", dDeliv)
		}
		if dRS > 0 {
			return fmt.Sprintf("RS Outperf (+%.1f%%)", dRS)
		}
		if dVCP < 0 {
			return fmt.Sprintf("Base Tightening (%+.2f)", dVCP)
		}
		return fmt.Sprintf("Multi-Pillar (+%.1fpt)", diff)
	}

	// Decliners (diff < 0)
	// 1. Extreme delivery outflow
	if dDeliv <= -3.0 {
		return fmt.Sprintf("Deliv Outflow (%.1f%%)", dDeliv)
	}
	// 2. Base expansion / VCP loosening
	if dVCP >= 0.15 {
		return fmt.Sprintf("VCP Loose (%+.2f)", dVCP)
	}
	// 3. RS decay
	if dRS <= -2.5 {
		return fmt.Sprintf("RS Decay (%.1f%%)", dRS)
	}
	// 4. Non-linear modifier inference: price rallied away into overextension
	if priceChg > 2.0 && dRS >= 0 {
		return "Pivot Overextended (-D_pivot)"
	}
	if dVCP > 0.05 {
		return fmt.Sprintf("Base Expansion (%+.2f)", dVCP)
	}
	if dDeliv < 0 {
		return fmt.Sprintf("Deliv Decline (%+.1f%%)", dDeliv)
	}
	if dRS < 0 {
		return fmt.Sprintf("RS Fade (%+.1f%%)", dRS)
	}
	return fmt.Sprintf("Multi-Pillar (%+.1fpt)", diff)
}

// AnalyzeTrajectoryShifts queries cross-run score shifts (Section 5) and returns a TrajectoryShiftReport.
func (p *DB) AnalyzeTrajectoryShifts(ctx context.Context, asOfDate, prevAsOfDate, indexName, method string, prevUncalibrated, currUncalibrated bool) (*TrajectoryShiftReport, error) {
	indexName = NormalizeIndexName(indexName)
	report := &TrajectoryShiftReport{
		AsOfDate:          asOfDate,
		PrevAsOfDate:      prevAsOfDate,
		CalibrationNotice: prevUncalibrated && !currUncalibrated,
		DeclinerMap:       make(map[string]bool),
	}

	shiftsQuery := `
SELECT 
    curr.ticker,
    COALESCE(NULLIF(curr.sector, ''), 'Unknown'),
    prev.raw_score,
    curr.raw_score,
    curr.raw_score - prev.raw_score as diff,
    COALESCE(CASE WHEN p_prev.close > 0 THEN ((p_curr.close - p_prev.close) / p_prev.close) * 100.0 ELSE 0.0 END, 0.0) as price_change_pct,
    curr.vcp_ratio,
    curr.composite_rs,
    curr.delivery_delta,
    COALESCE(prev.vcp_ratio, curr.vcp_ratio),
    COALESCE(prev.composite_rs, curr.composite_rs),
    COALESCE(prev.delivery_delta, curr.delivery_delta)
FROM v_pit_candidate_scores curr
JOIN v_pit_candidate_scores prev 
  ON curr.ticker = prev.ticker 
 AND curr.index_name = prev.index_name 
 AND curr.method = prev.method
LEFT JOIN prices p_prev ON curr.ticker = p_prev.ticker AND p_prev.date = prev.as_of_date
LEFT JOIN prices p_curr ON curr.ticker = p_curr.ticker AND p_curr.date = curr.as_of_date
WHERE curr.as_of_date = ? 
  AND prev.as_of_date = ?
  AND curr.index_name = ? 
  AND curr.method = ?
  AND curr.passed_stage1 = true
  AND prev.passed_stage1 = true
  AND (curr.data_fetch_failed = false OR curr.data_fetch_failed IS NULL)
  AND (prev.data_fetch_failed = false OR prev.data_fetch_failed IS NULL)
  AND curr.raw_score > 0.0
  AND prev.raw_score > 0.0
  AND ABS(curr.raw_score - prev.raw_score) >= 4.0
ORDER BY diff DESC;
`
	shiftRows, err := p.db.QueryContext(ctx, shiftsQuery, asOfDate, prevAsOfDate, indexName, method)
	if err != nil {
		return nil, fmt.Errorf("querying trajectory shifts: %w", err)
	}
	defer shiftRows.Close()

	for shiftRows.Next() {
		var ticker, sec string
		var prevScore, currScore, diff, priceChg, vcp, rs, deliv, prevVCP, prevRS, prevDeliv float64
		if err := shiftRows.Scan(&ticker, &sec, &prevScore, &currScore, &diff, &priceChg, &vcp, &rs, &deliv, &prevVCP, &prevRS, &prevDeliv); err == nil {
			driver := deriveShiftDriver(diff, priceChg, vcp, prevVCP, rs, prevRS, deliv, prevDeliv)
			item := TrajectoryShiftItem{
				Ticker:        ticker,
				Sector:        sec,
				PrevScore:     prevScore,
				CurrScore:     currScore,
				ScoreShift:    diff,
				PriceChange:   priceChg,
				VCPRatio:      vcp,
				CompositeRS:   rs,
				DeliveryDelta: deliv,
				ShiftDriver:   driver,
			}
			if diff > 0 {
				report.Gainers = append(report.Gainers, item)
			} else {
				report.Decliners = append(report.Decliners, item)
				isTightCoil := vcp <= 0.75 && deliv > 0 && diff > -10.0
				if !isTightCoil {
					report.DeclinerMap[ticker] = true
				}
			}
		}
	}

	sort.Slice(report.Decliners, func(i, j int) bool {
		return report.Decliners[i].ScoreShift < report.Decliners[j].ScoreShift
	})

	report.TotalShifts = len(report.Gainers) + len(report.Decliners)
	return report, nil
}

// RenderTrajectoryShiftsReport formats Section 5 output to an io.Writer.
func RenderTrajectoryShiftsReport(w io.Writer, report *TrajectoryShiftReport) {
	fmt.Fprintf(w, "\n--- 5. SIGNIFICANT SCORE SHIFTS & TRAJECTORY (|Δ| >= 4.0 pts: %s -> %s) ---\n", report.PrevAsOfDate, report.AsOfDate)
	if report.CalibrationNotice {
		fmt.Fprintln(w, "  🚨 [CALIBRATION NOTICE] Runs span Pillar 4 methodology upgrade (uncalibrated -> calibrated).")
		fmt.Fprintln(w, "     Negative score shifts reflect removal of legacy delivery subsidy, not technical breakdown.")
		fmt.Fprintln(w)
	}

	if report.TotalShifts == 0 {
		fmt.Fprintln(w, "  No candidates experienced score shifts >= 4.0 pts between consecutive runs.")
		return
	}

	fmt.Fprintf(w, "  Total Shifts (|Δ| >= 4.0 pts): %d candidates (%d gainers, %d decliners)\n\n", report.TotalShifts, len(report.Gainers), len(report.Decliners))

	printShiftTable := func(subTitle string, list []TrajectoryShiftItem, limit int) {
		if len(list) == 0 {
			return
		}
		fmt.Fprintf(w, "  ▶ %s:\n", subTitle)
		fmt.Fprintf(w, "  %-15s | %-16s | %-10s | %-10s | %-12s | %-11s | %-8s | %-8s | %-9s | %s\n",
			"Ticker", "Sector", "Prev Score", "Curr Score", "Score Shift", "% Price Chg", "VCP ATR", "Comp RS", "Deliv Δ", "Shift Driver")
		fmt.Fprintln(w, "  ---------------------------------------------------------------------------------------------------------------------------------------------")
		n := len(list)
		if limit > 0 && n > limit {
			n = limit
		}
		for i := 0; i < n; i++ {
			r := list[i]
			fmt.Fprintf(w, "  %-15s | %-16s | %10.1f | %10.1f | %+10.1fpt | %+10.2f%% | %8.2f | %+7.1f%% | %+8.1f%% | %s\n",
				r.Ticker, formatConciseSector(r.Sector), r.PrevScore, r.CurrScore, r.ScoreShift, r.PriceChange, r.VCPRatio, r.CompositeRS*100.0, r.DeliveryDelta*100.0, r.ShiftDriver)
		}
		fmt.Fprintln(w)
	}

	printShiftTable("Top Positive Score Gainers", report.Gainers, 10)
	printShiftTable("Top Negative Score Decliners", report.Decliners, 10)
	fmt.Fprintln(w, "  * Shift Driver Convention: All deltas Δ = Curr - Prev. VCP Loose (+Δ) / Tight (-Δ). Deliv Inflow (+Δ) / Outflow (-Δ).")
}

// PrintTrajectoryShiftsSection executes AnalyzeTrajectoryShifts and renders to w.
func (p *DB) PrintTrajectoryShiftsSection(ctx context.Context, asOfDate, prevAsOfDate, indexName, method string, prevUncalibrated, currUncalibrated bool, w io.Writer) (*TrajectoryShiftReport, error) {
	report, err := p.AnalyzeTrajectoryShifts(ctx, asOfDate, prevAsOfDate, indexName, method, prevUncalibrated, currUncalibrated)
	if err != nil {
		return nil, err
	}
	RenderTrajectoryShiftsReport(w, report)
	return report, nil
}

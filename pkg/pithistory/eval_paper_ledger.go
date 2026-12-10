package pithistory

import (
	"fmt"
	"io"
	"strings"

	"github.com/raghavkgarg/mycase/pkg/costs"
)

// RenderPaperLedgerSection prints the coherent Model Paper Portfolio Ledger (₹1,00,000 replay)
// into Part A of the EMB report, showing explicit BUY/HOLD/LIQUIDATE actions, open positions,
// recent closed trades with post-exit 5D/10D counterfactuals, and the strategy scorecard.
func RenderPaperLedgerSection(w io.Writer, s *PaperLedgerSummary) {
	renderPaperLedgerBody(w, s, "A6. MODEL PAPER PORTFOLIO LEDGER (Coherent T+1 Replay")
}

// RenderB2ProbeCounterfactual prints the separate Counterfactual D3 + B2 Spot-Clr Probe book (10% / ₹10k probes).
func RenderB2ProbeCounterfactual(w io.Writer, b2 *PaperLedgerSummary) {
	renderPaperLedgerBody(w, b2, "A7. COUNTERFACTUAL: D3 + B2 SPOT-CLR PROBES (10% / ₹10k when R >= 0.50")
}

func renderPaperLedgerBody(w io.Writer, s *PaperLedgerSummary, titlePrefix string) {
	if s == nil {
		return
	}

	committed := s.BaseCapital + s.FreshCashAdded
	pureEquityPnL := s.RealizedPnL + s.UnrealizedPnL
	pureEquityPct := 0.0
	liquidYieldPct := 0.0
	if committed > 0 {
		pureEquityPct = (pureEquityPnL / committed) * 100.0
		liquidYieldPct = (s.LiquidYieldINR / committed) * 100.0
	}
	fmt.Fprintf(w, "\n--- %s | As-Of: %s) ---\n", titlePrefix, s.AsOfDate)
	fmt.Fprintf(w, "  Total Portfolio: %s (%+.2f%%) | Committed: %s (Base: %s + Fresh: %s) | Cash: %s | Invested: %s\n",
		FormatINR(s.TotalEquity, false), s.TotalReturnPct,
		FormatINR(committed, false), FormatINR(s.BaseCapital, false), FormatINR(s.FreshCashAdded, false),
		FormatINR(s.CashBalance, false), FormatINR(s.InvestedMarketValue, false))
	fmt.Fprintf(w, "  Pure Equity: %s (%+.2f%%) [Realized %s + Unrealized %s] | Cash Yield (NSE:LIQUIDCASE): %s (%+.2f%%)\n",
		FormatINR(pureEquityPnL, true), pureEquityPct,
		FormatINR(s.RealizedPnL, true), FormatINR(s.UnrealizedPnL, true),
		FormatINR(s.LiquidYieldINR, true), liquidYieldPct)
	// ENH-2.2: Ex-Top-Contributor P&L Attribution & India Friction / Portfolio-Level Tax
	topTkr, topPnL, exTopPnL := ComputeExTopContributorAttribution(s.OpenPositions, pureEquityPnL)
	if len(s.RecentClosed) > 0 {
		closedTopTkr, closedTopPnL, _ := ComputeExTopContributorAttribution(s.RecentClosed, pureEquityPnL)
		if closedTopTkr != "" && (topTkr == "" || closedTopPnL > topPnL) {
			topTkr = closedTopTkr
			topPnL = closedTopPnL
			exTopPnL = pureEquityPnL - topPnL
		}
	}
	if topTkr != "" {
		fmt.Fprintf(w, "  Ex-Top Attribution: Top (%s: %s) | Ex-Top Equity: %s (%+.2f%%) | Fill Model: V1_BACKFILL_CLOSE (V2_ADV_50BPS parallel)\n",
			topTkr, FormatINR(topPnL, true), FormatINR(exTopPnL, true), (exTopPnL/max(committed, 1.0))*100.0)
	}
	taxCfg := costs.DefaultPortfolioTaxConfig()
	eqTax, lcTax, _ := costs.ComputePortfolioNetTax(s.RealizedPnL, s.LiquidYieldINR, taxCfg)
	// Deduct delivery STT (0.1% per side) + ₹18/scrip/day DP charge across closed sells
	soldByDate := make(map[string]map[string]bool)
	var estFriction float64
	var calInputs []StopCalibrationInput
	for _, cp := range s.RecentClosed {
		if soldByDate[cp.ExitDate] == nil {
			soldByDate[cp.ExitDate] = make(map[string]bool)
		}
		dp := ComputeSellDPCharge(soldByDate[cp.ExitDate], cp.Ticker, taxCfg.DPChargePerScripDay)
		notional := cp.AllocatedCapital
		if notional <= 0 {
			notional = 20000.0
		}
		estFriction += dp + 2.0*notional*taxCfg.STTRate
		calInputs = append(calInputs, StopCalibrationInput{
			Ticker:         cp.Ticker,
			EntryPrice:     cp.EntryPrice,
			ExitPrice:      cp.ExitPrice,
			MFEPct:         cp.MFEPct,
			MAEPct:         cp.MAEPct,
			RealizedRetPct: cp.RealizedRetPct,
			PostExit5DRet:  cp.PostExit5DRet,
			PostExit10DRet: cp.PostExit10DRet,
			ExitReason:     cp.ExitReason,
		})
	}
	if len(s.RecentClosed) == 0 && s.ClosedTrades > 0 {
		estFriction = float64(s.ClosedTrades) * (taxCfg.DPChargePerScripDay + 2.0*20000.0*taxCfg.STTRate)
	}
	netEquityAfterTax := pureEquityPnL - estFriction - eqTax
	netLiquidAfterTax := s.LiquidYieldINR - lcTax
	fmt.Fprintf(w, "  Net-of-Friction/Tax: Est Friction %s (STT 0.1%%/side + ₹18/scrip/day DP) | Equity STCG (20%%+4%% cess): %s | LIQUIDCASE Slab Tax (30%%+4%%): %s | Net Total: %s\n",
		FormatINR(estFriction, false), FormatINR(eqTax, false), FormatINR(lcTax, false), FormatINR(netEquityAfterTax+netLiquidAfterTax, true))
	if len(calInputs) > 0 {
		cal := EvaluateStopCalibration(calInputs, 3.0)
		fmt.Fprintf(w, "  Stop Calibration (ENH-2.3): Fixed -8%%=%d | Post-10D >=+10%% Regret=%d | STAGE1_FAIL Correct=%d | Illustrative Break-Even (n=%d): %.1f%%\n",
			cal.Fixed8StopCount, cal.PostExitRegretCount, cal.Stage1FailCorrectCount, cal.ClosedCount, cal.IllustrativeBreakEven)
	}

	// ENH-2.2: Suppress headline win-rate/hold stats in both A6 and A7 until closed n >= 10
	if s.ClosedTrades < 10 {
		fmt.Fprintf(w, "  Scorecard: Trades %d (%d Open, %d Pending, %d Closed) | Win Rate / Avg Hold: [SUPPRESSED: closed n=%d < 10]\n",
			s.TotalTrades, s.OpenCount, s.PendingCount, s.ClosedTrades, s.ClosedTrades)
	} else {
		fmt.Fprintf(w, "  Scorecard: Trades %d (%d Open, %d Pending, %d Closed) | Win Rate: %.1f%% | Avg Win: %+.2f%% | Avg Loss: %+.2f%% | Avg Hold: %.1fd | Whipsaws (<=3d): %d\n",
			s.TotalTrades, s.OpenCount, s.PendingCount, s.ClosedTrades,
			s.WinRatePct, s.AvgWinPct, s.AvgLossPct, s.AvgHoldDays, s.WhipsawCount)
	}

	var visibleActions []PaperActionItem
	for _, a := range s.TodayActions {
		if a.Action == "AVOID_SHADOW" {
			continue // Surfaced as DEFERRED/AVOID in B0.1 rather than execution diff
		}
		visibleActions = append(visibleActions, a)
	}
	if len(visibleActions) > 0 {
		fmt.Fprintln(w)
		fmt.Fprintln(w, "  ▶ TODAY'S ACTION DIFF (Explicit BUY / HOLD / LIQUIDATE):")
		fmt.Fprintf(w, "  %-14s | %-15s | %-12s | %10s | %10s | %7s | %-26s | %s\n",
			"Ticker", "Sector", "Action", "Ref Px", "Capital", "EffSc", "Execution Window", "Reason")
		fmt.Fprintln(w, "  "+strings.Repeat("-", 128))
		for _, a := range visibleActions {
			badge := a.Action
			switch a.Action {
			case "BUY_SIGNAL":
				badge = "🟢 BUY"
			case "CASH_SKIP":
				badge = "⏸ CASH-SKIP"
			case "EXIT_SIGNAL":
				badge = "🔴 LIQUIDATE"
			case "HOLD":
				badge = "🟡 HOLD"
			case "DILUTE_TRIM":
				badge = "🟠 DILUTE"
			case "BUY_FILL":
				badge = "✅ BUY FILL"
			case "EXIT_FILL":
				badge = "✔ EXIT FILL"
			case "AVOID_SHADOW":
				badge = "⛔ AVOID"
			}
			pxStr := "—"
			if a.Price > 0 {
				pxStr = fmt.Sprintf("₹%.2f", a.Price)
			}
			capStr := "—"
			if a.Capital > 0 {
				capStr = FormatINR(a.Capital, false)
			}
			fmt.Fprintf(w, "  %-14s | %-15s | %-12s | %10s | %10s | %7.1f | %-26s | %s\n",
				a.Ticker, truncStr(a.Sector, 15), badge, pxStr, capStr, a.EffScore, a.FillNote, a.Reason)
		}
	}

	if len(s.OpenPositions) > 0 {
		fmt.Fprintln(w)
		if strings.HasPrefix(titlePrefix, "A7.") {
			fmt.Fprintln(w, "  ▶ OPEN & PENDING PROBE POSITIONS (Counterfactual):")
		} else {
			fmt.Fprintln(w, "  ▶ OPEN & PENDING PAPER POSITIONS:")
		}
		fmt.Fprintf(w, "  %-14s | %-12s | %-10s | %-10s | %-10s | %9s | %9s | %10s | %7s | %5s | %s\n",
			"Ticker", "Status", "Buy Rec", "Entry Date", "Exit Rec", "Entry Px", "Curr Px", "Unrlzd", "Ret %", "Days", "Fill / Note")
		fmt.Fprintln(w, "  "+strings.Repeat("-", 138))
		for _, p := range s.OpenPositions {
			entryDt := p.EntryDate
			if entryDt == "" {
				entryDt = "Pending"
			}
			exitRecDt := p.ExitSignalDate
			if exitRecDt == "" {
				exitRecDt = "—"
			}
			entryPxStr := "Pending"
			if p.EntryPrice > 0 {
				entryPxStr = fmt.Sprintf("₹%.2f", p.EntryPrice)
			}
			currPxStr := "—"
			if p.CurrPrice > 0 {
				currPxStr = fmt.Sprintf("₹%.2f", p.CurrPrice)
			}
			note := p.FillSource
			if p.Status == PaperStatusOpenPending {
				note = fmt.Sprintf("Queued -> T+1 9:30-10:30 AM (%s)", FormatINR(p.AllocatedCapital, false))
			} else if p.Status == PaperStatusExitPending {
				note = fmt.Sprintf("EXIT T+1 9:30-10:30 AM (%s)", p.ExitReason)
			} else if p.DilutePending {
				note = "DILUTE PENDING (T+1 50% trim)"
			}
			fmt.Fprintf(w, "  %-14s | %-12s | %-10s | %-10s | %-10s | %9s | %9s | %10s | %+6.2f%% | %4dd | %s\n",
				p.Ticker, p.Status, p.SignalDate, entryDt, exitRecDt, entryPxStr, currPxStr,
				FormatINR(p.UnrealizedPnLINR, true), p.UnrealizedRetPct, p.DaysHeld, note)
		}
	}

	if len(s.RecentClosed) > 0 {
		fmt.Fprintln(w)
		fmt.Fprintln(w, "  ▶ RECENT CLOSED PAPER TRADES (Last 10 + Post-Exit 5D/10D):")
		fmt.Fprintf(w, "  %-14s | %-10s -> %-10s | %-10s -> %-10s | %9s -> %9s | %8s | %7s | %7s | %7s | %s\n",
			"Ticker", "Buy Rec", "Entry", "Exit Rec", "Actual Exit", "Entry Px", "Exit Px", "Net %", "MFE %", "Post5D", "Post10D", "Exit Reason")
		fmt.Fprintln(w, "  "+strings.Repeat("-", 158))
		for _, p := range s.RecentClosed {
			p5 := "—"
			if p.PostExit5DRet != nil {
				p5 = fmt.Sprintf("%+.1f%%", *p.PostExit5DRet)
			}
			p10 := "—"
			if p.PostExit10DRet != nil {
				p10 = fmt.Sprintf("%+.1f%%", *p.PostExit10DRet)
			}
			exitRec := p.ExitSignalDate
			if exitRec == "" {
				exitRec = "—"
			}
			fmt.Fprintf(w, "  %-14s | %-10s -> %-10s | %-10s -> %-10s | %9.2f -> %9.2f | %+7.2f%% | %+6.2f%% | %7s | %7s | %s\n",
				p.Ticker, p.SignalDate, p.EntryDate, exitRec, p.ExitDate, p.EntryPrice, p.ExitPrice,
				p.RealizedRetPct, p.MFEPct, p5, p10, p.ExitReason)
		}
	}
	fmt.Fprintln(w)
}

func truncStr(s string, max int) string {
	if len(s) <= max {
		return s
	}
	if max <= 1 {
		return s[:max]
	}
	return s[:max-1] + "…"
}

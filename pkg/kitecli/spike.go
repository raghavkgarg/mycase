package kitecli

import (
	"fmt"
	"math"
)

// Spike verdict constants returned by ClassifySpike.
const (
	VerdictHolidayPhantom = "HOLIDAY_PHANTOM"
	VerdictSplitArtifact  = "SPLIT_ARTIFACT"
	VerdictRealMove       = "REAL_MOVE"
	VerdictNoMatch        = "MISMATCH"
)

// SpikeCheck summarizes the comparison between a flagged DB price bar and
// official Zerodha NSE/BSE daily candles.
type SpikeCheck struct {
	Ticker        string
	Date          string
	Verdict       string
	KitePrevClose float64
	KiteClose     float64
	KiteReturnPct float64
	SplitFactor   float64
	Note          string
}

// ClassifySpike compares a flagged DB spike bar against Zerodha daily candles
// covering [date-5d, date+5d].
func ClassifySpike(ticker, date string, dbPrevClose, dbClose, dbVol float64, candles []Candle) SpikeCheck {
	res := SpikeCheck{
		Ticker: ticker,
		Date:   date,
	}

	idx := -1
	for i, c := range candles {
		if c.Timestamp.Format("2006-01-02") == date {
			idx = i
			break
		}
	}

	if idx < 0 {
		if dbVol == 0 {
			res.Verdict = VerdictHolidayPhantom
			res.Note = "no NSE/BSE trading bar on this date (0-vol phantom row)"
			return res
		}
		res.Verdict = VerdictNoMatch
		res.Note = "no matching Zerodha candle for date"
		return res
	}

	curr := candles[idx]
	res.KiteClose = curr.Close
	if idx > 0 {
		prev := candles[idx-1]
		res.KitePrevClose = prev.Close
		if prev.Close > 0 {
			res.KiteReturnPct = (curr.Close - prev.Close) / prev.Close * 100.0
		}
		if math.Abs(res.KiteReturnPct) >= 40.0 {
			res.Verdict = VerdictRealMove
			res.Note = fmt.Sprintf("confirmed real NSE move (%+.2f%%)", res.KiteReturnPct)
			return res
		}
		if dbPrevClose > 0 && prev.Close > 0 {
			ratio := dbPrevClose / prev.Close
			if ratio > 1.3 {
				factor := ratio
				rounded := math.Round(ratio)
				if rounded >= 2 && math.Abs(ratio-rounded)/rounded <= 0.10 {
					factor = rounded
				}
				res.Verdict = VerdictSplitArtifact
				res.SplitFactor = factor
				res.Note = fmt.Sprintf("pre-split mismatch ≈%.0f:1 (Kite %+.2f%% vs DB)", factor, res.KiteReturnPct)
				return res
			}
		}
	}

	if dbClose > 0 && curr.Close > 0 {
		diffPct := math.Abs(dbClose-curr.Close) / curr.Close * 100.0
		if diffPct > 10.0 {
			res.Verdict = VerdictNoMatch
			res.Note = fmt.Sprintf("DB close %.2f diverges from Kite %.2f (%.1f%%)", dbClose, curr.Close, diffPct)
			return res
		}
	}
	res.Verdict = VerdictNoMatch
	res.Note = fmt.Sprintf("Kite return %+.2f%% (manual review recommended)", res.KiteReturnPct)
	return res
}

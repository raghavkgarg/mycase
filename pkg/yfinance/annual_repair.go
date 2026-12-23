package yfinance

import (
	"fmt"
	"sort"
	"strings"
)

// backfillAnnualRevenueFromEarnings fills AnnualRevenue from Yahoo's
// earnings.financialsChart.yearly when the timeseries endpoint omits
// annualTotalRevenue. Each 4-digit year is aligned to the latest matching
// fiscal year-end date found in sibling annual series (handling non-March
// and 15-month transitional fiscal year-ends). Non-positive revenues are
// skipped, and the returned slice is sorted chronologically (oldest -> newest).
func backfillAnnualRevenueFromEarnings(ticker string, earnings []AnnualFinancial, siblingSeries ...[]AnnualMetric) []AnnualMetric {
	if len(earnings) == 0 {
		return nil
	}

	latestDateByYear := make(map[string]string)
	for _, series := range siblingSeries {
		for _, m := range series {
			if len(m.Date) < 4 {
				continue
			}
			yr := m.Date[:4]
			if prev, ok := latestDateByYear[yr]; !ok || m.Date > prev {
				latestDateByYear[yr] = m.Date
			}
		}
	}

	isIndian := strings.HasPrefix(ticker, "NSE:") ||
		strings.HasPrefix(ticker, "BSE:") ||
		strings.HasSuffix(ticker, ".NS") ||
		strings.HasSuffix(ticker, ".BO")

	byDate := make(map[string]float64)
	for _, e := range earnings {
		if e.Revenue <= 0 {
			continue
		}
		if e.Revenue <= 0 || e.Year < 1900 || e.Year > 2100 {
			continue
		}
		yr := fmt.Sprintf("%04d", e.Year)
		dateStr, ok := latestDateByYear[yr]
		if !ok {
			if isIndian {
				dateStr = yr + "-03-31"
			} else {
				dateStr = yr + "-12-31"
			}
		}
		byDate[dateStr] = e.Revenue
	}

	if len(byDate) == 0 {
		return nil
	}

	out := make([]AnnualMetric, 0, len(byDate))
	for dt, val := range byDate {
		out = append(out, AnnualMetric{Date: dt, Value: val})
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Date < out[j].Date
	})
	return out
}

// mergeAnnualSeriesCarryForward preserves prior cached annual slices whenever
// a fresh upstream timeseries fetch returns an empty slice for that field.
// It returns the canonical names of fields that were carried forward.
func mergeAnnualSeriesCarryForward(fresh, cached *Fundamentals) []string {
	if fresh == nil || cached == nil {
		return nil
	}

	var carried []string
	carry := func(name string, dst *[]AnnualMetric, src []AnnualMetric) {
		if len(*dst) == 0 && len(src) > 0 {
			cp := make([]AnnualMetric, len(src))
			copy(cp, src)
			*dst = cp
			carried = append(carried, name)
		}
	}

	carry("AnnualRevenue", &fresh.AnnualRevenue, cached.AnnualRevenue)
	carry("AnnualGrossProfit", &fresh.AnnualGrossProfit, cached.AnnualGrossProfit)
	carry("AnnualNetPPE", &fresh.AnnualNetPPE, cached.AnnualNetPPE)
	carry("AnnualAccountsReceivable", &fresh.AnnualAccountsReceivable, cached.AnnualAccountsReceivable)
	carry("AnnualCapEx", &fresh.AnnualCapEx, cached.AnnualCapEx)
	carry("AnnualOperatingIncome", &fresh.AnnualOperatingIncome, cached.AnnualOperatingIncome)
	carry("AnnualTotalAssets", &fresh.AnnualTotalAssets, cached.AnnualTotalAssets)
	carry("AnnualCurrentLiabilities", &fresh.AnnualCurrentLiabilities, cached.AnnualCurrentLiabilities)
	carry("AnnualInterestExpense", &fresh.AnnualInterestExpense, cached.AnnualInterestExpense)
	carry("AnnualOperatingCashFlow", &fresh.AnnualOperatingCashFlow, cached.AnnualOperatingCashFlow)
	carry("AnnualFreeCashFlow", &fresh.AnnualFreeCashFlow, cached.AnnualFreeCashFlow)

	return carried
}

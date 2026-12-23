package yfinance

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/raghavkgarg/mycase/pkg/marketdata"
)

// FetchCookieAndCrumb requests fc.yahoo.com for cookie and query2 getcrumb for crumb
func FetchCookieAndCrumb(ctx context.Context, client *http.Client) (string, error) {
	req1, err := http.NewRequestWithContext(ctx, "GET", "https://fc.yahoo.com", nil)
	if err != nil {
		return "", err
	}
	req1.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/115.0.0.0 Safari/537.36")

	resp1, err := executeYFinanceRequest(client, req1)
	if err != nil {
		return "", err
	}
	resp1.Body.Close()

	req2, err := http.NewRequestWithContext(ctx, "GET", "https://query2.finance.yahoo.com/v1/test/getcrumb", nil)
	if err != nil {
		return "", err
	}
	req2.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/115.0.0.0 Safari/537.36")

	resp2, err := executeYFinanceRequest(client, req2)
	if err != nil {
		return "", err
	}
	defer resp2.Body.Close()

	if resp2.StatusCode != http.StatusOK {
		return "", fmt.Errorf("failed to get crumb, status: %d", resp2.StatusCode)
	}

	crumbBytes, err := io.ReadAll(resp2.Body)
	if err != nil {
		return "", err
	}
	return string(crumbBytes), nil
}

// FetchFundamentals fetches fundamental metrics for a list of tickers in parallel
func FetchFundamentals(ctx context.Context, tickers []string) (map[string]Fundamentals, error) {
	fundamentals := make(map[string]Fundamentals)
	if len(tickers) == 0 {
		return fundamentals, nil
	}

	var uncachedTickers []string
	duckDBCacheCount := 0
	var lastCacheDate time.Time

	for _, t := range tickers {
		// 1. DuckDB persistent cache
		if f, fetchedAt, ok := checkFundamentalsCache(ctx, t); ok {
			fundamentals[t] = *f
			duckDBCacheCount++
			if fetchedAt.After(lastCacheDate) {
				lastCacheDate = fetchedAt
			}
			continue
		}
		// 2. File cache (same-day)
		var cached Fundamentals
		if loadFromCache("fundamentals", t, &cached) {
			fundamentals[t] = cached
		} else {
			uncachedTickers = append(uncachedTickers, t)
		}
	}

	cacheDateStr := lastCacheDate.Format("2006-01-02")
	if lastCacheDate.IsZero() {
		cacheDateStr = time.Now().Format("2006-01-02")
	}

	if duckDBCacheCount > 0 {
		if len(uncachedTickers) == 0 {
			slog.InfoContext(ctx, "fundamentals.cache_hit", "source", "duckdb", "count", duckDBCacheCount, "as_of", cacheDateStr)
			return fundamentals, nil
		}
		slog.InfoContext(ctx, "fundamentals.cache_partial", "source", "duckdb", "cached", duckDBCacheCount, "as_of", cacheDateStr, "fetch_remaining", len(uncachedTickers))
	} else {
		slog.InfoContext(ctx, "fundamentals.fetch_start", "source", "yahoo", "count", len(uncachedTickers))
	}

	if len(uncachedTickers) == 0 {
		return fundamentals, nil
	}

	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create cookie jar: %w", err)
	}

	client := newYFinanceHTTPClient(8*time.Second, jar)

	// Fetch Cookie and Crumb once to reuse
	crumb, err := FetchCookieAndCrumb(ctx, client)
	if err != nil {
		return nil, fmt.Errorf("failed to retrieve cookie and crumb: %w", err)
	}

	type fetchJob struct {
		ticker string
	}
	type fetchResult struct {
		err    error
		ticker string
		fund   Fundamentals
	}

	jobs := make(chan fetchJob, len(uncachedTickers))
	results := make(chan fetchResult, len(uncachedTickers))
	var wg sync.WaitGroup

	// Spawning 15 concurrent workers
	workerCount := min(len(uncachedTickers), 15)

	for range workerCount {
		wg.Go(func() {
			for job := range jobs {
				ySym := MapTickerToYahoo(job.ticker)
				url := fmt.Sprintf("https://query2.finance.yahoo.com/v10/finance/quoteSummary/%s?modules=financialData,defaultKeyStatistics,summaryDetail,assetProfile,earnings,calendarEvents&crumb=%s", ySym, crumb)

				req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
				if err != nil {
					results <- fetchResult{ticker: job.ticker, err: err}
					continue
				}
				req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/115.0.0.0 Safari/537.36")

				resp, err := executeYFinanceRequest(client, req)
				if err != nil {
					results <- fetchResult{ticker: job.ticker, err: err}
					continue
				}

				if resp.StatusCode != http.StatusOK {
					resp.Body.Close()
					results <- fetchResult{ticker: job.ticker, err: fmt.Errorf("HTTP status %d", resp.StatusCode)}
					continue
				}

				var qRes QuoteSummaryResponse
				decodeErr := json.NewDecoder(resp.Body).Decode(&qRes)
				resp.Body.Close()
				if decodeErr != nil {
					results <- fetchResult{ticker: job.ticker, err: decodeErr}
					continue
				}

				if len(qRes.QuoteSummary.Result) == 0 {
					results <- fetchResult{ticker: job.ticker, err: fmt.Errorf("no results in quoteSummary")}
					continue
				}

				res := qRes.QuoteSummary.Result[0]
				fd := res.FinancialData
				ds := res.DefaultKeyStatistics
				sd := res.SummaryDetail

				// Forward PE fallback logic
				forwardPE := sd.ForwardPE.Raw
				if forwardPE == 0 {
					forwardPE = ds.ForwardPE.Raw
				}
				// If Forward PE is negative (unprofitable), penalize it with a high value
				if forwardPE < 0 {
					forwardPE = 999.0
				}

				// PEG Ratio logic: negative PEG is unprofitable / risky, penalize it
				pegRatio := ds.PegRatio.Raw
				if pegRatio < 0 {
					pegRatio = 99.0
				}

				// Price to Book ratio logic: negative P/B means negative equity, penalize it
				pbRatio := ds.PriceToBook.Raw
				if pbRatio < 0 {
					pbRatio = 99.0
				}

				// Net Debt / EBITDA calculation
				netDebt := fd.TotalDebt.Raw - fd.TotalCash.Raw
				netDebtEbitda := 0.0
				if fd.Ebitda.Raw > 0 {
					netDebtEbitda = netDebt / fd.Ebitda.Raw
				} else {
					// Negative/Zero EBITDA is high risk, penalize it
					netDebtEbitda = 99.0
				}

				// Map yearly earnings chart
				var earningsHistory []AnnualFinancial
				for _, yf := range res.Earnings.FinancialsChart.Yearly {
					earningsHistory = append(earningsHistory, AnnualFinancial{
						Year:     yf.Date,
						Revenue:  yf.Revenue.Raw,
						Earnings: yf.Earnings.Raw,
					})
				}

				// Fetch timeseries fundamentals
				typesStr := "annualTotalRevenue,annualNetPPE,annualAccountsReceivable,annualCapitalExpenditure,annualOperatingIncome,annualTotalAssets,annualCurrentLiabilities,annualInterestExpense,annualGrossProfit,annualOperatingCashFlow,annualFreeCashFlow"
				tsURL := fmt.Sprintf("https://query2.finance.yahoo.com/ws/fundamentals-timeseries/v1/finance/timeseries/%s?symbol=%s&type=%s&period1=0&period2=%d&crumb=%s", ySym, ySym, typesStr, time.Now().Unix(), crumb)

				var annualRevenue []AnnualMetric
				var annualGrossProfit []AnnualMetric
				var annualNetPPE []AnnualMetric
				var annualAccountsReceivable []AnnualMetric
				var annualCapEx []AnnualMetric
				var annualOperatingIncome []AnnualMetric
				var annualTotalAssets []AnnualMetric
				var annualCurrentLiabilities []AnnualMetric
				var annualInterestExpense []AnnualMetric
				var annualOperatingCashFlow []AnnualMetric
				var annualFreeCashFlow []AnnualMetric

				tsReq, tsErr := http.NewRequestWithContext(ctx, "GET", tsURL, nil)
				if tsErr == nil {
					tsReq.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/115.0.0.0 Safari/537.36")
					var tsResp *http.Response
					var tsRespErr error
					if r, ok := replayYFinance(tsReq); ok {
						// Offline replay: skip the rate limiter and network.
						tsResp = r
					} else {
						// This call bypasses executeYFinanceRequest, so gate it on
						// the rate limiter directly to keep aggregate Yahoo pacing
						// correct.
						if tsRespErr = waitRate(ctx); tsRespErr == nil {
							tsResp, tsRespErr = client.Do(tsReq)
							tsResp = captureYFinance(tsResp)
						}
					}
					if tsRespErr == nil {
						if tsResp.StatusCode == http.StatusOK {
							var tsRes TimeseriesResponse
							if json.NewDecoder(tsResp.Body).Decode(&tsRes) == nil {
								for _, item := range tsRes.Timeseries.Result {
									if len(item.Meta.Type) > 0 {
										tType := item.Meta.Type[0]
										switch tType {
										case "annualTotalRevenue":
											for _, r := range item.AnnualTotalRevenue {
												if r.AsOfDate != "" {
													annualRevenue = append(annualRevenue, AnnualMetric{
														Date:  r.AsOfDate,
														Value: r.ReportedValue.Raw,
													})
												}
											}
										case "annualGrossProfit":
											for _, r := range item.AnnualGrossProfit {
												if r.AsOfDate != "" {
													annualGrossProfit = append(annualGrossProfit, AnnualMetric{
														Date:  r.AsOfDate,
														Value: r.ReportedValue.Raw,
													})
												}
											}
										case "annualNetPPE":
											for _, r := range item.AnnualNetPPE {
												if r.AsOfDate != "" {
													annualNetPPE = append(annualNetPPE, AnnualMetric{
														Date:  r.AsOfDate,
														Value: r.ReportedValue.Raw,
													})
												}
											}
										case "annualAccountsReceivable":
											for _, r := range item.AnnualAccountsReceivable {
												if r.AsOfDate != "" {
													annualAccountsReceivable = append(annualAccountsReceivable, AnnualMetric{
														Date:  r.AsOfDate,
														Value: r.ReportedValue.Raw,
													})
												}
											}
										case "annualCapitalExpenditure":
											for _, r := range item.AnnualCapitalExpenditure {
												if r.AsOfDate != "" {
													annualCapEx = append(annualCapEx, AnnualMetric{
														Date:  r.AsOfDate,
														Value: r.ReportedValue.Raw,
													})
												}
											}
										case "annualOperatingIncome":
											for _, r := range item.AnnualOperatingIncome {
												if r.AsOfDate != "" {
													annualOperatingIncome = append(annualOperatingIncome, AnnualMetric{
														Date:  r.AsOfDate,
														Value: r.ReportedValue.Raw,
													})
												}
											}
										case "annualTotalAssets":
											for _, r := range item.AnnualTotalAssets {
												if r.AsOfDate != "" {
													annualTotalAssets = append(annualTotalAssets, AnnualMetric{
														Date:  r.AsOfDate,
														Value: r.ReportedValue.Raw,
													})
												}
											}
										case "annualCurrentLiabilities":
											for _, r := range item.AnnualCurrentLiabilities {
												if r.AsOfDate != "" {
													annualCurrentLiabilities = append(annualCurrentLiabilities, AnnualMetric{
														Date:  r.AsOfDate,
														Value: r.ReportedValue.Raw,
													})
												}
											}
										case "annualInterestExpense":
											for _, r := range item.AnnualInterestExpense {
												if r.AsOfDate != "" {
													annualInterestExpense = append(annualInterestExpense, AnnualMetric{
														Date:  r.AsOfDate,
														Value: r.ReportedValue.Raw,
													})
												}
											}
										case "annualOperatingCashFlow":
											for _, r := range item.AnnualOperatingCashFlow {
												if r.AsOfDate != "" {
													annualOperatingCashFlow = append(annualOperatingCashFlow, AnnualMetric{
														Date:  r.AsOfDate,
														Value: r.ReportedValue.Raw,
													})
												}
											}
										case "annualFreeCashFlow":
											for _, r := range item.AnnualFreeCashFlow {
												if r.AsOfDate != "" {
													annualFreeCashFlow = append(annualFreeCashFlow, AnnualMetric{
														Date:  r.AsOfDate,
														Value: r.ReportedValue.Raw,
													})
												}
											}
										}
									}
								}
							}
						}
						tsResp.Body.Close()
					}
				}

				var allDates []time.Time
				for _, q := range res.Earnings.EarningsChart.Quarterly {
					if q.ReportedDate.Fmt != "" {
						if tVal, err := time.Parse("2006-01-02", q.ReportedDate.Fmt); err == nil {
							allDates = append(allDates, tVal)
						}
					} else if q.ReportedDate.Raw > 0 {
						allDates = append(allDates, time.Unix(q.ReportedDate.Raw, 0).UTC())
					}
				}
				for _, ed := range res.CalendarEvents.Earnings.EarningsDate {
					if ed.Fmt != "" {
						if tVal, err := time.Parse("2006-01-02", ed.Fmt); err == nil {
							allDates = append(allDates, tVal)
						}
					} else if ed.Raw > 0 {
						allDates = append(allDates, time.Unix(ed.Raw, 0).UTC())
					}
				}

				// Enrich dates & delivery % for Indian stocks
				dlyPct := 0.0
				dlyDate := ""
				dlyQty := 0.0
				var dlyHistory []marketdata.DeliveryRecord
				if strings.HasPrefix(job.ticker, "NSE:") || strings.HasPrefix(job.ticker, "BSE:") || strings.HasSuffix(job.ticker, ".NS") || strings.HasSuffix(job.ticker, ".BO") {
					if sDates, err := FetchScreenerEarningsDates(ctx, job.ticker); err == nil && len(sDates) > 0 {
						allDates = append(allDates, sDates...)
					}
					if delSeries, err := FetchNselibDeliveryDataSeries(ctx, []string{job.ticker}); err == nil {
						cleanSym := strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(job.ticker, "NSE:"), "BSE:"), ".NS")
						var series []NSEDeliveryRecord
						if s, ok := delSeries[job.ticker]; ok {
							series = s
						} else if s, ok := delSeries[cleanSym]; ok {
							series = s
						}
						if len(series) > 0 {
							dlyHistory = series
							dlyPct = series[0].DeliveryPct
							dlyDate = series[0].Date
							dlyQty = series[0].DeliverableQty
						}
					}
				}

				resPrevComing := FormatPrevComingResultDates(allDates)

				ocf := fd.OperatingCashflow.Raw
				if ocf == 0 && len(annualOperatingCashFlow) > 0 {
					ocf = annualOperatingCashFlow[len(annualOperatingCashFlow)-1].Value
				}
				fcf := fd.FreeCashflow.Raw
				if fcf == 0 && len(annualFreeCashFlow) > 0 {
					fcf = annualFreeCashFlow[len(annualFreeCashFlow)-1].Value
				}

				fund := Fundamentals{
					PEGRatio:                 pegRatio,
					ROE:                      fd.ReturnOnEquity.Raw,
					ForwardPE:                forwardPE,
					OperatingMargins:         fd.OperatingMargins.Raw,
					PBRatio:                  pbRatio,
					NetDebtEBITDA:            netDebtEbitda,
					MarketCap:                sd.MarketCap.Raw,
					InsidersPercent:          ds.HeldPercentInsiders.Raw,
					HeldPercentInstitutions:  ds.HeldPercentInstitutions.Raw,
					TTMRevenue:               fd.TotalRevenue.Raw,
					OperatingCashflow:        ocf,
					FreeCashflow:             fcf,
					AverageVolume:            sd.AverageVolume.Raw,
					RegularPrice:             func() float64 {
						if sd.RegularMarketPrice.Raw > 0 {
							return sd.RegularMarketPrice.Raw
						}
						return fd.CurrentPrice.Raw
					}(),
					NetIncome:                ds.NetIncomeToCommon.Raw,
					Sector:                   res.AssetProfile.Sector,
					EarningsHistory:          earningsHistory,
					AnnualRevenue:            annualRevenue,
					AnnualGrossProfit:        annualGrossProfit,
					AnnualNetPPE:             annualNetPPE,
					AnnualAccountsReceivable: annualAccountsReceivable,
					AnnualCapEx:              annualCapEx,
					DebtToEquity:             fd.DebtToEquity.Raw,
					TotalDebt:                fd.TotalDebt.Raw,
					AnnualOperatingIncome:    annualOperatingIncome,
					AnnualTotalAssets:        annualTotalAssets,
					AnnualCurrentLiabilities: annualCurrentLiabilities,
					AnnualInterestExpense:    annualInterestExpense,
					AnnualOperatingCashFlow:  annualOperatingCashFlow,
					AnnualFreeCashFlow:       annualFreeCashFlow,
					ResultPrevComing:         resPrevComing,
					DeliveryPct:              dlyPct,
					DeliveryDate:             dlyDate,
					DeliverableQty:           dlyQty,
					DeliveryHistory:          dlyHistory,
					Source:                   sourceYahoo,
				}

				results <- fetchResult{ticker: job.ticker, fund: fund}
			}
		})
	}

	for _, t := range uncachedTickers {
		jobs <- fetchJob{ticker: t}
	}
	close(jobs)

	wg.Wait()
	close(results)

	for res := range results {
		if res.err == nil {
			fund := res.fund
			if prior := loadCachedFundamentalsAnyAge(ctx, res.ticker); prior != nil {
				if carried := mergeAnnualSeriesCarryForward(&fund, prior); len(carried) > 0 {
					fund.CarriedForwardSeries = carried
					slog.WarnContext(ctx, "fundamentals.series_carried_forward", "ticker", res.ticker, "series", carried)
				}
			}
			if len(fund.AnnualRevenue) < 2 && len(fund.EarningsHistory) >= 2 {
				if backfilled := backfillAnnualRevenueFromEarnings(
					res.ticker,
					fund.EarningsHistory,
					fund.AnnualAccountsReceivable,
					fund.AnnualOperatingIncome,
					fund.AnnualTotalAssets,
				); len(backfilled) >= 2 {
					fund.AnnualRevenue = backfilled
				}
			}
			fundamentals[res.ticker] = fund
			storeFundamentalsCache(ctx, res.ticker, &fund)
			saveToCache("fundamentals", res.ticker, fund)
		} else {
			// Skip this ticker but don't fail the whole execution (API discipline: fail gracefully).
			if IsStructuralREITExemption(res.ticker) {
				slog.DebugContext(ctx, "fundamentals.ticker_skipped_exempt", "ticker", res.ticker, "err", res.err)
			} else {
				slog.WarnContext(ctx, "fundamentals.ticker_skipped", "ticker", res.ticker, "err", res.err)
			}
		}
	}

	// Backfill provenance for any record whose Source is unset — the file cache
	// and pre-provenance DuckDB blobs predate the Source field. This is the Yahoo
	// producer, so an unset Source here is "yahoo".
	for t, f := range fundamentals {
		if f.Source == "" {
			f.Source = sourceYahoo
			fundamentals[t] = f
		}
	}

	return fundamentals, nil
}

// structuralREITExemptions lists NSE REITs/InvITs whose Yahoo Finance / NSE equity
// endpoints structurally 404 or omit standard equity delivery reports.
var structuralREITExemptions = map[string]bool{
	"NSE:BAGMANE": true,
	"NSE:BIRET":   true,
	"NSE:EMBASSY": true,
}

// IsStructuralREITExemption reports whether ticker is a known non-equity REIT/InvIT exemption.
func IsStructuralREITExemption(ticker string) bool {
	return structuralREITExemptions[ticker]
}

// FormatPrevComingResultDates parses raw timestamps/date strings and formats as "DD-MM-YY -> DD-MM-YY"
func FormatPrevComingResultDates(allDates []time.Time) string {
	if len(allDates) == 0 {
		return "N/A -> N/A"
	}
	dateMap := make(map[string]time.Time)
	for _, d := range allDates {
		dateMap[d.Format("2006-01-02")] = d
	}
	var sortedDates []time.Time
	for _, d := range dateMap {
		sortedDates = append(sortedDates, d)
	}
	sort.Slice(sortedDates, func(i, j int) bool {
		return sortedDates[i].Before(sortedDates[j])
	})

	ist := time.FixedZone("IST", 5*3600+30*60)
	todayIST := time.Now().In(ist).Truncate(24 * time.Hour)

	var prevDate, comingDate time.Time
	foundPrev, foundComing := false, false

	for _, d := range sortedDates {
		dIST := d.In(ist).Truncate(24 * time.Hour)
		if dIST.Before(todayIST) {
			prevDate = d
			foundPrev = true
		} else if !foundComing {
			comingDate = d
			foundComing = true
		}
	}

	prevStr := "N/A"
	if foundPrev {
		// Only display previous result date if within 180 days (~2 quarters). Older dates are ancient stale metadata.
		if todayIST.Sub(prevDate.In(ist).Truncate(24*time.Hour)) <= 180*24*time.Hour {
			prevStr = prevDate.Format("02-01-06")
		}
	}
	comingStr := "N/A"
	if foundComing {
		// Only display upcoming result date if within 180 days
		if comingDate.In(ist).Truncate(24*time.Hour).Sub(todayIST) <= 180*24*time.Hour {
			comingStr = comingDate.Format("02-01-06")
		}
	}

	return fmt.Sprintf("%s -> %s", prevStr, comingStr)
}

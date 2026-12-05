package yfinance

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/raghavkgarg/mycase/pkg/marketdata"
)

func getCachePath(prefix, key string) string {
	today := marketdata.EODSettlementDate(time.Now()).Format("2006-01-02")
	cleanKey := strings.NewReplacer("^", "_", ":", "_", "/", "_").Replace(key)
	return filepath.Join("data", "cache", "prices", fmt.Sprintf("%s_%s_%s.json", prefix, cleanKey, today))
}

func getLegacyCachePath(prefix, key string) string {
	today := marketdata.EODSettlementDate(time.Now()).Format("2006-01-02")
	cleanKey := strings.NewReplacer("^", "_", ":", "_", "/", "_").Replace(key)
	return filepath.Join("data", ".cache", fmt.Sprintf("%s_%s_%s.json", prefix, cleanKey, today))
}

func loadFromCache(prefix, key string, target any) bool {
	path := getCachePath(prefix, key)
	info, err := os.Stat(path)
	if err != nil {
		path = getLegacyCachePath(prefix, key)
		info, err = os.Stat(path)
		if err != nil {
			return false
		}
	}
	if !marketdata.IsFreshEOD(info.ModTime(), time.Now()) {
		return false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	return json.Unmarshal(data, target) == nil
}

func saveToCache(prefix, key string, source any) {
	path := getCachePath(prefix, key)
	_ = os.MkdirAll(filepath.Dir(path), 0755)
	data, err := json.Marshal(source)
	if err == nil {
		_ = os.WriteFile(path, data, 0644)
	}
}

// MapTickerToYahoo converts an exchange-specific ticker like "BSE:LT", "NSE:RELIANCE", or "US:AAPL" to a Yahoo symbol.
func MapTickerToYahoo(ticker string) string {
	ticker = strings.ReplaceAll(ticker, "::", ":")
	if strings.HasPrefix(ticker, "^") {
		return ticker
	}
	parts := strings.Split(ticker, ":")
	if len(parts) == 2 {
		exchange := strings.ToUpper(strings.TrimSpace(parts[0]))
		symbol := strings.TrimSpace(parts[1])
		if exchange == "BSE" {
			return symbol + ".BO"
		}
		if exchange == "NSE" {
			return symbol + ".NS"
		}
		if exchange == "NASDAQ" || exchange == "NYSE" || exchange == "US" {
			return strings.ReplaceAll(symbol, ".", "-")
		}
	}
	// Default fallback
	return strings.TrimSpace(ticker) + ".NS"
}

// GetBenchmarkSymbol determines the benchmark symbol for a list of tickers (e.g. ^GSPC for US stocks, ^NSEI for Indian stocks).
func GetBenchmarkSymbol(tickers []string) string {
	for _, t := range tickers {
		if strings.HasPrefix(t, "US:") || strings.HasPrefix(t, "NASDAQ:") || strings.HasPrefix(t, "NYSE:") {
			return "^GSPC"
		}
	}
	return "^NSEI"
}

// FetchQuotes fetches the latest LTP for the tickers natively in Go.
func FetchQuotes(ctx context.Context, tickers []string) (map[string]float64, error) {
	if len(tickers) == 0 {
		return make(map[string]float64), nil
	}

	prices := make(map[string]float64)
	var mu sync.Mutex
	var wg sync.WaitGroup
	errChan := make(chan error, len(tickers))

	client := newYFinanceHTTPClient(8*time.Second, nil)

	type quoteJob struct {
		ticker string
	}
	jobs := make(chan quoteJob, len(tickers))

	workerCount := max(min(len(tickers), 10), 1)

	fetchSingleQuote := func(ticker string) (float64, error) {
		ySym := MapTickerToYahoo(ticker)
		endpoints := []string{
			fmt.Sprintf("https://query1.finance.yahoo.com/v8/finance/chart/%s?range=1d&interval=1d", ySym),
			fmt.Sprintf("https://query2.finance.yahoo.com/v8/finance/chart/%s?range=1d&interval=1d", ySym),
		}

		var lastErr error
		for _, url := range endpoints {
			req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
			if err != nil {
				lastErr = fmt.Errorf("failed to create request for %s: %w", ticker, err)
				continue
			}

			req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/115.0.0.0 Safari/537.36")
			req.Header.Set("Accept", "application/json")

			resp, err := executeYFinanceRequest(client, req)
			if err != nil {
				lastErr = fmt.Errorf("network error for %s: %w", ticker, err)
				continue
			}

			if resp.StatusCode != http.StatusOK {
				resp.Body.Close()
				lastErr = fmt.Errorf("http status %d for %s", resp.StatusCode, ticker)
				continue
			}

			var chartRes ChartResponse
			decodeErr := json.NewDecoder(resp.Body).Decode(&chartRes)
			resp.Body.Close()
			if decodeErr != nil {
				lastErr = fmt.Errorf("failed to parse json for %s: %w", ticker, decodeErr)
				continue
			}

			if chartRes.Chart.Error != nil {
				lastErr = fmt.Errorf("yahoo error for %s: %v", ticker, chartRes.Chart.Error)
				continue
			}

			if len(chartRes.Chart.Result) == 0 {
				lastErr = fmt.Errorf("no quote data returned for %s", ticker)
				continue
			}

			price := chartRes.Chart.Result[0].Meta.RegularMarketPrice
			if price <= 0 {
				lastErr = fmt.Errorf("invalid price %f fetched for %s", price, ticker)
				continue
			}

			return price, nil
		}
		return 0, lastErr
	}

	for range workerCount {
		wg.Go(func() {
			for job := range jobs {
				price, err := fetchSingleQuote(job.ticker)
				if err != nil {
					errChan <- err
					continue
				}
				mu.Lock()
				prices[job.ticker] = price
				mu.Unlock()
			}
		})
	}

	for _, t := range tickers {
		jobs <- quoteJob{ticker: t}
	}
	close(jobs)

	wg.Wait()
	close(errChan)

	var errMsgs []string
	for err := range errChan {
		errMsgs = append(errMsgs, err.Error())
	}

	if len(prices) == 0 && len(errMsgs) > 0 {
		return nil, fmt.Errorf("%s", strings.Join(errMsgs, "; "))
	}

	if len(errMsgs) > 0 {
		slog.WarnContext(ctx, "quotes.partial_failure", "source", "yfinance", "failed", len(errMsgs), "detail", strings.Join(errMsgs, "; "))
	}

	return prices, nil
}

// FetchHistoricalPrices fetches daily close prices for a single ticker over a range (e.g. "3mo")
func FetchHistoricalPrices(ctx context.Context, ticker string, rangeStr string) ([]float64, error) {
	data, err := FetchHistoricalDataWithTimestamps(ctx, ticker, rangeStr)
	if err != nil {
		return nil, err
	}
	return data.Closes, nil
}

// FetchHistoricalDataWithTimestamps fetches daily close prices and timestamps for a ticker over a range
func FetchHistoricalDataWithTimestamps(ctx context.Context, ticker string, rangeStr string) (*HistoricalData, error) {
	// 1. DuckDB persistent cache (cross-day)
	if hist, ok := checkPriceCache(ctx, ticker, rangeStr); ok {
		return hist, nil
	}
	// 2. File cache (same-day, no DB required)
	var cached HistoricalData
	cacheKey := fmt.Sprintf("%s_%s", ticker, rangeStr)
	if loadFromCache("prices", cacheKey, &cached) {
		return &cached, nil
	}

	ySym := MapTickerToYahoo(ticker)
	url := fmt.Sprintf("https://query1.finance.yahoo.com/v8/finance/chart/%s?range=%s&interval=1d", ySym, rangeStr)

	client := newYFinanceHTTPClient(8*time.Second, nil)
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/115.0.0.0 Safari/537.36")
	req.Header.Set("Accept", "application/json")

	resp, err := executeYFinanceRequest(client, req)
	if err != nil {
		// Fallback to query2 if query1 failed
		url2 := fmt.Sprintf("https://query2.finance.yahoo.com/v8/finance/chart/%s?range=%s&interval=1d", ySym, rangeStr)
		if req2, err2 := http.NewRequestWithContext(ctx, "GET", url2, nil); err2 == nil {
			req2.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/115.0.0.0 Safari/537.36")
			req2.Header.Set("Accept", "application/json")
			if resp2, err2 := executeYFinanceRequest(client, req2); err2 == nil {
				resp = resp2
				err = nil
			}
		}
	}
	if err != nil {
		return nil, fmt.Errorf("network error: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("http status %d", resp.StatusCode)
	}

	var histRes HistoricalChartResponse
	if err := json.NewDecoder(resp.Body).Decode(&histRes); err != nil {
		return nil, fmt.Errorf("failed to parse json: %w", err)
	}

	if histRes.Chart.Error != nil {
		return nil, fmt.Errorf("yahoo error: %v", histRes.Chart.Error)
	}

	if len(histRes.Chart.Result) == 0 {
		return nil, fmt.Errorf("no chart results returned")
	}

	result := histRes.Chart.Result[0]
	if len(result.Indicators.Quote) == 0 {
		return nil, fmt.Errorf("no quote indicators returned")
	}

	rawClose := result.Indicators.Quote[0].Close
	rawVolume := result.Indicators.Quote[0].Volume
	rawOpen := result.Indicators.Quote[0].Open

	var validClose []float64
	var validOpen []float64
	var validVolume []float64
	var validTimestamps []int64
	var delivMap map[string]BhavcopyBar
	delivLoaded := false

	for i, p := range rawClose {
		if i >= len(result.Timestamp) {
			continue
		}
		if p > 0 {
			validClose = append(validClose, p)
			validTimestamps = append(validTimestamps, result.Timestamp[i])

			oVal := 0.0
			if i < len(rawOpen) {
				oVal = rawOpen[i]
			}
			validOpen = append(validOpen, oVal)

			vVal := 0.0
			if i < len(rawVolume) {
				vVal = rawVolume[i]
			}
			validVolume = append(validVolume, vVal)
			continue
		}

		// Yahoo Finance occasionally returns null/0 close for recent settled NSE bars.
		// Backfill from local NSE delivery/bhavcopy cache when available for that exact date.
		if !strings.HasPrefix(ticker, "^") && (strings.HasPrefix(ticker, "NSE:") || strings.HasSuffix(ticker, ".NS")) {
			if !delivLoaded {
				delivLoaded = true
				delivMap = LoadCachedDeliveryByDate(ticker)
			}
			barDate := time.Unix(result.Timestamp[i], 0).UTC().Format("2006-01-02")
			if rec, ok := delivMap[barDate]; ok && rec.ClosePrice > 0 {
				validClose = append(validClose, rec.ClosePrice)
				validTimestamps = append(validTimestamps, result.Timestamp[i])
				validOpen = append(validOpen, rec.OpenPrice)
				validVolume = append(validVolume, rec.TotalTradedQty)
			}
		}
	}

	if len(validClose) == 0 {
		return nil, fmt.Errorf("no valid historical closing prices found for %s", ticker)
	}

	res := &HistoricalData{
		Timestamps: validTimestamps,
		Closes:     validClose,
		Opens:      validOpen,
		Volumes:    validVolume,
	}
	res.CleanIntradayNoise()
	SanitizePhantomHolidayBars(ticker, res)

	storePriceCache(ctx, ticker, rangeStr, res)
	saveToCache("prices", cacheKey, res)

	return res, nil
}

// BhavcopyBar holds the OHLCV subset from data/cache/delivery/<SYM>.json.
type BhavcopyBar struct {
	Date           string  `json:"date"`
	ClosePrice     float64 `json:"close_price"`
	OpenPrice      float64 `json:"open_price"`
	TotalTradedQty float64 `json:"total_traded_qty"`
}

// LoadCachedDeliveryByDate loads locally cached NSE delivery/bhavcopy records
// (data/cache/delivery/<SYM>.json) keyed by YYYY-MM-DD date.
func LoadCachedDeliveryByDate(ticker string) map[string]BhavcopyBar {
	cleanSym := strings.TrimSpace(ticker)
	cleanSym = strings.TrimPrefix(cleanSym, "NSE:")
	cleanSym = strings.TrimPrefix(cleanSym, "BSE:")
	cleanSym = strings.TrimSuffix(cleanSym, ".NS")
	cleanSym = strings.TrimSuffix(cleanSym, ".BO")
	if cleanSym == "" || strings.HasPrefix(cleanSym, "^") {
		return nil
	}
	candidates := []string{
		filepath.Join("data", "cache", "delivery", cleanSym+".json"),
		filepath.Join("..", "..", "data", "cache", "delivery", cleanSym+".json"),
	}
	for _, p := range candidates {
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var recs []BhavcopyBar
		if err := json.Unmarshal(data, &recs); err != nil {
			continue
		}
		out := make(map[string]BhavcopyBar, len(recs))
		for _, r := range recs {
			if r.Date != "" {
				out[r.Date] = r
			}
		}
		return out
	}
	return nil
}

// SanitizePhantomHolidayBars strips non-index zero-volume placeholder bars whose
// close jumps >40% from the prior settled bar (e.g. unadjusted holiday prints on split tickers).
func SanitizePhantomHolidayBars(ticker string, h *HistoricalData) {
	if h == nil || len(h.Closes) < 2 || strings.HasPrefix(ticker, "^") {
		return
	}
	hasVol := len(h.Volumes) == len(h.Closes)
	if !hasVol {
		return
	}
	hasOpen := len(h.Opens) == len(h.Closes)
	hasTS := len(h.Timestamps) == len(h.Closes)

	n := len(h.Closes)
	keepTS := make([]int64, 0, n)
	keepCloses := make([]float64, 0, n)
	keepOpens := make([]float64, 0, n)
	keepVols := make([]float64, 0, n)

	for i := range n {
		cl := h.Closes[i]
		vol := h.Volumes[i]
		if len(keepCloses) > 0 && vol == 0 {
			prevClose := keepCloses[len(keepCloses)-1]
			if prevClose > 0 && math.Abs((cl-prevClose)/prevClose) > 0.40 {
				slog.Warn("prices.dropped_phantom_holiday_bar", "ticker", ticker, "close", cl, "prev_close", prevClose)
				continue
			}
		}
		keepCloses = append(keepCloses, cl)
		keepVols = append(keepVols, vol)
		if hasOpen {
			keepOpens = append(keepOpens, h.Opens[i])
		}
		if hasTS {
			keepTS = append(keepTS, h.Timestamps[i])
		}
	}

	h.Closes = keepCloses
	h.Volumes = keepVols
	if hasOpen {
		h.Opens = keepOpens
	}
	if hasTS {
		h.Timestamps = keepTS
	}
}

// FetchHistoricalByDateRange fetches daily close prices for a ticker between two dates.
// Uses period1/period2 Yahoo API params instead of a range string.
// Results are cached in DuckDB; historical ranges (to before today) never expire.
func FetchHistoricalByDateRange(ctx context.Context, ticker string, from, to time.Time) (*HistoricalData, error) {
	if hist, ok := checkDateRangeCache(ctx, ticker, from, to); ok {
		return hist, nil
	}

	ySym := MapTickerToYahoo(ticker)
	url := fmt.Sprintf(
		"https://query1.finance.yahoo.com/v8/finance/chart/%s?period1=%d&period2=%d&interval=1d",
		ySym, from.Unix(), to.Unix(),
	)

	client := newYFinanceHTTPClient(15*time.Second, nil)
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/115.0.0.0 Safari/537.36")
	req.Header.Set("Accept", "application/json")

	resp, err := executeYFinanceRequest(client, req)
	if err != nil {
		url2 := fmt.Sprintf(
			"https://query2.finance.yahoo.com/v8/finance/chart/%s?period1=%d&period2=%d&interval=1d",
			ySym, from.Unix(), to.Unix(),
		)
		if req2, err2 := http.NewRequestWithContext(ctx, "GET", url2, nil); err2 == nil {
			req2.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/115.0.0.0 Safari/537.36")
			req2.Header.Set("Accept", "application/json")
			if resp2, err2 := executeYFinanceRequest(client, req2); err2 == nil {
				resp = resp2
				err = nil
			}
		}
	}
	if err != nil {
		return nil, fmt.Errorf("network error: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("http status %d for %s", resp.StatusCode, ticker)
	}

	var histRes HistoricalChartResponse
	if err := json.NewDecoder(resp.Body).Decode(&histRes); err != nil {
		return nil, fmt.Errorf("failed to parse json: %w", err)
	}
	if histRes.Chart.Error != nil {
		return nil, fmt.Errorf("yahoo error: %v", histRes.Chart.Error)
	}
	if len(histRes.Chart.Result) == 0 {
		return nil, fmt.Errorf("no chart results for %s", ticker)
	}

	result := histRes.Chart.Result[0]
	if len(result.Indicators.Quote) == 0 {
		return nil, fmt.Errorf("no quote indicators for %s", ticker)
	}

	rawClose := result.Indicators.Quote[0].Close
	rawVolume := result.Indicators.Quote[0].Volume
	rawOpen := result.Indicators.Quote[0].Open

	var validClose, validOpen, validVolume []float64
	var validTimestamps []int64

	for i, p := range rawClose {
		if p > 0 && i < len(result.Timestamp) {
			validClose = append(validClose, p)
			validTimestamps = append(validTimestamps, result.Timestamp[i])
			oVal := 0.0
			if i < len(rawOpen) {
				oVal = rawOpen[i]
			}
			validOpen = append(validOpen, oVal)
			vVal := 0.0
			if i < len(rawVolume) {
				vVal = rawVolume[i]
			}
			validVolume = append(validVolume, vVal)
		}
	}

	if len(validClose) == 0 {
		return nil, fmt.Errorf("no valid closing prices for %s in range", ticker)
	}

	res := &HistoricalData{
		Timestamps: validTimestamps,
		Closes:     validClose,
		Opens:      validOpen,
		Volumes:    validVolume,
	}
	SanitizePhantomHolidayBars(ticker, res)

	storeDateRangeCache(ctx, ticker, from, to, res)
	return res, nil
}

// FetchIntradayData fetches intraday price data for a ticker for the specified range (e.g. 1d, 5d, 7d) with 1m interval
func FetchIntradayData(ctx context.Context, ticker string, rangeStr string) (*IntradayData, error) {
	ySym := MapTickerToYahoo(ticker)
	url := fmt.Sprintf("https://query1.finance.yahoo.com/v8/finance/chart/%s?range=%s&interval=1m", ySym, rangeStr)

	client := newYFinanceHTTPClient(8*time.Second, nil)
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/115.0.0.0 Safari/537.36")
	req.Header.Set("Accept", "application/json")

	resp, err := executeYFinanceRequest(client, req)
	if err != nil {
		url2 := fmt.Sprintf("https://query2.finance.yahoo.com/v8/finance/chart/%s?range=%s&interval=1m", ySym, rangeStr)
		if req2, err2 := http.NewRequestWithContext(ctx, "GET", url2, nil); err2 == nil {
			req2.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/115.0.0.0 Safari/537.36")
			req2.Header.Set("Accept", "application/json")
			if resp2, err2 := executeYFinanceRequest(client, req2); err2 == nil {
				resp = resp2
				err = nil
			}
		}
	}
	if err != nil {
		return nil, fmt.Errorf("network error: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("http status %d", resp.StatusCode)
	}

	var chartRes IntradayChartResponse
	if err := json.NewDecoder(resp.Body).Decode(&chartRes); err != nil {
		return nil, fmt.Errorf("failed to parse json: %w", err)
	}

	if chartRes.Chart.Error != nil {
		return nil, fmt.Errorf("yahoo error: %v", chartRes.Chart.Error)
	}

	if len(chartRes.Chart.Result) == 0 {
		return nil, fmt.Errorf("no chart results returned")
	}

	res := chartRes.Chart.Result[0]
	if len(res.Indicators.Quote) == 0 {
		return nil, fmt.Errorf("no quote indicators returned")
	}

	quote := res.Indicators.Quote[0]

	var timestamps []int64
	var opens []float64
	var closes []float64

	for i, ts := range res.Timestamp {
		if i >= len(quote.Open) || i >= len(quote.Close) {
			break
		}
		if quote.Open[i] != nil && quote.Close[i] != nil {
			timestamps = append(timestamps, ts)
			opens = append(opens, *quote.Open[i])
			closes = append(closes, *quote.Close[i])
		}
	}

	if len(timestamps) == 0 {
		return nil, fmt.Errorf("no valid intraday prices found for %s", ticker)
	}

	return &IntradayData{
		Timestamps: timestamps,
		Opens:      opens,
		Closes:     closes,
	}, nil
}

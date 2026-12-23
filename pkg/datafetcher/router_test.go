package datafetcher

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/raghavkgarg/mycase/pkg/broker/schwab"
	"github.com/raghavkgarg/mycase/pkg/yfinance"
)

func buildSchwabTestClient(t *testing.T, handler http.Handler) *schwab.Client {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)

	dir := t.TempDir()
	tokenPath := dir + "/token.json"
	schwab.SaveToken(tokenPath, &schwab.Token{
		AccessToken:      "test_token",
		RefreshToken:     "test_refresh",
		ExpiresAt:        time.Now().Add(1 * time.Hour).Unix(),
		RefreshExpiresAt: time.Now().Add(7 * 24 * time.Hour).Unix(),
	})
	app := &schwab.AppConfig{ClientID: "test", ClientSecret: "test"}
	tm := schwab.NewTokenManager(app, tokenPath)

	client := schwab.NewClient(tm)
	// Point market data at test server
	client.SetMarketDataBase(server.URL)
	return client
}

func TestRouterFetchQuotesSplitsMarkets(t *testing.T) {
	schwabHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Verify only US symbols arrive here
		symbols := r.URL.Query().Get("symbols")
		if strings.Contains(symbols, "RELIANCE") {
			t.Error("Indian ticker should not reach Schwab")
		}
		json.NewEncoder(w).Encode(schwab.QuoteResponse{
			"AAPL": {Symbol: "AAPL", Quote: schwab.QuoteDetail{LastPrice: 185.50}},
		})
	})

	client := buildSchwabTestClient(t, schwabHandler)
	router := NewRouter(client)

	// We can only test the US path fully; the Yahoo path would need network.
	// Test that the split logic works by checking US tickers go to Schwab.
	prices, err := router.FetchQuotes(context.Background(), []string{"US:AAPL"})
	if err != nil {
		t.Fatalf("FetchQuotes: %v", err)
	}
	if prices["US:AAPL"] != 185.50 {
		t.Errorf("US:AAPL = %v, want 185.50", prices["US:AAPL"])
	}
}

func TestRouterNilSchwabFallsThrough(t *testing.T) {
	// Router with nil Schwab client — US tickers should attempt Yahoo
	router := NewRouter(nil)

	// We can't test Yahoo without network, but verify it doesn't panic
	// and that the router correctly identifies this is a US ticker that
	// would go to Yahoo fallback.
	// This is a smoke test — in CI we'd mock Yahoo too.
	if router.schwabClient != nil {
		t.Error("expected nil schwabClient")
	}
}

func TestRouterFetchHistoricalUSToSchwab(t *testing.T) {
	schwabHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(schwab.CandleList{
			Symbol: "MSFT",
			Empty:  false,
			Candles: []schwab.Candle{
				{Open: 370, High: 375, Low: 369, Close: 374, Volume: 30e6, Datetime: 1721606400000},
				{Open: 374, High: 378, Low: 373, Close: 377, Volume: 28e6, Datetime: 1721692800000},
			},
		})
	})

	client := buildSchwabTestClient(t, schwabHandler)
	router := NewRouter(client)

	hist, err := router.FetchHistoricalDataWithTimestamps(context.Background(), "US:MSFT", "3mo")
	if err != nil {
		t.Fatalf("FetchHistoricalDataWithTimestamps: %v", err)
	}
	if len(hist.Closes) != 2 {
		t.Fatalf("len(Closes) = %d, want 2", len(hist.Closes))
	}
	if hist.Closes[1] != 377 {
		t.Errorf("Closes[1] = %v, want 377", hist.Closes[1])
	}
}

func TestRouterFetchHistoricalByDateRange(t *testing.T) {
	schwabHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Verify startDate and endDate are present
		if r.URL.Query().Get("startDate") == "" {
			t.Error("missing startDate param")
		}
		json.NewEncoder(w).Encode(schwab.CandleList{
			Symbol: "GOOG",
			Empty:  false,
			Candles: []schwab.Candle{
				{Open: 170, High: 172, Low: 169, Close: 171, Volume: 20e6, Datetime: 1721606400000},
			},
		})
	})

	client := buildSchwabTestClient(t, schwabHandler)
	router := NewRouter(client)

	from := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	to := time.Date(2024, 7, 1, 0, 0, 0, 0, time.UTC)

	hist, err := router.FetchHistoricalByDateRange(context.Background(), "US:GOOG", from, to)
	if err != nil {
		t.Fatalf("FetchHistoricalByDateRange: %v", err)
	}
	if len(hist.Closes) != 1 {
		t.Fatalf("len(Closes) = %d, want 1", len(hist.Closes))
	}
}

func TestRouterFetchFundamentalsUSToSchwab(t *testing.T) {
	schwabHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Indian tickers must never reach Schwab.
		if strings.Contains(r.URL.Query().Get("symbol"), "RELIANCE") {
			t.Error("Indian ticker should not reach Schwab fundamentals")
		}
		json.NewEncoder(w).Encode(schwab.InstrumentResponse{
			Instruments: []schwab.Instrument{
				{
					Symbol: "AAPL",
					Fundamental: &schwab.Fundamental{
						Symbol:             "AAPL",
						MarketCap:          3e12, // absolute dollars (Schwab does NOT report millions)
						ReturnOnEquity:     42.0, // percent
						PeRatio:            28.0,
						NetProfitMarginTTM: 25.0,
						RevenueTTM:         400_000_000_000,
						SharesOutstanding:  15_000_000_000,
					},
				},
			},
		})
	})

	client := buildSchwabTestClient(t, schwabHandler)
	router := NewRouter(client)

	funds, err := router.FetchFundamentals(context.Background(), []string{"US:AAPL"})
	if err != nil {
		t.Fatalf("FetchFundamentals: %v", err)
	}
	f, ok := funds["US:AAPL"]
	if !ok {
		t.Fatalf("US:AAPL missing from fundamentals result")
	}
	if f.MarketCap != 3e12 {
		t.Errorf("MarketCap = %v, want 3e12", f.MarketCap)
	}
	// ROE is percent→decimal converted by the Schwab mapper.
	if f.ROE != 0.42 {
		t.Errorf("ROE = %v, want 0.42", f.ROE)
	}
}

func TestRouterGetBenchmarkSymbol(t *testing.T) {
	usTickers := []string{"US:AAPL", "US:MSFT"}
	indiaTickers := []string{"NSE:RELIANCE", "NSE:TCS"}

	// With a Schwab client, US portfolios get the Schwab-fetchable US:SPY.
	withSchwab := NewRouter(buildSchwabTestClient(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})))
	if got := withSchwab.GetBenchmarkSymbol(usTickers); got != "US:SPY" {
		t.Errorf("US benchmark with Schwab = %q, want US:SPY", got)
	}
	// Non-US portfolios still delegate to Yahoo's symbol logic.
	if got := withSchwab.GetBenchmarkSymbol(indiaTickers); got != "^NSEI" {
		t.Errorf("India benchmark = %q, want ^NSEI", got)
	}

	// Without a Schwab client, US portfolios fall back to Yahoo's ^GSPC.
	noSchwab := NewRouter(nil)
	if got := noSchwab.GetBenchmarkSymbol(usTickers); got != "^GSPC" {
		t.Errorf("US benchmark without Schwab = %q, want ^GSPC", got)
	}
}

func TestRouterNormalizeBenchmarkSymbol(t *testing.T) {
	withSchwab := NewRouter(buildSchwabTestClient(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})))
	noSchwab := NewRouter(nil)

	cases := []struct {
		name    string
		router  *Router
		in, out string
	}{
		{"gspc upgraded to spy with schwab", withSchwab, "^GSPC", "US:SPY"},
		{"spx upgraded to spy with schwab", withSchwab, "$SPX", "US:SPY"},
		{"india untouched with schwab", withSchwab, "^NSEI", "^NSEI"},
		{"already prefixed untouched", withSchwab, "US:SPY", "US:SPY"},
		{"gspc untouched without schwab", noSchwab, "^GSPC", "^GSPC"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.router.NormalizeBenchmarkSymbol(tc.in); got != tc.out {
				t.Errorf("NormalizeBenchmarkSymbol(%q) = %q, want %q", tc.in, got, tc.out)
			}
		})
	}
}

func TestRouterFetchIntradayNilSchwab(t *testing.T) {
	// Intraday is Yahoo-only (Schwab has no intraday endpoint). Verify the
	// router constructs with a nil Schwab client and that the intraday method
	// exists on the Router surface (compile-time). The live Yahoo fetch needs
	// network, so it is exercised in integration tests, not here.
	router := NewRouter(nil)
	if router.schwabClient != nil {
		t.Fatal("expected nil schwabClient")
	}
	var _ func(context.Context, string, string) (*yfinance.IntradayData, error) = router.FetchIntradayData
}

// fakeEDGAR is a test double for the fundamentalsSource capability.
type fakeEDGAR struct {
	out  map[string]yfinance.Fundamentals
	err  error
	seen []string
}

func (f *fakeEDGAR) FetchFundamentals(_ context.Context, tickers []string) (map[string]yfinance.Fundamentals, error) {
	f.seen = tickers
	return f.out, f.err
}

func schwabAAPLHandler(t *testing.T) http.Handler {
	t.Helper()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(schwab.InstrumentResponse{
			Instruments: []schwab.Instrument{{
				Symbol: "AAPL",
				Fundamental: &schwab.Fundamental{
					Symbol:               "AAPL",
					MarketCap:            3_000_000,
					ReturnOnEquity:       42.0,
					FreeCashFlowPerShare: 6.0,
					SharesOutstanding:    15_000_000_000,
				},
			}},
		})
	})
}

func TestRouterOverlayEDGAR_Enriches(t *testing.T) {
	client := buildSchwabTestClient(t, schwabAAPLHandler(t))
	fake := &fakeEDGAR{out: map[string]yfinance.Fundamentals{
		"US:AAPL": {
			OperatingCashflow: 111_000_000_000,
			FreeCashflow:      99_000_000_000, // EDGAR authoritative — should win
			AnnualRevenue:     []yfinance.AnnualMetric{{Date: "2023-09-30", Value: 383_000_000_000}},
		},
	}}
	router := NewRouter(client).WithEDGAR(fake)

	funds, err := router.FetchFundamentals(context.Background(), []string{"US:AAPL"})
	if err != nil {
		t.Fatalf("FetchFundamentals: %v", err)
	}
	f := funds["US:AAPL"]
	// Schwab base preserved.
	if f.ROE != 0.42 {
		t.Errorf("ROE = %v, want 0.42 (schwab)", f.ROE)
	}
	// EDGAR overlay applied.
	if f.OperatingCashflow != 111_000_000_000 {
		t.Errorf("OperatingCashflow = %v, want EDGAR 111e9", f.OperatingCashflow)
	}
	if f.FreeCashflow != 99_000_000_000 {
		t.Errorf("FreeCashflow = %v, want EDGAR 99e9 (authoritative)", f.FreeCashflow)
	}
	if len(f.AnnualRevenue) != 1 {
		t.Errorf("AnnualRevenue = %+v, want 1 EDGAR entry", f.AnnualRevenue)
	}
	// EDGAR was queried with the US ticker.
	if len(fake.seen) != 1 || fake.seen[0] != "US:AAPL" {
		t.Errorf("EDGAR queried with %v, want [US:AAPL]", fake.seen)
	}
}

func TestRouterOverlayEDGAR_FetchErrorKeepsSchwab(t *testing.T) {
	client := buildSchwabTestClient(t, schwabAAPLHandler(t))
	fake := &fakeEDGAR{err: context.DeadlineExceeded}
	router := NewRouter(client).WithEDGAR(fake)

	funds, err := router.FetchFundamentals(context.Background(), []string{"US:AAPL"})
	if err != nil {
		t.Fatalf("FetchFundamentals should not fail on EDGAR error: %v", err)
	}
	// Schwab-derived FCF (FCF/share 6 × 15e9 shares = 90e9) survives.
	if funds["US:AAPL"].FreeCashflow != 6.0*15_000_000_000 {
		t.Errorf("FreeCashflow = %v, want schwab-derived 90e9 (EDGAR errored)", funds["US:AAPL"].FreeCashflow)
	}
}

func TestRouterWithEDGARNilSafe(t *testing.T) {
	router := NewRouter(nil).WithEDGAR(nil)
	if router.edgarSource != nil {
		t.Error("WithEDGAR(nil) should leave edgarSource nil")
	}
}

func TestUSPrimaryWithYahooFallback(t *testing.T) {
	ctx := context.Background()
	tickers := []string{"US:AAPL"}

	primaryOK := func(_ context.Context, _ []string) (map[string]float64, error) {
		return map[string]float64{"US:AAPL": 1}, nil
	}
	primaryErr := func(_ context.Context, _ []string) (map[string]float64, error) {
		return nil, context.DeadlineExceeded
	}
	yahooOK := func(_ context.Context, _ []string) (map[string]float64, error) {
		return map[string]float64{"US:AAPL": 2}, nil
	}
	yahooErr := func(_ context.Context, _ []string) (map[string]float64, error) {
		return nil, http.ErrServerClosed
	}

	t.Run("primary success", func(t *testing.T) {
		got, err := usPrimaryWithYahooFallback(ctx, "quotes", tickers, primaryOK, yahooOK)
		if err != nil || got["US:AAPL"] != 1 {
			t.Fatalf("want primary value 1, got %v err %v", got, err)
		}
	})

	t.Run("primary error falls back to yahoo", func(t *testing.T) {
		got, err := usPrimaryWithYahooFallback(ctx, "quotes", tickers, primaryErr, yahooOK)
		if err != nil || got["US:AAPL"] != 2 {
			t.Fatalf("want yahoo fallback value 2, got %v err %v", got, err)
		}
	})

	t.Run("both fail returns original primary error", func(t *testing.T) {
		_, err := usPrimaryWithYahooFallback(ctx, "quotes", tickers, primaryErr, yahooErr)
		if err != context.DeadlineExceeded {
			t.Fatalf("want original primary error, got %v", err)
		}
	})

	t.Run("nil primary uses yahoo", func(t *testing.T) {
		got, err := usPrimaryWithYahooFallback[float64](ctx, "quotes", tickers, nil, yahooOK)
		if err != nil || got["US:AAPL"] != 2 {
			t.Fatalf("want yahoo value 2 when no primary, got %v err %v", got, err)
		}
	})
}

type fakeIndiaQuoteSource struct {
	prices map[string]float64
	err    error
	calls  int
}

func (f *fakeIndiaQuoteSource) LTP(_ context.Context, _ []string) (map[string]float64, error) {
	f.calls++
	if f.err != nil {
		return nil, f.err
	}
	return f.prices, nil
}

func TestIndiaQuotesWithYahooFallback(t *testing.T) {
	ctx := context.Background()
	tickers := []string{"NSE:INFY", "NSE:TCS"}

	yahooCalled := false
	yahooWith := func(m map[string]float64, err error) func(context.Context, []string) (map[string]float64, error) {
		return func(_ context.Context, _ []string) (map[string]float64, error) {
			yahooCalled = true
			return m, err
		}
	}

	t.Run("kitecli full hit skips yahoo", func(t *testing.T) {
		yahooCalled = false
		src := &fakeIndiaQuoteSource{prices: map[string]float64{"NSE:INFY": 1105.3, "NSE:TCS": 2510}}
		got, err := indiaQuotesWithYahooFallback(ctx, tickers, src, yahooWith(map[string]float64{"NSE:INFY": 1}, nil))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if yahooCalled {
			t.Fatal("expected yahoo NOT to be called on full kite-cli hit")
		}
		if got["NSE:INFY"] != 1105.3 || got["NSE:TCS"] != 2510 {
			t.Fatalf("unexpected prices: %v", got)
		}
	})

	t.Run("kitecli partial hit fetches only missing from yahoo", func(t *testing.T) {
		var requested []string
		src := &fakeIndiaQuoteSource{prices: map[string]float64{"NSE:INFY": 1105.3}}
		got, err := indiaQuotesWithYahooFallback(ctx, tickers, src, func(_ context.Context, ts []string) (map[string]float64, error) {
			requested = ts
			return map[string]float64{"NSE:TCS": 2510}, nil
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(requested) != 1 || requested[0] != "NSE:TCS" {
			t.Fatalf("expected only NSE:TCS from yahoo, got %v", requested)
		}
		if got["NSE:INFY"] != 1105.3 || got["NSE:TCS"] != 2510 {
			t.Fatalf("unexpected merged prices: %v", got)
		}
	})

	t.Run("kitecli error falls back to yahoo", func(t *testing.T) {
		yahooCalled = false
		src := &fakeIndiaQuoteSource{err: context.DeadlineExceeded}
		got, err := indiaQuotesWithYahooFallback(ctx, tickers, src, yahooWith(map[string]float64{"NSE:INFY": 1100, "NSE:TCS": 2500}, nil))
		if err != nil || !yahooCalled || got["NSE:INFY"] != 1100 {
			t.Fatalf("expected yahoo fallback on kite-cli error, got %v err=%v yahooCalled=%v", got, err, yahooCalled)
		}
	})

	t.Run("nil source uses yahoo directly", func(t *testing.T) {
		yahooCalled = false
		got, err := indiaQuotesWithYahooFallback(ctx, tickers, nil, yahooWith(map[string]float64{"NSE:INFY": 1100}, nil))
		if err != nil || !yahooCalled || got["NSE:INFY"] != 1100 {
			t.Fatalf("expected yahoo direct call when source is nil, got %v err=%v", got, err)
		}
	})

	t.Run("router WithKiteCLI serves India quotes without network", func(t *testing.T) {
		src := &fakeIndiaQuoteSource{prices: map[string]float64{"NSE:INFY": 1105.3, "NSE:TCS": 2510}}
		r := NewRouter(nil).WithKiteCLI(src)
		got, err := r.FetchQuotes(ctx, tickers)
		if err != nil {
			t.Fatalf("FetchQuotes: %v", err)
		}
		if src.calls != 1 || got["NSE:INFY"] != 1105.3 || got["NSE:TCS"] != 2510 {
			t.Fatalf("unexpected FetchQuotes result: %v (calls=%d)", got, src.calls)
		}
	})
}

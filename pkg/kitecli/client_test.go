package kitecli

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"
)

func stubLookPathOK(string) (string, error)   { return "/usr/local/bin/kite", nil }
func stubLookPathMiss(string) (string, error) { return "", errors.New("not found") }

func TestAvailable(t *testing.T) {
	if NewClient(WithLookPath(stubLookPathOK)).Available() != true {
		t.Fatal("expected Available() = true when lookPath succeeds")
	}
	if NewClient(WithLookPath(stubLookPathMiss)).Available() != false {
		t.Fatal("expected Available() = false when lookPath fails")
	}
	var nilClient *Client
	if nilClient.Available() {
		t.Fatal("expected nil Client.Available() = false")
	}
}

func TestLTP_UnavailableBinary(t *testing.T) {
	c := NewClient(WithLookPath(stubLookPathMiss))
	_, err := c.LTP(context.Background(), []string{"NSE:INFY"})
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("expected ErrUnavailable, got %v", err)
	}
}

func TestLTP_EmptyKeysSkipsExec(t *testing.T) {
	called := false
	c := NewClient(
		WithLookPath(stubLookPathMiss),
		WithRunner(func(context.Context, string, ...string) ([]byte, error) {
			called = true
			return nil, nil
		}),
	)
	got, err := c.LTP(context.Background(), nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if called {
		t.Fatal("expected runner not to be called for empty keys")
	}
	if len(got) != 0 {
		t.Fatalf("expected empty map, got %v", got)
	}
}

func TestLTP_SuccessAndArgs(t *testing.T) {
	var gotBinary string
	var gotArgs []string
	c := NewClient(
		WithBinary("mykite"),
		WithLookPath(stubLookPathOK),
		WithRunner(func(_ context.Context, binary string, args ...string) ([]byte, error) {
			gotBinary = binary
			gotArgs = args
			return []byte(`{
				"NSE:INFY": {"instrument_token": 408065, "last_price": 1105.3},
				"NSE:LIQUIDCASE": {"instrument_token": 5568001, "last_price": 117.58},
				"NSE:ZERO": {"instrument_token": 1, "last_price": 0}
			}`), nil
		}),
	)

	got, err := c.LTP(context.Background(), []string{"NSE:INFY", "NSE:LIQUIDCASE"})
	if err != nil {
		t.Fatalf("LTP error: %v", err)
	}
	if gotBinary != "mykite" {
		t.Fatalf("binary = %q, want mykite", gotBinary)
	}
	wantArgs := []string{"market", "ltp", "NSE:INFY", "NSE:LIQUIDCASE", "--json"}
	if !reflect.DeepEqual(gotArgs, wantArgs) {
		t.Fatalf("args = %v, want %v", gotArgs, wantArgs)
	}
	if got["NSE:INFY"] != 1105.3 || got["NSE:LIQUIDCASE"] != 117.58 {
		t.Fatalf("unexpected quotes: %v", got)
	}
	if _, exists := got["NSE:ZERO"]; exists {
		t.Fatalf("expected zero-priced entry to be omitted, got %v", got)
	}
}

func TestLTP_APIErrorEnvelope(t *testing.T) {
	c := NewClient(
		WithLookPath(stubLookPathOK),
		WithRunner(func(context.Context, string, ...string) ([]byte, error) {
			return []byte(`{"error":{"message":"session expired","type":"TokenException"},"ok":false}`), nil
		}),
	)
	_, err := c.LTP(context.Background(), []string{"NSE:INFY"})
	if err == nil {
		t.Fatal("expected error for ok:false envelope")
	}
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("expected *APIError, got %T (%v)", err, err)
	}
	if apiErr.Type != "TokenException" || apiErr.Message != "session expired" {
		t.Fatalf("unexpected APIError: %+v", apiErr)
	}
}

func TestLTP_InvalidJSON(t *testing.T) {
	c := NewClient(
		WithLookPath(stubLookPathOK),
		WithRunner(func(context.Context, string, ...string) ([]byte, error) {
			return []byte(`not-json`), nil
		}),
	)
	if _, err := c.LTP(context.Background(), []string{"NSE:INFY"}); err == nil {
		t.Fatal("expected decode error for invalid JSON")
	}
}

func TestRunJSON_AppliesDefaultTimeout(t *testing.T) {
	var hasDeadline bool
	c := NewClient(
		WithTimeout(2*time.Second),
		WithLookPath(stubLookPathOK),
		WithRunner(func(ctx context.Context, _ string, _ ...string) ([]byte, error) {
			_, hasDeadline = ctx.Deadline()
			return []byte(`{}`), nil
		}),
	)
	if _, err := c.LTP(context.Background(), []string{"NSE:INFY"}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !hasDeadline {
		t.Fatal("expected default timeout deadline to be applied to context")
	}
}

func TestQuote_Success(t *testing.T) {
	c := NewClient(
		WithLookPath(stubLookPathOK),
		WithRunner(func(context.Context, string, ...string) ([]byte, error) {
			return []byte(`{
				"NSE:INFY": {
					"instrument_token": 408065,
					"last_price": 1105.4,
					"average_price": 1107.5,
					"volume": 2812236,
					"lower_circuit_limit": 1006.3,
					"upper_circuit_limit": 1229.9,
					"ohlc": {"open": 1120.5, "high": 1124.7, "low": 1100.8, "close": 1118.1},
					"depth": {
						"buy": [{"orders": 6, "price": 1105.4, "quantity": 140}],
						"sell": [{"orders": 1, "price": 1105.5, "quantity": 307}]
					}
				}
			}`), nil
		}),
	)
	got, err := c.Quote(context.Background(), []string{"NSE:INFY"})
	if err != nil {
		t.Fatalf("Quote error: %v", err)
	}
	q := got["NSE:INFY"]
	if q.InstrumentToken != 408065 || q.LastPrice != 1105.4 {
		t.Fatalf("unexpected quote core: %+v", q)
	}
	if q.LowerCircuitLimit != 1006.3 || q.UpperCircuitLimit != 1229.9 {
		t.Fatalf("unexpected circuit limits: %+v", q)
	}
	if len(q.Depth.Buy) != 1 || q.Depth.Buy[0].Quantity != 140 {
		t.Fatalf("unexpected buy depth: %+v", q.Depth.Buy)
	}
}

func TestResolve_SuccessAndNoMatch(t *testing.T) {
	c := NewClient(
		WithLookPath(stubLookPathOK),
		WithRunner(func(context.Context, string, ...string) ([]byte, error) {
			return []byte(`{
				"symbol": "NSE:INFY",
				"matches": [{
					"exchange": "NSE",
					"tradingsymbol": "INFY",
					"name": "INFOSYS",
					"instrument_token": 408065,
					"tick_size": 0.1,
					"lot_size": 1,
					"freeze_quantity": 89281,
					"max_order_quantity": 89281
				}]
			}`), nil
		}),
	)
	inst, err := c.Resolve(context.Background(), "NSE:INFY")
	if err != nil {
		t.Fatalf("Resolve error: %v", err)
	}
	if inst.InstrumentToken != 408065 || inst.TickSize != 0.1 || inst.FreezeQuantity != 89281 {
		t.Fatalf("unexpected instrument: %+v", inst)
	}

	cEmpty := NewClient(
		WithLookPath(stubLookPathOK),
		WithRunner(func(context.Context, string, ...string) ([]byte, error) {
			return []byte(`{"symbol":"NSE:NOPE","matches":[]}`), nil
		}),
	)
	if _, err := cEmpty.Resolve(context.Background(), "NSE:NOPE"); err == nil {
		t.Fatal("expected error when no matches returned")
	}
}

func TestHistoricalDay_SuccessAndBadRow(t *testing.T) {
	var gotArgs []string
	c := NewClient(
		WithLookPath(stubLookPathOK),
		WithRunner(func(_ context.Context, _ string, args ...string) ([]byte, error) {
			gotArgs = args
			return []byte(`{
				"candles": [
					["2026-12-22T00:00:00+0530", 1123, 1132.9, 1099.4, 1118.1, 7179112],
					["2026-12-23T00:00:00+0530", 1120.5, 1124.7, 1100.8, 1105, 2813100]
				]
			}`), nil
		}),
	)
	from := time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 12, 23, 23, 59, 59, 0, time.UTC)
	candles, err := c.HistoricalDay(context.Background(), 408065, from, to)
	if err != nil {
		t.Fatalf("HistoricalDay error: %v", err)
	}
	if len(candles) != 2 {
		t.Fatalf("len(candles) = %d, want 2", len(candles))
	}
	if candles[0].Open != 1123 || candles[0].Close != 1118.1 || candles[0].Volume != 7179112 {
		t.Fatalf("unexpected candle[0]: %+v", candles[0])
	}
	joined := strings.Join(gotArgs, " ")
	if !strings.Contains(joined, "--instrument-token 408065") || !strings.Contains(joined, "--interval day") {
		t.Fatalf("unexpected args: %v", gotArgs)
	}

	cBad := NewClient(
		WithLookPath(stubLookPathOK),
		WithRunner(func(context.Context, string, ...string) ([]byte, error) {
			return []byte(`{"candles": [["2026-12-22T00:00:00+0530", 1, 2]]}`), nil
		}),
	)
	if _, err := cBad.HistoricalDay(context.Background(), 408065, from, to); err == nil {
		t.Fatal("expected error for short candle row")
	}
}

func TestCharges_AutoFillsDefaults(t *testing.T) {
	var sentOrderJSON string
	c := NewClient(
		WithLookPath(stubLookPathOK),
		WithRunner(func(_ context.Context, _ string, args ...string) ([]byte, error) {
			for i := 0; i < len(args)-1; i++ {
				if args[i] == "--order" {
					sentOrderJSON = args[i+1]
				}
			}
			return []byte(`[{
				"exchange": "NSE",
				"tradingsymbol": "INFY",
				"transaction_type": "SELL",
				"quantity": 10,
				"price": 1105.4,
				"charges": {
					"brokerage": 0,
					"exchange_turnover_charge": 0.3393578,
					"gst": {"cgst": 0, "igst": 0.063074124, "sgst": 0, "total": 0.063074124},
					"sebi_turnover_charge": 0.011054,
					"stamp_duty": 0,
					"transaction_tax": 11.054,
					"transaction_tax_type": "stt",
					"total": 11.467485924
				}
			}]`), nil
		}),
	)

	res, err := c.Charges(context.Background(), []ChargeOrder{{
		Exchange:        "NSE",
		Tradingsymbol:   "INFY",
		TransactionType: "SELL",
		Quantity:        10,
		Price:           1105.4,
	}})
	if err != nil {
		t.Fatalf("Charges error: %v", err)
	}
	var decoded ChargeOrder
	if err := json.Unmarshal([]byte(sentOrderJSON), &decoded); err != nil {
		t.Fatalf("decode sent --order: %v", err)
	}
	if decoded.OrderID != "leg-1" {
		t.Fatalf("expected default order_id leg-1, got %q", decoded.OrderID)
	}
	if decoded.AveragePrice != 1105.4 {
		t.Fatalf("expected default average_price 1105.4, got %v", decoded.AveragePrice)
	}
	if decoded.Variety != "regular" || decoded.Product != "CNC" || decoded.OrderType != "LIMIT" {
		t.Fatalf("unexpected defaults: %+v", decoded)
	}
	if len(res) != 1 || math.Abs(res[0].Charges.Total-11.467485924) > 1e-9 {
		t.Fatalf("unexpected charges result: %+v", res)
	}
}

func TestAlertsCreateDryRun(t *testing.T) {
	simple := AlertsCreateDryRun("NSE:INFY", ">=", 1500, "", "INFY target")
	if strings.Contains(simple, "--confirm") {
		t.Fatalf("dry-run command must never include --confirm: %s", simple)
	}
	if !strings.Contains(simple, "--value 1500") || !strings.Contains(simple, "--name 'INFY target'") {
		t.Fatalf("unexpected simple alert command: %s", simple)
	}

	idx := AlertsCreateDryRun("NSE:NIFTY 50", ">", 0, "NSE:NIFTY NEXT 50", "Index comparison")
	if strings.Contains(idx, "--confirm") {
		t.Fatalf("dry-run command must never include --confirm: %s", idx)
	}
	if !strings.Contains(idx, "--lhs 'NSE:NIFTY 50'") || !strings.Contains(idx, "--rhs 'NSE:NIFTY NEXT 50'") {
		t.Fatalf("unexpected index comparison command: %s", idx)
	}
}

func TestOrders_Success(t *testing.T) {
	var gotArgs []string
	c := NewClient(
		WithLookPath(stubLookPathOK),
		WithRunner(func(_ context.Context, _ string, args ...string) ([]byte, error) {
			gotArgs = args
			return []byte(`[
				{
					"order_id": "261105220659443",
					"exchange": "NSE",
					"tradingsymbol": "LTTS",
					"transaction_type": "BUY",
					"status": "OPEN",
					"status_message": "",
					"quantity": 2,
					"filled_quantity": 0,
					"pending_quantity": 2,
					"price": 4214.6,
					"average_price": 0
				},
				{
					"order_id": "261105220659333",
					"exchange": "NSE",
					"tradingsymbol": "HINDCOPPER",
					"transaction_type": "SELL",
					"status": "COMPLETE",
					"quantity": 25,
					"filled_quantity": 25,
					"pending_quantity": 0,
					"price": 434.0,
					"average_price": 434.15
				}
			]`), nil
		}),
	)

	orders, err := c.Orders(context.Background())
	if err != nil {
		t.Fatalf("Orders error: %v", err)
	}
	wantArgs := []string{"orders", "list", "--json"}
	if !reflect.DeepEqual(gotArgs, wantArgs) {
		t.Fatalf("args = %v, want %v", gotArgs, wantArgs)
	}
	if len(orders) != 2 {
		t.Fatalf("len(orders) = %d, want 2", len(orders))
	}
	if orders[0].Status != "OPEN" || orders[0].PendingQuantity != 2 {
		t.Fatalf("unexpected order[0]: %+v", orders[0])
	}
	if orders[1].Status != "COMPLETE" || orders[1].AveragePrice != 434.15 {
		t.Fatalf("unexpected order[1]: %+v", orders[1])
	}
}

// Package kitecli provides an optional, best-effort Go wrapper around the
// official Zerodha `kite` CLI binary (https://github.com/zerodha/kite-cli).
//
// It is a zero-internal-import L0 leaf package so broker/zerodha, datafetcher,
// autopilot, and cmd can consume it without creating import cycles.
//
// Design invariants:
//   - Never auto-executes state-changing writes (no --confirm helper exists).
//   - Every subprocess call runs with a bounded context timeout.
//   - Missing binary, expired sessions, or API errors return typed errors so
//     callers can fall back gracefully to gokiteconnect/v4 or Yahoo Finance.
package kitecli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// DefaultTimeout bounds each `kite` subprocess invocation.
const DefaultTimeout = 10 * time.Second

// DefaultBinary is the executable name resolved via PATH.
const DefaultBinary = "kite"

// ErrUnavailable is returned when the `kite` CLI binary cannot be found.
var ErrUnavailable = errors.New("kitecli: kite binary not found in PATH")

// Runner executes the kite binary with args and returns stdout bytes.
// It is injectable for deterministic unit testing.
type Runner func(ctx context.Context, binary string, args ...string) ([]byte, error)

// LookPathFunc resolves an executable name to a path (injectable for tests).
type LookPathFunc func(file string) (string, error)

// APIError represents a structured `{"ok": false, "error": {...}}` response
// emitted by `kite --json`.
type APIError struct {
	Type    string `json:"type"`
	Message string `json:"message"`
}

func (e *APIError) Error() string {
	if e.Type != "" {
		return fmt.Sprintf("kitecli: %s: %s", e.Type, e.Message)
	}
	return fmt.Sprintf("kitecli: %s", e.Message)
}

type apiErrorEnvelope struct {
	OK    *bool     `json:"ok"`
	Error *APIError `json:"error"`
}

// Client invokes the `kite` CLI binary with bounded timeouts.
type Client struct {
	binary   string
	timeout  time.Duration
	runner   Runner
	lookPath LookPathFunc
}

// Option customizes a Client.
type Option func(*Client)

// WithBinary overrides the `kite` executable name or absolute path.
func WithBinary(binary string) Option {
	return func(c *Client) {
		if binary != "" {
			c.binary = binary
		}
	}
}

// WithTimeout overrides the per-command timeout.
func WithTimeout(d time.Duration) Option {
	return func(c *Client) {
		if d > 0 {
			c.timeout = d
		}
	}
}

// WithRunner overrides subprocess execution (primarily for unit tests).
func WithRunner(r Runner) Option {
	return func(c *Client) {
		if r != nil {
			c.runner = r
		}
	}
}

// WithLookPath overrides executable lookup (primarily for unit tests).
func WithLookPath(fn LookPathFunc) Option {
	return func(c *Client) {
		if fn != nil {
			c.lookPath = fn
		}
	}
}

// NewClient constructs a Client using DefaultBinary and DefaultTimeout.
func NewClient(opts ...Option) *Client {
	c := &Client{
		binary:   DefaultBinary,
		timeout:  DefaultTimeout,
		runner:   defaultRunner,
		lookPath: exec.LookPath,
	}
	for _, opt := range opts {
		opt(c)
	}
	return c
}

func defaultRunner(ctx context.Context, binary string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, binary, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err != nil {
		// Prefer stdout JSON error envelope if kite emitted one on failure.
		if bytes.Contains(stdout.Bytes(), []byte(`"error"`)) {
			return stdout.Bytes(), nil
		}
		errMsg := strings.TrimSpace(stderr.String())
		if errMsg == "" {
			errMsg = strings.TrimSpace(stdout.String())
		}
		if errMsg != "" {
			return nil, fmt.Errorf("kitecli: exec %s %s: %w: %s", binary, strings.Join(args, " "), err, errMsg)
		}
		return nil, fmt.Errorf("kitecli: exec %s %s: %w", binary, strings.Join(args, " "), err)
	}
	return stdout.Bytes(), nil
}

// Available reports whether the configured `kite` binary can be located.
func (c *Client) Available() bool {
	if c == nil {
		return false
	}
	_, err := c.lookPath(c.binary)
	return err == nil
}

func (c *Client) runJSON(ctx context.Context, args ...string) ([]byte, error) {
	if !c.Available() {
		return nil, ErrUnavailable
	}
	runCtx := ctx
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		runCtx, cancel = context.WithTimeout(ctx, c.timeout)
		defer cancel()
	}
	fullArgs := append(args, "--json")
	out, err := c.runner(runCtx, c.binary, fullArgs...)
	if err != nil {
		return nil, err
	}
	trimmed := bytes.TrimSpace(out)
	if len(trimmed) > 0 && trimmed[0] == '{' {
		var env apiErrorEnvelope
		if jErr := json.Unmarshal(trimmed, &env); jErr == nil && env.OK != nil && !*env.OK && env.Error != nil {
			return nil, env.Error
		}
	}
	return trimmed, nil
}

// ltpEntry matches the JSON object returned by `kite market ltp --json`.
type ltpEntry struct {
	InstrumentToken int64   `json:"instrument_token"`
	LastPrice       float64 `json:"last_price"`
}

// LTP fetches last traded prices for exchange-qualified keys (e.g. "NSE:INFY").
func (c *Client) LTP(ctx context.Context, keys []string) (map[string]float64, error) {
	if len(keys) == 0 {
		return map[string]float64{}, nil
	}
	args := append([]string{"market", "ltp"}, keys...)
	out, err := c.runJSON(ctx, args...)
	if err != nil {
		return nil, err
	}
	var raw map[string]ltpEntry
	if err := json.Unmarshal(out, &raw); err != nil {
		return nil, fmt.Errorf("kitecli: decode ltp response: %w", err)
	}
	result := make(map[string]float64, len(raw))
	for k, v := range raw {
		if v.LastPrice > 0 {
			result[k] = v.LastPrice
		}
	}
	return result, nil
}

// OHLC holds open/high/low/close values from `kite market quote` / `ohlc`.
type OHLC struct {
	Open  float64 `json:"open"`
	High  float64 `json:"high"`
	Low   float64 `json:"low"`
	Close float64 `json:"close"`
}

// DepthLevel is a single price level in the 5-level order book depth.
type DepthLevel struct {
	Orders   int     `json:"orders"`
	Price    float64 `json:"price"`
	Quantity int64   `json:"quantity"`
}

// MarketDepth contains buy and sell order book sides.
type MarketDepth struct {
	Buy  []DepthLevel `json:"buy"`
	Sell []DepthLevel `json:"sell"`
}

// Quote represents a full market quote returned by `kite market quote --json`.
type Quote struct {
	InstrumentToken   int64       `json:"instrument_token"`
	LastPrice         float64     `json:"last_price"`
	AveragePrice      float64     `json:"average_price"`
	Volume            int64       `json:"volume"`
	BuyQuantity       int64       `json:"buy_quantity"`
	SellQuantity      int64       `json:"sell_quantity"`
	LowerCircuitLimit float64     `json:"lower_circuit_limit"`
	UpperCircuitLimit float64     `json:"upper_circuit_limit"`
	OHLC              OHLC        `json:"ohlc"`
	Depth             MarketDepth `json:"depth"`
	OI                int64       `json:"oi"`
	LastTradeTime     string      `json:"last_trade_time"`
}

// Quote fetches full market quotes (including 5-level depth and circuit limits).
func (c *Client) Quote(ctx context.Context, keys []string) (map[string]Quote, error) {
	if len(keys) == 0 {
		return map[string]Quote{}, nil
	}
	args := append([]string{"market", "quote"}, keys...)
	out, err := c.runJSON(ctx, args...)
	if err != nil {
		return nil, err
	}
	var raw map[string]Quote
	if err := json.Unmarshal(out, &raw); err != nil {
		return nil, fmt.Errorf("kitecli: decode quote response: %w", err)
	}
	return raw, nil
}

// Instrument holds resolved metadata returned by `kite market resolve --json`.
type Instrument struct {
	Exchange         string  `json:"exchange"`
	Tradingsymbol    string  `json:"tradingsymbol"`
	Name             string  `json:"name"`
	Segment          string  `json:"segment"`
	InstrumentType   string  `json:"instrument_type"`
	InstrumentToken  int64   `json:"instrument_token"`
	TickSize         float64 `json:"tick_size"`
	LotSize          int     `json:"lot_size"`
	FreezeQuantity   int64   `json:"freeze_quantity"`
	MaxOrderQuantity int64   `json:"max_order_quantity"`
}

type resolveEnvelope struct {
	Symbol  string       `json:"symbol"`
	Matches []Instrument `json:"matches"`
}

// Resolve looks up metadata (token, tick_size, freeze_quantity) for a symbol
// such as "NSE:INFY".
func (c *Client) Resolve(ctx context.Context, symbol string) (Instrument, error) {
	if strings.TrimSpace(symbol) == "" {
		return Instrument{}, errors.New("kitecli: empty symbol")
	}
	out, err := c.runJSON(ctx, "market", "resolve", symbol)
	if err != nil {
		return Instrument{}, err
	}
	var env resolveEnvelope
	if err := json.Unmarshal(out, &env); err != nil {
		return Instrument{}, fmt.Errorf("kitecli: decode resolve response: %w", err)
	}
	if len(env.Matches) == 0 {
		return Instrument{}, fmt.Errorf("kitecli: no instrument match for %q", symbol)
	}
	return env.Matches[0], nil
}

// Candle is a single OHLCV bar returned by `kite historical candles --json`.
type Candle struct {
	Timestamp time.Time
	Open      float64
	High      float64
	Low       float64
	Close     float64
	Volume    int64
}

type candlesEnvelope struct {
	Candles [][]any `json:"candles"`
}

// HistoricalDay fetches daily OHLCV candles for an instrument token between
// from and to (inclusive).
func (c *Client) HistoricalDay(ctx context.Context, token int64, from, to time.Time) ([]Candle, error) {
	if token <= 0 {
		return nil, fmt.Errorf("kitecli: invalid instrument token %d", token)
	}
	const kiteTimeFmt = "2006-01-02 15:04:05"
	out, err := c.runJSON(
		ctx,
		"historical", "candles",
		"--instrument-token", strconv.FormatInt(token, 10),
		"--interval", "day",
		"--from", from.Format(kiteTimeFmt),
		"--to", to.Format(kiteTimeFmt),
	)
	if err != nil {
		return nil, err
	}
	var env candlesEnvelope
	if err := json.Unmarshal(out, &env); err != nil {
		return nil, fmt.Errorf("kitecli: decode historical response: %w", err)
	}
	candles := make([]Candle, 0, len(env.Candles))
	for i, row := range env.Candles {
		if len(row) < 6 {
			return nil, fmt.Errorf("kitecli: candle row %d has %d fields, want >= 6", i, len(row))
		}
		tsStr, ok := row[0].(string)
		if !ok {
			return nil, fmt.Errorf("kitecli: candle row %d timestamp is not a string", i)
		}
		ts, err := time.Parse("2006-01-02T15:04:05-0700", tsStr)
		if err != nil {
			// Fallback to RFC3339 if timezone includes a colon.
			if ts2, err2 := time.Parse(time.RFC3339, tsStr); err2 == nil {
				ts = ts2
			} else {
				return nil, fmt.Errorf("kitecli: candle row %d parse timestamp %q: %w", i, tsStr, err)
			}
		}
		open, err := asFloat(row[1])
		if err != nil {
			return nil, fmt.Errorf("kitecli: candle row %d open: %w", i, err)
		}
		high, err := asFloat(row[2])
		if err != nil {
			return nil, fmt.Errorf("kitecli: candle row %d high: %w", i, err)
		}
		low, err := asFloat(row[3])
		if err != nil {
			return nil, fmt.Errorf("kitecli: candle row %d low: %w", i, err)
		}
		closeP, err := asFloat(row[4])
		if err != nil {
			return nil, fmt.Errorf("kitecli: candle row %d close: %w", i, err)
		}
		vol, err := asFloat(row[5])
		if err != nil {
			return nil, fmt.Errorf("kitecli: candle row %d volume: %w", i, err)
		}
		candles = append(candles, Candle{
			Timestamp: ts,
			Open:      open,
			High:      high,
			Low:       low,
			Close:     closeP,
			Volume:    int64(vol),
		})
	}
	return candles, nil
}

func asFloat(v any) (float64, error) {
	f, ok := v.(float64)
	if !ok {
		return 0, fmt.Errorf("expected number, got %T", v)
	}
	return f, nil
}

// ChargeOrder is the input leg schema for `kite margins charges --order`.
// If OrderID or AveragePrice are omitted, Charges fills safe defaults because
// Kite's virtual contract-note endpoint rejects legs missing either field.
type ChargeOrder struct {
	OrderID         string  `json:"order_id"`
	Exchange        string  `json:"exchange"`
	Tradingsymbol   string  `json:"tradingsymbol"`
	TransactionType string  `json:"transaction_type"`
	Variety         string  `json:"variety"`
	Product         string  `json:"product"`
	OrderType       string  `json:"order_type"`
	Quantity        int     `json:"quantity"`
	Price           float64 `json:"price"`
	AveragePrice    float64 `json:"average_price"`
}

// GSTBreakdown holds CGST/SGST/IGST components from Kite charges output.
type GSTBreakdown struct {
	CGST  float64 `json:"cgst"`
	SGST  float64 `json:"sgst"`
	IGST  float64 `json:"igst"`
	Total float64 `json:"total"`
}

// ChargeBreakdown holds live statutory charges returned by Zerodha.
// Note: CDSL DP charge (₹15.05/ISIN/sell day) is NOT included in this total.
type ChargeBreakdown struct {
	Brokerage              float64      `json:"brokerage"`
	ExchangeTurnoverCharge float64      `json:"exchange_turnover_charge"`
	GST                    GSTBreakdown `json:"gst"`
	SEBITurnoverCharge     float64      `json:"sebi_turnover_charge"`
	StampDuty              float64      `json:"stamp_duty"`
	TransactionTax         float64      `json:"transaction_tax"`
	TransactionTaxType     string       `json:"transaction_tax_type"`
	Total                  float64      `json:"total"`
}

// ChargeResult is one element of the array returned by `kite margins charges --json`.
type ChargeResult struct {
	Exchange        string          `json:"exchange"`
	Tradingsymbol   string          `json:"tradingsymbol"`
	TransactionType string          `json:"transaction_type"`
	Quantity        int             `json:"quantity"`
	Price           float64         `json:"price"`
	Charges         ChargeBreakdown `json:"charges"`
}

// Charges calls `kite margins charges` to compute live statutory charges.
func (c *Client) Charges(ctx context.Context, orders []ChargeOrder) ([]ChargeResult, error) {
	if len(orders) == 0 {
		return []ChargeResult{}, nil
	}
	args := []string{"margins", "charges"}
	for i, o := range orders {
		leg := o
		if leg.OrderID == "" {
			leg.OrderID = fmt.Sprintf("leg-%d", i+1)
		}
		if leg.AveragePrice == 0 {
			leg.AveragePrice = leg.Price
		}
		if leg.Variety == "" {
			leg.Variety = "regular"
		}
		if leg.Product == "" {
			leg.Product = "CNC"
		}
		if leg.OrderType == "" {
			leg.OrderType = "LIMIT"
		}
		payload, err := json.Marshal(leg)
		if err != nil {
			return nil, fmt.Errorf("kitecli: marshal charge order %d: %w", i, err)
		}
		args = append(args, "--order", string(payload))
	}
	out, err := c.runJSON(ctx, args...)
	if err != nil {
		return nil, err
	}
	var results []ChargeResult
	if err := json.Unmarshal(out, &results); err != nil {
		return nil, fmt.Errorf("kitecli: decode charges response: %w", err)
	}
	return results, nil
}

// OrderStatus holds the key fields returned by `kite orders list --json`.
type OrderStatus struct {
	OrderID         string  `json:"order_id"`
	Exchange        string  `json:"exchange"`
	Tradingsymbol   string  `json:"tradingsymbol"`
	TransactionType string  `json:"transaction_type"`
	Status          string  `json:"status"`
	StatusMessage   string  `json:"status_message"`
	Quantity        int     `json:"quantity"`
	FilledQuantity  int     `json:"filled_quantity"`
	PendingQuantity int     `json:"pending_quantity"`
	Price           float64 `json:"price"`
	AveragePrice    float64 `json:"average_price"`
}

// Orders fetches the day's order book via `kite orders list --json` (read-only).
func (c *Client) Orders(ctx context.Context) ([]OrderStatus, error) {
	out, err := c.runJSON(ctx, "orders", "list")
	if err != nil {
		return nil, err
	}
	var orders []OrderStatus
	if err := json.Unmarshal(out, &orders); err != nil {
		return nil, fmt.Errorf("kitecli: decode orders response: %w", err)
	}
	return orders, nil
}

// AlertsCreateDryRun returns a copy-pasteable `kite alerts create ...` command
// WITHOUT `--confirm`, so callers can preview or review alerts safely.
// When rhs is non-empty, it builds an instrument-vs-instrument alert (e.g.
// lhs="NSE:NIFTY 50", rhs="NSE:NIFTY NEXT 50"); otherwise it uses value.
func AlertsCreateDryRun(lhs, op string, value float64, rhs, name string) string {
	parts := []string{"kite", "alerts", "create"}
	if name != "" {
		parts = append(parts, "--name", shellQuote(name))
	}
	parts = append(parts, "--lhs", shellQuote(lhs))
	parts = append(parts, "--operator", shellQuote(op))
	if rhs != "" {
		parts = append(parts, "--rhs", shellQuote(rhs))
	} else {
		parts = append(parts, "--value", strconv.FormatFloat(value, 'f', -1, 64))
	}
	return strings.Join(parts, " ")
}

func shellQuote(s string) string {
	if s == "" {
		return "''"
	}
	// Simple safe single-quote escaping for POSIX shells.
	if !strings.ContainsAny(s, " \t\n'\"\\><=|&;()$`") {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

package executor

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/raghavkgarg/mycase/pkg/broker"
	"github.com/raghavkgarg/mycase/pkg/config"
	"github.com/raghavkgarg/mycase/pkg/datafetcher"
	"github.com/raghavkgarg/mycase/pkg/kitecli"
	"github.com/raghavkgarg/mycase/pkg/market"
	"github.com/raghavkgarg/mycase/pkg/printer"
	"github.com/raghavkgarg/mycase/pkg/render"
)

type FailedOrderSpec struct {
	TradingSymbol   string  `json:"trading_symbol"`
	Exchange        string  `json:"exchange"`
	TransactionType string  `json:"transaction_type"`
	Product         string  `json:"product"`
	ErrorReason     string  `json:"error_reason"`
	OrderVariety    string  `json:"order_variety"`
	Quantity        int     `json:"quantity"`
	Price           float64 `json:"price"`
	IsGTT           bool    `json:"is_gtt"`
}

type RetryPayload struct {
	Timestamp    string            `json:"timestamp"`
	FailedOrders []FailedOrderSpec `json:"failed_orders"`
}

func placeOrderWithRetry(b broker.Broker, variety string, order broker.Order) (broker.OrderResult, error) {
	var result broker.OrderResult
	var err error
	for attempt := 1; attempt <= 3; attempt++ {
		result, err = b.PlaceOrder(variety, order)
		if err == nil {
			return result, nil
		}
		if attempt < 3 {
			time.Sleep(500 * time.Millisecond)
		}
	}
	return result, err
}

func placeGTTWithRetry(b broker.Broker, order broker.Order) (broker.OrderResult, error) {
	var result broker.OrderResult
	var err error
	for attempt := 1; attempt <= 3; attempt++ {
		result, err = b.PlaceGTT(order)
		if err == nil {
			return result, nil
		}
		if attempt < 3 {
			time.Sleep(500 * time.Millisecond)
		}
	}
	return result, err
}

func ExecuteBasketOrders(
	basketOrders []broker.Order,
	quoteData map[string]float64,
	currentHoldings map[string]int,
	finalQuantities []int,
	basketKeys []string,
	basket map[string]float64,
	b broker.Broker,
	printedPreview bool,
	snapshotTextIn string,
	reader *bufio.Reader,
	holdingDetails map[string]broker.Holding,
) bool {
	snapshotText := snapshotTextIn
	if len(basketOrders) == 0 {
		fmt.Println("\nNo transactions required. Basket is perfectly balanced or investment too small.")
		return false
	}

	if !printedPreview {
		snapshotText = printer.PrintPreviewTable(basketKeys, basket, quoteData, currentHoldings, finalQuantities, holdingDetails)
	}

	if reader != nil {
		if !b.IsMock() {
			ipv4, ipv6 := config.FetchPublicIPs()
			render.Banner(os.Stdout, "IP WHITELIST PRE-EXECUTION CHECK")
			if ipv6 != "" {
				fmt.Printf("Current IPv6: %s\n", ipv6)
			}
			if ipv4 != "" {
				fmt.Printf("Current IPv4: %s\n", ipv4)
			}
			if ipv4 == "" && ipv6 == "" {
				fmt.Println("Current Public IP: Unable to resolve automatically")
			}
			fmt.Println("👉 Please make sure your IP is whitelisted under App Settings on:")
			fmt.Println("   https://developers.kite.trade/profile")
		}
		fmt.Print("Do you want to execute these orders? (y/n): ")
		confirmInput, _ := reader.ReadString('\n')
		if strings.ToLower(strings.TrimSpace(confirmInput)) != "y" {
			fmt.Println("Cancelled order execution.")
			return false
		}
	}

	isMarketHours := market.CheckMarketHours()
	orderVariety := "regular"
	isGTT := false

	if !isMarketHours && reader != nil {
		fmt.Println("Select order placement mode:")
		fmt.Println("1) AMO (After Market Order)")
		fmt.Println("2) GTT (Good Till Triggered)")
		fmt.Println("3) Regular Order (Limit/Market)")
		fmt.Print("Enter choice (1-3) [default: 1]: ")
		modeInput, _ := reader.ReadString('\n')
		switch strings.TrimSpace(modeInput) {
		case "2":
			isGTT = true
			fmt.Println("Selected: GTT (Good Till Triggered)")
		case "3":
			fmt.Println("Selected: Regular Order")
		default:
			orderVariety = "amo"
			fmt.Println("Selected: AMO (After Market Order)")
		}
	}

	nowStr := time.Now().Format("060102_150405")

	if b.IsMock() {
		modeStr := "Regular"
		if isGTT {
			modeStr = "GTT"
		} else if orderVariety == "amo" {
			modeStr = "AMO"
		}
		mockMsg := fmt.Sprintf("\n[MOCK] Execute simulated successfully (Dry Run) using %s mode.\n", modeStr)
		fmt.Print(mockMsg)
		SaveSuccessLog(snapshotText, mockMsg, nowStr)
		return true
	}

	slog.Info("executor.live_start", "orders", len(basketOrders))
	mktCfg := broker.LoadMarketConfig()
	loc, err := time.LoadLocation(mktCfg.Timezone)
	if err != nil {
		loc = time.UTC
	}

	// Ensure SELL orders are placed first to free up capital before placing BUY orders
	sort.SliceStable(basketOrders, func(i, j int) bool {
		if strings.ToUpper(basketOrders[i].TransactionType) == "SELL" && strings.ToUpper(basketOrders[j].TransactionType) != "SELL" {
			return true
		}
		return false
	})

	var successLines []string
	var failedLines []string
	var failedSpecs []FailedOrderSpec
	var placedOrderIDs []string
	var sellOrderIDs []string
	placedOrdersByID := make(map[string]broker.Order, len(basketOrders))

	// For live regular orders during Indian market hours, refresh live top-of-book
	// depth + circuit limits via optional kite-cli so marketable LIMIT orders fill
	// reliably instead of sitting unfilled at stale LTP.
	var liveQuotes map[string]kitecli.Quote
	var kiteCLI *kitecli.Client
	useMarketableLimits := !isGTT && isMarketHours && !broker.IsUSBroker(broker.BrokerName())
	if useMarketableLimits {
		kiteCLI = kitecli.NewClient()
		if kiteCLI.Available() {
			qCtx, qCancel := context.WithTimeout(context.Background(), 10*time.Second)
			liveQuotes = fetchFreshKiteQuotes(qCtx, kiteCLI, basketOrders)
			qCancel()
			if len(liveQuotes) > 0 {
				fmt.Printf("\nRefreshed live depth/circuit quotes for %d symbol(s) via kite-cli (marketable limit buffer: %.2f%%).\n",
					len(liveQuotes), kitecli.DefaultMarketableBufferPct*100)
			}
		}
	}

	buyWaitDone := false
	for i, order := range basketOrders {
		isSell := strings.EqualFold(order.TransactionType, "SELL")
		if useMarketableLimits && !isSell && len(sellOrderIDs) > 0 && !buyWaitDone {
			buyWaitDone = true
			// Give SELL orders a brief window to fill and release capital before firing BUYs.
			time.Sleep(2 * time.Second)
			if kiteCLI != nil && kiteCLI.Available() {
				sCtx, sCancel := context.WithTimeout(context.Background(), 10*time.Second)
				warnUnfilledSells(sCtx, kiteCLI, sellOrderIDs)
				sCancel()
			}
		} else if i > 0 {
			time.Sleep(200 * time.Millisecond) // Rate limit throttle (max 10 req/s)
		}

		key := order.Exchange + ":" + order.TradingSymbol
		ltp := quoteData[key]
		if ltp == 0 {
			ltp = order.Ltp
		}
		orderNow := time.Now().In(loc).Format("2006-01-02 15:04:05")

		if isGTT {
			triggerPrice, limitPrice := market.CalculateGTTParams(ltp, order.TransactionType)
			gttOrder := order
			gttOrder.TriggerPrice = triggerPrice
			gttOrder.Price = limitPrice
			gttOrder.Ltp = ltp

			result, err := placeGTTWithRetry(b, gttOrder)
			if err != nil {
				errMsg := err.Error()
				failedLines = append(failedLines, fmt.Sprintf("Error placing GTT %s order for %s: %v", strings.ToUpper(order.TransactionType), order.TradingSymbol, errMsg))
				failedSpecs = append(failedSpecs, FailedOrderSpec{
					TradingSymbol:   order.TradingSymbol,
					Exchange:        order.Exchange,
					TransactionType: order.TransactionType,
					Quantity:        order.Quantity,
					Price:           limitPrice,
					Product:         order.Product,
					ErrorReason:     errMsg,
					OrderVariety:    "gtt",
					IsGTT:           true,
				})
				fmt.Printf("Error placing GTT %s order for %s: %v\n", strings.ToUpper(order.TransactionType), order.TradingSymbol, errMsg)
			} else {
				line := fmt.Sprintf("Placed GTT %s order (Trigger ID: %d) for %d shares of %s (Trigger: %s%.2f, Limit: %s%.2f) at %s",
					strings.ToUpper(order.TransactionType), result.TriggerID, order.Quantity, order.TradingSymbol, mktCfg.Currency, triggerPrice, mktCfg.Currency, limitPrice, orderNow)
				successLines = append(successLines, line)
				fmt.Println(line)
			}
		} else {
			execPrice := math.Round(ltp*10.0) / 10.0
			priceTag := ""
			if useMarketableLimits {
				var qPtr *kitecli.Quote
				if q, ok := liveQuotes[key]; ok {
					qCopy := q
					qPtr = &qCopy
				}
				execPrice = kitecli.MarketableLimitPrice(order.TransactionType, ltp, qPtr, 0, kitecli.DefaultMarketableBufferPct)
				priceTag = fmt.Sprintf(" [mkt-limit %.2f%%]", kitecli.DefaultMarketableBufferPct*100)
			}
			regOrder := order
			regOrder.Price = execPrice
			regOrder.Ltp = ltp

			result, err := placeOrderWithRetry(b, orderVariety, regOrder)
			if err != nil {
				errMsg := err.Error()
				failedLines = append(failedLines, fmt.Sprintf("Error placing %s %s order for %s: %v", strings.ToUpper(orderVariety), strings.ToUpper(order.TransactionType), order.TradingSymbol, errMsg))
				failedSpecs = append(failedSpecs, FailedOrderSpec{
					TradingSymbol:   order.TradingSymbol,
					Exchange:        order.Exchange,
					TransactionType: order.TransactionType,
					Quantity:        order.Quantity,
					Price:           execPrice,
					Product:         order.Product,
					ErrorReason:     errMsg,
					OrderVariety:    orderVariety,
					IsGTT:           false,
				})
				fmt.Printf("Error placing %s %s order for %s: %v\n", strings.ToUpper(orderVariety), strings.ToUpper(order.TransactionType), order.TradingSymbol, errMsg)
			} else {
				placedOrderIDs = append(placedOrderIDs, result.OrderID)
				placedOrdersByID[result.OrderID] = regOrder
				if isSell {
					sellOrderIDs = append(sellOrderIDs, result.OrderID)
				}
				line := fmt.Sprintf("Placed %s %s order %s for %d shares of %s @ %s%.2f%s at %s",
					strings.ToUpper(orderVariety), strings.ToUpper(order.TransactionType), result.OrderID, order.Quantity, order.TradingSymbol, mktCfg.Currency, execPrice, priceTag, orderNow)
				successLines = append(successLines, line)
				fmt.Println(line)
			}
		}
	}

	// 0. Post-execution fill verification (read-only via optional kite-cli)
	//    + optional interactive "Chase Once" ModifyOrder for unfilled OPEN orders.
	if useMarketableLimits && len(placedOrderIDs) > 0 && kiteCLI != nil && kiteCLI.Available() {
		time.Sleep(3 * time.Second)
		fCtx, fCancel := context.WithTimeout(context.Background(), 10*time.Second)
		if orders, err := kiteCLI.Orders(fCtx); err == nil {
			summary := formatFillSummary(placedOrderIDs, orders, mktCfg.Currency)
			if summary != "" {
				fmt.Print(summary)
				successLines = append(successLines, strings.TrimRight(summary, "\n"))
			}
			if reader != nil {
				if mod, ok := b.(orderModifier); ok {
					modifiedLines := promptAndModifyOpenOrders(fCtx, kiteCLI, mod, orderVariety, placedOrdersByID, orders, reader, mktCfg.Currency)
					successLines = append(successLines, modifiedLines...)
				}
			}
		}
		fCancel()
	}

	// 1. Write successful orders log if any succeeded
	if len(successLines) > 0 {
		SaveSuccessLog(snapshotText, strings.Join(successLines, "\n"), nowStr)
	}

	// 2. Write error log & temp JSON if any failed
	if len(failedSpecs) > 0 {
		jsonPath := SaveErrorLog(snapshotText, strings.Join(failedLines, "\n"), failedSpecs, nowStr)

		// Prompt user for immediate retry if in interactive mode
		if reader != nil {
			fmt.Printf("\nThere were %d failed order(s). Do you want to retry placing them now? (y/n): ", len(failedSpecs))
			retryInput, _ := reader.ReadString('\n')
			if strings.ToLower(strings.TrimSpace(retryInput)) == "y" {
				ExecuteRetryPayload(jsonPath, b, reader)
			}
		}
	}
	return len(successLines) > 0
}

func fetchFreshKiteQuotes(ctx context.Context, cli *kitecli.Client, orders []broker.Order) map[string]kitecli.Quote {
	seen := make(map[string]bool, len(orders))
	keys := make([]string, 0, len(orders))
	for _, o := range orders {
		k := o.Exchange + ":" + o.TradingSymbol
		if !seen[k] {
			seen[k] = true
			keys = append(keys, k)
		}
	}
	quotes, err := cli.Quote(ctx, keys)
	if err != nil {
		return nil
	}
	return quotes
}

func warnUnfilledSells(ctx context.Context, cli *kitecli.Client, sellOrderIDs []string) {
	orders, err := cli.Orders(ctx)
	if err != nil {
		return
	}
	byID := make(map[string]kitecli.OrderStatus, len(orders))
	for _, o := range orders {
		byID[o.OrderID] = o
	}
	for _, id := range sellOrderIDs {
		st, ok := byID[id]
		if !ok || strings.EqualFold(st.Status, "COMPLETE") {
			continue
		}
		fmt.Printf("  ⚠ SELL %s (%s) is still %s (%d/%d filled) — subsequent BUYs may need extra cash.\n",
			st.Tradingsymbol, id, st.Status, st.FilledQuantity, st.Quantity)
	}
}

// formatFillSummary builds a human-readable post-placement fill report for the
// given order IDs, including cancel hints for any orders left OPEN.
func formatFillSummary(placedIDs []string, statuses []kitecli.OrderStatus, currency string) string {
	if len(placedIDs) == 0 || len(statuses) == 0 {
		return ""
	}
	byID := make(map[string]kitecli.OrderStatus, len(statuses))
	for _, s := range statuses {
		byID[s.OrderID] = s
	}

	var b strings.Builder
	b.WriteString("\n═══ POST-EXECUTION FILL CHECK (kite-cli) ═══\n")
	var completeCount, openCount, rejectedCount int
	var cancelHints []string

	for _, id := range placedIDs {
		s, ok := byID[id]
		if !ok {
			continue
		}
		switch strings.ToUpper(s.Status) {
		case "COMPLETE":
			completeCount++
			b.WriteString(fmt.Sprintf("  ✓ COMPLETE  %s %s (%s): %d/%d @ avg %s%.2f\n",
				s.TransactionType, s.Tradingsymbol, id, s.FilledQuantity, s.Quantity, currency, s.AveragePrice))
		case "REJECTED", "CANCELLED":
			rejectedCount++
			reason := s.StatusMessage
			if reason == "" {
				reason = "no reason provided"
			}
			b.WriteString(fmt.Sprintf("  ✗ %-9s %s %s (%s): %s\n",
				strings.ToUpper(s.Status), s.TransactionType, s.Tradingsymbol, id, reason))
		default:
			openCount++
			b.WriteString(fmt.Sprintf("  ⏳ %-9s %s %s (%s): %d/%d filled (limit %s%.2f)\n",
				strings.ToUpper(s.Status), s.TransactionType, s.Tradingsymbol, id, s.FilledQuantity, s.Quantity, currency, s.Price))
			cancelHints = append(cancelHints, fmt.Sprintf("kite orders cancel --variety regular %s", id))
		}
	}

	b.WriteString(fmt.Sprintf("Summary: %d complete, %d open/pending, %d rejected/cancelled\n",
		completeCount, openCount, rejectedCount))
	if len(cancelHints) > 0 {
		b.WriteString("Unfilled order cancel commands (dry-run by default):\n")
		for _, h := range cancelHints {
			b.WriteString("  " + h + "\n")
		}
	}
	return b.String()
}

// MaxChasePct caps how far an interactive "Chase Once" ModifyOrder may move
// from the order's original intended LTP (1.5%).
const MaxChasePct = 0.015

// orderModifier is an optional broker capability for modifying an OPEN order
// in place (avoiding cancel+replace duplicate-fill risk).
type orderModifier interface {
	ModifyOrder(variety, orderID string, order broker.Order) (broker.OrderResult, error)
}

type chaseCandidate struct {
	OrderID      string
	Order        broker.Order
	CurrentLimit float64
	LiveTopPrice float64
	NewLimit     float64
	ChasePct     float64 // signed move from original LTP (BUY +, SELL -)
	FilledQty    int
	Capped       bool
}

// planOpenOrderChase inspects OPEN orders against fresh quotes and builds
// collar-capped ModifyOrder candidates. Circuit-locked symbols (zero visible
// opposite-side depth) are skipped so we preserve queue priority instead of
// chasing into an empty book.
func planOpenOrderChase(
	placedByID map[string]broker.Order,
	statuses []kitecli.OrderStatus,
	freshQuotes map[string]kitecli.Quote,
	maxChasePct float64,
) []chaseCandidate {
	if maxChasePct <= 0 {
		maxChasePct = MaxChasePct
	}
	var out []chaseCandidate
	for _, s := range statuses {
		if !strings.EqualFold(s.Status, "OPEN") {
			continue
		}
		orig, ok := placedByID[s.OrderID]
		if !ok || orig.Ltp <= 0 {
			continue
		}
		key := orig.Exchange + ":" + orig.TradingSymbol
		q, ok := freshQuotes[key]
		if !ok {
			continue
		}

		isBuy := strings.EqualFold(orig.TransactionType, "BUY")
		side := q.Depth.Buy
		var liveTop float64
		if isBuy {
			side = q.Depth.Sell
		}
		if len(side) > 0 {
			var visQty int64
			for _, lvl := range side {
				if lvl.Price > 0 && lvl.Quantity > 0 {
					visQty += lvl.Quantity
				}
			}
			if visQty == 0 {
				// Circuit-locked / empty book: do not chase.
				continue
			}
			liveTop = side[0].Price
		}
		if liveTop <= 0 {
			liveTop = q.LastPrice
		}

		qCopy := q
		proposed := kitecli.MarketableLimitPrice(orig.TransactionType, orig.Ltp, &qCopy, 0, kitecli.DefaultMarketableBufferPct)
		if proposed <= 0 {
			continue
		}

		capped := false
		if isBuy {
			maxAllowed := math.Floor(orig.Ltp*(1.0+maxChasePct)*10.0+1e-9) / 10.0
			if proposed > maxAllowed {
				proposed = maxAllowed
				capped = true
			}
			if proposed <= s.Price {
				// Current limit is already at or above proposed marketable limit.
				continue
			}
		} else {
			minAllowed := math.Ceil(orig.Ltp*(1.0-maxChasePct)*10.0-1e-9) / 10.0
			if proposed < minAllowed {
				proposed = minAllowed
				capped = true
			}
			if proposed >= s.Price {
				continue
			}
		}

		chasePct := (proposed - orig.Ltp) / orig.Ltp * 100
		out = append(out, chaseCandidate{
			OrderID:      s.OrderID,
			Order:        orig,
			CurrentLimit: s.Price,
			LiveTopPrice: liveTop,
			NewLimit:     proposed,
			ChasePct:     chasePct,
			FilledQty:    s.FilledQuantity,
			Capped:       capped,
		})
	}
	return out
}

func promptAndModifyOpenOrders(
	ctx context.Context,
	cli *kitecli.Client,
	mod orderModifier,
	variety string,
	placedByID map[string]broker.Order,
	statuses []kitecli.OrderStatus,
	reader *bufio.Reader,
	currency string,
) []string {
	var openOrders []broker.Order
	for _, s := range statuses {
		if strings.EqualFold(s.Status, "OPEN") {
			if orig, ok := placedByID[s.OrderID]; ok {
				openOrders = append(openOrders, orig)
			}
		}
	}
	if len(openOrders) == 0 {
		return nil
	}

	freshQuotes := fetchFreshKiteQuotes(ctx, cli, openOrders)
	if len(freshQuotes) == 0 {
		return nil
	}
	candidates := planOpenOrderChase(placedByID, statuses, freshQuotes, MaxChasePct)
	if len(candidates) == 0 {
		return nil
	}

	fmt.Printf("\n--- Chase Once: Unfilled OPEN Order(s) (max collar %.2f%% from original LTP) ---\n", MaxChasePct*100)
	for _, c := range candidates {
		capTag := ""
		if c.Capped {
			capTag = " [CAPPED]"
		}
		sideLabel := "bid"
		if strings.EqualFold(c.Order.TransactionType, "BUY") {
			sideLabel = "ask"
		}
		fmt.Printf("  • %s %s (%s, %d/%d filled): limit %s%.2f → %s%.2f (live %s %s%.2f, %+.2f%% vs LTP)%s\n",
			strings.ToUpper(c.Order.TransactionType), c.Order.TradingSymbol, c.OrderID,
			c.FilledQty, c.Order.Quantity,
			currency, c.CurrentLimit, currency, c.NewLimit,
			sideLabel, currency, c.LiveTopPrice, c.ChasePct, capTag)
	}
	fmt.Printf("Modify %d open order(s) in place to chase fresh marketable limit? (y/n): ", len(candidates))
	input, _ := reader.ReadString('\n')
	if strings.ToLower(strings.TrimSpace(input)) != "y" {
		fmt.Println("Left open order(s) unchanged.")
		return nil
	}

	var logLines []string
	for _, c := range candidates {
		updated := c.Order
		updated.Price = c.NewLimit
		if _, err := mod.ModifyOrder(variety, c.OrderID, updated); err != nil {
			line := fmt.Sprintf("Error modifying OPEN %s order %s (%s): %v",
				strings.ToUpper(c.Order.TransactionType), c.OrderID, c.Order.TradingSymbol, err)
			fmt.Println(line)
			logLines = append(logLines, line)
		} else {
			line := fmt.Sprintf("Modified %s %s order %s for %s: %s%.2f → %s%.2f",
				strings.ToUpper(variety), strings.ToUpper(c.Order.TransactionType), c.OrderID,
				c.Order.TradingSymbol, currency, c.CurrentLimit, currency, c.NewLimit)
			fmt.Println(line)
			logLines = append(logLines, line)
		}
	}
	return logLines
}

func marketPath() string {
	mkt := strings.ToLower(broker.LoadMarketConfig().Market)
	if mkt == "us" {
		return "us"
	}
	return "india"
}

func executionOrdersDir() string {
	return config.ExecutionPath(marketPath(), "orders")
}

func executionErrorsDir() string {
	return config.ExecutionPath(marketPath(), "errors")
}

func SaveSuccessLog(snapshotText, logContent, nowStr string) {
	dir := executionOrdersDir()
	if err := os.MkdirAll(dir, 0755); err != nil {
		slog.Error("executor.log_dir_failed", "dir", dir, "err", err)
		return
	}
	filename := filepath.Join(dir, "Order_"+nowStr+".txt")
	content := snapshotText + "\n\nExecuting orders live...\n" + logContent + "\n"
	if err := os.WriteFile(filename, []byte(content), 0644); err != nil {
		slog.Error("executor.log_save_failed", "path", filename, "err", err)
	} else {
		slog.Info("executor.success_log_saved", "path", filename)
	}
}

func SaveErrorLog(snapshotText, logContent string, failedSpecs []FailedOrderSpec, nowStr string) string {
	dir := executionErrorsDir()
	if err := os.MkdirAll(dir, 0755); err != nil {
		slog.Error("executor.error_dir_failed", "dir", dir, "err", err)
		return ""
	}

	txtFilename := filepath.Join(dir, "Order_"+nowStr+".txt")
	txtContent := snapshotText + "\n\nExecuting orders live...\n" + logContent + "\n"
	_ = os.WriteFile(txtFilename, []byte(txtContent), 0644)

	jsonFilename := filepath.Join(dir, "Order_"+nowStr+".json")
	payload := RetryPayload{
		Timestamp:    nowStr,
		FailedOrders: failedSpecs,
	}
	bytes, err := json.MarshalIndent(payload, "", "  ")
	if err == nil {
		_ = os.WriteFile(jsonFilename, bytes, 0644)
	}

	slog.Warn("executor.error_log_saved", "txt", txtFilename, "json", jsonFilename, "failed_orders", len(failedSpecs))
	return jsonFilename
}

// FindLatestErrorPayload returns the path to the newest JSON payload file in execution/<market>/errors,
// falling back to execution/india/errors or legacy Error/ for backward compatibility.
func FindLatestErrorPayload() (string, error) {
	searchDirs := []string{
		executionErrorsDir(),
		filepath.Join("execution", "india", "errors"),
		"Error",
	}

	var jsonFiles []string
	seenDirs := make(map[string]bool)
	for _, dir := range searchDirs {
		if seenDirs[dir] {
			continue
		}
		seenDirs[dir] = true
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !e.IsDir() && strings.HasSuffix(e.Name(), ".json") && strings.HasPrefix(e.Name(), "Order_") {
				jsonFiles = append(jsonFiles, filepath.Join(dir, e.Name()))
			}
		}
	}
	if len(jsonFiles) == 0 {
		return "", fmt.Errorf("no pending JSON retry files found in execution errors")
	}
	sort.Strings(jsonFiles)
	return jsonFiles[len(jsonFiles)-1], nil
}

// ExecuteRetryPayload retries placing failed orders from a JSON retry payload file.
func ExecuteRetryPayload(jsonPath string, b broker.Broker, reader *bufio.Reader) {
	if jsonPath == "" {
		var err error
		jsonPath, err = FindLatestErrorPayload()
		if err != nil {
			slog.Error("executor.retry_payload_missing", "err", err)
			return
		}
	}

	data, err := os.ReadFile(jsonPath)
	if err != nil {
		slog.Error("executor.retry_file_read_failed", "path", jsonPath, "err", err)
		return
	}

	var payload RetryPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		slog.Error("executor.retry_payload_parse_failed", "path", jsonPath, "err", err)
		return
	}

	if len(payload.FailedOrders) == 0 {
		fmt.Println("No failed orders to retry in payload.")
		_ = os.Remove(jsonPath)
		return
	}

	fmt.Printf("\nRetrying %d failed order(s) from %s...\n", len(payload.FailedOrders), jsonPath)

	// Refresh real-time LTP quotes before retrying
	var tickers []string
	for _, fo := range payload.FailedOrders {
		exchange := fo.Exchange
		if exchange == "" {
			exchange = "NSE"
		}
		tickers = append(tickers, exchange+":"+fo.TradingSymbol)
	}

	quoteMap := make(map[string]float64)
	if b != nil && !b.IsMock() {
		if quotes, qerr := b.GetQuotes(tickers); qerr == nil {
			quoteMap = quotes
		}
	}
	if len(quoteMap) == 0 {
		ctx := context.Background()
		// Route the quote fallback through the datafetcher.Router so US tickers
		// would go to Schwab; these retry tickers are typically NSE (India), so
		// the Router forwards them to Yahoo. No Schwab client is wired here
		// (executor owns no credentials), so US tickers fall back to Yahoo too.
		router := datafetcher.NewRouter(nil)
		if rQuotes, err := router.FetchQuotes(ctx, tickers); err == nil {
			quoteMap = rQuotes
		}
	}

	mktCfg := broker.LoadMarketConfig()
	loc, err := time.LoadLocation(mktCfg.Timezone)
	if err != nil {
		loc = time.UTC
	}

	sort.SliceStable(payload.FailedOrders, func(i, j int) bool {
		if strings.ToUpper(payload.FailedOrders[i].TransactionType) == "SELL" && strings.ToUpper(payload.FailedOrders[j].TransactionType) != "SELL" {
			return true
		}
		return false
	})

	var remainingFailed []FailedOrderSpec
	var successLines []string

	for i, order := range payload.FailedOrders {
		if i > 0 {
			time.Sleep(200 * time.Millisecond) // Rate limiting throttle
		}

		exchange := order.Exchange
		if exchange == "" {
			exchange = "NSE"
		}
		key := exchange + ":" + order.TradingSymbol
		ltp := quoteMap[key]
		if ltp == 0 {
			ltp = order.Price
		}
		orderNow := time.Now().In(loc).Format("2006-01-02 15:04:05")

		bo := broker.Order{
			TradingSymbol:   order.TradingSymbol,
			Exchange:        order.Exchange,
			TransactionType: order.TransactionType,
			Quantity:        order.Quantity,
			Price:           order.Price,
			Product:         order.Product,
		}

		if order.IsGTT {
			triggerPrice, limitPrice := market.CalculateGTTParams(ltp, order.TransactionType)
			bo.TriggerPrice = triggerPrice
			bo.Price = limitPrice
			bo.Ltp = ltp

			res, perr := placeGTTWithRetry(b, bo)
			if perr != nil {
				order.ErrorReason = perr.Error()
				remainingFailed = append(remainingFailed, order)
				fmt.Printf("Retry Error placing GTT %s order for %s: %v\n", strings.ToUpper(order.TransactionType), order.TradingSymbol, perr)
			} else {
				line := fmt.Sprintf("Placed GTT %s order (Trigger ID: %d) for %d shares of %s (Trigger: %s%.2f, Limit: %s%.2f) at %s",
					strings.ToUpper(order.TransactionType), res.TriggerID, order.Quantity, order.TradingSymbol, mktCfg.Currency, triggerPrice, mktCfg.Currency, limitPrice, orderNow)
				successLines = append(successLines, line)
				fmt.Println(line)
			}
		} else {
			execPrice := math.Round(ltp*10.0) / 10.0
			bo.Price = execPrice
			bo.Ltp = ltp

			variety := order.OrderVariety
			if variety == "" {
				variety = "regular"
			}

			res, perr := placeOrderWithRetry(b, variety, bo)
			if perr != nil {
				order.ErrorReason = perr.Error()
				remainingFailed = append(remainingFailed, order)
				fmt.Printf("Retry Error placing %s %s order for %s: %v\n", strings.ToUpper(variety), strings.ToUpper(order.TransactionType), order.TradingSymbol, perr)
			} else {
				line := fmt.Sprintf("Placed %s %s order %s for %d shares of %s @ %s%.2f at %s",
					strings.ToUpper(variety), strings.ToUpper(order.TransactionType), res.OrderID, order.Quantity, order.TradingSymbol, mktCfg.Currency, execPrice, orderNow)
				successLines = append(successLines, line)
				fmt.Println(line)
			}
		}
	}

	retryNowStr := time.Now().Format("060102_150405")

	if len(successLines) > 0 {
		SaveSuccessLog("RETRY ORDER EXECUTION:", strings.Join(successLines, "\n"), retryNowStr)
	}

	if len(remainingFailed) == 0 {
		// All retried orders succeeded! Remove temp JSON file.
		_ = os.Remove(jsonPath)
		fmt.Printf("\nAll failed orders successfully placed! Removed temporary retry file %s\n", jsonPath)
	} else {
		// Update JSON payload with remaining failed specs
		payload.FailedOrders = remainingFailed
		payload.Timestamp = retryNowStr
		bytes, _ := json.MarshalIndent(payload, "", "  ")
		_ = os.WriteFile(jsonPath, bytes, 0644)
		fmt.Printf("\nRetry complete. %d order(s) still remaining in %s\n", len(remainingFailed), jsonPath)
	}
}

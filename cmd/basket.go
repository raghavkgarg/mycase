package cmd

import (
	"bufio"
	"context"
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/urfave/cli/v3"

	"github.com/raghavkgarg/mycase/pkg/broker"
	"github.com/raghavkgarg/mycase/pkg/cache"
	"github.com/raghavkgarg/mycase/pkg/config"
	"github.com/raghavkgarg/mycase/pkg/costs"
	"github.com/raghavkgarg/mycase/pkg/csvloader"
	"github.com/raghavkgarg/mycase/pkg/datafetcher"
	"github.com/raghavkgarg/mycase/pkg/executor"
	"github.com/raghavkgarg/mycase/pkg/kitecli"
	"github.com/raghavkgarg/mycase/pkg/optimizer"
	"github.com/raghavkgarg/mycase/pkg/printer"
	"github.com/raghavkgarg/mycase/pkg/render"
	"github.com/raghavkgarg/mycase/pkg/stockpicker"
	"github.com/raghavkgarg/mycase/pkg/tax"
)

var BasketCommand = &cli.Command{
	Name:  "basket",
	Usage: "Execute or preview basket orders",
	Flags: []cli.Flag{
		&cli.BoolFlag{Name: "live", Usage: "Use live broker API (default: dry-run mock mode)"},
		&cli.StringFlag{Name: "file", Value: "", Usage: "Path to basket CSV file (default: <data>/basket.csv)"},
		&cli.StringFlag{Name: "broker", Usage: "Broker to use: zerodha, schwab (default from config/defaults.json)"},
		&cli.BoolFlag{Name: "tax-optimize", Usage: "Sequence orders to maximize tax-loss harvesting (US; requires 'mycase tax import')"},
		&cli.StringFlag{Name: "shares", Usage: "Shared symbol holding overrides, e.g. 'LIQUIDCASE:0' or 'LIQUIDCASE:318'"},
		&cli.BoolFlag{Name: "yes", Aliases: []string{"y"}, Usage: "Accept default option for shared holdings without prompting"},
	},
	Action: func(ctx context.Context, c *cli.Command) error {
		filename := c.String("file")
		if filename == "" {
			if arg := c.Args().Get(0); arg != "" {
				filename = resolveBasketFile(arg)
			} else {
				filename = config.DataPath("basket.csv")
			}
		} else {
			filename = resolveBasketFile(filename)
		}
		return runBasketWithParams(ctx, c.Bool("live"), filename, c.Bool("tax-optimize"), c.String("shares"), c.Bool("yes"), c.String("broker"))
	},
}

func runBasketWithParams(ctx context.Context, liveMode bool, basketFilename string, taxOptimize bool, sharesFlag string, autoYes bool, brokerOverride ...string) error {
	mktCfg := broker.LoadMarketConfig()
	if stockpicker.IsUSIndex(basketFilename) {
		mktCfg = broker.MarketConfigForName("us")
	}

	mode := "DRY RUN / MOCK MODE"
	if liveMode {
		mode = "LIVE MODE"
	}
	render.Banner(os.Stdout, fmt.Sprintf("Go Mycase Basket Engine [%s]", mode))
	fmt.Printf("Loading basket configuration: %s\n", basketFilename)

	brokerName := ""
	if len(brokerOverride) > 0 && brokerOverride[0] != "" {
		brokerName = brokerOverride[0]
	} else {
		defaults := config.LoadUserDefaults(defaultsPath())
		brokerName = defaults.Broker
		if brokerName == "" {
			brokerName = "zerodha"
		}
		// If basket is Indian market but default broker is schwab, automatically use zerodha
		if !stockpicker.IsUSIndex(basketFilename) && brokerName == "schwab" {
			brokerName = "zerodha"
		}
	}

	b, err := newBrokerByName(brokerName, liveMode)
	if err != nil {
		return fmt.Errorf("creating broker: %w", err)
	}

	basket, basketKeys, err := csvloader.LoadBasketCSV(basketFilename)
	if err != nil {
		return fmt.Errorf("loading basket config: %w", err)
	}

	if stockpicker.IsUSIndex(basketFilename) && brokerName != "schwab" {
		fmt.Printf("\n[Basket Engine] US market portfolio detected (%s). Configure broker=schwab in config/defaults.json for US execution.\n", basketFilename)
		return nil
	}

	fmt.Println("\nSelect an action:")
	fmt.Println("1. Fresh Buy (Invest dynamic amount)")
	fmt.Println("2. Rebalance (Align holdings to target weights)")
	fmt.Println("3. Exit")
	fmt.Print("Enter choice (1-3): ")

	reader := bufio.NewReader(os.Stdin)
	choiceInput, _ := reader.ReadString('\n')
	choice := strings.TrimSpace(choiceInput)

	if choice == "3" || choice == "" {
		fmt.Println("Exiting...")
		return nil
	}

	quoteData, currentHoldings, holdingDetails, err := datafetcher.FetchMarketData(ctx, b, basketKeys)
	if err != nil {
		return fmt.Errorf("fetching market data: %w", err)
	}

	sharedBuyOverrides, currentThemeName, err := reconcileSharedHoldings(
		ctx, basketFilename, basketKeys, basket, quoteData, currentHoldings, reader, sharesFlag, autoYes,
	)
	if err != nil {
		fmt.Printf("Warning: error reconciling shared holdings: %v\n", err)
	}

	var basketOrders []broker.Order
	var finalQuantities []int
	var printedPreview bool
	var snapshotText string
	var totalTargetValue float64

	if choice == "1" {
		fmt.Printf("Enter total investment amount in %s: ", mktCfg.Currency)
		amtInput, _ := reader.ReadString('\n')
		amtStr := strings.TrimSpace(amtInput)
		if amtStr == "" {
			fmt.Println("No amount entered. Exiting...")
			return nil
		}
		totalInvestment, err := strconv.ParseFloat(amtStr, 64)
		if err != nil {
			return fmt.Errorf("invalid amount: %w", err)
		}

		for {
			basketOrders = nil
			rawQuantities := optimizer.OptimizeFreshBuy(basketKeys, basket, quoteData, currentHoldings, totalInvestment)

			for i, inst := range basketKeys {
				parts := strings.Split(inst, ":")
				symbol := parts[len(parts)-1]
				exchange := broker.ExchangeFromTicker(inst, mktCfg.Exchange)
				ltp := quoteData[inst]

				currentQty := currentHoldings[symbol]
				finalQty := rawQuantities[i]
				diff := finalQty - currentQty

				orderSymbol := symbol
				if hd, ok := holdingDetails[symbol]; ok && hd.TradingSymbol != "" {
					orderSymbol = hd.TradingSymbol
				}

				if diff > 0 {
					bufferPrice := ltp + 2.0
					roundedPrice := math.Round(bufferPrice*10.0) / 10.0
					basketOrders = append(basketOrders, broker.Order{
						TradingSymbol:   orderSymbol,
						Exchange:        exchange,
						TransactionType: "BUY",
						Quantity:        diff,
						OrderType:       "LIMIT",
						Product:         broker.DeliveryProduct(exchange),
						Ltp:             ltp,
						Price:           roundedPrice,
					})
				} else if diff < 0 {
					bufferPrice := ltp - 2.0
					roundedPrice := math.Round(bufferPrice*10.0) / 10.0
					basketOrders = append(basketOrders, broker.Order{
						TradingSymbol:   orderSymbol,
						Exchange:        exchange,
						TransactionType: "SELL",
						Quantity:        int(math.Abs(float64(diff))),
						OrderType:       "LIMIT",
						Product:         broker.DeliveryProduct(exchange),
						Ltp:             ltp,
						Price:           roundedPrice,
					})
				}
			}

			finalQuantities = rawQuantities
			snapshotText = printer.PrintPreviewTable(basketKeys, basket, quoteData, currentHoldings, finalQuantities, holdingDetails)
			printedPreview = true

			fmt.Print("\nEnter a new investment amount to recalculate (or press Enter to proceed to execution): ")
			adjustInput, _ := reader.ReadString('\n')
			adjustStr := strings.TrimSpace(adjustInput)
			if adjustStr == "" {
				break
			}
			newAmt, err := strconv.ParseFloat(adjustStr, 64)
			if err != nil {
				fmt.Printf("Invalid amount: %v\n", err)
				break
			}
			totalInvestment = newAmt
		}

	} else if choice == "2" {
		var totalCurrentPortfolioValue float64
		for _, inst := range basketKeys {
			parts := strings.Split(inst, ":")
			symbol := parts[len(parts)-1]
			totalCurrentPortfolioValue += float64(currentHoldings[symbol]) * quoteData[inst]
		}
		fmt.Printf("Total Current Basket Portfolio Value: %s%.2f\n", mktCfg.Currency, totalCurrentPortfolioValue)

		fmt.Printf("Enter fresh cash/investment to add during rebalance (press Enter for %s0): ", mktCfg.Currency)
		freshInput, _ := reader.ReadString('\n')
		freshStr := strings.TrimSpace(freshInput)
		var freshMoney float64
		if freshStr != "" {
			freshMoney, err = strconv.ParseFloat(freshStr, 64)
			if err != nil {
				fmt.Printf("Invalid amount: %v. Assuming %s0.\n", err, mktCfg.Currency)
				freshMoney = 0
			}
		}

		totalTargetValue = totalCurrentPortfolioValue + freshMoney
		fmt.Printf("Target Portfolio Value (Current + Fresh Cash): %s%.2f\n", mktCfg.Currency, totalTargetValue)

		for _, inst := range basketKeys {
			parts := strings.Split(inst, ":")
			symbol := parts[len(parts)-1]
			exchange := broker.ExchangeFromTicker(inst, mktCfg.Exchange)
			targetWeight := basket[inst]
			ltp := quoteData[inst]
			currentQty := currentHoldings[symbol]

			targetAllocation := totalTargetValue * targetWeight
			targetQty := int(targetAllocation/ltp + 0.5)
			if buyQty, isShared := sharedBuyOverrides[symbol]; isShared {
				targetQty = currentQty + buyQty
			}
			finalQuantities = append(finalQuantities, targetQty)

			diff := targetQty - currentQty
			if diff != 0 {
				var txType string
				var bufferPrice float64
				if diff > 0 {
					txType = "BUY"
					bufferPrice = ltp + 2.0
				} else {
					txType = "SELL"
					bufferPrice = ltp - 2.0
				}
				roundedPrice := math.Round(bufferPrice*10.0) / 10.0
				orderSymbol := symbol
				if hd, ok := holdingDetails[symbol]; ok && hd.TradingSymbol != "" {
					orderSymbol = hd.TradingSymbol
				}
				basketOrders = append(basketOrders, broker.Order{
					TradingSymbol:   orderSymbol,
					Exchange:        exchange,
					TransactionType: txType,
					Quantity:        int(math.Abs(float64(diff))),
					OrderType:       "LIMIT",
					Product:         broker.DeliveryProduct(exchange),
					Ltp:             ltp,
					Price:           roundedPrice,
				})
			}
		}
	}

	basketOrders = applyTransactionFilters(basketOrders, quoteData, b, basket)

	if taxOptimize {
		basketOrders = applyTaxOptimization(ctx, basketOrders, quoteData)
	}

	executed := executor.ExecuteBasketOrders(
		basketOrders, quoteData, currentHoldings, finalQuantities,
		basketKeys, basket, b, printedPreview, snapshotText, reader, holdingDetails,
	)
	if executed && currentThemeName != "" && (choice == "1" || choice == "2") {
		recordPostExecutionState(ctx, currentThemeName, basketKeys, basket, quoteData, currentHoldings, finalQuantities, totalTargetValue)
	}
	return nil
}

// applyTaxOptimization reorders orders to harvest losses first and flags
// wash-sale risks, using the FIFO lots stored by 'mycase tax import'. It is a
// US-only optimization; if no lots are available it is a no-op with a hint.
func applyTaxOptimization(ctx context.Context, orders []broker.Order, quotes map[string]float64) []broker.Order {
	if len(orders) == 0 {
		return orders
	}
	if !broker.IsUSBroker(broker.BrokerName()) {
		fmt.Println("\n[tax-optimize] Skipped: tax-loss harvesting applies to US portfolios only.")
		return orders
	}

	db := cache.GetDB()
	if db == nil {
		fmt.Println("\n[tax-optimize] Skipped: DuckDB cache unavailable.")
		return orders
	}

	store := tax.NewStore(db.Conn())
	openLots, err := store.GetOpenLots(ctx)
	if err != nil || len(openLots) == 0 {
		fmt.Println("\n[tax-optimize] Skipped: no tax lots found. Run 'mycase tax import --broker schwab' first.")
		return orders
	}

	recentBuys, _ := store.LatestBuyDates(ctx)

	plan := tax.TaxOptimizeOrders(orders, quotes, tax.SequenceParams{
		OpenLots:   openLots,
		RecentBuys: recentBuys,
	})

	fmt.Println("\n--- Tax-Loss Harvesting Optimization ---")
	if len(plan.HarvestSells) > 0 {
		fmt.Printf("  Harvesting losses on: %s\n", strings.Join(plan.HarvestSells, ", "))
		fmt.Printf("  Estimated federal tax saving: $%.2f\n", plan.EstTaxSaving)
		fmt.Println("  Orders resequenced: loss-sells → gain-sells → buys.")
	} else {
		fmt.Println("  No harvestable losses in this batch.")
	}
	for _, w := range plan.WashSaleWarnings {
		fmt.Printf("  ⚠️  WASH SALE: %s — %s\n", w.Ticker, w.Note)
	}

	return plan.Orders
}

// applyTransactionFilters runs the micro-transaction cost filter and prints
// STCG/LTCG tax warnings for any SELL orders. Returns the filtered order list.
func applyTransactionFilters(
	orders []broker.Order,
	quotes map[string]float64,
	b broker.Broker,
	basket map[string]float64,
) []broker.Order {
	if len(orders) == 0 {
		return orders
	}

	mktCfg := broker.LoadMarketConfig()
	costModel := broker.CostModelForBroker(broker.BrokerName())

	const microTxThreshold = 0.005 // 0.5% cost-to-value threshold

	kept, filtered := optimizer.FilterMicroTransactionsWithExits(orders, quotes, costModel, microTxThreshold, basket)

	if len(filtered) > 0 {
		fmt.Printf("\n--- Micro-Transaction Filter (cost > %.1f%% of trade value) ---\n", microTxThreshold*100)
		for _, o := range filtered {
			price := o.Price
			if price <= 0 {
				price = quotes[o.Exchange+":"+o.TradingSymbol]
			}
			bd := costModel.Calculate(o.TransactionType, o.Quantity, price)
			fmt.Printf("  SKIPPED %s %s × %d  trade=%s%.0f  costs=%s%.2f (%.2f%%)\n",
				o.TransactionType, o.TradingSymbol, o.Quantity,
				mktCfg.Currency, bd.TradeValue, mktCfg.Currency, bd.Total, bd.CostRatio*100)
		}
	}

	printCostSummary(kept, quotes, costModel, mktCfg)
	printTaxWarnings(kept, b, mktCfg)
	printPreTradeLiquidityWarnings(context.Background(), kept)

	return kept
}

// printPreTradeLiquidityWarnings uses optional kite-cli 5-level depth + circuit
// limits to emit non-blocking warnings for Indian equity orders before execution.
// Silently skipped for US brokers or when kite-cli is unavailable/logged out.
func printPreTradeLiquidityWarnings(ctx context.Context, orders []broker.Order) {
	if len(orders) == 0 || broker.IsUSBroker(broker.BrokerName()) {
		return
	}
	cli := kitecli.NewClient()
	if !cli.Available() {
		return
	}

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
		return
	}

	var lines []string
	for _, o := range orders {
		k := o.Exchange + ":" + o.TradingSymbol
		q, ok := quotes[k]
		if !ok {
			continue
		}
		for _, w := range kitecli.CheckOrderLiquidity(o.TransactionType, o.Quantity, q) {
			lines = append(lines, fmt.Sprintf("  ⚠ %s: %s", k, w))
		}
	}
	if len(lines) > 0 {
		fmt.Println("\n--- Pre-Trade Depth / Circuit Warnings (kite-cli) ---")
		for _, line := range lines {
			fmt.Println(line)
		}
	}
}

// printCostSummary shows estimated transaction costs for the orders that will execute.
func printCostSummary(orders []broker.Order, quotes map[string]float64, costModel costs.CostModel, mktCfg broker.MarketConfig) {
	if len(orders) == 0 {
		return
	}
	var totalCosts, totalValue float64
	for _, o := range orders {
		price := o.Price
		if price <= 0 {
			price = quotes[o.Exchange+":"+o.TradingSymbol]
		}
		bd := costModel.Calculate(o.TransactionType, o.Quantity, price)
		totalCosts += bd.Total
		totalValue += bd.TradeValue
	}
	if totalValue > 0 {
		fmt.Printf("\nEstimated transaction costs: %s%.2f on %s%.0f traded (%.3f%%)\n",
			mktCfg.Currency, totalCosts, mktCfg.Currency, totalValue, (totalCosts/totalValue)*100)
	}
}

// printTaxWarnings fetches holdings and prints tax warnings for SELL orders.
func printTaxWarnings(orders []broker.Order, b broker.Broker, mktCfg broker.MarketConfig) {
	var sells []broker.Order
	for _, o := range orders {
		if o.TransactionType == "SELL" {
			sells = append(sells, o)
		}
	}
	if len(sells) == 0 {
		return
	}

	holdings, err := b.GetHoldings()
	holdingMap := make(map[string]broker.Holding, len(holdings))
	if err == nil {
		for _, h := range holdings {
			holdingMap[h.TradingSymbol] = h
		}
	}

	if broker.IsUSBroker(broker.BrokerName()) {
		fmt.Println("\n--- Tax Warning (US Federal) ---")

		// Enrich with real purchase dates + wash-sale flags from stored lots.
		var openLots map[string][]tax.Lot
		var recentBuys map[string]time.Time
		if db := cache.GetDB(); db != nil {
			store := tax.NewStore(db.Conn())
			openLots, _ = store.GetOpenLots(context.Background())
			recentBuys, _ = store.LatestBuyDates(context.Background())
		}

		for _, o := range sells {
			h := holdingMap[o.TradingSymbol]
			price := o.Price
			if price <= 0 {
				price = o.Ltp
			}

			key := o.Exchange + ":" + o.TradingSymbol
			purchaseDate, costBasis := oldestLotBasis(openLots, key, h.AveragePrice)
			washRisk := false
			if bd, ok := recentBuys[key]; ok && !bd.IsZero() {
				washRisk = int(time.Since(bd).Hours()/24) <= costs.USWashSaleDays
			}

			w := costs.ClassifyUSSell(o.TradingSymbol, o.Quantity, price, costBasis, purchaseDate, washRisk)
			fmt.Println(" ", w.Note)
			if w.EstimatedGain > 0 && w.EstimatedTax > 0 {
				fmt.Printf("    Estimated gain: %s%.0f  |  Estimated tax: %s%.0f\n", mktCfg.Currency, w.EstimatedGain, mktCfg.Currency, w.EstimatedTax)
			} else if w.EstimatedGain != 0 {
				fmt.Printf("    Estimated gain: %s%.0f\n", mktCfg.Currency, w.EstimatedGain)
			}
		}
	} else {
		fmt.Println("\n--- Tax Warning (Finance Act 2024) ---")
		for _, o := range sells {
			h := holdingMap[o.TradingSymbol]
			price := o.Price
			if price <= 0 {
				price = o.Ltp
			}
			w := costs.ClassifySell(o.TradingSymbol, o.Quantity, price, h.AveragePrice, time.Time{})
			fmt.Println(" ", w.Note)
			if w.EstimatedGain > 0 && w.EstimatedTax > 0 {
				fmt.Printf("    Estimated gain: %s%.0f  |  Estimated tax: %s%.0f\n", mktCfg.Currency, w.EstimatedGain, mktCfg.Currency, w.EstimatedTax)
			} else if w.EstimatedGain > 0 {
				fmt.Printf("    Estimated gain: %s%.0f\n", mktCfg.Currency, w.EstimatedGain)
			}
		}
	}
}

func cleanBasketArg(arg string) string {
	for strings.HasPrefix(arg, "-") {
		arg = arg[1:]
	}
	return strings.TrimSpace(arg)
}

func resolveBasketFile(arg string) string {
	cleaned := cleanBasketArg(arg)
	if cleaned == "" {
		return ""
	}
	if _, err := os.Stat(cleaned); err == nil {
		return cleaned
	}
	trimmed := strings.TrimPrefix(cleaned, "data/")
	if _, err := os.Stat(config.DataPath(trimmed)); err == nil {
		return config.DataPath(trimmed)
	}
	if strings.HasSuffix(trimmed, ".csv") {
		return config.DataPath(trimmed)
	}
	return config.DataPath(trimmed + ".csv")
}

// oldestLotBasis returns the acquisition date and cost-per-share of the oldest
// open lot for a ticker (FIFO — the lot that would be sold first). Falls back
// to a zero date and the broker's blended average price when no lots exist.
func oldestLotBasis(openLots map[string][]tax.Lot, key string, fallbackAvg float64) (time.Time, float64) {
	lots := openLots[key]
	if len(lots) == 0 {
		return time.Time{}, fallbackAvg
	}
	// GetOpenLots returns lots oldest-first per ticker.
	oldest := lots[0]
	return oldest.AcquiredAt, oldest.CostPerShare
}

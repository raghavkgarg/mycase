package kitecli

import (
	"fmt"
	"math"
	"strings"
)

// CircuitProximityPct is the distance from upper/lower circuit limit (0.5%)
// at which CheckOrderLiquidity emits a near-circuit warning.
const CircuitProximityPct = 0.005

// DefaultMarketableBufferPct is the small buffer (0.5%) applied on top of live
// top-of-book best ask (BUY) or below best bid (SELL) so LIMIT orders execute
// immediately with price-improvement while capping slippage.
const DefaultMarketableBufferPct = 0.005

// defaultTickSize is used when no positive tick size is supplied.
const defaultTickSize = 0.10

func roundPriceToTick(price, tickSize float64) float64 {
	if tickSize <= 0 {
		tickSize = defaultTickSize
	}
	rounded := math.Round(price/tickSize) * tickSize
	return math.Round(rounded*1e6) / 1e6
}

// MarketableLimitPrice computes a collar-protected marketable LIMIT price from
// live top-of-book depth (or LTP fallback), clamped within circuit limits and
// rounded to tickSize (defaulting to 0.10 when tickSize <= 0).
//
// For BUY:  base = bestAsk (if available) else quote.LastPrice else fallbackLTP
//           limit = min(base * (1 + bufferPct), upperCircuit)
// For SELL: base = bestBid (if available) else quote.LastPrice else fallbackLTP
//           limit = max(base * (1 - bufferPct), lowerCircuit)
func MarketableLimitPrice(txType string, fallbackLTP float64, q *Quote, tickSize, bufferPct float64) float64 {
	isBuy := strings.EqualFold(txType, "BUY")
	if bufferPct < 0 {
		bufferPct = DefaultMarketableBufferPct
	}

	base := fallbackLTP
	var lc, uc float64
	if q != nil {
		lc = q.LowerCircuitLimit
		uc = q.UpperCircuitLimit
		if q.LastPrice > 0 {
			base = q.LastPrice
		}
		if isBuy && len(q.Depth.Sell) > 0 && q.Depth.Sell[0].Price > 0 {
			base = q.Depth.Sell[0].Price
		} else if !isBuy && len(q.Depth.Buy) > 0 && q.Depth.Buy[0].Price > 0 {
			base = q.Depth.Buy[0].Price
		}
	}
	if base <= 0 {
		return 0
	}

	var limit float64
	if isBuy {
		limit = base * (1.0 + bufferPct)
		if uc > 0 && limit > uc {
			limit = uc
		}
	} else {
		limit = base * (1.0 - bufferPct)
		if lc > 0 && limit < lc {
			limit = lc
		}
	}
	return roundPriceToTick(limit, tickSize)
}

// CheckOrderLiquidity inspects a Quote (5-level depth + circuit limits) for an
// order of txType ("BUY" or "SELL") and quantity qty, returning human-readable
// non-blocking warnings. An empty slice means no issues detected.
func CheckOrderLiquidity(txType string, qty int, q Quote) []string {
	if qty <= 0 || q.LastPrice <= 0 {
		return nil
	}
	isBuy := strings.EqualFold(txType, "BUY")
	var warnings []string

	if isBuy && q.UpperCircuitLimit > 0 && q.LastPrice >= q.UpperCircuitLimit*(1.0-CircuitProximityPct) {
		warnings = append(warnings, fmt.Sprintf(
			"BUY near/at upper circuit (LTP %.2f vs UC %.2f)", q.LastPrice, q.UpperCircuitLimit,
		))
	}
	if !isBuy && q.LowerCircuitLimit > 0 && q.LastPrice <= q.LowerCircuitLimit*(1.0+CircuitProximityPct) {
		warnings = append(warnings, fmt.Sprintf(
			"SELL near/at lower circuit (LTP %.2f vs LC %.2f)", q.LastPrice, q.LowerCircuitLimit,
		))
	}

	// For a BUY we lift sell depth; for a SELL we hit buy depth.
	side := q.Depth.Buy
	sideName := "bid"
	if isBuy {
		side = q.Depth.Sell
		sideName = "ask"
	}

	var visibleQty int64
	for _, lvl := range side {
		if lvl.Price > 0 && lvl.Quantity > 0 {
			visibleQty += lvl.Quantity
		}
	}

	if len(side) > 0 && visibleQty == 0 {
		warnings = append(warnings, fmt.Sprintf(
			"no visible %s depth in top %d levels (possible circuit lock / illiquid)", sideName, len(side),
		))
	} else if visibleQty > 0 && visibleQty < int64(qty) {
		warnings = append(warnings, fmt.Sprintf(
			"order qty %d exceeds visible top-%d %s depth (%d)", qty, len(side), sideName, visibleQty,
		))
	}

	return warnings
}

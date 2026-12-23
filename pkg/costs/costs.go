package costs

// Transaction cost constants for Indian equity delivery.
// STT, Stamp Duty, SEBI, Exchange Turnover, and GST rates match live Zerodha
// `kite margins charges` output; DP charge is CDSL rate (billed separately).
const (
	STTBuyRate           = 0.001     // 0.1% of buy trade value
	STTSellRate          = 0.001     // 0.1% of sell trade value
	StampDutyBuyRate     = 0.00015   // 0.015% of buy trade value (sell: nil)
	ExchangeTurnoverRate = 0.0000307 // 0.00307% NSE equity delivery (verified via kite-cli)
	SEBIRate             = 0.000001  // 0.0001% of trade value (both sides)
	GSTRate              = 0.18      // 18% GST on brokerage + exchange turnover + SEBI
	DPChargePerISIN      = 15.05     // ₹15.05 flat per ISIN per sell day (Zerodha CDSL rate)
)

// DefaultZerodha is a zero-brokerage CostModel for Zerodha equity delivery.
var DefaultZerodha = CostModel{Brokerage: 0}

// CostModel holds configurable per-order parameters.
type CostModel struct {
	Brokerage float64 // per-order flat brokerage in ₹; Zerodha CNC = 0
}

// CostBreakdown holds the per-component breakdown for a single order.
type CostBreakdown struct {
	STT        float64
	StampDuty  float64
	Exchange   float64
	DP         float64
	Brokerage  float64
	SEBI       float64
	GST        float64
	Total      float64
	TradeValue float64
	CostRatio  float64 // Total / TradeValue; 0 when TradeValue == 0
}

// Calculate returns the cost breakdown for an equity delivery order.
// txType must be "BUY" or "SELL" (case-insensitive). qty × price = trade value.
func (m CostModel) Calculate(txType string, qty int, price float64) CostBreakdown {
	tradeValue := float64(qty) * price
	if tradeValue <= 0 {
		return CostBreakdown{}
	}

	var bd CostBreakdown
	bd.TradeValue = tradeValue
	bd.Brokerage = m.Brokerage
	bd.Exchange = ExchangeTurnoverRate * tradeValue
	bd.SEBI = SEBIRate * tradeValue
	bd.GST = GSTRate * (bd.Brokerage + bd.Exchange + bd.SEBI)

	isSell := len(txType) > 0 && (txType[0] == 'S' || txType[0] == 's')
	if isSell {
		bd.STT = STTSellRate * tradeValue
		bd.DP = DPChargePerISIN
	} else {
		bd.STT = STTBuyRate * tradeValue
		bd.StampDuty = StampDutyBuyRate * tradeValue
	}

	bd.Total = bd.STT + bd.StampDuty + bd.Exchange + bd.DP + bd.Brokerage + bd.SEBI + bd.GST
	bd.CostRatio = bd.Total / tradeValue
	return bd
}

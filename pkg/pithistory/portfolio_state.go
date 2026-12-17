package pithistory

import (
	"fmt"
	"math"
	"sort"
	"strings"
)

// MaxStocksPerSector is the live paper-ledger sector slot cap (OPEN + OPEN_PENDING, excluding EXIT_PENDING).
const MaxStocksPerSector = 3

// CanonicalHolding represents a single open or pending T+1 position in the unified portfolio book.
type CanonicalHolding struct {
	Ticker            string
	Sector            string
	Status            string // OPEN, OPEN_PENDING
	MarketValueINR    float64
	AllocatedCapINR   float64
	BookWeightPct     float64 // MarketValue (or AllocatedCap if pending) / TotalEquity * 100
	ProFormaWeightPct float64 // Accounts for 50% trim when DilutePending == true
	EffScore          float64
	DaysHeld          int
	UnrealizedRetPct  float64
	DilutePending     bool
	IsPending         bool
}

// CanonicalSectorExposure summarizes active + pending exposure per sector.
type CanonicalSectorExposure struct {
	Sector       string
	ActiveCount  int
	PendingCount int
	TotalCount   int
	ActiveWt     float64 // Sum of OPEN BookWeightPct in sector
	PendingWt    float64 // Sum of OPEN_PENDING BookWeightPct in sector
	ProFormaWt   float64 // Pro-forma weight (applying 50% trim on DilutePending positions)
}

// CanonicalPortfolioState is the single source of truth for live/paper portfolio state
// consumed by §A1, §A2, B.0.0, §C4, §C5, and Part E (synthesis_facts).
type CanonicalPortfolioState struct {
	AsOfDate         string
	FromPaperLedger  bool
	TotalEquityINR   float64
	InvestedINR      float64
	PendingINR       float64
	CashBalanceINR   float64
	FreeCashINR      float64 // max(0, CashBalanceINR - PendingINR)
	InvestedPct      float64
	PendingPct       float64
	FreeCashPct      float64
	TotalDeployedPct float64 // InvestedPct + PendingPct (clamped so TotalDeployedPct + FreeCashPct == 100.0)
	OpenCount        int
	PendingCount     int
	ActiveTotal      int // OpenCount + PendingCount
	Holdings         []CanonicalHolding
	ByTicker         map[string]CanonicalHolding
	BySector         map[string]CanonicalSectorExposure
}

// BuildCanonicalPortfolioState constructs the unified portfolio state from PaperLedgerSummary,
// falling back cleanly to ExecutiveSummaryReport when the paper ledger is unavailable.
func BuildCanonicalPortfolioState(asOfDate string, paperLedger *PaperLedgerSummary, execReport *ExecutiveSummaryReport) *CanonicalPortfolioState {
	state := &CanonicalPortfolioState{
		AsOfDate: asOfDate,
		ByTicker: make(map[string]CanonicalHolding),
		BySector: make(map[string]CanonicalSectorExposure),
	}

	if paperLedger != nil && paperLedger.TotalEquity > 0 {
		state.FromPaperLedger = true
		state.TotalEquityINR = paperLedger.TotalEquity
		state.InvestedINR = paperLedger.InvestedMarketValue
		state.CashBalanceINR = paperLedger.CashBalance

		var pendingCap float64
		for _, p := range paperLedger.OpenPositions {
			if p.Status == PaperStatusOpenPending {
				pendingCap += p.AllocatedCapital
			}
		}
		state.PendingINR = pendingCap
		state.FreeCashINR = math.Max(0.0, paperLedger.CashBalance-pendingCap)

		state.InvestedPct = (state.InvestedINR / state.TotalEquityINR) * 100.0
		state.PendingPct = (state.PendingINR / state.TotalEquityINR) * 100.0
		state.FreeCashPct = math.Min(100.0, math.Max(0.0, (state.FreeCashINR/state.TotalEquityINR)*100.0))
		state.TotalDeployedPct = math.Max(0.0, 100.0-state.FreeCashPct)

		// Map latest EffScore from TodayActions if available
		actionScore := make(map[string]float64, len(paperLedger.TodayActions))
		for _, a := range paperLedger.TodayActions {
			if a.EffScore > 0 {
				actionScore[a.Ticker] = a.EffScore
			}
		}

		for _, p := range paperLedger.OpenPositions {
			isPending := p.Status == PaperStatusOpenPending
			mv := p.CurrPrice * p.Shares
			if isPending {
				mv = p.AllocatedCapital
				state.PendingCount++
			} else {
				state.OpenCount++
			}
			wt := (mv / state.TotalEquityINR) * 100.0
			pfWt := wt
			if !isPending && p.DilutePending {
				pfWt = wt * 0.5
			}
			eff := p.CurrEffScore
			if eff <= 0 {
				if s, ok := actionScore[p.Ticker]; ok && s > 0 {
					eff = s
				}
			}
			if eff <= 0 {
				eff = p.EntryEffScore
			}
			h := CanonicalHolding{
				Ticker:            p.Ticker,
				Sector:            strings.TrimSpace(p.Sector),
				Status:            p.Status,
				MarketValueINR:    mv,
				AllocatedCapINR:   p.AllocatedCapital,
				BookWeightPct:     wt,
				ProFormaWeightPct: pfWt,
				EffScore:          eff,
				DaysHeld:          p.DaysHeld,
				UnrealizedRetPct:  p.UnrealizedRetPct,
				DilutePending:     p.DilutePending,
				IsPending:         isPending,
			}
			state.Holdings = append(state.Holdings, h)
			state.ByTicker[h.Ticker] = h

			secKey := normalizeSectorKey(h.Sector)
			if secKey != "" {
				exp := state.BySector[secKey]
				if exp.Sector == "" {
					exp.Sector = h.Sector
				}
				if isPending {
					exp.PendingCount++
					exp.PendingWt += wt
				} else {
					exp.ActiveCount++
					exp.ActiveWt += wt
				}
				exp.TotalCount = exp.ActiveCount + exp.PendingCount
				exp.ProFormaWt += pfWt
				state.BySector[secKey] = exp
			}
		}
		state.ActiveTotal = state.OpenCount + state.PendingCount
		sortCanonicalHoldings(state.Holdings)
		return state
	}

	// Fallback path: derive from ExecutiveSummaryReport when PaperLedgerSummary is nil/empty.
	if execReport != nil {
		if state.AsOfDate == "" {
			state.AsOfDate = execReport.AsOfDate
		}
		var totalWt float64
		for _, item := range execReport.ActiveHoldingItems {
			wt := item.Weight * 100.0
			totalWt += wt
			state.OpenCount++
			h := CanonicalHolding{
				Ticker:            item.Ticker,
				Sector:            strings.TrimSpace(item.Sector),
				Status:            PaperStatusOpen,
				BookWeightPct:     wt,
				ProFormaWeightPct: wt,
				EffScore:          item.Score,
			}
			state.Holdings = append(state.Holdings, h)
			state.ByTicker[h.Ticker] = h

			secKey := normalizeSectorKey(h.Sector)
			if secKey != "" {
				exp := state.BySector[secKey]
				if exp.Sector == "" {
					exp.Sector = h.Sector
				}
				exp.ActiveCount++
				exp.TotalCount = exp.ActiveCount
				exp.ActiveWt += wt
				exp.ProFormaWt += wt
				state.BySector[secKey] = exp
			}
		}
		state.ActiveTotal = state.OpenCount
		if len(state.Holdings) == 0 && execReport.ActiveHoldingCount > 0 {
			state.ActiveTotal = execReport.ActiveHoldingCount
			state.OpenCount = execReport.ActiveHoldingCount
			totalWt = math.Max(0.0, 100.0-execReport.CashPct)
		}
		state.InvestedPct = math.Min(100.0, math.Max(0.0, totalWt))
		state.TotalDeployedPct = state.InvestedPct
		state.FreeCashPct = math.Max(0.0, 100.0-state.TotalDeployedPct)
		sortCanonicalHoldings(state.Holdings)
	}
	return state
}

func normalizeSectorKey(sector string) string {
	return strings.ToLower(strings.TrimSpace(sector))
}

func sortCanonicalHoldings(holdings []CanonicalHolding) {
	sort.Slice(holdings, func(i, j int) bool {
		if holdings[i].IsPending != holdings[j].IsPending {
			return !holdings[i].IsPending
		}
		if math.Abs(holdings[i].BookWeightPct-holdings[j].BookWeightPct) > 1e-6 {
			return holdings[i].BookWeightPct > holdings[j].BookWeightPct
		}
		return holdings[i].Ticker < holdings[j].Ticker
	})
}

// FormatHoldingsSummary returns a concise summary string of canonical holdings (e.g. "4 open + 2 T+1 (NSE:CUPID 24.0%, ...)").
func (s *CanonicalPortfolioState) FormatHoldingsSummary() string {
	if s == nil || s.ActiveTotal == 0 {
		return "0 holdings"
	}
	if len(s.Holdings) == 0 {
		return fmt.Sprintf("%d holding(s)", s.ActiveTotal)
	}
	parts := make([]string, 0, len(s.Holdings))
	for _, h := range s.Holdings {
		tag := fmt.Sprintf("%.1f%%", h.BookWeightPct)
		if h.IsPending {
			tag = fmt.Sprintf("%.1f%% T+1", h.BookWeightPct)
		} else if h.DilutePending {
			tag = fmt.Sprintf("%.1f%%→50%%", h.BookWeightPct)
		}
		parts = append(parts, fmt.Sprintf("%s @ %s", h.Ticker, tag))
	}
	if s.PendingCount > 0 {
		return fmt.Sprintf("%d open + %d T+1 (%s)", s.OpenCount, s.PendingCount, strings.Join(parts, ", "))
	}
	if s.OpenCount == 1 {
		return fmt.Sprintf("1 holding (%s)", parts[0])
	}
	return fmt.Sprintf("%d holdings (%s)", s.OpenCount, strings.Join(parts, ", "))
}

// ApplyCanonicalPortfolioState reconciles ExecutiveSummaryReport, SectorDefenseReport, and RegimeSentryReport
// onto the single canonical portfolio state so §A1, §A2, §C4, and §C5 never drift from B.0.0 / §A6.
func ApplyCanonicalPortfolioState(state *CanonicalPortfolioState, execReport *ExecutiveSummaryReport, sectorReport *SectorDefenseReport, regimeReport *RegimeSentryReport) {
	if state == nil {
		return
	}

	if execReport != nil {
		execReport.PortfolioState = state
		if state.FromPaperLedger {
			execReport.ActiveHoldingCount = state.ActiveTotal
			execReport.CashPct = state.FreeCashPct
			execReport.ActiveHoldingsText = state.FormatHoldingsSummary()
			if state.ActiveTotal > 0 {
				var secParts []string
				secKeys := make([]string, 0, len(state.BySector))
				for k := range state.BySector {
					secKeys = append(secKeys, k)
				}
				sort.Strings(secKeys)
				for _, k := range secKeys {
					exp := state.BySector[k]
					secParts = append(secParts, fmt.Sprintf("%s: %d (%.1f%%)", exp.Sector, exp.TotalCount, exp.ProFormaWt))
				}
				if len(secParts) > 0 {
					execReport.SectorCapsText = strings.Join(secParts, " | ")
				}
			}
			if !strings.Contains(execReport.Decision.ExecutionDirective, "DATA INTEGRITY") {
				if state.PendingCount > 0 {
					execReport.Decision.ExecutionDirective = fmt.Sprintf("✅ MAINTAIN POSITION / DEPLOY — Queue %d T+1 entry(s) (%s); hold %d existing",
						state.PendingCount, FormatINR(state.PendingINR, false), state.OpenCount)
				} else if state.OpenCount > 0 {
					execReport.Decision.ExecutionDirective = fmt.Sprintf("✅ MAINTAIN POSITION — Hold existing book (%d open, %s free cash; zero new entries queued)",
						state.OpenCount, FormatINR(state.FreeCashINR, false))
				}
			}
		}
	}

	if sectorReport != nil {
		sectorReport.SelectedCount = state.ActiveTotal
		sectorReport.CashPreservation = state.ActiveTotal == 0
		for i := range sectorReport.UnifiedSectors {
			item := &sectorReport.UnifiedSectors[i]
			exp, ok := state.BySector[normalizeSectorKey(item.Sector)]
			if !ok {
				item.Selected = 0
				item.AllocatedWt = 0.0
				item.CapState = "Within Limits"
				continue
			}
			item.Selected = exp.TotalCount
			item.AllocatedWt = exp.ProFormaWt
			if item.Selected >= item.MaxAlloc || item.AllocatedWt >= 25.0-1e-6 {
				item.CapState = "⚠️ CAP REACHED"
			} else {
				item.CapState = "Within Limits"
			}
		}
	}

	if regimeReport != nil && len(regimeReport.Runs) > 0 && state.FromPaperLedger {
		for i := len(regimeReport.Runs) - 1; i >= 0; i-- {
			if regimeReport.Runs[i].AsOfDate == state.AsOfDate {
				regimeReport.Runs[i].SelectedCount = state.ActiveTotal
				regimeReport.Runs[i].EqWeight = state.TotalDeployedPct / 100.0
				regimeReport.Runs[i].CashWeight = state.FreeCashPct / 100.0
				break
			}
		}
	}
}

// SectorActiveCount returns the number of OPEN and OPEN_PENDING positions in sector,
// matching paper_ledger.go's sectorCount semantics (excluding EXIT_PENDING).
func (s *CanonicalPortfolioState) SectorActiveCount(sector string) int {
	if s == nil {
		return 0
	}
	key := normalizeSectorKey(sector)
	if key == "" {
		key = "unknown"
	}
	count := 0
	for _, h := range s.Holdings {
		if h.Status != PaperStatusOpen && h.Status != PaperStatusOpenPending {
			continue
		}
		hKey := normalizeSectorKey(h.Sector)
		if hKey == "" {
			hKey = "unknown"
		}
		if hKey == key {
			count++
		}
	}
	return count
}

// IsSectorCapped returns true when sector has reached MaxStocksPerSector (3)
// under paper_ledger.go's exact sectorCount semantics (OPEN + OPEN_PENDING, excluding EXIT_PENDING).
func (s *CanonicalPortfolioState) IsSectorCapped(sector string) bool {
	return s.SectorActiveCount(sector) >= MaxStocksPerSector
}

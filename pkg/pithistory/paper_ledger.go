package pithistory

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
)

const (
	PaperStatusOpenPending = "OPEN_PENDING"
	PaperStatusOpen        = "OPEN"
	PaperStatusExitPending = "EXIT_PENDING"
	PaperStatusClosed      = "CLOSED"

	// paperLedgerLogicVersion should be bumped whenever paper-ledger entry/exit/event rules change
	// so SyncPaperLedger automatically backfills stale cached rows.
	paperLedgerLogicVersion = "v3_6_enh00_persist"
)

func paperLedgerSignature(cfg PaperLedgerConfig) string {
	cfg = normalizePaperConfig(cfg)
	return fmt.Sprintf("%s|cap=%.0f/%.0f|maxp=%d|hs=%.2f|bs=%.2f|bd1=%.2f|bdd=%.2f|negd=%t|acc=%.2f|be=%.2f/%.2f|wt=%.2f/%.2f|h=%d/%.1f|b2=%t:%.2f:%.1f:%.2f:%.0f|ecc=%t",
		paperLedgerLogicVersion,
		cfg.BaseCapital, cfg.SlotCapital, cfg.MaxOpenPositions,
		cfg.HardStopLossPct, cfg.BreakdownStopLossPct, cfg.BreakdownScoreDrop1D, cfg.BreakdownDelivDelta,
		cfg.BreakdownRequireNegDeliv, cfg.ScoreAccelMaxZ,
		cfg.BreakevenTriggerPct, cfg.BreakevenFloorPct, cfg.WideTrailTriggerPct, cfg.WideTrailPullbackPct,
		cfg.HorizonDays, cfg.PostHorizonMinScore,
		cfg.EnableB2Probes, cfg.ProbeMinRegime, cfg.ProbeMinEffScore, cfg.ProbeMaxVCP, cfg.ProbeCapital,
		cfg.EnforceCashCap,
	)
}

// LiveFillPriceFn resolves a live fill price (e.g. 9:30-10:30 AM VWAP/mid) for ticker on date YYYY-MM-DD.
type LiveFillPriceFn func(ctx context.Context, ticker, date string) (price float64, source string, ok bool)

// PaperLedgerConfig configures the coherent ₹2,00,000 paper portfolio simulation.
type PaperLedgerConfig struct {
	BaseCapital          float64
	SlotCapital          float64
	MaxOpenPositions     int     // hard cap on active OPEN + OPEN_PENDING slots (e.g. 12 live, 15 b2probe; 0 disables)
	MinEffectiveScore    float64
	HardStopLossPct      float64 // e.g. -8.0 triggers HARD_STOP exit regardless of score
	BreakdownStopLossPct     float64 // e.g. -5.0 price damage gate for compound BREAKDOWN_OVERRIDE
	BreakdownScoreDrop1D     float64 // e.g. -12.0 severe 1D raw score collapse
	BreakdownDelivDelta      float64 // e.g. -6.0 net institutional outflow (%) vs baseline
	BreakdownRequireNegDeliv bool    // when true, require Deliv Δ < 0 on quarantine BREAKDOWN_OVERRIDE
	ScoreAccelMaxZ           float64 // e.g. 1.50 max 5D score velocity z-score for new entries (0 disables)
	StarterSizingOnBetaBounce bool   // when true and IsBetaBounceTape is true, scale fresh tier-1 entries to 50% (10% starter)
	IsBetaBounceTape         bool    // runtime flag set when TapeSeverity == MAXIMUM_SEVERITY_BETA_BOUNCE
	TapeZ                    float64 // ENH-2.1 rolling tape z-score for E8 fragility sizing
	TapeZOK                  bool
	BreakevenTriggerPct  float64 // e.g. 5.0 arms breakeven floor
	BreakevenFloorPct    float64 // e.g. 0.5 locks +0.5% once MFE >= BreakevenTriggerPct
	WideTrailTriggerPct  float64 // e.g. 15.0 arms wide pullback trail
	WideTrailPullbackPct float64 // e.g. 7.0 exits if MFE - Ret >= 7.0%
	HorizonDays            int     // e.g. 21 sessions before score-decay exit applies
	PostHorizonMinScore    float64 // e.g. 20.0 effective score floor once DaysHeld >= HorizonDays
	EnableT21TrailOverride bool    // ENH-00: defer T21_DECAY on Day 21+ when gain >= T21TrailArmGainPct
	T21TrailArmGainPct     float64 // ENH-00: +15.0% unrealized gain on Day 21 arms and latches the trail
	T21TrailATRMult        float64 // ENH-00: k_atr = 3.0 (locked via 2026-12-04 dry run)
	T21TrailPeakFloorPct   float64 // ENH-00: 0.85 * Peak_Close looseness ceiling
	T21TrailMaxHoldDays    int     // ENH-00: Day 42 (2 * T21) hard max-hold review
	HeldDelivFlightPct     float64 // ENH-00: -8.0% Deliv Δ flags HELD_DELIV_FLIGHT on held names
	LiquidETFTicker        string  // e.g. "NSE:LIQUIDCASE" for idle cash deployment
	LiquidFallbackCAGR   float64 // e.g. 0.0553 (5.53% p.a.) when ETF bar missing
	EnableB2Probes       bool    // also deploy 10% (₹10k) probes on §B2 SPOT-CLR / EFF-DEFICIT candidates
	ProbeMinRegime       float64 // e.g. 0.50
	ProbeMinEffScore     float64 // e.g. 20.0
	ProbeMaxVCP          float64 // e.g. 0.85
	ProbeCapital         float64 // e.g. 10000.0
	SourceMethod         string  // optional source method in pit_runs/v_pit_candidate_scores (defaults to method)
	EnforceCashCap       bool    // when true, hard-skip new OPEN_PENDING buys if availableCash - pendingBuyCapital < allocCap
	DataIntegrityGated   bool    // when true, block new BUY_SIGNALs while still processing exits/holds
	LiveFillFn           LiveFillPriceFn
}

// DefaultPaperLedgerConfig returns the canonical ₹2,00,000 (10 x ₹20,000 base, up to 12 slots with starters/splits)
// paper portfolio config with D3 profit-capture ratchets and NSE:LIQUIDCASE idle-cash sweep.
func DefaultPaperLedgerConfig() PaperLedgerConfig {
	return PaperLedgerConfig{
		BaseCapital:               200000.0,
		SlotCapital:               20000.0,
		MaxOpenPositions:          12,
		MinEffectiveScore:         30.0,
		HardStopLossPct:      -8.0,
		BreakdownStopLossPct:     -5.0,
		BreakdownScoreDrop1D:     -12.0,
		BreakdownDelivDelta:      -6.0,
		BreakdownRequireNegDeliv:  true,
		ScoreAccelMaxZ:            1.50,
		StarterSizingOnBetaBounce: true,
		BreakevenTriggerPct:  5.0,
		BreakevenFloorPct:    0.5,
		WideTrailTriggerPct:  15.0,
		WideTrailPullbackPct: 7.0,
		HorizonDays:            21,
		PostHorizonMinScore:    20.0,
		EnableT21TrailOverride: true,
		T21TrailArmGainPct:     15.0,
		T21TrailATRMult:        3.0,
		T21TrailPeakFloorPct:   0.85,
		T21TrailMaxHoldDays:    42,
		HeldDelivFlightPct:     -8.0,
		LiquidETFTicker:        "NSE:LIQUIDCASE",
		LiquidFallbackCAGR:   0.0553,
		EnforceCashCap:       true,
	}
}

// DefaultB2ProbePaperLedgerConfig returns the counterfactual D3 + §B2 Spot-Clr Probe config (₹10,000 probes, up to 15 slots).
func DefaultB2ProbePaperLedgerConfig(sourceMethod string) PaperLedgerConfig {
	cfg := DefaultPaperLedgerConfig()
	cfg.MaxOpenPositions = 15
	cfg.EnableB2Probes = true
	cfg.ProbeMinRegime = 0.50
	cfg.ProbeMinEffScore = 20.0
	cfg.ProbeMaxVCP = 0.85
	cfg.ProbeCapital = 10000.0
	cfg.SourceMethod = sourceMethod
	return cfg
}

// PaperPosition represents a single recommended trade's full lifecycle in the model paper ledger.
type PaperPosition struct {
	PositionID       string   `json:"position_id"`
	IndexName        string   `json:"index_name"`
	Method           string   `json:"method"`
	Ticker           string   `json:"ticker"`
	Sector           string   `json:"sector"`
	Status           string   `json:"status"`
	SignalDate       string   `json:"signal_date"`
	EntryDate        string   `json:"entry_date"`
	EntryPrice       float64  `json:"entry_price"`
	FillSource       string   `json:"fill_source"`
	AllocatedCapital float64  `json:"allocated_capital"`
	InitialCapital   float64  `json:"initial_capital"`
	Shares           float64  `json:"shares"`
	FreshCashAdded   float64  `json:"fresh_cash_added"`
	EntryRawScore    float64  `json:"entry_raw_score"`
	EntryEffScore    float64  `json:"entry_eff_score"`
	EntryRegimeR     float64  `json:"entry_regime_r"`
	CurrPrice        float64  `json:"curr_price"`
	CurrEffScore     float64  `json:"curr_eff_score"`
	ExitSignalDate   string   `json:"exit_signal_date"`
	ExitDate         string   `json:"exit_date"`
	ExitPrice        float64  `json:"exit_price"`
	ExitReason       string   `json:"exit_reason"`
	RealizedPnLINR   float64  `json:"realized_pnl_inr"`
	RealizedRetPct   float64  `json:"realized_ret_pct"`
	MFEPct           float64  `json:"mfe_pct"`
	MAEPct           float64  `json:"mae_pct"`
	DaysHeld         int      `json:"days_held"`
	PostExit5DPx     *float64 `json:"post_exit_5d_px,omitempty"`
	PostExit5DRet    *float64 `json:"post_exit_5d_ret,omitempty"`
	PostExit10DPx              *float64 `json:"post_exit_10d_px,omitempty"`
	PostExit10DRet             *float64 `json:"post_exit_10d_ret,omitempty"`
	DilutePending              bool     `json:"dilute_pending"`
	PeakClose                  float64  `json:"peak_close,omitempty"`
	TrailArmed                 bool     `json:"trail_armed,omitempty"`
	TrailStopPx                float64  `json:"trail_stop_px,omitempty"`
	T21DecayCounterfactualPx   float64  `json:"t21_decay_counterfactual_px,omitempty"`
	T21DecayCounterfactualDate string   `json:"t21_decay_counterfactual_date,omitempty"`
	HeldDelivFlight            bool     `json:"held_deliv_flight,omitempty"`

	// Derived display fields
	UnrealizedPnLINR float64 `json:"unrealized_pnl_inr"`
	UnrealizedRetPct float64 `json:"unrealized_ret_pct"`
}

// PaperActionItem summarizes an action emitted on the latest as-of date.
type PaperActionItem struct {
	Ticker    string  `json:"ticker"`
	Sector    string  `json:"sector"`
	Action    string  `json:"action"` // BUY_SIGNAL, HOLD, LIQUIDATE, DILUTE_TRIM, BUY_FILL, EXIT_FILL
	Price     float64 `json:"price"`
	Capital   float64 `json:"capital"`
	EffScore  float64 `json:"eff_score"`
	Reason    string  `json:"reason"`
	FillNote  string  `json:"fill_note"`
}

// PaperLedgerSummary aggregates the current state, scorecard, and recent history for reporting.
type PaperLedgerSummary struct {
	AsOfDate            string            `json:"as_of_date"`
	BaseCapital         float64           `json:"base_capital"`
	FreshCashAdded      float64           `json:"fresh_cash_added"`
	CashBalance         float64           `json:"cash_balance"`
	InvestedMarketValue float64           `json:"invested_market_value"`
	TotalEquity         float64           `json:"total_equity"`
	RealizedPnL         float64           `json:"realized_pnl"`
	UnrealizedPnL       float64           `json:"unrealized_pnl"`
	LiquidYieldINR      float64           `json:"liquid_yield_inr"`
	TotalReturnPct      float64           `json:"total_return_pct"`
	OpenCount           int               `json:"open_count"`
	PendingCount        int               `json:"pending_count"`
	TotalTrades         int               `json:"total_trades"`
	ClosedTrades        int               `json:"closed_trades"`
	WinRatePct          float64           `json:"win_rate_pct"`
	AvgWinPct           float64           `json:"avg_win_pct"`
	AvgLossPct          float64           `json:"avg_loss_pct"`
	AvgHoldDays         float64           `json:"avg_hold_days"`
	WhipsawCount        int               `json:"whipsaw_count"`
	TodayActions        []PaperActionItem `json:"today_actions"`
	OpenPositions       []PaperPosition   `json:"open_positions"`
	RecentClosed        []PaperPosition   `json:"recent_closed"`
}

type paperCandScore struct {
	Ticker          string
	Sector          string
	PassedStage1    bool
	DataFetchFailed bool
	RejectionReason string
	RawScore        float64
	EffectiveScore  float64
	VCPRatio         float64
	DeliveryDelta    float64 // fractional (e.g. -0.06 = -6.0%)
	CompositeRS      float64 // fractional (e.g. -0.0227 = -2.27%)
	ScoreAccel       float64 // standardized 5D score velocity z-score
	ScoreAccel5DPct  float64 // within-pool 5D score_accel percentile (0..100) across Stage-1 survivors
	IsFlickerFlagged bool    // §C3: >= 2 gate crossings in trailing 10 sessions
	ConsecINSessions int     // consecutive trailing Stage-1 IN sessions ending at asOfDate
	ScoreDelta1D     float64
	HasDelta1D      bool
	Quarantined     bool
	Selected        bool
}

type paperEvent struct {
	EventID     string
	PositionID  string
	AsOfDate    string
	IndexName   string
	Method      string
	Ticker      string
	Action      string
	Price       float64
	SharesDelta float64
	CashDelta   float64
	RawScore    float64
	EffScore    float64
	Reason      string
}

type paperDailyState struct {
	AsOfDate            string
	IndexName           string
	Method              string
	BaseCapital         float64
	FreshCashAdded      float64
	CashBalance         float64
	InvestedMarketValue float64
	TotalEquity         float64
	RealizedPnL         float64
	UnrealizedPnL       float64
	LiquidYieldINR      float64
	OpenCount           int
	PendingCount        int
	LogicSig            string
}

// BackfillPaperLedger replays all historical PIT runs chronologically for (indexName, method)
// with zero lookahead bias, populating paper_ledger_positions, paper_ledger_events, and paper_ledger_daily.
func (p *DB) BackfillPaperLedger(ctx context.Context, indexName, method string, cfg PaperLedgerConfig) error {
	cfg = normalizePaperConfig(cfg)
	indexName = NormalizeIndexName(indexName)
	srcMethod := method
	if cfg.SourceMethod != "" {
		srcMethod = cfg.SourceMethod
	}

	runs, err := p.GetRunHistory(ctx, indexName, srcMethod, 10000)
	if err != nil {
		return fmt.Errorf("fetch run history: %w", err)
	}
	if len(runs) == 0 {
		return nil
	}

	// Sort ascending chronologically
	sort.Slice(runs, func(i, j int) bool {
		return runs[i].AsOfDate < runs[j].AsOfDate
	})

	var positions []*PaperPosition
	var events []paperEvent
	var dailies []paperDailyState
	cashBalance := cfg.BaseCapital
	totalFreshCash := 0.0
	totalLiquidYield := 0.0
	prevDate := ""
	prevLiquidPx := 0.0
	runDateIdx := make(map[string]int, len(runs))
	for i, r := range runs {
		runDateIdx[r.AsOfDate] = i
	}

	for i, r := range runs {
		if prevDate != "" && cashBalance > 0 {
			cashBalance, totalLiquidYield, prevLiquidPx = p.accrueLiquidYield(ctx, prevDate, r.AsOfDate, cashBalance, totalLiquidYield, prevLiquidPx, cfg)
		} else if cfg.LiquidETFTicker != "" {
			if cm, err := p.loadClosePricesForDate(ctx, r.AsOfDate); err == nil && cm[cfg.LiquidETFTicker] > 0 {
				prevLiquidPx = cm[cfg.LiquidETFTicker]
			}
		}
		evts, daily, newCash, newFresh, err := p.stepPaperLedgerDate(
			ctx, indexName, method, r.AsOfDate, r.RegimeMultiplier,
			i, runDateIdx, &positions, cashBalance, totalFreshCash, totalLiquidYield, cfg, true,
		)
		if err != nil {
			return fmt.Errorf("step paper ledger %s: %w", r.AsOfDate, err)
		}
		cashBalance = newCash
		totalFreshCash = newFresh
		prevDate = r.AsOfDate
		events = append(events, evts...)
		dailies = append(dailies, daily)
	}

	return p.replacePaperLedgerState(ctx, indexName, method, positions, events, dailies)
}

// SyncPaperLedger ensures the paper ledger is backfilled and caught up to latestDate.
func (p *DB) SyncPaperLedger(ctx context.Context, indexName, method, latestDate string, cfg PaperLedgerConfig) error {
	cfg = normalizePaperConfig(cfg)
	indexName = NormalizeIndexName(indexName)

	var dailyCount int
	var maxDate, minSig sql.NullString
	_ = p.db.QueryRowContext(ctx, `
		SELECT COUNT(*), MAX(CAST(as_of_date AS VARCHAR)), MIN(COALESCE(logic_sig, ''))
		FROM paper_ledger_daily
		WHERE index_name = ? AND method = ?;
	`, indexName, method).Scan(&dailyCount, &maxDate, &minSig)

	expectedSig := paperLedgerSignature(cfg)
	if dailyCount == 0 || !minSig.Valid || minSig.String != expectedSig {
		return p.BackfillPaperLedger(ctx, indexName, method, cfg)
	}
	if maxDate.Valid && maxDate.String >= latestDate {
		return nil
	}

	srcMethod := method
	if cfg.SourceMethod != "" {
		srcMethod = cfg.SourceMethod
	}
	runs, err := p.GetRunHistory(ctx, indexName, srcMethod, 10000)
	if err != nil {
		return fmt.Errorf("fetch run history: %w", err)
	}
	sort.Slice(runs, func(i, j int) bool {
		return runs[i].AsOfDate < runs[j].AsOfDate
	})

	runDateIdx := make(map[string]int, len(runs))
	for i, r := range runs {
		runDateIdx[r.AsOfDate] = i
	}

	positions, err := p.loadPaperPositions(ctx, indexName, method)
	if err != nil {
		return err
	}

	var cashBalance, totalFreshCash, totalLiquidYield float64
	_ = p.db.QueryRowContext(ctx, `
		SELECT cash_balance, fresh_cash_added, COALESCE(liquid_yield_inr, 0.0)
		FROM paper_ledger_daily
		WHERE index_name = ? AND method = ? AND CAST(as_of_date AS VARCHAR) = ?;
	`, indexName, method, maxDate.String).Scan(&cashBalance, &totalFreshCash, &totalLiquidYield)

	prevDate := maxDate.String
	prevLiquidPx := 0.0
	if cfg.LiquidETFTicker != "" {
		if cm, err := p.loadClosePricesForDate(ctx, prevDate); err == nil && cm[cfg.LiquidETFTicker] > 0 {
			prevLiquidPx = cm[cfg.LiquidETFTicker]
		}
	}

	var newEvents []paperEvent
	var newDailies []paperDailyState
	for i, r := range runs {
		if r.AsOfDate <= maxDate.String {
			continue
		}
		if prevDate != "" && cashBalance > 0 {
			cashBalance, totalLiquidYield, prevLiquidPx = p.accrueLiquidYield(ctx, prevDate, r.AsOfDate, cashBalance, totalLiquidYield, prevLiquidPx, cfg)
		}
		isBackfill := r.AsOfDate < latestDate
		evts, daily, newCash, newFresh, err := p.stepPaperLedgerDate(
			ctx, indexName, method, r.AsOfDate, r.RegimeMultiplier,
			i, runDateIdx, &positions, cashBalance, totalFreshCash, totalLiquidYield, cfg, isBackfill,
		)
		if err != nil {
			return fmt.Errorf("advance paper ledger %s: %w", r.AsOfDate, err)
		}
		cashBalance = newCash
		totalFreshCash = newFresh
		prevDate = r.AsOfDate
		newEvents = append(newEvents, evts...)
		newDailies = append(newDailies, daily)
	}

	if len(newDailies) == 0 {
		return nil
	}
	return p.upsertPaperLedgerUpdates(ctx, indexName, method, positions, newEvents, newDailies)
}

func (p *DB) stepPaperLedgerDate(
	ctx context.Context,
	indexName, method, asOfDate string,
	regimeR float64,
	currIdx int,
	runDateIdx map[string]int,
	positions *[]*PaperPosition,
	cashBalance float64,
	totalFreshCash float64,
	totalLiquidYield float64,
	cfg PaperLedgerConfig,
	isBackfill bool,
) ([]paperEvent, paperDailyState, float64, float64, error) {
	closeMap, err := p.loadClosePricesForDate(ctx, asOfDate)
	if err != nil {
		return nil, paperDailyState{}, cashBalance, totalFreshCash, err
	}
	srcMethod := method
	if cfg.SourceMethod != "" {
		srcMethod = cfg.SourceMethod
	}
	candMap, err := p.loadCandidateScoresForDate(ctx, asOfDate, indexName, srcMethod)
	if err != nil {
		return nil, paperDailyState{}, cashBalance, totalFreshCash, err
	}
	var spotHurdle float64
	if cfg.EnableB2Probes {
		_ = p.db.QueryRowContext(ctx, `
			SELECT COALESCE(hurdle_raw_pts, 0.0) FROM pit_runs
			WHERE CAST(as_of_date AS VARCHAR) = ? AND index_name = ? AND method = ?;
		`, asOfDate, indexName, srcMethod).Scan(&spotHurdle)
		if spotHurdle <= 0 && regimeR > 0 {
			spotHurdle = cfg.MinEffectiveScore / regimeR
		}
	}

	var events []paperEvent
	resolveFill := func(ticker string) (float64, string) {
		if !isBackfill && cfg.LiveFillFn != nil {
			if px, src, ok := cfg.LiveFillFn(ctx, ticker, asOfDate); ok && px > 0 {
				return px, src
			}
		}
		if px := closeMap[ticker]; px > 0 {
			if isBackfill {
				return px, "BACKFILL_T1_CLOSE"
			}
			return px, "T1_EOD_CLOSE"
		}
		return 0, ""
	}

	// Step A: Fill EXIT_PENDING positions
	for _, pos := range *positions {
		if pos.Status != PaperStatusExitPending {
			continue
		}
		fillPx, _ := resolveFill(pos.Ticker)
		if fillPx <= 0 {
			continue
		}
		proceeds := pos.Shares * fillPx
		cashBalance += proceeds
		pos.RealizedPnLINR += proceeds - pos.AllocatedCapital
		if pos.InitialCapital > 0 {
			pos.RealizedRetPct = (pos.RealizedPnLINR / pos.InitialCapital) * 100.0
		}
		pos.ExitDate = asOfDate
		pos.ExitPrice = fillPx
		pos.CurrPrice = fillPx
		pos.Status = PaperStatusClosed
		events = append(events, paperEvent{
			EventID:     fmt.Sprintf("%s:%s:EXIT_FILL", pos.PositionID, asOfDate),
			PositionID:  pos.PositionID,
			AsOfDate:    asOfDate,
			IndexName:   indexName,
			Method:      method,
			Ticker:      pos.Ticker,
			Action:      "EXIT_FILL",
			Price:       fillPx,
			SharesDelta: -pos.Shares,
			CashDelta:   proceeds,
			EffScore:    pos.CurrEffScore,
			Reason:      pos.ExitReason,
		})
	}

	// Step B1: Execute pending same-sector dilutions (50% trim)
	for _, pos := range *positions {
		if pos.Status != PaperStatusOpen || !pos.DilutePending {
			continue
		}
		fillPx, _ := resolveFill(pos.Ticker)
		if fillPx <= 0 {
			continue
		}
		trimShares := pos.Shares * 0.5
		trimProceeds := trimShares * fillPx
		trimCost := pos.AllocatedCapital * 0.5
		cashBalance += trimProceeds
		pos.RealizedPnLINR += trimProceeds - trimCost
		pos.AllocatedCapital -= trimCost
		pos.Shares -= trimShares
		pos.DilutePending = false
		effScore := pos.CurrEffScore
		if cand, ok := candMap[pos.Ticker]; ok && !isMissingFundamentalOrFetchFail(cand) {
			effScore = cand.EffectiveScore
			pos.CurrEffScore = effScore
		}
		events = append(events, paperEvent{
			EventID:     fmt.Sprintf("%s:%s:DILUTE_TRIM", pos.PositionID, asOfDate),
			PositionID:  pos.PositionID,
			AsOfDate:    asOfDate,
			IndexName:   indexName,
			Method:      method,
			Ticker:      pos.Ticker,
			Action:      "DILUTE_TRIM",
			Price:       fillPx,
			SharesDelta: -trimShares,
			CashDelta:   trimProceeds,
			EffScore:    effScore,
			Reason:      fmt.Sprintf("Sector split (%s 20%% -> 10%%)", pos.Sector),
		})
	}

	// Step B2: Fill OPEN_PENDING positions
	for _, pos := range *positions {
		if pos.Status != PaperStatusOpenPending {
			continue
		}
		fillPx, fillSrc := resolveFill(pos.Ticker)
		if fillPx <= 0 {
			continue
		}
		if cashBalance < pos.AllocatedCapital {
			if cfg.EnforceCashCap {
				continue
			}
			shortfall := pos.AllocatedCapital - cashBalance
			totalFreshCash += shortfall
			cashBalance += shortfall
			pos.FreshCashAdded += shortfall
		}
		cashBalance -= pos.AllocatedCapital
		pos.Shares = pos.AllocatedCapital / fillPx
		pos.EntryDate = asOfDate
		pos.EntryPrice = fillPx
		pos.CurrPrice = fillPx
		pos.FillSource = fillSrc
		pos.Status = PaperStatusOpen
		effScore := pos.EntryEffScore
		if cand, ok := candMap[pos.Ticker]; ok && !isMissingFundamentalOrFetchFail(cand) {
			effScore = cand.EffectiveScore
			pos.CurrEffScore = effScore
		}
		events = append(events, paperEvent{
			EventID:     fmt.Sprintf("%s:%s:BUY_FILL", pos.PositionID, asOfDate),
			PositionID:  pos.PositionID,
			AsOfDate:    asOfDate,
			IndexName:   indexName,
			Method:      method,
			Ticker:      pos.Ticker,
			Action:      "BUY_FILL",
			Price:       fillPx,
			SharesDelta: pos.Shares,
			CashDelta:   -pos.AllocatedCapital,
			RawScore:    pos.EntryRawScore,
			EffScore:    effScore,
			Reason:      fillSrc,
		})
	}

	// Step C: Mark-to-market OPEN positions & update Post-Exit 5D/10D on CLOSED positions
	for _, pos := range *positions {
		px := closeMap[pos.Ticker]
		if pos.Status == PaperStatusOpen {
			if px > 0 {
				pos.CurrPrice = px
			}
			pos.DaysHeld++
			if pos.CurrPrice > pos.PeakClose {
				pos.PeakClose = pos.CurrPrice
			}
			if pos.EntryPrice > 0 && pos.CurrPrice > 0 {
				retPct := (pos.CurrPrice/pos.EntryPrice - 1.0) * 100.0
				if pos.DaysHeld == 1 || retPct > pos.MFEPct {
					pos.MFEPct = retPct
				}
				if pos.DaysHeld == 1 || retPct < pos.MAEPct {
					pos.MAEPct = retPct
				}
			}
		} else if pos.Status == PaperStatusClosed && pos.ExitPrice > 0 && px > 0 {
			if exitIdx, ok := runDateIdx[pos.ExitDate]; ok {
				elapsed := currIdx - exitIdx
				if elapsed >= 5 && pos.PostExit5DRet == nil {
					pxCopy := px
					ret := (px/pos.ExitPrice - 1.0) * 100.0
					pos.PostExit5DPx = &pxCopy
					pos.PostExit5DRet = &ret
				}
				if elapsed >= 10 && pos.PostExit10DRet == nil {
					pxCopy := px
					ret := (px/pos.ExitPrice - 1.0) * 100.0
					pos.PostExit10DPx = &pxCopy
					pos.PostExit10DRet = &ret
				}
			}
		}
	}

	// Step D1: Evaluate OPEN positions for EXIT_SIGNAL vs HOLD
	activeTickers := make(map[string]*PaperPosition)
	sectorCount := make(map[string]int)
	sectorOpenPos := make(map[string]*PaperPosition)
	for _, pos := range *positions {
		if pos.Status == PaperStatusOpen || pos.Status == PaperStatusOpenPending || pos.Status == PaperStatusExitPending {
			activeTickers[pos.Ticker] = pos
		}
		if pos.Status == PaperStatusOpen || pos.Status == PaperStatusOpenPending {
			sec := pos.Sector
			if sec == "" {
				sec = "Unknown"
			}
			sectorCount[sec]++
			if pos.Status == PaperStatusOpen {
				sectorOpenPos[sec] = pos
			}
		}
	}

	for _, pos := range *positions {
		if pos.Status != PaperStatusOpen {
			continue
		}
		retPct := 0.0
		if pos.EntryPrice > 0 && pos.CurrPrice > 0 {
			retPct = (pos.CurrPrice/pos.EntryPrice - 1.0) * 100.0
		}

		cand, ok := candMap[pos.Ticker]
		var exitReason string
		isPriceDamaged := cfg.BreakdownStopLossPct < 0 && pos.EntryPrice > 0 && pos.CurrPrice > 0 && retPct <= cfg.BreakdownStopLossPct
		isActiveQuarantine := ok && !cand.DataFetchFailed && cand.Quarantined && (!cand.HasDelta1D || cand.ScoreDelta1D < 0)
		if cfg.BreakdownRequireNegDeliv && ok {
			isActiveQuarantine = isActiveQuarantine && cand.DeliveryDelta < 0
		}
		isScoreDelivShock := ok && !cand.DataFetchFailed && cand.HasDelta1D && cand.ScoreDelta1D <= cfg.BreakdownScoreDrop1D && (cand.DeliveryDelta*100.0) <= cfg.BreakdownDelivDelta

		if cfg.WideTrailTriggerPct > 0 && pos.MFEPct >= cfg.WideTrailTriggerPct && (pos.MFEPct-retPct) >= cfg.WideTrailPullbackPct {
			exitReason = fmt.Sprintf("WIDE_TRAIL (MFE %+.1f%% -> %+.1f%%, -%.1f%%)", pos.MFEPct, retPct, pos.MFEPct-retPct)
		} else if cfg.BreakevenTriggerPct > 0 && pos.MFEPct >= cfg.BreakevenTriggerPct && retPct <= cfg.BreakevenFloorPct {
			exitReason = fmt.Sprintf("BE_LOCK (MFE %+.1f%% >= +%.1f%%, floor %+.1f%%)", pos.MFEPct, cfg.BreakevenTriggerPct, cfg.BreakevenFloorPct)
		} else if isPriceDamaged && (isActiveQuarantine || isScoreDelivShock) {
			pos.CurrEffScore = cand.EffectiveScore
			exitReason = fmt.Sprintf("BREAKDOWN_OVERRIDE (Ret %.2f%% <= %.1f%%, 1D Δ %+.1fpt, Deliv %+.1f%%)", retPct, cfg.BreakdownStopLossPct, cand.ScoreDelta1D, cand.DeliveryDelta*100.0)
		} else if cfg.HardStopLossPct < 0 && pos.EntryPrice > 0 && pos.CurrPrice > 0 && retPct <= cfg.HardStopLossPct {
			exitReason = fmt.Sprintf("HARD_STOP (%.2f%% <= %.1f%%)", retPct, cfg.HardStopLossPct)
		} else if !ok || isMissingFundamentalOrFetchFail(cand) {
			events = append(events, paperEvent{
				EventID:    fmt.Sprintf("%s:%s:HOLD", pos.PositionID, asOfDate),
				PositionID: pos.PositionID,
				AsOfDate:   asOfDate,
				IndexName:  indexName,
				Method:     method,
				Ticker:     pos.Ticker,
				Action:     "HOLD",
				Price:      pos.CurrPrice,
				EffScore:   pos.CurrEffScore,
				Reason:     "Held (missing/stale score)",
			})
			continue
		} else {
			pos.CurrEffScore = cand.EffectiveScore
			pos.HeldDelivFlight = cfg.HeldDelivFlightPct < 0 && (cand.DeliveryDelta*100.0) <= cfg.HeldDelivFlightPct

			// ENH-00: Day-21-only arming & latch + non-decreasing ratchet (precedence: HARD_STOP/STAGE1_FAIL > Trail > T21_DECAY)
			if cfg.EnableT21TrailOverride && cfg.HorizonDays > 0 && pos.DaysHeld >= cfg.HorizonDays {
				if !pos.TrailArmed && pos.DaysHeld == cfg.HorizonDays && retPct >= cfg.T21TrailArmGainPct {
					atr14 := p.lookupTickerATR14(ctx, pos.Ticker, asOfDate)
					pos.TrailArmed = true
					pos.TrailStopPx = computeT21TrailStop(0, pos.EntryPrice, pos.PeakClose, atr14, cfg.T21TrailATRMult, cfg.T21TrailPeakFloorPct)
				} else if pos.TrailArmed {
					atr14 := p.lookupTickerATR14(ctx, pos.Ticker, asOfDate)
					pos.TrailStopPx = computeT21TrailStop(pos.TrailStopPx, pos.EntryPrice, pos.PeakClose, atr14, cfg.T21TrailATRMult, cfg.T21TrailPeakFloorPct)
				}
			}

			if !cand.PassedStage1 {
				exitReason = fmt.Sprintf("STAGE1_FAIL (%s)", cand.RejectionReason)
			} else if pos.TrailArmed {
				if cand.EffectiveScore < cfg.PostHorizonMinScore && pos.T21DecayCounterfactualDate == "" {
					pos.T21DecayCounterfactualDate = asOfDate
					pos.T21DecayCounterfactualPx = pos.CurrPrice
				}
				if cfg.T21TrailMaxHoldDays > 0 && pos.DaysHeld >= cfg.T21TrailMaxHoldDays {
					exitReason = fmt.Sprintf("DISCRETIONARY_OVERRIDE (MAX_HOLD_DAY%d | Trail ₹%.2f | CF T21_DECAY @ ₹%.2f)", pos.DaysHeld, pos.TrailStopPx, pos.T21DecayCounterfactualPx)
				} else if pos.CurrPrice > 0 && pos.CurrPrice <= pos.TrailStopPx {
					exitReason = fmt.Sprintf("DISCRETIONARY_OVERRIDE (TRAIL_STOP ₹%.2f <= ₹%.2f | CF T21_DECAY @ ₹%.2f)", pos.CurrPrice, pos.TrailStopPx, pos.T21DecayCounterfactualPx)
				}
			} else if cfg.HorizonDays > 0 && pos.DaysHeld >= cfg.HorizonDays && cand.EffectiveScore < cfg.PostHorizonMinScore {
				exitReason = fmt.Sprintf("T%d_DECAY (Eff %.1f < %.1f)", cfg.HorizonDays, cand.EffectiveScore, cfg.PostHorizonMinScore)
			}
		}

		if exitReason != "" {
			pos.Status = PaperStatusExitPending
			pos.ExitSignalDate = asOfDate
			pos.ExitReason = exitReason
			sec := pos.Sector
			if sec == "" {
				sec = "Unknown"
			}
			if sectorCount[sec] > 0 {
				sectorCount[sec]--
			}
			if sectorOpenPos[sec] == pos {
				delete(sectorOpenPos, sec)
			}
			events = append(events, paperEvent{
				EventID:    fmt.Sprintf("%s:%s:EXIT_SIGNAL", pos.PositionID, asOfDate),
				PositionID: pos.PositionID,
				AsOfDate:   asOfDate,
				IndexName:  indexName,
				Method:     method,
				Ticker:     pos.Ticker,
				Action:     "EXIT_SIGNAL",
				Price:      pos.CurrPrice,
				RawScore:   cand.RawScore,
				EffScore:   cand.EffectiveScore,
				Reason:     exitReason,
			})
		} else if pos.EntryDate != asOfDate {
			holdReason := fmt.Sprintf("Stage-1 intact (Eff %.1f, Day %d)", cand.EffectiveScore, pos.DaysHeld)
			if pos.TrailArmed {
				cfStr := "T21_DECAY not triggered"
				if pos.T21DecayCounterfactualPx > 0 {
					cfStr = fmt.Sprintf("CF T21_DECAY @ ₹%.2f on %s", pos.T21DecayCounterfactualPx, pos.T21DecayCounterfactualDate)
				}
				holdReason = fmt.Sprintf("DISCRETIONARY_OVERRIDE (Day %d | Trail ₹%.2f | %s)", pos.DaysHeld, pos.TrailStopPx, cfStr)
			}
			if pos.HeldDelivFlight {
				holdReason += fmt.Sprintf(" [HELD_DELIV_FLIGHT %.1f%%]", cand.DeliveryDelta*100.0)
			}
			events = append(events, paperEvent{
				EventID:    fmt.Sprintf("%s:%s:HOLD", pos.PositionID, asOfDate),
				PositionID: pos.PositionID,
				AsOfDate:   asOfDate,
				IndexName:  indexName,
				Method:     method,
				Ticker:     pos.Ticker,
				Action:     "HOLD",
				Price:      pos.CurrPrice,
				RawScore:   cand.RawScore,
				EffScore:   cand.EffectiveScore,
				Reason:     holdReason,
			})
		}
	}

	// Step D2: Open new OPEN_PENDING positions for selected candidates (and optional §B2 SPOT-CLR probes)
	type candPick struct {
		cand paperCandScore
		tier int // 1 = QUALIFIED, 2 = B2 SPOT-CLR PROBE
	}
	var picks []candPick
	for _, c := range candMap {
		if c.Selected {
			picks = append(picks, candPick{cand: c, tier: 1})
		} else if cfg.EnableB2Probes && regimeR >= cfg.ProbeMinRegime && spotHurdle > 0 &&
			c.PassedStage1 && !c.DataFetchFailed &&
			c.RawScore >= spotHurdle && c.EffectiveScore >= cfg.ProbeMinEffScore && c.VCPRatio <= cfg.ProbeMaxVCP {
			picks = append(picks, candPick{cand: c, tier: 2})
		}
	}
	sort.Slice(picks, func(i, j int) bool {
		if picks[i].tier != picks[j].tier {
			return picks[i].tier < picks[j].tier
		}
		if picks[i].cand.EffectiveScore != picks[j].cand.EffectiveScore {
			return picks[i].cand.EffectiveScore > picks[j].cand.EffectiveScore
		}
		return picks[i].cand.Ticker < picks[j].cand.Ticker
	})

	gradeByTicker := make(map[string]ConvictionGradeResult)
	if cfg.DataIntegrityGated {
		picks = nil
	} else if len(picks) > 0 {
		pickTickers := make([]string, 0, len(picks))
		for _, pk := range picks {
			if _, exists := activeTickers[pk.cand.Ticker]; !exists {
				pickTickers = append(pickTickers, pk.cand.Ticker)
			}
		}
		overextMap := p.EvaluateEntryOverextension(ctx, asOfDate, pickTickers)
		filtered := picks[:0]
		for _, pk := range picks {
			if st, ok := overextMap[pk.cand.Ticker]; ok && st.Overextended {
				continue // OVEREXT-DEFER: block new stretched entry without affecting open HOLDs
			}
			if pk.cand.Quarantined && (!pk.cand.HasDelta1D || pk.cand.ScoreDelta1D < 0) {
				continue // T0 QUARANTINE: block new damaged entry
			}
			if _, exists := activeTickers[pk.cand.Ticker]; !exists && asOfDate >= "2026-12-08" {
				gr := EvaluateConvictionGrade(GradeInputs{
					Ticker:                pk.cand.Ticker,
					ScoreAccel5DPct:       pk.cand.ScoreAccel5DPct,
					IsFlickerFlagged:      pk.cand.IsFlickerFlagged,
					ConsecINSessions:      pk.cand.ConsecINSessions,
					REff:                  regimeR,
					TapeZ:                 cfg.TapeZ,
					TapeZOK:               cfg.TapeZOK,
					FullSlotAllocationINR: cfg.SlotCapital,
				})
				if gr.Grade == "Avoid" || gr.EffectiveMult == 0.0 {
					events = append(events, paperEvent{
						EventID:   fmt.Sprintf("%s:%s:%s:%s:AVOID_SHADOW", method, indexName, pk.cand.Ticker, asOfDate),
						AsOfDate:  asOfDate,
						IndexName: indexName,
						Method:    method,
						Ticker:    pk.cand.Ticker,
						Action:    "AVOID_SHADOW",
						Price:     closeMap[pk.cand.Ticker],
						RawScore:  pk.cand.RawScore,
						EffScore:  pk.cand.EffectiveScore,
						Reason:    fmt.Sprintf("Avoid — %s | Shadow1x=true (Eff %.1f, Raw %.1f)", gr.Reason, pk.cand.EffectiveScore, pk.cand.RawScore),
					})
					continue // FIX-01: block Avoid (0.0x) candidate before SECTOR_SPLIT & T+1 BUY queuing
				}
				gradeByTicker[pk.cand.Ticker] = gr
			}
			if cfg.ScoreAccelMaxZ > 0 && pk.cand.ScoreAccel > cfg.ScoreAccelMaxZ {
				continue // ACCEL-DEFER: block chasing 5D score spikes without affecting open HOLDs
			}
			filtered = append(filtered, pk)
		}
		picks = filtered
	}

	pendingBuyCapital := 0.0
	activeSlotCount := 0
	for _, pos := range *positions {
		if pos.Status == PaperStatusOpen || pos.Status == PaperStatusOpenPending {
			activeSlotCount++
		}
		if pos.Status == PaperStatusOpenPending {
			pendingBuyCapital += pos.AllocatedCapital
		}
	}

	for _, pk := range picks {
		c := pk.cand
		if _, exists := activeTickers[c.Ticker]; exists {
			continue
		}
		if cfg.MaxOpenPositions > 0 && activeSlotCount >= cfg.MaxOpenPositions {
			break // SLOT_CAP: preserve portfolio focus at MaxOpenPositions (12 live / 15 b2probe)
		}
		sec := c.Sector
		if sec == "" {
			sec = "Unknown"
		}
		if sectorCount[sec] >= MaxStocksPerSector {
			continue // MaxStocksPerSector = 3
		}
		allocCap := cfg.SlotCapital
		reason := fmt.Sprintf("BUY_SIGNAL (Eff %.1f, Raw %.1f)", c.EffectiveScore, c.RawScore)
		if pk.tier == 2 {
			if _, hasSec := sectorOpenPos[sec]; hasSec || sectorCount[sec] > 0 {
				continue
			}
			allocCap = cfg.ProbeCapital
			reason = fmt.Sprintf("B2_PROBE (Raw %.1f >= %.1f, Eff %.1f, VCP %.2f)", c.RawScore, spotHurdle, c.EffectiveScore, c.VCPRatio)
		} else if existing, hasSec := sectorOpenPos[sec]; hasSec && existing.AllocatedCapital >= cfg.SlotCapital*0.5 && !existing.DilutePending {
			allocCap = cfg.SlotCapital * 0.5
			reason = fmt.Sprintf("BUY_SIGNAL + SECTOR_SPLIT (%s 10%%/10%%)", sec)
		} else if cfg.StarterSizingOnBetaBounce && cfg.IsBetaBounceTape && allocCap > cfg.SlotCapital*0.5 {
			allocCap = cfg.SlotCapital * 0.5
			reason = fmt.Sprintf("BUY_SIGNAL + BETA_BOUNCE_STARTER (Eff %.1f, 10%% starter)", c.EffectiveScore)
		}
		if pk.tier == 1 {
			if gr, ok := gradeByTicker[c.Ticker]; ok && gr.EffectiveMult > 0 && gr.EffectiveMult < 1.0 {
				gradedCap := cfg.SlotCapital * gr.EffectiveMult
				if gradedCap < allocCap {
					allocCap = gradedCap
					reason = fmt.Sprintf("BUY_SIGNAL + Grade %s %.2fx (Eff %.1f, Raw %.1f)", gr.Grade, gr.EffectiveMult, c.EffectiveScore, c.RawScore)
				}
			}
		}

		posID := fmt.Sprintf("%s:%s:%s:%s", method, indexName, c.Ticker, asOfDate)
		if cfg.EnforceCashCap {
			availCash := cashBalance - pendingBuyCapital
			if availCash < allocCap {
				events = append(events, paperEvent{
					EventID:   fmt.Sprintf("%s:%s:CASH_SKIP", posID, asOfDate),
					AsOfDate:  asOfDate,
					IndexName: indexName,
					Method:    method,
					Ticker:    c.Ticker,
					Action:    "CASH_SKIP",
					Price:     closeMap[c.Ticker],
					RawScore:  c.RawScore,
					EffScore:  c.EffectiveScore,
					Reason:    fmt.Sprintf("INSUFFICIENT_CASH (avail %s < req %s)", FormatINR(availCash, false), FormatINR(allocCap, false)),
				})
				continue
			}
		}

		if pk.tier == 1 {
			if existing, hasSec := sectorOpenPos[sec]; hasSec && existing.AllocatedCapital > cfg.SlotCapital*0.75 && !existing.DilutePending {
				existing.DilutePending = true
				updatedHold := false
				for ei := range events {
					if events[ei].PositionID == existing.PositionID && events[ei].Action == "HOLD" {
						events[ei].Action = "DILUTE_TRIM"
						if existing.DaysHeld >= cfg.HorizonDays || existing.TrailArmed {
							events[ei].Reason = fmt.Sprintf("DILUTE 50%% T+1 (SECTOR_SPLIT with %s) | %s", c.Ticker, events[ei].Reason)
						} else {
							events[ei].Reason = fmt.Sprintf("DILUTE 50%% T+1 (SECTOR_SPLIT with %s)", c.Ticker)
						}
						updatedHold = true
						break
					}
				}
				if !updatedHold {
					events = append(events, paperEvent{
						EventID:    fmt.Sprintf("%s:%s:DILUTE_TRIM", existing.PositionID, asOfDate),
						PositionID: existing.PositionID,
						AsOfDate:   asOfDate,
						IndexName:  indexName,
						Method:     method,
						Ticker:     existing.Ticker,
						Action:     "DILUTE_TRIM",
						Price:      existing.CurrPrice,
						EffScore:   existing.CurrEffScore,
						Reason:     fmt.Sprintf("DILUTE 50%% T+1 (SECTOR_SPLIT with %s)", c.Ticker),
					})
				}
			}
		}
		pendingBuyCapital += allocCap
		activeSlotCount++
		newPos := &PaperPosition{
			PositionID:       posID,
			IndexName:        indexName,
			Method:           method,
			Ticker:           c.Ticker,
			Sector:           sec,
			Status:           PaperStatusOpenPending,
			SignalDate:       asOfDate,
			AllocatedCapital: allocCap,
			InitialCapital:   allocCap,
			EntryRawScore:    c.RawScore,
			EntryEffScore:    c.EffectiveScore,
			EntryRegimeR:     regimeR,
			CurrPrice:        closeMap[c.Ticker],
			CurrEffScore:     c.EffectiveScore,
		}
		*positions = append(*positions, newPos)
		activeTickers[c.Ticker] = newPos
		sectorCount[sec]++

		events = append(events, paperEvent{
			EventID:    fmt.Sprintf("%s:%s:BUY_SIGNAL", posID, asOfDate),
			PositionID: posID,
			AsOfDate:   asOfDate,
			IndexName:  indexName,
			Method:     method,
			Ticker:     c.Ticker,
			Action:     "BUY_SIGNAL",
			Price:      closeMap[c.Ticker],
			RawScore:   c.RawScore,
			EffScore:   c.EffectiveScore,
			Reason:     reason,
		})
		if c.CompositeRS < 0.0 {
			events = append(events, paperEvent{
				EventID:    fmt.Sprintf("%s:%s:%s:%s:NEG_RS_SHADOW", method, indexName, c.Ticker, asOfDate),
				PositionID: posID,
				AsOfDate:   asOfDate,
				IndexName:  indexName,
				Method:     method,
				Ticker:     c.Ticker,
				Action:     "NEG_RS_SHADOW",
				Price:      closeMap[c.Ticker],
				RawScore:   c.RawScore,
				EffScore:   c.EffectiveScore,
				Reason:     fmt.Sprintf("NEG_RS_SHADOW (CompRS %.2f%% < 0.0%%)", c.CompositeRS*100.0),
			})
		}
	}

	// Step E: Compute daily portfolio mark
	var investedMV, realizedPnL, unrealizedPnL float64
	var openCnt, pendingCnt int
	for _, pos := range *positions {
		realizedPnL += pos.RealizedPnLINR
		switch pos.Status {
		case PaperStatusOpen, PaperStatusExitPending:
			openCnt++
			mv := pos.Shares * pos.CurrPrice
			investedMV += mv
			unrealizedPnL += mv - pos.AllocatedCapital
		case PaperStatusOpenPending:
			pendingCnt++
		}
	}

	daily := paperDailyState{
		AsOfDate:            asOfDate,
		IndexName:           indexName,
		Method:              method,
		BaseCapital:         cfg.BaseCapital,
		FreshCashAdded:      totalFreshCash,
		CashBalance:         cashBalance,
		InvestedMarketValue: investedMV,
		TotalEquity:         cashBalance + investedMV,
		RealizedPnL:         realizedPnL,
		UnrealizedPnL:       unrealizedPnL,
		LiquidYieldINR:      totalLiquidYield,
		OpenCount:           openCnt,
		PendingCount:        pendingCnt,
		LogicSig:            paperLedgerSignature(cfg),
	}
	return events, daily, cashBalance, totalFreshCash, nil
}

func (p *DB) accrueLiquidYield(
	ctx context.Context,
	prevDate, currDate string,
	cashBalance, totalLiquidYield, prevLiquidPx float64,
	cfg PaperLedgerConfig,
) (float64, float64, float64) {
	if cashBalance <= 0 || cfg.LiquidFallbackCAGR <= 0 && cfg.LiquidETFTicker == "" {
		return cashBalance, totalLiquidYield, prevLiquidPx
	}
	var rate float64
	currPx := 0.0
	if cfg.LiquidETFTicker != "" {
		if cm, err := p.loadClosePricesForDate(ctx, currDate); err == nil {
			currPx = cm[cfg.LiquidETFTicker]
		}
	}
	if prevLiquidPx > 0 && currPx > 0 {
		rate = (currPx / prevLiquidPx) - 1.0
	} else {
		t0, err0 := time.Parse("2006-01-02", prevDate)
		t1, err1 := time.Parse("2006-01-02", currDate)
		if err0 == nil && err1 == nil && t1.After(t0) && cfg.LiquidFallbackCAGR > 0 {
			calDays := t1.Sub(t0).Hours() / 24.0
			rate = math.Pow(1.0+cfg.LiquidFallbackCAGR, calDays/365.0) - 1.0
		}
	}
	if rate > 0 {
		yield := cashBalance * rate
		cashBalance += yield
		totalLiquidYield += yield
	}
	if currPx > 0 {
		prevLiquidPx = currPx
	}
	return cashBalance, totalLiquidYield, prevLiquidPx
}

func normalizePaperConfig(cfg PaperLedgerConfig) PaperLedgerConfig {
	if cfg.BaseCapital <= 0 {
		cfg.BaseCapital = 200000.0
	}
	if cfg.SlotCapital <= 0 {
		cfg.SlotCapital = cfg.BaseCapital * 0.10
	}
	if cfg.MinEffectiveScore <= 0 {
		cfg.MinEffectiveScore = 30.0
	}
	if cfg.HardStopLossPct == 0 {
		cfg.HardStopLossPct = -8.0
	}
	if cfg.BreakdownStopLossPct == 0 {
		cfg.BreakdownStopLossPct = -5.0
	}
	if cfg.BreakdownScoreDrop1D == 0 {
		cfg.BreakdownScoreDrop1D = -12.0
	}
	if cfg.BreakdownDelivDelta == 0 {
		cfg.BreakdownDelivDelta = -6.0
	}
	if cfg.BreakevenTriggerPct == 0 {
		cfg.BreakevenTriggerPct = 5.0
	}
	if cfg.BreakevenFloorPct == 0 {
		cfg.BreakevenFloorPct = 0.5
	}
	if cfg.WideTrailTriggerPct == 0 {
		cfg.WideTrailTriggerPct = 15.0
	}
	if cfg.WideTrailPullbackPct == 0 {
		cfg.WideTrailPullbackPct = 7.0
	}
	if cfg.HorizonDays <= 0 {
		cfg.HorizonDays = 21
	}
	if cfg.PostHorizonMinScore <= 0 {
		cfg.PostHorizonMinScore = 20.0
	}
	if cfg.LiquidETFTicker == "" {
		cfg.LiquidETFTicker = "NSE:LIQUIDCASE"
	}
	if cfg.LiquidFallbackCAGR == 0 {
		cfg.LiquidFallbackCAGR = 0.0553
	}
	if cfg.ProbeMinRegime == 0 {
		cfg.ProbeMinRegime = 0.50
	}
	if cfg.ProbeMinEffScore == 0 {
		cfg.ProbeMinEffScore = 20.0
	}
	if cfg.ProbeMaxVCP == 0 {
		cfg.ProbeMaxVCP = 0.85
	}
	if cfg.ProbeCapital == 0 {
		cfg.ProbeCapital = 10000.0
	}
	return cfg
}

func isMissingFundamentalOrFetchFail(c paperCandScore) bool {
	if c.DataFetchFailed {
		return true
	}
	r := strings.ToLower(strings.TrimSpace(c.RejectionReason))
	return strings.HasPrefix(r, "data_fetch_failed") ||
		strings.Contains(r, "missing fundamental") ||
		strings.Contains(r, "missing roce data")
}

func (p *DB) loadClosePricesForDate(ctx context.Context, asOfDate string) (map[string]float64, error) {
	rows, err := p.db.QueryContext(ctx, `
		SELECT ticker, close FROM prices WHERE CAST(date AS VARCHAR) = ?;
	`, asOfDate)
	if err != nil {
		return nil, fmt.Errorf("query prices for %s: %w", asOfDate, err)
	}
	defer rows.Close()
	out := make(map[string]float64)
	for rows.Next() {
		var t string
		var c float64
		if err := rows.Scan(&t, &c); err == nil && c > 0 {
			out[t] = c
		}
	}
	return out, nil
}

func (p *DB) loadCandidateScoresForDate(ctx context.Context, asOfDate, indexName, method string) (map[string]paperCandScore, error) {
	query := fmt.Sprintf(`
		WITH recent_dates AS (
			SELECT DISTINCT as_of_date
			FROM v_pit_candidate_scores
			WHERE index_name = ? AND method = ? AND CAST(as_of_date AS VARCHAR) <= ?
			ORDER BY as_of_date DESC
			LIMIT 4
		),
		recent_10_dates AS (
			SELECT DISTINCT as_of_date
			FROM v_pit_candidate_scores
			WHERE index_name = ? AND method = ? AND CAST(as_of_date AS VARCHAR) <= ?
			ORDER BY as_of_date DESC
			LIMIT 10
		),
		flicker_seq AS (
			SELECT
				c.ticker,
				COALESCE(c.passed_stage1, false) AS passed_stage1,
				LAG(COALESCE(c.passed_stage1, false)) OVER (PARTITION BY c.ticker ORDER BY c.as_of_date) AS prev_passed,
				ROW_NUMBER() OVER (PARTITION BY c.ticker ORDER BY c.as_of_date DESC) AS rn
			FROM v_pit_candidate_scores c
			WHERE c.index_name = ? AND c.method = ?
			  AND c.as_of_date IN (SELECT as_of_date FROM recent_10_dates)
		),
		flicker_stats AS (
			SELECT
				ticker,
				COUNT(CASE WHEN prev_passed IS NOT NULL AND passed_stage1 != prev_passed THEN 1 END) >= 2 AS is_flicker_flagged,
				COALESCE(MIN(CASE WHEN NOT passed_stage1 THEN rn END) - 1, COUNT(*)) AS consec_in_sessions
			FROM flicker_seq
			GROUP BY ticker
		),
		accel_pcts AS (
			SELECT
				ticker,
				PERCENT_RANK() OVER (ORDER BY COALESCE(score_accel, 0.0) ASC) * 100.0 AS accel_pct
			FROM v_pit_candidate_scores
			WHERE index_name = ? AND method = ? AND CAST(as_of_date AS VARCHAR) = ? AND COALESCE(passed_stage1, false) = true
		),
		scored AS (
			SELECT
				c.ticker,
				COALESCE(c.sector, 'Unknown') AS sector,
				COALESCE(c.passed_stage1, false) AS passed_stage1,
				COALESCE(c.data_fetch_failed, false) AS data_fetch_failed,
				COALESCE(c.rejection_reason, '') AS rejection_reason,
				COALESCE(c.raw_score, 0.0) AS raw_score,
				COALESCE(c.effective_score, 0.0) AS effective_score,
				COALESCE(c.vcp_ratio, 1.0) AS vcp_ratio,
				COALESCE(c.delivery_delta, 0.0) AS delivery_delta,
				COALESCE(c.composite_rs, 0.0) AS composite_rs,
				COALESCE(c.score_accel, 0.0) AS score_accel,
				COALESCE(c.selected, false) AS selected,
				CAST(c.as_of_date AS VARCHAR) AS dt,
				c.raw_score - LAG(c.raw_score, 1) OVER (PARTITION BY c.ticker ORDER BY c.as_of_date) AS delta_1d,
				c.raw_score - LAG(c.raw_score, 3) OVER (PARTITION BY c.ticker ORDER BY c.as_of_date) AS delta_3d
			FROM v_pit_candidate_scores c
			WHERE c.index_name = ? AND c.method = ?
			  AND c.as_of_date IN (SELECT as_of_date FROM recent_dates)
		)
		SELECT s.ticker, s.sector, s.passed_stage1, s.data_fetch_failed, s.rejection_reason,
		       s.raw_score, s.effective_score, s.vcp_ratio, s.delivery_delta, s.composite_rs, s.score_accel, s.selected,
		       s.delta_1d, COALESCE((%s), false) AS is_quarantined,
		       COALESCE(ap.accel_pct, 0.0),
		       COALESCE(fs.is_flicker_flagged, false),
		       COALESCE(fs.consec_in_sessions, 0)
		FROM scored s
		LEFT JOIN accel_pcts ap ON s.ticker = ap.ticker
		LEFT JOIN flicker_stats fs ON s.ticker = fs.ticker
		WHERE s.dt = ?;
	`, SQLQuarantinePredicate("s.delta_1d", "s.delta_3d", "s.vcp_ratio", "s.delivery_delta"))

	rows, err := p.db.QueryContext(ctx, query,
		indexName, method, asOfDate,
		indexName, method, asOfDate,
		indexName, method,
		indexName, method, asOfDate,
		indexName, method,
		asOfDate,
	)
	if err != nil {
		return nil, fmt.Errorf("query candidate scores for %s: %w", asOfDate, err)
	}
	defer rows.Close()
	out := make(map[string]paperCandScore)
	for rows.Next() {
		var c paperCandScore
		var d1 sql.NullFloat64
		if err := rows.Scan(&c.Ticker, &c.Sector, &c.PassedStage1, &c.DataFetchFailed,
			&c.RejectionReason, &c.RawScore, &c.EffectiveScore, &c.VCPRatio,
			&c.DeliveryDelta, &c.CompositeRS, &c.ScoreAccel, &c.Selected, &d1, &c.Quarantined,
			&c.ScoreAccel5DPct, &c.IsFlickerFlagged, &c.ConsecINSessions); err == nil {
			if d1.Valid {
				c.ScoreDelta1D = d1.Float64
				c.HasDelta1D = true
			}
			out[c.Ticker] = c
		}
	}
	return out, nil
}

func (p *DB) loadPaperPositions(ctx context.Context, indexName, method string) ([]*PaperPosition, error) {
	rows, err := p.db.QueryContext(ctx, `
		SELECT position_id, index_name, method, ticker, COALESCE(sector, 'Unknown'), status,
		       CAST(signal_date AS VARCHAR), COALESCE(CAST(entry_date AS VARCHAR), ''), entry_price, COALESCE(fill_source, ''),
		       allocated_capital, initial_capital, shares, fresh_cash_added,
		       entry_raw_score, entry_eff_score, entry_regime_r, curr_price, curr_eff_score,
		       COALESCE(CAST(exit_signal_date AS VARCHAR), ''), COALESCE(CAST(exit_date AS VARCHAR), ''), exit_price, COALESCE(exit_reason, ''),
		       realized_pnl_inr, realized_ret_pct, mfe_pct, mae_pct, days_held,
		       post_exit_5d_px, post_exit_5d_ret, post_exit_10d_px, post_exit_10d_ret, COALESCE(dilute_pending, false),
		       COALESCE(peak_close, 0.0), COALESCE(trail_armed, false), COALESCE(trail_stop_px, 0.0),
		       COALESCE(t21_decay_counterfactual_px, 0.0), COALESCE(t21_decay_counterfactual_date, ''), COALESCE(held_deliv_flight, false)
		FROM paper_ledger_positions
		WHERE index_name = ? AND method = ?
		ORDER BY signal_date ASC, ticker ASC;
	`, indexName, method)
	if err != nil {
		return nil, fmt.Errorf("load paper positions: %w", err)
	}
	defer rows.Close()
	var out []*PaperPosition
	for rows.Next() {
		pos := &PaperPosition{}
		var p5Px, p5Ret, p10Px, p10Ret sql.NullFloat64
		if err := rows.Scan(
			&pos.PositionID, &pos.IndexName, &pos.Method, &pos.Ticker, &pos.Sector, &pos.Status,
			&pos.SignalDate, &pos.EntryDate, &pos.EntryPrice, &pos.FillSource,
			&pos.AllocatedCapital, &pos.InitialCapital, &pos.Shares, &pos.FreshCashAdded,
			&pos.EntryRawScore, &pos.EntryEffScore, &pos.EntryRegimeR, &pos.CurrPrice, &pos.CurrEffScore,
			&pos.ExitSignalDate, &pos.ExitDate, &pos.ExitPrice, &pos.ExitReason,
			&pos.RealizedPnLINR, &pos.RealizedRetPct, &pos.MFEPct, &pos.MAEPct, &pos.DaysHeld,
			&p5Px, &p5Ret, &p10Px, &p10Ret, &pos.DilutePending,
			&pos.PeakClose, &pos.TrailArmed, &pos.TrailStopPx,
			&pos.T21DecayCounterfactualPx, &pos.T21DecayCounterfactualDate, &pos.HeldDelivFlight,
		); err == nil {
			if p5Px.Valid {
				v := p5Px.Float64
				pos.PostExit5DPx = &v
			}
			if p5Ret.Valid {
				v := p5Ret.Float64
				pos.PostExit5DRet = &v
			}
			if p10Px.Valid {
				v := p10Px.Float64
				pos.PostExit10DPx = &v
			}
			if p10Ret.Valid {
				v := p10Ret.Float64
				pos.PostExit10DRet = &v
			}
			if (pos.Status == PaperStatusOpen || pos.Status == PaperStatusExitPending) && pos.Shares > 0 && pos.CurrPrice > 0 {
				mv := pos.Shares * pos.CurrPrice
				pos.UnrealizedPnLINR = mv - pos.AllocatedCapital
				if pos.AllocatedCapital > 0 {
					pos.UnrealizedRetPct = (pos.UnrealizedPnLINR / pos.AllocatedCapital) * 100.0
				}
			}
			out = append(out, pos)
		}
	}
	return out, nil
}

func (p *DB) replacePaperLedgerState(
	ctx context.Context,
	indexName, method string,
	positions []*PaperPosition,
	events []paperEvent,
	dailies []paperDailyState,
) error {
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	for _, tbl := range []string{"paper_ledger_positions", "paper_ledger_events", "paper_ledger_daily"} {
		if _, err := tx.ExecContext(ctx, fmt.Sprintf("DELETE FROM %s WHERE index_name = ? AND method = ?;", tbl), indexName, method); err != nil {
			return err
		}
	}
	if err := insertPaperRowsTx(ctx, tx, positions, events, dailies); err != nil {
		return err
	}
	return tx.Commit()
}

func (p *DB) upsertPaperLedgerUpdates(
	ctx context.Context,
	indexName, method string,
	positions []*PaperPosition,
	events []paperEvent,
	dailies []paperDailyState,
) error {
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(ctx, "DELETE FROM paper_ledger_positions WHERE index_name = ? AND method = ?;", indexName, method); err != nil {
		return err
	}
	if err := insertPaperRowsTx(ctx, tx, positions, events, dailies); err != nil {
		return err
	}
	return tx.Commit()
}

func insertPaperRowsTx(
	ctx context.Context,
	tx *sql.Tx,
	positions []*PaperPosition,
	events []paperEvent,
	dailies []paperDailyState,
) error {
	for _, pos := range positions {
		var entryDate, exitSigDate, exitDate any
		if pos.EntryDate != "" {
			entryDate = pos.EntryDate
		}
		if pos.ExitSignalDate != "" {
			exitSigDate = pos.ExitSignalDate
		}
		if pos.ExitDate != "" {
			exitDate = pos.ExitDate
		}
		_, err := tx.ExecContext(ctx, `
			INSERT INTO paper_ledger_positions (
				position_id, index_name, method, ticker, sector, status,
				signal_date, entry_date, entry_price, fill_source,
				allocated_capital, initial_capital, shares, fresh_cash_added,
				entry_raw_score, entry_eff_score, entry_regime_r, curr_price, curr_eff_score,
				exit_signal_date, exit_date, exit_price, exit_reason,
				realized_pnl_inr, realized_ret_pct, mfe_pct, mae_pct, days_held,
				post_exit_5d_px, post_exit_5d_ret, post_exit_10d_px, post_exit_10d_ret, dilute_pending,
				peak_close, trail_armed, trail_stop_px, t21_decay_counterfactual_px, t21_decay_counterfactual_date, held_deliv_flight,
				updated_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP);
		`,
			pos.PositionID, pos.IndexName, pos.Method, pos.Ticker, pos.Sector, pos.Status,
			pos.SignalDate, entryDate, pos.EntryPrice, pos.FillSource,
			pos.AllocatedCapital, pos.InitialCapital, pos.Shares, pos.FreshCashAdded,
			pos.EntryRawScore, pos.EntryEffScore, pos.EntryRegimeR, pos.CurrPrice, pos.CurrEffScore,
			exitSigDate, exitDate, pos.ExitPrice, pos.ExitReason,
			pos.RealizedPnLINR, pos.RealizedRetPct, pos.MFEPct, pos.MAEPct, pos.DaysHeld,
			pos.PostExit5DPx, pos.PostExit5DRet, pos.PostExit10DPx, pos.PostExit10DRet, pos.DilutePending,
			pos.PeakClose, pos.TrailArmed, pos.TrailStopPx,
			pos.T21DecayCounterfactualPx, pos.T21DecayCounterfactualDate, pos.HeldDelivFlight,
		)
		if err != nil {
			return fmt.Errorf("insert paper position %s: %w", pos.PositionID, err)
		}
	}

	for _, ev := range events {
		_, err := tx.ExecContext(ctx, `
			INSERT OR REPLACE INTO paper_ledger_events (
				event_id, position_id, as_of_date, index_name, method, ticker,
				action, price, shares_delta, cash_delta, raw_score, eff_score, reason
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);
		`, ev.EventID, ev.PositionID, ev.AsOfDate, ev.IndexName, ev.Method, ev.Ticker,
			ev.Action, ev.Price, ev.SharesDelta, ev.CashDelta, ev.RawScore, ev.EffScore, ev.Reason)
		if err != nil {
			return fmt.Errorf("insert paper event %s: %w", ev.EventID, err)
		}
	}

	for _, d := range dailies {
		_, err := tx.ExecContext(ctx, `
			INSERT OR REPLACE INTO paper_ledger_daily (
				as_of_date, index_name, method, base_capital, fresh_cash_added,
				cash_balance, invested_market_value, total_equity,
				realized_pnl, unrealized_pnl, liquid_yield_inr, open_count, pending_count, logic_sig
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);
		`, d.AsOfDate, d.IndexName, d.Method, d.BaseCapital, d.FreshCashAdded,
			d.CashBalance, d.InvestedMarketValue, d.TotalEquity,
			d.RealizedPnL, d.UnrealizedPnL, d.LiquidYieldINR, d.OpenCount, d.PendingCount, d.LogicSig)
		if err != nil {
			return fmt.Errorf("insert paper daily %s: %w", d.AsOfDate, err)
		}
	}
	return nil
}

// AnalyzePaperLedger builds the summary, today's action diff, open positions, and recent closed trades.
func (p *DB) AnalyzePaperLedger(ctx context.Context, asOfDate, indexName, method string) (*PaperLedgerSummary, error) {
	indexName = NormalizeIndexName(indexName)
	var daily paperDailyState
	err := p.db.QueryRowContext(ctx, `
		SELECT CAST(as_of_date AS VARCHAR), index_name, method, base_capital, fresh_cash_added,
		       cash_balance, invested_market_value, total_equity,
		       realized_pnl, unrealized_pnl, COALESCE(liquid_yield_inr, 0.0), open_count, pending_count
		FROM paper_ledger_daily
		WHERE index_name = ? AND method = ? AND CAST(as_of_date AS VARCHAR) <= ?
		ORDER BY as_of_date DESC
		LIMIT 1;
	`, indexName, method, asOfDate).Scan(
		&daily.AsOfDate, &daily.IndexName, &daily.Method, &daily.BaseCapital, &daily.FreshCashAdded,
		&daily.CashBalance, &daily.InvestedMarketValue, &daily.TotalEquity,
		&daily.RealizedPnL, &daily.UnrealizedPnL, &daily.LiquidYieldINR, &daily.OpenCount, &daily.PendingCount,
	)
	if err != nil {
		return nil, err
	}

	positions, err := p.loadPaperPositions(ctx, indexName, method)
	if err != nil {
		return nil, err
	}

	totalCommitted := daily.BaseCapital + daily.FreshCashAdded
	totalRetPct := 0.0
	if totalCommitted > 0 {
		totalRetPct = ((daily.TotalEquity - totalCommitted) / totalCommitted) * 100.0
	}

	summary := &PaperLedgerSummary{
		AsOfDate:            daily.AsOfDate,
		BaseCapital:         daily.BaseCapital,
		FreshCashAdded:      daily.FreshCashAdded,
		CashBalance:         daily.CashBalance,
		InvestedMarketValue: daily.InvestedMarketValue,
		TotalEquity:         daily.TotalEquity,
		RealizedPnL:         daily.RealizedPnL,
		UnrealizedPnL:       daily.UnrealizedPnL,
		LiquidYieldINR:      daily.LiquidYieldINR,
		TotalReturnPct:      totalRetPct,
		OpenCount:           daily.OpenCount,
		PendingCount:        daily.PendingCount,
		TotalTrades:         len(positions),
	}

	var closedAll []PaperPosition
	var winSum, lossSum float64
	var winCnt, lossCnt, holdDaysSum int
	for _, pos := range positions {
		if pos.Status == PaperStatusClosed {
			closedAll = append(closedAll, *pos)
			holdDaysSum += pos.DaysHeld
			if pos.DaysHeld <= 3 {
				summary.WhipsawCount++
			}
			if pos.RealizedRetPct > 0 {
				winCnt++
				winSum += pos.RealizedRetPct
			} else if pos.RealizedRetPct < 0 {
				lossCnt++
				lossSum += pos.RealizedRetPct
			}
		} else {
			summary.OpenPositions = append(summary.OpenPositions, *pos)
		}
	}

	summary.ClosedTrades = len(closedAll)
	if summary.ClosedTrades > 0 {
		summary.WinRatePct = (float64(winCnt) / float64(summary.ClosedTrades)) * 100.0
		summary.AvgHoldDays = float64(holdDaysSum) / float64(summary.ClosedTrades)
	}
	if winCnt > 0 {
		summary.AvgWinPct = winSum / float64(winCnt)
	}
	if lossCnt > 0 {
		summary.AvgLossPct = lossSum / float64(lossCnt)
	}

	sort.Slice(closedAll, func(i, j int) bool {
		if closedAll[i].ExitDate != closedAll[j].ExitDate {
			return closedAll[i].ExitDate > closedAll[j].ExitDate
		}
		return closedAll[i].Ticker < closedAll[j].Ticker
	})
	if len(closedAll) > 10 {
		summary.RecentClosed = closedAll[:10]
	} else {
		summary.RecentClosed = closedAll
	}

	// Load today's events for explicit BUY / HOLD / LIQUIDATE action diff
	evtRows, err := p.db.QueryContext(ctx, `
		SELECT e.ticker,
		       COALESCE(NULLIF(p.sector, ''), (
		           SELECT c.sector FROM pit_candidate_scores c
		           WHERE c.ticker = e.ticker AND c.sector IS NOT NULL AND c.sector <> ''
		           ORDER BY c.as_of_date DESC LIMIT 1
		       ), 'Unknown'),
		       e.action, e.price,
		       COALESCE(p.allocated_capital, 0.0), e.eff_score, COALESCE(e.reason, '')
		FROM paper_ledger_events e
		LEFT JOIN paper_ledger_positions p ON e.position_id = p.position_id
		WHERE CAST(e.as_of_date AS VARCHAR) = ? AND e.index_name = ? AND e.method = ?
		ORDER BY CASE e.action
			WHEN 'EXIT_SIGNAL' THEN 1
			WHEN 'BUY_SIGNAL'  THEN 2
			WHEN 'CASH_SKIP'   THEN 3
			WHEN 'DILUTE_TRIM' THEN 4
			WHEN 'EXIT_FILL'    THEN 5
			WHEN 'BUY_FILL'     THEN 6
			WHEN 'HOLD'          THEN 7
			WHEN 'AVOID_SHADOW'  THEN 8
			WHEN 'NEG_RS_SHADOW' THEN 9
			ELSE 10
		END, e.ticker ASC;
	`, daily.AsOfDate, indexName, method)
	if err == nil {
		defer evtRows.Close()
		var rawActions []PaperActionItem
		for evtRows.Next() {
			var item PaperActionItem
			if err := evtRows.Scan(&item.Ticker, &item.Sector, &item.Action, &item.Price, &item.Capital, &item.EffScore, &item.Reason); err == nil {
				switch item.Action {
				case "BUY_SIGNAL":
					item.FillNote = "Pending T+1 9:30-10:30 AM"
				case "CASH_SKIP":
					item.FillNote = "Skipped (No Cash)"
				case "EXIT_SIGNAL":
					item.FillNote = "Liquidate T+1 9:30-10:30 AM"
				case "BUY_FILL", "EXIT_FILL":
					item.FillNote = "Filled today"
				case "DILUTE_TRIM":
					if strings.Contains(item.Reason, "T+1") || strings.Contains(item.Reason, "Pending") {
						item.FillNote = "Pending T+1 9:30-10:30 AM"
					} else {
						item.FillNote = "Filled today"
					}
				case "AVOID_SHADOW":
					item.FillNote = "Blocked (Shadow 1.0x)"
				case "NEG_RS_SHADOW":
					item.FillNote = "Shadow Diagnostic"
				default:
					item.FillNote = "Continue holding"
				}
				rawActions = append(rawActions, item)
			}
		}

		// FIX-02: Emit at most one row per ticker in TODAY'S ACTION DIFF.
		// Merge same-day HOLD posture into DILUTE_TRIM (Filled today) when a remaining tranche is held.
		idxByTicker := make(map[string]int, len(rawActions))
		for _, item := range rawActions {
			if existingIdx, seen := idxByTicker[item.Ticker]; seen {
				existing := &summary.TodayActions[existingIdx]
				if existing.Action == "DILUTE_TRIM" && existing.FillNote == "Filled today" && item.Action == "HOLD" {
					remStr := "remaining tranche"
					if existing.Capital > 0 {
						remStr = fmt.Sprintf("Remaining %s", FormatINR(existing.Capital, false))
					}
					existing.Reason = fmt.Sprintf("%s | %s HELD: %s", existing.Reason, remStr, item.Reason)
				} else if existing.Action == "BUY_SIGNAL" && item.Action == "NEG_RS_SHADOW" {
					existing.Reason = fmt.Sprintf("%s | %s", existing.Reason, item.Reason)
				}
				continue
			}
			idxByTicker[item.Ticker] = len(summary.TodayActions)
			summary.TodayActions = append(summary.TodayActions, item)
		}
	}

	return summary, nil
}

// FormatINR formats an INR amount compactly (e.g. ₹1,00,000 or +₹4,250).
func FormatINR(v float64, signed bool) string {
	sign := ""
	if signed {
		if v > 0 {
			sign = "+"
		} else if v < 0 {
			sign = "-"
			v = math.Abs(v)
		}
	} else if v < 0 {
		sign = "-"
		v = math.Abs(v)
	}
	rounded := int64(math.Round(v))
	s := fmt.Sprintf("%d", rounded)
	if len(s) <= 3 {
		return fmt.Sprintf("%s₹%s", sign, s)
	}
	// Indian numbering grouping: last 3 digits, then pairs
	last3 := s[len(s)-3:]
	rest := s[:len(s)-3]
	var parts []string
	for len(rest) > 2 {
		parts = append([]string{rest[len(rest)-2:]}, parts...)
		rest = rest[:len(rest)-2]
	}
	if rest != "" {
		parts = append([]string{rest}, parts...)
	}
	return fmt.Sprintf("%s₹%s,%s", sign, strings.Join(parts, ","), last3)
}

// computeT21TrailStop computes the ENH-00 non-decreasing price-level trailing stop:
// Trail_Stop_t = max(Trail_Stop_{t-1}, Entry_Price, Peak_Close - k_atr * ATR(14), peakFloorPct * Peak_Close).
// On Day 21 initialization, priorStop is 0 so there is no prior-stop term.
func computeT21TrailStop(priorStop, entryPrice, peakClose, atr14, kATR, peakFloorPct float64) float64 {
	stop := entryPrice
	if priorStop > stop {
		stop = priorStop
	}
	if peakClose > 0 {
		if peakFloorPct > 0 {
			if floorLeg := peakFloorPct * peakClose; floorLeg > stop {
				stop = floorLeg
			}
		}
		if atr14 > 0 && kATR > 0 {
			if atrLeg := peakClose - kATR*atr14; atrLeg > stop {
				stop = atrLeg
			}
		}
	}
	return math.Round(stop*100.0) / 100.0
}

// lookupTickerATR14 computes the 14-day close-to-close ATR for ticker as of <= asOfDate.
func (p *DB) lookupTickerATR14(ctx context.Context, ticker, asOfDate string) float64 {
	if p == nil || p.db == nil {
		return 0
	}
	rows, err := p.db.QueryContext(ctx, `
		SELECT close FROM prices
		WHERE ticker = ? AND date <= ? AND close > 0
		ORDER BY date DESC
		LIMIT 15;
	`, ticker, asOfDate)
	if err != nil {
		return 0
	}
	defer rows.Close()
	var closes []float64
	for rows.Next() {
		var c float64
		if err := rows.Scan(&c); err == nil {
			closes = append(closes, c)
		}
	}
	if len(closes) < 2 {
		return 0
	}
	// closes are DESC; |c_t - c_{t-1}| is identical regardless of order
	n := len(closes) - 1
	if n > 14 {
		n = 14
	}
	sumTR := 0.0
	for i := 0; i < n; i++ {
		sumTR += math.Abs(closes[i] - closes[i+1])
	}
	return sumTR / float64(n)
}

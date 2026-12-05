package pithistory

import "time"

// ============================================================================
// 0. EXECUTIVE SUMMARY & DAILY ACTION FEED
// ============================================================================

type AnalysisOptions struct {
	Mode            string `json:"mode"`         // "daily" (default: Parts A-C) or "audit" (Parts A-D)
	FullHistory     bool   `json:"full_history"` // true: all recorded PIT runs; false: 15-session window + anchors
	MarketOverride  string `json:"market_override"`
	LookbackDays    int    `json:"lookback_days"`
	Verbose         bool   `json:"verbose"`
	ReportPath      string `json:"report_path,omitempty"`
	ReportTimestamp string `json:"report_timestamp,omitempty"`
}

type ActionDecision struct {
	ExecutionDirective string   `json:"execution_directive"`
	MonitorNote        string   `json:"monitor_note"`
	PortfolioNote      string   `json:"portfolio_note"`
	WatchPriority      string   `json:"watch_priority"`
	DataWarningNotice  string   `json:"data_warning_notice"`
	ManualCheckLines   []string `json:"manual_check_lines,omitempty"`
}

type ExecutiveSummaryReport struct {
	AsOfDate           string         `json:"as_of_date"`
	REff               float64        `json:"r_eff"`
	RegimeState        string         `json:"regime_state"`
	HurdlePts          float64        `json:"hurdle_pts"`
	RawVelocity        float64        `json:"raw_velocity"`
	ReEntryHorizonText string         `json:"re_entry_horizon_text"`
	TopCandidateText   string         `json:"top_candidate_text"`
	TopCandidateGap    float64        `json:"top_candidate_gap"`
	ShadowModeText     string         `json:"shadow_mode_text"`
	ActiveHoldingCount int                 `json:"active_holding_count"`
	ActiveHoldingsText string              `json:"active_holdings_text"`
	ActiveHoldingItems []ActiveHoldingItem      `json:"active_holding_items,omitempty"`
	PortfolioState     *CanonicalPortfolioState `json:"-"`
	CashPct            float64                  `json:"cash_pct"`
	SectorCapsText     string         `json:"sector_caps_text"`
	HysteresisText     string         `json:"hysteresis_text"`
	Stage1Survivors    int            `json:"stage1_survivors"`
	TotalConstituents  int            `json:"total_constituents"`
	PassRate           float64        `json:"pass_rate"`
	PrimaryBottleneck  string         `json:"primary_bottleneck"`
	P90Score           float64        `json:"p90_score"`
	P50Score           float64        `json:"p50_score"`
	P25Score           float64        `json:"p25_score"`
	P90P50Spread       float64        `json:"p90_p50_spread"`
	P90CompressionText string         `json:"p90_compression_text"`
	CompressionStatus  string         `json:"compression_status"`
	NearMissCount      int            `json:"near_miss_count"`
	PEADTrackingCount  int            `json:"pead_tracking_count"`
	PEADGraduatedCount int            `json:"pead_graduated_count"`
	PEADInvalidCount   int            `json:"pead_invalid_count"`
	PEADExpiredCount   int            `json:"pead_expired_count"`
	RecentGraduateText string         `json:"recent_graduate_text"`
	ActionableCoils    string         `json:"actionable_coils"`
	NearMissROCEText   string         `json:"near_miss_roce_text"`
	FactorT21Text      string         `json:"factor_t21_text"`
	FactorT5T10Text    string         `json:"factor_t5_t10_text"`
	RadarSurfacedCount int            `json:"radar_surfaced_count"`
	RadarTopTickers    string         `json:"radar_top_tickers"`
	ScoreShiftCount    int            `json:"score_shift_count"`
	ScoreShiftNote     string         `json:"score_shift_note"`
	TopInflows         string         `json:"top_inflows"`
	TopOutflows        string         `json:"top_outflows"`
	PricesStaleCount   int            `json:"prices_stale_count"`
	MissingDataCount   int            `json:"missing_data_count"`
	LaunchpadStrong    string         `json:"launchpad_strong"`
	LaunchpadAccum     string         `json:"launchpad_accum"`
	LaunchpadQuarant   int            `json:"launchpad_quarant"`
	TopCandidateRaw    float64              `json:"top_candidate_raw"`
	TopCandidateEff    float64              `json:"top_candidate_eff"`
	DeferredEntries    []EntryOverextStatus `json:"deferred_entries,omitempty"`
	ReEntry            *ReEntryStatus       `json:"re_entry,omitempty"`
	Decision           ActionDecision       `json:"decision"`
}

// ============================================================================
// 1. STAGE-1 HARD FILTER ATTRITION & ELIMINATION BOTTLENECKS
// ============================================================================

type AttritionItem struct {
	Category       string  `json:"category"`
	Count          int     `json:"count"`
	PctEliminated  float64 `json:"pct_eliminated"`
	PctTotalPool   float64 `json:"pct_total_pool"`
}

type AttritionReport struct {
	AsOfDate          string          `json:"as_of_date"`
	TotalConstituents int             `json:"total_constituents"`
	Stage1Survivors   int             `json:"stage1_survivors"`
	EliminatedTotal   int             `json:"eliminated_total"`
	PassRate          float64         `json:"pass_rate"`
	ElimRate          float64         `json:"elim_rate"`
	NearMissCount     int             `json:"near_miss_count"`
	MissingDataCount  int             `json:"missing_data_count"`
	Breakdown         []AttritionItem `json:"breakdown"`
}

// ============================================================================
// 2. CONTINUOUS MARKET REGIME SENTRY & DYNAMIC CAPITAL PRESERVATION
// ============================================================================

type RegimeRunItem struct {
	AsOfDate       string  `json:"as_of_date"`
	Policy         string  `json:"policy"`
	RRaw           float64 `json:"r_raw"`
	RRawStr        string  `json:"r_raw_str"`
	REff           float64 `json:"r_eff"`
	Hurdle         float64 `json:"hurdle"`
	Stage1Count    int     `json:"stage1_count"`
	HurdlePass     int     `json:"hurdle_pass"`
	HrdlPassStr    string  `json:"hrdl_pass_str"`
	AllocDrops     int     `json:"alloc_drops"`
	HystKept       int     `json:"hyst_kept"`
	SelectedCount  int     `json:"selected_count"`
	BelowBarCount  int     `json:"below_bar_count"`
	EqWeight       float64 `json:"eq_weight"`
	CashWeight     float64 `json:"cash_weight"`
	DataStatus     string  `json:"data_status"`
}

type ReEntryStatus struct {
	CurrentREff          float64 `json:"current_r_eff"`
	CurrentHurdle        float64 `json:"current_hurdle"`
	TopCandidate         string  `json:"top_candidate"`
	TopRawScore          float64 `json:"top_raw_score"`
	TopSmoothedScore     float64 `json:"top_smoothed_score"`
	TopEffScore          float64 `json:"top_eff_score"`
	HurdleGap            float64 `json:"hurdle_gap"`
	RequiredR            float64 `json:"required_r"`
	ExpansionNeeded      float64 `json:"expansion_needed"`
	RawVelocity          float64 `json:"raw_velocity"`
	BaseSessions         int     `json:"base_sessions"`
	ConservativeSessions int     `json:"conservative_sessions"`
	VelocityStatus       string  `json:"velocity_status"`
	SessionsToHurdle     string  `json:"sessions_to_hurdle"`
	SmoothedEffT1        float64 `json:"smoothed_eff_t1"`
	FloorOptimistic      float64 `json:"floor_optimistic"`
	FloorStress          float64 `json:"floor_stress"`
	IsRegimeFragile      bool    `json:"is_regime_fragile"`
	FragilityNote        string  `json:"fragility_note"`
	BlockerNature        string  `json:"blocker_nature"`
	LagPeakRisk          bool    `json:"lag_peak_risk"`
}

type RegimeSentryReport struct {
	Runs            []RegimeRunItem          `json:"runs"`
	ReEntry         *ReEntryStatus           `json:"re_entry,omitempty"`
	BinaryRuns      int                      `json:"binary_runs"`
	LadderRuns      int                      `json:"ladder_runs"`
	LegacyReadiness PolicyExpansionReadiness `json:"legacy_readiness"`
	BinaryReadiness PolicyExpansionReadiness `json:"binary_readiness"`
}

// ============================================================================
// 3. CROSS-SECTIONAL SCORE QUANTILES & PILLAR AVERAGES
// ============================================================================

type QuantileAverages struct {
	AsOfDate string  `json:"as_of_date"`
	P90      float64 `json:"p90"`
	P75      float64 `json:"p75"`
	P50      float64 `json:"p50"`
	P40      float64 `json:"p40"`
	P25      float64 `json:"p25"`
	AvgRS    float64 `json:"avg_rs"`
	AvgVCP   float64 `json:"avg_vcp"`
	AvgRVOL  float64 `json:"avg_rvol"`
	AvgDeliv float64 `json:"avg_deliv"`
}

type QuantilesReport struct {
	Historical []QuantileAverages `json:"historical"`
}

// ============================================================================
// 4. SECTOR CONCENTRATION & SECTOR CAP DEFENSE
// ============================================================================

type CounterfactualCandidate struct {
	Rank           int     `json:"rank"`
	Ticker         string  `json:"ticker"`
	Sector         string  `json:"sector"`
	RawScore       float64 `json:"raw_score"`
	SmoothedScore  float64 `json:"smoothed_score"`
	EffectiveScore float64 `json:"effective_score"`
	SpotHurdle     float64 `json:"spot_hurdle"`
	SpotGap        float64 `json:"spot_gap"`
	EffGap         float64 `json:"eff_gap"`
	DisqualReason  string  `json:"disqual_reason"`
	HurdleGap      float64 `json:"hurdle_gap"`
	HypoWeight     float64 `json:"hypo_weight"`
	LaunchpadState string  `json:"launchpad_state"`
	Status         string  `json:"status"`
}

type UnifiedSectorItem struct {
	Sector         string  `json:"sector"`
	LegacyPool     int     `json:"legacy_pool"`
	ShadowPool     int     `json:"shadow_pool"`
	Rescued        int     `json:"rescued"`
	Selected       int     `json:"selected"`
	AllocatedWt    float64 `json:"allocated_wt"`
	MaxAlloc       int     `json:"max_alloc"`
	ExcessAbsorbed int     `json:"excess_absorbed"`
	CapState       string  `json:"cap_state"`
}

type SectorDefenseItem struct {
	Sector        string  `json:"sector"`
	Stage1Count   int     `json:"stage1_count"`
	SelectedCount int     `json:"selected_count"`
	TotalWeight   float64 `json:"total_weight"`
	CapState      string  `json:"cap_state"`
}

type SectorSkipAttribution struct {
	Ticker            string  `json:"ticker"`
	Sector            string  `json:"sector"`
	RawScore          float64 `json:"raw_score"`
	OverallRank       int     `json:"overall_rank"`
	WinnerTicker      string  `json:"winner_ticker"`
	WinnerOverallRank int     `json:"winner_overall_rank"`
}

type SectorDefenseReport struct {
	AsOfDate           string                    `json:"as_of_date"`
	SelectedCount      int                       `json:"selected_count"`
	CashPreservation   bool                      `json:"cash_preservation"`
	RegimeMultiplier   float64                   `json:"regime_multiplier"`
	Hurdle             float64                   `json:"hurdle"`
	Stage1Survivors    int                       `json:"stage1_survivors"`
	IsZeroAlloc        bool                      `json:"is_zero_alloc"`
	Sectors            []SectorDefenseItem       `json:"sectors,omitempty"`
	UnifiedSectors     []UnifiedSectorItem       `json:"unified_sectors,omitempty"`
	CounterfactualTop5 []CounterfactualCandidate `json:"counterfactual_top5,omitempty"`
	SectorSkips        []SectorSkipAttribution   `json:"sector_skips,omitempty"`
	SkippedNames       []string                  `json:"skipped_names,omitempty"`
	CapExplanations    []string                  `json:"cap_explanations,omitempty"`
}

// ============================================================================
// 5. SIGNIFICANT SCORE SHIFTS & TRAJECTORY (|Δ| >= 4.0 pts)
// ============================================================================

type TrajectoryShiftItem struct {
	Ticker        string  `json:"ticker"`
	Sector        string  `json:"sector"`
	PrevScore     float64 `json:"prev_score"`
	CurrScore     float64 `json:"curr_score"`
	ScoreShift    float64 `json:"score_shift"`
	PriceChange   float64 `json:"price_change"`
	VCPRatio      float64 `json:"vcp_ratio"`
	CompositeRS   float64 `json:"composite_rs"`
	DeliveryDelta float64 `json:"delivery_delta"`
	ShiftDriver   string  `json:"shift_driver"`
}

type TrajectoryShiftCandidate struct {
	Ticker        string   `json:"ticker"`
	Sector        string   `json:"sector"`
	ST0           float64  `json:"s_t0"`
	ST1           float64  `json:"s_t1"`
	ST2           float64  `json:"s_t2"`
	Delta1D       float64  `json:"delta_1d"`
	Delta3D       *float64 `json:"delta_3d,omitempty"`
	VCPRatio      float64  `json:"vcp_ratio"`
	DeliveryDelta float64  `json:"delivery_delta"`
	Pattern       string   `json:"pattern"`
	Footprint     string   `json:"footprint"`
}

type TrajectoryShiftReport struct {
	AsOfDate          string                     `json:"as_of_date"`
	PrevAsOfDate      string                     `json:"prev_as_of_date"`
	CalibrationNotice bool                       `json:"calibration_notice"`
	TotalShifts       int                        `json:"total_shifts"`
	Gainers           []TrajectoryShiftItem      `json:"gainers"`
	Decliners         []TrajectoryShiftItem      `json:"decliners"`
	DeclinerMap       map[string]bool            `json:"-"`
	SectorAlerts      []string                   `json:"sector_alerts,omitempty"`
	Surges            []TrajectoryShiftCandidate `json:"surges,omitempty"`
	Drops             []TrajectoryShiftCandidate `json:"drops,omitempty"`
}

// ============================================================================
// 7. PRE-BREAKOUT LAUNCHPAD: RUNWAY & ACCUMULATION VELOCITY
// ============================================================================

type ValuationCushionSummary struct {
	UndervaluedCount     int      `json:"undervalued_count"`
	FairlyValuedCount    int      `json:"fairly_valued_count"`
	OvervaluedCount      int      `json:"overvalued_count"`
	TotalCount           int      `json:"total_count"`
	MedianUpside         *float64 `json:"median_upside,omitempty"`
	UniverseTotal        int      `json:"universe_total"`
	UniverseMedianUpside *float64 `json:"universe_median_upside,omitempty"`
}

type LaunchpadCandidate struct {
	Ticker              string   `json:"ticker"`
	Sector              string   `json:"sector"`
	EffectiveScore      float64  `json:"effective_score"`
	HurdleGap           float64  `json:"hurdle_gap"`
	VCPRatio            float64  `json:"vcp_ratio"`
	DeliveryDelta       float64  `json:"delivery_delta"`
	CompositeRS         float64  `json:"composite_rs"`
	ScoreCV             float64  `json:"score_cv"`
	ST0                 float64  `json:"s_t0"`
	ST1                 float64  `json:"s_t1"`
	ST2                 float64  `json:"s_t2"`
	Delta1D             *float64 `json:"delta_1d,omitempty"`
	Delta3D             *float64 `json:"delta_3d,omitempty"`
	IgnitionStreak      int      `json:"ignition_streak"`
	IsFirstTrigger      bool     `json:"is_first_trigger"`
	State               string   `json:"state"`
	VelocityPattern     string   `json:"velocity_pattern"`
	TrajectoryTag       string   `json:"trajectory_tag,omitempty"`
	TrajectoryClass     string   `json:"trajectory_class,omitempty"`
	PillarTag           string   `json:"pillar_tag,omitempty"`
	RVOLZ               float64  `json:"rvol_z,omitempty"`
	DiagnosticFootprint string   `json:"diagnostic_footprint"`
	FairPrice           *float64 `json:"fair_price,omitempty"`
	UpsidePct           *float64 `json:"upside_pct,omitempty"`
	Verdict             string   `json:"verdict"`
}

// LaunchpadAlphaAuditRow represents empirical forward returns and MFE/MAE excursions for a Launchpad tier.
type LaunchpadAlphaAuditRow struct {
	Tier         string   `json:"tier"`
	TotalSamples int      `json:"total_samples"`
	NEff         int      `json:"n_eff,omitempty"`
	N5D          int      `json:"n_5d"`
	MedRet5D     *float64 `json:"med_ret_5d,omitempty"`
	WinRate5D    *float64 `json:"win_rate_5d,omitempty"`
	N10D         int      `json:"n_10d"`
	MedRet10D    *float64 `json:"med_ret_10d,omitempty"`
	WinRate10D   *float64 `json:"win_rate_10d,omitempty"`
	N21D         int      `json:"n_21d"`
	MedRet21D    *float64 `json:"med_ret_21d,omitempty"`
	WinRate21D   *float64 `json:"win_rate_21d,omitempty"`
	LiqRel21D    *float64 `json:"liq_rel_21d,omitempty"`
	MedMFE10D    *float64 `json:"med_mfe_10d,omitempty"`
	MedMAE10D    *float64 `json:"med_mae_10d,omitempty"`
	MedMAE21D    *float64 `json:"med_mae_21d,omitempty"`
	Clust21Lo    *float64 `json:"clust_21_lo,omitempty"`
	Clust21Hi    *float64 `json:"clust_21_hi,omitempty"`
	ClustOK      bool     `json:"clust_ok,omitempty"`
	FDRQ21       *float64 `json:"fdr_q_21,omitempty"`
}

type LaunchpadAlphaAuditReport struct {
	Rows          []LaunchpadAlphaAuditRow `json:"rows"`
	ProvenanceMix string                   `json:"provenance_mix,omitempty"`
}

// ArmedHistoryCandidate represents a historical constituent classified as LAUNCHPAD-ARMED.
type ArmedHistoryCandidate struct {
	Date             string   `json:"date"`
	Ticker           string   `json:"ticker"`
	Tier             string   `json:"tier"`   // "ARMED-ACTIVE" or "ARMED-GUARDED"
	Streak           string   `json:"streak"` // "1d ⚡" or "2d+"
	RawScore         float64  `json:"raw_score"`
	EffectiveScore   float64  `json:"effective_score"`
	RegimeMultiplier float64  `json:"regime_multiplier"`
	VCPRatio         float64  `json:"vcp_ratio"`
	DeliveryDelta    float64  `json:"delivery_delta"`
	CompositeRS      float64  `json:"composite_rs"`
	Delta1D          float64  `json:"delta_1d"`
	Delta3D          *float64 `json:"delta_3d,omitempty"`
	Sector           string   `json:"sector"`
	ArmedPrice       *float64 `json:"armed_price,omitempty"`
	LatestPrice      *float64 `json:"latest_price,omitempty"`
	ReturnPct        *float64 `json:"return_pct,omitempty"`
	MFE10D           *float64 `json:"mfe_10d,omitempty"`
	MAE10D           *float64 `json:"mae_10d,omitempty"`
	Return10D        *float64 `json:"return_10d,omitempty"`
	LifecycleBadge   string   `json:"lifecycle_badge"`
}

type LaunchpadPEADGraduation struct {
	Ticker         string  `json:"ticker"`
	EntryDate      string  `json:"entry_date"`
	GapPct         float64 `json:"gap_pct"`
	GraduatedScore float64 `json:"graduated_score"`
	DaysElapsed    int     `json:"days_elapsed"`
	InStage1Pool   bool    `json:"in_stage1_pool"`
	GraduatedDate  string  `json:"graduated_date,omitempty"`
	DaysSinceGrad  int     `json:"days_since_grad,omitempty"`
}

type LaunchpadRunwayReport struct {
	AsOfDate             string                     `json:"as_of_date"`
	MacroMultiplier      float64                    `json:"macro_multiplier"`
	CurrentHurdle        float64                    `json:"current_hurdle"`
	ValuationCushion     *ValuationCushionSummary   `json:"valuation_cushion,omitempty"`
	Candidates           []LaunchpadCandidate       `json:"candidates"`
	QuarantinedCount     int                        `json:"quarantined_count"`
	HighQuarantinedCount int                        `json:"high_quarantined_count"`
	PEADGraduations      []LaunchpadPEADGraduation  `json:"pead_graduations,omitempty"`
	AlphaAudit           *LaunchpadAlphaAuditReport `json:"alpha_audit,omitempty"`
}

// ============================================================================
// 8A. STEALTH ACCUMULATION & NEAR-MISS RADAR
// ============================================================================

type NearMissCandidate struct {
	Ticker           string  `json:"ticker"`
	Sector           string  `json:"sector"`
	Tier             string  `json:"tier"`
	TrackedDays      int     `json:"tracked_days"`
	Day1ChgPct       float64 `json:"day1_chg_pct"`
	DeliveryDelta    float64 `json:"delivery_delta"`
	CompositeRS      float64 `json:"composite_rs"`
	VCPRatio         float64 `json:"vcp_ratio"`
	GateCode         string  `json:"gate_code"`
	BottleneckDetail string  `json:"bottleneck_detail"`
}

type NearMissRadarReport struct {
	Candidates      []NearMissCandidate `json:"candidates"`
	TapeAvgDelivery float64             `json:"tape_avg_delivery"`
}

// ============================================================================
// 9. DAILY TOP PRICE GAINERS & FACTOR ATTRIBUTION
// ============================================================================

type DailyG1Row struct {
	Ticker      string   `json:"ticker"`
	Sector      string   `json:"sector"`
	PrevClose   float64  `json:"prev_close"`
	CurrClose   float64  `json:"curr_close"`
	PctGain     float64  `json:"pct_gain"`
	RawScore    float64  `json:"raw_score"`
	PoolRank    int      `json:"pool_rank"`
	TotalPool   int      `json:"total_pool"`
	LPStateT1   string   `json:"lp_state_t1"`
	Delta1D     *float64 `json:"delta_1d,omitempty"`
	Delta3D     *float64 `json:"delta_3d,omitempty"`
	CFRank      *int     `json:"cf_rank,omitempty"`
	RadarDays   int      `json:"radar_days"`
	FirstDate   string   `json:"first_date"`
	DaysCleared int      `json:"days_cleared"`
	ConsecDays  int      `json:"consec_days"`
	RVOLZ       float64  `json:"rvol_z"`
	DelivDelta  float64  `json:"deliv_delta"`
	CompositeRS float64  `json:"composite_rs"`
	VCPRatio    float64  `json:"vcp_ratio"`
	EarnInfo    string   `json:"earn_info"`
	ScoreCV     float64  `json:"score_cv"`
	EventSignal string   `json:"event_signal"`
}

type DailyG2Row struct {
	Ticker       string  `json:"ticker"`
	PrevClose    float64 `json:"prev_close"`
	CurrClose    float64 `json:"curr_close"`
	PctGain      float64 `json:"pct_gain"`
	GateCode     string  `json:"gate_code"`
	ProxDeltaStr string  `json:"prox_delta_str"`
	DaysBlocked  int     `json:"days_blocked"`
	Streak9B     int     `json:"streak_9b"`
	EstScore     float64 `json:"est_score"`
	ProjRank     int     `json:"proj_rank"`
	TotalPool    int     `json:"total_pool"`
	DelivDelta   float64 `json:"deliv_delta"`
	CompositeRS  float64 `json:"composite_rs"`
	EarnInfo     string  `json:"earn_info"`
	OverlapStr   string  `json:"overlap_str"`
	BotDetail    string  `json:"bot_detail"`
	CleanDetail  string  `json:"clean_detail"`
	IsNearMiss   bool    `json:"is_near_miss"`
	NearMissMsg  string  `json:"near_miss_msg"`
	IsImproving  bool    `json:"is_improving"`
	ImprovingMsg string  `json:"improving_msg"`
}

type DailyGainersReport struct {
	AsOfDate         string       `json:"as_of_date"`
	PrevDate         string       `json:"prev_date"`
	IndexName        string       `json:"index_name"`
	QualifiedGainers []DailyG1Row `json:"qualified_gainers"`
	UniversalGainers []DailyG2Row `json:"universal_gainers"`
	BroadPoolAvgGain float64      `json:"broad_pool_avg_gain"`
	TapeSeverity     string       `json:"tape_severity"`
	TapeGradingMsg   string       `json:"tape_grading_msg"`
	TailSurvivorPct  float64      `json:"tail_survivor_pct"`
	StealthArmedPct  float64      `json:"stealth_armed_pct"`
	TopQuartilePct   float64      `json:"top_quartile_pct"`
	TapeZ            float64      `json:"tape_z,omitempty"`
	TapeZOK          bool         `json:"tape_z_ok,omitempty"`
	TapeZLabel       string       `json:"tape_z_label,omitempty"`
}

// ============================================================================
// 10. STAGE-1 SHADOW MODE DIVERGENCE
// ============================================================================

type ShadowRescuedCandidate struct {
	Ticker           string   `json:"ticker"`
	Sector           string   `json:"sector"`
	RawScore         float64  `json:"raw_score"`
	ROCE             float64  `json:"roce"`
	DeliveryDelta    float64  `json:"delivery_delta"`
	CompositeRS      float64  `json:"composite_rs"`
	PAT              *float64 `json:"pat,omitempty"`
	CFO              *float64 `json:"cfo,omitempty"`
	ReliefPass       bool     `json:"relief_pass"`
	Disqualification string   `json:"disqualification"`
}

type ShadowDivergenceReport struct {
	AsOfDate         string                   `json:"as_of_date"`
	IndexName        string                   `json:"index_name"`
	Method           string                   `json:"method"`
	TotalEvaluated   int                      `json:"total_evaluated"`
	DirectPassCount  int                      `json:"direct_pass_count"`
	RescuedCount     int                      `json:"rescued_count"`
	ReliefPassRate   float64                  `json:"relief_pass_rate"`
	RescuedList      []ShadowRescuedCandidate `json:"rescued_list"`
}

// ============================================================================
// 11. GATE CHURN RATE & POOL STABILITY OSCILLATOR
// ============================================================================

type GateChurnRow struct {
	AsOfDate    string  `json:"as_of_date"`
	TotalPool   int     `json:"total_pool"`
	NewEntrants int     `json:"new_entrants"`
	ExitedPool  int     `json:"exited_pool"`
	ChurnRate   float64 `json:"churn_rate"`
	Status      string  `json:"status"`
}

type BoundaryExitRow struct {
	Ticker     string  `json:"ticker"`
	Sector     string  `json:"sector"`
	PriorScore float64 `json:"prior_score"`
	ExitGate   string  `json:"exit_gate"`
	Detail     string  `json:"detail"`
}

type FlickerWatchlistRow struct {
	Ticker       string `json:"ticker"`
	Sector       string `json:"sector"`
	Crossings    int    `json:"crossings"`
	CurrentState string `json:"current_state"`
	HistoryStr   string `json:"history_str"`
}

type GateChurnReport struct {
	Historical []GateChurnRow        `json:"historical"`
	Exits      []BoundaryExitRow     `json:"exits"`
	Watchlist  []FlickerWatchlistRow `json:"watchlist"`
}

// ============================================================================
// 12. REGIME-CONDITIONAL FORWARD RETURN STRATIFICATION
// ============================================================================

type RegimeStratificationBand struct {
	BandName        string  `json:"band_name"`
	DatesCount      int     `json:"dates_count"`
	SamplesCount    int     `json:"samples_count"`
	AvgScore        float64 `json:"avg_score"`
	Avg21DRet       float64 `json:"avg_21d_ret"`
	Bench21DRet     float64 `json:"bench_21d_ret"`
	ExcessAlpha     float64 `json:"excess_alpha"`
	WinRate         float64 `json:"win_rate"`
	AlphaHitPct     float64 `json:"alpha_hit_pct"`
	GuardrailStatus string  `json:"guardrail_status"`
}

type RegimeStratificationReport struct {
	Bands []RegimeStratificationBand `json:"bands"`
}

// ============================================================================
// MASTER ANALYSIS RESULT CONTAINER
// ============================================================================

type DeepAnalysisResult struct {
	AsOfDate          string                      `json:"as_of_date"`
	IndexName         string                      `json:"index_name"`
	Method            string                      `json:"method"`
	GeneratedAt       time.Time                   `json:"generated_at"`
	Attrition         *AttritionReport            `json:"attrition,omitempty"`
	RegimeSentry      *RegimeSentryReport         `json:"regime_sentry,omitempty"`
	Quantiles         *QuantilesReport            `json:"quantiles,omitempty"`
	SectorDefense     *SectorDefenseReport        `json:"sector_defense,omitempty"`
	TrajectoryShifts  *TrajectoryShiftReport      `json:"trajectory_shifts,omitempty"`
	LaunchpadRunway   *LaunchpadRunwayReport      `json:"launchpad_runway,omitempty"`
	NearMissRadar     *NearMissRadarReport        `json:"near_miss_radar,omitempty"`
	DailyGainers      *DailyGainersReport         `json:"daily_gainers,omitempty"`
	ShadowDivergence  *ShadowDivergenceReport     `json:"shadow_divergence,omitempty"`
	GateChurn         *GateChurnReport            `json:"gate_churn,omitempty"`
	StratifiedReturns *RegimeStratificationReport `json:"stratified_returns,omitempty"`
}

// ============================================================================
// RUN HISTORY & DATA INTEGRITY MODELS
// ============================================================================

type RunSummaryRow struct {
	CreatedAt           time.Time `json:"created_at"`
	AsOfDate            string    `json:"as_of_date"`
	IndexName           string    `json:"index_name"`
	Method              string    `json:"method"`
	RegimeMultiplier    float64   `json:"regime_multiplier"`
	TotalConstituents   int       `json:"total_constituents"`
	Stage1Survivors     int       `json:"stage1_survivors"`
	SelectedCount       int       `json:"selected_count"`
	Pillar4Uncalibrated bool      `json:"pillar4_uncalibrated"`
	RRaw                float64   `json:"r_raw"`
	REff                float64   `json:"r_eff"`
	BenchLastBar        string    `json:"bench_last_bar"`
	BreadthLastBar      string    `json:"breadth_last_bar"`
	SelectionPolicy     string    `json:"selection_policy,omitempty"`
	EngineCommit        string    `json:"engine_commit,omitempty"`
	ConfigSHA           string    `json:"config_sha,omitempty"`
	CaptureMode         string    `json:"capture_mode,omitempty"`
}

// ProvenanceSummary aggregates run provenance counts across the PIT history window (ENH-1.1).
type ProvenanceSummary struct {
	TotalRuns          int    `json:"total_runs"`
	LiveCount          int    `json:"live_count"`
	RecomputedCount    int    `json:"recomputed_count"`
	UnknownCount       int    `json:"unknown_count"`
	DirtyCount         int    `json:"dirty_count"`
	CleanLiveCount     int    `json:"clean_live_count"`
	DistinctConfigSHAs int    `json:"distinct_config_shas"`
	MixLabel           string `json:"mix_label"`
}

type CandidateHistoryRow struct {
	AsOfDate       string  `json:"as_of_date"`
	IndexName      string  `json:"index_name"`
	Method         string  `json:"method"`
	RawScore       float64 `json:"raw_score"`
	EffectiveScore float64 `json:"effective_score"`
	CompositeRS    float64 `json:"composite_rs"`
	VCPRatio       float64 `json:"vcp_ratio"`
	RVOLZScore     float64 `json:"rvol_z_score"`
	DecayedPP      float64 `json:"decayed_pp"`
	DeliveryDelta  float64 `json:"delivery_delta"`
	FinalWeight    float64 `json:"final_weight"`
	PassedStage1   bool    `json:"passed_stage1"`
	Selected       bool    `json:"selected"`
}

type DataIntegrityResult struct {
	TotalCandidates  int      `json:"total_candidates"`
	FailedCandidates int      `json:"failed_candidates"`
	FailurePct       float64  `json:"failure_pct"`
	FlaggedTickers   []string `json:"flagged_tickers"`
}

type ActiveHoldingItem struct {
	Ticker       string  `json:"ticker"`
	Weight       float64 `json:"weight"`
	Sector       string  `json:"sector"`
	Score        float64 `json:"score"`
	RawScore     float64 `json:"raw_score,omitempty"`
	Overextended bool    `json:"overextended,omitempty"`
	PivotZ       float64 `json:"pivot_z,omitempty"`
	IsNewEntry   bool    `json:"is_new_entry,omitempty"`
}


# Early Multibagger Architecture & Quantitative Engines

The **Early Multibagger (`earlymb`)** quantitative research and operational subsystem provides longitudinal Point-in-Time (PIT) analysis, pre-breakout runway detection, empirical factor validation, and active portfolio decay monitoring. Built entirely on an embedded DuckDB database (`data/mycase.db`) and implemented within `pkg/pithistory`, the engine evaluates historical candidates, regime states, institutional footprint indicators, and multi-week forward returns with zero survivorship bias.

---

## Table of Contents

| § | Architecture Section | Primary File | Role |
|---|---|---|---|
| [1](#1-the-three-tier-engine-architecture) | The Three-Tier Engine Architecture | `models_analytics.go`, `eval_*.go` | Separation of models, math, and rendering |
| [2](#2-declarative-pipeline-orchestration) | Declarative Pipeline Orchestration | `analytics.go` | Clean top-level sequencing (`RunDeepAnalysis`) |
| [3](#3-the-13-quantitative-evaluation-engines) | The 13 Quantitative Evaluation Engines | `eval_*.go` (12 modules) | Full forensic deduction across 13 stages |
| [4](#4-single-source-of-truth-launchpad--quarantine) | Single Source of Truth: Launchpad & Quarantine | `launchpad.go` | Unified Go/SQL taxonomy & kinematic guards |
| [5](#5-near-miss-radar--longitudinal-alpha-audit) | Near-Miss Radar & Longitudinal Alpha Audit | `radar.go`, `eval_radar.go` | Episode state machine & fixed-horizon returns |
| [6](#6-empirical-factor-validation--rank-ic) | Empirical Factor Validation & Rank IC | `rank_ic.go`, `eval_rank_ic.go` | Spearman $\rho$ with Newey-West variance adjust |
| [7](#7-active-portfolio-holding-sentry--swaps) | Active Portfolio Holding Sentry & Swaps | `holding_sentry.go` | Holding deterioration levels & swap engine |
| [8](#8-duckdb-storage-schema--table-invariants) | DuckDB Storage Schema & Table Invariants | `db.go`, `staging.go` | Core tables, views, and data integrity |
| [9](#9-package-layering--architectural-invariants) | Package Layering & Architectural Invariants | `devtools/internal/layers` | Layer 4 placement & zero-cycle enforcement |
| [10](#10-testing-strategy--verification-invariants) | Testing Strategy & Verification Invariants | `*_test.go` (8 test suites) | Isolated DuckDB testing, guards, & invariants |

---

## 1. The Three-Tier Engine Architecture

The subsystem is architected into three distinct tiers to decouple data modeling, analytical deduction, and presentation formatting:

```
┌────────────────────────────────────────────────────────────────────────┐
│                        Tier 1: Domain Models                           │
│                      (models_analytics.go)                             │
│  Strongly-typed DTOs: AttritionReport, LaunchpadRunwayReport, etc.     │
└───────────────────────────────────┬────────────────────────────────────┘
                                    │ returned by
┌───────────────────────────────────▼────────────────────────────────────┐
│                    Tier 2: Analytical Engines                          │
│                   (eval_*.go, launchpad.go)                            │
│  Pure business logic & DuckDB queries: AnalyzeLaunchpadRunway(), etc.  │
└───────────────────────────────────┬────────────────────────────────────┘
                                    │ passed into
┌───────────────────────────────────▼────────────────────────────────────┐
│                    Tier 3: Decoupled Renderers                         │
│                    (Render*Report(io.Writer))                          │
│  Formatters accepting io.Writer for CLI, headless, and file archival   │
└────────────────────────────────────────────────────────────────────────┘
```

1. **Tier 1 (Domain Models)**: Located in [`models_analytics.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/models_analytics.go), domain structs define all intermediate and final outputs (`AttritionReport`, `RegimeSentryReport`, `SectorDefenseReport`, `TrajectoryShiftReport`, `LaunchpadRunwayReport`, `NearMissRadarReport`, `DailyGainersReport`, `ShadowDivergenceReport`, `GateChurnReport`, `RegimeStratificationReport`, etc.). They carry standard JSON tags for export to external reporting tools or front-ends.
2. **Tier 2 (Analytical Engines)**: Functions prefixed with `Analyze*` accept a `context.Context` and parameter inputs, execute parameterized SQL queries against DuckDB, apply mathematical bounds and statistical filters, and return typed Tier 1 report pointers.
3. **Tier 3 (Decoupled Renderers)**: Functions prefixed with `Render*Report` take `io.Writer` and a typed report pointer. They handle ANSI color formatting, monospace column alignment, and terminal presentation. Wrapper methods prefixed with `Print*` combine Tier 2 analysis with Tier 3 rendering to `os.Stdout`.

---

## 2. Declarative Pipeline Orchestration

The top-level orchestration lives in [`analytics.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/analytics.go). Through `p.RunDeepAnalysis(ctx, indexName, method, lookbackDays)`, the entire analytical deduction pipeline executes as an explicit, 200-line sequence:

```go
func (p *DB) RunDeepAnalysis(ctx context.Context, indexName, method string, lookbackDays int, marketOverride ...string) error {
    // 1. Resolve run records and metadata
    runs, err := p.GetRunHistory(ctx, indexName, method, limit)
    ...
    // 0. Executive Summary & Daily Action Feed
    _, _ = p.PrintExecutiveSummarySection(ctx, indexName, method, runs, &latestRun, prevRun, os.Stdout)

    // 1. Stage-1 Hard Gate Attrition & Bottlenecks
    _, _ = p.PrintAttritionSection(ctx, latestRun.AsOfDate, indexName, method, latestRun.TotalConstituents, latestRun.Stage1Survivors, os.Stdout)

    // 2. Continuous Market Regime Sentry & Capital Preservation
    _, _ = p.PrintRegimeSection(ctx, indexName, method, runs, &latestRun, os.Stdout)

    // 3 & 4. Score Quantiles & Dynamic Sector Defense Allocation
    _, _, _ = p.PrintSectorDefenseSection(ctx, indexName, method, runs, &latestRun, os.Stdout)

    // 5. Cross-Run Score Shifts (T vs T-1) & Trajectory Velocity
    shiftReport, _ := p.PrintTrajectoryShiftsSection(ctx, latestRun.AsOfDate, prevRun.AsOfDate, indexName, method, ...)

    // 6. Upstream Data Integrity & Freshness Sentry
    _, _ = p.PrintDataHealthSection(ctx, &latestRun, prevRun, indexName, method, os.Stdout)

    // 7. Pre-Breakout Launchpad: Runway & Accumulation Velocity
    _, _ = p.PrintLaunchpadSection(ctx, indexName, method, &latestRun, sec5DeclinerMap, os.Stdout)

    // 8A. Stealth Accumulation & Near-Miss Radar
    _, radarTickers, _ := p.PrintNearMissSection(ctx, latestRun.AsOfDate, prevDate, indexName, method, os.Stdout)

    // 8B. Fixed-Horizon Radar Alpha Audit
    _ = p.PrintRadarPerformanceAudit(ctx, indexName, method)

    // 8C. Post-Earnings Fast-Track Watchlist (PEAD Monitor)
    _ = p.AdvancePEADEpisodes(ctx, latestRun.AsOfDate, indexName, method)
    // Daily gainers scan discovers new episodes and upserts via UpsertPEADEntries
    _, _ = p.PrintPEADSection(ctx, latestRun.AsOfDate, prevDate, indexName, method, os.Stdout)

    // 8D. Longitudinal PEAD Alpha Audit (Frozen cohorts vs EW Benchmark)
    _ = p.PrintPEADAlphaAudit(ctx, indexName, method, os.Stdout)

    // 9. Daily Top Price Gainers & Model Attribution
    _, _ = p.PrintDailyGainersSection(ctx, latestRun.AsOfDate, prevDate, indexName, method, radarTickers, os.Stdout)

    // 10. Stage-1 Shadow Mode Relief Gate Divergence
    _ = p.PrintShadowDivergence(ctx, latestRun.AsOfDate, indexName, method)

    // 11. Gate Churn Rate & Pool Stability Oscillator
    _ = p.PrintGateChurnReport(ctx, indexName, method, 10)

    // 12. Regime-Conditional Forward Return Stratification
    _ = p.PrintRegimeConditionalReturns(ctx, indexName, method)

    // 13. Monotonic Factor Validation & Spearman Rank IC
    _ = p.PrintRankICSection(ctx, indexName, method)

    return nil
}
```

Every stage produces standalone structured output, but downstream sections seamlessly consume typed results from upstream sections:
- **Section 5 $\rightarrow$ Section 7**: Trajectory decliners identified in Section 5 (`sec5DeclinerMap`) are passed into Section 7 to suppress false breakouts (`TRAILING_SCORE_DECLINE` quarantine).
- **Section 8A $\rightarrow$ Section 9**: Gated institutional footprints discovered in Section 8A (`radarTickers`) are passed into Section 9 to flag institutional overlap in daily price movers.

---

## 3. The 14 Quantitative Evaluation Engines (Sections 0–13)

### Section 0: Executive Summary & Daily Action Feed (`eval_summary.go`)
- **Engine**: `AnalyzeExecutiveSummary(ctx, indexName, method, runs, latestRun, prevRun)` & `PrintExecutiveSummarySection(w)`
- **Mathematical & Structural Function**: Auto-generates a command-line telemetry dashboard rendered at the head of the PIT report. Structures operational state into 4 modular, rule-driven Unicode telemetry boxes formatted to strict 119-character border alignment (`renderTelemetryBox`, content width $\le 111$ runes):
  1. **Macro Regime & Portfolio Posture**: $R_{\text{eff}}$, regime state, dynamic hurdle points, 3-session raw velocity $(R_0 - R_{-3})/3$, re-entry horizon status, top candidate at gate (raw & effective score), active allocations, cash %, sector cap headroom, hysteresis buffers, and active shadow mode relief notice (`Shadow Mode : LIVE PROMOTION ACTIVE (1 rescued: NSE:NAZARA via delivery_override)`).
  2. **Stage-1 Pool Health, Score Compression & Factor IC**: Survivors / pass rate, primary bottleneck, score quantiles ($P90, P50, P25$), $P90 - P50$ spread, absolute P90 collapse tracking (`P90 COMPRESSED`), $T+21$ Spearman Rank IC ($\rho$), Newey-West $t$-stat ($t_{\text{NW}}$), hit rate, and leading pillar attribution (`Pillar 4 Deliv Δ > VCP`).
  3. **EMB Lifecycle Conveyor Belt & Workflow Matrix**: A unified 4-stage execution matrix organizing candidates across their chronological maturation path:
     - **Stage 1: The Catalyst (Sec 8C — PEAD Fast-Track)**: Post-earnings gap digestion ($\ge +8.0\%$) and 200-SMA trend holding. Tracks active count, recent graduates, and top coiled names. *Horizon: 1–21 sessions. Action: Audit digestion daily; flag `Coil-Ready` for Stage-1 entry.*
     - **Stage 2: The Incubation (Sec 8A — Stealth Radar)**: Blocked near-misses accumulating institutional delivery. Governed by centralized dual-trigger logic: discrete spring ($\Delta\text{Deliv} \ge +8.0\%$) or tight-base coil ($\Delta\text{Deliv} \ge +6.0\% \land \text{VCP} \le 0.85 \land \text{RS} \ge 0$). *Horizon: 1–15 sessions. Action: Track gate clearance; pre-screen for Stage-1 graduation.*
     - **Stage 3: The Velocity (Sec 5 — Trajectory Shifts)**: Multi-session score kinematics ($|\Delta| \ge 4.0\text{ pt}$). Inflow surges vs. outflow degradation. *Horizon: 1–3 sessions. Action: Fast-track rising velocity into Launchpad; auto-quarantine decliners.*
     - **Stage 4: The Execution (Sec 7 — Launchpad Runway)**: Multi-session survivor state breakdown (`BASE-STRONG`, `BASE-ACCUM`, `QUARANTINE`, etc.). Verifies dynamic hurdle qualification and position sizing. *Horizon: Intraday to T+1. Action: Deploy capital if hurdle cleared; enforce risk caps.*
  4. **Today's Directive & System Health**: Deterministic capital deployment execution directives (`EvaluateDailyDecision`) combined with upstream data feed health synchronization (`751/752 active feeds synchronized (1 upstream drop, 0 phantom bars)`).

### Section 1: Hard Filter Attrition & Elimination Bottlenecks (`eval_attrition.go`)
- **Engine**: `AnalyzeAttrition(ctx, asOfDate, indexName, method, totalProcessed, stage1Survivors)`
- **Mathematical Function**: Audits the Stage-1 elimination matrix across the complete universe (typically 751 constituents for Nifty Total Market). Quantifies the primary bottleneck causing candidate failure (e.g., `< 200 SMA`, `CFO < 0.25 × PAT`, `< 85% 52W High`, `ROCE < 12%`, `High Debt/Equity`).
- **Data Safeguard**: Flags upstream data fetch drops (`DATA_FETCH_FAILED`) to ensure operational outages are not misclassified as fundamental financial rejections.

### Section 2: Continuous Market Regime Sentry & Capital Preservation (`eval_regime.go`)
- **Engine**: `AnalyzeRegimeSentry(ctx, indexName, method, runs, latestRun)`
- **Mathematical Function**: Tracks the macro regime multiplier $R_{\text{eff}} \in [0.20, 1.00]$ computed via market breadth, moving average alignment, and advance-decline ratios. 
- **Dynamic Allocation Hurdle**: Computes the dynamic hurdle $H = \frac{30.0}{R_{\text{eff}}}$. In severe contractions ($R_{\text{eff}} = 0.20$), the hurdle expands to $150.0\text{ pt}$, enforcing 100% cash preservation against falling markets.

### Sections 3 & 4: Score Quantiles & Sector Defense Allocation (`eval_sectors.go`)
- **Engine**: `AnalyzeQuantiles` & `AnalyzeSectorDefense`
- **Mathematical Function**: Generates empirical score distributions (P10, P25, Median, P75, P90, P95, Max) and cross-run historical percentiles. Enforces sector concentration constraints (maximum 1 stock / 20.0% weight per sector in top-5 counterfactuals) to prevent single-sector overexposure during thematic bubbles.

### Section 5: Cross-Run Score Shifts & Kinematics (`eval_trajectory.go`)
- **Engine**: `AnalyzeTrajectoryShifts(ctx, latestDate, prevDate, indexName, method, ...)`
- **Mathematical Function**: Computes cross-run score velocity $\Delta \text{Score} = S_{T} - S_{T-1}$. Identifies momentum thrusts, score decay, and structural shifts. Maps every candidate with a negative score trajectory into `DeclinerMap` to safeguard downstream launchpad models.

### Section 6: Upstream Data Freshness & Entropy Sentry (`eval_health.go`)
- **Engine**: `AuditDataHealth(ctx, asOfDate, prevDate, indexName, method)`
- **Mathematical Function**: Assesses upstream database integrity: price bar recency, delivery volume staleness, frozen indicators across consecutive dates, null debt ratios, and zero cash-flow occurrences. Crucially verifies whether active portfolio holdings were dropped due to upstream vendor errors.

### Section 7: Pre-Breakout Launchpad Runway & Valuation Cushion (`eval_launchpad.go`)
- **Engine**: `AnalyzeLaunchpadRunway(ctx, indexName, method, latestRun, sec5DeclinerMap)`
- **Mathematical Function**: Audits pre-breakout runway candidates across 4 consecutive trading sessions ($T_0, T_{-1}, T_{-2}, T_{-3}$). Evaluates the Volatility Contraction Pattern (VCP) ratio, institutional delivery delta, 1-day and 3-day score deltas, and valuation cushion (cohort median upside vs universe median).

### Section 8: Stealth Accumulation, Alpha Audit & PEAD Fast-Track (`eval_radar.go`, `eval_pead.go`, `eval_pead_alpha.go`)
- **Engine**: `AnalyzeNearMissRadar` (8A), `PrintRadarPerformanceAudit` (8B), `AnalyzePEADWatchlist` (8C), and `PrintPEADAlphaAudit` (8D)
- **Mathematical Function**:
  - **8A (Watchlist)**: Tracks institutional accumulation candidates blocked by Stage-1 gates with $\text{DeliveryDelta} \ge +8.0\%$ and non-negative composite Relative Strength ($\text{RS} \ge 0.0$).
  - **8B (Radar Alpha Audit)**: Performs a survivorship-bias-free horizon return audit ($T+5, T+10, T+21$) against the Equal-Weighted (EW) benchmark, calculating empirical win rates, excess returns, and 95% cluster bootstrap confidence intervals.
  - **8C (PEAD Monitor)**: Monitors post-earnings breakout digestion ($\text{1D Gain} \ge +8.0\%$, earnings event confirmation within $[-1, +3]$ calendar days, and holding above 200-SMA) across a 21-session horizon, tracking volatility compression, delivery shifts, and secondary coiling. Features multi-gap deduplication (`†`), large cohort truncation, and Section 7 cross-referencing (`↑PEAD`).
  - **8D (PEAD Alpha Audit)**: Evaluates forward excess returns against the universe EW benchmark across frozen post-gap cohorts ($T+5, T+10, T+21$). Computes 95% block cluster bootstrap CIs, enforces a small-sample reliability guard ($n < 5$ marked with `†`), stratifies returns by post-gap digestion stage and natural ascending gap magnitude, and dynamically projects forward maturity dates referencing official exchange holidays.

### Section 9: Daily Top Price Gainers & Model Attribution (`eval_gainers.go`)
- **Engine**: `AnalyzeDailyGainers(ctx, asOfDate, prevDate, indexName, method, radarTickers)`
- **Mathematical Function**: Evaluates session top movers across two disjoint cohorts:
  - **9A (Qualified Gainers)**: Stage-1 cleared compounders with ATR expansion multiples, volume z-scores, and counterfactual portfolio hit attribution.
  - **9B (Universe Gated Movers)**: Top universe gainers that were blocked by Stage-1 gates, computing gate clearance proximity gaps, graduation trajectory, and decorated with `+E` event signal flags when coinciding with corporate earnings releases.

### Section 10: Stage-1 Shadow Mode Relief Gate Divergence (`eval_shadow.go`)
- **Engine**: `AnalyzeShadowDivergence(ctx, asOfDate, indexName, method)`
- **Mathematical Function**: Runs dual evaluation comparing the baseline strict Stage-1 filter against the Shadow Relief rule (`shadow_relief_v2`). Analyzes candidate rescue rates and prevents structural false-positives in capital-intensive sectors.

### Section 11: Gate Churn Rate & Pool Stability Oscillator (`eval_churn.go`)
- **Engine**: `AnalyzeGateChurnReport(ctx, indexName, method, lookbackSessions)`
- **Mathematical Function**: Measures Stage-1 boundary turnover: $\text{ChurnRate} = \frac{\text{Entrants} + \text{Exits}}{\text{PriorPool}}$. Tracks the 300 bps 52-week high hysteresis buffer ($\ge 85\%$ entry, $< 82\%$ exit) and identifies high-frequency gate flicker candidates.

### Section 12: Regime-Conditional Forward Return Stratification (`eval_stratification.go`)
- **Engine**: `AnalyzeRegimeConditionalReturns(ctx, indexName, method)`
- **Mathematical Function**: Stratifies realized 21-day forward returns by the macro regime state at the moment of scoring: Expansion ($R \ge 0.50$), Transitional ($0.30 \le R < 0.50$), and Severe Contraction ($R < 0.30$). Proves regime-conditional alpha generation across bull and bear cycles.

### Section 13: Monotonic Factor Validation & Spearman Rank IC (`eval_rank_ic.go`)
- **Engine**: `ComputeHorizonRankIC` & `PrintRankICSection`
- **Mathematical Function**: Validates monotonic predictive power using daily Spearman rank correlation coefficients ($\rho$) across $T+5$, $T+10$, and $T+21$ forward windows, applying Newey-West variance adjustments to correct for overlapping cohort serial correlation.

---

## 4. Single Source of Truth: Launchpad & Quarantine

Prior to refactoring, Launchpad state and Quarantine logic were duplicated across 5 distinct SQL queries and Go loops. The module [`launchpad.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/launchpad.go) establishes the mathematical and SQL single source of truth.

### The 9-Tier State Taxonomy

Candidates that pass Stage 1 are classified into 9 structural states:

```
               [ Stage-1 Survivors ]
                         │
      ┌──────────────────┴──────────────────┐
      │ IsCandidateQuarantined?             │
      │ (Score collapse, Bleed, Outflow)    │
      └──────────────────┬──────────────────┘
            Yes │                 │ No
                ▼                 ▼
          QUARANTINE       [ Structural Classification ]
                           ├── LAUNCHPAD-ARMED (VCP ≤ 0.70, Deliv Δ ≥ +6%, Rising Score)
                           ├── COIL-COMPRESS   (VCP ≤ 0.45, Extreme compression)
                           ├── STEALTH-HIGH    (Deliv Δ ≥ +8%, VCP ≤ 0.85, CV ≤ 0.08)
                           ├── STEALTH-LOW     (Deliv Δ ≥ +8%, VCP ≤ 0.85, CV > 0.08)
                           ├── BASE-STRONG     (Comp RS ≥ +30%, VCP ≤ 0.85)
                           ├── MOM-LOOSE       (Comp RS ≥ +30%, VCP > 0.85)
                           ├── VELOCITY-POP    (1D Δ ≥ 4.0pt, VCP > 0.85 or Low Vol)
                           ├── BASE-ACCUM      (VCP ≤ 0.85, Developing structure)
                           └── UNFORMED        (VCP > 0.85, Lack of momentum)
```

### Kinematic Quarantine Guards

A candidate is quarantined if:
1. **1D Score Collapse**: $\Delta_{1D} \le -4.0\text{ pt}$, **unless** the Tight-Coil Guard holds:
   $$\text{VCP} \le 0.75 \quad \land \quad \text{DeliveryDelta} > 0 \quad \land \quad \Delta_{1D} > -10.0\text{ pt}$$
2. **3D Score Bleed**: $\Delta_{3D} \le -8.0\text{ pt}$, **unless** the Rebound Guard holds:
   $$\Delta_{1D} \ge +3.0\text{ pt} \quad \land \quad \text{VCP} \le 0.75 \quad \land \quad \text{DeliveryDelta} > 0$$
3. **Distribution Outflow**: $\text{DeliveryDelta} \le -8.0\%$ ($\le -0.08$).

### SQL CTE Generation Primitives

To guarantee zero drift between Go unit tests and DuckDB analytical queries, `launchpad.go` exposes SQL expression generators:
- `SQLTrajectoryDatesCTE()`: Generates aligned calendar date ranks ($T_0, T_1, T_2, T_3$).
- `SQLLaunchpadClassificationCase(...)`: Emits the identical 9-tier classification `CASE WHEN` block for SQL execution.
- `SQLQuarantinePredicate(...)`: Emits the identical boolean quarantine filter.

---

## 5. Near-Miss Radar & Longitudinal Alpha Audit

Located in [`radar.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/radar.go) and [`eval_radar.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/eval_radar.go):

1. **Episode State Machine**: Radar appearances are clustered into contiguous episodes. A 10-session hysteresis rule governs re-entries: a ticker must disappear from the radar for at least 10 trading sessions before a new episode ID is instantiated.
2. **Horizon Return Tracking**: Computes excess returns against an Equal-Weighted (EW) benchmark across mature trading windows ($T+5, T+10, T+21$).
3. **Statistical Inference**:
   - Small-sample guards: flagged `[INSUFFICIENT SAMPLE]` if $N < 30$ episodes or $D < 10$ unique dates.
   - 95% Cluster Bootstrap Confidence Intervals: generated across 1,000 resamples grouped by session date to prevent intra-date cross-sectional correlation distortion.

### PEAD Fast-Track Episode Machine & Digestion Lifecycle

Located in [`pead_parser.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/pead_parser.go), [`pead_tracker.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/pead_tracker.go), [`eval_pead.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/eval_pead.go), and [`eval_pead_alpha.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/eval_pead_alpha.go):

1. **Event Parsing & Calendar Proximity**: `ParseEarningsDates` supports single announcement dates (`"05-11-26"`) and range intervals (`"28-07-26 -> 06-11-26"`). `IsEarningsEvent` evaluates a $[-1, +3]$ calendar day proximity window around session date $T$, reliably capturing Friday after-hours earnings releases ahead of Monday morning runs.
2. **Episode Lifecycle Management**:
   - **Ingestion (`UpsertPEADEntries`)**: Candidates gapping $\ge +8.0\%$ on verified earnings dates that close strictly above the 200-Day SMA are registered into `pead_episodes` (`ON CONFLICT DO NOTHING`).
   - **Advancement (`AdvancePEADEpisodes`)**: Executed each session prior to rendering. Stocks that drop below their 200-Day SMA are marked `INVALIDATED` (evaluated against daily prices directly, ensuring decoupling from Stage-1 candidate view materialization). Stocks achieving $\text{VCP} \le 0.80 \land \text{Deliv}\Delta \ge +0.03$ transition to `GRADUATED`. Episodes uncoiled after 21 trading sessions (`trading_days.seq` session differences) transition to `EXPIRED`.
   - **Multi-Gap Deduplication**: Retains earliest entry date (highest `DaysElapsed`) with `†` indicator.
   - **Launchpad Cross-Referencing**: Annotates graduating names into Section 7 (`↑PEAD(entry, gap%)`).
3. **Longitudinal Alpha Audit Engine (`EvaluatePEADHorizonReturns`)**:
   - Computes candidate holding returns from gap close vs equal-weight master universe returns at $T+5, T+10, T+21$ trading days.
   - Persisted idempotently into DuckDB table `pead_horizon_returns (ticker, entry_date, horizon)`.
   - Evaluates 95% block cluster bootstrap confidence intervals across unique entry dates.
   - Enforces $n < 5$ statistical reliability guard: flags any stratum with $n < 5$ with `†` footnote to prevent sample-size distortion ($\Delta \ge 20\%$ per observation).
   - Natural ascending gap tier ordering: `GAP 8% - 12%`, `GAP 12% - 20%`, `GAP > 20%`.
   - Calendar-Aware Maturity Projection: Computes exact forward maturity dates using `projectFutureTradingDate`, verifying session counts against exchange closures in `holidays` and weekends.

---

## 6. Empirical Factor Validation & Rank IC

Located in [`rank_ic.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/rank_ic.go) and [`eval_rank_ic.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/eval_rank_ic.go):

1. **Spearman Rank Correlation ($\rho$)**: Evaluates continuous score monotonicity against forward excess returns:
   $$\rho = 1 - \frac{6 \sum d_i^2}{n(n^2 - 1)}$$
   Uses fractional average tie-breaking to avoid ranking bias on identical raw scores.
2. **Dual-Cohort Validation**:
   - **Cohort A (Screened Compounders)**: Evaluates intra-cohort ranking power strictly on Stage-1 survivors (excluding score-0 rejections).
   - **Cohort B (Universe Level)**: Evaluates joint gate-and-score monotonicity across the complete 751-stock universe.
3. **Newey-West Variance Correction**: Daily forward return windows overlap (e.g., consecutive sessions share 20 days of forward returns in a $T+21$ evaluation). Standard t-statistics severely overstate significance without correction:
   $$\sigma^2_{\text{NW}} = \gamma_0 + 2 \sum_{j=1}^{L} \left(1 - \frac{j}{L + 1}\right) \gamma_j$$
   Where $L = \text{Horizon} - 1$, and Bartlett kernel weights correct for overlapping autocovariances $\gamma_j$. Status is confirmed only when $|t_{\text{NW}}| \ge 1.96$ ($p < 0.05$).

---

## 7. Active Portfolio Holding Sentry & Swaps

Located in [`holding_sentry.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/holding_sentry.go) (invoked via `pit sentry`):

### Deterioration Levels

Monitors active positions against 3 deterioration triggers:
- **Level 1 (Coil Decay)**: VCP ratio expands above 1.10 while price drops below 20-day SMA.
- **Level 2 (Distribution Outflow)**: Trailing 3-day institutional delivery drops below $-10.0\%$ with elevated turnover.
- **Level 3 (Trend Rupture)**: Price breaks below 50-day or 200-day SMA, or drops $> 15\%$ from 52-week peak.

### Automated Candidate Substitution

When an active holding triggers Level 2 or Level 3 alerts:
1. The engine inspects `pit_candidate_scores` for the latest session.
2. Identifies qualified Stage-1 compounders in the **same sector** that have cleared the dynamic regime hurdle.
3. Proposes an exact capital reallocation swap (`ExitTicker` $\rightarrow$ `ProposedSwapTicker`) to preserve sector allocation while trimming decaying momentum.

---

## 8. DuckDB Storage Schema & Table Invariants

All PIT analytics query DuckDB tables and persistent views:

```
┌────────────────────────────────────────────────────────────────────────┐
│                          Core DuckDB Tables                            │
├───────────────────────┬────────────────────────────────────────────────┤
│ pit_runs              │ Header record per execution: as_of_date,       │
│                       │ index_name, method, regime multiplier, hurdle  │
├───────────────────────┼────────────────────────────────────────────────┤
│ pit_candidate_scores  │ Micro-level candidates: raw_score, effective,  │
│                       │ passed_stage1, delivery_delta, vcp_ratio       │
├───────────────────────┼────────────────────────────────────────────────┤
│ pit_fairprice_scores  │ Valuation anchors: fair_price_ensemble, upside │
├───────────────────────┼────────────────────────────────────────────────┤
│ prices                │ Daily EOD OHLCV price bars for universe        │
├───────────────────────┼────────────────────────────────────────────────┤
│ fundamentals          │ Point-in-time fundamentals: PAT, CFO, DSO, D/E │
├───────────────────────┼────────────────────────────────────────────────┤
│ trading_days          │ Sequential calendar sequences for date math    │
├───────────────────────┼────────────────────────────────────────────────┤
│ radar_episodes        │ Clustered near-miss institutional appearances  │
├───────────────────────┼────────────────────────────────────────────────┤
│ radar_horizon_returns │ Realized forward performance per episode       │
├───────────────────────┼────────────────────────────────────────────────┤
│ pead_episodes         │ Tracked post-earnings breakout episodes (21d)  │
└───────────────────────┴────────────────────────────────────────────────┘
```

### Table & View Invariants
1. **Views with Safe Coalescing**: `v_pit_candidate_scores` coalesces null sectors and fills empty string fields with `'Unknown'` to ensure group-by queries never drop unclassified assets.
2. **Deduplication Logic**: When joined across multiple calculation runs, candidates and fair prices are deduplicated using `ARG_MAX(metric, CASE WHEN method = ? THEN 2 ELSE 1 END)` to prioritize current strategy records.
3. **Concurrency Control**: DuckDB employs process-level file locking. All tests that touch `data/mycase.db` must execute with `-p 1` (`go test -p 1 ./pkg/pithistory/...`) to avoid file contention.

---

## 9. Package Layering & Architectural Invariants

In accordance with `.kiro/steering/architecture.md` and enforced by `devtools/checkdeps`:

```
Layer 6: scheduler, server
Layer 5: autopilot, eod
Layer 4: pithistory, daemon, executor, rawstore  <── [pithistory positioned here]
Layer 3: stockpicker, datafetcher, attribution
Layer 2: optimizer, backtest, monitoring
Layer 1: themedb, broker, edgar, yfinance
Layer 0: config, cache, marketcal, render, logging
```

- **Layer 4 Assignment**: `pithistory` resides at Layer 4. It may import downward from `stockpicker` (Layer 3), `config` (Layer 0), and `cache` (Layer 0).
- **Zero Circular Dependencies**: All 13 evaluation engines, Launchpad rules, and Sentry monitors belong to `package pithistory`. Creating separate root packages (e.g., `pkg/launchpad` or `pkg/regime`) would introduce circular dependencies with `pkg/stockpicker`. Internal modularity within `pkg/pithistory` achieves complete separation of concerns without import cycle hazards.

---

## 10. Testing Strategy & Verification Invariants

The quantitative rigor of the Early Multibagger pipeline is guaranteed by a dual-layer testing architecture: pure unit tests on domain models/formatters and integration tests on isolated ephemeral DuckDB instances.

### 1. Isolated Ephemeral DuckDB Testing

To ensure zero side effects on production data (`data/mycase.db`) and complete test reproducibility, all integration tests construct an isolated DuckDB instance within a test temporary directory:

```go
func TestEngineIntegration(t *testing.T) {
    ctx := context.Background()
    dbPath := filepath.Join(t.TempDir(), "test_pit.db")
    db, err := Open(dbPath)
    if err != nil {
        t.Fatalf("opening isolated db: %v", err)
    }
    defer db.Close()
    ...
}
```

- **Automatic DDL Schema Instantiation**: Invoking `Open(dbPath)` triggers `initSchema(ctx)`, initializing all primary tables (`pit_runs`, `pit_candidate_scores`, `pit_holdings`, `stage1_shadow_results`, `radar_episodes`, `radar_horizon_returns`) and views (`v_pit_candidate_scores`).
- **Synthetic Price & Fundamental Injection**: Tests populate ephemeral `prices`, `fundamentals`, and `trading_days` tables to simulate cross-session market moves, earnings announcements, and delivery surges without internet connectivity or external API calls.

### 2. Concurrency Control & File Locking (`-p 1`)

DuckDB enforces operating-system-level process file locking on its storage engine. When running the test suite across `pkg/pithistory`, the `-p 1` flag is strictly required:

```bash
go test -count=1 -p 1 ./pkg/pithistory/...
```

Omitting `-p 1` allows Go's test runner to execute packages in parallel, causing lock acquisition collisions when tests touch persistent fixtures.

### 3. Quantitative Test Suite Matrix

Every evaluation engine is paired with dedicated unit and integration tests enforcing mathematical invariants, formatting bounds, and edge cases:

| Engine File | Test File | Primary Invariants Verified |
|---|---|---|
| [`eval_summary.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/eval_summary.go) | [`eval_summary_test.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/eval_summary_test.go) | 4-box modular terminal action dashboard, EMB Lifecycle Conveyor Belt & Workflow Matrix, deterministic `EvaluateDailyDecision` rules, 119-character visible width border alignment, and factor engine health attribution |
| [`launchpad.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/launchpad.go) | [`launchpad_test.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/launchpad_test.go) | 9-tier state classification, Tight-Coil Guard ($\text{VCP} \le 0.75 \land \text{Deliv} > 0$), Rebound Guard ($\Delta_{1D} \ge 3.0\text{ pt}$), Outflow quarantine, and SQL CTE string parity |
| [`eval_attrition.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/eval_attrition.go) | [`eval_attrition_test.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/eval_attrition_test.go) | Elimination rates, bottleneck taxonomy grouping (`< 200 SMA`, `ROCE`, `52W High`), `DATA_FETCH_FAILED` detection, and stealth accumulation near-miss count |
| [`eval_sectors.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/eval_sectors.go) | [`eval_sectors_test.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/eval_sectors_test.go) | Score quantile distributions (P10 to P90), sector concentration caps (max 20% / 1 stock per sector in top-5), and 100% cash preservation triggers |
| [`eval_trajectory.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/eval_trajectory.go) | [`eval_trajectory_test.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/eval_trajectory_test.go) | Component shift attribution (`Deliv Inflow`, `Accum on Dip`, `VCP Tight`, `RS Surge`), tight-coil protection vs quarantine into `DeclinerMap` |
| [`eval_health.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/eval_health.go) | [`eval_health_test.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/eval_health_test.go) | Temporal price and delivery bar staleness, metric variance freezing across consecutive runs, and critical alerts on dropped portfolio holdings |
| [`eval_gainers.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/eval_gainers.go) | [`eval_gainers_test.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/eval_gainers_test.go) | Qualified compounders (9A) vs universe gated movers (9B), counterfactual portfolio hit attribution (`CF#1`), near-miss pre-signals, and convicton cohorts |
| [`eval_shadow.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/eval_shadow.go) | [`eval_shadow_test.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/eval_shadow_test.go) | Shadow relief rule evaluation (`shadow_relief_v2`), candidate rescue counts, delivery override validation, and sector cap safety on rescued pools |
| [`eval_churn.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/eval_churn.go) | [`eval_churn_test.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/eval_churn_test.go) | Daily turnover formula $\frac{\text{Entrants} + \text{Exits}}{\text{PriorPool}}$, boundary exit categorization, 300 bps 52W high hysteresis buffer, and $\ge 2$ crossing flicker watchlists |
| [`eval_stratification.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/eval_stratification.go) | [`eval_stratification_test.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/eval_stratification_test.go) | Stratification across Expansion ($R \ge 0.50$), Transitional ($0.30 \le R < 0.50$), and Severe Contraction ($R < 0.30$) bands, excess alpha calculation against EW benchmark |
| [`rank_ic.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/rank_ic.go) | [`rank_ic_test.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/rank_ic_test.go) | Spearman rank correlation ($\rho$), fractional average tie-breaking, Bartlett kernel Newey-West variance correction, and $t$-statistic significance |
| [`holding_sentry.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/holding_sentry.go) | [`holding_sentry_test.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/holding_sentry_test.go) | Level 1 (Coil Decay), Level 2 (Distribution Outflow), and Level 3 (Trend Rupture) alerts, candidate swap discovery, and sector-neutral capital reallocation |
| [`eval_pead.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/eval_pead.go), [`eval_pead_alpha.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/eval_pead_alpha.go), [`pead_tracker.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/pead_tracker.go), [`pead_parser.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/pead_parser.go) | [`eval_pead_test.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/eval_pead_test.go), [`pead_tracker_test.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/pead_tracker_test.go), [`pead_parser_test.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/pead_parser_test.go) | Multi-format earnings date parsing, calendar proximity window ($[-1, +3]$ days), 200-SMA hold checks, decoupled price invalidation, VCP/delivery graduation transitions, Section 8C rendering fidelity, and Section 8D longitudinal alpha audit event study with small-sample $n<5$ guards |
| [`formatters.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/formatters.go) | [`formatters_test.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/formatters_test.go) | Display boundaries: compact sector strings ($\le 8\text{ chars}$), concise sector names ($\le 15\text{ chars}$), and bottleneck truncation ($\le 28\text{ chars}$) |

### 4. Zero-Fidelity Loss Guarantee

Any change to analytical SQL queries or formatting functions must preserve complete fidelity across production output. Full pipeline verification is confirmed via:

```bash
go run main.go pit analysis --index niftytotalmarket --method earlymb
```

The CLI orchestrator executes all 13 sections sequentially, confirming that data pass-throughs (such as Section 5 decliners suppressing Section 7 launchpad candidates and Section 8A radar candidates attributing Section 9 daily movers) function identically in live operations as verified by unit tests.


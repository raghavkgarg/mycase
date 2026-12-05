# Early Multibagger Architecture & Quantitative Engines

The **Early Multibagger (`earlymb`)** quantitative research and operational subsystem provides longitudinal Point-in-Time (PIT) analysis, pre-breakout runway detection, empirical factor validation, and active portfolio decay monitoring. Built entirely on an embedded DuckDB database (`data/mycase.db`) and implemented within `pkg/pithistory`, the engine evaluates historical candidates, regime states, institutional footprint indicators, and multi-week forward returns with zero survivorship bias.

---

## Table of Contents

| § | Architecture Section | Primary File | Role |
|---|---|---|---|
| [1](#1-the-three-tier-engine-architecture) | The Three-Tier Engine Architecture | `models_analytics.go`, `eval_*.go` | Separation of models, math, and rendering |
| [2](#2-declarative-pipeline-orchestration) | Declarative Pipeline Orchestration | `analytics.go` | Clean top-level sequencing (`RunDeepAnalysis`) |
| [3](#3-the-14-quantitative-evaluation-engines) | The 14 Quantitative Evaluation Engines | `eval_*.go` (13 modules) | Full forensic deduction across 14 stages (Sec 0–13 + Part E) |
| [4](#4-single-source-of-truth-launchpad--quarantine) | Single Source of Truth: Launchpad & Quarantine | `launchpad.go` | Unified Go/SQL taxonomy & kinematic guards |
| [5](#5-near-miss-radar--longitudinal-alpha-audit) | Near-Miss Radar & Longitudinal Alpha Audit | `radar.go`, `eval_radar.go` | Episode state machine & fixed-horizon returns |
| [6](#6-empirical-factor-validation--rank-ic) | Empirical Factor Validation & Rank IC | `rank_ic.go`, `eval_rank_ic.go` | Spearman $\rho$ with Newey-West variance adjust |
| [7](#7-active-portfolio-holding-sentry--swaps) | Active Portfolio Holding Sentry & Swaps | `holding_sentry.go` | Holding deterioration levels & swap engine |
| [8](#8-duckdb-storage-schema--table-invariants) | DuckDB Storage Schema & Table Invariants | `db.go`, `staging.go` | Core tables, views, and data integrity |
| [9](#9-package-layering--architectural-invariants) | Package Layering & Architectural Invariants | `devtools/internal/layers` | Layer 4 placement & zero-cycle enforcement |
| [10](#10-testing-strategy--verification-invariants) | Testing Strategy & Verification Invariants | `*_test.go` (9 test suites) | Isolated DuckDB testing, guards, & invariants |
| [11](#11-the-three-tier-decoupled-synthesis-architecture) | Three-Tier Decoupled Synthesis Architecture | `eval_synthesis.go`, `report/payload/` | Master Report (Parts A–E), Telemetry Sidecar & AI Narrator |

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
4. **Core Support & State Modules**:
   - [`portfolio_state.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/portfolio_state.go) (`CanonicalPortfolioState`, `BuildCanonicalPortfolioState`, `ApplyCanonicalPortfolioState`): Single canonical portfolio state uniting `§A1`/`§A2`, `§C4`, `§C5`, and `Part E` with `§B0.0` active holdings and `T+1` queue.
   - [`entry_hygiene.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/entry_hygiene.go) (`IsPivotOverextended`, `EvaluateEntryOverextension`): Anti-chase `OVEREXT-DEFER` guard using `(close - sma20) / atr10`.
   - [`delivery_backfill.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/delivery_backfill.go) (`BackfillDeliveryAndScoreAccel`, `SyncSmoothedAndAccelScores`): Historical delivery-delta, `ScoreAccel`, and smoothed-score backfill across `pit_candidate_scores`.
   - [`recompute_prices.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/recompute_prices.go) (`RecomputePriceDerivedMetrics`): Powers `mycase pit recompute-prices`, recomputing price-derived metrics strictly `<= asOfDate` without mutating Stage-1 gate outcomes.
   - [`bottleneck.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/bottleneck.go) (`BottleneckDetail`, `classifyCashFlowWithContext`, `classifyROCE`, `classify52WHigh`, `classifySMA`, `classifyDebt`): Shared Stage-1 failure diagnostics and near-miss distance classifiers.

---

## 2. Declarative Pipeline Orchestration

The top-level orchestration lives in [`analytics.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/analytics.go). `p.RunDeepAnalysisWithOptions(ctx, indexName, method, opts, w)` (and its wrapper `RunDeepAnalysis`) drives the full `§A`–`§E` pipeline in `--mode daily` (default: Parts A–C + E) or `--mode audit`/`full` (`--audit`/`--full`, Parts A–E), historically sequenced as:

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

    // 7B. Historical Launchpad & Tier Alpha Audit
    _, _ = p.PrintLaunchpadAlphaAuditSection(ctx, indexName, method, os.Stdout)

    // 7C. Historical Launchpad Armed Ignition Audit (curated vs raw triggers)
    _, _ = p.PrintArmedHistorySection(ctx, indexName, method, os.Stdout)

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

### Section 0 & Part B Audit: Executive Summary & Capital Deployment Audit (`eval_summary.go`)
- **Engine**: `AnalyzeExecutiveSummary(ctx, indexName, method, runs, latestRun, prevRun)`, `PrintExecutiveSummarySection(w)`, and `RenderCapitalDeploymentAudit(w, execReport, launchpadReport, quarantinedMap)`
- **Mathematical & Structural Function**: Auto-generates a command-line telemetry dashboard rendered at the head of the PIT report (**Part A: `§A1`–`§A5`**) plus the **Part B Capital Deployment & Risk Audit** ledger. Structures operational state into modular, rule-driven Unicode telemetry boxes formatted to strict 119-character border alignment (`renderTelemetryBox`, content width $\le 111$ runes):
  1. **Macro Regime & Portfolio Posture**: $R_{\text{eff}}$, regime state, dynamic hurdle points, 3-session raw velocity $(R_0 - R_{-3})/3$, re-entry horizon status, top candidate at gate (raw & effective score), active allocations, cash %, sector cap headroom, hysteresis buffers, and active shadow mode relief notice separating live `sector_cfo_relief` ($R_{\text{eff}} \ge 0.50$) from shadow-logged `delivery_override` (`Shadow Mode : LIVE CFO RELIEF ACTIVE` / `LIVE CFO RELIEF ARMED` / `SHADOW ONLY`).
  2. **Stage-1 Pool Health, Score Compression & Factor IC**: Survivors / pass rate, primary bottleneck, score quantiles ($P90, P50, P25$), $P90 - P50$ spread, absolute P90 collapse tracking (`P90 COMPRESSED`), $T+21$ Spearman Rank IC ($\rho$), Newey-West $t$-stat ($t_{\text{NW}}$), hit rate, and leading pillar attribution (`Pillar 4 Deliv Δ > VCP`).
  3. **EMB Lifecycle Conveyor Belt & Workflow Matrix**: A unified 4-stage execution matrix organizing candidates across their chronological maturation path:
     - **Stage 1: The Catalyst (Sec 8C — PEAD Fast-Track)**: Post-earnings gap digestion ($\ge +8.0\%$) and 200-SMA trend holding. Tracks active count, recent graduates, and top coiled names. *Horizon: 1–21 sessions. Action: Audit digestion daily; flag `Coil-Ready` for Stage-1 entry.*
     - **Stage 2: The Incubation (Sec 8A — Stealth Radar)**: Blocked near-misses accumulating institutional delivery. Governed by centralized dual-trigger logic: discrete spring ($\Delta\text{Deliv} \ge +8.0\%$) or tight-base coil ($\Delta\text{Deliv} \ge +6.0\% \land \text{VCP} \le 0.85 \land \text{RS} \ge 0$). *Horizon: 1–15 sessions. Action: Track gate clearance; pre-screen for Stage-1 graduation.*
     - **Stage 3: The Velocity (Sec 5 — Trajectory Shifts)**: Multi-session score kinematics ($|\Delta| \ge 4.0\text{ pt}$). Inflow surges vs. outflow degradation. *Horizon: 1–3 sessions. Action: Fast-track rising velocity into Launchpad; auto-quarantine decliners.*
     - **Stage 4: The Execution (Sec 7 — Launchpad Runway)**: Multi-session survivor state breakdown (`BASE-STRONG`, `BASE-ACCUM`, `QUARANTINE`, etc.). Verifies dynamic hurdle qualification and position sizing. *Horizon: Intraday to T+1. Action: Deploy capital if hurdle cleared; enforce risk caps.*
  4. **Today's Directive & System Health**: Deterministic capital deployment execution directives (`EvaluateDailyDecision`) combined with live [`AuditDataHealth`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/eval_health.go) feed synchronization (`Data Health`). Whenever unverified anomalies (dropped holdings, frozen metrics, stale feeds, `|1D| > 40%` price spikes) or `OPEN` rows in `manual_interventions` exist for the active scope, renders `⚠ ATTENTION` / `🔴 CRITICAL` health status and appends `Manual Check   : ...` lines inside Box 4 until resolved.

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
- **Mathematical Function**: Assesses upstream database integrity: price bar recency, delivery volume staleness, frozen indicators across consecutive dates, null debt ratios, zero cash-flow occurrences, trailing-1Y `|1D return| > 40%` price spikes (filtering verified exemptions in `price_spike_exceptions`), and open operator follow-ups in `manual_interventions`. Crucially verifies whether active portfolio holdings were dropped due to upstream vendor errors.

### Section 7: Pre-Breakout Launchpad Runway, Tier Audit & Armed Ignitions (`eval_launchpad.go`)
- **Engine**: `AnalyzeLaunchpadRunway` (7A), `AnalyzeLaunchpadAlphaAudit` (7B), and `PrintArmedHistorySection` / `GetArmedHistory` (7C)
- **Mathematical Function**: Audits pre-breakout runway candidates across 4 consecutive trading sessions ($T_0, T_{-1}, T_{-2}, T_{-3}$) and tracks both tier-level forward alpha (7B) and deduplicated unique `--armed` ignition cohorts with live raw trigger comparison (`19` raw vs `8` curated in 7C). Evaluates the Volatility Contraction Pattern (VCP) ratio, institutional delivery delta, 1-day and 3-day score deltas, and valuation cushion (cohort median upside vs universe median).

### Section 8: Stealth Accumulation, Alpha Audit & PEAD Fast-Track (`eval_radar.go`, `eval_pead.go`, `eval_pead_alpha.go`)
- **Engine**: `AnalyzeNearMissRadar` (8A), `PrintRadarPerformanceAudit` (8B), `AnalyzePEADWatchlist` (8C), and `PrintPEADAlphaAudit` (8D)
- **Mathematical Function**:
  - **8A (Watchlist)**: Tracks institutional accumulation candidates blocked by Stage-1 gates with $\text{DeliveryDelta} \ge +8.0\%$ and non-negative composite Relative Strength ($\text{RS} \ge 0.0$).
  - **8B (Radar Alpha Audit)**: Performs a survivorship-bias-free horizon return audit ($T+5, T+10, T+21$) against the Equal-Weighted (EW) benchmark, calculating empirical win rates, excess returns, 95% by-date cluster bootstrap confidence intervals, and per-blocker 95% median bootstrap CIs (`BootstrapMedianCI`) with Benjamini–Hochberg FDR $q$-values (`ComputeBenjaminiHochbergFDR`, labeled `upper-bound i.i.d.`).
  - **8C (PEAD Monitor)**: Monitors post-earnings breakout digestion ($\text{1D Gain} \ge +8.0\%$, earnings event confirmation within $[-1, +3]$ calendar days, and holding above 200-SMA) across a 21-session horizon, tracking volatility compression, delivery shifts, and secondary coiling. Features multi-gap deduplication (`†`), large cohort truncation, and Section 7 cross-referencing (`↑PEAD`).
  - **8D (PEAD Alpha Audit)**: Evaluates forward excess returns against the universe EW benchmark across frozen post-gap cohorts ($T+5, T+10, T+21$). Computes 95% block cluster bootstrap CIs, enforces a small-sample reliability guard ($n < 5$ marked with `†`), stratifies returns by post-gap digestion stage and natural ascending gap magnitude, and dynamically projects forward maturity dates referencing official exchange holidays.

### Section 9: Daily Top Price Gainers & Model Attribution (`eval_gainers.go`)
- **Engine**: `AnalyzeDailyGainers(ctx, asOfDate, prevDate, indexName, method, radarTickers)`
- **Mathematical Function**: Evaluates session top movers across two disjoint cohorts:
  - **9A (Qualified Gainers)**: Stage-1 cleared compounders with ATR expansion multiples, volume z-scores, and counterfactual portfolio hit attribution.
  - **9B (Universe Gated Movers)**: Top universe gainers that were blocked by Stage-1 gates, computing gate clearance proximity gaps, graduation trajectory, and decorated with `+E` event signal flags when coinciding with corporate earnings releases.

### Section 10: Stage-1 Shadow Mode Relief Gate Divergence (`eval_shadow.go`)
- **Engine**: `AnalyzeShadowDivergence` (`§B4`) & `PrintShadowCalibrationD5` (`§D5`)
- **Mathematical Function**: Runs dual evaluation comparing the baseline strict Stage-1 filter against the Shadow Relief rule (`shadow_relief_v2`). In `§D5`, breaks out `RESCUED_deliv` alongside `RESCUED` / `ALIGNED_PASS` / `ALIGNED_FAIL` across `T+5`/`T+10`/`T+21`, reporting deterministic 95% median bootstrap CIs (`BootstrapMedianCI`, sorting inputs before resampling), Benjamini–Hochberg FDR $q$-values, and `(meanRet desc, grp asc)` tie-breaking.

### Section 11: Gate Churn Rate & Pool Stability Oscillator (`eval_churn.go`)
- **Engine**: `AnalyzeGateChurnReport(ctx, indexName, method, lookbackSessions)`
- **Mathematical Function**: Measures Stage-1 boundary turnover: $\text{ChurnRate} = \frac{\text{Entrants} + \text{Exits}}{\text{PriorPool}}$. Tracks the 300 bps 52-week high hysteresis buffer ($\ge 85\%$ entry, $< 82\%$ exit) and identifies high-frequency gate flicker candidates.

### Section 12: Regime-Conditional Forward Return Stratification (`eval_stratification.go`)
- **Engine**: `AnalyzeRegimeConditionalReturns(ctx, indexName, method)`
- **Mathematical Function**: Stratifies realized 21-day forward returns by the macro regime state at the moment of scoring: Expansion ($R \ge 0.50$), Transitional ($0.30 \le R < 0.50$), and Severe Contraction ($R < 0.30$). Proves regime-conditional alpha generation across bull and bear cycles.

### Section 13: Monotonic Factor Validation, Regime IC & Fama–MacBeth (`eval_rank_ic.go`, `rank_ic.go`)
- **Engine**: `ComputeHorizonRankIC`, `ComputeStationaryBlockBootstrap`, `ComputeRegimeRankIC`, `ComputeFamaMacBeth`, and `RenderRankICSectionD7`
- **Mathematical Function**: Validates monotonic predictive power using daily Spearman rank correlation coefficients ($\rho$) across $T+5$, $T+10$, and $T+21$ forward windows with Bartlett-kernel Newey-West HAC $t$-stats and deterministic Politis–Romano stationary block bootstrap (`Boot_t`, `95% CI`). Splits $T+21$ Stage-1 survivor IC by regime (`§D7.2b`: `R_eff >= 0.50`, `0.30..0.50`, `< 0.30`) with `t_NW` and `Boot t` masked to `—` whenever `n < 10`, and runs 5-factor (`P1–P4 + ScoreAccel`) OLS (`%/1-SD`) and Rank ($\beta$) Fama–MacBeth cross-sectional regressions (`§D7.5`).

### Section 14: Second-Order Quantitative Synthesis & Execution Audit (Part E) (`eval_synthesis.go`)
- **Engine**: `BuildSynthesisFacts`, `RenderSectionE(w, synthesisFacts)`, and `SaveSynthesisPayload(synthesisFacts)`
- **Mathematical & Structural Function**: Aggregates and reconciles all upstream analytical models (Sections 0–13) into an integrated deterministic audit section (Part E, Sections E1–E8) appended to the Master Daily Report, and simultaneously serializes the machine-readable sidecar `report/payload/synthesis_facts_MMDDYY_HHMMSS.json` (updating the stable pointer `report/payload/synthesis_facts.json`).
- **Core Forensic Checks**: Reconciles raw vs smoothed gate clearance, computes dual optimistic and stress regime stop-loss floors, detects lag-peak exhaustion risk, enforces trajectory tolerance bands, evaluates multi-band tape conviction, and emits auditable pre-open execution directives with exact operative sessions to deployment.

---

## 4. Single Source of Truth: Launchpad & Quarantine

Prior to refactoring, Launchpad state and Quarantine logic were duplicated across SQL queries and Go loops. The canonical pure-Go quarantine engine lives in [`pkg/stockpicker/quarantine.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/stockpicker/quarantine.go) (`EvaluateQuarantineDeltas`, `IsCandidateQuarantined`), and [`pkg/pithistory/launchpad.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/launchpad.go) delegates `pithistory.IsCandidateQuarantined` directly to `stockpicker.EvaluateQuarantineDeltas` while maintaining SQL CTE parity for DuckDB analytics. For historical pre-`2026-11-12` scale-break dates, `BuildPreMultiplierHistory` in `pkg/pithistory/db.go` reconstructs pre-multiplier score histories.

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
                           ├── LAUNCHPAD-ARMED ((VCP ≤ 0.60, Deliv Δ ≥ +6%/+8% Def, RS ≥ 20%) OR (Deliv Δ ≥ +10%, VCP ≤ 0.65, RS ≥ 12%), Pre-Vol ≤ 0.85, Rising Score)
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

### Pre-Ignition Volume Dry-Up Guard & Two-Lane Armed Gate

To ensure `LAUNCHPAD-ARMED` captures quiet supply dry-ups prior to institutional expansion rather than already-churning breakouts, [`SQLArmedPredicate`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/launchpad.go) and [`ClassifyLaunchpad`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/launchpad.go) enforce:
1. **Two-Lane Quality Gate**:
   - **Lane 1 (Standard Coils)**: $\text{VCP} \le 0.60 \land \text{Composite RS} \ge +20.0\% \land \Delta\text{Deliv} \ge +6.0\%$ (Defensive Healthcare/Pharma/Hospitals/Medical Devices: $\Delta\text{Deliv} \ge +8.0\%$).
   - **Lane 2 (Heavy Delivery Compensatory)**: $\Delta\text{Deliv} \ge +10.0\% \land \text{VCP} \le 0.65 \land \text{Composite RS} \ge +12.0\%$.
2. **Pre-Ignition Volume Dry-Up (`MaxPreIgnitionVolRatio = 0.85`)**: Evaluated at $T_{-1}$ (strictly prior to ignition day $T_0$) via `SQLPreIgnitionVolDryUpCTE()` against raw `prices`:
   $$\text{Pre-Vol} = \frac{\overline{\text{Vol}}_{5\text{D}}(t-1)}{\overline{\text{Vol}}_{50\text{D}}(t-1)} \le 0.85 \quad (\text{or } \texttt{NULL} \text{ if } < 50 \text{ prior sessions})$$

### SQL CTE Generation Primitives

To guarantee zero drift between Go unit tests and DuckDB analytical queries, `launchpad.go` exposes SQL expression generators:
- `SQLTrajectoryDatesCTE()`: Generates aligned calendar date ranks ($T_0, T_1, T_2, T_3$).
- `SQLPreIgnitionVolDryUpCTE()`: Computes per-session trailing `vol_ratio_t1` ($\overline{\text{Vol}}_{5\text{D}}(t-1) / \overline{\text{Vol}}_{50\text{D}}(t-1)$) directly from `prices` with zero ignition-bar lookahead.
- `SQLArmedPredicate(...)`: Emits the canonical Two-Lane + Ghost-Velocity + `Pre-Vol <= 0.85` boolean condition shared by Runway, Section 7B Alpha Audit, and `GetArmedHistory`.
- `SQLLaunchpadClassificationCaseFull(...)` (and `SQLLaunchpadClassificationCase` / `SQLLaunchpadClassificationCaseWithSector`): Emits the identical 9-tier classification `CASE WHEN` block for SQL execution.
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
   - **Advancement (`AdvancePEADEpisodes`)**: Executed each session prior to rendering. Stocks that drop below their 200-Day SMA are marked `INVALIDATED` (evaluated against daily prices directly, ensuring decoupling from Stage-1 candidate view materialization). Stocks achieving $\text{VCP} \le 0.80 \land \text{Deliv}\Delta \ge +0.04$ transition to `GRADUATED`. Episodes uncoiled after 21 trading sessions (`trading_days.seq` session differences) transition to `EXPIRED`.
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
3. **Newey-West & Stationary Block Bootstrap**: Daily forward return windows overlap (e.g., consecutive sessions share 20 days of forward returns in a $T+21$ evaluation). Both Bartlett-kernel Newey-West HAC variance ($L = \text{Horizon} - 1$, confirmed at $|t_{\text{NW}}| \ge 1.96$) and deterministic Politis–Romano stationary block bootstrap (`ComputeStationaryBlockBootstrap`, expected block length $b = \text{Horizon}$, `nBoot = 2000`, fixed-seed `math/rand/v2` PCG) are reported in `§D7.1`.
   $$\sigma^2_{\text{NW}} = \gamma_0 + 2 \sum_{j=1}^{L} \left(1 - \frac{j}{L + 1}\right) \gamma_j$$
4. **Regime-Conditioned IC (`§D7.2b`) & 5-Factor Fama–MacBeth (`§D7.5`)**: `ComputeRegimeRankIC` splits Stage-1 survivors into `Expansion (R_eff >= 0.50)`, `Transitional (0.30..0.50)`, and `Contraction (R_eff < 0.30)`, masking `t_NW` and `Boot t` to `—` with `[INSUFFICIENT SAMPLE (n < 10)]` when `Dates < 10`. `ComputeFamaMacBeth` runs daily 5-factor (`P1–P4 + ScoreAccel`) cross-sectional OLS (`%/1-SD`) and Rank ($\beta$) regressions via a pure-Go 6×6 partial-pivoting Gaussian-elimination solver (`solveLinearSystem` / `fitOLS5`, skipping dates with factor $\text{std} \le 10^{-9}$).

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
3. **Holdings Snapshot Purge & Selected Guard**: `PersistSnapshot` in `pkg/pithistory/db.go` deletes existing `pit_holdings` rows for `(as_of_date, index_name, method)` prior to inserting newly selected holdings, preventing stale deselected tickers from lingering across re-runs. Downstream, `AnalyzeExecutiveSummary` guards `pit_holdings` queries with `(sc.selected IS NULL OR sc.selected = true)` and `RenderCapitalDeploymentAudit` cross-checks `quarantinedMap` to dynamically recompute deployed and cash percentages.
4. **Concurrency Control**: DuckDB employs process-level file locking. All tests that touch `data/mycase.db` must execute with `-p 1` (`go test -p 1 ./pkg/pithistory/...`) to avoid file contention.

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
| [`launchpad.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/launchpad.go) | [`launchpad_test.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/launchpad_test.go) | 9-tier state classification, Two-Lane `LAUNCHPAD-ARMED` gate, Pre-Ignition Volume Dry-Up (`Pre-Vol <= 0.85`, `SQLPreIgnitionVolDryUpCTE`, `SQLArmedPredicate`), Tight-Coil Guard ($\text{VCP} \le 0.75 \land \text{Deliv} > 0$), Rebound Guard ($\Delta_{1D} \ge 3.0\text{ pt}$), Outflow quarantine, and SQL CTE string parity (`SQLLaunchpadClassificationCaseFull`) |
| [`metrics.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/yfinance/metrics.go) | [`metrics_earlymb_test.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/yfinance/metrics_earlymb_test.go) | Exact `CalculateVCPTightness` ($\text{ATR}_{10}/\text{ATR}_{60}$) ratio + `0.20` (`20%`) single-day normalized TR outlier cap, and `CalculateCompositeRSAligned` timestamp-aligned return windows across `21/63/252` sessions |
| [`eval_attrition.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/eval_attrition.go) | [`eval_attrition_test.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/eval_attrition_test.go) | Elimination rates, bottleneck taxonomy grouping (`< 200 SMA`, `ROCE`, `52W High`), `DATA_FETCH_FAILED` detection, and stealth accumulation near-miss count |
| [`eval_sectors.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/eval_sectors.go) | [`eval_sectors_test.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/eval_sectors_test.go) | Score quantile distributions (P10 to P90), sector concentration caps (max 20% / 1 stock per sector in top-5), and 100% cash preservation triggers |
| [`eval_trajectory.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/eval_trajectory.go) | [`eval_trajectory_test.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/eval_trajectory_test.go) | Component shift attribution (`Deliv Inflow`, `Accum on Dip`, `VCP Tight`, `RS Surge`), tight-coil protection vs quarantine into `DeclinerMap` |
| [`eval_health.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/eval_health.go) | [`eval_health_test.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/eval_health_test.go) | Temporal price and delivery bar staleness, metric variance freezing across consecutive runs, and critical alerts on dropped portfolio holdings |
| [`eval_gainers.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/eval_gainers.go) | [`eval_gainers_test.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/eval_gainers_test.go) | Qualified compounders (9A) vs universe gated movers (9B), counterfactual portfolio hit attribution (`CF#1`), near-miss pre-signals, and convicton cohorts |
| [`eval_shadow.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/eval_shadow.go) | [`eval_shadow_test.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/eval_shadow_test.go) | Shadow relief rule evaluation (`ROCE-BORDER` tiered `delivery_override`, `sector_cfo_relief`), `R_eff >= 0.50`-gated `P90`-adaptive shadow hurdle (`EvaluateShadowAdaptiveHurdle`), `§B4` rendering, and `§D5` `T+5`/`T+10`/`T+21` scorecard with `RESCUED_deliv` breakout, deterministic `BootstrapMedianCI`, and BH FDR $q$-values |
| [`eval_churn.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/eval_churn.go) | [`eval_churn_test.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/eval_churn_test.go) | Daily turnover formula $\frac{\text{Entrants} + \text{Exits}}{\text{PriorPool}}$, boundary exit categorization, 300 bps 52W high hysteresis buffer, and $\ge 2$ crossing flicker watchlists |
| [`eval_stratification.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/eval_stratification.go) | [`eval_stratification_test.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/eval_stratification_test.go) | Stratification across Expansion ($R \ge 0.50$), Transitional ($0.30 \le R < 0.50$), and Severe Contraction ($R < 0.30$) bands, excess alpha calculation against EW benchmark |
| [`rank_ic.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/rank_ic.go) | [`rank_ic_test.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/rank_ic_test.go) | Spearman rank correlation ($\rho$), Newey-West HAC, deterministic stationary block bootstrap (`ComputeStationaryBlockBootstrap`), regime-conditioned IC (`§D7.2b`), 5-factor OLS/Rank Fama–MacBeth (`§D7.5`), `BootstrapMedianCI`, and BH FDR (`ComputeBenjaminiHochbergFDR`) |
| [`paper_ledger.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/paper_ledger.go), [`eval_paper_ledger.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/eval_paper_ledger.go) | [`paper_ledger_test.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/paper_ledger_test.go) | Coherent `T+1` paper portfolio (`§A6`) and `B2` probe counterfactual (`§A7`) with `EnforceCashCap: true` fixed-capital hard-skip guard (`availableCash - pendingBuyCapital < allocCap` $\to$ `⏸ CASH-SKIP` with `pit_candidate_scores` sector fallback) |
| [`holding_sentry.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/holding_sentry.go) | [`holding_sentry_test.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/holding_sentry_test.go) | Level 1 (Coil Decay), Level 2 (Distribution Outflow), and Level 3 (Trend Rupture) alerts, candidate swap discovery, and sector-neutral capital reallocation |
| [`eval_pead.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/eval_pead.go), [`eval_pead_alpha.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/eval_pead_alpha.go), [`pead_tracker.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/pead_tracker.go), [`pead_parser.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/pead_parser.go) | [`eval_pead_test.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/eval_pead_test.go), [`pead_tracker_test.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/pead_tracker_test.go), [`pead_parser_test.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/pead_parser_test.go) | Multi-format earnings date parsing, calendar proximity window ($[-1, +3]$ days), 200-SMA hold checks, decoupled price invalidation, VCP/delivery graduation transitions, Section 8C rendering fidelity, and Section 8D longitudinal alpha audit event study with small-sample $n<5$ guards |
| [`eval_synthesis.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/eval_synthesis.go) | [`eval_synthesis_tier2_test.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/eval_synthesis_tier2_test.go) | Part E deterministic synthesis generation, E1–E8 structural rendering, `AttributeScoreShift`, stop-loss floor boundary math, trajectory tolerance bands, machine telemetry serialization to `report/payload/synthesis_facts_*.json`, and stable symlink maintenance |
| [`formatters.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/formatters.go) | [`formatters_test.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/formatters_test.go) | Display boundaries: compact sector strings ($\le 8\text{ chars}$), concise sector names ($\le 15\text{ chars}$), and bottleneck truncation ($\le 28\text{ chars}$) |
| Report & Synthesis Lint | [`report_text_lint_test.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/report_text_lint_test.go), [`section_schema_test.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/section_schema_test.go), [`eval_fallback_test.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/eval_fallback_test.go) | Banned narrative token lint, `§A1`–`§E8` section reference schema integrity, and zero hardcoded fallback ticker literals |
| PIT Clock & Quarantine | [`pit_ast_test.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/stockpicker/pit_ast_test.go), [`quarantine_test.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/stockpicker/quarantine_test.go) | Static AST verification of zero evaluation wall-clock calls, canonical `DELIVERY_FLIGHT` / `FACTOR_DROP_1D` / `FACTOR_BLEED_3D` quarantine, and fail-closed `UNVERIFIABLE` verdicts |

### 4. Zero-Fidelity Loss Guarantee

Any change to analytical SQL queries or formatting functions must preserve complete fidelity across production output. Full pipeline verification is confirmed via:

```bash
go run main.go pit analysis --index niftytotalmarket --method earlymb
```

The CLI orchestrator executes all 14 sections sequentially, confirming that data pass-throughs (such as Section 5 decliners suppressing Section 7 launchpad candidates and Section 8A radar candidates attributing Section 9 daily movers) function identically in live operations as verified by unit tests.

---

## 11. The Three-Tier Decoupled Synthesis Architecture

### Executive Overview: The Unified Pipeline Architecture

To achieve institutional-grade accuracy, zero hallucinations, and sub-second execution while preventing file clutter, human-readable reports live in `report/` and machine-readable telemetry payloads live in `report/payload/`:

```
[ DuckDB: mycase.db (Authoritative Source) ]
         │
         ▼
┌────────────────────────────────────────────────────────────────────────┐
│ MASTER PIPELINE ENGINE (earlymb Core + Synthesis Engine)               │
│ • Runs 100% locally in < 50ms without AI or API calls.                 │
│ • Computes Parts A, B, C, D AND the complete Part E Synthesis.         │
│ • Emits exactly TWO timestamp-matched artifacts:                       │
│                                                                        │
│   1. Master Daily Report: report/EMB_MMDDYY_HHMMSS.txt                │
│      (Parts A, B, C, D + Integrated PART E Synthesis)                 │
│      [Contains explicit header link to JSON Telemetry Sidecar]         │
│                                                                        │
│   2. Telemetry Sidecar: report/payload/synthesis_facts_MMDDYY_HHMMSS.json
│      (Compact pre-digested 40-line factual payload for AI/dashboards;  │
│       also symlinked/copied to report/payload/synthesis_facts.json)   │
└──────────────────────────────────┬─────────────────────────────────────┘
                                   │
                                   ▼
┌────────────────────────────────────────────────────────────────────────┐
│ TIER 3: AI Executive Narrator (Tiny 1-Turn LLM Call)                   │
│ • Ingests ONLY report/payload/synthesis_facts_MMDDYY_HHMMSS.json       │
│   (or the stable pointer report/payload/synthesis_facts.json).        │
│ • Strictly bounded by verbatim number guards and 160-word limit.       │
│ • Output: Chat UI / Terminal Morning Brief                             │
└────────────────────────────────────────────────────────────────────────┘
```

### Directory & File Organization

```text
report/
├── EMB_111826_231500.txt              <-- Master Daily Report (Parts A-E)
├── EMB_111926_231803.txt              <-- Master Daily Report (Parts A-E)
└── payload/                           <-- DEDICATED MACHINE TELEMETRY DIRECTORY
    ├── synthesis_facts_111826_231500.json
    ├── synthesis_facts_111926_231803.json
    └── synthesis_facts.json           <-- STABLE POINTER (Symlink / Copy of latest)
```

#### The Stable Pointer (`report/payload/synthesis_facts.json`)
* **Content:** Exact byte-for-byte identical JSON content as the latest timestamped file (`report/payload/synthesis_facts_MMDDYY_HHMMSS.json`).
* **Why It Exists:** Downstream automated consumers (morning CRON jobs, Telegram/Slack bots, dashboard widgets, or Tier 3 AI invocations) require a fixed, immutable file path to read from daily without parsing directory listings or sorting timestamps.
* **Mechanism:** Created automatically by `SaveSynthesisPayload` via symlink (`ln -sf synthesis_facts_MMDDYY_HHMMSS.json synthesis_facts.json`) or file copy on environments where symlinks are restricted.

---

### Tier 1: Primary Daily Report Mathematical Enhancements

Low-hanging quantitative signals pre-computed in-memory by the database/report engine before printing:

1. **Master Header Link to Telemetry Sidecar**:
   At the very top of `report/EMB_MMDDYY_HHMMSS.txt` (lines 10–12), prints the authoritative relative path link to the machine-readable sidecar:
   ```text
   Engine Build:   commit 0ba4d28+dirty | Config SHA: 7c6ffc5bb181faf8
   Calendar Audit: Verified 4 NSE holidays in PIT range
   Telemetry Link: report/payload/synthesis_facts_MMDDYY_HHMMSS.json
   ```

2. **§A2: Horizon & Hurdle Box Enhancements**:
   - **T+1 Projected Smoothed Score:**
     $$\text{Smoothed}_{T+1} = 0.30 \times (\text{Raw}_{\text{today}} \times R_{\text{eff,today}}) + 0.70 \times \text{Smoothed}_{\text{eff,today}}$$
   - **Regime Stop-Loss Floors (Optimistic & Stress-Case):**
     $$\text{Floor}_{\text{optimistic}} = \frac{30.0 - 0.70 \times \text{Smoothed}_{\text{eff}}}{0.30 \times \text{Raw}}$$
     $$\text{Floor}_{\text{stress}} = \frac{30.0 - 0.70 \times \text{Smoothed}_{\text{eff}}}{0.30 \times (\text{Raw} \times 0.85)}$$
     *Fragility Alert:* If $\text{Floor}_{\text{stress}} \ge R_{\text{eff}} - 0.05$, prints: `🟡 STRESS BOUNDARY NEAR: Stress floor [X] is within 0.05 of R_eff [Y]`.
   - **Blocker Nature:**
     - `LAG-ONLY`: If $R_{\text{req}} \le R_{\text{eff}}$ (regime supportive, mechanical smoothing delay only).
     - `REGIME-INSUFFICIENT`: If $R_{\text{req}} > R_{\text{eff}}$ (requires macro expansion).

3. **§B1: Trajectory Class Tolerance Bands & Load-Bearing Pillar Tag**:
   In the `Velocity Pattern` column, appends mathematically defined trajectory and pillar dominance tags:
   - **Trajectory Class Tolerance Logic:**
     - `[B-SURGE ⚠]`: Fires if $\Delta_{3\text{D}} > (3 \times \Delta_{1\text{D}} \times 1.5) \lor (\Delta_{1\text{D}} \le 0 \land \Delta_{3\text{D}} > 0)$. Carries $-0.0716$ ScoreAccel drag.
     - `[A-STEADY]`: Fires if $\frac{|\Delta_{3\text{D}} / 3 - \Delta_{1\text{D}}|}{\max(|\Delta_{1\text{D}}|, 0.5)} < 0.40$.
     - `[C-DEAD-CAT]`: Fires if $\Delta_{1\text{D}} > 0 \land \Delta_{3\text{D}} < 0$.
   - **Load-Bearing Pillar Dominance Tag (Evaluated in Precedence Order):**
     - `P4-LEAD`: $\text{VCP} \le 0.65 \land \Delta\text{Deliv} \ge +6.0\%$ (P4 delivery confirmation takes top precedence).
     - `P2-LEAD`: $\text{VCP} \le 0.65 \land \Delta\text{Deliv} \ge +2.0\% \land \Delta\text{Deliv} < +6.0\%$ (tight base coil lead).
     - `P1-LEAD`: $\text{CompRS} \ge +30.0\% \land \Delta\text{Deliv} < +4.0\%$ (RS-dominant without delivery; momentum artifact).
     - `P3-LEAD`: $\text{RVOL Z} \ge +0.5 \land \Delta\text{Deliv} < +2.0\% \land \text{VCP} > 0.85$ (exhaustion volume footprint; Pillar 3 negative IC).

4. **§A4.3: Tape Severity Grading (Full Multi-Band Scale)**:
   Evaluates attribution ratios across standardized string constants:
   - `🔴 MAXIMUM-SEVERITY CAUTION (Low-Conviction Beta Bounce)`: $\text{Tail Survivors} \ge 70\% \land \text{STEALTH/ARMED} \le 10\% \rightarrow$ `"tape_severity": "MAXIMUM_SEVERITY_BETA_BOUNCE"`.
   - `🟡 MODERATE CAUTION (Broad Participation, Thin Conviction)`: $\text{Tail Survivors} \ge 50\% \land \text{STEALTH/ARMED} \le 25\% \rightarrow$ `"tape_severity": "MODERATE_CAUTION"`.
   - `🟢 HIGH CONVICTION (Institutional Base Breakouts)`: $\text{STEALTH/ARMED} \ge 40\% \rightarrow$ `"tape_severity": "HIGH_CONVICTION"`.
   - `⚪ BALANCED PARTICIPATION (Standard Rotation)`: Intermediate distributions $\rightarrow$ `"tape_severity": "BALANCED_PARTICIPATION"`.

5. **§A5: Automated Sector Distribution Cluster Alert**:
   Groups by sector where negative shift driver $\in$ (`Pivot Overextended`, `RS Decay`, `Deliv Outflow`). If count $\ge 3$ in any sector, prints:
   `⚠ SECTOR DISTRIBUTION ALERT: <Sector> (<N> names hitting <Driver>)`.

6. **§A5: Delivery Metric Formatting Disambiguation**:
   Column header explicitly labeled `1D DelivΔ` (session change) vs driver annotation `(Abs Deliv: XX.X%)` to eliminate pipeline data-lag confusion.

7. **§B5: DelivΔ Normalization vs Tape Baseline**:
   In the Near-Miss table, displays net delivery divergence against §C6 pool average:
   `+41.0% (+41.7% vs tape -0.7%)`.

---

### Tier 2: Integrated Section E & JSON Telemetry Sidecar

#### Part E Structure inside the Main Report
```text
=======================================================================================================================
               PART E — SECOND-ORDER QUANTITATIVE SYNTHESIS & EXECUTION AUDIT (Deterministic)
=======================================================================================================================
Telemetry Sidecar Link: report/payload/synthesis_facts_MMDDYY_HHMMSS.json
Status                : NO DEPLOYMENT-READY CANDIDATES (Runway Monitor Active)

--- E1. EXECUTION MATH, STOP-LOSS FLOORS & BLOCKER SENTRY ---
  • Top Candidate        : NSE:SHRIPISTON (Raw: 48.5 | Smoothed Eff: 29.6 | T+1 Proj: 31.80 pts)
  • Hurdle Reconciliation: Raw Gap: +9.0 pt (vs 39.5 macro hurdle) | Smoothed Gap: -0.4 pt (vs 30.0 gate)
  • Blocker Nature       : LAG-ONLY (Smoothing delay; regime supportive)
  • Regime Stop-Loss     : Optimistic Floor: 0.6366 | Conservative Stress Floor (-15% Raw): 0.7490
  • Fragility Alert      : 🟡 STRESS BOUNDARY NEAR (Stress floor 0.7490 is within 0.05 of R_eff 0.7600)
  • Lag-Peak Risk        : 🔴 ACTIVE (Score fading while smoothing lags clearance; peak-pass hazard)

--- E2. TRAJECTORY, SCOREACCEL DRAG & DISPLACEMENT DEFENSE ---
  • Classification       : NSE:SHRIPISTON -> B_FRONT_LOADED_SURGE (Load-Bearing Pillar: P4-LEAD)
  • Disqualification     : DISQUALIFIED FROM LIVE ENTRY (ScoreAccel drag & LAG_PEAK_RISK)
  • Eliminated Candidate : NSE:KPIL -> Disqualified (SCORE_ACCUMULATION_GATE | Trajectory A_STEADY)
  • Eliminated Candidate : NSE:PERSISTENT -> Disqualified (SCORE_ACCUMULATION_GATE | Trajectory A_STEADY)
  • Eliminated Candidate : NSE:ACUTAAS -> Disqualified (PEAD_GRADUATION_PARADOX_0_PCT_HIT | Trajectory A_STEADY)

--- E3. SECTOR CLUSTERING & RVOL EXHAUSTION ---
  • Sector Alerts        : None detected (No sector >= 3 distribution names)
  • Correlated Beta Drag : Sector distribution filters applied to eliminate correlated breakdown risks.
  • RVOL Discriminator   : Candidates with RVOL Z > 0.5 without base tightness penalized as exhaustion.

--- E4. TAPE CONVICTION & ATTRIBUTION INVERSION ---
  • Tape Grading         : MAXIMUM_SEVERITY_BETA_BOUNCE (80% Tail Survivors, 0% ARMED, 10% Top Quartile)
  • Pool Breadth         : P90-P50 Spread at 9.6 pts
  • Relative Strength    : Stage-1 Avg CompRS: +11.0% (CYCLE_LOW_WASHOUT)

--- E5. EMPIRICAL ALPHA & FACTOR IC AUDIT ---
  • Composite Score IC   : Factor IC tracking active across horizons (T+5, T+10, T+21).
  • Regime Validation    : UNVALIDATED (N_eff = 3 dates < 5 boundary; operating outside statistical confidence)
  • ROCE Gate Alpha      : Raw T+5: +0.78% | Regime Discounted: DISCOUNTED (27 Contraction dates vs 3 Expansion dates)

--- E6. HISTORICAL RUNNERS & PRECEDENT SENTRY ---
  • Precedent Check      : Prior deployments at R_eff >= 0.50 returned to cash within 2 sessions.
  • Hysteresis Buffer    : 0 obligations protected by hysteresis guardrails.

--- E7. VALUATION ASYMMETRY ---
  • Top Candidate MOS    : NSE:SHRIPISTON (OVERVALUED | MoS vs Universe: -5.7%)

--- E8. PRE-OPEN EXECUTION DIRECTIVE ---
  • Deployment Decision  : ZERO ALLOCATION (100.0% CASH PRESERVATION)
  • Nearest Candidate    : NSE:ZYDUSLIFE (STEALTH-LOW, Raw 45.2, DelivΔ +9.4%, Smoothed T+1: 26.12, Gap -3.88 pt)
  • Trajectory Proximity : ⚠️ BOUNDARY PROXIMITY (Margin: 0.03 to [B-SURGE] threshold; caveat structural stability)
  • Binding Constraint   : SCORE_ACCUMULATION (SCORE_STABILITY_CV (0.28 vs 0.08 threshold))
  • Estimated Sessions   : 1 session to smoothed gate; 3 sessions to ARMED confirmation.
```

#### Telemetry Sidecar Schema (`SynthesisPayload`)
Defined in [`eval_synthesis.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/eval_synthesis.go):
- `as_of`, `prior_date`, `report_timestamp`, `report_path`, `telemetry_link`, `data_integrity_flags`
- `regime`: `r_eff`, `r_eff_velocity_3d`, `velocity_decelerating`, `regime_band`, `n_eff_dates`, `statistically_validated`, `prior_deployments_at_similar_reff_returned_to_cash_within`, `hysteresis_kept_obligations`
- `deployment_status`: Enum (`NO_DEPLOYMENT_READY_CANDIDATES`, `DEPLOYMENT_READY`)
- `top_candidate`: `ticker`, `flicker_status`, `valuation_tier`, `valuation_mos_vs_universe`, `raw_score`, `smoothed_eff_today`, `smoothed_eff_t1`, `deployment_gate`, `clears_smoothed_gate_today`, `clears_smoothed_gate_t1`, `clears_smoothed_gate` (legacy alias for `clears_smoothed_gate_t1`), `regime_stop_loss_optimistic`, `regime_stop_loss_stress_15pct`, `trajectory_class`, `score_accel_penalty`, `lag_peak_risk`, `pead_contaminated`, `load_bearing_pillar`, `disqualified`, `disqualification_reason`
- `eliminated_candidates`: Array of `{ticker, reason, trajectory}`
- `nearest_candidate`: `ticker`, `tier`, `raw_score`, `deliv_delta`, `load_bearing_pillar`, `trajectory_boundary_proximity`, `trajectory_band_margin`, `smoothed_eff_today`, `smoothed_eff_t1`, `hurdle_gap_t1`, `binding_constraint`, `binding_condition_detail`, `target_score`, `score_velocity_3d_delta`, `cv_sessions_estimated`, `sessions_to_smoothed_gate`, `sessions_to_armed_confirmation`, `formula_audit`
- `sector_distribution_alerts`: Array of triggered sector strings
- `gate_alpha_regime_adjusted`: ROCE raw vs discounted
- `tape_severity`, `tape_attribution` (`tail_survivor_pct`, `stealth_armed_pct`, `top_quartile_pct`), `avg_comp_rs`, `avg_comp_rs_trend`, `p90_p50_spread`
- `shadow_p90_gate`: `active`, `p90`, `shadow_gate`, `spot_floor`, `static_cleared`, `shadow_cleared`, `unlocked_tickers`
- `shadow_roce_promotion`: `ready_for_live`, `n_eff_dates`, `t21_samples`, `t10_samples`, `rescued_t10_median`, `aligned_pass_t10_median`, `rescued_t21_median`, `aligned_pass_t21_median`, `r_eff_gate`

---

### Tier 3: AI Executive Narrator Specification

* **Input**: Ingests **ONLY** `report/payload/synthesis_facts.json` (zero raw table parsing).
* **Execution Prompt**: Located at [`docs/analysis.prompt.local.md`](file:///Users/raghavgarg/Projects/myGo/mycase/docs/analysis.prompt.local.md).
* **Strict Execution Rules (1–10)**:
  1. **Verdict**: Lead with a blunt, decisive call (Yes / No / Wait) in the first sentence.
  2. **Candidates**: Cite top candidate, smoothed gate status, disqualification/approval reason, and trajectory class. Then cite nearest candidate with parentheticals (tier, pillar, hurdle gap), binding constraint, and operative sessions.
  3. **Market Context**: Reference sector alerts (state clearly if none active) and tape severity, including tail survivor % and stealth armed % (plus Avg CompRS).
  4. **Mechanistic Smoothing Lag**: Prove whether anti-whipsaw smoothing lag protects or traps capital using the payload.
  5. **Strict Grounding Guard**: Every number must appear verbatim in the JSON payload. Exact categorical labels on objects. No inferred labels or invented framing (e.g., `"100% cash"`, `"Stage-1"`, `"daily gainers"` are forbidden). Missing metric: write `[DATA MISSING]`.
  6. **No Generalizations**: Do not reference sector conditions, tape severity, or prior session context unless non-null in payload.
  7. **Desk-Note Style & Length**: Exactly 1 paragraph. Maximum 160 words. No bullet points. Plain English for SNAKE_CASE enums.
  8. **Data Integrity Guard**: If `data_integrity_flags` is non-empty, prepend: `"Data integrity caveat: [field] conflict on [ticker] remains unresolved — verify before acting on this verdict."`
  9. **Trajectory Boundary Proximity Guard**: If `nearest_candidate.trajectory_boundary_proximity` is true, append clause noting its margin to reclassification and that it should not be treated as a confirmed structural signal.
  10. **Operative Sessions Rule**: Always use `sessions_to_armed_confirmation` as the operative figure, not `sessions_to_smoothed_gate`.

### Summary Responsibility Matrix

| Feature / Artifact | Output Location / Owner | Format | Primary Consumer |
|---|---|---|---|
| **Raw Tables (Parts A–D)** | `report/EMB_MMDDYY_HHMMSS.txt` | ASCII Tables | Quantitative Analysts / Audit Trail |
| **Telemetry Link Header** | `report/EMB_MMDDYY_HHMMSS.txt` (Line 10) | Plain Text Link | Engineers / Post-processors |
| **Deterministic Synthesis (Part E)** | `report/EMB_MMDDYY_HHMMSS.txt` (Section E) | ASCII Synthesis Sections | Traders / Human Review |
| **Machine Telemetry Sidecar** | `report/payload/synthesis_facts_MMDDYY_HHMMSS.json` | Compact JSON Payload | Tier 3 AI Narrator / Dashboards / APIs |
| **Symlink to Latest Telemetry** | `report/payload/synthesis_facts.json` | Symlink / Copy | Automated Morning CRON Scripts |
| **Executive Morning Verdict** | Terminal / Chat UI (Tier 3 LLM) | 1-Paragraph Text (<160w) | Portfolio Manager Pre-Open Directive |

---

### Phase 1–3 Statistical, Provenance & Execution Architecture (`1bf64e1`)

1. **Provenance Schema & Safe View Projection ([`db.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/db.go), [`history_queries.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/history_queries.go), [`eval_health.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/eval_health.go)):**
   - Added `config_sha` and `capture_mode` (`LIVE` | `RECOMPUTED` | `UNKNOWN`) to `pit_runs` with automatic `UNKNOWN` backfill for historical rows.
   - Replaced `SELECT * FROM pit_runs` in `v_pit_runs` with explicit column projection across all `UNION ALL` branches so `ALTER TABLE` migrations never cause view column-count mismatches.
   - `GetProvenanceSummary` surfaces `ProvenanceMix` (`LIVE`, `RECOMP`, `UNK`, `+dirty`, `ConfigSHAs`, `Clean-LIVE`) across `§D1`, `§D2`, `§D4`, `§D5`, `§D6`, and `§D7` without emptying `§D` tables; formal promotion checks filter strictly to clean `LIVE` runs.
   - `EvaluateRegimeFreeze` (`§D1`) inspects `R_eff` alongside `r_raw`, `stage1_survivors`, `bench_last_bar`, and `breadth_last_bar`, exempting `0.20`-floor / `1.00`-cap saturation and labeling `SLEW_HOLD` vs. `FROZEN_STALE`.

2. **Statistical Rigor Engine ([`stats_rigor.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/stats_rigor.go)):**
   - **Dynamic Block Display (`DynamicNBlocks`, `FormatBlockStatsDisplay`):** `n_blocks = floor(matured_T21_dates / 21)`. Prints `NO BLOCK STATS (n_blocks=N)` when `< 3`, per-block values + sign-consistency tagged `PROVISIONAL (per-block, n_blocks=N)` for `3 <= n_blocks < 5`, and deterministic bootstrap `95%` CIs from `n_blocks >= 5` (promotion gated at `>= 8`).
   - **Two-Way Clustered Variance (`TwoWayClusteredMeanCI`):** Cameron–Gelbach–Miller (`date + ticker`) clustering with a strict `>= 10` clusters per dimension floor; emits `INSUFFICIENT CLUSTERS` when `< 10/10` (`§D2`, `§D4`, `§D5`, `§D6`).
   - **BH FDR & `LIQUIDCASE`-Relative Joins:** `ComputeBHFDR` computes Benjamini–Hochberg `q`-values across `§D2`, `§D4`, `§D5`, `§D6`, and `§D3` sole-blockers. `LookupLiquidCaseHorizonReturns` joins `NSE:LIQUIDCASE` horizon returns, backed by automatic `NSE:LIQUIDCASE` bhavcopy healing in [`delivery_sync.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/delivery_sync.go).

3. **Disqualification Reconciliation & Portfolio Friction ([`eval_synthesis.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/eval_synthesis.go), [`phase2_helpers.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/phase2_helpers.go), [`tax.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/costs/tax.go), [`phase3_helpers.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/phase3_helpers.go)):**
   - Removed the hardcoded `"SCORE_ACCUMULATION_GATE"` fallback in `§E2` synthesis; `ReconcileDisqualReason` enforces `QUARANTINE > OVEREXT-DEFER > DEFICIT > ALLOC BUFFER` (precomputing `EvaluateEntryOverextension` before `§E2` and reconciling `CleanT21Queue` + `ValPctMap` in `ReconcileSynthesisWithPortfolio`).
   - Added `PortfolioTaxConfig` & `ComputePortfolioNetTax` (`20%` STCG + configurable surcharge + `4%` cess with portfolio loss set-off; separate `30%` + `4%` `LIQUIDCASE` slab-rate tax; `₹18` GST-inclusive DP per scrip per day via `ComputeSellDPCharge`; `0.1%` delivery STT) and ADV-tiered `V2` fallback slippage (`25 / 50 / 75 bps` on `T+1 Open`).
   - Added `ComputeAllNamesSoleBlockerLedger` (`§D3`), `EvaluateStopCalibration` (`§A6`/`§A7`), and `FormatP3MultiHorizonShadow` (`§D7`).
   - **DuckDB Single-Connection Discipline:** Queries in `pkg/pithistory` close `sql.Rows` before issuing nested lookups (`GetProvenanceSummary`, `epQuery`) to avoid deadlocking DuckDB's `MaxOpenConns(1)` pool.


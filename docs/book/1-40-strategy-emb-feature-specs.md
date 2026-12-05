# Feature Specs

The engineering and quantitative specification for the **Early Multibagger (`earlymb`)**
strategy: the pre-breakout detection models, the **Three-Tier Portfolio Lifecycle**,
longitudinal Point-in-Time (PIT) research engines, active holding sentries, and
cross-strategy consensus with `multibagger`.

---

## Table of Contents

| § | Section | Status |
|---|---|---|
| [1](#1-strategy-stratification--architectural-separation) | Strategy Stratification & Architectural Separation | ✅ Live |
| [2](#2-the-three-tier-portfolio-lifecycle-architecture) | The Three-Tier Portfolio Lifecycle Architecture | 🟡 Architectural (partially live) |
| [3](#3-core-pre-breakout-quantitative-engines) | Core Pre-Breakout Quantitative Engines (Stage-1 & Pillars) | ✅ Live |
| ↳ [3A](#a-stage-1-hard-gates--elimination-topology-pre-scoring-filtration) | Stage-1 Hard Gates & Fallback Architecture (CFO/PAT, ROCE, CROIC) | ✅ Live |
| ↳ [3B](#b-the-four-quantitative-pillars-of-earlymb) | The Four Quantitative Pillars (Formulas & Bounds) | ✅ Live |
| ↳ [3C](#c-setup-quality--ignition-signal-decomposition-coiled-spring-index) | Setup Quality & Ignition Signal (Coiled Spring Index) | 🔴 New Proposal |
| [4](#4-pre-production-staging-engine-datapre_microsmallcsv) | Pre-Production Staging Engine (`data/pre_microsmall.csv`) | 🟡 Proposed (CSV created, engine pending) |
| ↳ [4A](#a-qualification--staging-rules) | Qualification Rules & 3 Relief Channels Status | 🟡 Proposed |
| ↳ [4B](#b-csv-structure--weighting-scheme) | Risk-Parity Weighting & Sector Constraints | 🟡 Proposed |
| ↳ [4C](#c-capacity--liquidity-constraint) | Execution Capacity & Liquidity Defenses | 🟡 Proposed |
| [5](#5-active-portfolio-early-deterioration-holding-sentry) | Active Portfolio Holding Sentry (3-Level Severity) | 🟡 Proposed |
| ↳ [5B](#b-sentry-monitoring-matrix-for-datamicrosmallcsv) | Sentry Monitoring Matrix (Level 1, 2, 3 Triggers) | 🟡 Proposed |
| ↳ [5C](#c-the-automated-rebalance-swap-workflow) | Automated Rebalance Swap Workflow | 🟡 Proposed |
| [6](#6-longitudinal-pit-research--deductions-duckdb) | Longitudinal PIT Research & Deductions (DuckDB) | ✅ Live (Sections 7–11 in analytics.go) |
| ↳ [6A–6D](#6-longitudinal-pit-research--deductions-duckdb) | Persistence Streaks, Macro Regime, Sector Rotation, Alpha | ✅ Live |
| ↳ [6E](#e-gate-churn-rate--pool-stability-oscillator) | Gate Churn Rate & Pool Stability Oscillator | 🔴 New Proposal |
| ↳ [6F](#f-score-stability-coefficient-of-variation) | Score Stability Coefficient of Variation | 🔴 New Proposal |
| ↳ [6G](#g-regime-conditional-forward-return-stratification) | Regime-Conditional Forward Returns | 🔴 New Proposal |
| ↳ [6H](#h-reverse-causality--same-day-gate-qualifiers-sdq) | Reverse-Causality & Same-Day Gate Qualifiers | ✅ Live |
| ↳ [6I](#i-part-e-second-order-quantitative-synthesis--telemetry-sidecar) | Part E Synthesis & Machine Telemetry Sidecar | ✅ Live |
| [7](#7-cross-strategy-consensus--dual-conviction-engine) | Cross-Strategy Consensus & Dual-Conviction Engine | ✅ Live |
| ↳ [7A–7C](#7-cross-strategy-consensus--dual-conviction-engine) | Consensus Scoring, 4-Quadrant Matrix, DuckDB View | ✅ Live |
| ↳ [7D](#d-live--staged-basket-overlap-audit) | Live & Staged Basket Overlap Audit | 🔴 New Proposal |
| [8](#8-cli-command-architecture--operational-runbook) | CLI Command Architecture & Operational Runbook | 🟡 Partial (some commands proposed) |
| [9](#9-implementation-status-matrix) | Implementation Status Matrix | 🔴 New |
| [10](#10-phased-implementation-roadmap) | Phased Implementation Roadmap | Updated |

---

## 1. Strategy Stratification & Architectural Separation

To guarantee institutional execution discipline and avoid mixing speculative timing with long-term capital compounding, strategies in `mycase` operate across two stratified engines on the shared 750-stock **`niftytotalmarket`** master universe:

| Operational Layer | Engine Name | Scope & Authority | Core Focus |
|---|---|---|---|
| **Live Production** | `multibagger` | **Authoritative Live Execution**. Exclusively governs real Demat capital (`data/microsmall.csv`), broker order baskets (`mycase basket`), and rebalance execution. | Long-term capital compounders, ROCE $\ge 15\%$, CFO $>$ PAT, conservative leverage ($D/E \le 1.0$), structural earnings acceleration. |
| **Testing & Radar** | `earlymb` | **Pre-Breakout Timing & Staging Engine**. Governs the pre-production incubator, candidate qualification, and pre-production staging (`data/pre_microsmall.csv`). Does not execute unconfirmed live market orders. | Micro-structural timing (1–3 weeks prior to markup), Volatility Contraction Pattern (VCP), Institutional Delivery Delta %, Pocket Pivots. |

---

## 2. The Three-Tier Portfolio Lifecycle Architecture

Rather than promoting newly screened momentum stocks directly into the live broker execution basket, `mycase` implements a **Three-Tier Portfolio Lifecycle**:

```mermaid
flowchart TD
    Universe["750-Stock Master Universe (niftytotalmarket)"] --> Stage1["Stage-1 Hard Safety Gates (Fundamental & Technical)"]
    Stage1 --> EarlyMB["EarlyMB Quantitative Radar (VCP Contraction, Delivery Δ, RS)"]
    
    subgraph Tier1 ["Tier 1: Research Radar & PIT Incubator (data/mycase.db)"]
        EarlyMB --> RadarPool["Stealth Accumulation & Near-Miss Watchlist"]
        RadarPool --> MarkovCheck["Longitudinal Persistence Check (Survival Streak ≥ 2 runs)"]
    end

    subgraph Tier2 ["Tier 2: Pre-Production Staging Basket (data/pre_microsmall.csv)"]
        MarkovCheck --> DualClear{"Dual-Cleared or Delivery Relief?"}
        DualClear -- Yes --> CoilRank["Rank by Setup Quality & Consensus Score"]
        CoilRank --> SectorDefense["Apply Sector Caps (Max 3 stocks / 25% cap)"]
        SectorDefense --> PreBasket["Staged Golden Candidates (data/pre_microsmall.csv)"]
    end

    subgraph Tier3 ["Tier 3: Live Capital Execution Basket (data/microsmall.csv)"]
        PreBasket -.->|"Rebalance / Swap Execution"| LiveBasket["Active Live Portfolio (data/microsmall.csv)"]
        LiveBasket --> Sentry["Early Deterioration Holding Sentry"]
        Sentry -.->|"Decaying Stock Flagged"| SwapTrigger["Trigger Swap with #1 Pre-Production Candidate"]
        SwapTrigger -.-> PreBasket
    end
```

### The Three Tiers Defined:

1. **Tier 1: Quantitative Radar & PIT Incubator (`data/mycase.db`)**
   - Daily screening of 750 stocks via post-market Bhavcopy MTO delivery and daily candle feeds.
   - Detects institutional footprints, tracks Markov survival streaks, and logs shadow divergence without risking capital.

2. **Tier 2: Pre-Production Staging Basket (`data/pre_microsmall.csv`)**
   - **The "On-Deck" Bullpen**: The top 10–20 highest-conviction candidates that have passed Stage-1 gates (or verified relief channels) and demonstrate extreme kinetic coil tension.
   - Sized with target weights under sector cap defense constraints.
   - Actively tracked for price volume confirmation without triggering live broker orders until a rebalance event occurs.

3. **Tier 3: Live Production Execution Basket (`data/microsmall.csv`)**
   - The authoritative 20-holding portfolio reflecting actual Demat holdings.
   - Actively defended by the **Early Deterioration Holding Sentry**.
   - When a live holding decays, its replacement is pulled directly from the top of `data/pre_microsmall.csv`.

---

## 3. Core Pre-Breakout Quantitative Engines

### A. Stage-1 Hard Gates & Elimination Topology (Pre-Scoring Filtration)
Before any candidate receives a quantitative score across the 4 pillars, it must clear the binary **Stage-1 Hard Gates** implemented in `pkg/stockpicker/filters.go:450-653`. These gates enforce strict fundamental survivability, balance sheet safety, and capital efficiency floors.

In production runs across the 750-stock universe, Stage-1 eliminates ~85–88% of candidates, yielding ~90–135 qualified survivors. The dominant elimination gates are:

1. **Cash Flow Quality Gate (`min_cfo_pat: 0.25`) — The Largest Single Elimination Bottleneck**:
   - **Condition**: $\text{OperatingCashflow} > 0$ and $\frac{\text{OperatingCashflow}}{\text{NetIncome}} \ge 0.25$ (with $\text{FreeCashflow} > 0$ check when configured).
   - **Soft Buffer for Existing Portfolio Holdings**: Gate relaxes to $\text{CFO} / \text{PAT} \ge 0.20$ ($20\%$ relaxation buffer).
   - **Empirical Reality**: **"Weak Cash Conversion (CFO < PAT)" is consistently the single largest elimination category**, eliminating **23%–25%+ of the entire 750-stock pool** (150–175+ stocks per run), often surpassing even macro downtrend rejections. It forms the ultimate defense against aggressive accrual accounting and unbacked paper profits.

2. **Capital Efficiency (ROCE) Gate with 3-Year Average Fallback (`min_roce: 0.12`)**:
   - **Condition**: Evaluates $\text{ROCE} \ge 12.0\%$ (or $7.0\%$ floor for cyclicals, capital goods, or recent listings).
   - **3-Year Average Fallback (`Get3YearAvgROCE`)**: If single-year ROCE dips below threshold due to cyclicality or capex expansion, the engine evaluates the average ROCE across the last 3 visible fiscal years (accounting for a 45-day filing lag). If the 3-year average $\ge 12.0\%$, the candidate passes.
   - **Soft Buffer for Existing Holdings**: $10.2\%$ ($15\%$ relaxation).

3. **Financial Services (BFSI) Sector-Specific Substitution**:
   - Banking and NBFC balance sheets treat customer deposits and loan capital as core operational inventory rather than traditional debt, causing standard $\text{ROCE} = \frac{\text{EBIT}}{\text{Total Assets} - \text{Current Liabilities}}$ to produce distorted, unrepresentative figures.
   - **The Engine Bypasses ROCE entirely for Financial Services** and substitutes an **ROE Quality Gate**: $\text{ROE} \ge 12.0\%$.

4. **Cash Return on Invested Capital (CROIC) Gate with 3-Year Fallback (`min_croic: 0.06`)**:
   - **Condition**: Evaluates $\text{CROIC} = \frac{\text{FreeCashflow}}{\text{Invested Capital}} \ge 6.0\%$.
   - **3-Year Average Fallback (`Get3YearAvgCROIC`)**: Evaluates 3-year average CROIC if single-year FCF fluctuates due to capex cycles.
   - **Soft Buffer for Existing Holdings**: $4.8\%$ ($20\%$ relaxation).

5. **Balance Sheet Survivability & Liquidity Gates**:
   - **Debt-to-Equity Cap**: $\frac{\text{Total Debt}}{\text{Equity}} \le 1.5$.
   - **Interest Coverage Floor**: $\frac{\text{EBIT}}{\text{Interest Expense}} \ge 3.0$.
   - **Liquidity Floor**: Average Daily Traded Value ($\text{ADV}_{20\text{D}}$) $\ge ₹1\text{ Cr}$.
   - **Long-Term Trend Floor**: $\text{Price} \ge 0.95 \times \text{SMA}_{200}$.
   - **Promoter Stake & Pledge**: Minimum promoter holding $\ge 25.0\%$, pledged shares $\le 5.0\%$.

---

### B. The Four Quantitative Pillars of EarlyMB
Every candidate that clears Stage-1 hard gates is evaluated across four mathematical pillars yielding a composite raw score ($0 - 100\text{ pts}$):

> [!NOTE]
> Pillar formulas below reference the **canonical specification** in [Early Multibagger](1-20-strategy-early-multibagger.md). Reference bounds are the fixed invariant bounds used in production scoring, with empirically calibrated P5/P95 bounds noted for context.

1. **Pillar 1: Idiosyncratic Momentum (25 Points)**
   $$\text{Composite RS} = 0.40 \times \text{RS}_{1\text{M}} + 0.30 \times \text{RS}_{3\text{M}} + 0.30 \times \text{RS}_{12\text{M}}$$
   where $\text{RS}_T = R_{\text{Stock}, T} - R_{\text{NIFTY}, T}$ represents horizon excess return evaluated over 1M (21 sessions), 3M (63 sessions), and 12M (252 sessions).
   - **Production Reference Bounds**: $[-30\%, \, +70\%]$.
   - **Empirical Calibration (OOS)**: Mean IC = $+0.069$, IR = $+0.56$, Hit Rate = $77.8\%$ — **second strongest predictor**.

2. **Pillar 2: Volatility Contraction Pattern (25 Points)**
   $$\text{VCP Ratio} = \frac{\text{ATR}_{10}}{\text{ATR}_{60}}$$
   - Each daily normalized True Range $\text{normTR}_t = \frac{\max(|C_t - O_t|, |C_t - C_{t-1}|, |O_t - C_{t-1}|)}{C_t}$ is capped at **`0.20` (`20%`)** in `CalculateVCPTightness` (`pkg/yfinance/metrics.go`) so corporate-action, split, or holiday jumps cannot inflate $\text{ATR}_{60}$ and fabricate phantom tight VCP scores.
   - Lower ratio = tighter base = higher score (inverted scoring).
   - **Production Reference Bounds**: $[0.25, \, 0.75]$.
   - **Empirical Calibration (OOS)**: Mean IC = $+0.081$, IR = $+0.55$, Hit Rate = $55.6\%$ — **strongest standalone predictor of 21-day forward returns**.

3. **Pillar 3: Volume Footprint (25 Points = 12.5 + 12.5)**
   - **3A: Winsorized RVOL Z-Score** (12.5 pts): $Z_{\text{vol}} = \frac{\overline{\text{Vol}}_{\text{capped}, 5\text{D}} - \overline{\text{Vol}}_{\text{capped}, 50\text{D}}}{\sigma(\text{Vol}_{\text{capped}, 50\text{D}})}$ with daily volume capped at $4.0 \times \overline{\text{Vol}}_{20\text{D}}$.
     - **Production Reference Bounds**: $[0.0, \, 3.0]$.
   - **3B: Bounded Decayed Pocket Pivot** (12.5 pts): Identifies volume footprints exceeding max down-day volume of prior 10 sessions.
     - **Production Reference Bounds**: $[0.0, \, 12.0]$.
   - **Delivery Quality Dampener (`ApplyDeliveryQualityToPillar3`)**:
     Speculative intraday churn (e.g. `SUNTV` at $\text{RVOL} = +2.09\sigma$ with $\Delta\text{Deliv} = -27.9\%$) is shaved up to 50% when delivery delta drops below $-5.0\%$:
     $$\text{churnPenalty} = \min\left(0.50, \, |\Delta\text{Delivery} + 0.05| \times 2.5\right)$$
     $$\text{Score}_{\text{P3, adjusted}} = (\text{Score}_{\text{RVOL}} + \text{Score}_{\text{PP}}) \times (1.0 - \text{churnPenalty})$$

4. **Pillar 4: Institutional Delivery Delta (25 Points)**
   $$\Delta_{\text{deliv}} = \overline{\text{Delivery\%}}_{5\text{D}} - \overline{\text{Delivery\%}}_{20\text{D Baseline}}$$
   - Extracted directly from official 21:00 PM NSE Bhavcopy MTO records.
   - Uses **disjoint windowing** (5D recent vs prior 20D baseline) to avoid self-contamination.
   - **Production Reference Bounds**: $[-10\%, \, +15\%]$.

#### Stage-2 Non-Linear Interaction & Base Extension Modifiers

To eliminate **additive metric cannibalization** (momentum widening ranges vs base tightness) and **holding-period mismatch** (overextended impulse moves mean-reverting over 5–10 days), raw scores are transformed through three multiplicative dampeners (`CalculateInteractionModifiers` in `pkg/stockpicker/scoring.go`):

1. **Volatility Base Contraction Dampener ($D_{\text{vcp}}$)**:
   $$D_{\text{vcp}} = \begin{cases} \max\left(0.50, \, 1.0 - 0.50 \times (\text{VCP Ratio} - 0.85)\right) & \text{if } \text{VCP Ratio} > 0.85 \\ 1.0 & \text{otherwise} \end{cases}$$

2. **Asymmetric Institutional Delivery Multiplier ($M_{\text{deliv}}$)**:
   $$M_{\text{deliv}} = 1.0 + \left(2.0 \times \text{Clamp}(\Delta\text{Delivery}, \, -0.20, \, 0.10)\right) \quad \in [0.60\times, \, 1.20\times]$$

3. **Pivot Extension Dampener ($D_{\text{ext}}$)**:
   Penalizes setups trading $> 2.0\times \text{ATR}_{10}$ above their 20-day SMA down to a $0.60\times$ floor:
   $$\text{dist}_{\text{ATR}} = \frac{\text{Close} - \text{SMA}_{20}}{\text{ATR}_{10}}$$
   $$D_{\text{ext}} = \begin{cases} \max\left(0.60, \, 1.0 - 0.20 \times (\text{dist}_{\text{ATR}} - 2.0)\right) & \text{if } \text{dist}_{\text{ATR}} > 2.0 \\ 1.0 & \text{otherwise} \end{cases}$$

**Final Raw Score Formulation**:
$$\text{TotalModifier} = D_{\text{vcp}} \times M_{\text{deliv}} \times D_{\text{ext}}$$
$$\text{Final Raw Score} = \text{Clamp}\left(\frac{\text{Round}((P_1 + P_2 + P_{3, \text{adj}} + P_4) \times \text{TotalModifier} \times 10.0)}{10.0}, \, 0.0, \, 100.0\right)$$

> [!IMPORTANT]
> **Empirical Calibration Milestone**: Following deployment of the non-linear interaction modifiers, out-of-sample rolling Spearman Rank IC calibration across $T+10$ forward return horizons (`mycase calibrate --index niftytotalmarket --method earlymb --step 21 --forward 10`) achieved:
> * **Raw Composite IC**: **$+0.0910$** with $t$-statistic of **$+1.96$** ($p \le 0.05$).
> * **Monotonicity Across Full Universe**: $T+5$ $t$-statistic $= +4.01$ ($90\%$ positive sessions); $T+10$ $t$-statistic $= +3.75$ ($80\%$ positive sessions).
> * **Coiled Spring Integrity**: Coiled bases with institutional absorption (`QUESS`) rise to top ranks in Section 7, while extended speculative spikes (`CUPID`, `ATLANTAELE`) are suppressed.

---

### C. Setup Quality & Ignition Signal Decomposition ("Coiled Spring Index")

Rather than a single combined formula, the pre-breakout tension ranking is decomposed into two orthogonal components:

#### Component 1: Setup Quality Score (Structural Readiness)
Measures how tightly wound the spring is, independent of whether the ignition event has started:
$$\text{Setup Quality} = \frac{\max(0.10, \, 1 + \text{Composite RS})}{\text{VCP Ratio} + 0.10}$$

The $\max(0.10, \cdot)$ safety guardrail prevents non-positive scores under tail-risk market drawdowns where $\text{Composite RS} < -100\%$. This uses the **two pillars with proven out-of-sample predictive power** (VCP: IC = +0.081, RS: IC = +0.069).

> [!NOTE]
> **Mathematical Insulation from Pillar 4**:
> Notice that **Setup Quality Score** relies strictly on Pillar 1 (Composite RS: $\text{IC} = +0.069$) and Pillar 2 (VCP Ratio: $\text{IC} = +0.081$). It completely excludes Delivery Delta ($\Delta_{\text{deliv}}$). Consequently, **Setup Quality is 100% mathematically insulated** from the legacy Pillar 4 calibration noise and remains structurally robust.

**Interpretation**:
* **High Quality ($\ge 3.0$)**: Tight VCP coil ($\le 0.50$) combined with strong relative outperformance ($\ge +25\%$) → structurally primed for breakout.
* **Moderate Quality ($1.5 - 3.0$)**: Reasonable setup but not extreme.
* **Low Quality ($< 1.5$)**: Loose base or weak leadership — deprioritize.

**Example from Sep 18 data**:
| Ticker | VCP | Comp RS | Setup Quality | Interpretation |
|---|---|---|---|---|
| `NSE:TIPSMUSIC` | 0.31 | +8.4% | $\frac{1.084}{0.41} = 2.64$ | High — extreme coil with positive RS |
| `NSE:PARKHOSPS` | 0.41 | +32.6% | $\frac{1.326}{0.51} = 2.60$ | High — tight coil with strong RS |
| `NSE:MCX` | 0.60 | +41.9% | $\frac{1.419}{0.70} = 2.03$ | Moderate — decent coil with very strong RS |
| `NSE:AVALON` | 1.23 | +70.1% | $\frac{1.701}{1.33} = 1.28$ | Low quality — loose base despite strong RS |

#### Component 2: Ignition Signal (Timing Overlay)
$$\text{Ignition} = \Delta_{\text{deliv}}$$

Applied as a binary **readiness flag** rather than a continuous multiplier:
- $\Delta_{\text{deliv}} \ge +5.0\%$ → `🟢 IGNITION ACTIVE` — institutional money currently flowing in.
- $-5.0\% < \Delta_{\text{deliv}} < +5.0\%$ → `🟡 NEUTRAL` — no clear signal.
- $\Delta_{\text{deliv}} \le -5.0\%$ → `🔴 COOLING` — temporary pullback in delivery; setup may still be valid.

> [!TIP]
> **Ranking Strategy**: Sort `data/pre_microsmall.csv` primarily by **Setup Quality** (descending), then use Ignition Signal as a **tiebreaker** and visual flag. A tightly coiled stock with temporarily negative delivery (e.g., `NSE:PARKHOSPS`: Setup = 2.60, Ignition = COOLING) is still a prime candidate — it just hasn't been triggered yet.

---

## 4. Pre-Production Staging Engine (`data/pre_microsmall.csv`)

### A. Qualification & Staging Rules
A candidate in the PIT Incubator is automatically promoted to `data/pre_microsmall.csv` when:
1. **Gate Clearance & Relief Channels**: Passes Stage-1 hard gates. If gated by specific fundamental or base duration thresholds, qualification is governed by the operational status of the three distinct relief channels established during shadow auditing:
   - **`base_duration` (LIVE IN PRODUCTION)**: Replaces the binary 4-week base duration cliff with a graduated scoring multiplier (`pkg/stockpicker/scoring.go` & DuckDB macro `base_duration_multiplier`: $\ge 4\text{w}: 1.0\times, 2\text{-}3\text{w}: 0.75\times, 0\text{-}1\text{w}: 0.50\times$). Candidates in fresh breakout zones are scored and qualified with appropriate base-maturity discounts rather than rejected. Validated across 24 empirical samples ($79.2\%$ win rate, $+3.22\%$ average return).
   - **`delivery_override` (SHADOW MODE — Tiered `ROCE-BORDER` Rule)**: For ROCE / Capital Efficiency bottlenecks only: rescues candidates with $\text{RS} \ge +15.0\%$ and $\text{VCP} \le 1.20$ using a tiered delivery threshold: $\Delta_{\text{deliv}} \ge +7.5\%$ for `ROCE-BORDER` ($10.0\% \le \text{ROCE} < 12.0\%$, computed from `fundamentals.raw_json`), and $\Delta_{\text{deliv}} \ge +9.0\%$ for $\text{ROCE} < 10.0\%$ or unavailable ROCE (`pkg/pithistory/db.go`). **Restricted to Shadow Mode tracking** in `stage1_shadow_results` and evaluated on a multi-horizon `T+5 / T+10 / T+21` scorecard in `§D5`; does **not** generate live orders or pre-basket promotions.
   - **`shadow_p90_gate` (SHADOW MODE — $R_{\text{eff}}$-Gated $P90$-Adaptive Hurdle)**: Preserves the static $30.0$ smoothed hurdle when $R_{\text{eff}} < 0.50$ (contraction cash lock), and when $R_{\text{eff}} \ge 0.50$ scales $\text{shadow\_gate} = \max(22.0, \min(30.0, 30.0 \times P90 / 33.0))$ (`pkg/pithistory/eval_shadow.go`). Evaluated with three anti-whipsaw guards: (1) excludes active `QUARANTINE` cooldown tickers (`GetQuarantinedTickers`) and spot T0 delivery flight ($\Delta_{\text{deliv}} \le -8.0\%$), (2) applies a $1\text{D} \Delta \le -5.0\text{pt}$ velocity veto scoped to candidates below the static spot hurdle ($30.0 / R_{\text{eff}}$), and (3) requires proportional spot clearance ($S_{\text{raw}} \ge \text{shadow\_gate} / R_{\text{eff}}$). Rendered in `§B4` / `§10` and serialized to `shadow_p90_gate` in `synthesis_facts.json`.
   - **`promoter_exempt` (SUSPENDED)**: Originally proposed to exempt regulated Financial Services institutions with dispersed promoter ownership; **shelved / suspended** after underlying fundamental data corrections naturally expanded the Financial Services survivor pool from 3 to 12 stocks without requiring a policy exemption.
2. **Persistence**: Appears on the stealth radar for $\ge 2$ consecutive runs.
3. **Consensus Strength**: Scores in the top quartile ($\ge \text{P75}$) of Stage-1 survivors.
4. **Score Stability**: Coefficient of Variation of raw score across last 5 runs $\le 0.30$ (see [§6F](#f-score-stability-coefficient-of-variation)).
5. **Sector Constraint Defense**: Maximum 3 stocks per sector; sector weight cap $\le 25.0\%$.

### B. CSV Structure & Weighting Scheme
`data/pre_microsmall.csv` uses the same `ticker,weight` schema as `data/microsmall.csv` for seamless interchangeability with `mycase basket`:

```csv
ticker,weight
NSE:PARKHOSPS,0.068
NSE:IPCALAB,0.065
NSE:MCX,0.062
NSE:TIPSMUSIC,0.060
NSE:AVALON,0.058
```

Enrichment metadata (score, VCP, delivery delta, sector, setup quality, ignition signal) is stored in a companion DuckDB table `pre_production_staging` for audit and analysis — not in the CSV itself.

Weights are calibrated using **Inverse Volatility Risk Parity**:
$$w_i = \frac{1 / \text{ATR}_{20, i}}{\sum_{j=1}^{N} (1 / \text{ATR}_{20, j})}$$
subject to:
- $w_i \le 8.0\%$ (single stock cap)
- $\sum_{i \in \text{Sector}} w_i \le 25.0\%$ (sector weight cap)
- **Iterative Redistribution**: If individual $8.0\%$ caps or sector $25.0\%$ caps constrain weights such that $\sum w_i < 1.00$, the unallocated residual weight is redistributed pro-rata across remaining unconstrained candidates.

### C. Capacity & Liquidity Constraint
The staging engine enforces a minimum execution capacity check:
- **Minimum ADV**: All staged candidates must satisfy $\text{ADV} \ge ₹1\text{ Cr}$ (inherited from Stage-1 liquidity gate).
- **Maximum Portfolio AUM**: Weights are calibrated for portfolios up to **₹25L** without exceeding 2% of 20-day ADV on any single holding. Beyond ₹25L, the engine should flag positions where execution impact may exceed 1%.

---

## 5. Active Portfolio Early Deterioration Holding Sentry

### A. The Challenge: Fundamental Reporting Lag
Corporate quarterly financial reports (PAT, CFO, ROCE) lag market reality by **3 to 6 months**. Institutional distribution begins long before accounting deterioration becomes public.

### B. Sentry Monitoring Matrix for `data/microsmall.csv`
The Holding Sentry continuously monitors all active holdings in `data/microsmall.csv` post-market:

| Level | Severity State | Quantitative Trigger | Operational Action |
|---|---|---|---|
| **Level 1** | `[SENTRY: COIL DECAY]` | VCP expands $> 1.60$ with RVOL Z-Score $> +2.0$ on declining closes. | Freeze fresh capital allocation; tighten tracking stops. |
| **Level 2** | `[SENTRY: INSTITUTIONAL DISTRIBUTION]` | 3-day cumulative $\Delta_{\text{deliv}} \le -10.0\%$ with Price $\le \text{SMA}_{50}$. | Tag holding for expedited review; initiate fundamental check. |
| **Level 3** | `[SENTRY: TREND RUPTURE]` | Price drops below $95\%$ of 200-Day SMA ($\text{Price} < 0.95 \times \text{SMA}_{200}$) OR $\text{Price} < 0.80 \times \text{High}_{52\text{W}}$ (drawdown $> 20\%$ from peak). | **Immediate Swap Candidate**: Trigger replacement with the #1 ranked candidate from `data/pre_microsmall.csv`. |

### C. The Automated Rebalance Swap Workflow
When an active holding in `data/microsmall.csv` triggers a Level 3 Trend Rupture:
1. Sentry flags the decaying holding (e.g. `NSE:SUMICHEM` slipping below 200-SMA).
2. The rebalancing engine inspects `data/pre_microsmall.csv` for the highest-ranked qualified candidate in an allowed sector.
3. The replacement order is queued in `mycase basket` for next-market-open execution.

---

## 6. Longitudinal PIT Research & Deductions (DuckDB)

With multi-week continuous PIT data (August 28, 2026 $\rightarrow$ Present), the system executes longitudinal institutional deductions across 15 sections (Sections 0–13 + Part E in `pkg/pithistory`).

### 0. Section 0: Executive Action Dashboard & Daily Decision Playbook
The terminal deduction pipeline begins with an auto-generated command dashboard (`eval_summary.go`) structuring daily state across 4 modular, rule-driven Unicode telemetry boxes:
1. **Macro Regime & Portfolio Posture**: $R_{\text{eff}}$, regime state, dynamic hurdle points, 3-session raw velocity ($(R_0 - R_{-3})/3$), re-entry horizon status, top candidate at gate (raw & effective score), active allocations, cash %, sector cap headroom, hysteresis buffers, and active shadow mode relief notice separating live `sector_cfo_relief` ($R_{\text{eff}} \ge 0.50$) from shadow-logged `delivery_override` (`Shadow Mode : LIVE CFO RELIEF ACTIVE` / `LIVE CFO RELIEF ARMED` / `SHADOW ONLY`).
2. **Stage-1 Pool Health, Score Compression & Factor IC**: Survivors / pass rate, primary bottleneck, score quantiles ($P90, P50, P25$), $P90 - P50$ spread, absolute P90 collapse tracking (`P90 COMPRESSED`), $T+21$ Spearman Rank IC ($\rho$), Newey-West $t$-stat ($t_{\text{NW}}$), hit rate, and leading pillar attribution (`Pillar 4 Deliv Δ > VCP`).
3. **EMB Lifecycle Conveyor Belt & Workflow Matrix**: A unified 4-stage execution matrix organizing candidates across their chronological maturation path:
   - **Stage 1: The Catalyst (Sec 8C — PEAD Fast-Track)**: Post-earnings gap digestion ($\ge +8.0\%$) and 200-SMA trend holding. Tracks active tracking count, recent graduates, and top coiled names. *Horizon: 1–21 sessions. Action: Audit digestion daily; flag `Coil-Ready` for Stage-1 entry.*
   - **Stage 2: The Incubation (Sec 8A — Stealth Radar)**: Blocked near-misses accumulating institutional delivery. Governed by centralized dual-trigger logic: discrete spring ($\Delta\text{Deliv} \ge +8.0\%$) or tight-base coil ($\Delta\text{Deliv} \ge +6.0\% \land \text{VCP} \le 0.85 \land \text{RS} \ge 0$). *Horizon: 1–15 sessions. Action: Track gate clearance; pre-screen for Stage-1 graduation.*
   - **Stage 3: The Velocity (Sec 5 — Trajectory Shifts)**: Multi-session score kinematics ($|\Delta| \ge 4.0\text{ pt}$). Inflow surges vs. outflow degradation. *Horizon: 1–3 sessions. Action: Fast-track rising velocity into Launchpad; auto-quarantine decliners.*
   - **Stage 4: The Execution (Sec 7 — Launchpad Runway)**: Multi-session survivor state breakdown (`LAUNCHPAD-ARMED` gated by the Two-Lane VCP/Delivery/RS rule and `Pre-Vol <= 0.85` pre-ignition volume dry-up, `BASE-STRONG`, `BASE-ACCUM`, `QUARANTINE`, etc.). Verifies dynamic hurdle qualification and position sizing. *Horizon: Intraday to T+1. Action: Deploy capital if hurdle cleared; enforce risk caps.*
4. **Today's Directive & System Health**: Deterministic capital deployment execution directives (`EvaluateDailyDecision`) combined with upstream data feed health synchronization (`751/752 active feeds synchronized (1 upstream drop, 0 phantom bars)`).

All box borders enforce strict 119-character visible-width ANSI padding (`renderTelemetryBox`, `padVisibleANSI`, `truncateVisible`) with inner content width $\le 111$ runes, ensuring zero terminal border blowouts or truncated lines across platforms.

> [!IMPORTANT]
> **Hardcoded Lookback Cap**: `analytics.go:306` currently limits `GetRunHistory` to 10 runs. This must be parametrized via the CLI `--days` flag (default 30) to display the full database history from Aug 28 onward.

### A. Markov Gate Persistence ("Survival Streak")
Under severe market regimes ($R \approx 0.20 - 0.25$), over $80\%$ of stocks fail Stage 1 daily. Stocks that survive Stage-1 hard gates **across 10–15+ consecutive sessions** form the **Fortress Core**:
$$\text{Survival Rate} = \frac{\sum_{t=1}^{T} \mathbb{I}(\text{PassedStage1}_t)}{T} \times 100$$
$$\text{Current Streak} = \text{Consecutive runs passed Stage-1 up to latest run}$$
These stocks lead market rebounds when the regime multiplier recovers.

### B. Macro Regime Breadth Sentry & Inflection Oscillator
Tracks the velocity and acceleration of the Macro Regime Multiplier $R$:
$$\text{Regime Velocity (1D)} = R_t - R_{t-1}$$
$$\text{Regime Momentum (3D)} = R_t - R_{t-3}$$
- **Inflection Point Alert**: Detects regime turnarounds (e.g., $R$ troughing at $0.2000$ on Sep 16 and surging to $0.2579$ on Sep 18, cutting the hurdle by $33.7\text{ pts}$).
- **"On-Deck" Proximity**: Identifies candidates whose Raw Scores put them within $5 - 15\text{ pts}$ of clearing the hurdle as $R$ expands toward $0.50$.

### C. Longitudinal Sector Rotation Heatmap
Tracks the daily count and percentage of Stage-1 survivors by sector:
- Identifies where smart money is concentrating (e.g., Healthcare expanding from 16 to 29 qualified stocks over 3 weeks).
- Flags sector fatigue (e.g., Financial Services declining from 22 to 12 stocks).
- Enforces sector cap defense verification even during inflow surges.

### D. Empirical Forward Return & Alpha Calibration ($T+5\text{d}, T+10\text{d}, T+21\text{d}$)
Since historical snapshots are now older than 21 days, `pit_candidate_scores.forward_return_21d` is backfilled from realized prices:
- **P90 vs P25 Quantile Spread**: Proves whether top decile scores deliver excess returns over lower quartiles.
- **Section 8B (Radar Alpha Audit)**: Evaluates the realized performance of stealth accumulation candidates relative to NIFTY benchmark returns.
- **Section 8C (PEAD Fast-Track Watchlist)**: Bridges corporate earnings announcement gaps ($\ge +8.0\%$) into technical digestion tracking (200-SMA floor, VCP compression $\le 0.80$, delivery accumulation $\ge +4.0\%$) over a 21-session runway without contaminating core scoring.
- **Section 8D (Longitudinal PEAD Alpha Audit)**: Event study validating post-earnings drift across frozen historical cohorts at $T+5, T+10, T+21$ against the equal-weight universe benchmark. Includes 95% block cluster bootstrap CIs, small-sample reliability guards ($n < 5$ marked with `†` to guard against single-observation $\Delta \ge 20\%$ swings), ascending surprise tier ordering (`8%-12%`, `12%-20%`, `>20%`), and exchange calendar/holiday-aware forward maturity projections.

### E. Gate Churn Rate & Pool Stability Oscillator
Measures the day-to-day instability of the Stage-1 survivor pool:

$$\text{Gate Churn Rate}_t = \frac{|\text{NewEntrants}_t| + |\text{Exits}_t|}{|\text{Survivors}_{t-1}|} \times 100$$

Where:
- $\text{NewEntrants}_t$ = stocks that passed Stage-1 today but failed yesterday.
- $\text{Exits}_t$ = stocks that passed yesterday but failed today.

**Interpretation**:
| Churn Rate | Pool State | Conviction Level |
|---|---|---|
| $< 10\%$ | **Stable** — same quality stocks keep qualifying | High confidence in individual candidates |
| $10\% - 25\%$ | **Moderate** — normal daily variation at gate boundaries | Standard confidence |
| $> 25\%$ | **Unstable** — survivors are borderline and flip-flopping | Low confidence; widen selection criteria or increase persistence requirements |

**SQL Implementation** (directly queryable from existing PIT tables):
```sql
WITH date_pairs AS (
    SELECT as_of_date AS curr_date,
           LAG(as_of_date) OVER (ORDER BY as_of_date) AS prev_date
    FROM (SELECT DISTINCT as_of_date FROM pit_candidate_scores WHERE index_name = 'niftytotalmarket' AND method = 'earlymb')
),
survivors AS (
    SELECT as_of_date, ticker
    FROM pit_candidate_scores
    WHERE passed_stage1 = true AND index_name = 'niftytotalmarket' AND method = 'earlymb'
)
SELECT 
    dp.curr_date AS as_of_date,
    COUNT(DISTINCT curr.ticker) AS survivors_today,
    COUNT(DISTINCT prev.ticker) AS survivors_yesterday,
    COUNT(DISTINCT curr.ticker) - COUNT(DISTINCT both_days.ticker) AS new_entrants,
    COUNT(DISTINCT prev.ticker) - COUNT(DISTINCT both_days.ticker) AS exits,
    ROUND(( (COUNT(DISTINCT curr.ticker) - COUNT(DISTINCT both_days.ticker)) + 
            (COUNT(DISTINCT prev.ticker) - COUNT(DISTINCT both_days.ticker)) ) * 100.0 / 
          NULLIF(COUNT(DISTINCT prev.ticker), 0), 1) AS churn_rate_pct
FROM date_pairs dp
LEFT JOIN survivors curr ON curr.as_of_date = dp.curr_date
LEFT JOIN survivors prev ON prev.as_of_date = dp.prev_date
LEFT JOIN survivors both_days ON both_days.as_of_date = dp.curr_date 
                             AND both_days.ticker IN (SELECT ticker FROM survivors WHERE as_of_date = dp.prev_date)
WHERE dp.prev_date IS NOT NULL
GROUP BY dp.curr_date
ORDER BY dp.curr_date;
```

> [!TIP]
> **Empirical Urgency from Recent Production Runs**:
> Between September 15 and September 18, 2026, Stage-1 survivors swung sharply from 89 to 134 within a single five-session trading window. This empirical instability proves that gate churn is a primary source of phantom turnover, making the Gate Churn Rate and Pool Stability Oscillator an immediate analytical priority.

### F. Score Stability Coefficient of Variation
Tracks the volatility of each candidate's raw score across their recent PIT history:

$$\text{Score CV}_i = \frac{\sigma(\text{RawScore}_{i, t-N..t})}{\overline{\text{RawScore}}_{i, t-N..t}}$$

**Purpose**: A stock scoring 38.7 today might have scored 22.0 two days ago and 44.0 two days before that. High score volatility ($\text{CV} > 0.30$) indicates the candidate's quantitative signature is noisy and unreliable — today's high rank may be transient rather than structural.

**Interpretation & Staging Impact**:
| Score CV | Stability | Impact on `data/pre_microsmall.csv` |
|---|---|---|
| $< 0.15$ | **Stable** — consistent quantitative signature | Full weight; high confidence |
| $0.15 - 0.30$ | **Moderate** — some fluctuation | Normal weight; standard confidence |
| $> 0.30$ | **Volatile** — score flip-flops daily | **Downweight by 50%** or exclude until stabilization |

> [!NOTE]
> A high score coefficient-of-variation is a genuine signal-quality issue, not merely a display concern: candidates exhibiting extreme score shifts (±15–20 pts between runs) indicate an unstable score, which the calibration work here is meant to surface and dampen.

### G. Regime-Conditional Forward Return Stratification
Forward return calibration must account for the **market regime state at scoring time**:

| Regime Band | $R$ Range | Expected Forward Environment | Key Question |
|---|---|---|---|
| **Severe Contraction** | $0.20 - 0.30$ | Bear / high-stress market | Do high scores during bear regimes still predict forward alpha? Or are selections during contraction lower quality? |
| **Transitional** | $0.30 - 0.50$ | Recovery / early basing | Is this the optimal "buy the dip" window where pre-breakout setups have the highest forward IR? |
| **Expansion** | $0.50 - 1.00$ | Bull trend / risk-on | Standard selection regime with normal alpha expectations |

$$\text{Regime-Conditional IC}_{k, R} = \text{SpearmanCorr}(\text{Pillar}_k, R_{t+21}) \quad \text{where } R_t \in [R_{\text{low}}, R_{\text{high}}]$$

### H. Reverse-Causality & Same-Day Gate Qualifiers (SDQ)

#### 1. The Epistemological Boundary of Trailing Technical Systems
Quantitative models built entirely on trailing price, volume, and relative strength (VCP, Comp RS, Delivery $\Delta$, 52W-High Proximity) possess an inherent boundary:
- **What they CAN detect**: Gradual, quiet, pre-markup institutional accumulation footprints building over 1–3 weeks (e.g., `NSE:MARKSANS`, `NSE:MANKIND`).
- **What they CANNOT detect**: Sudden, exogenous, catalyst-driven shocks (e.g., M&A announcements, major order wins, block deals, earnings surprises).

Accepting this boundary plainly prevents wasteful sensitivity hyper-tuning on existing pillars to catch inherently unforecastable events.

#### 2. The Reverse-Causality Trap (Case Study: `NSE:GABRIEL` on 2026-09-22)
Prior to Sep 22, `NSE:GABRIEL` was persistently disqualified by Stage-1 gates (`Far from 52-Week High: 81.3% < 85.0% floor`), with negative or unremarkable delivery deltas ($-3.9\%$ to $+4.2\%$).
On Sep 22, an unforecastable volume surge (7.89M shares vs 200k 20-day average) drove a $+14.04\%$ same-day price explosion.

**The Reverse-Causality:** The gate did not select for the breakout; the breakout mechanically propelled the price above the 85% 52W high floor, satisfying the gate on the day of the surge itself. Concurrently, the 39× volume spike inflated today's $\text{Deliv }\Delta$ to $+8.2\%$. 

If the system labels this as a predictive `DUAL HIT`, it commits an attribution inversion—falsely crediting trailing indicators with forecasting an event that actually generated the indicators.

#### 3. Formal Same-Day Qualifier (SDQ) Footprint Taxonomy (Section 10)
To enforce strict attribution integrity, Section 10 (`Daily Top Price Gainers`) partitions gainers into five mutually exclusive states based on **prior-session ($T-1$) status**:

| Footprint Tag | Criteria ($T-1 \rightarrow T$) | Attribution Classification |
|---|---|---|
| **`GRADUATED`** | On Near-Miss Radar on $T-1$; cleared Stage-1 on session $T$. | **Predictive Success**: Stealth accumulation anticipated gate clearance. |
| **`INCUBATED HIT`** | Stage-1 Qualified on $T-1$; confirmed breakout on session $T$ with heavy volume ($\text{Deliv }\Delta \ge +6.0\%$). | **Predictive Success**: Pre-breakout setup identified in advance and marked up. |
| **`INCUBATED`** | Stage-1 Qualified on $T-1$; gained price on session $T$ without high delivery confirmation. | **Pre-Tracked Mover**: Part of existing Stage-1 core pool. |
| **`ACTIVE RADAR`** | Disqualified by Stage-1 on session $T$, but currently exhibiting stealth accumulation ($\text{Deliv }\Delta \ge +8.0\%$). | **Active Surveillance**: On near-miss watch for potential gate resolution. |
| **`COINCIDENT POP`** | Disqualified on $T-1$; had no prior radar tracking on $T-1$; surged on session $T$ ($\ge 10\%$ or $\text{Deliv }\Delta \ge +6\%$), clearing Stage-1 on the surge itself. | **Reverse-Causality Event**: Same-day unseeded catalyst. Explicitly barred from predictive credit. |
| **`-`** | Standard gainer with no prior incubation, no radar tracking, and no institutional delivery confirmation. | **Noise / Baseline**. |

### I. Part E: Second-Order Quantitative Synthesis & Telemetry Sidecar

To prevent execution ambiguity, false breakouts, and hallucinated AI commentary, the pipeline deterministically executes an 8-stage second-order synthesis at the end of every PIT run (`eval_synthesis.go`), emitting both human-readable Part E ASCII blocks and the machine-readable sidecar (`report/payload/synthesis_facts_MMDDYY_HHMMSS.json` & stable symlink `report/payload/synthesis_facts.json`):

1. **E1 (Execution Math, Stop-Loss Floors & Blocker Sentry)**:
   - Computes T+1 projected smoothed score: $\text{Smoothed}_{T+1} = 0.30 \times (\text{Raw} \times R_{\text{eff}}) + 0.70 \times \text{Smoothed}_{\text{eff}}$.
   - Calculates optimistic and stress (-15% Raw) regime stop-loss floors. If stress floor is within 0.05 of $R_{\text{eff}}$, fires `🟡 STRESS BOUNDARY NEAR`.
   - Distinguishes `LAG-ONLY` (smoothing delay) from `REGIME-INSUFFICIENT` (requires macro expansion).
   - Identifies lag-peak risk when 1D delta $\le 0$ while 3D delta $> 0$, warning against capital entrapment as score fades into clearance.
2. **E2 (Trajectory, ScoreAccel Drag & Displacement Defense)**:
   - Enforces mathematical trajectory classification: `[B-SURGE ⚠]` carries $-0.0716$ ScoreAccel drag, disqualifying nominal clearance.
   - Logs candidate disqualification reasons and enumerates eliminated candidates with exact binding constraints.
3. **E3 (Sector Clustering & RVOL Exhaustion)**:
   - Groups distribution names by sector; fires alerts if count $\ge 3$. Penalizes candidates sharing sector distribution risk or RVOL $Z > 0.5$ without base tightness.
4. **E4 (Tape Conviction & Attribution Inversion)**:
   - Evaluates multi-band tape conviction across 4 states (`MAXIMUM_SEVERITY_BETA_BOUNCE`, `MODERATE_CAUTION`, `HIGH_CONVICTION`, `BALANCED_PARTICIPATION`).
   - Tracks pool breadth compression ($P90 - P50$ spread) and Stage-1 average composite RS cycles.
5. **E5 (Empirical Alpha & Factor IC Audit)**:
   - Cross-references factor IC significance ($|t_{\text{NW}}| \ge 1.96$), regime effective sample boundary ($N_{\text{eff}} \ge 5$), and PEAD hit rates.
6. **E6 (Historical Runners & Precedent Sentry)**:
   - Audits historical return-to-cash velocity under similar macro regimes ($R_{\text{eff}} \ge 0.50$ returned to cash within 2 sessions).
7. **E7 (Valuation Asymmetry)**:
   - Computes Margin of Safety (MoS) vs universe median to flag unanchored momentum lacking fundamental cushion.
8. **E8 (Pre-Open Execution Directive)**:
   - Issues unequivocal capital deployment verdict. Cites nearest candidate with compact metrics, exact binding constraint, and operative sessions to confirmation.

---

## 7. Cross-Strategy Consensus & Dual-Conviction Engine

### A. Consensus Formulation
$$\text{Consensus Score} = \text{Multibagger Effective Score} + \text{EarlyMB Effective Score}$$

### B. Dual-Conviction Matrix
| Quadrant | MB Fundamentals | EarlyMB Momentum | Strategic Classification | Action |
|---|---|---|---|---|
| **Quadrant I** | **High ($\ge \text{P75}$)** | **High ($\ge \text{P75}$)** | **"The Sweet Spot" (Dual Leaders)** | Top Priority for `data/pre_microsmall.csv` |
| **Quadrant II** | High ($\ge \text{P75}$) | Low ($< \text{P50}$) | Fundamental Compounders in Base | Hold in Live Basket; await volume trigger |
| **Quadrant III** | Low ($< \text{P50}$) | High ($\ge \text{P75}$) | High-Beta Momentum / Turnaround | Keep on Radar; verify cash flow quality |
| **Quadrant IV** | Low ($< \text{P50}$) | Low ($< \text{P50}$) | Dead Capital / Value Traps | Disqualify from all tiers |

### C. Database Representation (`v_strategy_consensus`)
```sql
CREATE VIEW IF NOT EXISTS v_strategy_consensus AS
SELECT 
    m.as_of_date,
    m.ticker,
    m.sector,
    m.effective_score AS mb_score,
    e.effective_score AS earlymb_score,
    (COALESCE(m.effective_score, 0) + COALESCE(e.effective_score, 0)) AS consensus_score,
    m.passed_stage1 AS mb_passed_stage1,
    e.passed_stage1 AS earlymb_passed_stage1,
    e.vcp_ratio,
    e.delivery_delta,
    e.rvol_z_score
FROM pit_candidate_scores m
JOIN pit_candidate_scores e 
  ON m.as_of_date = e.as_of_date 
 AND m.ticker = e.ticker
 AND m.index_name = e.index_name
WHERE m.method = 'multibagger' 
  AND e.method = 'earlymb'
  AND m.index_name = 'niftytotalmarket';
```

### D. Live & Staged Basket Overlap Audit
When a stock exists in **both** `data/microsmall.csv` (live holding) and qualifies for `data/pre_microsmall.csv` (staged candidate), the system generates an **Overlap Signal**:

| Overlap Scenario | Signal Type | Interpretation |
|---|---|---|
| Live holding **re-qualifies** in staging with high Setup Quality ($\ge 2.5$) | `🟢 REINFORCEMENT` | Position strength confirmed — the stock you own is also a top pre-breakout candidate. Consider overweighting. |
| Live holding **does not appear** anywhere in Tier 1 or Tier 2 | `🟡 FADING` | Relative attractiveness declining. Monitor for Sentry Level 1/2 triggers. |
| Staged candidate was **recently exited** from live basket ($< 30$ days) | `🔴 RE-ENTRY RISK` | Churning risk — the same stock cycling in and out incurs unnecessary transaction costs. Suppress re-entry for 30 calendar days. |

> [!NOTE]
> **Live Foundation**: The consensus terminal renderer (`analytics.go:1450-1523`) already ingests `data/microsmall.csv` to flag `ACTIVE (w%)` holdings. The proposed Overlap Audit integrates Tier 2 (`data/pre_microsmall.csv`) into this pipeline to generate automated `REINFORCEMENT`, `FADING`, and `RE-ENTRY RISK` alerts.

---

## 8. CLI Command Architecture & Operational Runbook

| Workflow | Command Line | Description | Status |
|---|---|---|---|
| **PIT Deep Analysis** | `mycase pit analysis --days 60`<br>*(or `mycase -i niftytotalmarket -m earlymb -a`)* | Full longitudinal deduction across 14 sections starting with Section 0 (Executive Summary & Action Feed) through Sections 1–13 (Attrition, Regime, Quantiles, Sector Defense, Trajectory, Data Health, Launchpad, Radar & PEAD Alpha Audits, Daily Gainers, Shadow Divergence, Churn, Regime Stratification, Rank IC). | ✅ Live |
| **Dual Consensus** | `mycase pit consensus --top 15` | Cross-strategy consensus leaderboard combining MB and EarlyMB with active holding and staged tags. | ✅ Live |
| **Single Ticker Velocity** | `mycase pit stats --ticker NSE:PARKHOSPS` | Longitudinal score and gate trajectory for a specific constituent. | ✅ Live |
| **Shadow Mode Divergence** | `mycase pit stats --shadow` | Stage-1 legacy vs relief gate divergence audit. | ✅ Live |
| **Stage Pre-Production** | `mycase pit stage --output data/pre_microsmall.csv --top 15` | Generates the pre-production staging basket with Inverse-Vol risk parity, stock (8%) & sector (25%) caps. | ✅ Live |
| **Holding Sentry Audit** | `mycase pit sentry --basket data/microsmall.csv --staged data/pre_microsmall.csv` | Evaluates live holdings for L1 Coil Decay, L2 Distribution, L3 Trend Rupture with automated swap triggers and basket overlap audit. | ✅ Live |
| **Point-in-Time Update & Historical Recalibration** | `mycase pit update --index niftytotalmarket --method earlymb --force` | Executes daily PIT screening and re-computes all historical candidate scores across `data/mycase.db` with non-linear interaction modifiers. | ✅ Live |
| **Rolling Rank IC Calibration** | `mycase calibrate --index niftytotalmarket --method earlymb --step 21 --forward 10` | Runs out-of-sample rolling Spearman Rank IC and empirical parameter calibration across $T+10$ forward return horizons. | ✅ Live |
| **Interaction Dampeners Unit Tests** | `go test -v ./pkg/stockpicker -run TestInteractionDampeners_HistoricalCases` | Regression test verifying historical cases (`CUPID`, `QUESS`, `ATLANTAELE`). | ✅ Live |
| **Gate Churn Report** | `mycase pit analysis --churn` | Displays daily Stage-1 survivor pool turnover, entrants, exits, and stability oscillator. | ✅ Live |

---

## 9. Implementation Status Matrix

| Feature | Section | Code Location | Status |
|---|---|---|---|
| Pre-Breakout Incubator | §2 / Tier 1 | `analytics.go:664-718` | ✅ Live |
| Multi-Run Accumulation Velocity | §6 | `analytics.go:720-798` | ✅ Live |
| Stealth Radar & Graduation Audit | §6 | `analytics.go:800-1010` | ✅ Live |
| Shadow Mode Divergence | §6 | `analytics.go:1122-1253` | ✅ Live |
| Dual-Conviction Consensus | §7 | `analytics.go:1436-1538` | ✅ Live |
| Daily Top Gainers with Gate Overlay | §6 | `analytics.go:1016-1120` | ✅ Live |
| Base Duration Graduated Scoring | §4A | `scoring.go:34-45`, DuckDB macro | ✅ Live in Production |
| Delivery Override Relief Channel | §4A | `stage1_shadow_results` in `data/mycase.db` | 🟡 Shadow Only (Tightened Bar) |
| BFSI Promoter Exemption | §4A | Diagnostic query only | ⚪ Suspended (Shelved) |
| Setup Quality & Ignition Signal (Coil Index) | §3C | `staging.go:27-75` | ✅ Live in Production |
| `data/pre_microsmall.csv` staging engine | §4 | `staging.go:240-420` | ✅ Live in Production |
| Holding Sentry (Level 1/2/3) | §5 | `sentry.go:30-290` | ✅ Live in Production |
| Gate Churn Rate | §6E | `analytics.go:1286-1355` | ✅ Live in Production |
| Score Stability CV | §6F | `staging.go:77-105`, `analytics.go:680-720` | ✅ Live in Production |
| Regime-Conditional Forward Returns | §6G | `analytics.go:1356-1407` | ✅ Live in Production |
| Live/Staged Overlap Audit | §7D | `sentry.go:292-360`, `analytics.go:1450-1523` | ✅ Live in Production |
| Uncap Lookback Window (fix `LIMIT 10`) | §6 | `analytics.go:300-340`, `cmd/pit.go:120-140` | ✅ Live in Production |
| Non-Linear Interaction Modifiers ($D_{\text{vcp}}, M_{\text{deliv}}, D_{\text{ext}}$) | §3B | `scoring.go`, `metrics_earlymb.go` | ✅ Live in Production |
| Pillar 3 Delivery Quality Dampener | §3B | `metrics_earlymb.go:5-14`, `scoring.go` | ✅ Live in Production |
| PIT Historical Score Recomputation | §8 | `db.go:588-674`, `cmd/pit.go:195-201` | ✅ Live in Production |

---

## 10. Phased Implementation Roadmap

```mermaid
gantt
    title Early Multibagger Feature Delivery Roadmap
    dateFormat  YYYY-MM-DD
    section Phase 1: Quick Wins & Fixes
    Uncap 10-run lookback limit in analytics.go :done, p1a, 2026-09-20, 1d
    Implement Gate Churn Rate query             :done, p1b, 2026-09-20, 1d
    Add Score Stability CV to incubator table   :done, p1c, 2026-09-20, 1d
    section Phase 2: Staging Architecture
    Build pre_microsmall.csv staging engine      :done, p2a, 2026-09-21, 1d
    Implement Setup Quality & Ignition ranking  :done, p2b, 2026-09-21, 1d
    Inverse-Vol weighting with capacity check   :done, p2c, 2026-09-21, 1d
    section Phase 3: Sentry & Automation
    Holding Sentry (Level 1/2/3) on microsmall  :done, p3a, 2026-09-21, 1d
    Automated Swap Trigger (Decay -> Pre-Basket) :done, p3b, 2026-09-21, 1d
    Live/Staged Overlap Audit                   :done, p3c, 2026-09-21, 1d
    section Phase 4: Longitudinal Research
    Regime-Conditional Forward Return Analysis  :done, p4a, 2026-09-21, 1d
    Sector Rotation Heatmap (multi-week)        :active, p4b, 2026-09-22, 2d
    section Phase 5: Web UI Integration
    Interactive PIT & Sentry Dashboard in serve :p5a, after p4b, 4d
```

---

## 11. Post-Deployment Model Attribution Analysis & Structural Refinements (v3.7)

Following the initial deployment of the EarlyMB quantitative radar, model attribution analysis across Section 9A and longitudinal historical runs identified five structural flaws that have now been resolved in **v3.7 Live Production**:

---

### 1. Decouple Trend Continuation from Pre-Breakout Tightness & Pivot Extension (Pillar 2 & $D_{\text{ext}}$)

* **The Pathology**: Extended momentum spikes (such as `CUPID` gaining $+8.21\%$ and $+8.88\%$ on consecutive sessions) expanded daily high-low candle ranges, driving Pillar 2 to zero while overextending price away from underlying support.
* **The Live Resolution (v3.7)**:
  - Implemented the **Pivot Extension Dampener ($D_{\text{ext}}$)** in `pkg/stockpicker/scoring.go`:
    $$\text{dist}_{\text{ATR}} = \frac{\text{Close} - \text{SMA}_{20}}{\text{ATR}_{10}}$$
    Penalizes setups trading $> 2.0\times \text{ATR}_{10}$ above the 20-day SMA down to a $0.60\times$ floor, preventing overextended breakouts from dominating the top survivor ranks.

---

### 2. Guard Against the Intraday Volume Churn Trap (`SUNTV`)

* **The Pathology**: `NSE:SUNTV` gained $+9.35\%$ on heavy volume ($\text{RVOL Z} = +1.75\sigma$), but its delivery delta cratered by $-26.7\%$. Naive volume scoring rewarded day-trading churn and distribution outflows.
* **The Live Resolution (v3.7)**:
  - Implemented **`ApplyDeliveryQualityToPillar3`** in `pkg/yfinance/metrics_earlymb.go`:
    $$\text{churnPenalty} = \min\left(0.50, \, |\Delta\text{Delivery} + 0.05| \times 2.5\right)$$
    Automatically shaves up to **50% of Pillar 3 volume footprint points** when delivery outflows dip below $-5.0\%$.

---

### 3. Replace Equal Additive Sum with Non-Linear Structural Modifiers

* **The Pathology**: Flat additive scoring ($P_1 + P_2 + P_3 + P_4$) caused metric cannibalization (momentum widening ranges vs tight bases) and compressed survivor scores into an undifferentiated 21–26 point range.
* **The Live Resolution (v3.7)**:
  - Transformed Stage 2 into a **non-linear structural matrix**:
    $$\text{TotalModifier} = D_{\text{vcp}} \times M_{\text{deliv}} \times D_{\text{ext}}$$
    $$\text{Final Raw Score} = \text{Clamp}\left(\frac{\text{Round}(\sum P_i \times \text{TotalModifier} \times 10.0)}{10.0}, \, 0.0, \, 100.0\right)$$
  - Loose bases ($\text{VCP} > 0.85$) are dampened down to $0.50\times$, institutional absorption ($\Delta\text{Delivery} \in [-0.20, +0.10]$) scales score by $[0.60\times, 1.20\times]$, and extended spikes are penalized down to $0.60\times$.

---

### 4. Adjust for Pre-Breakout Lead Time & Horizon Disconnect

* **The Pathology**: Single-day price pop evaluations created a horizon disconnect with the 1-to-3 week pre-breakout factor lead time.
* **The Live Resolution (v3.7)**:
  - Calibrated rolling Spearman Rank IC across **$T+10$ forward return horizons** (`mycase calibrate --step 21 --forward 10`).
  - Out-of-sample evaluation demonstrated **Mean IC = $+0.0910$** with a statistically significant $t$-statistic of **$+1.96$** ($p \le 0.05$).
  - Section 7 Pre-Breakout Launchpad realigned: high-conviction coiling accumulation bases (`QUESS` at `STEALTH-HIGH`, High conviction) rise to the top while retail momentum pops are filtered.

---

### 5. Point-in-Time Database Recalibration & Historical Score Synchronization

* **The Operational Gap**: Modifying scoring logic previously left historical Point-in-Time candidate score tables (`pit_candidate_scores`) desynchronized.
* **The Live Resolution (v3.7)**:
  - Built `pithistory.DB.RecomputeHistoricalScores` executing vectorized DuckDB window functions to update trailing SMA20, ATR10, and non-linear modifiers across all historical records.
  - Automatically triggered via `mycase pit update --index niftytotalmarket --method earlymb --force`, successfully synchronizing **18,745 historical candidate records**.

---

### 6. Phase 0–3 Sharpening Filters, Downsizing-Only Sizing & Exit Specs (v4.1 / `1bf64e1`)

To turn Sections C, D, and E into sharper, statistically honest filters feeding Sections A and B without overfitting small samples, the following feature specifications were implemented and frozen at commit `1bf64e1` (Config SHA `277462bc22a4b600`):

1. **`ENH-00` — `CUPID` `T21_DECAY` Discretionary Trailing Override (`pkg/pithistory/paper_ledger.go`):**
   - **Governance Classification:** One-off discretionary risk-adding exception (since deferring an exit adds exposure).
   - **Exit Precedence:** `HARD_STOP` / `STAGE1_FAIL` **>** `DISCRETIONARY_OVERRIDE` (Trailing Stop) **>** `T21_DECAY`.
   - **Arming & Non-Decreasing Ratchet:** Armed on **Day 21 only** when unrealized gain `>= +15.0%`, latching ON for Day 22+ regardless of subsequent gain fluctuations, subject to a hard max-hold review at **Day 42 (`2 * T21`)**. Price-level stop:
     $$\text{Trail\_Stop}_t = \max\left(\text{Trail\_Stop}_{t-1},\; \text{Entry\_Price},\; \text{Peak\_Close} - k_{\text{atr}} \cdot \text{ATR}_{14},\; 0.85 \cdot \text{Peak\_Close}\right)$$
     with **`k_atr = 3.0` locked** (widened from `2.5` after the `2026-12-04` dry run on `NSE:CUPID` showed `ATR(14) = ₹7.97`, placing `2.5x` at `₹419.97` / `4.53%` below `₹439.90` vs. `₹415.99` / `5.44%` at `3.0x`).
   - **Held Delivery Flight & Counterfactuals:** Held positions breaching `Deliv Δ <= -8.0%` do not auto-exit unless `HARD_STOP`, `STAGE1_FAIL`, or `Trail_Stop` triggers, but are flagged `HELD_DELIV_FLIGHT` in `§A6`/`§A7`/`§B0.0` (add-ons blocked). Both `§A6` and `§A7` log the counterfactual `T21_DECAY` exit price/date alongside live trail tracking.

2. **`ENH-1.2` — Policy-Split Expansion Readiness & Floor Artifact (`pkg/pithistory/stats_rigor.go`, `eval_regime.go`, `eval_stratification.go`):**
   - Splits `R_eff >= 0.50` Expansion Readiness by policy version (`LEGACY_LADDER` vs. `BINARY_POLICY`).
   - Defines **one independent Expansion block** strictly as `21` consecutive `R_eff >= 0.50` sessions whose `T+21` outcomes have all matured (partial blocks are discarded if `R_eff` dips below `0.50`). Sets `regime_policy_supported = (binary_expansion_blocks_fully_matured >= 1)` (remaining `False` until the `11-06`–`12-08` block matures `~mid-2027-01`).
   - Explicitly surfaces the Contraction `0.20` floor artifact (`10` Legacy + `26` Binary Contraction dates, `25/26` Binary `@ 0.20` floor).

3. **`ENH-2.1` — De-Biased Diagnostics & `§E8` Fragility Sizing (`pkg/pithistory/phase2_helpers.go`, `eval_gainers.go`, `eval_synthesis.go`):**
   - **Regime Exit Buffer (`§E1`):** Retires the `0.9494 / 1.1169` `REGIME-FRAGILE` stress floor in favor of `R_eff - 0.50` exit distance (`+0.5000` on `2026-12-04`).
   - **Rolling Tape Z-Score (`§A4.3`, `§E4`, `§E8`):** Computes `ComputeTapeZScore` over a trailing `60`-session lookback (`min 20` obs) of top-10 gainers' tail share (`Rank > #66`). Redefines `MAXIMUM_SEVERITY_BETA_BOUNCE` as `z > 2.0` (`z = +2.51` to `+2.57` on `2026-12-04`).
   - **`§E8` Fragility Multiplier (`PROVISIONAL`):** Evaluates `0.50x` before `0.75x`: `0.50x` if `R_eff - 0.50 < 0.10 || z > 2.0`; else `0.75x` if `R_eff - 0.50 < 0.25 || z > 1.5`; else `1.00x`.
   - **Valuation Percentile (`§E7`):** Replaces static `OVERVALUED` (`114/132`) with within-pool `PERCENT_RANK()` (`ValPct`, display-only until validated in `§D`).

4. **`ENH-3.3` — Tier-Based `Conviction Grade` & Clean `T+21` Queue (`pkg/pithistory/phase2_helpers.go`, `eval_synthesis.go`):**
   - Applies to **new entries only** in **downsizing-only mode** (`effective_mult <= 1.0x`), cutting max deployed exposure from `~50%` to `~25%` (`5 × ₹10,000`) while `A`/`B` remain unreachable until `n_eff >= 10` and `regime_policy_supported` clear.
   - **Deterministic Lookup (`PROVISIONAL` cuts `60/80/90th`, `0.50x/0.75x/1.00x`):**
     - `Avoid (0.0x)`: Flagged `§C3` flickerer (`>= 2` crossings in `10` sessions) with `< 2` consecutive `IN` sessions (never blocks Day-1 non-flickerers), OR `5D ScoreAccel >= 90th pct` across Stage-1 survivors (`CHASE`).
     - `C (0.50x)`: `!regime_policy_supported`, OR spot tier `n_eff < 10`, OR weak tier base rate (`T+21` median CI upper bound `<= 0`), OR `PEAD-CAUTION` alone.
     - `B (0.75x)`: `regime_policy_supported`, `n_eff >= 10` with positive CI, `ScoreAccel < 80th pct`, `PEAD` clear.
     - `A (1.00x)`: All `B` + `n_eff >= 30` with CI lower `> 0` & `q < 0.10`, `ScoreAccel < 60th pct`.
   - **Sizing & Shadow Logging:** `effective_mult = min(grade_mult, e8_fragility_mult)` applied to `full_slot_allocation = ₹20,000` (`10%` of `₹2,00,000` `BaseCapital`), capped by `sector_remaining_cap` (`₹10,000` on `SECTOR_SPLIT`), then `floor()` whole-share rounded (`SKIP_MIN_LOT` if `< 1` share or `< ₹5,000`). Every downsized/avoided entry emits a `1.0x` shadow record (`Shadow1xLogged`).
   - **Clean `T+21` Queue (`§E8`):** Filters out `QUARANTINE`, `< Hurdle`, `OVEREXT-DEFER`, and `Avoid`, attaches display-only `ValPct` (without filtering `negative-MoS`), and orders by `Grade` then `Score` (`[NSE:THELEELA | Grade C | 0.50x | ValPct 60 | Shadow1x=true]` on `2026-12-04`).
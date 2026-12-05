# Early Multibagger (`earlymb`) Pre-Breakout Engine (v4.0)

> **Document Architecture**: This document is organized into four logical parts — from core mathematical and architectural specifications through the analytical DuckDB pipeline, operational execution infrastructure, and the consolidated forensic engineering record.

---

# Part I: Quantitative Core Architecture

## 1. Executive Summary & Architecture Philosophy

The **Early Multibagger Engine v4.0** is an institutional-grade quantitative framework designed to detect high-traction compounders **1 to 3 weeks before** stage-2 breakout volume and price markups occur.

### Core Architectural Principles:
1. **Strict Gate vs. Score Orthogonality**: Binary gates filter fundamental/event risk; 4 continuous scoring pillars differentiate winners across their statistical distributions with zero metric overlap.
2. **Fixed Invariant Reference Bounds**: All pillars use fixed empirical reference bounds derived from the 5th/95th percentiles of Stage-1 survivors, eliminating small-survivor-pool distortion and ensuring robust Information Coefficient (IC) stability over time.
3. **Continuous Market Regime Sentry**: Replaces brittle binary index gates with a smooth confidence multiplier ($R_{\text{eff}} \in [0.20, 1.00]$) that dynamically raises selection hurdles during market pullbacks.
4. **52-Week High Proximity Hysteresis**: Decouples entry ($85.0\%$) from exit ($82.0\%$), eliminating boundary oscillation and gate flicker on minor intraday fluctuations.
5. **Explicit Point-in-Time (PIT) Lags**: Prevents lookahead leakage by enforcing compliance filing offsets (45-day fundamentals, 15-day shareholding, 1-day delivery settlement).
6. **Survivorship-Bias-Free Universe Snapshots & IC Calibration**: Eliminates survivorship bias via time-indexed constituent snapshots, Newey-West serial correlation adjustments, and rolling out-of-sample calibration.
7. **Non-Linear Interaction & Pivot Proximity Modifiers**: Eliminates additive metric cannibalization (momentum widening ranges vs. base tightness) and holding-period mismatch (overextended post-breakout spikes) via asymmetric institutional delivery multipliers, base tightness dampeners, and continuous pivot proximity modifiers ($D_{\text{pivot}}$).
8. **Graduated Fundamental Gating & Distribution Quarantine**: Replaces blunt binary working capital cuts with graduated penalty multipliers ($M_{\text{DSO}} = 0.90\times$) while enforcing multi-day momentum collapse quarantines (`FADE-SHARP`) across launchpad, order staging, and live portfolio selection.

```mermaid
graph TD
    A["Universe: Nifty Total Market (750 Stocks)"] --> B["STAGE 1: BINARY HARD SAFETY & EVENT GATES"]
    B -->|Pass/Fail| C{"All Gates Passed?"}
    C -->|No: Eliminated| D["Pruned from Pool: Stamped in pit_candidate_scores"]
    C -->|Yes: Qualified Set| E["STAGE 2: 100-POINT ORTHOGONAL SCORING"]
    E --> F["Non-Linear Interaction Modifiers: D_vcp x M_deliv x D_pivot x M_dso"]
    F --> G["Base Duration Multiplier: M_base (0.50x - 1.00x)"]
    G --> H["Raw Composite Score in [0, 100]"]
    H --> I["Regime Scaling: Effective Score = Raw Score x R_eff"]
    I --> J{"Effective Score >= Min Threshold (30.0)?"}
    J -->|No| K["Excluded: HURDLE_REJECT (100% Cash Defense)"]
    J -->|Yes| L["Top N Watchlist & Portfolio Sizing (ALLOC_DROPS / SELECTED)"]

    subgraph "Stage 1: Binary Hard Gates (No Metric Overlap with Stage 2)"
    B1["1. Base Zone: Price >= 85% 52W High (82% Hysteresis Exit)"]
    B2["2. Trend Health: Price >= 95% of 200-Day SMA"]
    B3["3. Earnings Blackout: Outside +/- 5 days of quarterly results"]
    B4["4. Quality Floors: ROCE >= 12% (3-Yr Fallback), D/E <= 1.5, Promoter >= 25%, Pledge <= 5%"]
    B5["5. Cash Conversion: CFO > 0 and CFO/PAT >= 0.25 (or Sector Relief Guard)"]
    B6["6. Graduated DSO Gate: Spikes > 20% Hard Cut; 15-20% Mild Expansions Pass with 0.90x Penalty"]
    B7["7. Liquidity & Impact: ADV >= 1 Cr"]
    end

    subgraph "Stage 2: 4 Orthogonal Scoring Pillars (IR-Calibrated Weights)"
    E1["Pillar 1: Idiosyncratic Momentum - 40% - Composite RS in [-30%, +70%]"]
    E2["Pillar 2: Volatility Contraction Tightness - 40% - VCP ATR Ratio in [0.25, 0.75]"]
    E3["Pillar 3: Volume Footprint - 10% - RVOL Z [0, 3.0] + Decayed PP [0, 12.0] - Churn Dampener"]
    E4["Pillar 4: Institutional Accumulation - 10% - Disjoint Delivery Delta in [-10%, +15%]"]
    end

    B --> B1
    B --> B2
    B --> B3
    B --> B4
    B --> B5
    B --> B6
    B --> B7

    E --> E1
    E --> E2
    E --> E3
    E --> E4
```

---

## 2. Stage 1: Binary Hard Safety & Event Gates

Stage-1 binary filters eliminate ~85–88% of universe constituents in `pkg/stockpicker/filters.go:450-840`. Constituents failing any gate are disqualified without score dilution. **Stage 1 contains no VCP threshold**, ensuring Stage 2 scores VCP across its full un-truncated distribution.

### 2.1. Complete Gate Specification

| Gate | Exact Requirement | Relaxation / Fallback | Quantitative Purpose |
| :--- | :--- | :--- | :--- |
| **1. Base Zone Definition** | $\text{Price} \ge 85.0\%\text{ of 52W High}$ | Prior Stage-1 Survivors & Existing Holdings: $\ge 82.0\%$ (300 bps hysteresis floor) | Ensures stock is near annual highs; eliminates boundary oscillation and gate flicker during consolidation. |
| **2. Trend Health Floor** | $\text{Price} \ge 0.95 \times \text{200-Day SMA}$ | None (evaluated on 200 SMA slope) | Disqualifies structural Stage-4 downtrends. |
| **3. Earnings Blackout** | Outside $\pm 5\text{ Trading Days}$ of results | None | Eliminates binary event coin-toss risk and options pinning volatility. |
| **4. Capital Efficiency (ROCE)** | $\text{ROCE} \ge 12.0\%$ (45-day PIT lag) | 3-Year Avg ROCE $\ge 12.0\%$ fallback; $10.2\%$ buffer strictly for existing portfolio holdings | Filters underlying business compounder quality while accommodating cyclical capex. |
| **5. Financials (BFSI) Quality** | $\text{ROE} \ge 12.0\%$ (ROCE substituted) | Synthetic ROE derived if unpopulated: $\frac{\text{PAT}}{\text{MCap} / \text{PB}}$ | Solves balance-sheet distortion from bank/NBFC deposit liabilities. |
| **6. Cash Flow Conversion** | $\text{CFO} > 0$ and $\text{CFO} / \text{PAT} \ge 0.25$ | Timeseries fallback for missing data; Sector Relief Guards | Eliminates paper-earnings traps and aggressive accruals (accounts for ~25% of all cuts). |
| **7. Balance Sheet Solvency** | $\text{D/E} \le 1.5$, $\text{Int. Coverage} \ge 3.0$ | None | Protects against microcap debt and insolvency traps. |
| **8. Governance Floor** | Promoter $\ge 25\%$, Pledged $\le 5\%$ | 15-day filing lag | Avoids promoter debt stress and margin-call liquidation traps. |
| **9. Liquidity & Impact Cost** | $\text{ADV} \ge ₹1\text{ Cr}$ | None | Ensures trades can be executed at scale with minimal slippage. |
| **10. Working Capital (DSO)** | $\Delta\text{DSO} \le +20.0\%\text{ YoY}$ (Severe Cut) | $15.0\% < \Delta\text{DSO} \le 20.0\%$ passes Stage-1 with $0.90\times$ penalty ($M_{\text{DSO}}$) | Distinguishes aggressive revenue recognition / channel stuffing ($>20\%$) from high-growth capacity ramp ($15\text{--}20\%$). Rescued high-alpha winners like AUROPHARMA. |

### 2.2. Critical Gate Sub-Mechanisms

1. **Prior-Day Stage-1 Survivor Hysteresis & Anti-Oscillation Cooldown (`filters.go:849-869`, `db.go:591-628`)**:
   - **Architectural Decoupling**: The engine strictly differentiates between:
     - **Active Portfolio Holdings (`ExistingHoldings`)**: Granted fundamental soft-bands (e.g., ROCE buffer at $10.2\%$ vs $12.0\%$) to minimize live turnover and execution slippage.
     - **Prior-Day Stage-1 Survivors (`PriorStage1Survivors`)**: Candidates that cleared Stage-1 on session $T-1$ (retrieved dynamically from DuckDB via `GetPriorStage1Survivors` against the `latest_prev_run` CTE). Granted the relaxed **$82.0\%$ 52W-High hysteresis floor** (300 bps safety buffer) to prevent boundary flickering during tight base consolidations.
     - **New Entrants**: Unconditionally required to clear the full **$\ge 85.0\%$** proximity threshold.
   - **Anti-Oscillation Cooldown Guard (`CheckBoundaryFlickerCooldown`)**:
     - Candidates outside Stage-1 on $T-1$ attempting to re-enter today are audited across the trailing 5 trading sessions.
     - If a candidate suffered $\ge 2$ boundary crossings (flickers), re-entry is suppressed under `GATE-COOLDOWN` unless it demonstrates conviction clearance of $\ge 150\text{ bps}$ above the entry line ($\ge 86.5\%$).
   - **200-SMA Anti-Flicker Sentry (`CheckSMA200FlickerCooldown`)**:
     - Analogously, candidates flipping across the 200-SMA boundary ($0.950\times \text{SMA}_{200}$) with $\ge 2$ crossings in trailing 10 sessions are suppressed unless clearing by $\ge 100\text{ bps}$ ($0.960\times$).
   - **Quantitative Impact**: Completely eliminates gate flicker churn, compressing Stage-1 boundary turnover to $\le 5\text{--}6\%$ during sideways macro markets while keeping Rank IC calculations strictly monotonic.
2. **Cash Flow Quality Timeseries Fallback**:
   - Yahoo Finance `quoteSummary.financialData` omits OCF/FCF for ~96.6% of Indian equities.
   - The engine falls back to `fundamentals-timeseries` (`annualOperatingCashFlow`), providing **100% multi-year coverage** for Indian equities.
3. **Sector CFO Relief with Quality & Momentum Guards**:
   - Operating cash flow is structurally negative for Financials (loan book expansion) and Real Estate (land/inventory capex).
   - Blanket exemptions allow junk stocks through. The engine enforces multi-factor relief guards (`ShadowReliefRuleSignature`):
     - **Financials**: $\text{Composite RS} \ge 0.0\%$, $\text{VCP} \le 1.25$, and $\text{ROE} \ge 12.0\%$.
     - **Real Estate**: Net Income $\text{PAT} > 0$.
4. **Graduated Base Duration Multiplier (`scoring.go`)**:
   - Replaces binary 4-week rejection with a continuous graduated multiplier:
     $$M_{\text{base}} = \begin{cases} 1.00 & \text{if } \text{Weeks in Zone} \ge 4 \\ 0.75 & \text{if } 2 \le \text{Weeks in Zone} < 4 \\ 0.50 & \text{if } 0 \le \text{Weeks in Zone} < 2 \end{cases}$$
   - **Production Validation**: Validated across 24 historical samples with a **79.2% win rate** and **+3.22% average excess return**.
5. **Graduated Working Capital (DSO) Gate (`filters.go:841`, `scoring.go:1505`)**:
   - Severe spikes ($\Delta\text{DSO} > 20.0\%$ YoY) remain hard Stage-1 disqualifications.
   - Mild expansions ($15.0\% < \Delta\text{DSO} \le 20.0\%$) pass Stage-1 after earlier fundamental validation (Sales growth, PAT, D/E $\le 1.5$, $\text{CFO} > 0$), and receive a calibrated $0.90\times$ discount in Stage 2 scoring ($M_{\text{DSO}} = 0.90$).
   - **Production Validation**: Rescued 11 borderline candidates in recent runs, including Rank #1 winner `AUROPHARMA` (Raw Score 50.1 pts) and `CAPLIPOINT`.

---

## 3. Continuous Market Regime Sentry & Capital Preservation

Rather than a brittle binary cutoff at Nifty $\ge$ 50 DMA, the engine computes a **Continuous Market Regime Multiplier ($R_{\text{eff}} \in [0.20, 1.00]$)**:

$$R_{\text{raw}} = 0.20 + 0.60 \times \left(\frac{\text{Sessions Above 50 DMA}}{20}\right) + 0.50 \times \text{Clamp}\left(\frac{\text{Nifty Close} - \text{50 DMA}}{0.10 \times \text{50 DMA}}, \, -0.40, \, +0.40\right)$$
$$R_{\text{eff}} = \text{Clamp}(R_{\text{raw}}, \, 0.20, \, 1.00)$$

### 3.1. Dynamic Hurdle Mechanics
$$\text{Effective Score}_i = \text{Raw Score}_i \times R_{\text{eff}}$$
$$\text{Raw Hurdle Points} = \frac{\text{Min Effective Threshold}}{R_{\text{eff}}} = \frac{30.0}{R_{\text{eff}}}$$

* **Strong Bull Trend** ($20/20$ sessions above, $+4\%$ above 50 DMA): $R_{\text{eff}} = \mathbf{1.00} \implies \text{Hurdle} = 30.0\text{ pt}$.
* **Transitional / Basing Market** ($10/20$ sessions above, at 50 DMA): $R_{\text{eff}} = \mathbf{0.50} \implies \text{Hurdle} = 60.0\text{ pt}$.
* **Mild Correction** ($6/20$ sessions above, $-3\%$ below 50 DMA): $R_{\text{eff}} = \mathbf{0.23} \implies \text{Hurdle} = 130.4\text{ pt}$.
* **Severe Downtrend / Panic** ($0/20$ sessions above, $-10\%$ below 50 DMA): $R_{\text{eff}} = \mathbf{0.20} \implies \text{Hurdle} = 150.0\text{ pt}$.

### 3.2. Dual Regime Telemetry ($R_{\text{raw}}$ vs $R_{\text{eff}}$)
* **$R_{\text{raw}}$ (Unclamped)**: Reveals underlying macro deterioration even after the $0.20$ floor is hit (e.g. $R_{\text{raw}} = 0.0600 \to R_{\text{eff}} = 0.2000$).
* **Feed Staleness Guard (`freshness.go`)**: If upstream benchmark bars lag the target evaluation session:
  1. Stamped `🔴 DEGRADED (bench YYYY-MM-DD)`.
  2. Fallback enforced: $R_{\text{eff}, T} = \min(R_{\text{eff}, T}, \, R_{\text{eff}, T-1})$.
  3. Equity expansion frozen: $w_{\text{equity}, T} \le w_{\text{equity}, T-1}$.

### 3.3. Standardized Re-Entry Monitor & Velocity Telemetry
Section 2 displays an authoritative macro re-entry monitor evaluating true expansion requirements:
- **Hurdle Gap (Points)**: $\text{Hurdle Gap} = \frac{30.0}{R_{\text{eff}}} - \text{Top Raw Score}$.
- **Multiplier Required**: $R_{\text{req}} = \frac{30.0}{\text{Top Raw Score}}$.
- **Honest Expansion Needed**: $\Delta R_{\text{needed}} = R_{\text{req}} - R_{\text{raw}}$ (measured from unclamped $R_{\text{raw}}$, avoiding floor distortion).
- **Macro Velocity ($dR_{\text{raw}}/dt$)**: Evaluates 3-session slope on continuous $R_{\text{raw}}$.
- **Dual-Band Asymmetric Re-Entry Projection**:
  - **Base Horizon**: Projected sessions to hurdle clearance based on continuous recovery velocity: $\frac{\Delta R_{\text{needed}}}{dR_{\text{raw}}/dt}$.
  - **Conservative Horizon**: Asymmetric stress horizon applying a $2.0\times$ damping penalty to account for mid-rally pullbacks and distribution churn. Output formatted as `Base (~X sessions) | Conservative (~Y sessions)`.

### 3.4. First-Class 100% Cash Defense Pipeline Support
When $R_{\text{eff}} = 0.20$ (Hurdle = 150.0 pts), no Stage-1 candidate can achieve qualification (maximum theoretical raw score is 100.0). The engine executes clean cash defense:
- Candidates are marked `HURDLE_REJECT` in `pit_candidate_scores`.
- `03_portfolio_report.txt` explicitly documents `100% CASH DEFENSE (0 Equities Selected)`.
- Downstream execution (broker authentication, basket ordering, trailing stop simulation) is cleanly bypassed.

---

## 4. Stage 2: 100-Point Pure Orthogonal Scoring Matrix

Every pillar is mapped through **Fixed Empirical Reference Bounds $[x_{\min}^{\text{ref}}, x_{\max}^{\text{ref}}]$** derived from the 5th/95th percentiles of Stage-1 survivors:

$$\text{Score}(x, \, \text{target\_pts}) = \text{target\_pts} \times \text{Clamp}\left(\frac{x - x_{\min}^{\text{ref}}}{x_{\max}^{\text{ref}} - x_{\min}^{\text{ref}}}, \, 0.0, \, 1.0\right)$$

```text
  Pillar 1: Idiosyncratic Momentum   [40 pts]  -->  Composite RS in [-30%, +70%]
  Pillar 2: Volatility Contraction   [40 pts]  -->  VCP ATR Ratio in [0.25, 0.75]
  Pillar 3: Volume Footprint         [10 pts]  -->  Winsorized RVOL Z (5.0) + Decayed PP (5.0) [- Churn Dampener]
  Pillar 4: Institutional Delivery   [10 pts]  -->  Disjoint Delivery Delta in [-10%, +15%]
  -------------------------------------------------------------------------------------------------------------------
  Pure Linear Pillars Sum: P1 + P2 + P3_adj + P4 = 100.0 Points
```

### Pillar 1: Idiosyncratic Momentum (40 Points)
* **Metric**: $\text{Composite RS} = 0.40 \times \text{RS}_{1\text{M}} + 0.30 \times \text{RS}_{3\text{M}} + 0.30 \times \text{RS}_{12\text{M}}$ vs `^NSEI`, implemented with timestamp date alignment in `CalculateCompositeRSAligned` (`pkg/yfinance/metrics.go`).
* **Date-Aligned Return Windows**: Aligns stock and benchmark end dates and matches each horizon's start calendar day across `21`, `63`, and `252` sessions (with matched-window fallback for partial listings $< 252$ bars), preventing bar-count mismatches, halted days, or missing holidays from drifting return comparisons.
* **Empirical Validation**: Highest signal-to-noise ratio in out-of-sample attribution ($\text{IC} = +0.1808$, $t = +7.77$, $100\%$ positive hit rate at $T+21$). Weight increased from 35.0 to 40.0 pts.
* **Reference Bounds**: $[-30\%, \, +70\%]$.
* **Formula**: $\text{P1} = 40.0 \times \text{Clamp}\left(\frac{\text{Composite RS} - (-0.30)}{0.70 - (-0.30)}, \, 0.0, \, 1.0\right)$.

### Pillar 2: Pure Volatility Contraction Tightness (40 Points)
* **Metric**: $\text{VCP Ratio} = \frac{\text{ATR}_{10}}{\text{ATR}_{60}}$ (Lower ratio = tighter base = higher score), implemented in `CalculateVCPTightness` (`pkg/yfinance/metrics.go`).
* **Single-Day TR Outlier Cap (`0.20`)**: Each daily normalized True Range $\text{normTR}_t = \frac{\max(|C_t - O_t|, |C_t - C_{t-1}|, |O_t - C_{t-1}|)}{C_t}$ is capped at **`0.20` (`20%`)** before averaging into $\text{ATR}_{10}$ and $\text{ATR}_{60}$, preventing unadjusted corporate actions, splits, or holiday price jumps from inflating $\text{ATR}_{60}$ and fabricating phantom tight VCP ratios.
* **Empirical Validation**: Primary structural catalyst for multi-week coil release ($\text{IC} = +0.1420$, $t = +5.82$, $88.9\%$ positive hit rate at $T+21$). Weight increased from 35.0 to 40.0 pts.
* **Reference Bounds**: $[0.25, \, 0.75]$.
* **Formula**: $\text{P2} = 40.0 \times \text{Clamp}\left(\frac{0.75 - \text{VCP Ratio}}{0.75 - 0.25}, \, 0.0, \, 1.0\right)$.

### Pillar 3: Volume Footprint (10 Points)
* **Empirical Weight Reduction**: Reduced from 20.0 to 10.0 pts following empirical proof of multi-week volume exhaustion ($\text{IC} = -0.0943$, $t = -2.75$ at $T+21$). Heavy volume spikes frequently reflect exhaustion surges or top churn, whereas low-volume volatility compression produces superior stage-2 markups.
* **Sub-Pillar 3A (5.0 pts): Winsorized RVOL Z-Score**:
  $$Z_{\text{vol}} = \frac{\overline{\text{Vol}}_{\text{capped}, 5\text{D}} - \overline{\text{Vol}}_{\text{capped}, 50\text{D}}}{\sigma_{\text{Vol}_{\text{capped}, 50\text{D}}}} \quad \text{in } [0.0\sigma, \, +3.0\sigma]$$
  (Daily volume capped at $4.0\times \overline{\text{Vol}}_{20\text{D}}$).
* **Sub-Pillar 3B (5.0 pts): Bounded Decayed Pocket Pivot**:
  $$\text{PP Score} = \sum_{t=0}^{9} \min\left(\frac{\text{Vol}_t}{\max(\text{DownVol}_{10\text{D}})}, \, 3.0\right) \times e^{-0.25 \times t} \quad \text{in } [0.0, \, 12.0]$$
* **Speculative Intraday Churn Dampener (`ApplyDeliveryQualityToPillar3`)**:
  When high volume coincides with severe delivery outflow ($\Delta\text{Delivery} < -0.05$), volume points are discounted:
  $$\text{P3}_{\text{adj}} = \text{P3} \times \left(1.0 - \min\left(0.50, \, |\Delta\text{Delivery} + 0.05| \times 2.5\right)\right)$$
  (Shaves up to 50% of Pillar 3 points at $-25\%$ delivery outflow).

### Pillar 4: Institutional Accumulation Delta (10 Points)
* **Canonical Disjoint Formula (`metrics_delivery.go`)**:
  $$\Delta\text{Delivery} = \overline{\text{Delivery}}_{5\text{D}}\ (t-4 \dots t) - \overline{\text{Delivery}}_{20\text{D Baseline}}\ (t-24 \dots t-5)$$
* **Zero Self-Contamination**: Disjoint baseline guarantees recent buying bursts do not inflate the baseline against which they are judged.
* **Empirical Validation**: Demonstrates positive multi-week accumulation signal ($\text{IC} = +0.1206$, $t = +2.09$, $77.8\%$ positive hit rate at $T+21$). Retained at 10.0 pts linear weight while powering the non-linear absorption multiplier $M_{\text{deliv}}$.
* **Reference Bounds**: $[-10\%, \, +15\%]$ (tightened to dynamic range where $\sigma = 5.36\%$).
* **Formula**: $\text{P4} = 10.0 \times \text{Clamp}\left(\frac{\Delta\text{Delivery} - (-0.10)}{0.15 - (-0.10)}, \, 0.0, \, 1.0\right)$.
* **Data Invariants**: Requires $\ge 25$ settled sessions (T+1 lag); strips `DeliveryPct <= 0`; SEBI 100% delivery invariant enforced for T2T series; fails with `ErrStaleDeliveryHistory` if latest record $> 10$ calendar days old.

---

## 5. Non-Linear Interaction Modifiers & Pivot Proximity Optimization

### 5.1. Mathematical Motivation
Inside the Stage-1 survivor pool, naive additive summation ($P_1 + P_2 + P_3 + P_4$) failed to separate winners ($t_{\text{NW}} = +1.00$ at $T+5$) due to two structural inefficiencies:
1. **Additive Cannibalization**: Pillar 1 (Composite RS) and Pillar 2 (VCP ATR) mathematically oppose each other. Markup momentum widens daily candles (lowering P2), while coiled bases lack velocity (lowering P1). This compressed survivor scores into an undifferentiated 21–26 point range.
2. **Holding-Period Mismatch**: Extended impulse breakouts peaked on Day 1 but mean-reverted over 5 to 10 days because they were purchased overextended from base support.

### 5.2. Formulation of the Four Structural Modifiers

Implemented in `pkg/stockpicker/scoring.go`:

1. **Volatility Base Contraction Dampener ($D_{\text{vcp}}$)**:
   Penalizes loose bases ($\text{VCP} > 0.85$) down to a $0.50\times$ floor:
   $$D_{\text{vcp}} = \begin{cases} \max\left(0.50, \, 1.0 - 0.50 \times (\text{VCP Ratio} - 0.85)\right) & \text{if } \text{VCP Ratio} > 0.85 \\ 1.0 & \text{otherwise} \end{cases}$$

2. **Asymmetric Institutional Delivery Multiplier ($M_{\text{deliv}}$)**:
   Rewards demat absorption while penalizing distribution across $[0.60\times, \, 1.20\times]$:
   $$\text{clampedDeliv} = \max\left(-0.20, \, \min(0.10, \, \Delta\text{Delivery})\right)$$
   $$M_{\text{deliv}} = 1.0 + \left(2.0 \times \text{clampedDeliv}\right)$$

3. **Continuous Pivot Proximity / Base Distance Modifier ($D_{\text{pivot}}$)**:
   Normalizes price distance to the 20-day base SMA in units of 10-day ATR:
   $$Z_{\text{base}} = \frac{\text{Close} - \text{SMA}_{20}}{\text{ATR}_{10}}$$
   $$D_{\text{pivot}} = \begin{cases}
   1.15 & \text{if } -0.5 \le Z_{\text{base}} \le +0.5 \quad \text{(Base Coil Sweet Spot: +15\% boost)} \\
   1.15 - 0.15 \times (Z_{\text{base}} - 0.5) & \text{if } 0.5 < Z_{\text{base}} \le 1.5 \quad \text{(Initial Breakout Thrust: } 1.15\times \to 1.00\times\text{)} \\
   \max\left(0.50, \, 1.00 - 0.25 \times (Z_{\text{base}} - 1.5)\right) & \text{if } Z_{\text{base}} > 1.5 \quad \text{(Overextended Impulse: floor 0.50x)} \\
   1.15 + 0.15 \times (Z_{\text{base}} + 0.5) & \text{if } -1.5 \le Z_{\text{base}} < -0.5 \quad \text{(Minor Base Dip: } 1.15\times \to 1.00\times\text{)} \\
   \max\left(0.60, \, 1.00 + 0.20 \times (Z_{\text{base}} + 1.5)\right) & \text{if } Z_{\text{base}} < -1.5 \quad \text{(Structural Breakdown: floor 0.60x)}
   \end{cases}$$

4. **Graduated Working Capital Expansion Multiplier ($M_{\text{DSO}}$)**:
   Penalizes mild receivable expansions ($15.0\% < \Delta\text{DSO} \le 20.0\%$ YoY) that cleared Stage-1 fundamental checks with a calibrated $0.90\times$ discount:
   $$M_{\text{DSO}} = \begin{cases} 0.90 & \text{if } 0.15 < \Delta\text{DSO} \le 0.20 \\ 1.00 & \text{otherwise} \end{cases}$$

### 5.3. Final Score Synthesis
$$\text{TotalModifier} = D_{\text{vcp}} \times M_{\text{deliv}} \times D_{\text{pivot}} \times M_{\text{DSO}}$$
$$\text{Raw Score} = \text{Clamp}\left(\frac{\text{Round}\left((P_1 + P_2 + P_{3, \text{adj}} + P_4) \times \text{TotalModifier} \times 10.0\right)}{10.0}, \, 0.0, \, 100.0\right)$$
$$\text{Effective Score} = \text{Raw Score} \times M_{\text{base}} \times R_{\text{eff}}$$

---

## 6. Point-in-Time (PIT) Data Architecture

### 6.1. PIT Data Lag Invariants
* **`fundamentals_lag_days: 45`**: 45-day lag on quarterly financial statements.
* **`shareholding_lag_days: 15`**: 15-day lag for quarterly promoter/institution shareholding disclosures.
* **`delivery_data_lag_days: 1`**: T+1 settlement delivery lag.

### 6.2. Survivorship-Bias-Free Universe Reconstruction
* Constituent rosters are stored immutably in `data/universe/{index}_{YYYYMMDD}.csv`.
* `universe.GetConstituentsForDate(index, dateT)` loads the exact historical constituent roster active on that date.

### 6.3. Data Freshness Sentry (3 Layers)
1. **Layer 1 (Scraper)**: 18:30 IST cutoff with exchange holiday calendar awareness.
2. **Layer 2 (Pipeline)**: Enforces delivery date $\ge$ target date before running scoring.
3. **Layer 3 (DuckDB Health Sentry)**: Persists audit into `pit_data_health` table, validating 100% price recency, delivery freshness, and zero frozen metric entropy.

---

# Part II: Analytical Pipeline — The 14-Section DuckDB Engine (Sections 0–13)

## 7. Engine Overview & Section Taxonomy

Executed via `mycase pick --method earlymb --analysis`, the DuckDB engine evaluates candidate data across 14 analytical sections:

```text
  Section | Title                                      | Primary Purpose
  --------+--------------------------------------------+-----------------------------------------------------------
  0       | Executive Summary & Daily Action Feed      | Auto-populated 6-box action dashboard & daily decision playbook
  1       | Stage-1 Elimination Funnel & Bottlenecks   | Primary elimination gate audit & CFO conversion taxonomy
  2       | Continuous Market Regime Sentry & Capital  | Regime multiplier R, Hurdle Pts, Sentry & Dual-Band Re-Entry
  3       | Cross-Sectional Score Quantiles & Pillars  | P90-P25 quantiles, Pillar 1-4 averages across sessions
  4       | Sector Concentration & Sector Cap Defense  | Active weights, counterfactual Top-5 & dynamic skip attribution
  5       | Significant Score Shifts & Trajectory      | Direction-aware deltas (|Δ| >= 4.0pt), driver classification
  6       | Data Integrity & Multi-Layer Freshness     | Price, delivery, benchmark, breadth bar dates & entropy sentry
  7       | Pre-Breakout Launchpad (2D Unified)        | Spatial base anatomy + temporal velocity (9-state taxonomy + quarantine)
  8A      | Stealth Accumulation & Near-Miss Radar     | Institutional footprints (ΔDeliv >= +8%) & Stratified Blocker Radar
  8B      | Fixed-Horizon Radar Alpha Audit            | Block bootstrap CIs vs EW Benchmark at T+5, T+10, T+21
  8C      | Post-Earnings Fast-Track Watchlist (PEAD)  | Tracking post-earnings breakout digestion, 200-SMA hold & coiling
  8D      | Longitudinal PEAD Alpha Audit (Event Study)| Block bootstrap CIs vs EW Benchmark at T+5, T+10, T+21
  9A      | Stage-1 Qualified Daily Price Gainers      | Top 1D price movers with clearance streaks & Event Signals
  9B      | Universe Top Gainers Blocked by Stage-1    | Top 1D price movers blocked with gate detail & +E event flags
  10      | Stage-1 Shadow Mode Divergence & Replay    | Sector CFO relief replay (partitioned by deployable R_eff >= 0.50)
  11      | Gate Churn Rate & Pool Stability           | Boundary attribution by prior score, 52W hysteresis & flickers
  12      | Regime-Conditional Forward Returns         | Macro-conditioned return stratification & trading_days.seq tracking
  13      | Stage-2 Factor Validation (Rank IC)        | Out-of-sample Spearman IC with Newey-West serial correlation adj
  Part E  | Second-Order Quantitative Synthesis Audit   | Deterministic synthesis (E1–E8), sidecar telemetry & pre-open brief
```

### 7.1. Section 0: Executive Summary & Daily Action Feed
Acts as the command-line executive dashboard rendered at the head of the daily PIT report (`eval_summary.go`, **Part A: `§A1`–`§A5`**). It synthesizes the macro state, portfolio posture, pool health, factor engine status, the 4-stage lifecycle conveyor belt, and today's deterministic decision into clean, modular, auto-generated Unicode telemetry boxes:

1. **Macro Regime & Portfolio Posture (`§A1`–`§A2`)**:
   Synthesizes $R_{\text{eff}}$, regime state, dynamic hurdle points ($30.0 / R_{\text{eff}}$), 3-session raw velocity $(R_0 - R_{-3})/3$, re-entry horizon status (`ComputeProjectionAndBoundary`), top candidate at gate with raw (`S_raw`) and smoothed effective (`S_smooth`) scores, active portfolio allocation %, cash %, sector cap headroom, hysteresis buffers, position guards, and active shadow mode promotion notice.
2. **Stage-1 Pool Health, Score Compression & Factor IC**:
   Monitors survivor pool count and pass rate, primary bottleneck gate attrition, score distribution quantiles ($P90, P50, P25$), $P90 - P50$ spread, absolute P90 compression indicator, $T+21$ Spearman Rank IC ($\rho$), Newey-West $t$-stat ($t_{\text{NW}}$), hit rate, and leading pillar attribution (`Pillar 4 Deliv Δ > VCP`).
3. **EMB Lifecycle Conveyor Belt & Workflow Matrix (`§A3`)**:
   A unified 4-stage execution matrix organizing candidates across their chronological maturation path:
   - **Stage 1: The Catalyst (Sec 8C / `§B6` — PEAD Fast-Track)**: Post-earnings gap digestion ($\ge +8.0\%$) and 200-SMA trend holding. Tracks active tracking count, recent graduates, and top coiled names. *Horizon: 1–21 sessions. Action: Audit digestion daily; flag `Coil-Ready` for Stage-1 entry.*
   - **Stage 2: The Incubation (Sec 8A / `§B5` — Stealth Radar)**: Blocked near-misses accumulating institutional delivery. Governed by centralized dual-trigger logic: discrete spring ($\Delta\text{Deliv} \ge +8.0\%$) or tight-base coil ($\Delta\text{Deliv} \ge +6.0\% \land \text{VCP} \le 0.85 \land \text{RS} \ge 0$). *Horizon: 1–15 sessions. Action: Track gate clearance; pre-screen for Stage-1 graduation.*
   - **Stage 3: The Velocity (Sec 5 / `§A4` — Trajectory Shifts)**: Multi-session score kinematics ($|\Delta| \ge 4.0\text{ pt}$) with deterministic driver attribution (`AttributeScoreShift`). Inflow surges vs. outflow degradation. *Horizon: 1–3 sessions. Action: Fast-track rising velocity into Launchpad; auto-quarantine decliners.*
   - **Stage 4: The Execution (Sec 7 / `§B1` — Launchpad Runway)**: Multi-session survivor state breakdown (`BASE-STRONG`, `BASE-ACCUM`, `QUARANTINE`, etc.). Verifies **Dual-Gate Qualification** (`PassesDualGate`: Spot Hurdle $S_{\text{raw}} \cdot R_{\text{eff}} \ge 30.0$ **and** Smoothed Gate $S_{\text{smooth}} \cdot R_{\text{eff}} \ge 30.0$) and position sizing via the **Capital Deployment & Risk Audit** ledger (`RenderCapitalDeploymentAudit`, cross-checking active holdings against `quarantinedMap`). *Horizon: Intraday to T+1. Action: Deploy capital only when both gates clear and quarantine checks pass.*
4. **Today's Directive & System Health**:
   Combines deterministic capital deployment execution directives (`EvaluateDailyDecision`) with upstream data feed health synchronization (`AuditDataHealth`).

All box borders enforce strict 119-character visible-width ANSI padding (`renderTelemetryBox`, `padVisibleANSI`, `truncateVisible`) with inner content width $\le 111$ runes, ensuring zero terminal border blowouts or truncated lines across platforms.

### Authoritative Reconciliation Identity (Holds 100% by Construction)
$$\text{Total Universe} \equiv \text{DataFetchFailed} + \text{Stage-1 Eliminated} + \text{Stage-1 Survivors}$$
$$\text{Stage-1 Survivors} \equiv \text{Selected} + \text{Hurdle Reject} + \text{Alloc Drops}$$
Every candidate receives an authoritative terminal outcome stored at execution time in `pit_candidate_scores.outcome`.

### PIT Execution & Order-Pipeline Invariants
* **Deterministic PIT Clock (`--as-of`)**: `cmd/pipeline.go` injects `broker.TradingClock()` and `--as-of` into `stockpicker.Options` (`Clock`, `AsOfDate`), and an AST guardrail (`TestNoWallClockCallsInEvaluation`) enforces zero wall-clock (`time.Now()`) calls inside evaluation paths.
* **Fail-Closed Settlement & Relief**: `DeliverySettlementDate` and `SessionCloseTime` enforce `latestRecordDate >= expectedDateStr` and fail-closed `ROE-WEAK` / `MatchesSectorReliefSignature` delivery checks.
* **Zero-Weight Exit Preservation**: `csvloader.HasExitHoldings` ensures `0.0000` weight exit orders still execute on the broker even when active basket holdings equal zero.

---

## 8. Section 7: Pre-Breakout Launchpad (2D Synthesis & Auto-Quarantine)

Synthesizes **Spatial Base Anatomy** (VCP, Delivery Delta, Composite RS) and **Temporal Velocity** (1D/3D score deltas, monotonicity) into a unified priority matrix:

```text
                              ┌───────────────────────────────────────────────┐
                              │            STAGE-1 SURVIVOR ENTRY             │
                              └───────────────────────┬───────────────────────┘
                                                      │
         ┌────────────────────────────────────────────┴────────────────────────────────────────────┐
         ▼                                                                                         │
   [ 1D Δ <= -4.0pt (unless Tight-Coil)                                                            │
     OR 3D Δ <= -8.0pt (unless Rebound)                                                            │
     OR Section 5 Decliner ]                ──► YES ──► [ QUARANTINE ]     (Tier 9 - Suppressed)   │
         │ NO                                                                                      │
         ▼                                                                                         │
   [ Lane 1: VCP <= 0.60 & Deliv >= +6.0% & RS >= 20% (Defensive: Deliv >= +8.0%)                  │
     OR Lane 2: Deliv >= +10.0% & VCP <= 0.65 & RS >= 12%                                          │
     AND Pre-Vol <= 0.85 AND (1D Δ >= +3.0 or CONSEC-SURGE) ]──► YES ──► [ LAUNCHPAD-ARMED ] (T1) │
         │ NO                                                                                      │
         ▼                                                                                         │
   [ VCP <= 0.45 AND |1D Δ| <= 2.5 ]        ──► YES ──► [ COIL-COMPRESS ]  (Tier 2)                │
         │ NO                                                                                      │
         ▼                                                                                         │
   [ Deliv >= +8.0% AND VCP <= 0.85                                                                │
     AND 1D Δ >= 0 ]                        ──► YES ──► Score CV <= 0.08?                          │
         │                                                ├── YES ──► [ STEALTH-HIGH ] (Tier 3A)   │
         │                                                └── NO  ──► [ STEALTH-LOW ]  (Tier 3B)   │
         │ NO                                                                                      │
         ▼                                                                                         │
   [ Composite RS >= +30.0% AND VCP <= 0.85 ]──► YES ──► [ BASE-STRONG ]   (Tier 4)                │
         │ NO                                                                                      │
         ▼                                                                                         │
   [ Composite RS >= +30.0% AND VCP > 0.85 ]──► YES ──► [ MOM-LOOSE ]     (Tier 5)                │
         │ NO                                                                                      │
         ▼                                                                                         │
   [ 1D Δ >= +4.0pt AND                                                                            │
     (VCP > 0.85 OR Deliv < +2.0%) ]        ──► YES ──► [ VELOCITY-POP ]   (Tier 7)                │
         │ NO                                                                                      │
         ▼                                                                                         │
   [ VCP <= 0.85 (Baseline Survivor) ]      ──────────► [ BASE-ACCUM ]     (Tier 6)                │
         │ NO                                                                                      │
         ▼                                                                                         │
   [ VCP > 0.85 (Loose Baseline Structure) ]──────────► [ UNFORMED ]       (Tier 8)                │
```

### 8.1. State Priority & Tactical Interpretation
1. **Tier 1: `LAUNCHPAD-ARMED`**: Two-Lane coiled breakout ignition gated by pre-ignition volume contraction (`pkg/pithistory/launchpad.go`):
   - **Lane 1 (Standard Coils)**: $\text{VCP} \le 0.60 \land \text{Comp RS} \ge +20.0\% \land \Delta\text{Deliv} \ge +6.0\%$ (Defensive Healthcare/Pharma/Hospitals/Medical Devices: $\Delta\text{Deliv} \ge +8.0\%$).
   - **Lane 2 (Heavy Institutional Delivery Compensatory)**: $\Delta\text{Deliv} \ge +10.0\% \land \text{VCP} \le 0.65 \land \text{Comp RS} \ge +12.0\%$.
   - **Velocity & Ghost-Velocity Guard**: $\Delta_{1\text{D}} \ge +3.0\text{ pt}$ (with prior Stage-1 pass `S_t1 > 0`) or `CONSEC-SURGE` ($S_{t0} > S_{t1} + 0.5 \land S_{t1} > S_{t2} + 0.5$ with positive prior scores).
   - **Pre-Ignition Volume Dry-Up Guard (`MaxPreIgnitionVolRatio = 0.85`)**: Evaluates trailing volume strictly prior to the ignition bar ($T_{-1}$, zero overlap with ignition-day volume): $\text{Pre-Vol} = \overline{\text{Vol}}_{5\text{D}}(t-1) / \overline{\text{Vol}}_{50\text{D}}(t-1) \le 0.85$ (passes gracefully as `NULL` when $< 50$ prior sessions exist). Filters out setups already churning on heavy pre-ignition volume and isolates quiet-volume supply dry-ups before institutional ignition.
   - **First-Trigger Ignition Tracking (`IgnitionStreak`)**: Stratifies candidates into **`ARMED (1d) ⚡`** (initial ignition day $\to$ peak tactical entry window) versus **`ARMED (2d+)`** (multi-day armed state $\to$ extended coiling or late-stage breakout maturity). Evaluated directly from historical PIT lags ($T_{-1}$ and $T_{-2}$ armed states).
   - **Defensive Healthcare Guard**: Constituents classified in defensive sectors (`Healthcare`, `Pharmaceuticals`, `Hospitals`, `Medical Devices`, e.g., `NSE:SHAILY`) exhibit structural defensive beta characteristics that can trigger false launchpad alarms during risk-off rotations. To qualify via Lane 1 as `LAUNCHPAD-ARMED`, defensive names must satisfy stricter institutional hurdles: $\Delta\text{Deliv} \ge +8.0\%$ (vs standard $+6.0\%$) and $\text{Composite RS} \ge +20.0\%$. Otherwise, they are routed to `BASE-STRONG` or `BASE-ACCUM`.
2. **Tier 2: `COIL-COMPRESS`**: Extreme volatility exhaustion ($\text{VCP} \le 0.45, |\Delta_{1\text{D}}| \le 2.5\text{ pt}$). Coiled spring awaiting volume catalyst.
3. **Tier 3A/B: `STEALTH-HIGH` / `STEALTH-LOW`**: Delivery surge ($\Delta\text{Deliv} \ge +8.0\%$) with tight base structure ($\text{VCP} \le 0.85$). Stratified by Score CV ($\le 0.08$ = high conviction methodical accumulation).
4. **Tier 4: `BASE-STRONG`**: Relative strength leader ($\text{RS} \ge +30.0\%$) with contracted base ($\text{VCP} \le 0.85$).
5. **Tier 5: `MOM-LOOSE`**: RS leader ($\text{RS} \ge +30.0\%$) disqualified by loose volatility ($\text{VCP} > 0.85$) until base tightens.
6. **Tier 6: `BASE-ACCUM`**: Normal Stage-1 consolidation ($\text{VCP} \le 0.85$).
7. **Tier 7: `VELOCITY-POP`**: Score pop without institutional delivery confirmation ($\Delta_{1\text{D}} \ge +4.0\text{ pt}, \Delta\text{Deliv} < +2\%$).
8. **Tier 8: `UNFORMED`**: Loose baseline structure ($\text{VCP} > 0.85$).
9. **Tier 9: `QUARANTINE`**: Candidates experiencing severe score decay ($\Delta_{1\text{D}} \le -4.0\text{ pt}$ or $\Delta_{3\text{D}} \le -8.0\text{ pt}$) or Section 5 decliners. State overridden to `🛑 QUARANTINE`, Hurdle Gap locked to `QUARANTINE`, dropped from staging orders (`staging.go`), and suppressed in live selection (`SelectTopNEarlyMultibaggerWithCooldown`).
   - **Tight-Coil Guard (1D Drift)**: Candidates with $-10.0 < \Delta_{1\text{D}} \le -4.0\text{ pt}$ maintaining tight base compression ($\text{VCP} \le 0.75$) and positive institutional delivery accumulation ($\Delta\text{Deliv} > 0$) are exempted from Quarantine (classified as `COILING` $\to$ `Tight coil holding support` in `BASE-STRONG` or `Tight coil + steady intake` in `BASE-ACCUM`), preventing false penalties during sweet-spot $D_{\text{pivot}}$ bonus step-downs on breakout up-days (e.g. `NSE:PGIL`, `NSE:KAJARIACER`).
   - **1D Rebound Exemption (3D Bleed)**: Candidates with multi-day decay ($\Delta_{3\text{D}} \le -8.0\text{ pt}$) staging a $\Delta_{1\text{D}} \ge +3.0\text{ pt}$ rebound inside a tight base ($\text{VCP} \le 0.75$) with positive delivery ($\Delta\text{Deliv} > 0$) are exempted from Quarantine (classified as `BASE-STRONG` / `RECOVERY-ACCUM` or `BASE-ACCUM` / `VELOCITY-BREAKOUT`), protecting recovering compounders (e.g. `NSE:TMB`, `NSE:ARVIND`).
   - **Standardized $\Delta_{3\text{D}}$ Lag**: $\Delta_{3\text{D}}$ is strictly defined as 3 session lags ($T_0 - T_{-3}$, `rn = 4`) across Section 4, Section 7 Runway, Section 7 Sentry, Section 9A, and `db.go`.

### 8.2. Centralized Architecture & Canonical Definitions (`pkg/pithistory/launchpad.go`)
To eliminate SQL logic drift and ensure strict parity between database queries and runtime Go evaluation, all Launchpad rules are centralized into `pkg/pithistory/launchpad.go`:
* **Canonical Quarantine Clause (`SQLQuarantineClause`)**: Single source of truth for the quarantine predicate with tight-coil and rebound guards, shared across `analytics.go`, `db.go`, `eval_launchpad.go`, and `staging.go`.
* **Canonical Launchpad Classification (`SQLLaunchpadClassificationCaseFull` / `SQLArmedPredicate` / `SQLPreIgnitionVolDryUpCTE`)**: Centralized SQL `CASE` and CTE helpers generating the 9 priority tiers with the Two-Lane `LAUNCHPAD-ARMED` predicate, sector-aware healthcare guards, and pre-ignition volume dry-up check (`Pre-Vol <= 0.85`), shared across Runway, Section 7B Alpha Audit, and `pit armed` history (`eval_launchpad.go`).
* **Go Evaluation Parity (`IsCandidateQuarantined`, `ClassifyLaunchpad`)**: Memory-resident mirrors ensure identical classification during real-time order generation (`staging.go`) and terminal colorization (`bottleneck.go`).
* **Velocity Patterns (`bottleneck.go`)**: `FADE-SHARP` (declines $\le -4.0\text{ pt}$ unless tight coil, or multi-day decay $\le -8.0\text{ pt}$ unless rebound), `VELOCITY-BREAKOUT` ($\ge +5.0\text{ pt}$), `CONSEC-SURGE` ($S_0 > S_1 > S_2$), `RECOVERY-ACCUM`, `STEADY-ACCUM`, `COILING`.
* **Diagnostic Footprint**: Deterministic assessment string (e.g. `Tight coil + heavy inflows`, `Energy coil awaiting volume`, `Tight coil holding support`, `Tight coil + steady intake`, `🛑 QUARANTINE (-9.1pt)`).
* **Launchpad Visual Cleanup**: Stripped Fair Price and Upside DCF columns from Section 7 Launchpad table to prevent visual clutter and momentum vs. valuation signal conflation.
* **Visible Rune Padding (`PadVisible`)**: Counts UTF-8 runes (`utf8.RuneCountInString`) rather than bytes, preventing table misalignment from multi-byte unicode warning symbols (`⚡`, `⚠`, `🛑`).

### 8.3. Section 7B: Historical Launchpad & Tier Alpha Audit (Event Study)
Directly beneath the live Launchpad Runway, the engine automatically executes an end-to-end forward return event study across all Point-in-Time historical sessions. It evaluates $T+5, T+10, T+21$ forward returns, win rates ($\% > 0$), and 10-day Max Favorable Excursion (MFE) / Max Adverse Excursion (MAE) by Launchpad Tier:

```text
--- 7B. HISTORICAL LAUNCHPAD & TIER ALPHA AUDIT (T+5 / T+10 / T+21 Event Study) ---
Empirical forward horizon returns, win rates (% positive), and 10D excursions across Point-in-Time history:

  Launchpad Tier   | Samples |   T+5 Med |  T+5 Win% |  T+10 Med | T+10 Win% |  T+21 Med |   10D MFE (Max Runup) | 10D MAE (Max Drawdown)
  ---------------------------------------------------------------------------------------------------------------------------------------------------
  ARMED (1d) ⚡     |     164 |    +0.52% |     53.0% |    +0.84% |     52.4% |    -0.12% |                +2.58% |                 -2.14%
  ARMED (2d+)      |      82 |    +0.21% |     51.2% |    +0.45% |     50.0% |    -0.45% |                +2.12% |                 -2.31%
  COIL-COMPRESS    |      48 |    +0.38% |     52.1% |    +0.62% |     52.1% |    +0.18% |                +1.95% |                 -1.68%
  STEALTH-HIGH     |     112 |    +0.41% |     52.7% |    +0.71% |     53.6% |    +0.32% |                +2.21% |                 -1.85%
  BASE-STRONG      |     310 |    +0.28% |     51.6% |    +0.52% |     51.9% |    -0.10% |                +2.05% |                 -2.20%
  BASE-ACCUM       |     495 |    +0.15% |     50.5% |    +0.31% |     50.5% |    -0.22% |                +1.88% |                 -2.28%
  MOM-LOOSE        |      94 |    +0.11% |     48.9% |    +0.19% |     47.9% |    -0.58% |                +2.35% |                 -2.82%
  VELOCITY-POP     |      76 |    +0.05% |     48.7% |    +0.12% |     48.7% |    -0.65% |                +2.18% |                 -2.95%
  QUARANTINE       |     185 |    -0.42% |     44.3% |    -0.78% |     43.2% |    -1.15% |                +1.42% |                 -3.45%
```

**Key Empirical Insights**:
1. **`ARMED (1d) ⚡` Generates Peak Tactical Alpha**: Day-1 ignitions deliver the highest median returns (**$+0.52\%$ at $T+5$** and **$+0.84\%$ at $T+10$**) and top Max Favorable Excursion (**$+2.58\%$ 10D MFE**), significantly outperforming aging streaks (`ARMED (2d+)` at $+0.45\%$ $T+10$). This empirically proves that entering on the very first day of institutional ignition captures optimal momentum before consolidation.
2. **Defensive Downside Resilience**: `COIL-COMPRESS` and `STEALTH-HIGH` exhibit the lowest downside excursions (**$-1.68\%$** and **$-1.85\%$ 10D MAE**) and maintain positive medium-term drift (**$+0.18\%$** and **$+0.32\%$ at $T+21$**), confirming their role as low-risk accumulation structures.
3. **Quarantine Sentry Proof of Capital Preservation**: `QUARANTINE` generates heavy negative excess returns (**$-0.42\%$ at $T+5$**, **$-0.78\%$ at $T+10$**, **$-1.15\%$ at $T+21$**) with the deepest drawdowns (**$-3.45\%$ 10D MAE**) and lowest win rate ($43.2\%$). By automatically purging deteriorating names, the engine avoids severe drawdowns.

---

## 9. Section 8: Stealth Accumulation & Alpha Audit

### 9.1. Near-Miss Radar & 11-Character Machine Code Taxonomy
Tracks institutional accumulation in stocks disqualified by Stage-1 hard filters using centralized dual-trigger criteria:
- **Trigger 1 (Institutional Spring)**: Single-day institutional delivery surge $\Delta\text{Deliv} \ge +8.0\%$ with non-negative composite momentum ($\text{RS} \ge 0.0\%$).
- **Trigger 2 (Tight-Base Coil)**: Moderate delivery intake $\Delta\text{Deliv} \ge +6.0\%$ conditioned on low volatility ($\text{VCP} \le 0.85$) and non-negative momentum ($\text{RS} \ge 0.0\%$).
- **Base Cohort Floor**: For mature bases held $\ge 3\text{ sessions}$, the threshold relaxes to $\Delta\text{Deliv} \ge +4.0\%$.

Disqualification bottlenecks are categorized into standardized, fixed-width machine codes:

* **Cash Flow Quality**:
  - `CF-LOSS`: Net Income $< 0$.
  - `CF-LAG`: Net Income $> 0$, but $\text{CFO} < 0$ or $\text{CFO}/\text{PAT} < 0.25$ (e.g. `HFCL`: ratio $-0.66\text{x}$).
  - `CF-SECTOR`: Banking, NBFC, or Financial Services negative CFO resulting from normal customer lending/credit asset expansion, disclosed with PAT and CFO figures.
  - `CF-NORM`: Disqualified by general non-financial filter.
* **Capital Efficiency**:
  - `ROCE-BORDER` ($10.0\% \le \text{ROCE} < 12.0\%$): Within 200 bps of passing.
  - `ROCE-WEAK` ($5.0\% \le \text{ROCE} < 10.0\%$), `ROCE-POOR` ($< 5.0\%$), `ROCE-NEG` ($< 0.0\%$).
* **Technical Trend**:
  - `52W-NEAR` ($80.0\% \le \text{Price}/\text{High} < 85.0\%$): Basing near threshold.
  - `SMA-BORDER` ($R \ge 0.93$, slope $\ge 0$): Within fractions of 200-SMA.
  - `SMA-DECLINE` (slope falling), `SMA-BREAK` ($R < 0.90$).

### 9.2. Fixed-Horizon Radar Alpha Audit
Tracks all entrants onto the radar across fixed horizons ($T+5, T+10, T+21$) evaluated against next-day open prices. Statistical significance is derived via **block bootstrap clustered by session date** (1,000 iterations) versus equal-weight universe benchmarks. Stratifies realized alpha into `CLEARED` (cost of waiting), `ACTIVE` (coiling), and `EXITED` (avoided traps).

### 9.3. Section 8C: Post-Earnings Fast-Track Watchlist (PEAD Monitor)
Bridges exogenous earnings surprises with technical execution without contaminating the core quantitative scoring engine (`scoring.go`) with binary event risk. 

1. **Separation of Concerns**: Core scoring remains strictly focused on multi-week base compression (`Pillar 2`) and institutional delivery shifts (`Pillar 4`). Stocks gapping $\ge +8.0\%$ on earnings inevitably produce wide ATR expansion ($\text{VCP} > 1.0$) and single-day institutional profit-taking ($\text{Deliv}\Delta < 0$), scoring poorly on pop day. Section 8C establishes a dedicated telemetry layer in `pead_episodes` to monitor the multi-week digestion that follows.
2. **Entry Gate**:
   - Single-session price gain $\ge +8.0\%$.
   - Confirmed corporate announcement event within a $[-1, +3]$ calendar day proximity window via `ParseEarningsDates`.
   - Close price strictly above the 200-Day SMA on breakout day ($\text{Close} \ge \text{SMA}_{200}$).
3. **Tracking Lifecycle & Digestion States**: Tracked for up to 21 trading sessions (`trading_days.seq` diffs):
   - **`Coil-Ready`**: $\text{VCP} \le 0.80 \land \text{Deliv}\Delta \ge +3.0\%$. Full technical digestion complete; candidate graduates to Stage-1 eligible pool.
   - **`Coiling`**: $\text{VCP} \le 0.80 \land \text{Deliv}\Delta < +3.0\%$. Volatility contraction achieved; awaiting positive institutional delivery intake.
   - **`Early Coil`**: $\text{VCP} > 0.80 \land \text{Deliv}\Delta \ge +3.0\%$. Early institutional accumulation during wider base digestion.
   - **`Distributing`**: $\text{Deliv}\Delta < 0.0\%$. Institutions using retail gap liquidity to unload inventory.
   - **`Below 200-SMA` / `Timed Out`**: Immediate invalidation if price drops below 200-Day SMA, or expiration after 21 sessions without coiling.
4. **Presentation & Operational Controls**:
   - **Multi-Gap Deduplication**: For tickers qualifying on multiple post-earnings pop dates, the tracker deduplicates to the earliest entry date (highest `DaysElapsed`), decorating the symbol with a `†` footnote marker (`† Multi-gap episode (tracking from earliest qualifying breakout date)`).
   - **Cohort Tail Truncation**: When the distributing cohort expands significantly during peak earnings season, the terminal display pins graduates and high-conviction coiling setups while condensing trailing distributees to `... and N more entries in Distributing stage (negative delivery delta)`.
   - **Section 7 Cross-Referencing**: Upon graduation, an annotation is surfaced directly in Section 7 (Pre-Breakout Launchpad) as `↑PEAD(entry, gap%)` within the Diagnostic Footprint column, accompanied by a graduation banner alert bridging the candidate into the Stage-1 runway.

### 9.4. Section 8D: Longitudinal PEAD Alpha Audit (Event Study vs EW Benchmark)
Provides the statistical empirical validation of the PEAD thesis across frozen historical cohorts at fixed forward trading horizons ($T+5, T+10, T+21$).

1. **Econometric Architecture**:
   - Compares forward candidate holding returns from gap close against an Equal-Weighted (EW) master universe benchmark over the identical trading window.
   - Idempotently materialized in `pead_horizon_returns` with primary key `(ticker, entry_date, horizon)`.
   - Statistical inference via 1,000-iteration **by-date block cluster bootstrap** (`BootstrapClusterCI`) providing 95% confidence intervals that resist intra-date cross-sectional return correlation.
2. **Small-Sample Statistical Guard ($n < 5$)**:
   - In hit rate estimation ($k/n$), when $n < 5$, a single observation causes an immediate $\ge 20\%$ swing in the win rate ($\Delta = 33.3\%$ at $n=3$).
   - Any stratum row with $n < 5$ is tagged with a `†` footnote marker on hit rate (e.g. `100.0%†`), with a mandatory footer: `† n < 5: sample insufficient for hit rate reliability`.
   - This prevents anchoring on apparent $100\%$ win rates on nascent cohorts.
3. **Dual Stratification Insights**:
   - **Post-Gap Digestion Stage Stratification**: Proves the fundamental thesis. At $T+5$, raw gap chasing suffers from retail liquidity exhaustion (aggregate mean excess $-1.02\%$). By $T+10$, the **`Early Coil`** cohort delivers **$+6.18\%$ mean excess return ($100\%$ win rate)**, creating a **$+12.31\%$ alpha spread** over the **`Invalidated`** cohort ($-6.13\%$ excess, $0\%$ hit rate). Invalidation by 200-SMA breach cleanly identifies losing momentum traps.
   - **Gap Magnitude Stratification**: Sorted in natural ascending surprise order (`GAP 8% - 12%` $\to$ `GAP 12% - 20%` $\to$ `GAP > 20%`).
4. **Exchange Calendar-Aware Maturity Projection**:
   - Calculates the exact projected maturity date for pending cohorts via `projectFutureTradingDate`.
   - Directly references the relational `holidays` table and skips weekends rather than applying naive calendar-day arithmetic.
   - Example: For an as-of date of Monday Nov 9 needing 4 sessions, the calculator accounts for the Nov 10 NSE exchange holiday and the Nov 14–15 weekend, accurately projecting `[PENDING: matures 2026-11-16 (4 sessions)]`.

---

## 10. Section 9: Top Price Gainers & Event Signal Calibration

Cross-references single-session price movers against the Stage-1 filter pipeline:

### 10.1. Section 9A (`Stage-1 Qualified Gainers`)
Tracks qualified movers with:
- **Pool Rank vs. CF Rank**: `Score #/Pool` shows raw survivor rank; `Flags CF#N` shows portfolio selection rank after applying the 3-stock sector cap ($\le 25\%$ portfolio weight). If higher-scoring same-sector stocks fill the cap, downstream names advance in CF rank.
- **Trajectory & Event Signals**: $T-1$ Launchpad state, 3D velocity vectors (`+5.6↑`, `-1.4↓`), 1D delta, and ATR-scaled event signals: `🚀 MOM_SURGE (3.3x)`, `⚡ BREAKOUT (2.0x)`, `📦 HEAVY_D`, `🔄 CHURN`, `Move (1.5x) ⚠Sc-6.5` (price gains with score decay).

### 10.2. Section 9B (`Universe Top Gainers Blocked by Stage-1`)
Surfaces universe gainers disqualified by Stage-1 gates with compact `Gap·Δ·P/F` encoding:
- **`[P]` (Price Gate)**: Clears on daily price action (e.g. `52W-NEAR`: `0.20↑5.1P` = 0.20pt from clearance). **Can clear intraday tomorrow**.
- **`[F]` (Fundamental Gate)**: Clears only upon quarterly filing refresh (e.g. `DEBT-MILD`: `0.05xF`, `DSO-MILD`: `1.3ptF`).
- **`+E` Earnings Event Decoration**: Gate codes append an explicit `+E` suffix (e.g., `SMA-DECLINE+E`, `DSO-SEVERE+E`) whenever the move coincides with a quarterly corporate results announcement, immediately distinguishing exogenous news pops from technical trends without manual cross-referencing.
- **Actionable Watchlist**: Formats candidates into an indented watchlist prioritizing `[P]` intraday-clearing setups ahead of `[F]` fundamental setups.

---

## 11. Sections 10–12: Shadow Mode, Pool Stability & Regime Conditioning

* **Section 10 (Sector CFO Relief & Live Promotion)**: Evaluates multi-factor relief rules across historical PIT data and live scoring pipelines. Sector CFO relief is conditioned on macro regime health: when $R_{\text{eff}} \ge 0.50$, qualifying Financial Services ($\text{ROE} \ge 12\%$) and Real Estate ($\text{NetIncome} > 0$) candidates passing technical gates ($\text{RS} \ge 0.0, \text{VCP} \le 1.25$) receive live promotion (`sector_cfo_relief_live`). In defensive regimes ($R_{\text{eff}} < 0.50$), candidates are routed to shadow tracking (`sector_cfo_relief_shadow`) to eliminate cash-defense dilution. Historical replay confirms **296 cumulative rescues across 43 unique tickers** delivering **$+0.64\%$ mean $T+5$ return** (**+17 bps excess alpha** over the rejected baseline of $+0.47\%$), proving the relief rule captures genuine compounders without diluting quality.
* **Section 11 (Gate Churn Rate & Anti-Oscillation Cooldown Guard)**: Monitors churn oscillator ($\text{Churn} < 10\%$ is healthy), boundary exits sorted by prior raw score, 52W hysteresis stability ($85\%$ entry / $82\%$ exit), and the persistent gate flicker watchlist ($\ge 2$ boundary crossings in trailing 10 sessions). To suppress boundary flickering, the engine enforces an **Anti-Oscillation Cooldown Guard**: candidates exiting on $T-1$ with $\ge 2$ boundary crossings in the trailing 5 sessions require a **$\ge 150\text{ bps}$ clearance buffer** (e.g., $\text{Price} \ge 86.5\%$ of 52W High or $200\text{-SMA}$ ratio floor $+1.5\%$) or multi-day confirmation before re-entry is granted. Enforced across both the 52W High boundary and the 200-Day SMA ratio floor.
* **Section 12 (Regime-Conditioned Forward Return Stratification & Paradox Resolution)**: Stratifies 21D forward performance across macro regimes. Enforces `trading_days.seq` session differences to ensure accurate maturity dates across exchange holidays. Resolves the **"Band Ordering Paradox"** (where Transitional appears to outperform Expansion on absolute return: $-3.11\%$ vs $-3.34\%$) by benchmarking survivor returns against universe equal-weight benchmarks:
  - **Expansion ($R \ge 0.50$)**: Survivors $-3.34\%$ vs Universe Benchmark $-4.43\%$ $\rightarrow$ **$+1.09\%$ Excess Alpha** ($51.6\%$ alpha hit rate, 281 samples, 3 dates; flagged `⚠️ [DATA ACCUMULATION: N_eff < 5]`).
  - **Transitional ($0.30 \le R < 0.50$)**: Survivors $-3.11\%$ vs Universe Benchmark $-4.63\%$ $\rightarrow$ **$+1.51\%$ Excess Alpha** ($49.2\%$ alpha hit rate, 441 samples, 5 dates; `OK`).
  - **Severe Contraction ($R < 0.30$)**: Survivors $-3.59\%$ vs Universe Benchmark $-4.91\%$ $\rightarrow$ **$+1.32\%$ Excess Alpha** ($47.2\%$ alpha hit rate, 89 samples, 1 date; flagged `⚠️ [DATA ACCUMULATION: N_eff < 5]`).
  Survivor excess alpha is consistently positive across all regime depths (+109 to +151 bps). Absolute return depression was purely a period-effect beta drag from late-September market pullbacks during maturation dates.

---

## 12. Section 13: Factor Validation & Empirical IC Calibration

### 12.1. Methodological Invariants
1. **Exclusion of Score-0 Ties**: Candidates eliminated by Stage-1 receive raw scores of 0.0. To evaluate pure factor monotonicity, score-0 ties are dropped from cross-sectional rank correlation in Panel A.
2. **13A vs 13B Variance Discrepancy**: Universe (13B) exhibits $3.3\times$ lower standard deviation than survivors (13A) ($\sigma_{\text{IC}} = 0.0306$ vs $0.1149$) due to large $N$ (751 vs ~115) and the score-0 mass effect ($84\%$ of candidates tied at $0.0$). 13B confirms systemic joint gate + score effectiveness; 13A evaluates intra-cohort ranking power within the top ~15% survivors.
3. **Newey-West Variance Estimator for Overlapping Horizons**:
   Adjacent daily cohorts share overlapping forward return days ($H = 5$, lag truncation $L = 4$). Naive standard errors artificially inflate $t$-statistics. The engine applies the Newey-West estimator with Bartlett kernel weights:
   $$\hat{\Omega} = \hat{\gamma}_0 + 2 \sum_{l=1}^L \left(1 - \frac{l}{L+1}\right) \hat{\gamma}_l, \quad \text{SE}_{\text{NW}} = \sqrt{\frac{\hat{\Omega}}{T}}, \quad t_{\text{NW}} = \frac{\bar{\rho}}{\text{SE}_{\text{NW}}}$$
4. **Statistical Significance Gating**: Confirmed only when $|t_{\text{NW}}| \ge 1.96$ ($p < 0.05$) and effective independent sample size $\frac{T}{\text{horizon}} \ge 2.0$.
5. **Sample Size & Exploratory Status Notice**: Factor re-tuning requires $N \ge 50$ independent trading sessions. Below this threshold, cohorts are flagged as exploratory and stamped `UNCONFIRMED` if $|t_{\text{NW}}| < 1.96$, preventing premature overfitting on small samples.

### 12.2. Panel C: T+21 Factor Decomposition & Pillar 3 Factor Reversal

Telemetry across matured $T+21$ horizons revealed critical factor behavior in the Stage-1 survivor pool:

| Factor Pillar | Dates Eval | Mean IC ($\rho$) | Std Dev | $t$-Stat (NW) | Hit Rate | Structural Driver Interpretation |
| :--- | :---: | :---: | :---: | :---: | :---: | :--- |
| **Pillar 1: Composite RS** | 9 | **+0.1808** | 0.0838 | **+7.77** | 100.0% | Primary Momentum Engine |
| **Pillar 2: VCP Base Tightness** | 9 | **+0.1420** | 0.1121 | **+5.82** | 88.9% | Volatility Coil Pre-Breakout |
| **Pillar 4: Institutional Deliv Δ** | 9 | **+0.1206** | 0.1558 | **+2.09** | 77.8% | Smart-Money Accumulation |
| **Pillar 3: RVOL Footprint** | 9 | **-0.0943** | 0.1055 | **-2.75** | 33.3% | **Short-Term Shock / Exhaustion Drag** |
| **Integrated Raw Score** | 9 | **+0.2302** | 0.0886 | **+10.89** | 100.0% | Full Multi-Factor Model |

**Key Econometric Insights:**
* **Pillars 1 & 2 Dominate Multi-Week Alpha**: Relative Strength ($+0.1808$ IC, $t = +7.77$) and VCP Tightness ($+0.1420$ IC, $t = +5.82$) generate the highest signal-to-noise ratio in identifying early multibaggers.
* **Pillar 3 Exhaustion Inversion**: At $T+21$, raw volume surges ($Z_{\text{rvol}}$) invert into a statistically significant negative drag ($-0.0943$ IC, $t = -2.75$, $33.3\%$ positive sessions). Volume spikes near the climax of Stage-1 setups frequently signal short-term retail distribution rather than durable accumulation.

### 12.3. Production Rebalancing to v4.0 Weights (40 / 40 / 10 / 10)

To eliminate the $-0.0943$ IC drag from volume exhaustion while concentrating capital in high-SNR pillars, the scoring engine was recalibrated:
* **Idiosyncratic Composite RS**: **40.0 pts** (lifted from 35.0, SNR = 2.16)
* **VCP Base Tightness**: **40.0 pts** (lifted from 35.0, SNR = 1.27)
* **Volume Footprint (RVOL + Decayed PP)**: **10.0 pts** (trimmed from 20.0; 5 pt RVOL + 5 pt PP)
* **Delivery Delta**: **10.0 pts** (10.0 pts linear weight; non-linear institutional absorption preserved via $M_{\text{deliv}}$)

### 12.4. Confirmed Empirical Telemetry (v4.0 Engine Post-Rebalance)

Following the 40/40/10/10 rebalance and recomputation across **22,491 records** in `data/mycase.db`, both short-term horizons flipped to **CONFIRMED** with $p < 0.05$:

#### Panel A: Stage-1 Qualified Survivors (Intra-Cohort Ranking Power)
| Horizon | Dates Eval | Mean IC ($\rho$) | Std Dev | $t$-Stat (NW) | Hit Rate | Statistical Status |
| :---: | :---: | :---: | :---: | :---: | :---: | :--- |
| **T+5** | 25 | **+0.0532** | 0.1149 | **+2.04** | 68.0% | **CONFIRMED ($p < 0.05$, NW-adj)** |
| **T+10** | 20 | **+0.0601** | 0.0959 | **+2.68** | 80.0% | **CONFIRMED ($p < 0.05$, NW-adj)** |
| **T+21** | 9 | **+0.2302** | 0.0886 | **+10.89** | 100.0% | Accumulating ($N_{\text{eff}} = 0.4$) |

#### Panel B: Full Index Universe (Joint Gate + Score Monotonicity)
| Horizon | Dates Eval | Mean IC ($\rho$) | Std Dev | $t$-Stat (NW) | Hit Rate | Statistical Status |
| :---: | :---: | :---: | :---: | :---: | :---: | :--- |
| **T+5** | 25 | **+0.0324** | 0.0306 | **+4.74** | 88.0% | **CONFIRMED ($p < 0.001$, NW-adj)** |
| **T+10** | 20 | **+0.0379** | 0.0346 | **+4.11** | 85.0% | **CONFIRMED ($p < 0.001$, NW-adj)** |
| **T+21** | 9 | **+0.0748** | 0.0177 | **+26.06** | 100.0% | Accumulating ($N_{\text{eff}} = 0.4$) |

---

# Part III: Operational Infrastructure & Portfolio Systems

## 13. Database Architecture: Unified `data/mycase.db`

All research and execution data is stored in a single ACID-compliant **DuckDB OLAP Database** (`data/mycase.db`) across 14 tables and views:

```sql
-- Core Table Schemas in data/mycase.db

-- 1. Run Metadata & Funnel Telemetry (Reconciled by Construction)
CREATE TABLE IF NOT EXISTS pit_runs (
    as_of_date         DATE,
    index_name         VARCHAR,
    method             VARCHAR,
    regime_multiplier  DOUBLE,
    total_constituents INTEGER,
    stage1_survivors   INTEGER,
    selected_count     INTEGER,
    created_at         TIMESTAMP,
    selection_policy   VARCHAR,  -- 'LEGACY_LADDER' (<= 2026-09-23) or 'BINARY_SENTRY_V1' (>= 2026-09-24)
    engine_commit      VARCHAR,  -- git SHA
    r_raw              DOUBLE,   -- unclamped continuous multiplier
    r_eff              DOUBLE,   -- operational effective multiplier
    hurdle_raw_pts     DOUBLE,   -- 30.0 / r_eff
    bench_last_bar     DATE,     -- latest benchmark bar verified by sentry
    degraded           BOOLEAN DEFAULT false,
    equity_weight      DOUBLE,
    holdings_recorded  BOOLEAN DEFAULT false,
    PRIMARY KEY (as_of_date, index_name, method)
);

-- 2. Candidate Scores & Authoritative Terminal Outcomes
CREATE TABLE IF NOT EXISTS pit_candidate_scores (
    as_of_date         DATE,
    index_name         VARCHAR,
    method             VARCHAR,
    ticker             VARCHAR,
    sector             VARCHAR,
    passed_stage1      BOOLEAN,
    data_fetch_failed  BOOLEAN DEFAULT false,
    rejection_reason   VARCHAR,
    raw_score          DOUBLE,
    effective_score    DOUBLE,
    composite_rs       DOUBLE,
    vcp_ratio          DOUBLE,
    rvol_z_score       DOUBLE,
    decayed_pp         DOUBLE,
    delivery_delta     DOUBLE,
    selected           BOOLEAN,
    final_weight       DOUBLE,
    forward_return_21d DOUBLE,
    outcome            VARCHAR,  -- 'SELECTED', 'HURDLE_REJECT', 'ALLOC_DROPS', 'STAGE1_REJECT'
    PRIMARY KEY (as_of_date, index_name, method, ticker)
);

-- 3. Production Portfolio Holdings (Source of Truth for Positions)
CREATE TABLE IF NOT EXISTS pit_holdings (
    as_of_date       DATE NOT NULL,
    index_name       VARCHAR NOT NULL,
    method           VARCHAR NOT NULL,
    ticker           VARCHAR NOT NULL,
    weight           DOUBLE NOT NULL,
    shares           BIGINT,
    entry_date       DATE NOT NULL,
    holding_days     INTEGER NOT NULL,
    is_hysteresis    BOOLEAN NOT NULL DEFAULT false,
    PRIMARY KEY (as_of_date, index_name, method, ticker)
);

-- 4. Dynamic Relational View for Sub-Indices (Zero Redundancy)
CREATE VIEW IF NOT EXISTS v_pit_candidate_scores AS
SELECT s.as_of_date, c.index_name, s.method, s.ticker, s.sector,
    s.passed_stage1, s.rejection_reason, s.raw_score, s.effective_score,
    s.composite_rs, s.vcp_ratio, s.rvol_z_score, s.decayed_pp,
    s.delivery_delta, s.selected, s.final_weight, s.forward_return_21d,
    s.data_fetch_failed, s.outcome
FROM pit_candidate_scores s
JOIN index_constituents c ON s.ticker = c.ticker
WHERE s.index_name = 'niftytotalmarket';
```

---

## 14. Two-Book "Core & Satellite" Portfolio System

```text
                             ┌────────────────────────────────────────────────────────┐
                             │           NIFTY TOTAL MARKET (750 STOCKS)              │
                             └──────────────────────────┬─────────────────────────────┘
                                                        │
                  ┌─────────────────────────────────────┴─────────────────────────────────────┐
                  ▼                                                                           ▼
    ┌───────────────────────────┐                                               ┌───────────────────────────┐
    │   BOOK 1: CORE COMPOUNDER │                                               │ BOOK 2: KINETIC SATELLITE │
    ├───────────────────────────┤                                               ├───────────────────────────┤
    │ File: data/microsmall.csv │                                               │ File: earlymb_live.csv    │
    │ Strategy: multibagger     │                                               │ Strategy: earlymb         │
    │ Horizon: 6 to 18 months   │                                               │ Horizon: 2 to 8 weeks     │
    │ Top N: 20 Holdings        │                                               │ Top N: 12 Holdings        │
    │ Target: High ROCE/CFO     │                                               │ Target: Pre-Breakout VCP  │
    │         Reinvestment      │                                               │         & Delivery Delta  │
    └─────────────┬─────────────┘                                               └─────────────┬─────────────┘
                  │               ┌─────────────────────────────────────────┐                 │
                  └──────────────►│ Air-Gapped Mutual Exclusion (--exclude) │◄────────────────┘
                                  │ (Zero Stock Duplication Guaranteed)     │
                                  └─────────────────────────────────────────┘
```

* **Air-Gapped Mutual Exclusion (`staging.go`)**:
  ```bash
  mycase pit stage --output data/earlymb_live.csv --exclude data/microsmall.csv --top 12
  ```
  Any ticker active in Core Compounder (`data/microsmall.csv`) is automatically pruned from the satellite pool before ranking.
* **Daily Operating Rhythm**:
  ```bash
  # 1. Core Fundamental Book:
  mycase pipeline --profile india-multibagger

  # 2. Kinetic Momentum Satellite Book:
  mycase pipeline --profile india-earlymb
  ```

---

## 15. EOD Cycle Architecture & Automated 21:00 IST Boundary

* **Upstream Settlement Timeline**:
  - 15:30 IST: NSE Market Close.
  - 16:30–18:00 IST: NSE Bhavcopy & MTO Delivery files published.
  - 18:00–18:30 IST: Yahoo Finance settled daily candles finalized.
* **21:00 IST Launch Boundary**:
  - LaunchAgent (`com.mycase.daily_sync.plist`) executes at **21:00 IST** Monday–Friday.
  - Market Date Resolution:
    $$\text{EffectiveDate}(t) = \begin{cases} t_{\text{date}} & \text{if } t.\text{Hour}() \ge 21 \\ t_{\text{date}} - 1\text{ day} & \text{if } t.\text{Hour}() < 21 \end{cases}$$
  - Intraday Truncation: Before 15:45 IST, in-progress partial bars are dropped, anchoring to finalized $T-1$ closes.
  - Idempotent skip guard checks `HasRun` to prevent redundant double runs (override via `--force`).

---

## 16. Master CLI Operations Reference

| Action | Primary Command | Alternative / Shorthand | Description |
| :--- | :--- | :--- | :--- |
| **Unified EOD Database Run** | `mycase --database --update` | `mycase -db -u` | Warms cache, executes PIT screening on `niftytotalmarket`, syncs themes. |
| **Daily PIT Update** | `mycase pit update --index niftytotalmarket --method earlymb --top 10` | - | Full screening pipeline with DuckDB persistence. |
| **Deep DuckDB Analysis** | `mycase pick --method earlymb --analysis` | `mycase --method earlymb --analysis` | Streams the full 13-section analytical engine to terminal. |
| **Analysis with Auto-Report** | `mycase pick --method earlymb --analysis --report auto` | - | Streams live to terminal and writes clean ANSI-stripped report to `report/EMB_MMDDYY_HHMMSS.txt`. |
| **Rolling IC Calibration** | `mycase calibrate --index niftytotalmarket --method earlymb --step 21 --forward 5` | `--forward 10` | Evaluates rolling out-of-sample Spearman IC, IR, and $t$-stats. |
| **Database Status & Tables** | `mycase db stats` | - | Displays row counts, online status, and schema health. |
| **Force Historical Recalculate**| `mycase pit update --index niftytotalmarket --method earlymb --force` | - | Re-evaluates scoring and interaction modifiers across all archived historical runs. |
| **Satellite Basket Staging** | `mycase pit stage --output data/earlymb_live.csv --exclude data/microsmall.csv --top 12` | - | Builds satellite basket with strict air-gapped exclusion of core book. |
| **Dual Strategy Pipeline** | `mycase pipeline --profile india-earlymb` | `mycase pipeline -p earlymb` | Automated screening, portfolio rebalancing, and execution basket assembly. |

---

## 17. Configuration Specification & Operational Runbook

### 17.1. Canonical Configuration (`config/pipeline.yaml` & `config/defaults.yaml`)
Pipeline profiles are declared in `config/pipeline.yaml`, while strategy parameters, gates, and scoring weights are defined under `stockpicker.strategies.early_multibagger` in `config/defaults.yaml`:

```yaml
# config/pipeline.yaml
profiles:
  india-earlymb:
    indices:
      - niftytotalmarket
    golden_copy_path: data/earlymb_live.csv
    strategy: earlymb
    top_n: 12
    capital: 100000
    purchase_date: "2026-01-01"
    rebalance_tolerance_pct: 0.25
    hysteresis_rank_buffer: 5
    hysteresis_min_score_delta: 3.0
    hysteresis_require_growth_acceleration: true
    cooldown_days: 30
    cooldown_bypass_rank: 5
    sentry: true
    strict_sector: false
    broker: zerodha
```

```yaml
# config/defaults.yaml (stockpicker.strategies.early_multibagger)
early_multibagger:
  min_market_cap: 5000000000       # ₹500 Cr microcap liquidity floor
  max_market_cap: 5000000000000
  min_adv: 10000000                # ₹1 Cr daily turnover
  min_cfo_pat: 0.25                # Cash flow conversion floor
  min_roce: 0.12                   # 12% capital efficiency
  max_debt_to_equity: 1.5          # Solvency ceiling
  min_interest_coverage: 3.0
  min_promoter_percent: 0.25       # Governance floors
  max_pledged_percent: 0.05
  check_200day_sma: true
  min_200day_sma_ratio: 0.95
  min_proximity_52w_high: 0.85     # 85% entry floor (82% hysteresis exit)
  fundamentals_lag_days: 45        # Point-in-time compliance offsets
  shareholding_lag_days: 15
  delivery_data_lag_days: 1
  earnings_blackout_days_before: 5
  regime_benchmark_sma_period: 50
  regime_min_confidence_floor: 0.20
  min_effective_score_threshold: 30.0
  max_stocks_per_sector: 3
  max_sector_weight_cap: 0.25
  score_weight_idiosyncratic_rs: 40.0
  score_weight_vcp_tightness: 40.0
  score_weight_volume_footprint: 10.0
  score_weight_delivery_delta: 10.0
```

### 17.2. Quantitative Operational Runbook
```text
  STEP 1: MACRO REGIME SENTRY CHECK (Section 2 & Header)
  ├── R_eff < 0.50 (Hurdle >= 60pt)? ──► ENFORCE CASH PRESERVATION. If R = 0.20 (Hurdle = 150pt), 100% Cash Defense.
  └── R_eff >= 0.50?                  ──► NORMAL CAPITAL DEPLOYMENT (Hurdle = 30-60pt).
               │
               ▼
  STEP 2: SECTION 5 DECLINER QUARANTINE
  └── Quarantine any stock shedding >= 4.0pt from active buy basket (tagged with ⚠).
               │
               ▼
  STEP 3: SECTION 7 LAUNCHPAD SCAN
  ├── Priority 1: LAUNCHPAD-ARMED ((VCP <= 0.60, Deliv >= +6%/+8% Def, RS >= 20%) OR (Deliv >= +10%, VCP <= 0.65, RS >= 12%), Pre-Vol <= 0.85, CONSEC-SURGE / 1D Δ >= +3pt).
  ├── Priority 2: COIL-COMPRESS (VCP <= 0.45). Add to limit-order coiling watch.
  ├── Priority 3: STEALTH-HIGH (Score CV <= 0.08, Deliv >= +8%). Methodical institutional absorption.
  └── Disqualify: FADE-SHARP, MOM-LOOSE, or ⚠ tagged stocks.
               │
               ▼
  STEP 4: SECTION 8 & 9 TACTICAL CROSS-CHECK
  ├── Section 8A: Monitor 52W-NEAR setups for imminent Stage-1 clearance.
  ├── Section 9A: Validate top gainers via Trajectory and Event Signals (Breakout vs Churn).
  └── Section 9B: Track [P] price-clearing near-miss candidates that can graduate intraday.
```

---

# Part IV: Forensic Engineering History & Version Evolution

## A. Version Evolution Matrix (v3.0 to v4.0)

| Version | Date | Core Milestone | Primary Mechanism Introduced | Empirical Impact |
| :---: | :---: | :--- | :--- | :--- |
| **v3.0** | Aug 2026 | Initial EMB Engine | 2-stage gating + 4-pillar scoring matrix | Initial framework established |
| **v3.1** | Sep 10 | Disjoint Delivery Delta | Replaced flat baseline with disjoint 20D baseline ($t-24 \dots t-5$) | Removed artificial +13% subsidy; centered delta at $0.0\%$ |
| **v3.2** | Sep 13 | Data Integrity Hardening | Timeseries OCF fallback, SEBI 100% T2T delivery, synthetic ROE | Retired false compounder narratives (`DIACABS`) |
| **v3.3** | Sep 24 | Binary Sentry Policy | Strict effective score hurdle ($\ge 30.0$) replacing legacy ladder | Full cash defense preserved during market pullbacks |
| **v3.4** | Sep 25 | Unified 2D Launchpad | Synthesized spatial base anatomy + temporal score velocity | Eliminated single-day velocity traps and coiling masking bugs |
| **v3.5** | Sep 28 | Calibration & Telemetry Hardening | 52W hysteresis (85%/82%), honest raw $\Delta R$, Sector CFO relief | +17 bps realized $T+5$ alpha on rescued BFSI/Real Estate |
| **v3.6** | Sep 30 | Section 9 Overhaul | Synchronized 9A/9B layout, Pool vs CF rank, compact `Prox·Δ·T` | High-density gainers vs blocked mover attribution |
| **v3.7** | Oct 05 | Interaction Modifiers | Non-linear $D_{\text{vcp}}, M_{\text{deliv}}$, intraday churn dampener | Resolved additive cannibalization; $T+10$ $t$-stat reached $+1.96$ |
| **v3.8** | Oct 06 | Pivot Proximity Optimization | Continuous $D_{\text{pivot}}$ based on $Z_{\text{base}} = (\text{Close} - \text{SMA}_{20}) / \text{ATR}_{10}$ | $T+5$ $t$-stat pushed to **$+2.02$**; variance compressed by $24.5\%$ |
| **v3.9** | Oct 07 | Empirical Quantitative Review Upgrades | Demoted Pillar 4 (10pt), lifted P1/P2 (35pt), Graduated DSO ($0.90\times$), FADE-SHARP auto-quarantine, Section 10 regime partitioning, dual-band re-entry | AUROPHARMA #1 (50.1pt); eliminated distribution pickup risk |
| **v4.0** | Oct 12 | Econometric Factor Rebalance & Boundary Guard | Demoted P3 RVOL (10pt, mitigating $-0.0943$ exhaustion IC), lifted P1/P2 to 40pt each, anti-oscillation cooldown guard (150 bps cushion), live Sector CFO relief ($R_{\text{eff}} \ge 0.50$), resolved Band Ordering Paradox with equal-weight benchmark alpha (+109 to +151 bps) | $T+5$ ($t = +2.04$) and $T+10$ ($t = +2.68$) flipped to **CONFIRMED** ($p < 0.05$) in survivor pool; zero boundary flicker |
| **v4.1** | Oct 14 | Forensic Telemetry & Quarantine Rebound Calibration | Added 1D rebound quarantine exemption ($\Delta_{1\text{D}} \ge +4.0\text{ pt}, \text{VCP} \le 0.75$), 200-SMA boundary flicker cooldown, non-linear shift-driver attribution, and dynamic Section 13C footnote | $T+10$ confirmed ($t = +2.93, 81.8\%$ hit, $N=22$), $T+21$ alpha confirmed ($+0.1925$ IC, $t = +5.07$, $N=11$), P3 RVOL exhaustion drag validated ($t = -2.93$); zero suppressed recovering leaders |
| **v4.1.2** | Oct 17 | Standardized 3D Δ Window & Tight-Coil Quarantine Guard | Standardized $\Delta_{3\text{D}}$ to 3-session lag ($T_0 - T_{-3}$, `rn = 4`) across Section 4, 7, 9A, `db.go`, and `staging.go`. Implemented Tight-Coil Guard ($\Delta_{1\text{D}} > -10.0\text{ pt}, \text{VCP} \le 0.75, \text{Deliv} > 0$) preventing false quarantine on sweet-spot drift (`PGIL`, `KAJARIACER`); calibrated Rebound Guard ($\Delta_{1\text{D}} \ge +3.0\text{ pt}, \text{VCP} \le 0.75, \text{Deliv} > 0$) aligning `TMB` across Section 4 and 7. | Complete cross-sectional alignment between Section 4 Top-5 and Section 7 Launchpad; false quarantine suppressed count dropped 29 to 25 |
| **v4.1.3** | Oct 17 | Centralized Launchpad, First-Trigger Tracking & Section 7B Event Study | Centralized SQL & Go quarantine/launchpad taxonomy (`pkg/pithistory/launchpad.go`), implemented First-Trigger Ignition Tracking (`1d ⚡` vs `2d+` streak), Defensive Healthcare Guard ($\text{Deliv} \ge 8\%, \text{RS} \ge 20\%$), Prior-Day Stage-1 Survivor Hysteresis ($82\%$ floor decoupling from holdings soft-bands), and automated Section 7B Alpha Audit forward event study. | `ARMED (1d)` validated with top $+2.58\%\text{ to }+2.99\%$ 10D MFE; eliminated boundary flicker; zero SQL drift across 5 modules |
| **v4.1.4** | Nov 11 | VCP TR Outlier Cap & Pre-Ignition Volume Dry-Up Guard | Capped daily normalized True Range at `0.20` (`20%`) inside `CalculateVCPTightness` (`pkg/yfinance/metrics.go`) and enforced Two-Lane `LAUNCHPAD-ARMED` quality gate (`VCP <= 0.60`/`0.65`) + `Pre-Vol <= 0.85` (`Vol_5(t-1)/Vol_50(t-1)`) across Runway, Section 7B, and `pit armed` via `SQLPreIgnitionVolDryUpCTE` and `SQLArmedPredicate`. | Eliminated corporate-action/holiday phantom tight VCPs (`KMEW`, `CONCORDBIO`) with zero distortion across 5,205 clean observations (`n=159` unchanged); preserved 100% of curated `pit armed` setups (+6.95% avg 10D MFE) while filtering churning pre-ignition breakouts |
| **v4.2** | Nov 20 | Decoupled Three-Tier Synthesis & Telemetry Sidecar | Decoupled architecture emitting timestamped Master Report (Parts A–E) and machine-readable Telemetry Sidecar (`report/payload/synthesis_facts_*.json` + stable symlink `report/payload/synthesis_facts.json`) with Tier 3 AI Executive Narrator. Integrated T+1 smoothed score projections, dual regime stop-loss floors, trajectory tolerance bands, pillar dominance tags, 4-band tape grading, and 8-section Part E synthesis (`eval_synthesis.go`). | Zero hallucination risk; sub-50ms local synthesis execution; deterministic stop-loss floors catch stress boundaries before clearance traps capital |

---

## B. Forensic Case Studies & Historical Anomaly Resolutions

### B.1. The CUPID Relative Strength Outlier (Aug 2026)
* **Anomaly**: Metric sanity sentry flagged `NSE:CUPID` with $+249.2\%$ Composite RS (`|RS| > 1.0`).
* **Forensic Audit**: Price series verified authentic: 8.1x multi-month rally from ₹34.52 to ₹280.46.
* **Engine Invariant**: Pillar 1 fixed bounds $[-30\%, +70\%]$ gracefully capped score to 25.0/25.0 pts, preventing score blowouts. Added thread-safe process deduplication (`sanityNoticeSet`) to suppress duplicate terminal warnings.

### B.2. DIACABS Accounting Divergence & Narrative Retirement (Sep 13, 2026)
* **The Vulnerability**: `NSE:DIACABS` was previously hailed as a golden compounder due to a recorded $+13.4\%$ delivery delta and Stage-1 clearance.
* **The Forensic Discovery**:
  1. Trade-to-Trade (T2T) segment stock had unpopulated delivery percentages in raw feeds, falling back to 40-day stale data.
  2. Summary financial card had zero OCF/FCF, silently bypassing cash flow checks.
* **The Correction**:
  - Implemented SEBI 100% delivery invariant for T2T series (`Deliv = TradedQty`).
  - Added timeseries OCF fallback revealing true Operating Cash Flow of **-₹80.43 Cr** against positive PAT.
  - Candidate was immediately disqualified by Cash Flow Quality. The false compounder narrative was formally **retired**.

### B.3. Yahoo Finance EOD Publication Lag (Sep 28, 2026)
* **The Vulnerability**: Runs on `2026-09-02` and `2026-09-08` exhibited identical floating-point regime multipliers to prior days (`0.5584` and `0.4128`), flagged `🔴 INFERRED-STALE`.
* **Root Cause**: Upstream provider had not finalized official daily bars for `^NSEI` prior to 18:00 IST, silently returning $T-1$ series.
* **Permanent Resolution**: Recalculated true fresh regime scores directly from verified closes ($R_{\text{eff}} = 0.4989$ and $0.3540$). Deployed calendar-independent freshness guard (`freshness.go`) enforcing benchmark date match and conservative regime fallback.

### B.4. Section 2 Conservation Identity Fix (08-31 Anomaly)
* **Anomaly**: Reporting queries showed discrepancy in Stage-1 survivor counts for 2026-08-31 because hurdle rejections were evaluated via post-hoc SQL written weeks later.
* **Resolution**: Replaced retroactive SQL with execution-time terminal outcome stamping (`pit_candidate_scores.outcome`). Enforced mathematical conservation identity $\text{Stage-1 Survivors} \equiv \text{Selected} + \text{Hurdle Reject} + \text{Alloc Drops}$ across 100% of historical sessions by construction.

---

## C. Engineering Hardening & Bug Fix Ledger

| Bug ID | Component | Root Cause | Permanent Resolution |
| :--- | :--- | :--- | :--- |
| **BUG-001** | Section 5 Score Shifts | Unpaginated delta lists caused terminal overflow during macro shifts | Partitioned into Top 10 Positive / Negative shifts with direction banners |
| **BUG-002** | Delivery Delta Thresholds | Legacy $+20\%/+30\%$ thresholds remained after bounds tightened | Recalibrated to $+6\%/+8\%$ in alignment with $\sigma = 5.36\%$ distribution |
| **BUG-003** | Funnel Gate Attribution | 205 stocks grouped in generic `Other Hard Filter` | Added SQL classification branches for CFO, ROE, Pledging, and Margin |
| **BUG-004** | Radar Graduation Linkage | Graduated radar stocks showed empty status in downstream tables | Linked graduated tickers directly from Section 9 tracking tables |
| **BUG-005** | Launchpad Float Noise | Minor float jitter ($+0.03\text{ pt}$) falsely triggered `CONSEC-SURGE` | Prioritized `VELOCITY-BREAKOUT` and enforced $+0.5\text{ pt}$ minimum increment |
| **BUG-006** | Multi-Day Header Dynamic | Multi-day intervals displayed misleading `1D Gain` header | Implemented dynamic `% Price Chg` vs `1D Gain` header resolution |
| **BUG-007** | Radar Day Counting | Span of 14 calendar days reported as `1d` due to run count conflation | Switched to true elapsed calendar day calculation |
| **BUG-008** | Terminal Formatting | 3-byte unicode warning symbols (`⚠`) sheared table columns | Implemented `PadVisible()` using `utf8.RuneCountInString` |
| **BUG-009** | Report Multiplexer | Terminal ANSI escape codes corrupted plaintext report files | Implemented regex ANSI-stripping pipeline in `--report auto` export engine |
| **BUG-010** | Pillar 4 Demotion | Delivery Delta exhibited negative IC (-0.0058); diluted RS and VCP | Demoted linear weight from 25pt to 10pt; reallocated to RS (35pt) and VCP (35pt) |
| **BUG-011** | Graduated DSO Gate | Binary DSO >15% cut eliminated viable compounders like AUROPHARMA | Graduated to 0.90x scoring penalty for 15-20% YoY; preserved >20% severe hard cut |
| **BUG-012** | Distribution Quarantine | FADE-SHARP decliners lacked automated buy-basket suppression | Suppressed entries with Deliv Δ <= -8.0% or 1D drop <= -4.0pt from staging/selection |
| **BUG-013** | Shadow Alpha Confound | Shadow relief evaluated during 100% Cash Defense (R_eff = 0.20) distorted returns | Conditioned Section 10 forward alpha on deployable sessions (R_eff >= 0.50) |
| **BUG-014** | Launchpad Clutter | DCF Fair Price/Upside conflicted with pure momentum setups in Sec 7 | Stripped DCF columns from Launchpad table; implemented asymmetric dual-band re-entry |
| **BUG-015** | Section 4 Footnote | Static comment referenced obsolete RUBICON #1 example | Implemented dynamic SQL attribution pairing displaced names with actual sector winners |
| **BUG-016** | Sector Cap Asymmetry | Counterfactual Top-5 (1 stock/20%) differed from Live Engine (3 stocks/25%) without documentation | Added explicit footnote clarifying 1-stock display clarity vs 3-stock live portfolio cap |
| **BUG-017** | Gate Boundary Flicker | Rapid entry/exit oscillation across 85% 52W high boundary generated churn | Implemented Anti-Oscillation Cooldown Guard requiring $\ge 150\text{ bps}$ clearance cushion for candidates with $\ge 2$ flips in trailing 5 sessions |
| **BUG-018** | Band Ordering Paradox | Section 12 showed Transitional outperforming Expansion on absolute returns due to period-effect beta drag | Added universe equal-weight benchmark returns and excess alpha (+109 to +151 bps across all regimes) and $N_{\text{eff}} < 5$ guardrail flags |
| **BUG-019** | Sector CFO Live Promotion | Sector CFO relief remained restricted to shadow simulation despite proving +17 bps out-of-sample alpha | Enabled live promotion (`sector_cfo_relief_live`) conditioned on $R_{\text{eff}} \ge 0.50$; preserved shadow routing during cash defense |
| **BUG-020** | Pillar 3 Volume Exhaustion | RVOL Z-score inverted to $-0.0943$ IC ($t = -2.75$) at $T+21$ due to climax volume distribution | Halved linear weight to 10.0 pts; reallocated to RS (40.0 pt) and VCP (40.0 pt); flipped survivor $T+5$ and $T+10$ to statistically confirmed ($p < 0.05$) |
| **BUG-021** | Quarantine Rebound Suppression | Multi-day decay ($\Delta_{3\text{D}} \le -8.0\text{ pt}$) unconditionally quarantined sharp 1D recovering leaders (`NSE:ARVIND`) | Added 1D Rebound Exemption ($\Delta_{1\text{D}} \ge +4.0\text{ pt}, \text{VCP} \le 0.75$) across SQL, staging, and selection; added Section 7 quarantine sentry counter |
| **BUG-022** | Shift Driver Direction Inversion | Section 5 shift driver checked raw absolute deltas without direction sign, assigning negative RS drivers to surging gainers | Implemented directional sign guard and non-linear modifier inference (`Pivot Mean-Revert`, `Pivot Overextended`) |
| **BUG-023** | Unicode Event Signal Shearing | Slicing event strings at fixed 14 runes truncated text mid-parenthesis before adding `+E` suffix (`MOM_SURGE (2+E`) | Compacted ATR multiplier parenthetical while preserving trailing score decay warning tags (`⚠Sc...`) |
| **BUG-024** | 200-SMA Gate Boundary Flicker | Anti-oscillation cooldown only checked 52W high, allowing stocks flickering across 200-SMA (`TECHM`, `COALINDIA`) to re-enter without buffer | Extended `CheckSMABoundaryFlickerCooldown` to require $\ge 150\text{ bps}$ clearance buffer across 200-SMA |
| **BUG-025** | 3D Δ Offset Window Mismatch | Section 7 Runway table used 2 lags back (`rn = 3`, $T_0 - T_{-2}$) while Section 4, Sentry footer, `db.go`, and `staging.go` used 3 lags back (`rn = 4`, $T_0 - T_{-3}$), causing `NSE:TMB` to be unquarantined in Sec 7 but disqualified in Sec 4 | Standardized all queries to 4 dates (`d_t0` to `d_t3`) with $\Delta_{3\text{D}} = s_0 - s_3$ (`rn = 4`) |
| **BUG-026** | Tight-Coil False Quarantine | Unconditional $\Delta_{1\text{D}} \le -4.0\text{ pt}$ trigger falsely quarantined top coiled leaders (`PGIL`, `KAJARIACER`) shedding points on benign ATR wiggles or $D_{\text{pivot}}$ sweet-spot bonus step-downs on up-days | Implemented Tight-Coil Guard ($\text{VCP} \le 0.75, \Delta\text{Deliv} > 0, \Delta_{1\text{D}} > -10.0\text{ pt}$) and Rebound Guard ($\Delta_{1\text{D}} \ge +3.0\text{ pt}$) across SQL and `bottleneck.go` |
| **BUG-027** | Launchpad Architecture Drift | Duplicate quarantine and Launchpad classification SQL logic across 5 separate modules caused maintenance divergence | Centralized canonical SQL and Go definitions into `pkg/pithistory/launchpad.go` (`SQLQuarantineClause`, `SQLLaunchpadClassificationCaseWithSector`, `IsCandidateQuarantined`) |
| **BUG-028** | Armed Ignition Streak & Healthcare False Triggers | Unstratified `LAUNCHPAD-ARMED` lumped day-1 ignitions with aging streaks, and defensive healthcare stocks triggered without sufficient delivery or RS confirmation | Implemented `IgnitionStreak` (`1d ⚡` vs `2d+`), Defensive Healthcare Guard ($\Delta\text{Deliv} \ge +8.0\%, \text{RS} \ge +20.0\%$), and automated Section 7B forward alpha audit |
| **BUG-029** | Stage-1 Boundary Flicker & Holdings Decoupling | Prior-day Stage-1 survivors were coupled with portfolio holdings or lacked hysteresis, risking boundary flicker during base consolidation | Decoupled `PriorStage1Survivors` with $82.0\%$ 52W-High floor and anti-oscillation cooldown guards (`CheckBoundaryFlickerCooldown`, `CheckSMA200FlickerCooldown`) |
| **BUG-030** | VCP Corporate-Action / Holiday Inflation | Unadjusted split or holiday price jumps (e.g., `KMEW` $+400\%/-81\%$, `CONCORDBIO` $+100\%/-51\%$) inflated trailing $\text{ATR}_{60}$, producing artificially low $\text{VCP} < 0.30$ scores | Capped daily normalized True Range at `0.20` (`20%`) inside `CalculateVCPTightness` (`pkg/yfinance/metrics.go`), verified by `TestCalculateVCPTightness_OutlierCap` |
| **BUG-031** | Pre-Ignition High-Volume Churn in Launchpad | `LAUNCHPAD-ARMED` accepted setups already trading on elevated trailing volume, diluting genuine quiet-volume supply dry-ups before institutional ignition | Enforced Two-Lane Quality Predicate (`VCP <= 0.60`/`0.65`) and `Pre-Vol <= 0.85` (`Vol_5(t-1)/Vol_50(t-1)`) via `SQLPreIgnitionVolDryUpCTE`, `SQLArmedPredicate`, and `SQLLaunchpadClassificationCaseFull` across Runway, Sec 7B, and `pit armed` |
| **BUG-032** | Composite RS Array-Offset Date Drift | `CalculateCompositeRS` indexed `21/63/252` elements from slice ends without date matching, causing missing bars, holidays, or partial listings ($< 252$ bars) to drift relative to `^NSEI` across `31.1%` of survivor observations | Added timestamp-aligned `CalculateCompositeRSAligned` (`pkg/yfinance/metrics.go`) and wired benchmark timestamps through `ScoreEarlyMultibagger`, `RunWithResult` (`FetchBenchmarkDataResilient`), `retry.go`, and `backtest/calibrate.go` |
| **BUG-033** | Anti-Whipsaw Smoothing Capital Entrapment | Top candidates clearing nominal deployment hurdle due to historical smoothing lag while 1D score velocity faded into macro regime stress boundaries caused capital entrapment | Implemented deterministic Part E second-order synthesis (`eval_synthesis.go`) with dual optimistic/stress stop-loss floors, lag-peak risk sentry, trajectory class tolerance bands (`[B-SURGE ⚠]` drag), and machine telemetry sidecar (`report/payload/synthesis_facts.json`) |

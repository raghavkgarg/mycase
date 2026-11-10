# Research Report: Rolling Delivery Momentum (RDM_10) & Score Acceleration (ScoreAccel)

**Date:** 2026-11-10  
**Project:** `mycase` Quantitative Stock Selection Engine (`earlymb`)  
**Status:** **REJECTED FOR PRODUCTION SCORING — ARCHIVED FOR REGIME-STRATIFIED RESEARCH**  
**Author:** Quantitative Research & Architecture Team  

---

## 1. Executive Summary & Core Verdict

Between October and November 2026, an extensive quantitative study was conducted to evaluate two proposed model upgrades to the `earlymb` (Early Multibagger) quantitative stock selection engine:

1. **Rolling Delivery Momentum ($\text{RDM}_{10}$):** A 10-session rolling delivery accumulation ratio normalized against a tiered historical baseline (60-session / 20-session / fallback), intended to capture multi-week institutional accumulation and replace/augment the 1-day delivery delta in Pillar 4.
2. **Score Acceleration ($\text{ScoreAccel}$):** A standardized 5-day score velocity metric normalized by cross-sectional survivor pool dispersion, designed to identify candidates gaining relative momentum within compressed score distributions.

### Empirical Verdict: Unambiguous Rejection for Live Scoring

The empirical backtest across **86,201 delivery records**, **67,382 candidate score records**, and **28 daily cohorts** evaluated at the multi-week **T+21 session horizon** revealed clear, statistically significant negative findings:

| Model Factor / Cohort | Mean IC ($\rho$) | $t$-Statistic ($t_{\text{NW}}$) | Hit Rate | Statistical Status | Production Action |
| :--- | :---: | :---: | :---: | :--- | :--- |
| **Spot 1D Delivery Delta ($\Delta_{\text{deliv}}$)** (Stage-1 Survivors) | **$+0.0729$** | **$+2.89$** | **$78.6\%$** | **Statistically Significant Alpha** | **RETAIN AS 100% OF PILLAR 4** |
| **Raw $\text{RDM}_{10}$** (Stage-1 Survivors) | **$-0.0626$** | **$-1.61$** | **$35.7\%$** | Consistent Negative Drag | **PERMANENTLY DELETED FROM SCORING** |
| **80/20 VCP-Conditioned Blend** (Stage-1 Survivors) | $+0.0712$ | $+2.83$ | $75.0\%$ | Dilutes Spot Signal | **REVERTED TO PURE 1D DELIV** |
| **Near-Miss Rejects: Spot 1D Delivery** ($N \approx 75$) | **$+0.0575$** | **$+4.18$** | **$82.1\%$** | **Statistically Significant Catalyst** | **INTEGRATE INTO SECTION 8A/8B RADAR** |
| **Near-Miss Rejects: Raw $\text{RDM}_{10}$** ($N \approx 75$) | **$-0.0307$** | **$-2.11$** | **$28.6\%$** | **Statistically Significant Negative Drag** | **DO NOT USE IN NEAR-MISS GATING** |
| **Total Universe Rejects: Spot 1D Delivery** ($N \approx 625$) | **$+0.0396$** | **$+8.12$** | **$92.9\%$** | **Universal Alpha Across Indian Equities** | **VALIDATED ENGINE FOUNDATION** |
| **$\text{ScoreAccel}$ (Univariate)** (Stage-1 Survivors) | **$-0.0571$** | **$-6.15$** | **$10.7\%$** | **Severe Negative Momentum Exhaustion** | **PERMANENTLY SHELVED** |
| **$\text{ScoreAccel}$ (Residualized OLS)** (Stage-1 Survivors) | **$-0.0685$** | **$-3.85$** | **$21.4\%$** | Negative Incremental Alpha | **PERMANENTLY SHELVED** |

---

## 2. Theoretical Motivation: What We Set Out to Do

### 2.1 The Rolling Delivery Hypothesis ($\text{RDM}_{10}$)
In small- and micro-cap momentum trading, a frequent practitioner concern is that a discrete, 1-day delivery spike is "noisy"—subject to single-day settlement quirks, block transfers, or fleeting promotional spikes. 

The hypothesis proposed that calculating a 10-session rolling accumulation sum relative to a stock's historical baseline would measure *sustained institutional absorption*:

$$\text{RDM}_{10} = \text{GREATEST}\left(\text{LEAST}\left(\frac{\sum_{t-9}^{t} \text{NetDelivery}_i}{\text{BaselineDelivery}_i \times 10}, 3.0\right), 0.0\right)$$

Where the baseline denominator used a tiered historical window to handle young listings safely:
* **Primary Baseline ($\ge 60$ sessions):** $\text{Avg}_{60}(|\text{NetDelivery}|)$
* **Secondary Baseline ($20 \le N < 60$ sessions):** $\text{Avg}_{20}(|\text{NetDelivery}|)$
* **Fallback ($N < 20$ sessions):** Neutral scale factor of $1.0$ (i.e. raw ratio = $1.0$) with zero-denominator epsilon guard ($< 10^{-6}$).

### 2.2 The Score Acceleration Hypothesis ($\text{ScoreAccel}$)
During periods of market score compression (e.g. October 2026 market correction where the 90th percentile score compressed from $\sim 37 \to 19.1$), absolute scores cluster tightly. 

The hypothesis proposed measuring score velocity ($z$-score delta) across a 5-day window to detect stocks gaining relative velocity within the compressed survivor pool:

$$\text{ScoreAccel}_i^t = \frac{S_i^t - \bar{S}_i^{(t-5:t-1)}}{\sigma_{\text{pool}}^t}$$

Where $\sigma_{\text{pool}}^t = \max(\sigma_{\text{pool, raw}}^t, 1.0)$ enforced a regularized floor.

---

## 3. Engineering Implementation: How We Built It

The implementation adhered to strict test-driven development (TDD), pipeline decoupling, and high-performance database storage:

1. **Math Core & Boundary Tests (`pkg/yfinance`):**
   * Implemented `CalculateRDM10`, `GetRDM10`, `CalculatePoolSigma`, and `CalculateScoreAccel`.
   * Unit tests in `metrics_rdm_test.go` and `metrics_accel_test.go` locked down boundary switches (19 vs. 20 sessions, 59 vs. 60 sessions), zero-denominator protections, and $[0.0, 3.0]$ clamping invariants.
2. **DuckDB Database Layer (`pkg/cache`, `pkg/pithistory`):**
   * Added `delivery_series` table DDL and composite index `idx_pit_scores_cohort` on `(as_of_date, index_name, method, passed_stage1)`.
   * Aligned view `v_pit_candidate_scores` and updated `pit_candidate_scores` schema with `rdm_10`, `pillar4_blended`, `score_accel`, `score_5d_avg`, and `pool_sigma`.
3. **Batch Ingestion & PIT Backfill Pipeline (`pkg/pithistory/delivery_backfill.go`):**
   * Built `./dist/mycase pit backfill-rdm` to batch-ingest 805 cached NSE delivery JSON files.
   * Ingested **86,201 delivery records** and backfilled **67,382 candidate scores** and **8,432 Stage-1 survivor score accelerations** using vectorized SQL CTEs in under 70 milliseconds.
4. **Information Coefficient (IC) Diagnostic Harness (`pkg/pithistory/rank_ic.go`):**
   * Implemented Spearman Rank IC with Newey-West Bartlett kernel variance adjustments across overlapping multi-day horizons (T+5, T+10, T+21).
   * Implemented cross-sectional OLS regression to isolate residualized incremental alpha:
     $$\text{ScoreAccel}_i^t = \alpha^t + \beta^t S_i^t + \epsilon_i^t$$

---

## 4. Empirical Breakdown: Why Both Hypotheses Failed

### 4.1 The Microstructural Mechanism Behind the $\text{RDM}_{10}$ Failure
Why did a 10-session rolling delivery sum generate an IC of **$-0.0626$** in Stage-1 survivors and **$-0.0307$ ($t = -2.11$)** in near-misses?

1. **Wyckoff Phase Mismatch (Spring vs. Distribution):**
   * In Indian small- and micro-caps, institutional accumulation occurs discreetly. The **discrete 1-day delivery spike ($\Delta_{\text{deliv}}$)** represents the Wyckoff "Spring" or block absorption footprint right at the edge of a base. It is a genuine **leading indicator** ($t = +8.12$ across total rejects, $t = +4.18$ in near-misses, $t = +2.89$ in survivors).
   * Conversely, by the time a stock has printed **10 consecutive sessions** of elevated delivery, the smart money has already finished accumulating. The stock is already in markup or late Phase D, retail traders are chasing the elevated volume prints, and institutions are supplying liquidity into the bid. At T+21, these stocks enter severe mean-reverting digestions or formal Wyckoff distribution phases.
2. **Signal Dilution in Blending:**
   * Pure spot 1D delivery delivered **$+0.0729$ IC** ($t = 2.89$, $78.6\%$ hit rate).
   * Blending 20% of $\text{RDM}_{10}$ into Pillar 4 (even when strictly conditioned on tight volatility $VCP \le 0.75$) reduced the IC to **$+0.0712$** ($t = 2.83$). Adding rolling delivery actively degraded predictive alpha.

### 4.2 The Mechanism Behind the $\text{ScoreAccel}$ Failure (10.7% Hit Rate)
A univariate hit rate of **$10.7\%$ ($t = -6.15$)** and residualized IC of **$-0.0685$ ($t = -3.85$)** is an unambiguous signature of **momentum exhaustion**:

1. **Measuring Lagging Volatility, Not Leading Alpha:**
   * What causes a Stage-1 survivor's score to rapidly accelerate across a trailing 5-session window? A sharp price spike and an RVOL volume surge.
   * However, Section 13C empirical attribution already demonstrated that **Pillar 3 (RVOL)** has a negative IC (**$-0.0421$**, $t = -1.68$, $39.3\%$ hit rate). Volume shocks without established bases represent exhaustion blow-offs.
   * `ScoreAccel` essentially captured "stocks that just moved violently over the past week" and misdiagnosed them as emerging leaders. In reality, they were at the climax of their short-term swings.

### 4.3 The True Drivers of Multi-Week Compounders (The Golden Pair)
The backtest confirmed that across Indian equities, multi-week stage-2 breakout alpha at T+21 is governed almost entirely by two complementary forces:

$$\text{Alpha Drivers} = \underbrace{\text{Pillar 2: VCP Base Tightness (+0.0680, } t=2.19)}_{\text{Supply Contraction / Volatility Coil}} + \underbrace{\text{Pillar 4: Spot 1D Deliv Delta (+0.0729, } t=2.89)}_{\text{Discrete Institutional Absorption}}$$

Any metric that penalizes quiet base-coiling or rewards late-stage volume velocity directly undermines this golden pair.

---

## 5. Architectural Lessons: Incubation Pipeline vs. Scoring Engine

The most critical architectural revelation of this study is the distinction between **Execution Scoring** and **Incubation Tracking**:

```
┌─────────────────────────────────────────────────────────────────────────────────────────────┐
│ 1. INCUBATION PIPELINE (Section 8A / 8B Radar)                                              │
│    • Objective: Identify candidate setups BEFORE they clear all Stage-1 gates.              │
│    • Tools: PEAD Fast-Track, Near-Miss ROCE/52W-High Radar, Discrete Delivery Spikes.       │
├─────────────────────────────────────────────────────────────────────────────────────────────┤
│ 2. EXECUTION SCORING ENGINE (Stage-1 Survivors / Final Weighting)                           │
│    • Objective: Rank and select compounders that ALREADY possess qualified structural bases.│
│    • Tools: Pure Spot 1D Deliv Delta (Pillar 4), VCP Tightness (Pillar 2), Composite RS.   │
└─────────────────────────────────────────────────────────────────────────────────────────────┘
```

The original motivation for $\text{RDM}_{10}$ was an attempt to solve an **incubation pipeline problem** inside the **execution ranking engine**:
* By definition, stocks that have not yet broken out cannot and should not receive high Stage-1 execution scores.
* Trying to force early-stage accumulation into the scoring engine created statistical drag.
* The proper home for early-stage accumulation monitoring is the **Section 8A Near-Miss Radar** and **Section 8B PEAD Tracker**.

---

## 6. Guidelines for Near-Miss Delivery Triggers (Section 8A / 8B)

The empirical test showed that **Spot 1D Delivery Delta** is a potent predictor of graduation among near-miss candidates (**$+0.0575$ IC, $t = +4.18$, $82.1\%$ hit rate**).

When implementing automated alerts for incubated names:
* **Avoid Arbitrary Absolute Thresholds:** Do not hardcode a naive "+5.0% delivery" flag. If the near-miss cohort already exhibits an elevated median delivery print during post-earnings periods, a flat +5.0% trigger creates constant noise.
* **Preferred Formulation:** Use an idiosyncratic, stock-relative threshold:
  $$\text{Discrete Inflow Trigger} = \text{DeliveryDelta}_{i, t} \ge \text{P90}_{60D}(\text{DeliveryDelta}_i)$$
  *(i.e. single-session delivery delta exceeding the 90th percentile of the stock's own trailing 60-session distribution, accompanied by $VCP \le 0.75$).*

---

## 7. Macro Regime Caveat & Conditions for Future Re-Testing

Both $\text{RDM}_{10}$ and $\text{ScoreAccel}$ were evaluated across an empirical window (September – November 2026) characterized by a **market contraction and recovery regime**:
* Effective macro regime score $R_{\text{eff}} \approx 0.20 - 0.58$.
* Score compression with pool P90 dropping from $\sim 37 \to 19.1$ pts.

In a trending, broad-market bull regime (sustained expansion), multi-week rolling delivery might theoretically persist without immediate mean-reversion. 

### Mandatory Safeguard:
**Do NOT reintroduce or re-test $\text{RDM}_{10}$ or $\text{ScoreAccel}$ without explicit macro-regime stratification meeting all three criteria:**
1. Macro regime indicator $R_{\text{eff}} \ge 0.65$ sustained for at least 15 consecutive sessions.
2. Survivor pool 90th percentile score $\text{P90} \ge 35.0$ pts (confirming broad market score expansion).
3. Backtest sample covering a verified multi-month trending expansion phase.

---

## 8. Codebase Reversion Actions

In accordance with strict production hygiene, the revert is executed as a **clean deletion** rather than a zero-weighting. Dormant code paths must never remain in the active scoring engine.

### Code-Level Audit Comments at Call Sites (`pkg/stockpicker/scoring.go`):
```go
// Pillar 4: Pure spot 1D delivery delta only.
// RDM_10 (10-session rolling delivery) was empirically tested 2026-11-10
// and showed IC = -0.0626 (t=-1.61) within Stage-1 survivors and
// IC = -0.0307 (t=-2.11) in near-miss cohort — statistically significant
// negative drag. ScoreAccel also shelved same date (IC=-0.0571, t=-6.15).
// Do not reintroduce without a regime-stratified retest.
// Reference: docs/book/5-10-Research-RDM.md
```


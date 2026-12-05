# Enhancements & Audit Fixes — Week of 2026-12-05

**Source Audit:** [`report/EMB_120426_202121.txt`](../report/EMB_120426_202121.txt) (As-Of `2026-12-04`) compared against [`report/EMB_120326_200419.txt`](../report/EMB_120326_200419.txt) (As-Of `2026-12-03`).  
**Scope:** Deterministic report/wiring fixes (Part 1 — ship immediately, refactor at the root) separated from empirical alpha & risk-model changes (Part 2 — prioritized by statistical confidence given `N_eff = 3` mature Expansion dates with `R_eff >= 0.50`).

---

## Part 1 — Report & Wiring Bugs (Ship Immediately, Refactor at the Root)

**Root Cause:** Different report sections read from different notions of "portfolio state" (fresh `T+0` selections vs. the `T+1` paper ledger). Rather than patching each section individually, **1.1, 1.2, 1.3, and 1.6** should be resolved by wiring `§A1`, `§A2`, `§C4`, `§C5`, and `Part E` to a **single canonical portfolio state object**.

### 1.1 `§C4` Sector Concentration Table Shows All Zeros
* **Observed Symptom (`§C4`, lines 441–454):** Header reports `Portfolio Allocation State: 4 Active Holdings (MaxStocksPerSector = 3 | MaxSectorWeightCap = 25.0%)`, yet every sector row shows `Selected = 0` and `Allocated Wt = 0.00%`.
* **Impact:** `§C4` is blind to live portfolio concentration—for example, `NSE:CUPID` (`24.0%`, Consumer Defensive) is approaching the `25.0%` cap, and `NSE:SHRIPISTON` (`18.8%`), `NSE:AEROFLEX` (`19.0%`), and `NSE:AFFLE` (`18.7%`) are active holdings.
* **Fix:** Wire `§C4` to the canonical portfolio state (active holdings + pending `T+1` queue) rather than only fresh `T+0` selections, so `Selected` and `Allocated Wt` reconcile with `§B0.0`.

### 1.2 `§A1` / `§A2` Allocation Summary Disagrees with `§A6` / `§B0.0`
* **Observed Symptom (`§A1` line 23, `§A2` line 27):** Reports `Active Allocations : 3 holding(s) (NSE:AFFLE @ 20.0%, NSE:GODREJAGRO @ 20.0%, NSE:THELEELA @ 20.0%)`.
* **Actual State (`§A6` lines 143–148, `§B0.0` lines 217–223):** `GODREJAGRO` and `THELEELA` are queued at **`₹10,000` (`9.4%` / `10%` `SECTOR_SPLIT`)** each—not `20.0%`—and `§A1`/`§A2` omit the other three open holdings (`CUPID` `24.0%`, `SHRIPISTON` `18.8%`, `AEROFLEX` `19.0%`), which put total invested + pending at `99.2%` (`0.8%` free cash).
* **Fix:** Source `§A1` / `§A2` active allocations and cash percentage directly from the canonical portfolio state.

### 1.3 `Part E` Synthesis Out of Sync with `§B0.0` / `§A6`
* **Observed Symptom (`§E1` line 767, `§E2` lines 777–780, `§E8` line 805):**
  * `§E1` / `§E8` still designate `NSE:AFFLE` as `Top Candidate` (`DEPLOYMENT-READY`), even though `AFFLE` is already `HELD` in the book (`§B0.0`, Day 1, `18.7%`).
  * `§E2` marks `NSE:GODREJAGRO -> Disqualified (SCORE_ACCUMULATION_GATE)`, contradicting `§A6` and `§B0.0` where `GODREJAGRO` is `🟢 APPROVED (T+1 BUY)`.
* **Fix:** Align `Part E` (`synthesis_facts` generation) with the canonical portfolio state and `§B0.0` allocator so held names are not re-evaluated as fresh `Top Candidate` entries and approved `SECTOR_SPLIT` buys are not reported as disqualified.

### 1.4 `§B1` Quarantine Count, Label Mismatches & `§A4.3` Sub-Cohort Reconciliation
* **Observed Symptoms (`§A4.3` line 91; `§B1` lines 235, 245, 253–254; `§B5` line 339):**
  * `§A4.3` audits a quarantine cohort of `23` candidates (`APOLLOHOSP, VIJAYA, MAXHEALTH` via delivery flight `D0 <= -8.0%`), while `§B1` reports `Quarantined: 36` (which also includes cooldown quarantines such as `SHADOWFAX` and `STYLAMIND`).
  * `§B1` header states `Quarantined: 36 (2 ≥ 30pt: APOLLOHOSP, VIJAYA, MAXHEALTH)`—listing **3** tickers for a count of **2**, while `§B1` itself also shows `NSE:SHADOWFAX` (`30.7pt`) and `NSE:STYLAMIND` (`30.3pt`) in `🛑 QUARANTINE`.
  * `NSE:LUMAXTECH` (line 254) displays `● SPOT-CLR (EFF-DEF)` in `Dual-Gate Status` even though its `Launchpad State` is `🛑 QUARANTINE` (`In cooldown (1D score drop -9.9pt)`), whereas all other quarantined rows display `✕ QUARANTINE`.
  * `§B5` legend typo (line 339): `Math: +38.7% − Tape(+2.1%) = +39.1%` (should be `+36.6%`).
* **Fix:**
  * Label the two quarantine sub-cohorts explicitly (`Delivery-Flight` vs. `Cooldown`) to resolve the `23` vs. `36` discrepancy.
  * Compute the `>= 30pt` quarantine count and ticker list from the same filtered slice in `§B1`.
  * Ensure cooldown quarantine overrides `Dual-Gate Status` to `✕ QUARANTINE` consistently across all `§B1` rows, and fix the `§B5` legend arithmetic example.

### 1.5 `§A7` Counterfactual Cash-Skip Check Uses `₹20,000` After `SECTOR_SPLIT`
* **Observed Symptom (`§A7` line 176):** `NSE:THELEELA` is skipped with `INSUFFICIENT_CASH (avail ₹10,346 < req ₹20,000)`, even though `THELEELA` is eligible for `SECTOR_SPLIT` (`10%` / `₹10,000`, as in `§A6`), which `₹10,346` cash would cover.
* **Fix:** Apply the `SECTOR_SPLIT` sizing check before the cash-sufficiency check in the `§A7` counterfactual replay.

### 1.6 `§C5` Regime Sentry Weights Disagree with `§A1` / `§B0.0`
* **Observed Symptom (`§C5` line 524):** On `2026-12-04`, `§C5` reports `Selected: 4 | Eq Wt: 80.0% | Cash: 20.0%`, whereas `§A1`/`§A2` report `3 holding(s)` at `20.0%` each and `§B0.0` reports `80.5%` invested + `18.7%` pending `T+1` (`0.8%` free cash).
* **Fix:** Fold `§C5` into the same canonical portfolio state refactor as **1.1–1.3** so `Selected`, `Eq Wt`, and `Cash` stay consistent across all summary tables.

### 1.7 Three Different "Hurdle Cleared" Counts (`7` vs. `8` vs. `12`)
* **Observed Symptom (`§B4` line 304, `§B0.0` line 214, `§C5` line 524):** On `2026-12-04`, `§B4` reports `Cleared: 7` (against the static `30.0` hurdle), `§B0.0` reports `Hurdle Cleared: 8`, and `§C5` reports `Hrdl Pass: 12`.
* **Fix:** Standardize and label the exact inclusion rules (e.g., whether quarantined or already-held names are included) across `§B0.0`, `§B4`, and `§C5` so the counts reconcile or explicitly state their filter scope.

### 1.8 Minor `S_eff` Drift Between Ledger (`§A6`/`§B0.0`) and Launchpad (`§B1`/`§B2`/`§E1`)
* **Observed Symptom:** `NSE:GODREJAGRO` shows `30.8` in `§A6`/`§B0.0` vs. `30.1` in `§B1`/`§B2`; `NSE:THELEELA` shows `33.3` in `§A6`/`§B0.0` vs. `32.8` in `§B1`; and `NSE:AFFLE` shows `39.7` in `§A6`/`§B0.0` vs. `39.8` in `§E1`.
* **Fix:** Audit whether the ledger replay (`§A6`/`§B0.0`), launchpad (`§B1`/`§B2`), and synthesis (`§E1`) use slightly different smoothing or rounding paths, and unify onto a single `S_eff` calculation.

### 1.9 `§A1` / `§A2` Box Truncation Cuts Off Cash Percentage
* **Observed Symptom (`§A1` line 23, `§A2` line 27):** The `Active Allocations` line truncates at `Cash :...│`, hiding the cash percentage in the executive header.
* **Fix:** Wrap allocations onto a second line (or place `Cash: X.X%` first) so the cash figure remains readable once **1.2** is wired up.

---

## Part 2 — Empirical Model & Strategy Improvements

### A. High-Conviction / Act Now

#### 2.1 Penalize / Cool Down `ScoreAccel` Spikes *(Top Priority)*
* **Evidence (`§D7.5`, lines 744–751; `§D7.3`, lines 734–735):** Across `n=42` dates, `ScoreAccel (5D Velocity)` is the strongest signal in the 5-factor Fama–MacBeth regression—and it is **strongly negative**:
  * OLS: **`-1.040%/SD`**, `t_NW = -4.17`, `Boot t = -6.59`, Hit `9.5%`.
  * Rank $\beta$: **`-0.1009`**, `Rank t = -7.02`, Hit `11.9%`.
* **Context:** Current buys are still triggering immediately after multi-day score surges (e.g., `GODREJAGRO` `+27.8pt` in 3D; `AFFLE` `+17.6pt` in 3D before drifting `-7.4pt` today), directly explaining why `R_eff >= 0.50` deployments have whipsawed back to cash within `4` sessions (`§E6`).
* **Action Item:** Implement a `ScoreAccel` cap/cooldown or soft penalty for extreme 3D/5D score jumps in entry selection, while preserving **Pillar 4 (`Deliv Δ`, `t_NW = +2.41`, `Rank t = +2.12`)** and **Pillar 1 (`Composite RS`, `t_NW = +2.02`, `83.3%` hit rate)** as the primary ranking drivers.

#### 2.2 Condition `BREAKDOWN_OVERRIDE` on Negative Delivery (`§A6` / `§A7`)
* **Evidence (`§A6` line 142, `§A7` line 170):**
  * `§A6`: `50.0%` win rate, Avg Win `+2.31%` vs Avg Loss `-4.74%`, `2` whipsaws (`<= 3d`) out of `2` closed trades (`Avg Hold: 2.0d`).
  * `§A7`: `42.9%` win rate, Avg Win `+2.47%` vs Avg Loss `-4.50%`, `3` whipsaws (`<= 3d`) out of `7` closed trades.
  * Example: `NSE:CUPID` (`§A7` line 204) exited via `BREAKDOWN_OVERRIDE` at `-10.47%` (`-5.59%` trigger, `Deliv +2.4%`) and then gained `+29.0%` over `Post10D`.
* **Action Item:** Require negative delivery (`Deliv Δ < 0`) to confirm a `BREAKDOWN_OVERRIDE` exit. This aligns with Pillar 4 (`Deliv Δ`) being the highest-$t$-stat positive factor (`§D7.5`) and separates price shakeouts with institutional accumulation from genuine distribution flight.

#### 2.3 Harden Stage-1 Hysteresis for Financial Services Flicker (`§C3`)
* **Evidence (`§C3`, lines 429–439):** `NSE:SOUTHBANK` crossed the Stage-1 gate `6` times in `10` sessions despite `85% In / 82% Out` hysteresis, and Financial Services names (`SOUTHBANK`, `TMB`, `CUB`, `FEDERALBNK`, `KARURVYSYA`) make up `5` of the `8` persistent flicker tickers.
* **Action Item:** Add a 3-session dwell-time / cooldown on `sector_cfo_relief` boundary re-entries or widen hysteresis on the Financial Services `CompRS` / `VCP` relief gate.

#### 2.4 Keep `delivery_override` Shadow-Only & Retain Hard Fundamental Gates (`§D3` / `§D5`)
* **Evidence (`§D3` lines 631–660, `§D5` lines 682–707):**
  * No `§D3` entry blocker or `§D5` shadow rescue (`RESCUED_deliv` `q = 0.353` at `T+5`, `0.315` at `T+10`, `0.999` at `T+21` under `R_eff >= 0.50`) clears `FDR q < 0.10`.
  * `PROMOTER-LOW` at `T+21` (`q = 0.100`, Mean `-4.85%`, Med `-4.73%`, `95% CI [-7.9, -1.6]`) confirms the `< 25%` promoter-stake gate is protecting against significant underperformance.
* **Action Item:** Maintain `delivery_override` in shadow-only mode and preserve existing fundamental hard gates until `R_eff >= 0.50` accumulates sufficient sample size (`N_eff >= 10`–`15` dates).

---

### B. Handle with Caution (Sample-Size / Regime Caveats)

#### 2.5 Tighten `§B6` PEAD Fast-Track Graduation Criteria (`§D4`)
* **Evidence (`§D4`, lines 662–680):** Across `50` matured cohorts (`18` dates), PEAD fast-track candidates underperform at `T+5` (Mean `-1.49%`, Med `-1.16%`, `95% CI [-2.6%, -0.2%]`, Hit `38.0%`) and `T+10` (Mean `-1.96%`, Med `-1.53%`, `95% CI [-3.7%, -0.1%]`, Hit `42.0%`).
* **Caveat:** `36` of `45` mature `T+21` dates were `Severe Contraction (R < 0.30)`, and `T+21` PEAD (`n=28`) actually has a `+0.23%` median (`50.0%` hit rate).
* **Action Item:** Tighten graduation criteria (`VCP <= 0.65` + positive `Deliv Δ`) rather than disabling PEAD outright before observing its behavior in Expansion.

#### 2.6 Scale Entry Sizing in `MAXIMUM_SEVERITY_BETA_BOUNCE` (`§D2` / `§E4`)
* **Evidence (`§D2` lines 610–622, `§E4` line 788):** `BASE-STRONG` (`n=243`, `T+10 Med -3.84%`, `10D MAE -5.31%`) and `BASE-ACCUM` (`n=805`, `T+10 Med -2.08%`) have negative medians across historical dates, whereas `ARMED-ACTIVE` (`n=6`, `T+21 Med +16.12%`, `10D MAE -0.42%`) is strongly positive. Today’s tape is graded `MAXIMUM_SEVERITY_BETA_BOUNCE` (`100%` tail survivors, `0%` `ARMED`).
* **Caveat:** `ARMED-ACTIVE` is based on only `n=6` samples, and `§D2` is dominated by contraction dates.
* **Action Item:** Use a position-sizing overlay (e.g., `10%` starter vs `20%` full) when `Tape Grading == MAXIMUM_SEVERITY_BETA_BOUNCE`, rather than hard-gating entries solely on `ARMED-ACTIVE`. Re-evaluate `§D2` conditioned on `R_eff >= 0.50` once `N_eff >= 10` expansion dates accumulate.

---

### C. Shadow Ablation Experiment

#### 2.7 Pillar 3 (`RVOL Z-Score`) Ablation Test (`§D7.3` / `§D7.5` / `§E3`)
* **Evidence (`§D7.3` line 732, `§D7.5` line 749):** Pillar 3 (`RVOL Z-Score`) contributes zero or slightly negative alpha at `T+21`:
  * Univariate `§D7.3`: `IC = -0.0126`, `t = -0.43`, Hit `44.4%`.
  * 5-Factor `§D7.5`: OLS `-0.038%/SD` (`t_NW = -0.16`, `Boot t = -0.17`), Rank $\beta = +0.0003$ (`t = +0.01`).
* **Action Item:** Since `§E3` already uses disciplined base volume (`Z <= 0.5`) as a risk discriminator, run a **shadow ablation test** that removes `RVOL Z-Score` from the positive composite score and uses it strictly as an exhaustion veto.

# Enhancements — Sharpening Sections C, D & E into Filters for Sections A & B

**Source Report:** [`report/EMB_120526_110340.txt`](../report/EMB_120526_110340.txt) (As-Of `2026-12-04`, `66` PIT runs, Engine Build `c0b8fad+dirty`, Config SHA `277462bc22a4b600`)  
**Goal:** Turn Sections C, D, and E into sharper, statistically honest filters that feed stronger setups and explicit sizing into Sections A and B.  
**Revision Note (rev 6):** Fixes governance exposure math (`~50% → ~25%`), dynamic `n_blocks` with `< 3` block suppression (`NO BLOCK STATS`), `ENH-00` Day-21 init + `k_atr = 3.0` (locked) + `12-08` EOD ATR re-check, `~5.4%` effective-trail note, Expansion partial-block discard rule, `§E8` `0.50x`-before-`0.75x` precedence, `CHASE` historical block-rate logging, ADV-tiered `V2` slippage logging, and DP/STCG surcharge+cess details.

---

## Global Governance: Measurement Fixes vs. Risk-Adding Changes

1. **Measurement Fixes & Risk-Reducing Changes (Apply Now & Log):**
   * Includes `ENH-1.1`–`ENH-1.3` (provenance, policy split, bootstrap/CIs, `PEAD-CAUTION` re-sign), `ENH-2.1` (fragility/base-rate diagnostics), `ENH-2.2` (versioned fills, whole-share rounding, India friction/tax), and **`ENH-3.3` downsizing-only mode** (`effective_mult <= 1.0x`, never increasing size above the current `1.0x` slot).
   * Deployed immediately with full audit logging and counterfactual tracking.
   * **Plain statement of effect:** while every reachable Grade is `C` (see `ENH-3.3`), live downsizing-only mode halves new-entry size (`₹20,000 → ₹10,000`), cutting maximum deployed exposure from about `50%` to about `25%` of committed capital (`5 × ₹10,000 = ₹50,000` of `₹2,00,000`) as legacy `₹20k` positions (`AEROFLEX`, `AFFLE`) roll off. This is a deliberate risk reduction, not a neutral change.
2. **Discretionary Risk-Adding Exception:**
   * **`ENH-00`** (`CUPID` `T21_DECAY` deferral) adds exposure by deferring a scheduled exit and is governed as a one-off discretionary risk-adding exception with mandatory counterfactual logging.
3. **Gated Risk-Adding / Alpha-Claiming Changes (Gated Until Validated):**
   * Includes relaxing hard gates (`ENH-3.1`), dropping `Pillar 3` from live scoring (`ENH-3.2`), promoting `A`/`B` sizing tiers / changing live hurdles (`ENH-3.3` upside, `ENH-2.3`).
   * **Numeric Promotion Thresholds:** Require **`>= 8` non-overlapping `21`-session blocks** for `T+21` rules (matching `ENH-1.3`'s block-bootstrap CI floor) and **`>= 30` non-overlapping horizon-length blocks** (or a horizon-matched block bootstrap) for `T+5`/`T+10` rules, **clustered/bootstrap CI lower bound `> 0`**, and **BH FDR `q < 0.10`** evaluated against the defined test family and variant registry below.
   * **Test Family & Variant Registry:** The test family is **every hypothesis printed in Section D** (tiers, gates, factors, regimes, cohorts), not only `§D3` gates. Start the registry now, seeded with everything already examined in `§D2`–`§D7`; every later variant tested is appended.
   * **Rule-Freeze & Walk-Forward Holdout:**
     * The freeze is tied to **completion**, not a calendar date: it is set on the first trading day after a clean (`non-+dirty`) commit/config SHA is tagged with `ENH-1.1`–`ENH-1.3`, `ENH-2.1`, `ENH-2.2`, and `ENH-3.3` downsizing-only mode deployed. Earliest target: **`2026-12-14` (Monday)** (`12-12` is a Saturday). `ENH-00` is independent and due `12-08`.
     * Any config change after the freeze counts as a new variant in the registry.
     * The existing `66` sessions cannot serve as a holdout. First holdout `T+21` cohort matures `~21` sessions post-freeze (`~mid-2027-01`) and is one cohort only, not evidence.
     * **Earliest promotion eligibility:** `T+21` rules need `8` blocks `≈ 168` sessions `+ 21` maturity `≈ ~Q3 2027`. `T+5` rules need `30` blocks `≈ 150` sessions (`~mid-2027`); `T+10` rules need `30` blocks `≈ 300` sessions (`~early 2028`), unless a horizon-matched block bootstrap is used instead. *Caveat:* these calendar estimates assume blocks count all dates; **regime-conditional claims (Expansion only)** accumulate blocks only while `R_eff >= 0.50`, so no calendar date can be promised.
     * Default remains **"do not promote"**.

---

## Immediate Action (Deploy by `2026-12-08` EOD — Before `as-of-2026-12-09` Run)

### `ENH-00` — `CUPID` `T21_DECAY` Discretionary Trailing Override *(Discretionary Risk-Adding Exception)*
* **Deadline:** Deploy by **`2026-12-08` EOD** (before the **`as-of-2026-12-09`** post-close run). `CUPID` reaches Day 21 on `2026-12-09`—the same run in which the first Binary Policy `R_eff >= 0.50` `T+21` cohort matures.
* **Location:** `§A6` (Paper Portfolio Ledger), `§A7` (Counterfactual Probes), `§B0.0` (Active Holdings / Exit Engine), `§E1` (Stop-Loss Floors).
* **Data Needed:** Position entry price, peak close since entry (`Peak_Close`), current close (`₹439.90` on `12-04`), `14`-day ATR (`ATR(14)`), `Deliv Δ` (`§B6` shows `CUPID` at `-8.4%` on `12-04`), and `Eff` score (`19.0` vs. `20.0` floor at Day 18, `+28.31%` unrealized gain).
* **Default Rule (`DISCRETIONARY_OVERRIDE`):**
  * Label explicitly as **`DISCRETIONARY_OVERRIDE`** in both `§A6` and `§A7` (since `n=1` and a mid-trade rule is post-hoc).
  * **Exit Precedence:** `HARD_STOP` / `STAGE1_FAIL` **>** `DISCRETIONARY_OVERRIDE` (Trailing Stop) **>** `T21_DECAY`. (`HARD_STOP` and `STAGE1_FAIL` still exit immediately; only `T21_DECAY` is deferred.)
  * **Arming & Ratchet Initialization:** The trail is armed on **Day 21 only** (it adds no new exit before Day 21, so it is not a new pre-Day-21 exit rule). Arming condition: unrealized gain `>= +15.0%` on the Day-21 evaluation. Once armed it **latches ON**—it stays active on Day 22+ even if the gain later falls below `15%`. On Day 21, `Trail_Stop_{Day21}` initializes from the formula with no prior-stop term (`max(Entry_Price, Peak_Close - k_atr * ATR(14), 0.85 * Peak_Close)`).
  * **Trail Formula (price terms) with Ratchet:** `Trail_Stop_t = max(Trail_Stop_{t-1}, Entry_Price, Peak_Close - k_atr * ATR(14), 0.85 * Peak_Close)` with **`k_atr = 3.0` locked** (widened from `2.5` per the mandatory `12-04` dry run below). The stop **never moves down**. *(Note: because `max(...)` takes the tightest leg, `0.85 * Peak_Close` is only a ceiling on looseness; the effective trail is **`~5.4%` below peak** at `~1.8%` daily ATR—meaning ~3 modest down days can trip it, making the counterfactual log critical.)*
  * **Day 22+ and Max-Hold:** `T21_DECAY` stays deferred while the trail is active, subject to a **hard max-hold review at Day 42 (`2 * T21`)**.
  * **Mandatory Dry Run (Completed on `2026-12-04` `data/mycase.db`) & `12-08` Re-Check:** `prices` stores `open`/`close` (`Peak_Close = ₹439.90`, `Entry_Price = ₹342.85`); `ATR(14)` close-to-close `= ₹7.97` (`1.81%`) / `max(c2c, |o-c|) = ₹8.45` (`1.92%`). With `k_atr = 2.5`, the **ATR leg binds** at `₹419.97` (`4.53%` below `₹439.90`, `< 5%` threshold), triggering the widen rule to **`k_atr = 3.0`** → **`Trail_Stop = ₹415.99` (`5.44%` below `₹439.90`)** (vs. `0.85 * Peak_Close = ₹373.91` and `Entry_Price = ₹342.85`). Re-check `Trail_Stop` with fresh `ATR(14)` at **`2026-12-08` EOD** before the `as-of-2026-12-09` run.
  * **Held Delivery Flight Rule:** Held positions with `Deliv Δ <= -8.0%` do **not** auto-exit unless `HARD_STOP`, `STAGE1_FAIL`, or `Trail_Stop` triggers, but are flagged **`HELD_DELIV_FLIGHT`** in `§A6`/`§A7`/`§B0.0` (and blocked from add-ons).
  * Log the **counterfactual outcome** (`T21_DECAY` Day-21 exit vs. trailing-rule exit) in both `§A6` and `§A7`.
* **Acceptance Test:** Pre-deploy dry run on `12-04` (and re-check at `12-08` EOD) confirms `Trail_Stop` value, the binding ATR leg, and distance with **`k_atr = 3.0` (locked)**. On `as-of-2026-12-09`, `CUPID` is evaluated in both `§A6` and `§A7`, tagged `DISCRETIONARY_OVERRIDE` (and `HELD_DELIV_FLIGHT` **if** `Deliv Δ <= -8.0%` still holds on `12-09`), `Trail_Stop_{Day21}` initializes without a prior-stop term, latches ON, is shown to be non-decreasing across consecutive runs, and both live `Trail_Stop` and counterfactual `T21_DECAY` exit prices are logged without breaking `§A6`/`§B0.0` reconciliation.
* **Dependency:** None (feeds into `ENH-2.3` general exit calibration).

---

## Priority 1: Provenance, Regime Hygiene & Statistical Rigor (Build First)

### `ENH-1.1` — Run Provenance, Provenance-Mix Display & Regime Freeze Sentry
* **Location:** Report Header, `§D1` (Data Integrity & Freeze Entropy Sentry), `§D2`–`§D7`, PIT database run metadata table.
* **Data Needed:** `git rev-parse --short HEAD`, `+dirty` flag, `config_sha`, `capture_mode` (`LIVE` | `RECOMPUTED` | `UNKNOWN`), and daily `R_eff` + underlying breadth/trend components.
* **Spec:**
  * Stamp every new PIT run row with exact `git commit`, `config_sha`, and `capture_mode`. Backfill the `66` historical rows with `UNKNOWN` where missing.
  * **Do NOT empty `§D` tables:** Display all runs in `§D` tables with an explicit **`provenance_mix` column** (counts of `LIVE` / `RECOMPUTED` / `UNKNOWN` / `+dirty`) and the **count of distinct `config_sha`s** in the window. **Only formal promotion checks** filter strictly to clean (`non-dirty`, `LIVE`) runs.
  * Flag whether the `18` reconciled runs were captured `LIVE` or `RECOMPUTED` later.
  * Add **regime inputs (`R_eff` and its underlying components)** to the `§D1` freeze sentry: **exempt floor/cap saturation** (`0.20` floor, `1.00` cap on `12-03`/`12-04`) and inspect underlying components to distinguish **slew-limit holds** (`11-05`, `11-19`, `12-02`) from genuinely stale data.
* **Acceptance Test:** All `66` historical rows carry `LIVE`/`RECOMPUTED`/`UNKNOWN`; `§D` tables remain populated and display `provenance_mix` + distinct `config_sha` count; `§D1` distinguishes slew-limit holds and floor/cap saturation from stale-component freezes.
* **Dependency:** None (foundational for all `§D` tables).

### `ENH-1.2` — Policy-Split Expansion Readiness & Floor Artifact Audit
* **Location:** `§A1` / `§A2` (Regime Posture), `§C5` (Regime Sentry), `§D6` (Regime-Conditional Forward Return Stratification).
* **Data Needed:** Historical `R_eff` series tagged by policy version (`LEGACY_LADDER` vs. `BINARY_POLICY`), NSE holiday calendar, and `T+21` cohort maturity dates.
* **Spec:**
  * Split `R_eff >= 0.50` Expansion Readiness by policy version (`LEGACY_LADDER` vs. `BINARY_POLICY`).
  * Report **matured `T+21` date count by band (parameterized by `as_of_date`)**: under `BINARY_POLICY`, `27` `T+21` dates have matured as of `2026-12-04` (`26` Contraction + `11-03`, reaching `30` on `2026-12-09`), while **`0` dates have matured in the `R_eff >= 0.50` Expansion band**. The first Binary Expansion `T+21` cohort (entry `11-06`) matures on **`2026-12-09`** (`21` sessions after `2026-11-06`, skipping `11-10` and `11-24` NSE holidays).
  * Track **independent-block maturity on fully matured blocks only**. One independent block = `21` consecutive Expansion sessions whose `T+21` outcomes have all matured (if `R_eff` dips below `0.50` before `12-08`, **discard the partial block**—no gaps allowed). The current Expansion run began `11-06`; a full block of entries runs `11-06` to `12-08` (`21` sessions), and its last entry matures `~mid-2027-01`. The dates `12-09` to `12-22` are only the first `10` matured dates (less than half a block) and do not constitute a block. **`>= 8` independent blocks** are required to clear both the `ENH-1.3` CI floor and the global promotion gate.
  * Define **`regime_policy_supported = (binary_expansion_blocks_fully_matured >= 1)`** (so it stays `False` until `~mid-2027-01`). One block is one regime episode: it may lift the `C`-cap on regime grounds for telemetry, but it never unlocks `A`/`B` on its own (those additionally require the `ENH-3.3` tier and promotion gates).
  * Report **time since crossing `0.50`**, **post-crossing drawdown / give-back stats**, and the **Contraction Floor Artifact Note**: the `36` Contraction dates comprise **`10` Legacy and `26` Binary** dates, and **`25` of the `26` Binary dates sit at the `0.20` floor** (raw values `0.00–0.15` floored to `0.20`).
* **Acceptance Test:** `§C5` and `§D6` render separate rows for `LEGACY_LADDER` and `BINARY_POLICY`, compute matured Binary `T+21` dates dynamically by `as_of_date` (`27` on `12-04`, `30` on `12-09`, `0` in `R_eff >= 0.50` pre-`12-09`), report fully-matured block count (`0` until `~mid-2027-01`), emit `regime_policy_supported = False` on `12-04` and `12-09`, and display the `10 legacy / 26 binary (25 @ 0.20 floor)` note.
* **Dependency:** `ENH-1.1`.

### `ENH-1.3` — Block Bootstrap, Clustered CIs, Multiple-Testing & PEAD Re-Sign
* **Location:** `§D2`, `§D4`, `§D5`, `§D6`, `§D7`, plus `§B1`/`§B6` (PEAD tag).
* **Data Needed:** Cohort forward returns (`T+5`, `T+10`, `T+21`), `LIQUIDCASE` benchmark returns, session dates, ticker IDs, MFE/MAE per rescued cohort (`§D5`), and cohort win-rate/drawdown series (`§D2`).
* **Spec:**
  * Add a **`>= 21`-session block bootstrap** alongside Newey-West stats for overlapping `T+21` cohorts. Enforce a strict **block floor of `>= 8` non-overlapping `21`-session blocks** for formal CIs and promotion.
  * **Dynamic `n_blocks` & Display Tiers (`< 3`, `3–4`, `>= 5`):** Compute `n_blocks = floor(matured_T21_dates / 21)` dynamically (e.g., `45` matured `T+21` dates in `§D7` = **`2` blocks** until `63` matured dates). While **`n_blocks < 3`**, print **`NO BLOCK STATS (n_blocks=N)`** (no per-block summary or sign-consistency, as `2` of `2` carries no information). For **`3 <= n_blocks < 5`**, do not print a bootstrap CI or p-value; print the **per-block values** and **sign-consistency count** (`k` of `n`), tagged **`PROVISIONAL (per-block, n_blocks=N)`**. A bootstrap CI is printed from **`n_blocks >= 5`** (still tagged provisional until `8`). Formal status remains **`INSUFFICIENT CLUSTERS (need >= 8 blocks)`**.
  * **Cluster variance** by **session date** and **ticker** in `§D5` with a **minimum cluster count per dimension** (`>= 10` distinct dates **AND** `>= 10` distinct tickers; two-way clustering on `3` dates is invalid and must tag `INSUFFICIENT CLUSTERS`).
  * Extend CIs and BH FDR `q`-values (against the defined test family & variant registry) to **`§D2`, `§D4`, and `§D6`**, and report **absolute** and **cash-relative (`LIQUIDCASE`)** returns alongside excess returns.
  * Define **`§D2 n_eff`** explicitly as **distinct ticker-episodes combined with non-overlapping `21`-session date blocks**, and add **cohort win-rate and drawdown stability** columns to `§D2` plus **MFE/MAE tracking** for rescued cohorts in `§D5`.
  * Re-sign **PEAD** (`§D4` / `§B1` / `§B6`) as **`PEAD-CAUTION`** given negative `T+5` (`-1.49%`) and `T+10` (`-1.96%`) excess returns.
* **Acceptance Test:** `§D2`/`§D4`/`§D5`/`§D6` output absolute, excess, and `LIQUIDCASE`-relative returns; `n_blocks` is computed dynamically (`NO BLOCK STATS (n_blocks=N)` when `< 3`, per-block + sign-consistency for `3 <= n_blocks < 5`, bootstrap CI from `>= 5`) with `INSUFFICIENT CLUSTERS` promotion-gate flags; `§D2` prints `n_eff`, win-rate, and drawdown stability; `§D5` prints MFE/MAE; PEAD displays `PEAD-CAUTION` in `§B1`/`§B6`.
* **Dependency:** `ENH-1.1`, `ENH-1.2`.

---

## Priority 2: Fix Biased Diagnostics, Sizing & Ledger / Cost Realism

### `ENH-2.1` — Replace Biased Flags, Display-Only Signals & Reconciliation
* **Location:** `§A4.3`, `§A5`, `§B0.1`, `§B1`, `§B2`, `§C3`, `§E1`, `§E2`, `§E4`, `§E7`, `§E8`.
* **Data Needed:** Rolling history of top-10 gainers' tail share (`Rank > #66`), `R_eff` post-crossing give-back distribution, within-pool valuation percentiles, **`5D ScoreAccel` percentile across Stage-1 survivors** (display-only), and **`§C3` flicker flag** (`>= 2` crossings in `10` sessions, display-only).
* **Definitions:**
  * **`5D ScoreAccel`** `= Score_t − Score_{t−5}` (smoothed score, same series the hurdle uses); percentile is computed across that session's Stage-1 survivors.
  * **Tape z-score** `= (tail_share_today − mean) / std` of the top-10-gainers tail share over a **trailing `60`-session lookback** (minimum `20` observations; otherwise print `n/a` and fall back to the neutral multiplier). Backfill the series from the `66` historical runs so the golden fixture is deterministic, and record the computed value in the fixture.
* **Spec:**
  * **Regime Fragility (`§E1`/`§C5`):** Replace the `0.9494 / 0.85 = 1.1169` stress-floor check with **distance to the `0.50` regime exit** (`R_eff - 0.50`) and **empirical give-back bounds** (use the give-back distribution as soon as it exists). *Known limitation:* `R_eff` is capped at `1.00` and ramps mechanically, so `R_eff - 0.50` sits at `0.50` and the distance term will almost always return `1.0x`; the tape z-score and give-back bounds carry the signal.
  * **Base-Rate-Adjusted Tape Grading (`§A4.3` / `§E4`):** Replace the static `50%` tail assumption with the **rolling-history tape z-score** defined above. `MAXIMUM_SEVERITY_BETA_BOUNCE` is redefined from this z-score (`z > 2.0`), replacing the static-threshold label (`100%` tail / `0%` ARMED / `0%` top quartile).
  * **Valuation Percentile (`§E7` / `§B1` / `§E8`):** Convert static `OVERVALUED` (`114/132` names) into a **within-pool percentile** and a **display-only Valuation-Adjusted Conviction Tag** (no gating/sizing until an IC test in `§D` validates direction).
  * **`§E8` Fragility-Adjusted Sizing Multiplier (`PROVISIONAL`):** Evaluate **`0.50x` conditions before `0.75x` conditions** so `tape z > 2.0` yields `0.50x`: `0.50x` when `R_eff - 0.50 < 0.10` or `tape z > 2.0` (redefined `BETA_BOUNCE`); else `0.75x` when `0.10 <= R_eff - 0.50 < 0.25` or `tape z > 1.5`; else `1.0x` when `R_eff - 0.50 >= 0.25` and `tape z <= 1.5`. All cutoffs (`0.25`, `0.10`, `1.5`, `2.0`) are tagged **`PROVISIONAL`**.
  * **Display-Only Signal Flags:** Compute `5D ScoreAccel` percentile and `§C3` flicker status here as display-only flags (breaking the circular dependency with `ENH-3.2`/`ENH-3.3`).
  * **Disqualification Reconciliation (one reason per name across `§B0.1`, `§B2`, `§E2`):** Apply a fixed precedence order **`QUARANTINE > OVEREXT-DEFER > DEFICIT > ALLOC BUFFER`**; the winning reason is primary and all others are attached as secondary tags. *(Confirmed in `pkg/pithistory/eval_synthesis.go`: `SCORE_ACCUMULATION_GATE` is not a live gate—it is a fallback string when `DisqualReason` is empty/QUALIFIED.)* `§E2` must pull the canonical reason from `§B0.1`/`§B2`, resolving `GODREJAGRO` (`ALLOC BUFFER`) and `SAILIFE` (`OVEREXT-DEFER`).
* **Acceptance Test:** Against **`EMB_120526_110340.txt` (`2026-12-04`) as a golden fixture**: `§E8` outputs `e8_fragility_mult` (`PROVISIONAL`; record the backfilled tape z and the resulting multiplier), display-only `Valuation-Adjusted Conviction Tag`; `§A4.3`/`§E4` displays the rolling z-score and no static `50%`; `§B0.1`/`§B2`/`§E2` emit exactly one primary disqualification reason per name (with secondary tags) following the precedence order.
* **Dependency:** `ENH-1.2`, `ENH-1.3`. *(No circular dependency with `ENH-3.2` or `ENH-3.3`.)*

### `ENH-2.2` — Versioned Fills, Ledger Attribution, Share Rounding & India Friction
* **Location:** `§A6` (Paper Portfolio Ledger), `§A7` (Counterfactual Probes), `§B0.0` (Order Sizing).
* **Data Needed:** Daily OHLCV + liquidity/ADV tiers, `LIQUIDCASE` yield & ETF tax/STT schedule, share prices, statutory India equity tax/fee schedule (configurable).
* **Spec:**
  * **Versioned Fill Model (Parallel Run):** Version the fill model (`V1_BACKFILL_CLOSE` vs. `V2_VWAP_OR_OPEN_SLIPPAGE`) and run both in parallel. For `V2`, use `9:30–10:30 AM VWAP` where intraday bars exist, and a **configurable, ADV-tiered conservative EOD fallback** (`T+1 Open + ADV-tiered slippage`, default `50 bps` base, logging which ADV tier each fill used).
  * **Ex-Top-Contributor Attribution & Scorecard Guard (`§A6` & `§A7`):** Separate top-contributor P&L (`CUPID`'s `+₹5,661`) from the rest of the book and `LIQUIDCASE` yield; **suppress headline win-rate/hold stats in both `§A6` (`n=1`) and `§A7` (`n=6`)** until closed `n >= 10`.
  * **Stop-Slippage & Hysteresis Audit (`§A6`/`§A7`):** Track signal-day close vs. next-day fill as a **stop-slippage statistic** (`CUPID` `-10.47%` vs. `-8.02%`; `CHENNPETRO` `-8.85%` vs. `-10.76%`). Audit **`BALKRISIND`** (`MFE +0.00%` vs. `+2.31%` realized, `83.9%` vs. `85% in / 82% out` hysteresis, `0` `Hyst Kept`).
  * **Explicit Slot Denominator & Whole-Share Rounding:** Confirmed in `pkg/pithistory/paper_ledger.go`: `BaseCapital = ₹2,00,000`, `full_slot_allocation (SlotCapital) = ₹20,000` (`10%` of `BaseCapital`), and `SECTOR_SPLIT / ProbeCapital = ₹10,000` (`5%` of `BaseCapital`). Enforce **floor rounding** (`qty = floor(target_alloc / price)`): e.g., `2` shares of `SHRIPISTON` at `₹4,216.50 = ₹8,433` (`~16%` under a `₹10,000` target). If `qty < 1` (`DIVISLAB` at `₹12,841` on a `₹10k` probe) or `qty * price < ₹5,000`, mark **`SKIP_MIN_LOT`**.
  * **Portfolio-Level India Friction & `LIQUIDCASE` Tax:** Deduct **STT (`0.1%` per side on delivery), fixed `₹18` DP/sell charge (inclusive of GST) per scrip per day on sell transactions (so two sells of the same scrip on one day incur one charge; applies to 50% partial dilutions and `LIQUIDCASE` ETF sells), stamp duty, exchange charges, GST, and slippage** per trade; apply **equity STCG (`20%` + applicable surcharge & `4%` cess, configurable; note `pkg/costs/tax.go` currently uses flat `20%` `STCGRate` and must be extended) at portfolio level with loss set-off**. Model **`LIQUIDCASE` separately** at **slab rate** (with its fixed `₹18` sell charge and ETF STT treatment) rather than the equity STCG rate.
* **Acceptance Test:** `§A6`/`§A7` run `V1` and `V2` side-by-side, suppress headline win-rate/hold stats while `n < 10`, show ex-top-contributor P&L, stop-slippage stats, integer `floor()` share counts (`SKIP_MIN_LOT` for sub-1-share probes), separate `LIQUIDCASE` slab-rate tax vs. portfolio equity STCG, a config-confirmed slot denominator, and `BALKRISIND` audit resolution.
* **Dependency:** None (parallel with Priority 1).

### `ENH-2.3` — General Stop & Exit Calibration
* **Location:** `§A6`, `§A7`, `§E1`, `§D2`/`§D5`.
* **Data Needed:** Historical trade MFE/MAE distributions, **post-exit `5D`/`10D` return data** (`CUPID` `+33%` after stop; `STAGE1_FAIL` exits confirmed correct), `14`-day ATR at entry, and fixed `-8%` stop outcomes.
* **Spec:**
  * Benchmark **ATR-based stops** vs. **fixed `-8%` stops** across historical cohorts conditioned on post-exit `5D`/`10D` paths.
  * Audit the **win-cap vs. loss-run asymmetry** (label `~73%` break-even hit rate as **illustrative (`n=6`)**) and test symmetric/trailing exit rules on the post-freeze walk-forward holdout.
* **Acceptance Test:** Calibration report in `§E1`/`§D2` comparing fixed `-8%` vs. ATR stop hit rate, post-exit `5D`/`10D` regret, payoff ratio, and illustrative `n=6` break-even hit rate.
* **Dependency:** `ENH-00`, `ENH-1.3`, `ENH-2.2`.

---

## Priority 3: Gate Ledger, Factor Pruning & Consolidated A/B Selection Logic

### `ENH-3.1` — Sole-Blocker Hard-Gate Opportunity Ledger
* **Location:** `§C2` (Hard Filter Attrition), `§D3` (Radar Alpha Audit).
* **Data Needed:** Per-ticker Stage-1 gate pass/fail vector (evaluated **without short-circuiting** so all failed gates are recorded), forward excess returns (`T+5`, `T+10`, `T+21`).
* **Spec:**
  * Extend `§D3`'s single-blocker stratification (currently limited to delivery-triggered radar names) to **all sole-blocker cohorts across the full universe** (names failing *only* that single gate—CFO quality `179` eliminations, ROCE, SMA200, promoter/D/E gates) to eliminate short-circuit bias where `Downtrend` absorbs downstream gates.
  * **Two separate outputs, never conflated:** (a) a regression test on the existing `§D3` radar subset, and (b) the new all-names sole-blocker cohorts. The all-names `PROMOTER-LOW` number is a different population and is not expected to equal `-4.85%`.
  * Use `PROMOTER-LOW` as the first validation case. Note it validates the gate (blocked names lose) rather than showing missed opportunity. Log all examined gates in the variant registry.
* **Acceptance Test:** `§C2`/`§D3` shows `Sole-Blocker N` alongside `Total Blocked N` for every Stage-1 gate. **Regression:** on the `§D3` radar subset (`T+21`, `n=28`) reproduces `PROMOTER-LOW`'s `-4.85%` point estimate and reports **both the `i.i.d. q` (`0.10`) and the `clustered q`** (the clustered value is expected to differ). The all-names sole-blocker `PROMOTER-LOW` figure is reported on its own line.
* **Dependency:** `ENH-1.1`, `ENH-1.3`.

### `ENH-3.2` — Score & Sentry Cleanup (`5D ScoreAccel` & `Pillar 3 / RVOL`)
* **Location:** `§A5` (Velocity Sentry), `§C6` / Scoring Engine, `§D7` (Factor Validation), `§E3` (RVOL Exhaustion).
* **Data Needed:** `5D ScoreAccel` (definition in `ENH-2.1`), `Pillar 3 (RVOL)` scores, `T+5`/`T+10`/`T+21` forward returns, and per-block / block-bootstrap stats.
* **Spec:**
  * **`§A5` Reframing:** Reframe positive `5D ScoreAccel` jumps as **chase/mean-reversion risk** (`ScoreAccel` `T+21` OLS `-1.04%/SD`, `Rank β -0.1009`) and evaluate sharp decliners (`AFFLE` at `-7.4`) for mean-reversion—displayed under the **`PROVISIONAL (per-block)`** tier (`ENH-1.3`) while promotion remains gated on `>= 8` blocks.
  * **`Pillar 3 (RVOL)` Shadow Ablation:** Evaluate `P3` at **`T+5` and `T+10`** (where it was designed to work) in addition to `T+21` (`IC -0.0126`, FM `t = -0.16`, `-0.0050` ablation). **Shadow-run** any reweighted score before dropping `P3` or altering `§E3`, since the `30-pt` hurdle is calibrated to the current score scale.
* **Acceptance Test:** `§D7` reports `5D ScoreAccel` per-block values + sign-consistency (bootstrap p-value only from `n_blocks >= 5`) and `P3` IC at `T+5`/`T+10`/`T+21`; the shadow reweighted score runs in parallel without shifting the live `30-pt` hurdle until global promotion thresholds clear.
* **Dependency:** `ENH-1.3`, `ENH-2.1`.

### `ENH-3.3` — Consolidated `Conviction Grade`, Clean `T+21` Queue & Sizing Rules
* **Location:** `§A4.1`, `§B0.0`, `§B1`, `§B2`, `§C3`, `§C4`, `§E8` (Clean `T+21` Queue).
* **Data Needed:** **Spot tier** (`§B1`—e.g., `THELEELA` is `BASE-ACCUM` in `§B1`, not `ARMED` in `§B3`), `n_eff` (`§D2`), `5D ScoreAccel` percentile (`ENH-2.1`), `§C3` flicker flag (`>= 2` crossings in `10` sessions), `regime_policy_supported` (`ENH-1.2`), `PEAD-CAUTION` (`ENH-1.3`), and `OVEREXT-DEFER`/sector-cap displacement log.
* **Spec:**
  * **Scope:** `Conviction Grade` applies to **new entries only** and **never forces an exit of an existing holding**. Runs **live in downsizing-only mode** (`effective_mult <= 1.0x`), with upside `A`/`B` differentiation shadow-logged until promoted.
  * **Rule-Based `Conviction Grade` (`A / B / C / Avoid`) — all rules are tier-based, never ticker-named.** Percentile cuts (`60/80/90th`) and multipliers (`0.50x/0.75x/1.00x`) are **`PROVISIONAL`**; `§E7` valuation remains **display-only**:
    * **`Avoid` (`0.0x`):** Flagged `§C3` flickerer (`>= 2` crossings in `10` sessions) with `< 2` consecutive `IN` sessions (does **not** block fresh Day-1 non-flicker entrants), OR `5D ScoreAccel >= 90th pct` (chase guard; tagged **`CHASE`**, regardless of PEAD).
    * **`C` (`0.50x`, *provisional*):** `!regime_policy_supported`, OR spot tier `n_eff < 10` (e.g., `ARMED-ACTIVE` unconfirmed), OR weak tier base rate, defined numerically as the **tier's `T+21` median CI upper bound `<= 0`** (applies to `BASE-ACCUM`, `STEALTH`, `BASE-STRONG` etc. on current data), OR `PEAD-CAUTION` alone.
    * **`B` (`0.75x`, *provisional*):** `regime_policy_supported`, spot tier `n_eff >= 10` with positive CI, `5D ScoreAccel < 80th pct`, not a `< 2 IN` flickerer, `PEAD` clear.
    * **`A` (`1.00x`, *provisional*):** All `B` criteria + spot tier `n_eff >= 30` with CI lower `> 0` & `q < 0.10`, `5D ScoreAccel < 60th pct`.
    * **Reachability note:** on current data no tier has `n_eff >= 10` with a positive CI and `regime_policy_supported` is `False`, so every reachable Grade is `C` or `Avoid`; `A`/`B` are unreachable until evidence matures. The live system is therefore effectively a flat `0.50x`.
  * **Multiplier Combination & `SECTOR_SPLIT`:** `effective_mult = min(grade_mult, e8_fragility_mult)`. Apply `effective_mult` to **`full_slot_allocation` (`₹20,000`)** and cap by `sector_remaining_cap` (`target_alloc = min(₹20,000 * effective_mult, sector_remaining_cap)`), then apply `floor()` share rounding and `SKIP_MIN_LOT` (`ENH-2.2`).
  * **Shadow Logging & Historical Chase-Guard Audit:** For every entry that is downsized (`C`/`B`) or avoided (`Avoid`), log a **`1.0x` shadow outcome** (what the full-size trade would have done: entry, exits, `T+5`/`T+10`/`T+21` return, MFE/MAE) in `§A7` or the variant registry. Additionally, **log the historical would-have-blocked rate** of `5D ScoreAccel >= 90th pct` (`CHASE` → `Avoid`) on past entries before treating it as only a downsize (since names crossing the `30-pt` hurdle often show large 5D score jumps).
  * **Clean `T+21` Queue (`§E8`):** Filter out `QUARANTINE`, `< Hurdle`, `OVEREXT-DEFER`, and `Avoid` (flickerer with `< 2 IN`, or `5D ScoreAccel >= 90th pct`). Attach the `§E7` within-pool valuation percentile as a **display-only column** (do **not** filter out negative-MoS names), and order by `Conviction Grade` then `Score`.
  * **Opportunity-Cost Logging:** Log forward `T+21` outcomes for `OVEREXT-DEFER` / sector-cap displaced names on the walk-forward holdout.
* **Acceptance Test:**
  * **Golden fixture (`EMB_120526_110340.txt`, `2026-12-04`):** the report has `8` hurdle-clearers = `2` held (`AEROFLEX`, `AFFLE`) + `THELEELA` (queued) + `5` names in `§B0.1` (`KMEW`, `SHREEJISPG`, `UNIMECH`, `SAILIFE`, `GODREJAGRO`). (1) `THELEELA` (spot tier `BASE-ACCUM` in `§B1`) grades `C` (`0.50x → min(₹10,000, ₹10,000) = ₹10,000`, not `Avoid`). (2) `KMEW`, `SHREEJISPG`, `UNIMECH`, `SAILIFE` are excluded as `OVEREXT-DEFER`. (3) `GODREJAGRO` (`3D Δ +27.8`, `1D Δ +7.5`, `Comp RS -6.6%`, `STEALTH`) is expected to be excluded as `CHASE`; the test records its computed `5D ScoreAccel` percentile, and if that percentile is `< 90th` the expected outcome must be updated explicitly in the fixture (not silently). Expected Clean `T+21` Queue `= [THELEELA]` (plus `GODREJAGRO` only if the recorded percentile `< 90th`)—no "any other qualifiers". (4) `Conviction Grade` never triggers an exit of a held position.
  * **Synthetic fixtures (required, since the live fixture only exercises `C`):** one case each for `A`, `B`, `Avoid` via flicker (`< 2 IN`), `Avoid` via `ScoreAccel >= 90th`, a Day-1 non-flicker entrant (not blocked), and `SKIP_MIN_LOT`.
  * Every downsized/avoided entry in the fixture emits a `1.0x` shadow record.
* **Dependency:** `ENH-1.2`, `ENH-1.3`, `ENH-2.1`, `ENH-2.2`, `ENH-3.2`.

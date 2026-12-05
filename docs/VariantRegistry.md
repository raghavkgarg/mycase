# Variant Registry & Rule-Freeze Log

**Rule-Freeze Target:** First trading day after clean (`non-+dirty`) commit + `ENH-00`–`ENH-3.3` deployment (earliest: `2026-12-14`).  
**Baseline Config SHA (`config/defaults.yaml`):** `277462bc22a4b600`  
**Promotion Gate (`T+21`):** `>= 8` non-overlapping `21`-session blocks, clustered/bootstrap CI lower bound `> 0`, BH FDR `q < 0.10` across this entire test family on post-freeze walk-forward data.

---

## Seeded Test Family (Hypotheses Already Examined in `§D2`–`§D7`)

| ID | Section | Hypothesis / Variant | Horizon | Baseline Observation (`as-of-2026-12-04`) | Status |
|---|---|---|---|---|---|
| `VAR-001` | `§D2` | Launchpad Tiers (`ARMED-ACTIVE`, `ARMED-GUARDED`, `COIL-COMPRESS`, `STEALTH`, `BASE-STRONG`, `MOM-LOOSE`, `BASE-ACCUM`, `VELOCITY-POP`, `UNFORMED`, `QUARANTINE`) | `T+5` / `T+10` / `T+21` | `ARMED-ACTIVE` `n=6` (`n_eff=4`, `INSUFF_CLUST`); `BASE-ACCUM` `T+21` `[-4.2, -1.0]`, `q=0.009` | Seeded (`DO NOT PROMOTE`) |
| `VAR-002` | `§D3` | Radar Entry Blockers (`52W-HIGH`, `BASE-SHORT`, `DSO-SPIKE`, `SMA200-SUB`, `PROMOTER-LOW`, `CF-QUALITY`, `ROCE-WEAK`, `DE-HIGH`) | `T+5` / `T+10` / `T+21` | Radar `PROMOTER-LOW` `n=28` (`-4.85%`, `q=0.100`); All-Names `CF-QUALITY` (`-1.18%`, `q=0.088`) & `52W-NEAR` (`-1.55%`, `q=0.052`) | Seeded (`GATES VALIDATED`) |
| `VAR-003` | `§D4` | PEAD Fast-Track (`Early Coil`, `Coil-Ready/Grad`, `Digesting`, `Distributing`, `Invalidated`, `GAP` tiers) | `T+5` / `T+10` / `T+21` | `T+5` `-1.49%` (`q=0.063`), `T+10` `-1.96%` (`q=0.063`) | Re-signed `PEAD-CAUTION` |
| `VAR-004` | `§D5` | Shadow Mode Rescues (`RESCUED`, `RESCUED_deliv`, `ALIGNED_PASS`, `ALIGNED_FAIL`) under `R_eff >= 0.50` & Unconditioned | `T+5` / `T+10` / `T+21` | `R_eff >= 0.50`: `INSUFF_CLUST`; Uncond `RESCUED` `T+21` `-4.34%` (`q=0.006`) | Shadow-only (`DO NOT PROMOTE`) |
| `VAR-005` | `§D6` | Policy-Split Regime Bands (`LEGACY_LADDER` vs `BINARY_POLICY` across Expansion / Transitional / Contraction) | `T+21` | `0` matured Binary Expansion dates (`regime_policy_supported=False`); `25/26` Binary Contraction `@ 0.20 floor` | Monitoring |
| `VAR-006` | `§D7` | Composite Score & Pillars (`P1 RS`, `P2 VCP`, `P3 RVOL`, `P4 DelivΔ`, `5D ScoreAccel`) | `T+5` / `T+10` / `T+21` | `NO BLOCK STATS (n_blocks=2)`; `P3` `T+5 -0.0024`, `T+10 +0.0327`, `T+21 -0.0126`; `ScoreAccel` `-1.04%/SD` | Shadow Ablation (`P3` / `ScoreAccel`) |
| `VAR-007` | `§A6`/`§A7` | `ENH-00` (`CUPID` `T21_DECAY` `k_atr=3.0` Trailing Override) | `Day 21+` | One-off `DISCRETIONARY_OVERRIDE` (`Trail_Stop=₹415.99` on `12-04`) | Active Exception (Counterfactual Logged) |
| `VAR-008` | `§E8` | `Conviction Grade` (`A`/`B`/`C`/`Avoid`) + `e8_fragility_mult` (`PROVISIONAL` cuts `60/80/90th`, `0.50x/0.75x/1.00x`) | `T+21` | Downsizing-only mode live (`1.0x` shadow outcomes logged) | Downsizing-Only Live |

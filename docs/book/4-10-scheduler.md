# Autonomous Scheduler

The autonomous scheduler is the unified orchestrator that executes daily End-of-Day (EOD) data refreshes, portfolio drift monitoring, and periodic rebalance proposals in strict dependency order. It coordinates the system's background cadences through a single process pass, ensuring that market screening, drift calculations, and rebalance proposals operate against fresh, settled market data while enforcing investor-in-the-loop discipline before any order execution.

---

## 1. Architecture and the One-Shot Model

Rather than running a fragile resident daemon that blocks in memory with `time.Sleep` loops across system sleep cycles, the primary execution model of the scheduler is an OS-managed one-shot timer (`mycase scheduler run-now`).

```
                ┌───────────────────────────────────────────────┐
                │   OS Timer (launchd / systemd)                │
                │   Fires daily at 17:30 IST (Cutoff + 30m)     │
                └──────────────────────┬────────────────────────┘
                                       │
                                       ▼
                     mycase scheduler run-now (RunOnce)
                                       │
                    ┌──────────────────┴──────────────────┐
                    ▼                                     ▼
        [1. Single-Instance Lock]             [2. Catch-Up Check]
         data/scheduler.lock                   data/state/scheduler_state.json
         Self-healing dead PIDs                Catches missed trading days
                    │                                     │
                    └──────────────────┬──────────────────┘
                                       ▼
                       Sequential Execution Pipeline
                                       │
                ┌──────────────────────┼──────────────────────┐
                ▼                      ▼                      ▼
        [Stage 1: EOD Update]   [Stage 2: Drift Check] [Stage 3: Rebalance]
        - Refresh DuckDB cache  - Fetch live prices    - Scheduled cadence
        - Run screens (eod.Run) - Compute drift index  - Autopilot proposal
        - Sync theme snapshots  - Alert if drifted     - Orders gated on live
                │                      │                      │
                └──────────────────────┼──────────────────────┘
                                       ▼
                       Observability & State Flush
                        - scheduler-runs.log (human)
                        - scheduler_state.json (disk)
                        - Release scheduler.lock
```

The operating system's native init framework (launchd on macOS or systemd on Linux) owns *when* to fire, correctly recovering and triggering missed runs upon machine wake-up. The `run-now` process owns *what* runs and the exact sequence of execution. Because all tasks are evaluated within a single execution pass, cross-cadence ordering is deterministic: the drift check runs only after the day's EOD screening is complete, and a rebalance pass always operates on fresh market data.

The scheduler sits at Layer 6 (L6) in the package hierarchy (`pkg/scheduler`), composing L5 subsystems (`pkg/eod`, `pkg/autopilot`), L4 daemon checks (`pkg/daemon`), and L1 broker/market facilities (`pkg/broker`, `pkg/marketcal`).

---

## 2. Operating Cadences

A single scheduler pass evaluates up to three distinct cadences based on configuration and the active trading calendar:

### Daily EOD Update (`CadenceEOD`)
Fires every settled trading day. It delegates to `pkg/eod` (`eod.Run`), performing the following operations:
- Updates historical price bars and volume data in DuckDB (`data/mycase.db`), automatically backfilling any Yahoo Finance `null` bars for NSE equities from local Bhavcopy caches.
- Runs the active strategy screening models (such as `earlymb` and `multibagger` for Indian equities, or `us_quality_momentum` for US markets).
- Resolves Point-in-Time (PIT) delivery volume (including `BE`/`BZ`/`ST` Trade-to-Trade series from `BhavCopy_NSE_CM`) and technical metrics, then runs `HealStalePricesFromDelivery` to heal any remaining stale OHLCV series in DuckDB.
- Reconciles active theme portfolios and persists daily valuation snapshots into the theme database.
- Redirects stdout screening tables to debug log channels to keep scheduler logs clean and parseable.

### Daily Drift Check (`CadenceDrift`)
Executes immediately after the EOD update on trading days. It delegates to `pkg/daemon` (`daemon.RunCheck`):
- Fetches real-time portfolio holdings and quotes from the active broker (Zerodha Kite Connect or Charles Schwab).
- Compares current holdings and weights against the target model portfolio (the golden copy CSV).
- Calculates the cumulative portfolio drift index and total valuation.
- Dispatches notification alerts (via webhook, Discord, or Telegram) if drift exceeds the configured tolerance threshold.

### Periodic Rebalance Proposal (`CadenceRebalance`)
Executes according to the rebalance interval defined in `config/pipeline.yaml` (monthly or quarterly):
- Evaluates strategy signals and generates an autopilot rebalance proposal (`autopilot.Run`).
- Computes target buy/sell orders, allocation deltas, and potential tax lots.
- Saves the markdown rebalance report and proposal artifacts.
- **Investor-in-the-Loop Safeguard**: By default, the scheduler never places live broker orders autonomously. It generates the proposal and alerts the investor for confirmation via the dashboard or CLI. Live order execution only occurs if both `auto_execute: true` is explicitly configured in `pipeline.yaml` *and* the scheduler is executed in live broker mode.

---

## 3. Market Settlement and Clock Gating

Execution timing is tied to authoritative market settlement cutoffs rather than raw exchange closing bells.

```
Market Close Cutoff            Settlement Finalized         Scheduler Fires
(e.g., NSE 15:30 IST)          (NSE Bhavcopy 17:00 IST)     (17:30 IST)
───────────┼──────────────────────────────┼────────────────────────┼────────►
           │                              │                        │
           │  Brokers compile delivery    │  Authoritative cutoff  │  mycase scheduler
           │  and Bhavcopy reports        │  for valid EOD metrics │  runs EOD & drift
```

### India (NSE) Settlement Window
While market trading halts at 15:30 IST, official Bhavcopy files and consolidated delivery metrics (MTO records) are published and finalized by the exchange between 16:30 and 17:00 IST. Consequently, the NSE trading clock (`marketcal.NSEClock`) establishes **17:00 IST** as the authoritative daily settlement cutoff:
- Runs before 17:00 IST evaluate against the previous trading day's settled data.
- Runs at or after 17:00 IST evaluate against the current day's session.
- With the default 30-minute offset (`close_offset_min: 30`), the scheduler fires daily at **17:30 IST**.

### US (NYSE/NASDAQ) Settlement Window
The US trading clock (`marketcal.NYSEClock`) enforces a **16:00 ET** market close cutoff. With `close_offset_min: 15`, the US path triggers daily at **16:15 ET** (which translates to 21:45 UTC or local wall-clock time depending on daylight saving shifts).

### Holiday and Weekend Gating
Every cadence is checked against the holiday-aware `marketcal.Clock`. Exchange holidays stored in the `holidays` table of `mycase.db` and weekends are skipped automatically. A scheduled fire on Saturday or Sunday cleanly no-ops without modifying state or advancing settlement dates. If the `holidays` table is empty, the scheduler logs an operational warning alerting the user that trading-day gating has degraded to weekend-only.

---

## 4. Concurrency, Locks, and Deadlines

Because DuckDB enforces a single-writer architecture and live broker connections require rate compliance, the scheduler employs multi-tier concurrency guards:

### Single-Instance Run Lock (`scheduler.lock`)
Before initiating work, `RunOnce` acquires a filesystem lock at `data/scheduler.lock` containing the active process PID:
- If another scheduler run is actively running, the new process aborts immediately with an actionable log (`ErrLocked`) rather than competing for database locks.
- **Self-Healing Stale Locks**: If `data/scheduler.lock` exists but references a dead PID (caused by power loss, unexpected restart, or SIGKILL), the acquiring process reclaims the lock automatically and proceeds.

### Execution Timeout (`MaxRunMin`)
To prevent hanging network connections or stalled broker endpoints from holding the DuckDB writer lock indefinitely, every scheduler pass is bound by a context timeout derived from `system.scheduler.max_run_min` (default: 20 minutes). When the timeout expires, the context cancels, propagating through rate-limiters (`limiter.Wait`) and HTTP calls, safely rolling back transactions and releasing the database lock.

---

## 5. State Management and Catch-Up

The scheduler persists its operating progress to `data/state/scheduler_state.json`.

```json
{
  "last_run": {
    "eod": "2026-11-04",
    "drift": "2026-11-03",
    "rebalance": "2026-09-30"
  },
  "failures": {
    "drift": 1
  },
  "alerted": {
    "drift": false
  }
}
```

- **Duplicate Prevention**: Before running a cadence, the engine inspects `last_run`. If `eod` has already completed for the latest settled trading date, it skips execution.
- **Catch-Up Mechanism**: If the machine was powered down or sleeping during the scheduled evening fire, the next invocation (on wake-up or via manual `run-now`) detects that `last_run` is behind the current settled trading day and performs an immediate catch-up pass.
- **No Redundant Backfills**: Catch-up runs pull the latest prices and fundamentals to bring the system *current*. By design, the engine does not artificially backfill individual missing historical calendar days.
- **Failure Streaks and Alerting**: Consecutive cadence failures increment the `failures` counter. When failures meet or exceed `system.scheduler.fail_alert_after` (default: 3), or if an authentication token expires, a persistent failure alert is dispatched.

---

## 6. OS Integration and Service Configuration

The scheduler integrates with operating system init systems via templates committed in the repository.

### macOS LaunchAgent
On macOS, `mycase scheduler install` resolves the active market clock, converts the fire time to the host's local wall-clock time, generates `~/Library/LaunchAgents/com.mycase.scheduler.plist`, and registers it via `launchctl bootstrap`:

```xml
<key>ProgramArguments</key>
<array>
    <string>/usr/local/bin/mycase</string>
    <string>scheduler</string>
    <string>run-now</string>
</array>
<key>StartCalendarInterval</key>
<dict>
    <key>Hour</key>
    <integer>17</integer>
    <key>Minute</key>
    <integer>30</integer>
</dict>
<key>StandardOutPath</key>
<string>data/logs/scheduler.log</string>
<key>StandardErrorPath</key>
<string>data/logs/scheduler.log</string>
```

Templates are located at `cmd/scheduler_plist.tmpl` (embedded into the Go binary) and `scripts/com.mycase.scheduler.plist.tmpl` (reference copy).

### Linux systemd Unit and Timer
On Linux, `mycase scheduler install` prints the systemd service unit and `OnCalendar` timer configuration for user installation:
- Service: `Type=oneshot`, invoking `mycase scheduler run-now`.
- Timer: `OnCalendar=*-*-* 17:30:00`, persistent across reboots (`Persistent=true`).

---

## 7. Configuration Reference

Scheduler configuration is housed under `system.scheduler` in `config/defaults.yaml`:

```yaml
system:
  scheduler:
    enable_eod: true                   # Run daily EOD cache and screening pass
    enable_drift: true                 # Run daily portfolio drift calculation
    enable_rebalance: true             # Run periodic autopilot rebalance proposals
    eod_methods: "earlymb,multibagger" # Screening strategies executed during EOD
    close_offset_min: 30               # Minutes past market settlement cutoff to trigger
    max_run_min: 20                    # Execution timeout in minutes
    fail_alert_after: 3                # Consecutive failure threshold before alerting
    enable_report: true                # Write human-readable summary blocks
    report_path: ""                    # Custom maintenance log path (empty for default)
```

---

## 8. Observability and Operator Interface

### Log Files
- **Run Summary Log (`data/logs/scheduler-runs.log`)**: Human-readable, chronological maintenance log capturing execution durations, methods screened, drift indices, and pass outcomes.
  ```text
  ──── Tue 2026-11-03 17:30 ────
    [eod]     2 method(s) screened; 0/1500 integrity flags; 5 theme(s) synced in 19m2s
    [drift]   drift index 0.3320; portfolio 151722.20 across 27 holdings in 652ms
    ✓ SUCCESS in 19m2s
  ```
- **Standard Process Log (`data/logs/scheduler.log`)**: Full stdout and stderr stream captured by the OS init agent.
- **Structured System Logs (`data/logs/mycase-YYYY-MM-DD.jsonl`)**: JSONL logs emitted by `log/slog` for automated query and audit.

### CLI Management Commands

```bash
# Execute today's due cadences immediately and exit
mycase scheduler run-now

# Preview what would execute without making network calls or writing to disk
mycase scheduler run-now --dry-run

# Run against mock broker data (non-live validation)
mycase scheduler run-now --mock

# Display cadence completion dates and staleness relative to market settlement
mycase scheduler status

# Preflight diagnostics: check DB access, lock state, loaded agents, and calendars
mycase scheduler doctor

# Install and bootstrap the daily OS service timer (macOS launchd)
mycase scheduler install

# Unload and remove the OS service timer
mycase scheduler uninstall
```

---

## 9. Monday Operator Runbook & EOD Troubleshooting Guide

Use this section to verify scheduled execution or swiftly resolve any anomalies on trading days (including Mondays).

### 9.1 Verification Checklist (17:30–17:35 IST)

Once the clock passes 17:30 IST on a trading session:

1. **Run Scheduler Health & Status First**:
   ```bash
   # Verify LaunchAgent registration, DB access, lock state, and holiday calendar
   mycase scheduler doctor

   # Verify last EOD/drift/rebalance dates vs latest settled trading day
   mycase scheduler status
   ```

2. **Check OS Scheduler Execution & Logs**:
   ```bash
   # Check if launchd job is registered and clean (last exit code 0)
   launchctl list | grep com.mycase.scheduler

   # Check recent scheduler execution logs
   tail -n 30 data/logs/scheduler-runs.log
   tail -n 50 data/scheduler.log
   ```

3. **Verify Point-in-Time Health**:
   ```bash
   mycase pit --index niftytotalmarket --method earlymb --analysis | head -n 30
   ```
   - **Expected Status**:
     ```text
     DATA HEALTH : 🟢 Optimal — All 750 active feeds synced (0 phantom bars)
     ```
   - If `DATA HEALTH` is `🟢 Optimal`, today's EOD pipeline, Bhavcopy prices, and delivery volume were successfully digested.

---

### 9.2 Troubleshooting Scenarios & Instant Fixes

#### Scenario A: `⚠ Stale feed(s): delivery behind <Date>` or `🔴 Critical frozen pillar metric(s)`
- **Symptom**: Analysis Section A1 or Section D1 alerts that delivery dates are lagging behind the run date, or Pillar 4 (Deliv Δ) is marked `CRITICAL_FROZEN` (>10% flat).
- **Root Cause**: The scheduled run executed before the exchange finished writing the MTO delivery file, `nsearchives.nseindia.com` timed out, or `BE`/`BZ`/`ST` (Trade-to-Trade) stocks were omitted from `MTO`.
- **Diagnostics**: Check `data/logs/mycase-YYYY-MM-DD.jsonl` for `nselib.delivery_diag` (surfaces Python `stderr` HTTP status, `Last-Modified`, and timeouts via `slog.WarnContext`) and `pit.delivery_behind_as_of`.
- **One-Command Fix**:
  ```bash
  mycase pit sync-delivery --index niftytotalmarket --date $(date +%Y-%m-%d)
  ```
  *What this does*: Downloads `MTO_<date>.DAT` + `BhavCopy_NSE_CM_...zip` (using atomic bulk cache `_bulk_<date>.json` and backfilling `BE`/`BZ`/`ST` series at 100% gross delivery), merges deliverable volume into DuckDB, runs `HealStalePricesFromDelivery`, and recalculates health metrics.

#### Scenario B: Machine Slept or Powered Down Through 17:30 IST
- **Symptom**: `mycase scheduler status` reports `Last EOD` as the prior trading day.
- **Root Cause**: `launchd` triggers missed jobs upon wake-up. If waking up later in the evening, you can also trigger the pass manually:
- **One-Command Fix**:
  ```bash
  # Runs the full sequential pipeline (EOD -> drift -> rebalance)
  mycase scheduler run-now
  ```

#### Scenario C: Pipeline Blocked by Stale Lock (`ErrLocked` / `data/scheduler.lock`)
- **Symptom**: Logs show `cannot acquire lock: process already running` but no active job is seen in `ps aux | grep mycase`.
- **Root Cause**: An unexpected laptop shutdown or hard SIGKILL left an orphaned PID in `data/scheduler.lock`.
- **One-Command Fix**:
  ```bash
  # Check lock and process status
  mycase scheduler doctor

  # If an orphaned lock remains, remove it:
  rm -f data/scheduler.lock
  ```

#### Scenario D: Manual EOD Screening & Historical Date Backfill
If the automated scheduler was disabled or needs to be re-run for a specific date (e.g., yesterday's settled session after an overnight network failure):
```bash
# Run full 3-stage EOD pipeline for the current settled date
mycase db update --index niftytotalmarket --method earlymb,multibagger --top 20 --force

# Or backfill a specific historical settled date (YYYY-MM-DD)
mycase pit update --index niftytotalmarket --method earlymb --top 20 --date YYYY-MM-DD --force
mycase pit update --index niftytotalmarket --method multibagger --top 20 --date YYYY-MM-DD --force
mycase pit sync-delivery --index niftytotalmarket --date YYYY-MM-DD

# Verify audit appendix
mycase pit --index niftytotalmarket --method earlymb --analysis --audit | grep -A 10 "D1. DATA INTEGRITY"
```

#### Scenario E: `STALE_OHLCV_FEED` (Yahoo Finance `null` Bars on `.NS` Tickers)
- **Symptom**: Section A1 shows `HOLD / DO NOT DEPLOY — DATA INTEGRITY GATE (STALE_OHLCV_FEED:...)` and Section D1 shows `N stale` OHLCV with `0 Deliv stale`.
- **Root Cause**: Yahoo Finance occasionally returns `null` (`0`) close for recent settled `.NS` daily bars while NSE's official `BhavCopy_NSE_CM` already has the settled OHLCV.
- **Built-In Resilience**:
  1. At fetch time, `pkg/yfinance/prices.go` (`LoadCachedDeliveryByDate`) backfills any `null` NSE bar from `data/cache/delivery/<SYM>.json`.
  2. Post-screening, `HealStalePricesFromDelivery` (`pkg/pithistory/delivery_sync.go`) upserts any remaining missing settled bars (`source = 'nse_bhavcopy'`) into DuckDB's `prices` table and refreshes `AuditDataHealth`.
- **One-Command Fix**:
  ```bash
  mycase pit sync-delivery --index niftytotalmarket --date YYYY-MM-DD
  ```

#### Scenario F: Scheduler Did Not Fire (`LaunchAgent com.mycase.scheduler is NOT loaded`)
- **Symptom**: `mycase-YYYY-MM-DD.jsonl` is empty (`0` bytes) and `scheduler-runs.log` has no entry for today.
- **Root Cause**: `~/Library/LaunchAgents/com.mycase.scheduler.plist` is missing or unloaded (`mycase scheduler doctor` reports `Scheduler LaunchAgent com.mycase.scheduler is NOT loaded`).
- **One-Command Fix**:
  ```bash
  mycase scheduler install
  mycase scheduler run-now
  ```

---

### 9.3 NSE CDN Reference Timestamps

NSE publishes daily settlement artifacts to `nsearchives.nseindia.com` according to the following schedule:

| Artifact | Source Path / File Pattern | CDN Publish Window | Contents |
| :--- | :--- | :--- | :--- |
| **CM Bhavcopy (Zip)** | `/content/cm/BhavCopy_NSE_CM_0_0_0_YYYYMMDD_F_0000.csv.zip` | **16:30–16:40 IST** | Daily OHLCV price bars for all listed equities |
| **MTO Delivery Report** | `/archives/equities/mto/MTO_DDMMYYYY.DAT` | **16:48–17:03 IST** | Security-wise deliverable quantity & % delivery |
| **Consolidated Bhavdata** | `/products/content/sec_bhavdata_full_DDMMYYYY.csv` | **21:55–23:55 IST** *(Legacy secondary)* | Combined file (deprioritized due to late publish) |

To manually verify if today's MTO file has been posted on the NSE CDN:
```bash
# Check HTTP Last-Modified header from NSE CDN
curl -sI "https://nsearchives.nseindia.com/archives/equities/mto/MTO_$(date +%d%m%Y).DAT" | grep -i "Last-Modified"
```
If the header returns a 200 OK timestamp, the exchange delivery data is ready for instant ingestion.

---

### 9.4 Historical Architecture Transition: Before vs After (2026-11-20)

For auditing, regression testing, or operational rollbacks, this section details the system configuration prior to 2026-11-20 versus the current modernized architecture:

| Operational Component | Before (Legacy 21:15 IST Architecture) | After (Current 17:30 IST Architecture) | Technical Rationale & Impact |
| :--- | :--- | :--- | :--- |
| **Scheduler Fire Time** | **21:15 IST** (Late evening) | **17:30 IST** (Late afternoon) | Exchange files are published by 16:53 IST; runs immediately after market settlement. |
| **Market Settlement Cutoff** | `CutoffHour: 21` (21:00 IST in `pkg/marketcal/marketcal.go`) | `CutoffHour: 17` (17:00 IST in `pkg/marketcal/marketcal.go`) | Anchored to actual NSE file finalization (16:33 Bhavcopy + 16:53 MTO) instead of late night. |
| **Close Offset Cushion** | `close_offset_min: 15` (in `config/defaults.yaml`) | `close_offset_min: 30` (in `config/defaults.yaml`) | Provides a 30-minute safety cushion after the 17:00 cutoff (17:00 + 30m = 17:30 IST). |
| **Delivery Data Source** | Depended solely on `sec_bhavdata_full_DDMMYYYY.csv` | **Dual Primary Exchange Source**: `BhavCopy_NSE_CM_...zip` (OHLCV) + `MTO_DDMMYYYY.DAT` (Deliverable) | Eliminates reliance on `sec_bhavdata_full` (which NSE frequently published late between 21:55 and 23:55 IST, causing false stale alerts at 21:15). |
| **Python Ingestion Cutoff** | `18:30 IST` in `get_expected_latest_delivery_date()` | `17:15 IST` in `get_expected_latest_delivery_date()` | Enables the ingestion script to expect and pull current-day files right at 17:30 IST. |
| **LaunchAgent Configuration** | `Hour: 21`, `Minute: 15` in `com.mycase.scheduler.plist` | `Hour: 17`, `Minute: 30` in `com.mycase.scheduler.plist` | launchd triggers automatically at 17:30 IST Monday–Friday. |
| **Failure Mode** | Scheduler ran at 21:15; `sec_bhavdata_full` wasn't ready yet -> rolled back to prior day -> flagged `⚠ 747 stale delivery` & `🔴 CRITICAL FROZEN`. | Primary MTO file published at 16:53 is immediately ingested at 17:30 -> `🟢 Optimal (0 stale)`. | Eliminates false stale-feed warnings and frozen-metric sentry trips. |
| **Sync Speed** | Per-symbol HTTP scraping or large uncompressed downloads | Streamed binary zip/dat parsing (<6s for 750 tickers) | Ingests the entire Nifty Total Market in ~6 seconds. |

#### Files Touched During Transition:
1. `pkg/marketcal/marketcal.go` & `pkg/marketcal/marketcal_test.go`: `CutoffHour` changed from 21 to 17.
2. `config/defaults.yaml` & `cmd/scheduler_plist.tmpl`: `close_offset_min` changed from 15 to 30; launchd fire time updated to 17:30.
3. `scripts/fetch_nse_data.py`: Primary extraction from `MTO_{date}.DAT` + `BhavCopy_NSE_CM` with 17:15 cutoff.
4. `pkg/marketdata/marketdata.go` & `pkg/marketdata/marketdata_test.go`: Comments and unit test assertions updated from 21:00 to 17:00.
5. `pkg/cache/cache_test.go` & `pkg/cache/prices.go`: Unprefixed NSE freshness tests aligned to 17:00 IST.
6. `~/Library/LaunchAgents/com.mycase.scheduler.plist`: Hour set to 17, Minute set to 30; reloaded via `launchctl`.

#### Emergency Rollback Procedure (If Ever Needed):
If for any reason you ever need to revert to the old 21:15 IST schedule:
```bash
# 1. Edit config/defaults.yaml -> set system.scheduler.close_offset_min: 15
# 2. Edit pkg/marketcal/marketcal.go -> set CutoffHour: 21
# 3. Edit scripts/fetch_nse_data.py -> set cutoff in get_expected_latest_delivery_date to 18, 30
# 4. Rebuild binary & reinstall launchd agent:
go build -o dist/mycase .
launchctl unload ~/Library/LaunchAgents/com.mycase.scheduler.plist
# Update ~/Library/LaunchAgents/com.mycase.scheduler.plist to Hour 21, Minute 15
launchctl load ~/Library/LaunchAgents/com.mycase.scheduler.plist
```

---

### 9.5 Ingestion & Resilience Enhancements (Nov–Dec 2026)

Following production observations across late November and early December 2026, the following hardening updates were applied to the EOD & delivery pipeline:

1. **Decoupled NSE Cookie Preflight (`scripts/fetch_nse_data.py`)**:
   - Removed the blocking `https://www.nseindia.com` (`403` / timeout) preflight from `sync_bhavcopy_delivery_bulk`; `nsearchives.nseindia.com` is queried directly without requiring homepage cookies.
2. **Atomic Per-Date Bulk Cache (`data/cache/delivery/_bulk_<date>.json`)**:
   - Single-ticker `count: 1` calls from `fundamentals_fetch` (`pkg/yfinance/yfinance.go`) previously re-downloaded `MTO` and `CM Bhavcopy` up to 750 times per run. The first call now writes `_bulk_<date>.json` atomically (`tmp` + `os.replace`), and subsequent calls read it locally.
3. **`BE`/`BZ`/`ST` Trade-to-Trade Series Backfill (`scripts/fetch_nse_data.py`)**:
   - NSE's `MTO` report omits Trade-to-Trade (`BE`/`BZ`/`ST`) securities. `sync_bhavcopy_delivery_bulk` now backfills them directly from `BhavCopy_NSE_CM` (`SctySrs`, `TtlTradgVol`) with `deliverable_qty = total_traded_qty` and `delivery_pct = 100.0`.
4. **Structured Python-to-Go Diagnostics (`pkg/yfinance/screener.go`)**:
   - `FetchNselibDeliveryDataSeriesForDate` captures `cmd.Stderr` and emits `nselib.delivery_diag` warnings via `slog.WarnContext` even when the Python script exits `0`.
5. **Two-Layer Bhavcopy OHLCV Fallback (`pkg/yfinance/prices.go`, `pkg/pithistory/delivery_sync.go`, `pkg/eod/eod.go`, `cmd/pit.go`)**:
   - Fetch-time `LoadCachedDeliveryByDate` fills Yahoo Finance `null` `.NS` bars from `data/cache/delivery/<SYM>.json`, and post-sync `HealStalePricesFromDelivery` backfills any remaining stale DuckDB `prices` rows (`source = 'nse_bhavcopy'`) and refreshes `AuditDataHealth`.




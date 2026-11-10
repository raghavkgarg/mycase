# Autonomous Scheduler

The autonomous scheduler is the unified orchestrator that executes daily End-of-Day (EOD) data refreshes, portfolio drift monitoring, and periodic rebalance proposals in strict dependency order. It coordinates the system's background cadences through a single process pass, ensuring that market screening, drift calculations, and rebalance proposals operate against fresh, settled market data while enforcing investor-in-the-loop discipline before any order execution.

---

## 1. Architecture and the One-Shot Model

Rather than running a fragile resident daemon that blocks in memory with `time.Sleep` loops across system sleep cycles, the primary execution model of the scheduler is an OS-managed one-shot timer (`mycase scheduler run-now`).

```
                ┌───────────────────────────────────────────────┐
                │   OS Timer (launchd / systemd)                │
                │   Fires daily at Market Close + 15m           │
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
- Updates historical price bars and volume data in DuckDB (`data/mycase.db`).
- Runs the active strategy screening models (such as `earlymb` and `multibagger` for Indian equities, or `us_quality_momentum` for US markets).
- Resolves Point-in-Time (PIT) delivery volume and technical metrics.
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
(e.g., NSE 15:30 IST)          (NSE Bhavcopy 21:00 IST)     (21:15 IST)
───────────┼──────────────────────────────┼────────────────────────┼────────►
           │                              │                        │
           │  Brokers compile delivery    │  Authoritative cutoff  │  mycase scheduler
           │  and Bhavcopy reports        │  for valid EOD metrics │  runs EOD & drift
```

### India (NSE) Settlement Window
While market trading halts at 15:30 IST, official Bhavcopy files and consolidated delivery metrics (MTO records) are published and finalized by the exchange between 18:30 and 21:00 IST. Consequently, the NSE trading clock (`marketcal.NSEClock`) establishes **21:00 IST** as the authoritative daily settlement cutoff:
- Runs before 21:00 IST evaluate against the previous trading day's settled data.
- Runs at or after 21:00 IST evaluate against the current day's session.
- With the default 15-minute offset (`close_offset_min: 15`), the scheduler fires daily at **21:15 IST**.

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
    <integer>21</integer>
    <key>Minute</key>
    <integer>15</integer>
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
- Timer: `OnCalendar=*-*-* 21:15:00`, persistent across reboots (`Persistent=true`).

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
    close_offset_min: 15               # Minutes past market settlement cutoff to trigger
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
  ──── Tue 2026-11-03 21:15 ────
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


# Contingency & Operational Recovery

Operational contingencies in a daily quantitative execution engine fall into predictable categories: missed execution windows, broker authentication lapses, upstream market data delays, stale file locks, and anomalous trading sessions. The system is designed around idempotent, self-healing primitives: any manual intervention can recover the pipeline, re-run specific historical dates, or heal missing data without duplicating records or corrupting rolling state.

---

## 1. Targeted Date Re-Runs & In-Place Snapshot Healing

When an upstream provider publishes corrected historical data, an evening run fails mid-pass, or a specific date requires recalculation, operators can target an explicit date:

```bash
# Re-run and overwrite PIT screening for an explicit date
mycase pit update --date YYYY-MM-DD --force

# Or for a specific index and strategy
mycase pit update --index niftytotalmarket --method earlymb --date YYYY-MM-DD --force
```

### In-Place Replacement Guarantee (Zero Duplication)
The Point-in-Time research tables in DuckDB (`data/mycase.db`) enforce strict compound primary keys:
- `pit_runs`: `PRIMARY KEY (as_of_date, index_name, method)`
- `pit_candidate_scores`: `PRIMARY KEY (as_of_date, index_name, method, ticker)`
- `pit_holdings`: `PRIMARY KEY (as_of_date, index_name, method, ticker)`

The persistence engine (`SaveRunSnapshot` in `pkg/pithistory/db.go`) executes `INSERT OR REPLACE INTO`. Re-running a date with `--force` updates that date's screening run, candidate scores, and constituent weights in place. No duplicate rows, phantom timestamps, or orphaned candidate records are created.

### Guard Against Accidental Overwrites
Running `mycase pit update --date YYYY-MM-DD` *without* `--force` on a date that already exists in DuckDB safely aborts without network I/O or database writes:
```text
✓ File available for YYYY-MM-DD. (no-op)
```

---

## 2. Missed Schedule Recovery & System Catch-Up

When a machine is powered down, offline, or asleep during the scheduled evening fire (17:30 IST for NSE, 16:15 ET for NYSE):

### Diagnosing Staleness
Run the status command to inspect the last completed trading day:
```bash
mycase scheduler status
```
Output when behind:
```text
  Last EOD:          2026-11-04
  Last drift check:  2026-11-04
  Last rebalance:    never

⚠  EOD is 2 trading days behind (last: 2026-11-04, latest settled: 2026-11-06).
   Recover with:  mycase scheduler run-now
```

### The Catch-Up Rule: Get Current, Never Cascade
To recover, execute:
```bash
mycase scheduler run-now
```
The scheduler executes a **single fresh pass** to bring the database current with the latest settled market session. It intentionally does *not* backfill individual historical calendar days sequentially.
- **Price bars**: Daily OHLCV bars self-heal automatically via range fetches from Yahoo Finance or broker endpoints.
- **Fundamentals**: SEC filings and Screener.in balance sheet metrics are filing-based (quarterly) and remain valid across missing days.
- **State alignment**: `data/state/scheduler_state.json` advances directly to the latest settled trading date, resetting the staleness counter.

---

## 3. Special & Abbreviated Trading Sessions

Special sessions (such as the 1-hour Diwali Muhurat Trading session or weekend Disaster Recovery switchover sessions on the NSE) present unique statistical challenges for quantitative strategies.

### The Quantitative Noise Trade-Off
Abbreviated sessions trade a fraction of normal volume:
- **RVOL Distortion**: A 60-minute session exhibits artificially low volume, registering as a false volume collapse in 20-day and 50-day moving average baselines.
- **VCP Distortion**: Restricted trading hours produce compressed intraday High–Low ranges, causing volatility contraction algorithms to detect false "coils."
- **Delivery Skew**: Symbolic retail purchases skew deliverable quantity percentages.

### Default Policy: Strategic Omission
By default, the market calendar (`pkg/marketcal`) treats Saturdays and Sundays as non-trading days. When Monday evaluates market data, it benchmarks directly against Friday's full 6-hour settled session. This maintains clean statistical baselines across all technical and volume indicators.

### Contingency Ingestion: Explicit Override
If an operator requires complete calendar continuity and chooses to record the special session in PIT:
```bash
# Force execution for the weekend session date
mycase pit update --date 2026-11-08 --force
```
Passing `--force` with an explicit `--date` instructs the pipeline to bypass normal weekend rollback and write the snapshot for that calendar date.

---

## 4. Stale Run Locks & Database Contention

DuckDB enforces a single-writer architecture, and the scheduler enforces single-instance process execution.

### Stale Scheduler Locks (`data/scheduler.lock`)
If a run terminates abnormally (power failure, SIGKILL, or OS reboot), a lock file may remain on disk:
1. Run preflight diagnostics:
   ```bash
   mycase scheduler doctor
   ```
2. **Automatic Self-Healing**: `acquireLock()` in `pkg/scheduler/lock.go` reads the PID from `data/scheduler.lock` and probes the operating system (`syscall.Kill(pid, 0)`). If the PID is dead, the next `run-now` pass automatically reclaims the lock and proceeds.
3. **Manual Clearing**: If an operator must clear a dead lock immediately:
   ```bash
   rm -f data/scheduler.lock
   ```

### Database Writer Contention (`Conflicting Lock`)
If another command reports `Conflicting lock: data/mycase.db`:
- A long-running command (such as a deep backtest, raw capture sync, or running server) is holding the database handle.
- Close the competing process or inspect active PIDs:
  ```bash
  lsof data/mycase.db
  ```
- **Execution Deadline Safeguard**: All scheduler passes are wrapped in a hard context timeout defined by `system.scheduler.max_run_min` (default: 20 minutes in `config/defaults.yaml`). If a socket or broker connection hangs, the context unwinds, releasing the database connection.

---

## 5. Broker Authentication Failures

Broker API sessions expire periodically (daily for Indian brokers per SEBI regulatory mandate).

### Diagnosis
Inspect the maintenance log or auth status:
```bash
mycase auth status
# or review last failure in
cat data/logs/scheduler-runs.log
```
Failure entry:
```text
⚠ drift: fetching quotes: zerodha GetQuote: Incorrect `api_key` or `access_token`.
✗ FAILED — drift: fetching quotes (16m59s)
```

### Recovery: Zerodha (India)
1. Generate a new session token via TOTP auto-login or manual browser consent:
   ```bash
   mycase auth login
   ```
2. For headless environments, execute the automated TOTP script:
   ```bash
   python3 scripts/auto_login.py
   ```
3. Re-run the drift check or EOD update once tokens are updated in `config/config.json`.

### Recovery: Charles Schwab (US)
Schwab uses OAuth2 refresh tokens valid for 7 days:
1. Re-authenticate:
   ```bash
   mycase auth schwab
   ```
2. Follow the browser redirect URL prompt to store fresh tokens in `config/schwab_tokens.json`.

---

## 6. Delivery Data Healing, OHLCV Backfill & Failed Ticker Retries

Official exchange delivery volumes (NSE `MTO` records) or Yahoo Finance OHLCV bars can occasionally lag or return `null` on individual `.NS` tickers.

### Batch-Syncing Stale Delivery & Healing Stale OHLCV Records
If candidate scores were computed before official Bhavcopy delivery figures settled, or if Yahoo Finance returned `null` for recent `.NS` daily bars (`STALE_OHLCV_FEED`):
```bash
mycase pit sync-delivery --index niftytotalmarket --date YYYY-MM-DD
```
This utility:
1. Scans `v_pit_candidate_scores` for candidates whose delivery date lags `asOfDate`.
2. Batch-fetches official NSE deliverable quantities using `scripts/fetch_nse_data.py` (with atomic per-date `_bulk_<date>.json` caching and automatic `BE`/`BZ`/`ST` Trade-to-Trade backfill from `BhavCopy_NSE_CM`).
3. Updates `fundamentals` in DuckDB.
4. Recomputes delivery deltas in `pit_candidate_scores` and refreshes snapshots on disk.
5. Runs `HealStalePricesFromDelivery` to backfill any missing settled OHLCV bars in DuckDB's `prices` table (`source = 'nse_bhavcopy'`) from `data/cache/delivery/<SYM>.json` and refreshes `AuditDataHealth`.

### Retrying Failed Tickers
If transient network timeouts caused specific ticker fundamentals or price histories to fail during a screening run:
```bash
mycase pit retry --date YYYY-MM-DD
```
This identifies tickers marked with `data_fetch_failed = true` in `pit_candidate_scores`, re-fetches their records, re-scores them through the strategy engine, and updates the existing snapshot in place.

---

## 7. Execution Failures & Order Retries

If a scheduled or manual rebalance fails during live order routing (such as price limit rejections, network drops, or margin constraints):

1. The executor logs failed order payloads to `execution/<market>/errors/error_YYYYMMDD_HHMMSS.txt`.
2. Inspect the failure summary:
   ```bash
   cat execution/india/errors/error_*.txt
   ```
3. Replay only the unfilled or failed orders using the retry engine:
   ```bash
   mycase retry --file execution/india/errors/error_261105_103824.txt
   ```
4. The retry engine verifies current broker holdings before placing orders to ensure no duplicate positions are filled.

---

## 8. Summary Contingency Checklist

| Scenario | Symptom / Diagnostic | Resolution Command |
| :--- | :--- | :--- |
| **Missed Scheduled Run** | `scheduler status` shows trading days behind | `mycase scheduler run-now` |
| **LaunchAgent Not Loaded** | `scheduler doctor` reports `LaunchAgent ... is NOT loaded` | `mycase scheduler install && mycase scheduler run-now` |
| **Correct Historical Run** | Upstream data corrected or run aborted | `mycase pit update --index niftytotalmarket --method earlymb --date YYYY-MM-DD --force` |
| **Stale Run Lock** | `scheduler doctor` reports held lock with dead PID | Auto-heals on run, or `rm -f data/scheduler.lock` |
| **Auth Token Expired** | Error log: `Incorrect api_key or access_token` | `mycase auth login` (India) / `mycase auth schwab` (US) |
| **Late Delivery / `STALE_OHLCV_FEED`** | Data integrity warning on delivery delta or Yahoo `null` OHLCV bars | `mycase pit sync-delivery --index niftytotalmarket --date YYYY-MM-DD` |
| **Failed Ticker Data** | Candidates marked with `data_fetch_failed` | `mycase pit retry --date YYYY-MM-DD` |
| **Rejected Broker Orders** | Order error log in `execution/<market>/errors/` | `mycase retry --file execution/.../error_*.txt` |


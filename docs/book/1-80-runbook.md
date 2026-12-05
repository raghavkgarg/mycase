# Runbook

Practical usage guide: common workflows, every command with realistic examples, and tips for the non-obvious parts.

---

## Table of Contents

1. [Initial Setup](#1-initial-setup)
2. [Core Workflow: Pick → Optimize → Basket](#2-core-workflow)
3. [Backtesting](#3-backtesting)
4. [Performance Tracking](#4-performance-tracking)
5. [Portfolio Health & Drift Monitoring](#5-portfolio-health--drift-monitoring)
6. [Cache Management & Consolidated DuckDB](#6-cache-management)
7. [Pipeline (Full Automation)](#7-pipeline-full-automation)
7b. [Tax-Loss Harvesting (US)](#7c-tax-loss-harvesting-us)
8. [Unified Database Operations (`db`)](#8-unified-database-operations-db)
9. [Theme Lifecycle & Versioning (`theme`)](#9-theme-lifecycle--versioning-theme)
10. [Point-in-Time Quantitative Research (`pit`)](#10-point-in-time-quantitative-research-pit)
11. [Autonomous Scheduler (`scheduler`)](#11-autonomous-scheduler-scheduler)
12. [Web Dashboard Server](#12-web-dashboard-server)
13. [Command Reference](#13-command-reference)

---

## 1. Initial Setup

### Install the binary

```bash
make build && make install    # symlinks /usr/local/bin/mycase -> ./dist/mycase
mycase --version
```

`make install` builds `dist/mycase` and symlinks it into `/usr/local/bin`
(it uses `sudo` only if that directory isn't writable). The symlink is
deliberate: **mycase finds its `config/` and `data/` directories by following
the symlink back to this project tree**, so the installed `mycase` works from any
directory without copying config around.

How the home directory is resolved (precedence):

1. **`$MYCASE_HOME`** — explicit override. Point this at the project root for any
   layout the symlink trick doesn't cover.
2. **Binary-relative** — resolves the executable (following symlinks) and walks
   up from `<home>/dist/mycase` to `<home>`, accepted only if `<home>/config`
   exists. This is what makes the `/usr/local/bin` symlink resolve correctly.
3. **Current working directory** — so running from the project root still works.

`$MYCASE_CONFIG_DIR` and `$MYCASE_DATA_DIR` override the `config/` and `data/`
locations independently if you need them elsewhere.

Install variants:

```bash
make install PREFIX=~/.local     # user-local install (no sudo): ~/.local/bin/mycase
make uninstall                   # remove the /usr/local/bin/mycase symlink
make install-gopath              # go install to GOPATH/bin (set MYCASE_HOME so it finds config/ + data/)
```

**One binary, one location.** Keep `mycase` in exactly one place on your `PATH`.
`make install` targets `/usr/local/bin` and automatically removes any stale
standalone `~/go/bin/mycase` (from a prior `go install`) that would otherwise
shadow the symlink. Verify with `which mycase` — it should point at
`/usr/local/bin/mycase`. If you prefer `~/go/bin` instead, use `make install-gopath`
and set `MYCASE_HOME` (a standalone binary there can't auto-resolve `config/`).

> [!NOTE]
> A plain `go install` / copied binary has no adjacent project tree, so it can't
> auto-resolve `config/`. Either use `make install` (symlink) or set
> `MYCASE_HOME=/path/to/mycase` in your shell profile.

### Versioning

`mycase --version` reports the build's version, commit, build date, and runtime:

```
mycase version v1.2.0-4-gabc1234 (commit: abc1234, built: 2026-09-22T18:20:10Z, go1.27.0 darwin/arm64)
```

The version string is stamped at build time via `-ldflags -X` into the exported
`main.Version` / `main.GitCommit` / `main.BuildDate` vars (see the Makefile
`LDFLAGS`). `Version` is derived by `scripts/version.sh` (POSIX sh + git only):

1. **`git describe --tags --dirty`** once annotated tags exist —
   `v1.2.0` on a tag, `v1.2.0-4-gabc1234` four commits past it, `-dirty` appended
   when the tree has uncommitted changes.
2. **Pre-first-tag fallback:** `0.0.0-<commit-count>-g<sha>[-dirty]` — monotonic
   (the commit count only grows), so dev builds stay distinguishable instead of
   all reporting a static `0.0.0-dev`.
3. **Non-git fallback:** `0.0.0-unknown` (tarball/CI build with no `.git`).

`GitCommit` and `BuildDate` are always `git rev-parse --short HEAD` and a UTC
timestamp. Override the whole string for a release build with
`make build VERSION=v1.2.0`.

**Cut a release** (tags are `vMAJOR.MINOR.PATCH`, semver, always `v`-prefixed):

```bash
git tag -a v1.2.0 -m "v1.2.0"
git push --tags
make install            # rebuild + reinstall; --version now reads v1.2.0
```

> [!NOTE]
> This scheme (exported vars + `scripts/version.sh` + the LDFLAGS block) is the
> intended standard across the sibling Go projects; `scripts/version.sh` is the
> copy-paste unit. Roll it out per-repo deliberately.

### Authenticate with Zerodha (live mode only)

Run the interactive authentication utility to link your Zerodha Kite Connect account:

```bash
mycase auth
```
1. Enter your Zerodha Kite API Key & API Secret (if prompted for first time).
2. The browser automatically opens the Zerodha login page.
3. Log in and authorize — local server handles the callback automatically on `http://localhost:8000`.
4. Saves API key, secret, and generated `access_token` to `config/config.json`.

> [!NOTE]
> Zerodha Kite access tokens expire daily. If any `--live` command returns `Incorrect api_key or access_token`, simply re-run `mycase auth` to refresh your token for the day.

Dry-run mode works without credentials — commands fall back to `MockBroker` silently when run without `--live`.

### Authenticate with Schwab (US market, live mode only)

Schwab involves **two completely separate logins** — this is the most common point
of confusion, so keep them straight:

| | Developer Portal | `mycase auth --broker schwab` |
|---|---|---|
| **Log in as** | Your *developer* account (e.g. `you@example.com`) | Your *real Schwab brokerage* account |
| **Purpose** | Register/configure the **app** — issues the App Key (`client_id`) + App Secret (`client_secret`) | Authorize *your app* to act on *your brokerage account*; produces OAuth tokens |
| **Used by** | You, in a browser, rarely (setup + secret rotation) | The `mycase` binary, whenever tokens expire (~weekly) |
| **Lives at** | developer.schwab.com | `config/schwab_token.json` (auto-written) |

The App Key/Secret prove **which application** is asking. Your brokerage login proves
**who owns the data**. Both are required, at different steps of the OAuth flow.

**Setup:**

1. Register an app at developer.schwab.com. Set the callback URL to
   `https://127.0.0.1:8443/callback` and wait until the app status is
   **"Ready For Use"** (a pending app fails with `invalid_client`).
2. Copy the App Key and App Secret into `config/schwab.json`
   (see `config/reference/us/schwab.json.example`):
   ```json
   {
     "client_id": "your_schwab_app_key",
     "client_secret": "your_schwab_app_secret",
     "callback_url": "https://127.0.0.1:8443/callback"
   }
   ```
3. Run the auth flow:
   ```bash
   mycase auth --broker schwab
   ```
4. The browser opens Schwab's login. **Log in with your real brokerage account**
   and select the account(s) to authorize. The local callback server captures the
   code, exchanges it for tokens, and writes `config/schwab_token.json`.

> [!IMPORTANT]
> Your browser will warn about the local callback's self-signed certificate
> ("unknown certificate"). This is expected — the callback server is `127.0.0.1`
> only. Click through the warning (**Advanced → proceed to 127.0.0.1**) **quickly
> and do not reload the success page**. Schwab authorization codes are single-use
> and expire in seconds; a slow click-through or a page reload will fail the
> exchange with `invalid_grant`.

> [!NOTE]
> Schwab access tokens expire in 30 minutes and refresh automatically. The
> **refresh token expires in ~7 days**, so plan to re-run `mycase auth --broker
> schwab` roughly weekly. `config/schwab.json` and `config/schwab_token.json` are
> both gitignored — never commit them.

**Troubleshooting the OAuth exchange** (the error appears *after* `✓ Authorization
code received`, on the server-to-server token exchange — it is unrelated to which
brokerage accounts you selected, and unrelated to the local TLS "unknown
certificate" log line, which is harmless):

| Error at exchange | Meaning | Fix |
|---|---|---|
| `401 invalid_client` | Schwab rejected the **app** credentials | Check `client_id`/`client_secret` in `config/schwab.json` for a **typo** (a single wrong/missing character in the secret does this); confirm the pair matches the portal and the app is "Ready For Use" |
| `400 invalid_grant` / `unsupported_token_type` | The **authorization code** was invalid, already used, or expired | The flow **auto-retries the browser round-trip once** to fetch a fresh code. If it still fails, re-run `mycase auth --broker schwab` and clear the cert warning faster (codes expire in ~30s); don't reload the callback page |

> [!NOTE]
> `config/schwab_token.json` is a **separate file** from `config/schwab.json`.
> The app credentials live in `schwab.json`; the OAuth tokens are written to
> `schwab_token.json` by the auth flow. Tokens are never read from `schwab.json`.
> If you see `no valid token found: open .../config/schwab_token.json: no such
> file`, you simply haven't completed `mycase auth --broker schwab` yet.

### Edit `config/pipeline.yaml`

```yaml
# Select constituents via built-in indices OR custom CSV / Excel (.xlsx) files
indices: [smallcap250]
# Or specify custom files:
# file: data/qtum.xlsx
# files: [data/qtum.xlsx, data/my_universe.csv]

method: multibagger
top_n: 15
capital: 500000
rebalance_tolerance: 0.10     # 0.10% weight tolerance for rebalancing bands
hysteresis_buffer: 5           # allow existing holdings to be up to rank 20 before exit

alerts:
  drift_threshold: 0.05        # alert when drift index > 5%
  channels: [telegram]
  telegram_bot_token: "..."    # or: export MYCASE_TELEGRAM_TOKEN=...
  telegram_chat_id: "..."
```

---

## 2. Core Workflow

### Step 1: Pick stocks

```bash
# Pick top 15 multibagger candidates from NSE SmallCap 250
mycase pick --index smallcap250 --method multibagger --top 15

# Pick from a custom CSV or Excel (.xlsx) file of tickers (auto-converted seamlessly)
mycase pick --file data/qtum.xlsx --method multibagger --top 10
mycase pick --file data/universe.csv --method balanced --top 20

# Convert an ETF / broker Excel file to clean CSV using the helper tool
mycase convert data/qtum.xlsx data/qtum.csv

# Pick with hysteresis (existing golden copy protects current holdings)
mycase pick --index smallcap250 --golden data/microsmall.csv \
    --method multibagger --top 15 --hysteresis-buffer 5

# Pick from NSE MidCap 150, aggressive strategy
mycase pick --index midcap150 --method aggressive --top 10

# Pick top 20 US quality-momentum stocks from S&P 500
mycase pick --index sp500 --method us_quality_momentum --top 20

# Pick US stocks with hysteresis (protect existing US holdings)
mycase pick --index sp500 --method us_quality_momentum --top 20 \
    --golden data/us_portfolio.csv --hysteresis-buffer 5
```

Output goes to `data/candidates/index_picks/{index}_{method}_{date}.csv`.

**Indices**: `nifty50`, `nifty100`, `nifty500`, `smallcap250`, `midcap150`, `microcap250`, `sp500`

**Methods**: `balanced`, `aggressive`, `conservative`, `multibagger`, `value`, `us_quality_momentum`

### Step 2: Optimize weights

```bash
# Optimize with MFS multi-factor, 15% max per stock
mycase optimize --file data/candidates/index_picks/smallcap250_multibagger_2026-07-20.csv \
    --method mfs --cap 0.15

# Inverse-volatility, no cap
mycase optimize --file data/my_picks.csv --method volatility

# Update an existing golden copy (weight-only update, preserves all tickers)
mycase optimize --file data/candidates/... --method mfs --golden data/microsmall.csv

# Remove a stock from the golden copy
mycase optimize --file data/microsmall.csv --remove "NSE:SUZLON"
```

### Step 3: Preview or execute basket orders

```bash
# Dry-run (default): shows what orders would be placed, cost summary, tax warnings
mycase basket data/microsmall

# Live execution via Zerodha
mycase basket --live data/microsmall

# Use specific CSV path
mycase basket --file data/candidates/my_new_basket.csv

# Auto-accept safe defaults for shared holdings across themes (--yes)
mycase basket --live --yes data/aitheme.csv

# Override specific shared symbol buy quantities (--shares)
mycase basket --live --shares "LIQUIDCASE:318,NETWEB:0" data/aitheme.csv

# US portfolio: sequence orders to harvest losses first, flag wash sales
mycase basket --live --tax-optimize data/us_quality
```

The basket command automatically:
- **Cross-Theme Shared Holding Audit & Protection**: When multiple themes in `config/reference/india/themes.json` share securities (e.g. `LIQUIDCASE` cash ETF or overlapping equities like `NETWEB`), prints an upfront audit table reconciling gross vs net baseline value, isolates other themes' units, and protects other themes' active holdings from being accidentally liquidated upon an exit.
- Filters micro-transactions where `cost/value > 0.5%` (DP charge dominates small sell orders)
- Prints STCG/LTCG warnings for sell orders based on Finance Act 2024 rates (India) or federal ST/LT rates (US)
- Shows total transaction cost summary

With `--tax-optimize` (US only), it reorders the batch so loss-harvesting sells execute before gain sells and buys, and warns if a buy would repurchase a security sold at a loss (wash sale). This uses the FIFO lots from `mycase tax import` (see §7b), so US sell warnings show real short/long-term status and cost basis instead of "Unknown".

---

## 3. Backtesting

```bash
# 3-year quarterly backtest vs Nifty 50
mycase backtest --file data/microsmall.csv --capital 500000 \
    --from 2022-01-01 --rebalance quarterly --benchmark ^NSEI

# Monthly rebalance, 0.1% slippage per trade
mycase backtest --file data/microsmall.csv --capital 1000000 \
    --from 2023-01-01 --to 2026-01-01 \
    --rebalance monthly --slippage 0.1 --benchmark ^CNXSC

# Drift-triggered rebalance (fires when any stock drifts > 5% from target)
mycase backtest --file data/microsmall.csv --capital 500000 \
    --from 2023-06-01 --rebalance drift-triggered --drift-threshold 5.0

# Use portfolio name shorthand
mycase backtest microsmall --capital 500000 --from 2022-01-01
```

**Output includes**: Total Return, CAGR, Max Drawdown, Sharpe, Sortino, Calmar, Alpha, Beta, year-by-year breakdown.

**Benchmarks**: `^NSEI` (Nifty 50), `^CNXSC` (Nifty SmallCap 250), `^CNXMID` (Nifty MidCap 150)

**Note on slippage**: Default is 0 (no slippage). For realistic simulation, use 0.05–0.1%. Slippage applies on every buy and sell during rebalancing.

---

## 4. Performance Tracking

Track P&L from a specific purchase date to now:

```bash
# From a specific date (daily close mode)
mycase performance --file data/microsmall.csv --capital 500000 --date 2025-01-15

# From a specific time today (intraday mode, within 7 days)
mycase performance --file data/microsmall.csv --capital 500000 \
    --date 2026-07-18 --time 09:30

# Date formats: YYYY-MM-DD or YYYYMMDD
mycase performance --file data/microsmall.csv --capital 500000 --date 20250115
```

For purchase dates > 7 days ago, the command automatically switches to daily close mode and selects the appropriate Yahoo Finance range (1mo/3mo/6mo/1y/2y/5y).

### Holdings Snapshot

View current Zerodha portfolio holdings grouped by theme (`config/reference/india/themes.json`) with P&L and allocation breakdown:

```bash
# Dry-run / mock holdings snapshot
mycase holdings

# Live holdings snapshot directly from Zerodha account
mycase holdings --live
```

Snapshots are automatically formatted and saved to `holding/holding_YYYYMMDD.txt`.

---

## 5. Portfolio Health & Drift Monitoring

### Interactive 4-Pillar Health Simulation

Run an interactive portfolio health simulation scoring holdings across 4 pillars (Capital Stall, Fundamental Drift, Valuation Stretch, Risk/Volatility):

```bash
# Basic interactive health simulation
mycase monitor --file data/microsmall.csv --interactive

# Specify strategy preset and simulation start date
mycase monitor --file data/microsmall.csv --interactive --strategy multibagger --date 2026-01-01

# Run with style preset (hyper-aggressive, moderate, passive) and custom capital
mycase monitor --file data/microsmall.csv --style hyper-aggressive --capital 500000
```

### Drift Monitoring Daemon

The daemon checks drift at 15:45 IST daily (post-market close) and sends alerts when `DriftIndex > threshold`.

### One-shot check (no loop)

```bash
# Check drift against mock holdings (uses the active market's default portfolio)
mycase daemon check

# Check drift against live holdings
mycase daemon check --live

# Override the portfolio the drift compares against
mycase daemon check --live --file data/us_portfolio.csv
```

**Which portfolio does drift compare against?** Resolution precedence:
`--file` flag > `alerts.portfolio_file` in `config/pipeline.yaml` > the active market's
`default_golden` in `config/defaults.yaml`. The `default_golden` fallback keys off
`active_market`, so a US run (`active_market: us`) compares against `data/us_portfolio.csv`
and an India run against `data/microsmall.csv` — automatically, without a flag. This is what
keeps drift market-aware: a US run must never fall through to the India NSE basket (which
produces a meaningless sentinel `DriftIndex = 0.5` because no `US:*` holding matches an
`NSE:*` basket key).

### Install as system service

```bash
# macOS (launchd): writes ~/Library/LaunchAgents/com.mycase.daemon.plist
mycase daemon install
launchctl load ~/Library/LaunchAgents/com.mycase.daemon.plist

# Linux: prints systemd unit — pipe to systemd or copy manually
mycase daemon install > /etc/systemd/system/mycase.service
systemctl enable --now mycase
```

### Manual start/stop

```bash
mycase daemon start          # blocking loop, use tmux or background it
mycase daemon status         # show last check from data/state/daemon_state.json
mycase daemon stop           # sends SIGTERM to running daemon
mycase daemon uninstall      # removes launchd plist
```

### Drift threshold

Set in `config/pipeline.yaml`:
```yaml
alerts:
  drift_threshold: 0.05   # 5% total variation distance triggers alert
```

`DriftIndex = 0.05` means 5% of the portfolio value has drifted to the wrong stock. At `0.10` it's a significant rebalancing signal.

---

## 6. Cache Management


```bash

# Show cache state: row counts and last fetch timestamps per ticker
mycase cache status

# Clear a specific ticker (forces re-fetch next time)
mycase cache clear --ticker NSE:TCS

# Wipe the entire price cache
mycase cache clear --all
```

The unified DuckDB database (`data/mycase.db`) stores:
- **Prices**: permanent for historical dates; same-day freshness for today's prices
- **Fundamentals**: 24h TTL (re-fetched if older than 24 hours)
- **Date-range queries** (used by backtest): historical ranges never expire
- **Metadata**: tracked in `cache_meta` with validated date bounds to guarantee cache integrity

---

## 7. Pipeline (Full Automation)

```bash
# Go to Project
cd /Users/raghavgarg/Projects/mygo/mycase

# Run all steps configured in config/pipeline.yaml (default config path)
mycase pipeline

# Run with a custom configuration YAML path
mycase pipeline --config config/pipeline.yaml

# Run directly via go run (without installing the binary)
go run main.go pipeline --config config/pipeline.yaml

# Run via Makefile
make run ARGS="pipeline"

# Override specific params from pipeline.yaml via CLI flags
mycase pipeline --index nifty500 --method aggressive --top 10 --capital 1000000

# Start directly from execution steps (auth + basket execution)
mycase pipeline --exec-only
```

`config/pipeline.yaml` supports selecting constituents by `indices`, `file` (single custom CSV/XLSX), `files` (multiple custom files), or combining `indices` and `files` together.

### 11-Step Automated Pipeline Architecture

When running multi-index pipelines (e.g. `microcap250` + `small250` into `microsmall.csv`), the automated runner executes an 11-step end-to-end selection, pruning, report generation, and trade execution workflow:

1. **Step 1/11 — Initial Candidate Pick (Primary Source)**:
   - Downloads/loads universe constituents (e.g., `microcap250`).
   - Fetches 1Y price history and Yahoo Finance fundamentals (ROCE, CROIC, DSO, Debt/Equity, Promoter Pledging).
   - Applies Hard Safety Filters (`config/defaults.yaml`) to eliminate non-compliant stocks.
   - Calculates 100-point Relative Scoring Matrix with Sector Caps and Hysteresis Buffer.
   - Saves index pick results to `data/candidates/index_picks/<source>_<strategy>.csv` and selection reasons report to `report/<universe>/executions/<date>_01_selection_reasons.txt`.

2. **Step 2/11 — Candidate Pick (Secondary Source)**:
   - Evaluates second universe (e.g., `small250`) through identical safety filters and scoring models.
   - Saves index pick results to `data/candidates/index_picks/<source>_<strategy>.csv`.

3. **Step 3/11 — Multi-Source Candidate Combination**:
   - Merges candidate sets from Steps 1 & 2 into temporary combined file `data/candidates/temp/combine_<goldenBase>.csv`.

4. **Step 4/11 — Combined Proposal Selection (Top N + 5 Draft)**:
   - Evaluates combined pool against golden copy holdings with hysteresis buffer.
   - Selects draft Top $N+5$ proposal (e.g., Top 25) to allow manual review room.
   - Saves draft proposal to `data/candidates/proposals/<date>_<goldenBase>_<strategy>.csv`.
   - Prompts user if they want to manually remove any unwanted shares before weight optimization.

5. **Step 5/11 — Proposal Pruning to Top N & Single Portfolio Comparison**:
   - Prunes draft proposal down to exact Top $N$ target (e.g., Top 20).
   - Calculates normalized target portfolio weights and saves optimized file `data/candidates/proposals/<date>_<goldenBase>_<strategy>_optim.csv`.
   - Generates automated Scuttlebutt research check (`..._scuttlebutt.txt`).
   - **Prints the single consolidated `PORTFOLIO COMPARISON REPORT` table to stdout** and saves it to `report/<goldenBase>_<strategy>/executions/<date>_02_comparison.txt`.

6. **Step 6/11 — Golden Copy Update & Automated Backup**:
   - Prompts user to open and review the saved comparison report.
   - Upon confirmation (`y`), creates a timestamped safety backup in `data/backups/<goldenBase>/bk_<timestamp>.csv`.
   - Merges newly selected candidates into golden copy (`data/<goldenBase>.csv`).
   - Retains exited tickers at `0.0000` weight to trigger liquidation orders.

7. **Step 7/11 — Explanation & Portfolio Report Generation**:
   - Generates comprehensive portfolio breakdown and saves report to `report/<goldenBase>_<strategy>/executions/<date>_03_portfolio_report.txt`.

8. **Step 8/11 — Capital & Purchase Performance Simulation**:
   - Prompts for initial capital and purchase date.
   - Simulates holding performance against market benchmarks (`^NSEI`).

9. **Step 9/11 — 4-Pillar Health & Drift Monitoring Simulation**:
   - Evaluates portfolio against historical backtest or custom date timeframe.
   - Scores Capital Stall, Fundamental Drift, Valuation Stretch, and Volatility pillars.
   - Saves simulation report to `report/<goldenBase>_<strategy>/simulations/<timestamp>_monitoring.txt`.

10. **Step 10/11 — Zerodha Authentication Setup**:
    - Launches browser OAuth flow via `mycase auth` if token expired (skipped automatically for US market portfolios).

11. **Step 11/11 — Live / Dry-Run Basket Order Execution**:
    - Previews or executes Zerodha basket orders via Kite API.
    - Applies micro-transaction cost filter (`cost/value > 0.5%`) and prints STCG/LTCG tax alerts.

The pipeline runs shared in-memory data fetching and one DuckDB connection across all 11 steps for maximum efficiency.

---

## 7b. Autopilot (Scheduled Non-Interactive Pipeline)

The autopilot runs the same pick → optimize → merge → compute-orders steps as the interactive pipeline, but without any user prompts. It generates a proposal, sends an alert, and waits for confirmation.

### Run manually (one-shot)

```bash
# Dry-run with mock broker (for testing)
mycase autopilot run --skip-trading-day-check

# Live run (uses real holdings/quotes for order computation)
mycase autopilot run --live
```

### Check status

```bash
mycase autopilot status
```

Shows: pending proposal details, expiry countdown, and next scheduled run date.

### Confirm or dismiss proposals

Proposals are confirmed via the web dashboard (`http://localhost:8080/#/rebalance`) or dismissed via CLI:

```bash
mycase autopilot dismiss
```

### Install as scheduled service

```bash
# macOS (launchd): fires quarterly on Jan 2, Apr 2, Jul 2, Oct 2 at 10:00 IST
mycase autopilot install
launchctl load ~/Library/LaunchAgents/com.mycase.autopilot.plist

# Linux: prints systemd unit + timer
mycase autopilot install
```

### Uninstall

```bash
mycase autopilot uninstall
```

### Configuration

Add to `config/pipeline.yaml`:

```yaml
schedule:
  frequency: quarterly          # quarterly, monthly, or drift-triggered
  day: first_trading_day        # first_trading_day, last_trading_day, or day number
  notify: [telegram]            # alert channels
  auto_execute: false           # true = skip confirmation (dangerous)
  drift_trigger_pct: 15         # mid-quarter drift % for early rebalance (0 = disabled)
  proposal_ttl_days: 7          # days before proposal expires
```

### Workflow

1. Autopilot fires (scheduled or manual)
2. If not a trading day → skips, retries next day
3. Runs stock selection → weight optimization → golden copy merge
4. Computes rebalance orders against live holdings
5. Saves proposal to `data/autopilot/pending_proposal.json`
6. Sends Telegram/Discord alert with summary + dashboard link
7. Investor reviews at `http://localhost:8080/#/rebalance`
8. Clicks "Confirm & Execute" → orders placed via broker
9. Confirmation alert sent

---

## 7c. Tax-Loss Harvesting (US)

FIFO lot tracking and tax-loss harvesting for US portfolios. Requires Schwab auth (`mycase auth --broker schwab`).

```bash
# 1. Import transaction history and build FIFO lots (run after auth, then quarterly)
mycase tax import --broker schwab --years 3

# 2. Review open lots + realized gains (YTD and all-time, short/long-term split)
mycase tax status

# 3. Find harvestable losses with estimated tax saving + substitute suggestions
mycase tax harvest --min-loss 50
```

Then, when rebalancing, add `--tax-optimize` to sequence loss sells first and flag wash sales:

```bash
mycase basket --live --tax-optimize data/us_quality
```

Notes:
- **Lots are derived state.** `tax import` recomputes lots and realized gains from the full stored transaction history every run, so re-importing is safe and idempotent (keyed on Schwab `activityId`).
- **Wash-sale rule.** A loss is disallowed if you buy the same (or substantially identical) security within 30 days before or after the loss sale. `tax harvest` flags at-risk positions; `basket --tax-optimize` warns if a buy in the batch would trigger one. The tool advises — it does not block.
- **Substitutes.** Harvest suggestions propose a same-sector name from the universe that you don't already hold, to keep factor exposure without repurchasing the sold security.
- **Coverage limits.** Schwab positions expose only a blended average price; accurate lots depend on the `/transactions` history. Positions older than the account's transaction window can't be reconstructed. Sells with no matching buy history are reported as warnings, not fabricated lots.

The dashboard **Tax** tab (`#/tax`) shows the same data: realized gains (YTD + all-time), harvest candidates, a wash-sale calendar, and open lots with unrealized P&L.

---

---

## 8. Unified Database Operations (`db`)

All market data, quantitative research snapshots, pipeline staging, and theme history reside in a single ACID-compliant DuckDB database: **`data/mycase.db`**.

```bash
# View table row counts, domain layers, and online status across all 14 tables/views
mycase db stats

# Run unified EOD update across market cache, PIT screening, and theme sync
mycase db update --all --index niftytotalmarket --method earlymb --top 10

# Shorthand via top-level flags:
mycase --database --update
# or:
mycase -db -u

# Preview update sequence without writing to DuckDB:
mycase db update --dry-run

# Audit trailing |1D return| > 40% price spikes, remove phantom 0-volume bars, rescale splits,
# or record/list verified corporate demerger exemptions (`price_spike_exceptions`):
mycase db audit-prices --since 2025-10-01
mycase db audit-prices --list-exceptions
mycase db audit-prices --ignore-ticker NSE:TRIVENI --ignore-date 2026-07-22 --ignore-kind DEMERGER --ignore-note "1:3 TPTL spin-off"

# Manage persistent manual checks (`manual_interventions`) surfaced in pit analysis System Health:
mycase db checks
mycase db checks --add "Verify US:MRNA gap" --id us-mrna --scope US --hint "mycase db audit-prices"
mycase db checks --resolve us-mrna --note "Verified corporate action"
```

The database partitions into 4 architectural domains:
1. **Market Data Cache & Governance**: `prices`, `fundamentals`, `cache_meta`, `delivery_series`, `price_spike_exceptions`, `manual_interventions`
2. **PIT Quant Research**: `pit_runs`, `pit_candidate_scores`, `pit_data_health`, `v_pit_candidate_scores`, `v_pit_runs`, `index_constituents`
3. **Pipeline Staging**: `pipeline_runs`, `index_picks`, `proposals`, `selections`
4. **Theme Lifecycle**: `theme_rebalances`, `theme_history`

---

## 9. Theme Lifecycle & Versioning (`theme`)

Manage active investment themes (configured in `config/reference/india/themes.json`) with version-controlled constituent turnover and rebalance history.

```bash
# Display active constituent roster and weight breakdown for a theme
mycase theme show microsmall

# Display chronological rebalance history, dates, sources, turnover %, and status (PROPOSED vs COMMITTED)
mycase theme history microsmall

# Synchronize or backfill theme rebalances from proposal CSVs into mycase.db
mycase theme sync

# Filter by exit state (e.g. view dropped constituents)
mycase theme show microsmall --exited
```

> **Pipeline Execution Guard**: Proposals generated by `mycase pipeline` are recorded with `Status = PROPOSED` and isolated from active holdings until confirmed and executed via `mycase basket`, which promotes the version to `COMMITTED`. Unexecuted proposals never skew return calculations or cross-theme shared holdings.

---

## 10. Point-in-Time Quantitative Research (`pit`)

Institutional-grade quantitative research framework that evaluates stocks using 2-stage gating and invariant 4-pillar scoring.

```bash
# Run daily PIT screening and persist candidate scores to data/mycase.db
mycase pit update --index niftytotalmarket --method earlymb --top 10

# Query rolling empirical score quantiles (P40, P50, P75, P90) across Stage-1 survivors
# (Uses dynamic SQL views to query sub-indices on-the-fly with zero row duplication!)
mycase pit stats --index microcap250 --method earlymb
mycase pit stats --index smallcap250 --method earlymb
mycase pit stats --index NIFTY50 --method earlymb

# Inspect chronological score, VCP ATR tightness, and RVOL trajectory for a specific stock
mycase pit stats --ticker INOXINDIA

# Targeted recovery: re-fetch and re-score failed candidates without re-evaluating 750 stocks
mycase pit retry --index niftytotalmarket --method earlymb --date 2026-09-10

# Run deep quantitative deduction analysis (daily Parts A-C/E default, or --audit/--full for Parts A-E + --report auto)
mycase pit analysis --index niftytotalmarket --method earlymb
mycase pit analysis --index niftytotalmarket --method earlymb --audit --report auto
mycase pit analysis --index niftytotalmarket --method earlymb --full-history

# Recompute only price-derived metrics (Comp RS, VCP, scores) strictly <= as_of_date without mutating Stage-1 outcomes
mycase pit recompute-prices --index niftytotalmarket --method earlymb

# Inspect standalone curated LAUNCHPAD-ARMED ignitions (--all for every session, --raw for unfiltered triggers)
mycase pit --index niftytotalmarket --method earlymb --armed
```

---

## 11. Autonomous Scheduler (`scheduler`)

The autonomous **scheduler** replaces manual daily terminal commands and the old
`daily_sync.sh` shell script. A single OS timer fires `mycase scheduler run-now` once per
trading day at the market close (+ offset); that one process runs all three cadences in
order and exits. It **replaces the separate `daemon install` and `autopilot install`
units** — if either is installed, uninstall it to avoid duplicate runs.

### Choosing a market path (US or India)

The active market path is selected by **one file — `config/defaults.yaml`** (`active_market: india` or `active_market: us`) — which drives
the broker, the market clock (NYSE vs NSE), the daily EOD index/method, and which pipeline
configuration the rebalance/drift cadences use. Two committed presets make switching a one-liner:

```bash
make use-us       # Schwab / NYSE / sp500 / us_quality_momentum / pipeline.yaml
make use-india    # Zerodha / NSE / niftytotalmarket / multibagger / pipeline.yaml
```

Each updates `active_market` in `config/defaults.yaml`. After switching,
re-run `make scheduler-install` so the timer's fire time (16:15 ET for NYSE vs 17:30 IST for NSE) and pipeline pick up the change.

### Run manually / recover a missed day

`run-now` does today's due work once and exits — it's what the OS timer invokes and what
you run by hand to recover (e.g. the machine was off at the scheduled close):

```bash
mycase scheduler run-now              # live broker + real data (default)
mycase scheduler run-now --dry-run    # preview which cadences would run; fetch/write nothing
mycase scheduler run-now --mock       # non-live broker (drift/rebalance become meaningless)
```

`run-now` and the OS timer share `data/state/scheduler_state.json` and guard on it, so running
manually while the timer is installed is safe — a cadence already completed for the day is
skipped, not repeated. Use `--dry-run` first if you want to see the plan without side
effects; it works even without valid live-broker tokens.

**On a missed day:** the next `run-now` (timer-fired on wake, or manual) runs a single fresh
EOD to get **current** — it does *not* backfill one run per missed day, by design. Prices
self-heal (the range fetch pulls any missing daily bars), fundamentals only change on filing
dates (a fresh fetch supersedes the miss), and a historical daily PIT snapshot *cannot* be
faithfully reconstructed with today's fundamentals — so an honest gap is preferred over a
fabricated one. Since the strategy rebalances quarterly, a one/two-day gap in daily
snapshots does not affect decisions. `scheduler status` reports how many trading days the
EOD is behind so you know to run once.

> `make build` auto-reloads the installed scheduler LaunchAgent (bootout + bootstrap) so
> launchd always runs the freshly built binary — the guard against a stale/newer binary
> than the one launchd registered. It also refreshes the `/usr/local/bin/mycase` symlink if
> it already exists. Both steps are passive: a plain build never creates the symlink or the
> agent from scratch (no unexpected sudo) — use `make install` / `make scheduler-install`
> for that.

### Install / status / uninstall

```bash
make scheduler-install     # build + install/reload the daily OS timer (idempotent)
make scheduler-status      # last completed EOD / drift / rebalance day + staleness
make scheduler-uninstall   # remove the timer

# equivalently, on the binary directly:
mycase scheduler install
mycase scheduler status
mycase scheduler uninstall
```

`scheduler status` prints the last completed day per cadence and, if the EOD is behind the
latest settled trading day, a warning naming how many trading days behind plus the recovery
command (`mycase scheduler run-now`).

### Preflight & resilience

**`scheduler doctor`** is a read-only preflight — it fetches nothing, writes nothing, and
never touches the live broker. Run it when a scheduled pass looks wrong, after switching
market paths, or before relying on a fresh install:

```bash
mycase scheduler doctor
```

It reports:

- **Resolved paths** — home, config dir, data dir, cache DB. This is the fast answer to
  "is this binary looking at the project's `data/`, or a stray `dist/data/`?" (the
  home-resolution gotcha: run via `make run` or the installed `/usr/local/bin/mycase`
  symlink, not a bare `./dist/mycase` from the wrong CWD).
- **Cache DB** — opens cleanly, or a conflicting-writer lock is held by another process.
- **Run-lock** — held (a run is in progress or stuck), stale (dead PID, self-heals next
  run), or absent.
- **Legacy launchd units** — flags `com.mycase.daemon` / `com.mycase.autopilot` if still
  loaded; those duplicate the scheduler's cadences and risk two writers colliding. The fix
  (`launchctl bootout …`) is printed inline.
- **Scheduler unit** — whether the LaunchAgent is loaded, and whether the binary it points
  at matches this tree's `dist/mycase` (catches launchd running a stale binary).
- **Holiday calendar** — whether it is seeded; an empty calendar silently degrades
  trading-day gating to weekend-only.

**Single-instance lock.** `run-now` takes a PID lock (`data/scheduler.lock`) for the whole
pass. A stray manual run overlapping the scheduled fire **refuses cleanly** ("another
scheduler run is in progress (pid N)") instead of starting work and colliding on DuckDB's
single-writer lock. A lock left by a killed run (battery, forced sleep) records a dead PID
and **self-heals** — the next run detects the dead holder, reclaims it, and proceeds.
`--dry-run` never locks (a preview shouldn't be blocked).

**Run deadline.** Each `run-now` pass is bounded by `scheduler.max_run_min` (default 20).
If it elapses, the run's context is cancelled — the cancellation propagates through the
broker rate-limiter and every outbound HTTP call, so a hung socket or dead broker unwinds
the pass and **releases the DB lock** rather than sitting on it indefinitely.

**Failure & re-auth alerts.** A cadence failure is logged and swallowed (one bad stage never
blocks the others), but persistent failure is surfaced, not silent. After
`scheduler.fail_alert_after` consecutive failures of a cadence (default 3) an alert is
dispatched through the configured channels (pipeline YAML `alerts.channels`), once per
failure streak, reset on the next success. An **auth failure** (Schwab refresh token expired
or revoked) alerts on the *first* occurrence with an actionable message — it never
self-heals, so the fix is to re-run `mycase auth --broker schwab` on the host.

### Run history — the maintenance log

Each pass appends a human-readable block to `data/logs/scheduler-runs.log` (opt-in via
`scheduler.enable_report` in `config/defaults.yaml`, on by default; override the path with
`scheduler.report_path`). This is the fast "did last night's run work?" view — distinct from
the JSONL slog file (`data/logs/mycase-*.jsonl`), which is the machine-readable diagnostic
channel. One dated block per pass, one indented line per cadence with counts + duration,
`⚠` for non-fatal warnings, and a final `✓ SUCCESS in <dur>` or `✗ FAILED — <cadence>:
<err>`:

```
──── Wed 2026-09-23 20:15 ────
  [eod]     3 method(s) screened; 2/500 integrity flags; 4 theme(s) synced in 5m12s
  [drift]   drift index 0.0830; portfolio 512340.00 across 20 holdings in 1.4s
  ✓ SUCCESS in 5m14s
```

A failing cadence is logged and swallowed (one bad stage never blocks the others), but its
error still appears in the block and flips the summary to `✗ FAILED`. Reporting never fails
the run: a write error is logged and ignored, and an empty catch-up tick writes nothing.

On macOS, `install` writes `~/Library/LaunchAgents/com.mycase.scheduler.plist` (a
`StartCalendarInterval` LaunchAgent) and loads it with `launchctl bootstrap gui/$UID`;
`uninstall` uses `launchctl bootout`. On Linux it prints a systemd `oneshot` service + a
daily `OnCalendar` timer to install manually. The committed template is
`scripts/com.mycase.scheduler.plist.tmpl` (the authoritative copy is embedded in the
binary at `cmd/scheduler_plist.tmpl`).

The install computes the fire time from the **active market's** close cutoff + offset and
converts it to the **machine's local wall-clock time** (what launchd/systemd expect). For a
machine in US Eastern time: US path fires 16:15 ET (NYSE 16:00 + 15m); India path fires
07:00 ET (NSE 17:00 IST + 30m, converted). Re-run `make scheduler-install` after a DST
change so the fixed local time stays aligned.

### Why a one-shot, not a resident daemon

launchd/systemd own *when* to fire and handle sleep/wake correctly (a job missed while the
laptop slept fires on wake); the `run-now` process owns *what* runs and in what order.
Because the ordered EOD → drift → rebalance pass is a single process doing sequential calls,
the one-shot preserves all cross-cadence coordination while dropping the fragile in-process
`time.After` loop. `mycase scheduler daemon` (the older keep-alive loop) remains available
for a future intraday-reactive case but is no longer what `install` uses.

### Cadences (coordinated in one `run-now` pass)

1. **Daily EOD update** — refreshes the DuckDB cache/snapshot (screening + self-heal +
   theme sync, via `pkg/eod`). Its user-facing pick banner/tables are redirected to the log
   at debug level so the scheduler's stdout/log stays clean.
2. **Daily drift check** — runs *after* the same day's EOD (so it reads a fresh cache);
   alerts if the portfolio has drifted beyond threshold.
3. **Quarterly/monthly rebalance** — produces an autopilot proposal; a rebalance day forces
   an EOD first. **Investor-in-the-loop:** it never places orders unless `auto_execute` is
   set in the pipeline YAML *and* the run is `--live`; otherwise you confirm via the
   dashboard.

### Trading-day awareness & catch-up

Every cadence is gated on the holiday-aware market calendar (`marketcal` + the active
market's clock), so weekends and the exchange holidays in the `holidays` table of
`mycase.db` are skipped uniformly — no hand-maintained holiday list in a shell script. Each
`tick` first runs a **catch-up** EOD if a close was missed (machine asleep), guarded by
`data/state/scheduler_state.json` so a cadence never double-runs on the same trading day.

### Holiday calendar (operator-maintained)

Exchange holidays are the **single source of truth in the `holidays` table** of
`data/mycase.db` — there is no committed holiday file. `broker.TradingClock()` reads it (via
`DBHolidayProvider`) and attaches the dates to the market clock. **An empty table degrades
to weekend-only** (no error): the system still runs, but only weekends are treated as
non-trading until you seed the calendar. Seeding and the yearly refresh are an **operator
responsibility**, because the authoritative calendar comes from each exchange in whatever
format it publishes (CSV, an annual circular, an HTML table) — the product deliberately
ships no importer that would bless one intermediate format.

Table shape:

```sql
CREATE TABLE IF NOT EXISTS holidays (
    exchange VARCHAR NOT NULL,   -- 'NYSE' | 'NSE'
    date     VARCHAR NOT NULL,   -- 'YYYY-MM-DD' in the exchange's local tz
    PRIMARY KEY (exchange, date)
);
```

Yearly workflow (per exchange):

1. Pull the official full-day-closure calendar — NYSE:
   `https://www.nyse.com/markets/hours-calendars`; NSE: the annual NSE trading-holiday
   circular. Omit early-close half-days (the market is open) and weekend-falling holidays
   (already non-trading).
2. Land the dates with the `duckdb` CLI (idempotent — `ON CONFLICT DO NOTHING`):

   ```bash
   duckdb data/mycase.db "INSERT INTO holidays (exchange, date) VALUES
     ('NYSE','2028-01-01'), ('NYSE','2028-01-17') ON CONFLICT DO NOTHING;"
   ```

   (Or use a CSV the exchange provides:
   `INSERT INTO holidays SELECT 'NYSE', column0 FROM read_csv('nyse_2028.csv') ON CONFLICT DO NOTHING;`)
3. Verify with the built-in check:

   ```bash
   mycase holidays status          # per-exchange counts + date range; non-zero exit if unseeded
   mycase holidays list -e NSE     # dump one exchange's dates
   ```

**Quick local bootstrap.** For a fresh checkout/machine, the committed `scripts/holiday.sql` snapshot
seeds the currently-known NYSE + NSE dates in one command:

```bash
duckdb data/mycase.db < scripts/holiday.sql
mycase holidays status            # confirm: NYSE / NSE both show counts, no "NOT SEEDED"
```

`scripts/holiday.sql` is a **convenience snapshot only** — not authoritative and read by no code. The
source of truth is the table; the yearly refresh above updates the table from the official
calendar (refresh the snapshot afterwards if you like). Re-running it is safe.

**Detection — you will be told when it's empty, not left to guess:**

- `mycase holidays status` prints a `NOT SEEDED` row per unseeded known exchange and exits
  non-zero.
- Every `broker.TradingClock()` lookup for a known exchange with no rows logs a WARN
  (`holidays.empty_calendar`) with a seed hint.
- The scheduler flags an empty calendar at the top of its maintenance-log block
  (`⚠ holiday calendar is EMPTY — gating is weekend-only …`) and logs
  `scheduler.empty_holiday_calendar`, so an autonomous run self-nags rather than silently
  skipping only weekends.

> **First run on a fresh machine/checkout:** the `holidays` table starts empty, so seed it
> (`duckdb data/mycase.db < scripts/holiday.sql`) before relying on holiday-aware scheduling. Until
> then, only weekends are skipped.

### Configuration

Cadence toggles live in the `scheduler` block of `config/defaults.yaml`
(`enable_eod` / `enable_drift` / `enable_rebalance` / `close_offset_min`); the rebalance
schedule (`frequency` / `day` / `auto_execute`) stays in the `schedule:` block of
`config/pipeline.yaml`. Diagnostics stream to `data/logs/scheduler.log`.

### Quick start (US path on this machine)

```bash
make use-us && make scheduler-install
make scheduler-status          # verify (all "never" until the first fire)
launchctl list | grep mycase   # macOS: confirm com.mycase.scheduler is loaded
```

---

## 12. Web Dashboard Server

Launch the web UI dashboard in your browser to visualize portfolio allocations, factor scores, backtest forms, drift timelines, and order previews:

```bash
# Start dashboard on default port (http://localhost:8080)
mycase serve

# Run on a custom port
mycase serve --port 3000

# Run with live Zerodha API connection
mycase serve --port 8080 --live
```

Once started, open `http://localhost:8080` in your web browser.

Features included in the web dashboard:
- Interactive backtest controls and performance factor visualization
- Dynamic weight distribution donuts & comparison charts (powered by ECharts)
- Real-time stock health & monitoring table
- Basket order preview and tax impact breakdown
- Tax tab (US): realized gains (YTD + all-time), harvest candidates, wash-sale calendar, open lots

---

## 13. Command Reference

### `auth`

| Command | Flags | Description |
|---------|-------|-------------|
| `mycase auth` | — | Interactively authenticate with Zerodha Kite Connect and save daily access token |

### `pick`

| Flag | Default | Description |
|------|---------|-------------|
| `--index`, `-i` | `smallcap250` | Index to fetch constituents from |
| `--file`, `-f` | — | Custom CSV with `ticker` column (overrides `--index`) |
| `--method`, `-m` | `balanced` | Scoring strategy: `balanced`, `aggressive`, `conservative`, `multibagger`, `value`, `us_quality_momentum` |
| `--top` | `20` | Number of top-ranked stocks to select |
| `--range` | `3mo` | Price history range for factor calculations |
| `--golden` | — | Golden copy CSV; enables hysteresis and rebalancing bands |
| `--rebalance-tolerance` | `0.10` | Weight band %; stocks within band are not re-ranked |
| `--hysteresis-buffer` | `5` | Extra ranks before an existing holding is evicted |

### `optimize`

| Flag | Default | Description |
|------|---------|-------------|
| `--file`, `-f` | required | Input portfolio CSV |
| `--method`, `-m` | `volatility` | `volatility`, `mfs`, `equal` |
| `--cap` | `1.0` | Maximum weight per stock (0.0–1.0) |
| `--golden` | — | Write result into this golden copy |
| `--remove` | — | Comma-separated tickers to zero-weight and remove |

### `backtest`

| Flag | Default | Description |
|------|---------|-------------|
| `--file`, `-f` | required | Portfolio CSV |
| `--capital` | `100000` | Initial capital in INR |
| `--from` | required | Start date (`YYYY-MM-DD`) |
| `--to` | today | End date (`YYYY-MM-DD`) |
| `--rebalance` | `quarterly` | `monthly`, `quarterly`, `drift-triggered` |
| `--slippage` | `0.0` | Slippage per trade in % (e.g. `0.1` = 0.1%) |
| `--benchmark` | `^NSEI` | Benchmark ticker for Alpha/Beta |
| `--drift-threshold` | `5.0` | Drift % to trigger rebalance (drift-triggered mode) |

### `basket`

| Flag | Default | Description |
|------|---------|-------------|
| `--live` | false | Use live Zerodha API (dry-run without this flag) |
| `--file` | `data/basket.csv` | Portfolio CSV path |
| `--tax-optimize` | false | US: sequence loss sells first, flag wash sales (needs `tax import`) |
| positional arg | — | Portfolio name (shorthand for `data/{name}.csv`) |

### `tax`

| Command | Flags | Description |
|---------|-------|-------------|
| `mycase tax import` | `--broker` (`schwab`), `--years` (`3`) | Import broker transaction history and rebuild FIFO lots |
| `mycase tax status` | — | Show open lots and YTD/all-time realized gains/losses |
| `mycase tax harvest` | `--min-loss` (`50`), `--live` | Identify tax-loss harvesting candidates |

### `performance`

| Flag | Default | Description |
|------|---------|-------------|
| `--file`, `-f` | required | Portfolio CSV |
| `--capital` | `100000` | Total invested capital |
| `--date` | today | Purchase date (`YYYY-MM-DD` or `YYYYMMDD`) |
| `--time` | `09:30` | Purchase time in IST (`HH:MM`), used only within 7-day intraday window |

### `monitor`

| Flag | Default | Description |
|------|---------|-------------|
| `--file`, `-f` | `data/microsmall.csv` | Portfolio CSV path |
| `--interactive` | false | Run in interactive terminal mode |
| `--strategy` | `balanced` | Weighting strategy preset (`balanced`, `aggressive`, `conservative`, `multibagger`) |
| `--date` | — | Start date for simulation (`YYYY-MM-DD`) |
| `--style` | `moderate` | Monitoring style preset (`hyper-aggressive`, `moderate`, `passive`) |
| `--capital` | `100000.0` | Initial capital invested |

### `daemon`

| Subcommand | Flags | Description |
|-----------|-------|-------------|
| `start` | `--live`, `--config`, `--file` | Start blocking drift loop |
| `stop` | — | SIGTERM the running daemon |
| `status` | — | Print last state from `data/state/daemon_state.json` |
| `check` | `--live`, `--config`, `--file` | One-shot check |
| `install` | — | Write launchd plist (macOS) or print systemd unit |
| `uninstall` | — | Remove launchd plist |

### `cache`

| Subcommand | Flags | Description |
|-----------|-------|-------------|
| `status` | — | Row counts and last-fetch timestamps |
| `clear` | `--ticker`, `--all` | Evict ticker or wipe all |

### `convert`

| Flag | Default | Description |
|------|---------|-------------|
| `--file`, `-f` | positional arg | Input Excel (`.xlsx`) portfolio or ETF holdings file |
| `--output`, `-o` | `<input>.csv` | Path to output clean CSV file |

### `holdings`

| Flag | Default | Description |
|------|---------|-------------|
| `--live` | `false` | Fetch live Zerodha holdings (default: mock holdings) |

### `merge`

| Subcommand | Arguments | Description |
|-----------|-----------|-------------|
| `combine` | `<out_csv> <in1_csv> <in2_csv>...` | Combine multiple candidate CSV files into one |
| `golden` | `<source_csv> <dest_csv>` | Merge source CSV into golden copy (preserves exited tickers at 0 weight) |

### `pipeline`

| Flag | Default | Description |
|------|---------|-------------|
| `--config` | `config/pipeline.yaml` | Path to pipeline YAML configuration file |
| `--exec-only` | `false` | Start directly from execution steps (auth + basket execution) |
| `--index`, `-i` | — | Index to pick stocks from (e.g. `nifty50`, `smallcap250`) |
| `--file`, `-f` | — | Path to custom CSV/XLSX file |
| `--strategy`, `-m` | — | Scoring strategy (`balanced`, `aggressive`, `conservative`, `multibagger`, `value`) |
| `--top`, `-n` | — | Number of top stocks to pick |
| `--golden` | — | Path to golden copy CSV for hysteresis and rebalancing band |
| `--capital` | — | Initial capital for performance simulation |
| `--purchase-date`, `--date` | — | Purchase date for performance simulation (`YYYY-MM-DD`) |
| `--rebalance-tolerance` | — | Rebalancing weight tolerance % (e.g. `0.10` for 0.10%) |
| `--hysteresis-buffer` | — | Extra ranks to allow existing holdings to drift |

### `report`

| Flag | Default | Description |
|------|---------|-------------|
| `--file`, `-f` | required | Path to stockpicker output CSV file |
| `--method`, `-m` | `balanced` | Weighting strategy (`balanced`, `aggressive`, `conservative`, `multibagger`) |

### `serve`

| Flag | Default | Description |
|------|---------|-------------|
| `--port` | `8080` | HTTP server port for local dashboard |
| `--live` | `false` | Connect with live Zerodha API (default: mock broker) |

### `autopilot`

| Subcommand | Flags | Description |
|-----------|-------|-------------|
| `run` | `--live`, `--config`, `--skip-trading-day-check` | Run non-interactive pipeline, generate proposal, send alerts |
| `status` | `--config` | Show pending proposal and next scheduled run |
| `dismiss` | — | Dismiss pending proposal without executing |
| `install` | `--config` | Install launchd plist (macOS) or print systemd unit (Linux) |
| `uninstall` | — | Remove installed service |

### `db`

| Subcommand | Flags | Description |
|-----------|-------|-------------|
| `stats` | — | Display row counts, domain layers, and online status across all 14 tables/views in `data/mycase.db` |
| `update` | `--all`, `--index`, `--method`, `--top`, `--dry-run` | Run unified EOD sequence (market cache warming, PIT quant screening, and theme lifecycle sync) |

### `theme`

| Subcommand | Arguments / Flags | Description |
|-----------|-------------------|-------------|
| `show` | `<theme_name> [--exited]` | Display active (or exited) constituent roster and weights for a theme |
| `history` | `<theme_name>` | Display chronological rebalance versions, dates, sources, and constituent turnover |
| `sync` | — | Synchronize/backfill theme rebalances from proposal CSVs into `data/mycase.db` |

### `pit`

| Subcommand | Flags | Description |
|-----------|-------|-------------|
| `update` | `--index`, `--method`, `--top` | Execute daily 4-pillar PIT screening and persist candidate scores to `data/mycase.db` |
| `stats` | `--index`, `--method`, `--ticker` | Query rolling empirical quantiles ($P_{40}, P_{50}, P_{75}, P_{90}$) or individual stock trajectories |
| `retry` | `--index`, `--method`, `--date` | Targeted recovery: re-fetch and re-score failed candidates for a historical date |

---

## Common Mistakes

**"no common trading days found"** during backtest: The `--from` date predates when one of your tickers started trading. Try a later `--from`, or remove the newer ticker from the CSV.

**Tax warnings show "check manually"**: The broker API doesn't expose purchase dates. `STCG/LTCG` classification requires you to verify against your broker's P&L statement.

**Micro-transaction filtered**: A sell order was dropped because the DP charge (₹15.93 flat) exceeded 0.5% of the trade value. This is correct behavior for small positions — executing a ₹500 sell incurs 3%+ in charges.

**Drift index is always 0.5 with MockBroker**: MockBroker returns pre-seeded sample holdings that don't match your portfolio CSV. Run with `--live` for real drift measurements.

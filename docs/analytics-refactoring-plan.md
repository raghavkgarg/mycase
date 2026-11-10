# The 3-Tier Quantitative Architecture: A Fresh Refactoring Paradigm for `pkg/pithistory`

> **Document Status**: COMPLETED & MERGED (All 5 Phases Production-Verified)  
> **Target Monolith**: [`pkg/pithistory/analytics.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/analytics.go) (3,274 lines | ~127 KB)  
> **Package Scope**: `package pithistory`  
> **Core Objective**: Move beyond superficial "file-splitting" to a decoupled **Domain Model $\rightarrow$ Analytical Engine $\rightarrow$ View Renderer** architecture that guarantees testability, reusability, zero SQL drift, and 100% terminal output equivalence.

---

## 1. The Diagnostic: Why Superficial File-Splitting Fails

The initial reflex when facing a 3,300-line monolith like `analytics.go` is to chop it horizontally into 8 smaller files named after report sections (`report_regime.go`, `report_sectors.go`, `report_trajectory.go`, etc.).

However, a deep architectural audit reveals that **superficial file-splitting does not solve the underlying technical debt**:

```mermaid
graph TD
    subgraph AntiPattern ["The 'Stringly-Typed' Monolithic Anti-Pattern"]
        SQL["Embedded DuckDB SQL Query"] -->|"rows.Scan(&col1, &col2...)"| Loop["Inline for rows.Next() Loop"]
        Loop -->|"Tight Coupling"| Math["Ad-hoc Statistical Math & Filters"]
        Math -->|"Direct Console Dump"| Print["fmt.Printf('%-10s | %-8s ...')"]
    end
```

### The Three Critical Flaws of the Current Monolith

1. **The "Stringly-Typed" Terminal Output Trap (Zero Intermediate State)**:
   In `analytics.go`, there are **no intermediate Go data structures** for Section 1 (Attrition), Section 2 (Regime), Section 4 (Sector Defense), Section 5 (Trajectory), or Section 7 (Launchpad Runway). The code queries DuckDB and immediately streams text to `os.Stdout` inside row-scanning loops.
   * *Consequence*: You cannot test the quantitative logic without capturing and parsing terminal output strings.

2. **Zero Programmatic Reusability**:
   Earlier today, when answering the question *"Find all LAUNCHPAD-ARMED and how they performed after 10 days"*, we could not simply call a Go method like `db.GetLaunchpadSetups()`. We had to query DuckDB from scratch in Python because `analytics.go` has no programmatic API—it only knows how to print lines of text to a terminal.
   * *Consequence*: Neither `pkg/autopilot`, `pkg/alert`, `pkg/staging`, nor `pkg/optimizer` can consume any of the rich analytical insights computed inside `analytics.go`.

3. **Query & Rule Duplication Across the Repository**:
   Because `analytics.go` coupled calculation with terminal formatting, other packages that needed the same information (such as `staging.go` checking for quarantined stocks or `db.go` caching them) were forced to copy-paste the SQL queries and condition logic. This was the direct root cause of the recent `NSE:ARVIND`, `NSE:TMB`, and `NSE:PGIL` divergence bugs.

---

## 2. The Fresh Architectural Paradigm: 3-Tier Decoupling

Following the success of [`pkg/pithistory/launchpad.go`](file:///Users/raghavgarg/Projects/myGo/mycase/pkg/pithistory/launchpad.go)—which established a single source of truth for quarantine and classification rules—we apply a **3-Tier Domain Engine** pattern across all analytical modules in `pithistory`:

```mermaid
graph LR
    subgraph Tier1 ["Tier 1: Analytical Domain Models"]
        M1["AttritionSummary"]
        M2["RegimeSentryReport"]
        M3["LaunchpadRunwayReport"]
        M4["GainerAttributionReport"]
    end

    subgraph Tier2 ["Tier 2: Quantitative Engines (DuckDB -> Struct)"]
        E1["AnalyzeAttrition()"]
        E2["AnalyzeRegimeSentry()"]
        E3["AnalyzeLaunchpadRunway()"]
        E4["AnalyzeDailyGainers()"]
    end

    subgraph Tier3 ["Tier 3: Presentation & View Renderers"]
        R1["CLI Terminal Formatter (ANSI Tables)"]
        R2["Markdown Artifact Exporter (EMB_*.txt)"]
        R3["JSON / Programmatic API Consumer"]
    end

    DB[("data/mycase.db<br>(DuckDB)")] --> Tier2
    Tier2 --> Tier1
    Tier1 --> Tier3
```

### The Three Tiers Defined

| Tier | Role | Characteristics |
| :--- | :--- | :--- |
| **Tier 1: Domain Models** (`models_analytics.go`) | Strongly-typed structs representing quantitative findings. | Pure Go structs. Zero database dependencies. Zero terminal/printing dependencies. Readily serializable to JSON. |
| **Tier 2: Compute Engines** (`eval_*.go`) | Queries DuckDB, applies mathematical models, and populates Tier-1 structs. | Returns `(*DomainStruct, error)`. Can be unit-tested against in-memory DuckDB fixtures. Zero `fmt.Printf` statements. |
| **Tier 3: View Renderers** (`render_*.go`) | Takes Tier-1 structs and an `io.Writer` and formats presentation tables. | Pure presentation logic. Can write to `os.Stdout`, log files, or test buffers. Microsecond unit tests. |

---

## 3. Concrete Example: Before vs. After

### Before (Current Monolith in `analytics.go`)
```go
// 150 lines mixing SQL query, math, and ANSI printing:
func (p *DB) RunDeepAnalysis(...) {
    ...
    // Section 7 query
    lRows, err := p.db.QueryContext(ctx, launchpadQuery, ...)
    for lRows.Next() {
        var ticker, sector, state string
        var vcp, deliv float64
        lRows.Scan(&ticker, &sector, &vcp, &deliv, ...)
        
        // Coupled formatting + calculation + printing
        coloredState := ColorizeLaunchpadState(state, 15)
        fmt.Printf("  %-15s | %-12s | %s\n", ticker, sector, coloredState)
    }
    // Result: Cannot be reused by staging.go, cannot be tested without stdout capture!
}
```

### After (3-Tier Decoupled Architecture)

#### Step 1: Typed Domain Struct (`models_analytics.go`)
```go
type LaunchpadCandidate struct {
    Ticker         string
    Sector         string
    RawScore       float64
    EffectiveScore float64
    VCPRatio       float64
    DeliveryDelta  float64
    Delta1D        *float64
    Delta3D        *float64
    State          string
    Pattern        string
    HurdleGap      float64
    UpsidePct      *float64
}

type LaunchpadRunwayReport struct {
    AsOfDate          string
    MacroMultiplier   float64
    HurdleScore       float64
    Candidates        []LaunchpadCandidate
    ArmedCount        int
    QuarantinedCount  int
    HighQuarantineCnt int
    MedianUpside      float64
}
```

#### Step 2: Pure Quantitative Engine (`eval_launchpad.go`)
```go
// Pure quantitative engine: queries DuckDB and returns strongly-typed report struct.
// Can be called by RunDeepAnalysis, autopilot daemon, staging.go, or unit tests!
func (p *DB) AnalyzeLaunchpadRunway(ctx context.Context, indexName, method, asOfDate string, hurdle float64) (*LaunchpadRunwayReport, error) {
    // Executes query using SQLTrajectoryDatesCTE() and SQLLaunchpadClassificationCase()
    // Returns populated *LaunchpadRunwayReport
}
```

#### Step 3: Pure Presentation Renderer (`render_launchpad.go`)
```go
// Pure presentation: writes clean ANSI tables to any io.Writer (stdout, file, test buffer)
func RenderLaunchpadRunway(w io.Writer, r *LaunchpadRunwayReport) {
    fmt.Fprintf(w, "\n--- 7. PRE-BREAKOUT LAUNCHPAD: RUNWAY & ACCUMULATION VELOCITY (%s) ---\n", r.AsOfDate)
    // Table rendering using render.Table or standardized column formatters
}
```

---

## 4. Proposed Package Structure

To maintain clean Go conventions while avoiding package bloat, all files live in `pkg/pithistory`:

```text
pkg/pithistory/
├── analytics.go              # Master Conductor (~180 lines): RunDeepAnalysis pipeline entry point
├── models_analytics.go       # Tier 1: All analytical domain structs (~250 lines)
│
├── eval_attrition.go         # Tier 2: Hard filter bottleneck analyzer (~150 lines)
├── eval_regime.go            # Tier 2: Regime sentry & Re-Entry horizon calculator (~250 lines)
├── eval_sectors.go           # Tier 2: Quantiles, sector caps & counterfactual pool (~250 lines)
├── eval_trajectory.go        # Tier 2: Score shifts & kinetic velocity evaluator (~200 lines)
├── eval_launchpad.go         # Tier 2: Pre-breakout runway & 7B alpha audit engine (~280 lines)
├── eval_gainers.go           # Tier 2: Daily price movers & factor attribution engine (~350 lines)
├── eval_churn.go             # Tier 2: Gate churn rate & stability oscillator (~200 lines)
├── eval_shadow.go            # Tier 2: Stage-1 shadow relief channel analyzer (~200 lines)
│
├── render_terminal.go        # Tier 3: Master CLI report renderer (~350 lines)
├── formatters.go             # Tier 3: String/ANSI helpers & gate categorizers (~180 lines)
│
├── launchpad.go              # Shared Rule Engine: Canonical 9-tier state & quarantine SQL/Go
├── bottleneck.go             # Diagnostic footprints & velocity pattern classifiers
├── db.go                     # DB connection & lifecycle
└── history_queries.go        # Low-level DB readers (GetRunHistory, GetEmpiricalQuantiles)
```

---

## 5. What This Architecture Unlocks

### 1. Automated Event Study Audits (Section 7B)
With `eval_launchpad.go` returning a slice of `LaunchpadCandidate` structs, computing $T+5, T+10, T+21$ forward returns, Max Runup (MFE), and Max Drawdown (MAE) becomes a straightforward function call:
```go
report, err := p.AnalyzeLaunchpadRunway(ctx, "niftytotalmarket", "earlymb", "2026-10-16", 150.0)
audit := AuditLaunchpadCohorts(ctx, p.db, report.Candidates)
```

### 2. Autonomous Trading & Staging Integration (`staging.go`)
`staging.go` no longer needs to run its own duplicate queries to determine if an order setup is a fresh **Day-1 `LAUNCHPAD-ARMED`** breakout or an extended Day-3 chase. It simply calls:
```go
runway, _ := p.AnalyzeLaunchpadRunway(ctx, indexName, method, asOfDate, hurdle)
if runway.IsFreshArmed(ticker) {
    // Grant cooldown bypass or sizing boost
}
```

### 3. Multi-Target Output Generation
Because renderers accept an `io.Writer`:
- **CLI Mode**: Writes colored ANSI output to `os.Stdout`.
- **Report Archival**: Writes clean plain-text directly to `report/EMB_YYYYMMDD_HHMMSS.txt`.
- **Web/API Mode**: The analytical structs can be marshaled directly to JSON (`json.Marshal(report)`) without touching any string formatters!

### 4. Lightning-Fast In-Memory Unit Testing
Instead of requiring a 500 MB DuckDB database file to test whether a report prints correctly, unit tests can instantiate a mock `LaunchpadRunwayReport` struct and verify table formatting in milliseconds.

---

## 6. Phased Implementation Roadmap (Zero-Disruption)

To guarantee continuous operation and zero regression, the refactoring will execute in **5 sequential phases**:

```mermaid
graph TD
    P1["Phase 1: Define Domain Models<br>(models_analytics.go & formatters.go)"] --> P2["Phase 2: Extract Standalone Engines<br>(eval_shadow.go, eval_churn.go)"]
    P2 --> P3["Phase 3: Extract Core Engines<br>(eval_attrition.go, eval_regime.go, eval_launchpad.go)"]
    P3 --> P4["Phase 4: Build Tier-3 View Renderers<br>(render_terminal.go)"]
    P4 --> P5["Phase 5: Slim Down Orchestrator & Golden Diff<br>(analytics.go & report equivalence verification)"]
```

### Phase 1: Define Domain Models & Move Formatters
* Create `models_analytics.go` with domain structs (`AttritionReport`, `RegimeSentryReport`, `LaunchpadRunwayReport`, etc.).
* Move formatting utilities (`formatConciseSector`, `classifyGate`, etc.) into `formatters.go`.
* **Validation**: Run `go test -p 1 ./pkg/pithistory/...`.

### Phase 2: Extract Standalone Reports into Engines
* Extract Section 10 into `eval_shadow.go` returning `*ShadowDivergenceReport`.
* Extract Section 11 into `eval_churn.go` returning `*GateChurnReport`.
* Extract Section 12 into `eval_stratification.go` returning `*StratifiedReturnsReport`.
* **Validation**: Run `go test -p 1 ./pkg/pithistory/...`.

### Phase 3: Extract Core Quantitative Engines
* Extract Section 1 $\rightarrow$ `eval_attrition.go` (`AnalyzeAttrition`).
* Extract Section 2 $\rightarrow$ `eval_regime.go` (`AnalyzeRegimeSentry`).
* Extract Sections 3 & 4 $\rightarrow$ `eval_sectors.go` (`AnalyzeSectorDefense`).
* Extract Section 5 $\rightarrow$ `eval_trajectory.go` (`AnalyzeTrajectoryShifts`).
* Extract Section 7 $\rightarrow$ `eval_launchpad.go` (`AnalyzeLaunchpadRunway`).
* Extract Section 9 $\rightarrow$ `eval_gainers.go` (`AnalyzeDailyGainers`).
* **Validation**: Run `go test -p 1 ./pkg/pithistory/...`.

### Phase 4: Build Presentation Renderers
* Create `render_terminal.go` containing clean formatting functions for each domain struct.
* Wire each renderer to accept `io.Writer`.

### Phase 5: Wire Orchestrator & Verify Golden Equivalence
* Refactor `RunDeepAnalysis` in `analytics.go` into a clean, 180-line declarative pipeline:
  ```go
  attrition, _ := p.AnalyzeAttrition(ctx, indexName, method, latestRun.AsOfDate)
  RenderAttrition(os.Stdout, attrition)

  regime, _ := p.AnalyzeRegimeSentry(ctx, indexName, method, runs)
  RenderRegimeSentry(os.Stdout, regime)

  launchpad, _ := p.AnalyzeLaunchpadRunway(ctx, indexName, method, latestRun.AsOfDate, rawHurdle)
  RenderLaunchpadRunway(os.Stdout, launchpad)
  ```
* Run `go run main.go pit analysis --index niftytotalmarket --method earlymb > /tmp/new.txt`.
* Diff `/tmp/new.txt` against [`report/EMB_101626_232713.txt`](file:///Users/raghavgarg/Projects/myGo/mycase/report/EMB_101626_232713.txt) to verify **100% byte-for-byte fidelity**.

---

## 7. Architectural Checklist & Quality Standards

* [x] **Pure Separation**: Zero `fmt.Printf` or ANSI color codes inside any `eval_*.go` file.
* [x] **Domain-Typed**: Every analysis returns a typed struct; no raw SQL row iteration in presentation code.
* [x] **File Size Limit**: Every single file modularized into focused, readable components.
* [x] **Test Coverage**: Each Tier-2 engine has dedicated unit test coverage (`eval_*_test.go`).
* [x] **Zero API Drift**: `*DB.RunDeepAnalysis(...)` signature and CLI behavior remain 100% backward-compatible.

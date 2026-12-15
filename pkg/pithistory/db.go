package pithistory

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	_ "github.com/duckdb/duckdb-go/v2"

	"github.com/raghavkgarg/mycase/pkg/cache"
	"github.com/raghavkgarg/mycase/pkg/config"
	"github.com/raghavkgarg/mycase/pkg/stockpicker"
)

const DefaultDBPath = "data/mycase.db"

// DB wraps a DuckDB connection dedicated to Point-in-Time research and calibration data.
type DB struct {
	db     *sql.DB
	ownsDB bool
}

// Open opens (or creates) the DuckDB database at path and initializes the schema.
func Open(path string) (*DB, error) {
	if path == "" || path == DefaultDBPath {
		path = config.DataPath("mycase.db")
	}

	if cache.GetDB() != nil && (path == config.DataPath("mycase.db")) {
		p := &DB{db: cache.GetDB().Conn(), ownsDB: false}
		if err := p.initSchema(context.Background()); err != nil {
			return nil, fmt.Errorf("init pit schema: %w", err)
		}
		return p, nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return nil, fmt.Errorf("create dir for pit db: %w", err)
	}

	db, err := sql.Open("duckdb", path)
	if err != nil {
		return nil, fmt.Errorf("open pit db: %w", err)
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)

	if err := db.Ping(); err != nil {
		db.Close()
		return nil, fmt.Errorf("ping pit db: %w", err)
	}

	p := &DB{db: db, ownsDB: true}
	if err := p.initSchema(context.Background()); err != nil {
		db.Close()
		return nil, fmt.Errorf("init pit schema: %w", err)
	}
	return p, nil
}

// OpenReadOnly opens the DuckDB database in read-only mode without running schema migrations.
func OpenReadOnly(path string) (*DB, error) {
	if path == "" || path == DefaultDBPath {
		path = config.DataPath("mycase.db")
	}
	db, err := sql.Open("duckdb", path+"?access_mode=READ_ONLY")
	if err != nil {
		return nil, fmt.Errorf("open pit db read-only: %w", err)
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, fmt.Errorf("ping pit db read-only: %w", err)
	}
	return &DB{db: db, ownsDB: true}, nil
}

// Close closes the underlying DuckDB connection.
func (p *DB) Close() error {
	if p.ownsDB && p.db != nil {
		return p.db.Close()
	}
	return nil
}

// Conn returns the underlying *sql.DB connection.
func (p *DB) Conn() *sql.DB {
	return p.db
}

const schemaDDL = `
CREATE TABLE IF NOT EXISTS pit_runs (
    as_of_date           DATE,
    index_name           VARCHAR,
    method               VARCHAR,
    regime_multiplier    DOUBLE,
    total_constituents   INTEGER,
    stage1_survivors     INTEGER,
    selected_count       INTEGER,
    pillar4_uncalibrated BOOLEAN DEFAULT false,
    created_at           TIMESTAMP,
    selection_policy     VARCHAR,
    engine_commit        VARCHAR,
    config_sha           VARCHAR DEFAULT 'UNKNOWN',
    capture_mode         VARCHAR DEFAULT 'UNKNOWN',
    r_raw                DOUBLE,
    r_eff                DOUBLE,
    hurdle_raw_pts       DOUBLE,
    bench_last_bar       DATE,
    breadth_last_bar     DATE,
    degraded             BOOLEAN,
    degraded_inferred    BOOLEAN,
    equity_weight        DOUBLE,
    holdings_recorded    BOOLEAN,
    PRIMARY KEY (as_of_date, index_name, method)
);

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
    smoothed_score     DOUBLE DEFAULT 0.0,
    effective_score    DOUBLE,
    composite_rs       DOUBLE,
    vcp_ratio          DOUBLE,
    rvol_z_score       DOUBLE,
    decayed_pp         DOUBLE,
    delivery_delta     DOUBLE,
    rdm_10             DOUBLE DEFAULT 1.0,
    pillar4_blended    DOUBLE DEFAULT 0.0,
    score_accel        DOUBLE DEFAULT 0.0,
    score_5d_avg       DOUBLE DEFAULT 0.0,
    pool_sigma         DOUBLE DEFAULT 0.0,
    selected           BOOLEAN,
    final_weight       DOUBLE,
    forward_return_21d DOUBLE,
    pillar4_uncalibrated BOOLEAN DEFAULT false,
    pillar4_insufficient_history BOOLEAN DEFAULT false,
    outcome            VARCHAR,
    PRIMARY KEY (as_of_date, index_name, method, ticker)
);

CREATE INDEX IF NOT EXISTS idx_pit_scores_cohort 
ON pit_candidate_scores (as_of_date, index_name, method, passed_stage1);

CREATE TABLE IF NOT EXISTS delivery_series (
    ticker           VARCHAR NOT NULL,
    as_of_date       DATE NOT NULL,
    net_delivery_qty DOUBLE NOT NULL,
    trade_qty        DOUBLE,
    delivery_pct     DOUBLE,
    source           VARCHAR DEFAULT 'NSE',
    created_at       TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (ticker, as_of_date)
);

CREATE INDEX IF NOT EXISTS idx_deliv_series_ticker_date 
ON delivery_series (ticker, as_of_date);

CREATE TABLE IF NOT EXISTS pit_holdings (
    as_of_date  DATE,
    index_name  VARCHAR,
    method      VARCHAR,
    ticker      VARCHAR,
    weight      DOUBLE,
    PRIMARY KEY (as_of_date, index_name, method, ticker)
);

CREATE TABLE IF NOT EXISTS radar_episodes (
    episode_id        VARCHAR PRIMARY KEY,
    ticker            VARCHAR,
    sector            VARCHAR,
    first_seen_date   DATE,
    index_name        VARCHAR,
    method            VARCHAR,
    entry_date        DATE,
    entry_px_open     DOUBLE,
    entry_px_close_t0 DOUBLE,
    criteria_version  VARCHAR,
    blocker_at_entry  VARCHAR
);

CREATE TABLE IF NOT EXISTS radar_horizon_returns (
    episode_id      VARCHAR,
    horizon         INTEGER,
    exit_date       DATE,
    exit_px         DOUBLE,
    ret             DOUBLE,
    bench_ew_mean   DOUBLE,
    bench_ew_median DOUBLE,
    bench_n         INTEGER,
    excess          DOUBLE,
    state_at_h      VARCHAR,
    last_price_flag BOOLEAN DEFAULT FALSE,
    computed_at     TIMESTAMP,
    PRIMARY KEY (episode_id, horizon)
);

CREATE TABLE IF NOT EXISTS stage1_shadow_results (
    as_of_date             DATE,
    index_name             VARCHAR,
    method                 VARCHAR,
    ticker                 VARCHAR,
    sector                 VARCHAR,
    legacy_stage1_pass     BOOLEAN,
    legacy_rejection_cause VARCHAR,
    shadow_stage1_pass     BOOLEAN,
    shadow_relief_channel  VARCHAR,
    shadow_base_mult       DOUBLE,
    delivery_delta         DOUBLE,
    composite_rs           DOUBLE,
    vcp_ratio              DOUBLE,
    divergence_type        VARCHAR,
    created_at             TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (as_of_date, index_name, method, ticker)
);

CREATE TABLE IF NOT EXISTS pit_data_health (
    as_of_date                 DATE,
    index_name                 VARCHAR,
    method                     VARCHAR,
    total_candidates           INTEGER,
    prices_max_date            DATE,
    prices_stale_count         INTEGER,
    delivery_max_date          DATE,
    delivery_stale_count       INTEGER,
    paired_candidates_count    INTEGER,
    frozen_deliv_count         INTEGER,
    frozen_rs_count            INTEGER,
    frozen_vcp_count           INTEGER,
    frozen_rvol_count          INTEGER,
    zero_cfo_count             INTEGER,
    zero_pat_count             INTEGER,
    null_de_count              INTEGER,
    dropped_holdings_count     INTEGER,
    health_status              VARCHAR,
    created_at                 TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (as_of_date, index_name, method)
);

CREATE TABLE IF NOT EXISTS pit_fairprice_scores (
    as_of_date              DATE,
    index_name              VARCHAR,
    method                  VARCHAR,
    ticker                  VARCHAR,
    sector                  VARCHAR,
    cmp                     DOUBLE,
    fair_price_ensemble     DOUBLE,
    fair_price_dcf          DOUBLE,
    fair_price_epv          DOUBLE,
    fair_price_graham       DOUBLE,
    fair_price_relative     DOUBLE,
    fair_price_peg          DOUBLE,
    upside_pct              DOUBLE,
    verdict                 VARCHAR,
    pessimistic_fp          DOUBLE,
    optimistic_fp           DOUBLE,
    valid_model_count       INTEGER,
    model_cv                DOUBLE,
    confidence_score        DOUBLE,
    wacc_used               DOUBLE,
    raw_score               DOUBLE,
    final_weight            DOUBLE,
    created_at              TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (as_of_date, index_name, method, ticker)
);

CREATE TABLE IF NOT EXISTS price_spike_exceptions (
    ticker     VARCHAR NOT NULL,
    date       DATE    NOT NULL,
    kind       VARCHAR NOT NULL DEFAULT 'DEMERGER',
    note       VARCHAR,
    created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (ticker, date)
);

CREATE TABLE IF NOT EXISTS manual_interventions (
    id          VARCHAR PRIMARY KEY,
    scope       VARCHAR NOT NULL DEFAULT 'ALL',
    severity    VARCHAR NOT NULL DEFAULT 'WARN',
    summary     VARCHAR NOT NULL,
    action_hint VARCHAR,
    status      VARCHAR NOT NULL DEFAULT 'OPEN',
    resolution  VARCHAR,
    created_at  TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
    resolved_at TIMESTAMP
);

CREATE TABLE IF NOT EXISTS trading_days (
    d   DATE PRIMARY KEY,
    seq INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS pead_episodes (
    ticker           VARCHAR   NOT NULL,
    entry_date       DATE      NOT NULL,
    gap_pct          DOUBLE    NOT NULL,
    entry_price      DOUBLE    NOT NULL,
    sma200_at_entry  DOUBLE    NOT NULL,
    sma200_cross     BOOLEAN   NOT NULL,
    earn_info        VARCHAR,
    status           VARCHAR   NOT NULL DEFAULT 'TRACKING',
    graduated_date   DATE,
    graduated_score  DOUBLE,
    expired_date     DATE,
    invalidated_date DATE,
    updated_at       TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (ticker, entry_date)
);

CREATE INDEX IF NOT EXISTS idx_pead_status ON pead_episodes (status);
CREATE INDEX IF NOT EXISTS idx_pead_entry ON pead_episodes (entry_date);
CREATE INDEX IF NOT EXISTS idx_pead_status_entry ON pead_episodes (status, entry_date);

CREATE TABLE IF NOT EXISTS pead_horizon_returns (
    ticker          VARCHAR   NOT NULL,
    entry_date      DATE      NOT NULL,
    horizon         INTEGER   NOT NULL,
    exit_date       DATE,
    entry_px        DOUBLE,
    exit_px         DOUBLE,
    ret             DOUBLE,
    bench_ew_mean   DOUBLE,
    bench_ew_median DOUBLE,
    bench_n         INTEGER,
    excess          DOUBLE,
    stage_at_h      VARCHAR,
    status_at_h     VARCHAR,
    last_price_flag BOOLEAN DEFAULT FALSE,
    computed_at     TIMESTAMP,
    PRIMARY KEY (ticker, entry_date, horizon)
);

CREATE TABLE IF NOT EXISTS paper_ledger_positions (
    position_id        VARCHAR PRIMARY KEY,
    index_name         VARCHAR NOT NULL,
    method             VARCHAR NOT NULL,
    ticker             VARCHAR NOT NULL,
    sector             VARCHAR,
    status             VARCHAR NOT NULL,
    signal_date        DATE NOT NULL,
    entry_date         DATE,
    entry_price        DOUBLE DEFAULT 0.0,
    fill_source        VARCHAR DEFAULT '',
    allocated_capital  DOUBLE NOT NULL,
    initial_capital    DOUBLE NOT NULL,
    shares             DOUBLE DEFAULT 0.0,
    fresh_cash_added   DOUBLE DEFAULT 0.0,
    entry_raw_score    DOUBLE DEFAULT 0.0,
    entry_eff_score    DOUBLE DEFAULT 0.0,
    entry_regime_r     DOUBLE DEFAULT 0.0,
    curr_price         DOUBLE DEFAULT 0.0,
    curr_eff_score     DOUBLE DEFAULT 0.0,
    exit_signal_date   DATE,
    exit_date          DATE,
    exit_price         DOUBLE DEFAULT 0.0,
    exit_reason        VARCHAR DEFAULT '',
    realized_pnl_inr   DOUBLE DEFAULT 0.0,
    realized_ret_pct   DOUBLE DEFAULT 0.0,
    mfe_pct            DOUBLE DEFAULT 0.0,
    mae_pct            DOUBLE DEFAULT 0.0,
    days_held          INTEGER DEFAULT 0,
    post_exit_5d_px    DOUBLE,
    post_exit_5d_ret   DOUBLE,
    post_exit_10d_px   DOUBLE,
    post_exit_10d_ret  DOUBLE,
    dilute_pending     BOOLEAN DEFAULT FALSE,
    peak_close         DOUBLE DEFAULT 0.0,
    trail_armed        BOOLEAN DEFAULT FALSE,
    trail_stop_px      DOUBLE DEFAULT 0.0,
    t21_decay_counterfactual_px   DOUBLE DEFAULT 0.0,
    t21_decay_counterfactual_date VARCHAR DEFAULT '',
    held_deliv_flight  BOOLEAN DEFAULT FALSE,
    created_at         TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
    updated_at         TIMESTAMP DEFAULT CURRENT_TIMESTAMP
);

CREATE INDEX IF NOT EXISTS idx_paper_pos_idx_meth_status ON paper_ledger_positions (index_name, method, status);

CREATE TABLE IF NOT EXISTS paper_ledger_events (
    event_id      VARCHAR PRIMARY KEY,
    position_id   VARCHAR NOT NULL,
    as_of_date    DATE NOT NULL,
    index_name    VARCHAR NOT NULL,
    method        VARCHAR NOT NULL,
    ticker        VARCHAR NOT NULL,
    action        VARCHAR NOT NULL,
    price         DOUBLE DEFAULT 0.0,
    shares_delta  DOUBLE DEFAULT 0.0,
    cash_delta    DOUBLE DEFAULT 0.0,
    raw_score     DOUBLE DEFAULT 0.0,
    eff_score     DOUBLE DEFAULT 0.0,
    reason        VARCHAR DEFAULT '',
    created_at    TIMESTAMP DEFAULT CURRENT_TIMESTAMP
);

CREATE INDEX IF NOT EXISTS idx_paper_evt_date ON paper_ledger_events (as_of_date, index_name, method);

CREATE TABLE IF NOT EXISTS paper_ledger_daily (
    as_of_date            DATE NOT NULL,
    index_name            VARCHAR NOT NULL,
    method                VARCHAR NOT NULL,
    base_capital          DOUBLE NOT NULL,
    fresh_cash_added      DOUBLE NOT NULL,
    cash_balance          DOUBLE NOT NULL,
    invested_market_value DOUBLE NOT NULL,
    total_equity          DOUBLE NOT NULL,
    realized_pnl          DOUBLE NOT NULL,
    unrealized_pnl        DOUBLE NOT NULL,
    liquid_yield_inr      DOUBLE DEFAULT 0.0,
    open_count            INTEGER NOT NULL,
    pending_count         INTEGER NOT NULL,
    logic_sig             VARCHAR DEFAULT '',
    PRIMARY KEY (as_of_date, index_name, method)
);
`

func (p *DB) initSchema(ctx context.Context) error {
	if _, err := p.db.ExecContext(ctx, schemaDDL); err != nil {
		return err
	}
	// Migrate existing database tables gracefully
	_, _ = p.db.ExecContext(ctx, "ALTER TABLE pit_candidate_scores ADD COLUMN IF NOT EXISTS data_fetch_failed BOOLEAN DEFAULT false;")
	_, _ = p.db.ExecContext(ctx, "ALTER TABLE pit_candidate_scores ADD COLUMN IF NOT EXISTS pillar4_uncalibrated BOOLEAN DEFAULT false;")
	_, _ = p.db.ExecContext(ctx, "ALTER TABLE pit_candidate_scores ADD COLUMN IF NOT EXISTS pillar4_insufficient_history BOOLEAN DEFAULT false;")
	_, _ = p.db.ExecContext(ctx, "ALTER TABLE pit_candidate_scores ADD COLUMN IF NOT EXISTS fair_price DOUBLE DEFAULT 0.0;")
	_, _ = p.db.ExecContext(ctx, "ALTER TABLE pit_candidate_scores ADD COLUMN IF NOT EXISTS upside_pct DOUBLE DEFAULT 0.0;")
	_, _ = p.db.ExecContext(ctx, "ALTER TABLE pit_candidate_scores ADD COLUMN IF NOT EXISTS mos_verdict VARCHAR DEFAULT '';")
	_, _ = p.db.ExecContext(ctx, "ALTER TABLE pit_candidate_scores ADD COLUMN IF NOT EXISTS rdm_10 DOUBLE DEFAULT 1.0;")
	_, _ = p.db.ExecContext(ctx, "ALTER TABLE pit_candidate_scores ADD COLUMN IF NOT EXISTS pillar4_blended DOUBLE DEFAULT 0.0;")
	_, _ = p.db.ExecContext(ctx, "ALTER TABLE pit_candidate_scores ADD COLUMN IF NOT EXISTS score_accel DOUBLE DEFAULT 0.0;")
	_, _ = p.db.ExecContext(ctx, "ALTER TABLE pit_candidate_scores ADD COLUMN IF NOT EXISTS score_5d_avg DOUBLE DEFAULT 0.0;")
	_, _ = p.db.ExecContext(ctx, "ALTER TABLE pit_candidate_scores ADD COLUMN IF NOT EXISTS smoothed_score DOUBLE DEFAULT 0.0;")
	_, _ = p.db.ExecContext(ctx, "ALTER TABLE pit_candidate_scores ADD COLUMN IF NOT EXISTS pool_sigma DOUBLE DEFAULT 0.0;")
	_, _ = p.db.ExecContext(ctx, "CREATE INDEX IF NOT EXISTS idx_pit_scores_cohort ON pit_candidate_scores (as_of_date, index_name, method, passed_stage1);")
	_, _ = p.db.ExecContext(ctx, "ALTER TABLE pit_runs ADD COLUMN IF NOT EXISTS pillar4_uncalibrated BOOLEAN DEFAULT false;")
	_, _ = p.db.ExecContext(ctx, "ALTER TABLE pit_runs ADD COLUMN IF NOT EXISTS config_sha VARCHAR DEFAULT 'UNKNOWN';")
	_, _ = p.db.ExecContext(ctx, "ALTER TABLE pit_runs ADD COLUMN IF NOT EXISTS capture_mode VARCHAR DEFAULT 'UNKNOWN';")
	_, _ = p.db.ExecContext(ctx, "UPDATE pit_runs SET engine_commit = 'UNKNOWN' WHERE engine_commit IS NULL OR engine_commit = '';")
	_, _ = p.db.ExecContext(ctx, "UPDATE pit_runs SET config_sha = 'UNKNOWN' WHERE config_sha IS NULL OR config_sha = '';")
	_, _ = p.db.ExecContext(ctx, "UPDATE pit_runs SET capture_mode = 'UNKNOWN' WHERE capture_mode IS NULL OR capture_mode = '';")
	_, _ = p.db.ExecContext(ctx, "ALTER TABLE paper_ledger_daily ADD COLUMN IF NOT EXISTS liquid_yield_inr DOUBLE DEFAULT 0.0;")
	_, _ = p.db.ExecContext(ctx, "ALTER TABLE paper_ledger_daily ADD COLUMN IF NOT EXISTS logic_sig VARCHAR DEFAULT '';")
	_, _ = p.db.ExecContext(ctx, "ALTER TABLE paper_ledger_positions ADD COLUMN IF NOT EXISTS peak_close DOUBLE DEFAULT 0.0;")
	_, _ = p.db.ExecContext(ctx, "ALTER TABLE paper_ledger_positions ADD COLUMN IF NOT EXISTS trail_armed BOOLEAN DEFAULT FALSE;")
	_, _ = p.db.ExecContext(ctx, "ALTER TABLE paper_ledger_positions ADD COLUMN IF NOT EXISTS trail_stop_px DOUBLE DEFAULT 0.0;")
	_, _ = p.db.ExecContext(ctx, "ALTER TABLE paper_ledger_positions ADD COLUMN IF NOT EXISTS t21_decay_counterfactual_px DOUBLE DEFAULT 0.0;")
	_, _ = p.db.ExecContext(ctx, "ALTER TABLE paper_ledger_positions ADD COLUMN IF NOT EXISTS t21_decay_counterfactual_date VARCHAR DEFAULT '';")
	_, _ = p.db.ExecContext(ctx, "ALTER TABLE paper_ledger_positions ADD COLUMN IF NOT EXISTS held_deliv_flight BOOLEAN DEFAULT FALSE;")
	// Clean out any artificial dummy index placeholder rows (e.g. DUMMYINXGN, DUMMYTRVN)
	_, _ = p.db.ExecContext(ctx, "DELETE FROM pit_candidate_scores WHERE UPPER(ticker) LIKE '%DUMMY%';")
	// Consolidate onto pure niftytotalmarket base: remove redundant sub-index physical rows
	_, _ = p.db.ExecContext(ctx, "DELETE FROM pit_candidate_scores WHERE index_name IN ('small250', 'smallcap250', 'microcap250', 'microsmall', 'microcap250_smallcap250');")
	_, _ = p.db.ExecContext(ctx, "DELETE FROM pit_runs WHERE index_name IN ('small250', 'smallcap250', 'microcap250', 'microsmall', 'microcap250_smallcap250');")
	_ = p.initIndexConstituents(ctx)
	_ = p.initViews(ctx)
	return nil
}

// SaveRunSnapshot inserts or replaces a run snapshot and all constituent candidate scores.
func (p *DB) SaveRunSnapshot(ctx context.Context, snap *stockpicker.PITRunSnapshot) error {
	if snap == nil {
		return fmt.Errorf("nil snapshot")
	}

	canonIndex := NormalizeIndexName(snap.IndexName)

	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback()

	policy := snap.SelectionPolicy
	if policy == "" {
		if snap.AsOfDate >= "2026-09-24" {
			policy = "BINARY_SENTRY_V1"
		} else {
			policy = "LEGACY_LADDER"
		}
	}

	rRaw := snap.RRaw
	if rRaw < 0 || (rRaw == 0 && policy == "LEGACY_LADDER") {
		rRaw = snap.RegimeMultiplier
	}
	rEff := snap.REff
	if rEff <= 0 {
		rEff = snap.RegimeMultiplier
	}
	hurdleRawPts := snap.HurdleRawPts
	if hurdleRawPts <= 0 && rEff > 0 {
		hurdleRawPts = math.Round((30.0/rEff)*10000) / 10000
	}
	engineCommit := snap.EngineCommit
	if engineCommit == "" {
		engineCommit = getGitCommitHash()
		if engineCommit == "" || engineCommit == "unknown" {
			engineCommit = "UNKNOWN"
		}
	}
	dirtyTree := strings.Contains(engineCommit, "+dirty") || isGitWorkingTreeDirty()
	if dirtyTree && engineCommit != "UNKNOWN" && !strings.Contains(engineCommit, "+dirty") {
		engineCommit += "+dirty"
	}
	configSHA := snap.ConfigSHA
	if configSHA == "" {
		configSHA = getConfigFileHash("config/defaults.yaml")
		if configSHA == "" || configSHA == "unknown" {
			configSHA = "UNKNOWN"
		}
	}
	captureMode := snap.CaptureMode
	if dirtyTree {
		// FIX-07: Strict provenance guard — uncommitted working tree must NEVER stamp Clean-LIVE.
		captureMode = "DIRTY"
	} else if captureMode == "" {
		captureMode = "LIVE"
	}
	benchLastBar := snap.BenchLastBar
	if benchLastBar == "" {
		benchLastBar = snap.AsOfDate
	}

	breadthLastBar := snap.BreadthLastBar
	if breadthLastBar == "" {
		breadthLastBar = benchLastBar
	}

	// 1. Upsert Run Record
	runQuery := `
INSERT OR REPLACE INTO pit_runs (
    as_of_date, index_name, method, regime_multiplier, 
    total_constituents, stage1_survivors, selected_count, created_at,
    selection_policy, engine_commit, config_sha, capture_mode, r_raw, r_eff, hurdle_raw_pts,
    bench_last_bar, breadth_last_bar, degraded, degraded_inferred, equity_weight, holdings_recorded
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);
`
	_, err = tx.ExecContext(ctx, runQuery,
		snap.AsOfDate,
		canonIndex,
		snap.Method,
		snap.RegimeMultiplier,
		snap.TotalConstituents,
		snap.Stage1Count,
		snap.SelectedCount,
		time.Now(),
		policy,
		engineCommit,
		configSHA,
		captureMode,
		rRaw,
		rEff,
		hurdleRawPts,
		benchLastBar,
		breadthLastBar,
		snap.Degraded,
		false,
		snap.EquityWeight,
		true,
	)
	if err != nil {
		return fmt.Errorf("insert pit_run: %w", err)
	}

	// Purge existing holdings for this snapshot before inserting new selected holdings
	_, _ = tx.ExecContext(ctx, `
DELETE FROM pit_holdings WHERE as_of_date = ? AND index_name = ? AND method = ?;
`, snap.AsOfDate, canonIndex, snap.Method)

	// 2. Upsert Candidate Records
	candidateQuery := `
INSERT OR REPLACE INTO pit_candidate_scores (
    as_of_date, index_name, method, ticker, sector,
    passed_stage1, data_fetch_failed, rejection_reason, raw_score, smoothed_score, effective_score,
    composite_rs, vcp_ratio, rvol_z_score, decayed_pp, delivery_delta,
    rdm_10, pillar4_blended, score_accel, score_5d_avg, pool_sigma,
    selected, final_weight, forward_return_21d, pillar4_uncalibrated, pillar4_insufficient_history,
    fair_price, upside_pct, mos_verdict, outcome
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);
`
	stmt, err := tx.PrepareContext(ctx, candidateQuery)
	if err != nil {
		return fmt.Errorf("prepare candidate insert: %w", err)
	}
	defer stmt.Close()

	isUncalibrated := (snap.AsOfDate <= "2026-09-10")

	for _, c := range snap.Candidates {
		outcome := c.Outcome
		if outcome == "" {
			if c.Selected {
				if policy == "BINARY_SENTRY_V1" {
					outcome = "SELECTED"
				} else {
					outcome = "LEGACY_SELECTED"
				}
			} else if c.PassedStage1 {
				if policy == "BINARY_SENTRY_V1" {
					if c.EffectiveScore < 30.0 {
						outcome = "HURDLE_REJECT"
					} else {
						outcome = "ALLOC_DROPS"
					}
				} else {
					outcome = "LEGACY_NOT_TOP_N"
				}
			} else {
				outcome = "STAGE1_REJECT"
			}
		}

		rdmVal := c.RDM10
		if rdmVal == 0 {
			rdmVal = 1.0
		}
		smoothedVal := c.SmoothedScore
		if c.PassedStage1 && smoothedVal == 0 {
			smoothedVal = c.RawScore
		} else if !c.PassedStage1 {
			smoothedVal = 0.0
		}

		_, err := stmt.ExecContext(ctx,
			snap.AsOfDate,
			canonIndex,
			snap.Method,
			c.Ticker,
			c.Sector,
			c.PassedStage1,
			c.DataFetchFailed,
			c.RejectionReason,
			c.RawScore,
			smoothedVal,
			c.EffectiveScore,
			c.CompositeRS,
			c.VCPRatio,
			c.RVOLZScore,
			c.DecayedPP,
			c.DeliveryDelta,
			rdmVal,
			c.Pillar4Blended,
			c.ScoreAccel,
			c.Score5DAvg,
			c.PoolSigma,
			c.Selected,
			c.FinalWeight,
			nil, // forward return initialized to NULL, backfilled after 21 trading sessions
			isUncalibrated,
			c.Pillar4InsufficientHistory,
			c.FairPrice,
			c.UpsidePct,
			c.MOSVerdict,
			outcome,
		)
		if err != nil {
			return fmt.Errorf("insert candidate %s: %w", c.Ticker, err)
		}

		if c.Selected && c.FinalWeight > 0 {
			_, _ = tx.ExecContext(ctx, `
INSERT INTO pit_holdings (as_of_date, index_name, method, ticker, weight)
VALUES (?, ?, ?, ?, ?)
ON CONFLICT (as_of_date, index_name, method, ticker) DO UPDATE SET weight = EXCLUDED.weight;
`, snap.AsOfDate, canonIndex, snap.Method, c.Ticker, c.FinalWeight)
		}

		if c.FairPrice > 0 {
			_, _ = tx.ExecContext(ctx, `
INSERT OR REPLACE INTO pit_fairprice_scores (
    as_of_date, index_name, method, ticker, sector,
    cmp, fair_price_ensemble, upside_pct, verdict,
    pessimistic_fp, optimistic_fp, raw_score, final_weight, created_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP);
`,
				snap.AsOfDate,
				canonIndex,
				snap.Method,
				c.Ticker,
				c.Sector,
				0.0,
				c.FairPrice,
				c.UpsidePct,
				c.MOSVerdict,
				c.FairPrice*0.80,
				c.FairPrice*1.15,
				c.RawScore,
				c.FinalWeight,
			)
		}
	}

	if err := tx.Commit(); err != nil {
		return err
	}

	// Synchronize shadow divergence results in background
	_ = p.SyncShadowResults(ctx, snap.AsOfDate, canonIndex, snap.Method)
	return nil
}

// SyncShadowResults computes and synchronizes Stage-1 shadow divergence for a given date, index, and method.
func (p *DB) SyncShadowResults(ctx context.Context, asOfDate, indexName, method string) error {
	indexName = NormalizeIndexName(indexName)
	syncQuery := `
WITH base AS (
    SELECT 
        c.as_of_date,
        c.index_name,
        c.method,
        c.ticker,
        COALESCE(NULLIF(c.sector, ''), 'Unknown') AS sector,
        c.passed_stage1 AS legacy_stage1_pass,
        COALESCE(NULLIF(c.rejection_reason, ''), 'Stage-1 Qualified') AS legacy_rejection_cause,
        (TRY_CAST(json_extract_string(f.raw_json, '$.AnnualOperatingIncome[-1].Value') AS DOUBLE) /
         NULLIF(TRY_CAST(json_extract_string(f.raw_json, '$.AnnualTotalAssets[-1].Value') AS DOUBLE) -
                TRY_CAST(json_extract_string(f.raw_json, '$.AnnualCurrentLiabilities[-1].Value') AS DOUBLE), 0)) * 100.0 AS roce_pct,
        CASE 
            WHEN c.rejection_reason LIKE '%0 weeks%' OR c.rejection_reason LIKE '%1 weeks%' THEN 0.50
            WHEN c.rejection_reason LIKE '%2 weeks%' OR c.rejection_reason LIKE '%3 weeks%' THEN 0.75
            ELSE 1.00
        END AS shadow_base_mult,
        c.delivery_delta,
        c.composite_rs,
        c.vcp_ratio,
        c.rejection_reason,
        f.raw_json
    FROM v_pit_candidate_scores c
    LEFT JOIN fundamentals f ON c.ticker = f.ticker
    WHERE (? = '' OR c.as_of_date = ?)
      AND c.index_name = ?
      AND c.method = ?
),
evaluated AS (
    SELECT
        as_of_date,
        index_name,
        method,
        ticker,
        sector,
        legacy_stage1_pass,
        legacy_rejection_cause,
        shadow_base_mult,
        delivery_delta,
        composite_rs,
        vcp_ratio,
        CASE
            WHEN legacy_stage1_pass THEN 'legacy_pass'
            WHEN (rejection_reason LIKE '%ROCE%' OR rejection_reason LIKE '%Capital Efficiency%')
                 AND composite_rs >= 0.15 AND vcp_ratio <= 1.20
                 AND (
                     (roce_pct >= 10.0 AND roce_pct < 12.0 AND delivery_delta >= 0.075)
                     OR delivery_delta >= 0.09
                 ) THEN 'delivery_override'
            WHEN (rejection_reason LIKE '%Cash Flow%' OR rejection_reason LIKE '%CFO%')
                 AND sector IN ('Financial Services', 'Real Estate')
                 AND delivery_delta >= 0.0
                 AND composite_rs > 0.0 AND vcp_ratio > 0.0 AND vcp_ratio <= 1.25
                 AND (sector != 'Financial Services' OR (
                     COALESCE(TRY_CAST(json_extract_string(raw_json, '$.ROE') AS DOUBLE), 0.0) >= 0.12
                     OR (TRY_CAST(json_extract_string(raw_json, '$.NetIncome') AS DOUBLE) > 0 
                         AND (TRY_CAST(json_extract_string(raw_json, '$.NetIncome') AS DOUBLE) / NULLIF(TRY_CAST(json_extract_string(raw_json, '$.MarketCap') AS DOUBLE) / NULLIF(TRY_CAST(json_extract_string(raw_json, '$.PBRatio') AS DOUBLE), 0), 0)) >= 0.12)
                 )) THEN 'sector_cfo_relief'
            ELSE 'blocked'
        END AS shadow_relief_channel
    FROM base
)
INSERT OR REPLACE INTO stage1_shadow_results (
    as_of_date, index_name, method, ticker, sector,
    legacy_stage1_pass, legacy_rejection_cause,
    shadow_stage1_pass, shadow_relief_channel, shadow_base_mult,
    delivery_delta, composite_rs, vcp_ratio,
    divergence_type, created_at
)
SELECT 
    as_of_date,
    index_name,
    method,
    ticker,
    sector,
    legacy_stage1_pass,
    legacy_rejection_cause,
    shadow_relief_channel != 'blocked' AS shadow_stage1_pass,
    shadow_relief_channel,
    shadow_base_mult,
    delivery_delta,
    composite_rs,
    vcp_ratio,
    CASE
        WHEN legacy_stage1_pass THEN 'ALIGNED_PASS'
        WHEN shadow_relief_channel != 'blocked' THEN 'RESCUED'
        ELSE 'ALIGNED_FAIL'
    END AS divergence_type,
    CURRENT_TIMESTAMP
FROM evaluated;
`
	_, err := p.db.ExecContext(ctx, syncQuery, asOfDate, asOfDate, indexName, method)
	return err
}

// BackfillForwardReturns backfills realized 21-trading-session forward returns
// for historical candidates from the prices table using the canonical trading_days calendar.
func (p *DB) BackfillForwardReturns(ctx context.Context) (int64, error) {
	query := `
WITH calendar_pairs AS (
    SELECT 
        d0.d AS start_date,
        dh.d AS exit_date
    FROM trading_days d0
    JOIN trading_days dh ON dh.seq = d0.seq + 21
),
fwd_returns AS (
    SELECT 
        s.ticker, 
        s.as_of_date,
        (ph.close - p0.close) / NULLIF(p0.close, 0) AS fwd_ret
    FROM pit_candidate_scores s
    JOIN calendar_pairs cp ON s.as_of_date = cp.start_date
    JOIN prices p0 ON s.ticker = p0.ticker AND p0.date = cp.start_date
    JOIN prices ph ON s.ticker = ph.ticker AND ph.date = cp.exit_date
    WHERE p0.close > 0 AND ph.close > 0
)
UPDATE pit_candidate_scores
SET forward_return_21d = f.fwd_ret
FROM fwd_returns f
WHERE pit_candidate_scores.ticker = f.ticker
  AND pit_candidate_scores.as_of_date = f.as_of_date
  AND pit_candidate_scores.forward_return_21d IS NULL;
`
	res, err := p.db.ExecContext(ctx, query)
	if err != nil {
		return 0, fmt.Errorf("backfill forward returns: %w", err)
	}
	rowsAffected, _ := res.RowsAffected()
	return rowsAffected, nil
}

// UpdateForwardReturns updates the realized forward return for a specific candidate at a historical date.
func (p *DB) UpdateForwardReturns(ctx context.Context, asOfDate, indexName, method, ticker string, fwdRet float64) error {
	query := `
UPDATE pit_candidate_scores 
SET forward_return_21d = ?
WHERE as_of_date = ? AND index_name = ? AND method = ? AND ticker = ?;
`
	_, err := p.db.ExecContext(ctx, query, fwdRet, asOfDate, indexName, method, ticker)
	return err
}

// GetPriorStage1Survivors returns all tickers that passed Stage-1 screening in the most recent
// PIT snapshot strictly prior to asOfDate.
func (p *DB) GetPriorStage1Survivors(ctx context.Context, indexName, method, asOfDate string) (map[string]bool, error) {
	cleanIndex := strings.NewReplacer(",", "_", " ", "_", "^", "").Replace(indexName)
	targetDate := asOfDate
	if targetDate == "" {
		targetDate = "9999-12-31"
	}
	query := `
WITH latest_prev_run AS (
    SELECT DISTINCT strftime(as_of_date, '%Y-%m-%d') as dt
    FROM pit_runs
    WHERE (index_name = ? OR index_name = ?) AND method = ? AND strftime(as_of_date, '%Y-%m-%d') < ?
    ORDER BY dt DESC
    LIMIT 1
)
SELECT ticker
FROM v_pit_candidate_scores
WHERE (index_name = ? OR index_name = ?) AND method = ?
  AND strftime(as_of_date, '%Y-%m-%d') = (SELECT dt FROM latest_prev_run)
  AND passed_stage1 = true;
`
	rows, err := p.db.QueryContext(ctx, query, cleanIndex, indexName, method, targetDate, cleanIndex, indexName, method)
	if err != nil {
		return nil, fmt.Errorf("querying prior stage1 survivors: %w", err)
	}
	defer rows.Close()

	survivors := make(map[string]bool)
	for rows.Next() {
		var ticker string
		if err := rows.Scan(&ticker); err == nil {
			survivors[ticker] = true
			cleanT := strings.TrimPrefix(ticker, "NSE:")
			survivors[cleanT] = true
			survivors["NSE:"+cleanT] = true
		}
	}
	return survivors, nil
}

// GetTrailingStage1Scores returns the arithmetic mean and session count of unsmoothed spot raw_scores
// across up to 5 most recent prior PIT runs (as_of_date < targetDate) for Stage-1 survivors.
func (p *DB) GetTrailingStage1Scores(ctx context.Context, indexName, method, asOfDate string) (map[string]stockpicker.TrailingScoreStats, error) {
	cleanIndex := NormalizeIndexName(indexName)
	targetDate := asOfDate
	if targetDate == "" {
		targetDate = "9999-12-31"
	}
	query := `
WITH trailing_dates AS (
    SELECT DISTINCT strftime(as_of_date, '%Y-%m-%d') AS dt
    FROM pit_runs
    WHERE (index_name = ? OR index_name = ?) AND method = ? AND strftime(as_of_date, '%Y-%m-%d') < ?
    ORDER BY dt DESC
    LIMIT 5
)
SELECT ticker, AVG(raw_score) AS avg_5d, COUNT(*) AS cnt
FROM v_pit_candidate_scores
WHERE (index_name = ? OR index_name = ?) AND method = ?
  AND strftime(as_of_date, '%Y-%m-%d') IN (SELECT dt FROM trailing_dates)
  AND passed_stage1 = true
  AND (data_fetch_failed = false OR data_fetch_failed IS NULL)
  AND raw_score > 0.0
GROUP BY ticker;
`
	rows, err := p.db.QueryContext(ctx, query, cleanIndex, indexName, method, targetDate, cleanIndex, indexName, method)
	if err != nil {
		return nil, fmt.Errorf("querying trailing stage1 scores: %w", err)
	}
	defer rows.Close()

	res := make(map[string]stockpicker.TrailingScoreStats)
	for rows.Next() {
		var ticker string
		var avg5d float64
		var cnt int
		if err := rows.Scan(&ticker, &avg5d, &cnt); err == nil {
			st := stockpicker.TrailingScoreStats{Avg5D: avg5d, Count: cnt}
			res[ticker] = st
			cleanT := strings.TrimPrefix(ticker, "NSE:")
			res[cleanT] = st
			res["NSE:"+cleanT] = st
		}
	}
	return res, rows.Err()
}

// GetQuarantinedTickers returns candidates that have suffered institutional distribution flight (delivery_delta <= -8.0%)
// in the most recent PIT snapshots prior to asOfDate.
func (p *DB) GetQuarantinedTickers(ctx context.Context, indexName, method, asOfDate string) (map[string]string, error) {
	return p.GetQuarantinedTickersAt(ctx, indexName, method, asOfDate, false)
}

// GetQuarantinedTickersAt returns quarantined candidates prior to asOfDate (when includeSpotT0 is false)
// or including asOfDate itself (when includeSpotT0 is true) for T0 entry gating.
func (p *DB) GetQuarantinedTickersAt(ctx context.Context, indexName, method, asOfDate string, includeSpotT0 bool) (map[string]string, error) {
	cleanIndex := strings.NewReplacer(",", "_", " ", "_", "^", "").Replace(indexName)
	targetDate := asOfDate
	if targetDate == "" {
		targetDate = "9999-12-31"
	}
	dateOp := "<"
	if includeSpotT0 && asOfDate != "" {
		dateOp = "<="
	}
	query := fmt.Sprintf(`
WITH ranked_dates AS (
    SELECT DISTINCT strftime(as_of_date, '%%Y-%%m-%%d') as dt
    FROM v_pit_candidate_scores
    WHERE (index_name = ? OR index_name = ?) AND method = ? AND strftime(as_of_date, '%%Y-%%m-%%d') %s ?
    ORDER BY dt DESC
    LIMIT 4
),
candidate_deltas AS (
    SELECT 
        c.ticker,
        strftime(c.as_of_date, '%%Y-%%m-%%d') as dt,
        c.raw_score,
        c.vcp_ratio,
        c.delivery_delta,
        c.raw_score - LAG(c.raw_score, 1) OVER (PARTITION BY c.ticker ORDER BY c.as_of_date) AS delta_1d,
        c.raw_score - LAG(c.raw_score, 3) OVER (PARTITION BY c.ticker ORDER BY c.as_of_date) AS delta_3d
    FROM v_pit_candidate_scores c
    WHERE (c.index_name = ? OR c.index_name = ?) AND c.method = ?
      AND strftime(c.as_of_date, '%%Y-%%m-%%d') IN (SELECT dt FROM ranked_dates)
)
SELECT ticker, dt, delta_1d, delta_3d, delivery_delta
FROM candidate_deltas
WHERE dt = (SELECT MAX(dt) FROM ranked_dates)
  AND %s;
`, dateOp, SQLQuarantinePredicate("delta_1d", "delta_3d", "vcp_ratio", "delivery_delta"))
	rows, err := p.db.QueryContext(ctx, query, cleanIndex, indexName, method, targetDate, cleanIndex, indexName, method)
	if err != nil {
		return nil, fmt.Errorf("querying quarantined tickers: %w", err)
	}
	defer rows.Close()

	quarantined := make(map[string]string)
	for rows.Next() {
		var ticker, dt string
		var d1Ptr, d3Ptr, delivPtr *float64
		if err := rows.Scan(&ticker, &dt, &d1Ptr, &d3Ptr, &delivPtr); err == nil {
			var reasons []string
			if delivPtr != nil && *delivPtr <= -0.08 {
				reasons = append(reasons, fmt.Sprintf("Deliv %+.1f%%", *delivPtr*100.0))
			}
			shortDt := dt
			if len(dt) == 10 {
				shortDt = dt[5:]
			}
			quarantined[ticker] = fmt.Sprintf("QUARANTINE (%s: %s)", shortDt, strings.Join(reasons, " / "))
		}
	}
	return quarantined, nil
}

// BuildPreMultiplierHistory constructs on-the-fly pre-multiplier history for active candidates across tradingCalendarDesc.
// Reconstructs pre-multiplier scores by:
// 1. Preserving un-multiplied legacy scores for t <= "2026-11-11"
// 2. Removing base duration multipliers (0.50x, 0.75x) and DSO penalties (0.90x) for t >= "2026-11-12"
func (p *DB) BuildPreMultiplierHistory(
	ctx context.Context,
	asOfDate string,
	tickers []string,
	tradingCalendarDesc []string,
) (map[string]map[string]float64, error) {
	if len(tickers) == 0 {
		return make(map[string]map[string]float64), nil
	}
	dates := tradingCalendarDesc
	if len(dates) == 0 {
		targetDate := asOfDate
		if targetDate == "" {
			targetDate = "9999-12-31"
		}
		dRows, dErr := p.db.QueryContext(ctx, `
			SELECT DISTINCT strftime(as_of_date, '%Y-%m-%d') AS dt
			FROM pit_runs
			WHERE method = 'earlymb' AND strftime(as_of_date, '%Y-%m-%d') <= ?
			ORDER BY dt DESC
			LIMIT 5
		`, targetDate)
		if dErr == nil {
			defer dRows.Close()
			for dRows.Next() {
				var dt string
				if err := dRows.Scan(&dt); err == nil {
					dates = append(dates, dt)
				}
			}
		}
	}
	if len(dates) == 0 {
		return make(map[string]map[string]float64), nil
	}

	datePlaceholders := make([]string, len(dates))
	args := make([]interface{}, 0, len(dates)+len(tickers))
	for i, d := range dates {
		datePlaceholders[i] = "?"
		args = append(args, d)
	}

	tickerPlaceholders := make([]string, len(tickers))
	for i, t := range tickers {
		tickerPlaceholders[i] = "?"
		args = append(args, t)
	}

	query := fmt.Sprintf(`
		SELECT 
			strftime(c.as_of_date, '%%Y-%%m-%%d') AS dt,
			c.ticker,
			c.raw_score,
			COALESCE(c.vcp_ratio, 0.0),
			COALESCE(c.delivery_delta, 0.0),
			COALESCE(s.shadow_base_mult, 1.0) AS base_mult
		FROM pit_candidate_scores c
		LEFT JOIN stage1_shadow_results s
		  ON c.as_of_date = s.as_of_date 
		 AND c.ticker = s.ticker 
		 AND c.index_name = s.index_name 
		 AND c.method = s.method
		WHERE c.method = 'earlymb'
		  AND strftime(c.as_of_date, '%%Y-%%m-%%d') IN (%s)
		  AND c.ticker IN (%s)
		ORDER BY c.ticker, dt DESC
	`, strings.Join(datePlaceholders, ","), strings.Join(tickerPlaceholders, ","))

	rows, err := p.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("BuildPreMultiplierHistory query: %w", err)
	}
	defer rows.Close()

	res := make(map[string]map[string]float64, len(tickers))
	candidateDivisors := []float64{1.0, 0.75, 0.50, 0.90, 0.675, 0.45}

	for rows.Next() {
		var dt, ticker string
		var rawScore, vcpRatio, delivDelta, baseMult float64
		if err := rows.Scan(&dt, &ticker, &rawScore, &vcpRatio, &delivDelta, &baseMult); err != nil {
			continue
		}
		if rawScore <= 0 {
			continue
		}

		var preMult float64
		if dt <= "2026-11-11" {
			// Pre-11-12 scale break: single-decimal un-multiplied base score
			preMult = rawScore
		} else {
			// Post-11-12: remove multipliers
			if math.Abs(rawScore-math.Round(rawScore*10.0)/10.0) < 1e-4 {
				preMult = rawScore
			} else {
				// Test candidate divisors to restore original single-decimal precision
				divs := candidateDivisors
				if baseMult > 0 && baseMult < 1.0 {
					divs = append([]float64{baseMult, baseMult * 0.90}, candidateDivisors...)
				}
				found := false
				for _, div := range divs {
					cand := rawScore / div
					rounded := math.Round(cand*10.0) / 10.0
					if math.Abs(cand-rounded) < 1e-3 {
						preMult = rounded
						found = true
						break
					}
				}
				if !found {
					if baseMult > 0 {
						preMult = math.Round((rawScore/baseMult)*10.0) / 10.0
					} else {
						preMult = rawScore
					}
				}
			}
		}

		if _, ok := res[ticker]; !ok {
			res[ticker] = make(map[string]float64)
		}
		res[ticker][dt] = preMult
	}

	return res, rows.Err()
}

// RecomputeHistoricalScores recomputes raw_score across historical candidate scores
// in the Point-in-Time database using the interaction modifiers and delivery quality rules.
func (p *DB) RecomputeHistoricalScores(ctx context.Context, indexName, method string) (int64, error) {
	cleanIndex := strings.NewReplacer(",", "_", " ", "_", "^", "").Replace(indexName)
	query := `
WITH price_tr AS (
    SELECT 
        ticker,
        date,
        close,
        open,
        LAG(close, 1) OVER (PARTITION BY ticker ORDER BY date) AS prev_close,
        GREATEST(
            ABS(close - COALESCE(open, close)),
            GREATEST(
                ABS(close - LAG(close, 1, close) OVER (PARTITION BY ticker ORDER BY date)),
                ABS(COALESCE(open, close) - LAG(close, 1, close) OVER (PARTITION BY ticker ORDER BY date))
            )
        ) AS tr
    FROM prices
),
price_features AS (
    SELECT 
        ticker,
        date,
        close,
        CASE
            WHEN prev_close > 0.0 THEN (close - prev_close) / prev_close
            ELSE 0.0
        END AS ret1d,
        AVG(close) OVER (
            PARTITION BY ticker 
            ORDER BY date 
            ROWS BETWEEN 19 PRECEDING AND CURRENT ROW
        ) AS sma20,
        AVG(tr) OVER (
            PARTITION BY ticker 
            ORDER BY date 
            ROWS BETWEEN 9 PRECEDING AND CURRENT ROW
        ) AS atr10
    FROM price_tr
),
pivot_raw AS (
    SELECT
        s.as_of_date,
        s.index_name,
        s.method,
        s.ticker,
        s.composite_rs,
        s.vcp_ratio,
        s.rvol_z_score,
        s.decayed_pp,
        s.delivery_delta,
        pf.ret1d,
        CASE
            WHEN pf.atr10 > 0.0 AND pf.sma20 > 0.0 THEN (pf.close - pf.sma20) / pf.atr10
            ELSE NULL
        END AS z_base
    FROM pit_candidate_scores s
    JOIN price_features pf ON s.ticker = pf.ticker AND s.as_of_date = pf.date
    WHERE (s.index_name = ? OR s.index_name = ?) AND s.method = ?
),
pivot_damped AS (
    SELECT
        *,
        CASE
            WHEN z_base IS NULL THEN 1.0
            WHEN z_base >= -0.5 AND z_base <= 0.5 THEN 1.15
            WHEN z_base > 0.5 AND z_base <= 1.5 THEN 1.15 - 0.15 * (z_base - 0.5)
            WHEN z_base > 1.5 THEN GREATEST(0.50, 1.00 - 0.25 * (z_base - 1.5))
            WHEN z_base < -0.5 AND z_base >= -1.5 THEN 1.15 + 0.15 * (z_base + 0.5)
            ELSE GREATEST(0.60, 1.00 + 0.20 * (z_base + 1.5))
        END AS raw_pivot_damp
    FROM pivot_raw
),
recomputed AS (
    SELECT 
        as_of_date,
        index_name,
        method,
        ticker,
        40.0 * GREATEST(0.0, LEAST(1.0, (composite_rs - (-0.30)) / (0.70 - (-0.30)))) AS p1,
        40.0 * GREATEST(0.0, LEAST(1.0, (0.75 - vcp_ratio) / (0.75 - 0.25))) AS p2,
        CASE 
            WHEN delivery_delta < -0.05 THEN
                ((5.0 * GREATEST(0.0, LEAST(1.0, (rvol_z_score - 0.0) / (3.0 - 0.0)))) +
                 (5.0 * GREATEST(0.0, LEAST(1.0, (decayed_pp - 0.0) / (12.0 - 0.0))))) *
                (1.0 - LEAST(0.50, ABS(delivery_delta + 0.05) * 2.5))
            ELSE
                ((5.0 * GREATEST(0.0, LEAST(1.0, (rvol_z_score - 0.0) / (3.0 - 0.0)))) +
                 (5.0 * GREATEST(0.0, LEAST(1.0, (decayed_pp - 0.0) / (12.0 - 0.0)))))
        END AS p3,
        10.0 * GREATEST(0.0, LEAST(1.0, (delivery_delta - (-0.10)) / (0.15 - (-0.10)))) AS p4,
        CASE 
            WHEN vcp_ratio > 0.85 THEN GREATEST(0.50, 1.0 - 0.50 * (vcp_ratio - 0.85))
            ELSE 1.0
        END AS vcp_damp,
        1.0 + (2.0 * GREATEST(-0.20, LEAST(0.10, delivery_delta))) AS deliv_mult,
        CASE
            WHEN (ret1d < -0.04 OR delivery_delta < -0.05) AND raw_pivot_damp > 1.0 THEN 1.0
            ELSE raw_pivot_damp
        END AS pivot_damp
    FROM pivot_damped
)
UPDATE pit_candidate_scores
SET raw_score = CASE 
        WHEN passed_stage1 = false THEN 0.0
        ELSE GREATEST(0.0, LEAST(100.0, ROUND((r.p1 + r.p2 + r.p3 + r.p4) * (r.vcp_damp * r.deliv_mult * r.pivot_damp) * 10.0) / 10.0))
    END
FROM recomputed r
WHERE pit_candidate_scores.as_of_date = r.as_of_date
  AND pit_candidate_scores.index_name = r.index_name
  AND pit_candidate_scores.method = r.method
  AND pit_candidate_scores.ticker = r.ticker;
`
	res, err := p.db.ExecContext(ctx, query, cleanIndex, indexName, method)
	if err != nil {
		return 0, fmt.Errorf("recompute historical scores: %w", err)
	}
	rowsAffected, _ := res.RowsAffected()
	return rowsAffected, nil
}

// HasRun returns whether a run snapshot exists for the given asOfDate, indexName, and method.
func (p *DB) HasRun(ctx context.Context, asOfDate, indexName, method string) (bool, error) {
	var count int64
	cleanIndex := strings.NewReplacer(",", "_", " ", "_", "^", "").Replace(indexName)
	query := `SELECT count(*) FROM v_pit_runs WHERE as_of_date = ? AND (index_name = ? OR index_name = ? OR index_name = 'niftytotalmarket') AND method = ?;`
	err := p.db.QueryRowContext(ctx, query, asOfDate, cleanIndex, indexName, method).Scan(&count)
	if err != nil {
		// Fallback to base pit_runs if view not ready
		query = `SELECT count(*) FROM pit_runs WHERE as_of_date = ? AND (index_name = ? OR index_name = ? OR index_name = 'niftytotalmarket') AND method = ?;`
		err = p.db.QueryRowContext(ctx, query, asOfDate, cleanIndex, indexName, method).Scan(&count)
		if err != nil {
			return false, err
		}
	}
	return count > 0, nil
}

// GetLatestRunDate returns the most recent as_of_date for the given indexName and method.
func (p *DB) GetLatestRunDate(ctx context.Context, indexName, method string) (string, error) {
	var dt string
	cleanIndex := strings.NewReplacer(",", "_", " ", "_", "^", "").Replace(indexName)
	query := `SELECT as_of_date::VARCHAR FROM v_pit_runs WHERE (index_name = ? OR index_name = ? OR index_name = 'niftytotalmarket') AND method = ? ORDER BY as_of_date DESC LIMIT 1;`
	err := p.db.QueryRowContext(ctx, query, cleanIndex, indexName, method).Scan(&dt)
	if err != nil {
		return "", err
	}
	return dt, nil
}

// GetRunSyncTime returns the creation/sync timestamp for a run snapshot.
func (p *DB) GetRunSyncTime(ctx context.Context, asOfDate, indexName, method string) (time.Time, error) {
	var t time.Time
	cleanIndex := strings.NewReplacer(",", "_", " ", "_", "^", "").Replace(indexName)
	query := `SELECT created_at FROM v_pit_runs WHERE as_of_date = ? AND (index_name = ? OR index_name = ? OR index_name = 'niftytotalmarket') AND method = ? ORDER BY created_at DESC LIMIT 1;`
	err := p.db.QueryRowContext(ctx, query, asOfDate, cleanIndex, indexName, method).Scan(&t)
	if err != nil {
		// Fallback to base pit_runs
		query = `SELECT created_at FROM pit_runs WHERE as_of_date = ? AND (index_name = ? OR index_name = ? OR index_name = 'niftytotalmarket') AND method = ? ORDER BY created_at DESC LIMIT 1;`
		err = p.db.QueryRowContext(ctx, query, asOfDate, cleanIndex, indexName, method).Scan(&t)
		if err != nil {
			return time.Time{}, err
		}
	}
	ist := time.FixedZone("IST", 5*3600+30*60)
	return t.In(ist), nil
}

// GetCandidateTemporalVelocities queries DuckDB for chronological score trajectories and survival streaks.
func (p *DB) GetCandidateTemporalVelocities(
	ctx context.Context,
	indexName, method, excludeDate string,
	lookbackRuns int,
) (map[string]stockpicker.TemporalVelocity, error) {
	if lookbackRuns <= 0 {
		lookbackRuns = 5
	}

	// 1. Find the latest distinct dates (excluding excludeDate if specified)
	dateQuery := `
SELECT DISTINCT as_of_date 
FROM v_pit_runs 
WHERE index_name = ? AND method = ? AND (? = '' OR as_of_date != ?)
ORDER BY as_of_date DESC 
LIMIT ?;
`
	rows, err := p.db.QueryContext(ctx, dateQuery, indexName, method, excludeDate, excludeDate, lookbackRuns)
	if err != nil {
		return nil, fmt.Errorf("query past run dates: %w", err)
	}
	defer rows.Close()

	var datesDesc []string
	for rows.Next() {
		var dt string
		if err := rows.Scan(&dt); err == nil {
			datesDesc = append(datesDesc, dt)
		}
	}
	rows.Close()

	if len(datesDesc) == 0 {
		return make(map[string]stockpicker.TemporalVelocity), nil
	}

	// Reverse to ascending chronological order [T-2, T-1, ...]
	var datesAsc []string
	for _, d := range slices.Backward(datesDesc) {
		datesAsc = append(datesAsc, d)
	}

	datePlaceholders := make([]string, len(datesAsc))
	dateArgs := make([]any, len(datesAsc)+2)
	dateArgs[0] = indexName
	dateArgs[1] = method
	for i, dt := range datesAsc {
		datePlaceholders[i] = "?"
		dateArgs[i+2] = dt
	}

	scoreQuery := fmt.Sprintf(`
SELECT 
    as_of_date,
    ticker,
    passed_stage1,
    COALESCE(data_fetch_failed, false),
    raw_score,
    COALESCE(delivery_delta, 0.0)
FROM v_pit_candidate_scores
WHERE index_name = ? AND method = ? AND as_of_date IN (%s)
ORDER BY as_of_date ASC;
`, strings.Join(datePlaceholders, ","))

	sRows, err := p.db.QueryContext(ctx, scoreQuery, dateArgs...)
	if err != nil {
		return nil, fmt.Errorf("query candidate scores: %w", err)
	}
	defer sRows.Close()

	type runPoint struct {
		Date         string
		PassedStage1 bool
		DataFailed   bool
		RawScore     float64
		DelivDelta   float64
	}
	tickerHistory := make(map[string][]runPoint)
	for sRows.Next() {
		var dt, t string
		var pass, dataFailed bool
		var score, deliv float64
		if err := sRows.Scan(&dt, &t, &pass, &dataFailed, &score, &deliv); err == nil {
			tickerHistory[t] = append(tickerHistory[t], runPoint{
				Date:         dt,
				PassedStage1: pass,
				DataFailed:   dataFailed,
				RawScore:     score,
				DelivDelta:   deliv,
			})
		}
	}

	result := make(map[string]stockpicker.TemporalVelocity)
	for t, points := range tickerHistory {
		tv := stockpicker.TemporalVelocity{
			Ticker:        t,
			RunsEvaluated: len(points),
		}

		consec := 0
		// Walk backwards from most recent past point
		for _, point := range slices.Backward(points) {
			if point.PassedStage1 && !point.DataFailed && point.RawScore > 0 {
				consec++
			} else {
				break
			}
		}
		tv.ConsecutivePass = consec

		sumScore := 0.0
		for _, pt := range points {
			tv.Dates = append(tv.Dates, pt.Date)
			tv.ScoreTrajectory = append(tv.ScoreTrajectory, pt.RawScore)
			sumScore += pt.RawScore
		}
		if len(points) > 0 {
			tv.AvgScore = sumScore / float64(len(points))
			tv.LatestDelivDelta = points[len(points)-1].DelivDelta
		}
		if len(points) >= 2 {
			tv.VelocityDelta = points[len(points)-1].RawScore - points[len(points)-2].RawScore
		}

		result[t] = tv
	}

	return result, nil
}

func (p *DB) initIndexConstituents(ctx context.Context) error {
	schema := `
CREATE TABLE IF NOT EXISTS index_constituents (
    index_name VARCHAR NOT NULL,
    ticker VARCHAR NOT NULL,
    PRIMARY KEY (index_name, ticker)
);
`
	if _, err := p.db.ExecContext(ctx, schema); err != nil {
		return err
	}

	// Check if already populated
	var count int64
	_ = p.db.QueryRowContext(ctx, "SELECT count(*) FROM index_constituents;").Scan(&count)
	if count > 0 {
		return nil
	}

	files := []struct {
		indexName string
		path      string
		legacy    string
	}{
		{"NIFTY50", "data/universe/NIFTY50.csv", "data/universe_snapshots/NIFTY50.csv"},
		{"microcap250", "data/universe/microcap250.csv", "data/universe_snapshots/microcap250.csv"},
		{"smallcap250", "data/universe/smallcap250.csv", "data/universe_snapshots/smallcap250.csv"},
		{"microcap250_smallcap250", "data/universe/microcap250_smallcap250.csv", "data/universe_snapshots/microcap250_smallcap250.csv"},
	}

	for _, f := range files {
		candidates := []string{
			f.path,
			filepath.Join("..", f.path),
			filepath.Join("..", "..", f.path),
			f.legacy,
			filepath.Join("..", f.legacy),
			filepath.Join("..", "..", f.legacy),
		}
		for _, cp := range candidates {
			if _, err := os.Stat(cp); err == nil {
				query := fmt.Sprintf(`
INSERT OR REPLACE INTO index_constituents
SELECT '%s' as index_name, 'NSE:' || trim(symbol) as ticker 
FROM read_csv_auto('%s', header=false, names=['symbol'])
WHERE trim(symbol) != '' AND trim(symbol) NOT LIKE '%%%%DUMMY%%%%';
`, f.indexName, cp)
				_, _ = p.db.ExecContext(ctx, query)
				break
			}
		}
	}
	return nil
}

func (p *DB) initViews(ctx context.Context) error {
	viewDDL := `
CREATE OR REPLACE VIEW v_pit_candidate_scores AS
SELECT 
    as_of_date,
    index_name,
    method,
    ticker,
    sector,
    passed_stage1,
    data_fetch_failed,
    rejection_reason,
    raw_score,
    COALESCE(NULLIF(smoothed_score, 0.0), raw_score) AS smoothed_score,
    effective_score,
    composite_rs,
    vcp_ratio,
    rvol_z_score,
    decayed_pp,
    delivery_delta,
    COALESCE(rdm_10, 1.0) AS rdm_10,
    COALESCE(pillar4_blended, 0.0) AS pillar4_blended,
    COALESCE(score_accel, 0.0) AS score_accel,
    COALESCE(score_5d_avg, 0.0) AS score_5d_avg,
    COALESCE(pool_sigma, 0.0) AS pool_sigma,
    selected,
    final_weight,
    forward_return_21d,
    pillar4_uncalibrated,
    pillar4_insufficient_history,
    fair_price,
    upside_pct,
    mos_verdict,
    outcome
FROM pit_candidate_scores
UNION ALL
SELECT 
    p.as_of_date,
    c.index_name,
    p.method,
    p.ticker,
    p.sector,
    p.passed_stage1,
    p.data_fetch_failed,
    p.rejection_reason,
    p.raw_score,
    COALESCE(NULLIF(p.smoothed_score, 0.0), p.raw_score) AS smoothed_score,
    p.effective_score,
    p.composite_rs,
    p.vcp_ratio,
    p.rvol_z_score,
    p.decayed_pp,
    p.delivery_delta,
    COALESCE(p.rdm_10, 1.0) AS rdm_10,
    COALESCE(p.pillar4_blended, 0.0) AS pillar4_blended,
    COALESCE(p.score_accel, 0.0) AS score_accel,
    COALESCE(p.score_5d_avg, 0.0) AS score_5d_avg,
    COALESCE(p.pool_sigma, 0.0) AS pool_sigma,
    p.selected,
    p.final_weight,
    p.forward_return_21d,
    p.pillar4_uncalibrated,
    p.pillar4_insufficient_history,
    p.fair_price,
    p.upside_pct,
    p.mos_verdict,
    p.outcome
FROM pit_candidate_scores p
JOIN index_constituents c ON p.ticker = c.ticker
WHERE p.index_name = 'niftytotalmarket'
  AND NOT EXISTS (
      SELECT 1 FROM pit_candidate_scores existing
      WHERE existing.as_of_date = p.as_of_date 
        AND existing.index_name = c.index_name 
        AND existing.method = p.method 
        AND existing.ticker = p.ticker
  )
UNION ALL
SELECT 
    p.as_of_date,
    'small250' as index_name,
    p.method,
    p.ticker,
    p.sector,
    p.passed_stage1,
    p.data_fetch_failed,
    p.rejection_reason,
    p.raw_score,
    COALESCE(NULLIF(p.smoothed_score, 0.0), p.raw_score) AS smoothed_score,
    p.effective_score,
    p.composite_rs,
    p.vcp_ratio,
    p.rvol_z_score,
    p.decayed_pp,
    p.delivery_delta,
    COALESCE(p.rdm_10, 1.0) AS rdm_10,
    COALESCE(p.pillar4_blended, 0.0) AS pillar4_blended,
    COALESCE(p.score_accel, 0.0) AS score_accel,
    COALESCE(p.score_5d_avg, 0.0) AS score_5d_avg,
    COALESCE(p.pool_sigma, 0.0) AS pool_sigma,
    p.selected,
    p.final_weight,
    p.forward_return_21d,
    p.pillar4_uncalibrated,
    p.pillar4_insufficient_history,
    p.fair_price,
    p.upside_pct,
    p.mos_verdict,
    p.outcome
FROM pit_candidate_scores p
JOIN index_constituents c ON p.ticker = c.ticker
WHERE p.index_name = 'niftytotalmarket'
  AND c.index_name = 'smallcap250'
  AND NOT EXISTS (
      SELECT 1 FROM pit_candidate_scores existing
      WHERE existing.as_of_date = p.as_of_date 
        AND existing.index_name = 'small250' 
        AND existing.method = p.method 
        AND existing.ticker = p.ticker
  );

CREATE OR REPLACE VIEW v_fairprice_alpha_tracking AS
SELECT 
    fp.as_of_date,
    fp.ticker,
    fp.sector,
    fp.method,
    fp.cmp AS entry_cmp,
    fp.fair_price_ensemble,
    fp.upside_pct,
    fp.verdict,
    fp.model_cv,
    LEAD(fp.cmp, 1) OVER (PARTITION BY fp.ticker, fp.method ORDER BY fp.as_of_date) AS realized_cmp_next,
    ((LEAD(fp.cmp, 1) OVER (PARTITION BY fp.ticker, fp.method ORDER BY fp.as_of_date) - fp.cmp) / fp.cmp) * 100.0 AS forward_21d_return,
    CASE 
        WHEN fp.upside_pct > 15.0 AND LEAD(fp.cmp, 1) OVER (PARTITION BY fp.ticker, fp.method ORDER BY fp.as_of_date) > fp.cmp THEN 1
        WHEN fp.upside_pct < -10.0 AND LEAD(fp.cmp, 1) OVER (PARTITION BY fp.ticker, fp.method ORDER BY fp.as_of_date) < fp.cmp THEN 1
        ELSE 0
    END AS directionally_accurate
FROM pit_fairprice_scores fp;

CREATE OR REPLACE VIEW v_pit_runs AS
SELECT
    as_of_date, index_name, method, regime_multiplier,
    total_constituents, stage1_survivors, selected_count, pillar4_uncalibrated, created_at,
    selection_policy, engine_commit, r_raw, r_eff, hurdle_raw_pts, bench_last_bar, breadth_last_bar,
    degraded, degraded_inferred, equity_weight, holdings_recorded, config_sha, capture_mode
FROM pit_runs
UNION ALL
SELECT 
    p.as_of_date,
    c.index_name,
    p.method,
    r.regime_multiplier,
    count(*)::INT as total_constituents,
    count(CASE WHEN p.passed_stage1 THEN 1 END)::INT as stage1_survivors,
    count(CASE WHEN p.selected THEN 1 END)::INT as selected_count,
    r.pillar4_uncalibrated,
    r.created_at,
    r.selection_policy,
    r.engine_commit,
    r.r_raw,
    r.r_eff,
    r.hurdle_raw_pts,
    r.bench_last_bar,
    r.breadth_last_bar,
    r.degraded,
    r.degraded_inferred,
    r.equity_weight,
    r.holdings_recorded,
    r.config_sha,
    r.capture_mode
FROM pit_candidate_scores p
JOIN index_constituents c ON p.ticker = c.ticker
JOIN pit_runs r ON p.as_of_date = r.as_of_date AND r.index_name = 'niftytotalmarket' AND r.method = p.method
WHERE p.index_name = 'niftytotalmarket'
  AND NOT EXISTS (
      SELECT 1 FROM pit_runs existing
      WHERE existing.as_of_date = p.as_of_date
        AND existing.index_name = c.index_name
        AND existing.method = p.method
  )
GROUP BY p.as_of_date, c.index_name, p.method, r.regime_multiplier, r.pillar4_uncalibrated, r.created_at,
         r.selection_policy, r.engine_commit, r.r_raw, r.r_eff, r.hurdle_raw_pts, r.bench_last_bar, r.breadth_last_bar,
         r.degraded, r.degraded_inferred, r.equity_weight, r.holdings_recorded, r.config_sha, r.capture_mode
UNION ALL
SELECT 
    p.as_of_date,
    'small250' as index_name,
    p.method,
    r.regime_multiplier,
    count(*)::INT as total_constituents,
    count(CASE WHEN p.passed_stage1 THEN 1 END)::INT as stage1_survivors,
    count(CASE WHEN p.selected THEN 1 END)::INT as selected_count,
    r.pillar4_uncalibrated,
    r.created_at,
    r.selection_policy,
    r.engine_commit,
    r.r_raw,
    r.r_eff,
    r.hurdle_raw_pts,
    r.bench_last_bar,
    r.breadth_last_bar,
    r.degraded,
    r.degraded_inferred,
    r.equity_weight,
    r.holdings_recorded,
    r.config_sha,
    r.capture_mode
FROM pit_candidate_scores p
JOIN index_constituents c ON p.ticker = c.ticker
JOIN pit_runs r ON p.as_of_date = r.as_of_date AND r.index_name = 'niftytotalmarket' AND r.method = p.method
WHERE p.index_name = 'niftytotalmarket'
  AND c.index_name = 'smallcap250'
  AND NOT EXISTS (
      SELECT 1 FROM pit_runs existing
      WHERE existing.as_of_date = p.as_of_date
        AND existing.index_name = 'small250'
        AND existing.method = p.method
  )
GROUP BY p.as_of_date, p.method, r.regime_multiplier, r.pillar4_uncalibrated, r.created_at,
         r.selection_policy, r.engine_commit, r.r_raw, r.r_eff, r.hurdle_raw_pts, r.bench_last_bar, r.breadth_last_bar,
         r.degraded, r.degraded_inferred, r.equity_weight, r.holdings_recorded, r.config_sha, r.capture_mode;

CREATE OR REPLACE MACRO base_duration_multiplier(weeks_in_zone) AS (
    CASE
        WHEN weeks_in_zone >= 4 THEN 1.0
        WHEN weeks_in_zone >= 2 THEN 0.75
        WHEN weeks_in_zone >= 0 THEN 0.5
    END
);

CREATE OR REPLACE VIEW v_data_integrity_check AS
SELECT 
    as_of_date,
    index_name,
    method,
    count(*)::INT AS total_candidates,
    count(CASE WHEN data_fetch_failed THEN 1 END)::INT AS fetch_failed_count,
    count(CASE WHEN rejection_reason LIKE '%Unverified%' OR rejection_reason LIKE '%fetch%' THEN 1 END)::INT AS unverified_count
FROM pit_candidate_scores
GROUP BY as_of_date, index_name, method;

CREATE OR REPLACE VIEW v_strategy_consensus AS
SELECT 
    m.as_of_date,
    m.ticker,
    m.sector,
    m.effective_score AS mb_score,
    e.effective_score AS earlymb_score,
    (COALESCE(m.effective_score, 0) + COALESCE(e.effective_score, 0)) AS consensus_score,
    m.passed_stage1 AS mb_passed_stage1,
    e.passed_stage1 AS earlymb_passed_stage1,
    e.vcp_ratio,
    e.delivery_delta,
    e.rvol_z_score
FROM pit_candidate_scores m
JOIN pit_candidate_scores e 
  ON m.as_of_date = e.as_of_date 
 AND m.ticker = e.ticker
 AND m.index_name = e.index_name
WHERE m.method = 'multibagger' 
  AND e.method = 'earlymb'
  AND m.index_name = 'niftytotalmarket';

CREATE OR REPLACE VIEW v_pit_data_health AS
SELECT * FROM pit_data_health;
`
	_, err := p.db.ExecContext(ctx, viewDDL)
	return err
}

// StampRunProvenance updates engine_commit and capture_mode on an existing pit_runs row
// (defaulting to the latest as_of_date when asOfDate is empty) using the current working tree
// provenance guard (+dirty -> DIRTY, clean -> LIVE).
func (p *DB) StampRunProvenance(ctx context.Context, indexName, method, asOfDate string) (string, string, string, int64, error) {
	if p == nil || p.db == nil {
		return "", "", "", 0, fmt.Errorf("db is not initialized")
	}
	canonIndex := NormalizeIndexName(indexName)
	targetDate := strings.TrimSpace(asOfDate)
	if targetDate == "" {
		if err := p.db.QueryRowContext(ctx, `
			SELECT COALESCE(CAST(MAX(as_of_date) AS VARCHAR), '')
			FROM pit_runs
			WHERE index_name = ? AND method = ?;
		`, canonIndex, method).Scan(&targetDate); err != nil {
			return "", "", "", 0, fmt.Errorf("resolve latest as_of_date: %w", err)
		}
	}
	if targetDate == "" {
		return "", "", "", 0, fmt.Errorf("no pit_runs found for index=%s method=%s", canonIndex, method)
	}

	engineCommit := getGitCommitHash()
	if engineCommit == "" || engineCommit == "unknown" {
		engineCommit = "UNKNOWN"
	}
	dirtyTree := strings.Contains(engineCommit, "+dirty") || isGitWorkingTreeDirty()
	if dirtyTree && engineCommit != "UNKNOWN" && !strings.Contains(engineCommit, "+dirty") {
		engineCommit += "+dirty"
	}
	captureMode := "LIVE"
	if dirtyTree {
		captureMode = "DIRTY"
	}

	res, err := p.db.ExecContext(ctx, `
		UPDATE pit_runs
		SET engine_commit = ?, capture_mode = ?
		WHERE CAST(as_of_date AS VARCHAR) = ? AND index_name = ? AND method = ?;
	`, engineCommit, captureMode, targetDate, canonIndex, method)
	if err != nil {
		return targetDate, engineCommit, captureMode, 0, fmt.Errorf("update pit_runs provenance: %w", err)
	}
	n, _ := res.RowsAffected()
	return targetDate, engineCommit, captureMode, n, nil
}

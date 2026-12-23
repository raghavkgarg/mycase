package cmd

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"text/tabwriter"

	"github.com/raghavkgarg/mycase/pkg/broker"
	"github.com/raghavkgarg/mycase/pkg/cache"
	"github.com/raghavkgarg/mycase/pkg/config"
	"github.com/raghavkgarg/mycase/pkg/edgar"
	"github.com/raghavkgarg/mycase/pkg/eod"
	"github.com/raghavkgarg/mycase/pkg/kitecli"
	"github.com/raghavkgarg/mycase/pkg/render"
	"github.com/raghavkgarg/mycase/pkg/themedb"
	"github.com/urfave/cli/v3"
)

var DBCommand = &cli.Command{
	Name:    "db",
	Aliases: []string{"database"},
	Usage:   "Manage consolidated DuckDB database (data/mycase.db) and daily EOD update runs",
	Commands: []*cli.Command{
		dbUpdateCmd,
		dbStatusCmd,
		dbAuditPricesCmd,
		dbChecksCmd,
		dbMigrateCmd,
		dbMigrateEdgarFactsCmd,
	},
}

var dbUpdateCmd = &cli.Command{
	Name:    "update",
	Aliases: []string{"eod", "daily", "sync-all"},
	Usage:   "Execute unified post-market (4:00 PM) EOD update across market data, PIT research, and themes",
	Flags: []cli.Flag{
		&cli.BoolFlag{
			Name:    "all",
			Aliases: []string{"a"},
			Value:   true,
			Usage:   "Update all configured indices and portfolio themes",
		},
		&cli.StringFlag{
			Name:    "index",
			Aliases: []string{"i"},
			Value:   "niftytotalmarket",
			Usage:   "Primary index universe for daily PIT screening",
		},
		&cli.StringFlag{
			Name:    "method",
			Aliases: []string{"m"},
			Value:   "earlymb",
			Usage:   "Strategy scoring method (earlymb, multibagger)",
		},
		&cli.IntFlag{
			Name:  "top",
			Value: 10,
			Usage: "Top N candidate stocks to stage",
		},
		&cli.BoolFlag{
			Name:  "dry-run",
			Usage: "Preview the update sequence without executing database writes",
		},
		&cli.StringFlag{
			Name:  "db",
			Usage: "Path to mycase.db (defaults to data/mycase.db)",
		},
		&cli.BoolFlag{
			Name:    "force",
			Aliases: []string{"f"},
			Usage:   "Force re-running PIT calculation even if file for effective EOD date already exists",
		},
	},
	Action: runDBUpdate,
}

func runDBUpdate(ctx context.Context, c *cli.Command) error {
	return RunDBUpdateDirect(
		ctx,
		c.Bool("all"),
		c.String("index"),
		c.String("method"),
		int(c.Int("top")),
		c.Bool("dry-run"),
		c.String("db"),
		c.Bool("force"),
	)
}

// RunDBUpdateDirect executes the unified EOD database update programmatically.
// It is a thin CLI wrapper over pkg/eod: it builds the EOD config (injecting the
// data router and the active market's holiday-aware clock), renders the dry-run
// preview as user-facing output, and delegates the real work to eod.Run.
func RunDBUpdateDirect(ctx context.Context, all bool, indexName, method string, topN int, dryRun bool, dbPath string, force ...bool) error {
	_ = all // accepted for CLI compatibility; the EOD run screens the given index.
	isForce := len(force) > 0 && force[0]

	cfg := eod.Config{
		Fetcher:   newDataRouter(),
		Clock:     broker.TradingClock(),
		IndexName: indexName,
		Method:    method,
		DBPath:    dbPath,
		TopN:      topN,
		Force:     isForce,
	}

	if dryRun {
		render.Banner(os.Stdout, "MYCASE UNIFIED EOD DATABASE UPDATE — DRY RUN")
		fmt.Println("🔍 DRY RUN MODE ACTIVE — No database changes will be committed.")
		for _, step := range cfg.DryRunPlan() {
			fmt.Println(step)
		}
		fmt.Println("\nDry run completed successfully.")
		return nil
	}

	_, err := eod.Run(ctx, cfg)
	return err
}

var dbStatusCmd = &cli.Command{
	Name:    "status",
	Aliases: []string{"info", "stats"},
	Usage:   "Display table inventory and total row counts in data/mycase.db",
	Flags: []cli.Flag{
		&cli.StringFlag{
			Name:  "db",
			Usage: "Path to mycase.db",
		},
	},
	Action: func(ctx context.Context, c *cli.Command) error {
		dbPath := c.String("db")
		db, err := themedb.Open(dbPath)
		if err != nil {
			return fmt.Errorf("opening mycase.db: %w", err)
		}
		defer db.Close()

		stats, err := db.GetDatabaseStats(ctx)
		if err != nil {
			return fmt.Errorf("fetching database stats: %w", err)
		}

		fmt.Println("\n📊 CONSOLIDATED DATABASE STATUS (data/mycase.db):")
		tw := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "Table Name\tLayer / Domain\tRow Count\tStatus")
		fmt.Fprintln(tw, "----------\t--------------\t---------\t------")

		var totalRows int64
		for _, s := range stats {
			layer := "Other"
			switch s.TableName {
			case "prices", "fundamentals", "cache_meta":
				layer = "1. Market Data Cache"
			case "pit_runs", "pit_candidate_scores":
				layer = "2. PIT Quant Research"
			case "pipeline_runs", "index_picks", "proposals", "selections":
				layer = "3. Pipeline Staging"
			case "theme_rebalances", "theme_history":
				layer = "4. Theme Lifecycle"
			}
			fmt.Fprintf(tw, "%s\t%s\t%d\t%s\n", s.TableName, layer, s.Rows, s.Status)
			totalRows += s.Rows
		}
		tw.Flush()
		fmt.Printf("\nTotal Tables: %d | Total Records: %d\n\n", len(stats), totalRows)
		return nil
	},
}

var dbAuditPricesCmd = &cli.Command{
	Name:    "audit-prices",
	Aliases: []string{"sanitize-prices"},
	Usage:   "Audit cached prices for abnormal |1D return| spikes (>40% by default), sanitize phantom bars, or record verified exceptions",
	Flags: []cli.Flag{
		&cli.StringFlag{Name: "db", Usage: "Path to mycase.db (defaults to data/mycase.db)"},
		&cli.FloatFlag{Name: "threshold", Value: 0.40, Usage: "Absolute 1D return threshold (e.g. 0.40 for 40%)"},
		&cli.StringFlag{Name: "since", Value: "", Usage: "Only report spikes on or after YYYY-MM-DD"},
		&cli.BoolFlag{Name: "fix", Usage: "Delete non-index zero-volume phantom holiday spike bars"},
		&cli.StringFlag{Name: "rescale-ticker", Usage: "Rescale pre-split bars for a specific ticker (requires --before and --factor)"},
		&cli.StringFlag{Name: "before", Usage: "Rescale bars strictly before YYYY-MM-DD"},
		&cli.FloatFlag{Name: "factor", Usage: "Split divisor (>1.0, e.g. 5.0 for 5:1 split)"},
		&cli.StringFlag{Name: "ignore-ticker", Usage: "Record a verified price-spike exception ticker in price_spike_exceptions (requires --ignore-date)"},
		&cli.StringFlag{Name: "ignore-date", Usage: "Date (YYYY-MM-DD) for the verified price-spike exception"},
		&cli.StringFlag{Name: "ignore-kind", Value: "DEMERGER", Usage: "Exception category (e.g. DEMERGER, MERGER, LISTING)"},
		&cli.StringFlag{Name: "ignore-note", Usage: "Note explaining the verified price-spike exception"},
		&cli.BoolFlag{Name: "list-exceptions", Usage: "List all verified exceptions stored in price_spike_exceptions"},
		&cli.BoolFlag{Name: "verify-kite", Usage: "Cross-check flagged NSE/BSE spikes against Zerodha kite-cli candles (read-only by default)"},
		&cli.BoolFlag{Name: "apply-kite", Usage: "With --verify-kite: delete confirmed holiday phantoms & record confirmed real-move exceptions (prints rescale commands for review)"},
	},
	Action: runDBAuditPrices,
}

func runDBAuditPrices(ctx context.Context, c *cli.Command) error {
	dbPath := c.String("db")
	if dbPath == "" {
		dbPath = config.DataPath("mycase.db")
	}
	dc, err := cache.Open(dbPath)
	if err != nil {
		return fmt.Errorf("opening cache db: %w", err)
	}
	defer dc.Close()

	threshold := c.Float("threshold")
	since := c.String("since")

	if rt := c.String("rescale-ticker"); rt != "" {
		updated, rErr := dc.RescalePreSplitPrices(ctx, rt, c.String("before"), c.Float("factor"))
		if rErr != nil {
			return rErr
		}
		fmt.Printf("✓ Rescaled %d pre-split bar(s) for %s (< %s, factor=%.2f).\n", updated, rt, c.String("before"), c.Float("factor"))
	}

	if it := c.String("ignore-ticker"); it != "" {
		id := c.String("ignore-date")
		ik := c.String("ignore-kind")
		in := c.String("ignore-note")
		if eErr := dc.AddPriceSpikeException(ctx, it, id, ik, in); eErr != nil {
			return eErr
		}
		fmt.Printf("✓ Recorded verified %s exception for %s on %s.\n", ik, it, id)
	}

	if c.Bool("list-exceptions") {
		exList, lErr := dc.ListPriceSpikeExceptions(ctx)
		if lErr != nil {
			return lErr
		}
		if len(exList) == 0 {
			fmt.Println("No verified price-spike exceptions recorded in price_spike_exceptions.")
		} else {
			fmt.Printf("\nVerified Price-Spike Exceptions (%d):\n", len(exList))
			tw := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
			fmt.Fprintln(tw, "Ticker\tDate\tKind\tNote")
			fmt.Fprintln(tw, "------\t----\t----\t----")
			for _, ex := range exList {
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", ex.Ticker, ex.Date, ex.Kind, ex.Note)
			}
			tw.Flush()
		}
	}

	if c.Bool("fix") {
		deleted, sErr := dc.SanitizeZeroVolPriceSpikes(ctx, threshold)
		if sErr != nil {
			return sErr
		}
		fmt.Printf("✓ Sanitized %d phantom zero-volume spike bar(s) from prices.\n", deleted)
	}

	spikes, err := dc.AuditPriceSpikes(ctx, threshold, since)
	if err != nil {
		return err
	}
	if len(spikes) == 0 {
		fmt.Printf("✓ No cached price bars exceed |1D return| > %.0f%%.\n", threshold*100.0)
		return nil
	}

	fmt.Printf("\n⚠️  PRICE SPIKE AUDIT (|1D return| > %.0f%% — %d bar(s) flagged):\n", threshold*100.0, len(spikes))
	tw := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "Ticker\tDate\tPrevClose\tOpen\tClose\tReturn%\tVolume\tKind\tSource")
	fmt.Fprintln(tw, "------\t----\t---------\t----\t-----\t-------\t------\t----\t------")
	for _, s := range spikes {
		kind := "SPLIT/GAP"
		if s.IsZeroVolPhantom {
			kind = "PHANTOM-0VOL"
		}
		fmt.Fprintf(tw, "%s\t%s\t%.2f\t%.2f\t%.2f\t%+.2f%%\t%.0f\t%s\t%s\n",
			s.Ticker, s.Date, s.PrevClose, s.Open, s.Close, s.ReturnPct, s.Volume, kind, s.Source)
	}
	tw.Flush()

	if c.Bool("verify-kite") {
		verifySpikesWithKiteCLI(ctx, dc, spikes, threshold, c.Bool("apply-kite"))
	}
	return nil
}

// verifySpikesWithKiteCLI cross-checks flagged NSE/BSE spikes against official
// Zerodha daily candles via kite-cli. When apply is true, it safely deletes
// confirmed zero-volume holiday phantom rows and records REAL_MOVE exceptions,
// while printing exact --rescale-ticker commands for human review.
func verifySpikesWithKiteCLI(ctx context.Context, dc *cache.Cache, spikes []cache.PriceSpikeRow, threshold float64, apply bool) {
	cli := kitecli.NewClient()
	if !cli.Available() {
		fmt.Println("\n[verify-kite] kite binary not found in PATH — skipped.")
		return
	}

	var indian []cache.PriceSpikeRow
	for _, s := range spikes {
		if strings.HasPrefix(s.Ticker, "NSE:") || strings.HasPrefix(s.Ticker, "BSE:") {
			indian = append(indian, s)
		}
	}
	if len(indian) == 0 {
		fmt.Println("\n[verify-kite] No NSE/BSE spikes to verify.")
		return
	}

	fmt.Printf("\n🔍 KITE-CLI SPIKE VERIFICATION (%d NSE/BSE bar(s)):\n", len(indian))
	tokens := make(map[string]int64)
	phantomTickers := make(map[string]bool)
	var realMoves []kitecli.SpikeCheck
	var splitHints []string

	tw := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "Ticker\tDate\tVerdict\tKiteClose\tKiteRet%\tNote")
	fmt.Fprintln(tw, "------\t----\t-------\t---------\t--------\t----")

	for _, s := range indian {
		tok, ok := tokens[s.Ticker]
		if !ok {
			inst, err := cli.Resolve(ctx, s.Ticker)
			if err != nil {
				fmt.Fprintf(tw, "%s\t%s\tSKIP\t-\t-\tresolve failed: %v\n", s.Ticker, s.Date, err)
				tokens[s.Ticker] = -1
				continue
			}
			tok = inst.InstrumentToken
			tokens[s.Ticker] = tok
		}
		if tok <= 0 {
			continue
		}

		dt, err := time.Parse("2006-01-02", s.Date)
		if err != nil {
			continue
		}
		candles, err := cli.HistoricalDay(ctx, tok, dt.AddDate(0, 0, -6), dt.AddDate(0, 0, 6))
		if err != nil {
			fmt.Fprintf(tw, "%s\t%s\tSKIP\t-\t-\thistorical failed: %v\n", s.Ticker, s.Date, err)
			continue
		}
		chk := kitecli.ClassifySpike(s.Ticker, s.Date, s.PrevClose, s.Close, s.Volume, candles)
		kiteCloseStr := "-"
		kiteRetStr := "-"
		if chk.KiteClose > 0 {
			kiteCloseStr = fmt.Sprintf("%.2f", chk.KiteClose)
		}
		if chk.KitePrevClose > 0 {
			kiteRetStr = fmt.Sprintf("%+.2f%%", chk.KiteReturnPct)
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", chk.Ticker, chk.Date, chk.Verdict, kiteCloseStr, kiteRetStr, chk.Note)

		switch chk.Verdict {
		case kitecli.VerdictHolidayPhantom:
			phantomTickers[chk.Ticker] = true
		case kitecli.VerdictRealMove:
			realMoves = append(realMoves, chk)
		case kitecli.VerdictSplitArtifact:
			splitHints = append(splitHints, fmt.Sprintf(
				"mycase db audit-prices --rescale-ticker %s --before %s --factor %.0f",
				chk.Ticker, chk.Date, chk.SplitFactor))
		}
	}
	tw.Flush()

	if !apply {
		fmt.Println("\n[verify-kite] Read-only check complete. Re-run with --verify-kite --apply-kite to delete confirmed holiday phantoms and record REAL_MOVE exceptions.")
	} else {
		if len(phantomTickers) > 0 {
			var tList []string
			for t := range phantomTickers {
				tList = append(tList, t)
			}
			if deleted, err := dc.SanitizeZeroVolPriceSpikes(ctx, threshold, tList...); err != nil {
				fmt.Printf("⚠ Failed sanitizing phantom bars: %v\n", err)
			} else {
				fmt.Printf("✓ Deleted %d confirmed holiday phantom bar(s) across %v.\n", deleted, tList)
			}
		}
		for _, rm := range realMoves {
			if err := dc.AddPriceSpikeException(ctx, rm.Ticker, rm.Date, "REAL_MOVE", rm.Note); err != nil {
				fmt.Printf("⚠ Failed recording exception for %s %s: %v\n", rm.Ticker, rm.Date, err)
			} else {
				fmt.Printf("✓ Recorded REAL_MOVE exception for %s on %s.\n", rm.Ticker, rm.Date)
			}
		}
	}

	if len(splitHints) > 0 {
		fmt.Println("\nSuggested pre-split rescale commands (review before running — apply earliest date per ticker):")
		for _, h := range splitHints {
			fmt.Println("  " + h)
		}
	}
}

var dbMigrateCmd = &cli.Command{
	Name:    "migrate",
	Aliases: []string{"consolidate"},
	Usage:   "Migrate all tables from cache.db and pit_history.db into mycase.db",
	Flags: []cli.Flag{
		&cli.StringFlag{Name: "cache-db", Value: "", Usage: "Path to source cache.db (default: <data>/cache.db)"},
		&cli.StringFlag{Name: "pit-db", Value: "", Usage: "Path to source pit_history.db (default: <data>/pit_history.db)"},
		&cli.StringFlag{Name: "target-db", Value: "", Usage: "Path to target mycase.db (default: <data>/mycase.db)"},
	},
	Action: func(ctx context.Context, c *cli.Command) error {
		targetPath := c.String("target-db")
		if targetPath == "" {
			targetPath = config.DataPath("mycase.db")
		}
		cachePath := c.String("cache-db")
		if cachePath == "" {
			cachePath = config.DataPath("cache.db")
		}
		pitPath := c.String("pit-db")
		if pitPath == "" {
			pitPath = config.DataPath("pit_history.db")
		}

		fmt.Printf("🚀 Consolidating tables into %s...\n", targetPath)
		db, err := themedb.Open(targetPath)
		if err != nil {
			return fmt.Errorf("opening target db: %w", err)
		}
		defer db.Close()

		results, err := db.MigrateAllToMycaseDB(ctx, cachePath, pitPath)
		if err != nil {
			return fmt.Errorf("migration failed: %w", err)
		}

		fmt.Println("\n✅ MIGRATION SUMMARY:")
		tw := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "Table Name\tSource\tRow Count\tStatus")
		fmt.Fprintln(tw, "----------\t------\t---------\t------")
		for _, r := range results {
			fmt.Fprintf(tw, "%s\t%s\t%d\t%s\n", r.TableName, r.Source, r.Rows, r.Status)
		}
		tw.Flush()
		fmt.Println("\nDatabase consolidation completed successfully!")
		return nil
	},
}

var dbMigrateEdgarFactsCmd = &cli.Command{
	Name:  "migrate-edgar-facts",
	Usage: "Convert the legacy edgar_facts raw-blob cache to the compact extracted-facts schema (re-derives locally, no EDGAR re-fetch) and reclaim disk space",
	Flags: []cli.Flag{
		&cli.StringFlag{Name: "db", Value: "", Usage: "Path to mycase.db (default: <data>/mycase.db)"},
		&cli.BoolFlag{Name: "no-reclaim", Usage: "Skip the file-rewrite that reclaims dead space (migrate rows only)"},
	},
	Action: func(ctx context.Context, c *cli.Command) error {
		dbPath := c.String("db")
		if dbPath == "" {
			dbPath = config.DataPath("mycase.db")
		}

		before, _ := fileSize(dbPath)
		fmt.Printf("Migrating edgar_facts in %s (%.0f MB)...\n", dbPath, float64(before)/(1024*1024))

		// Row-level migration: re-derive compact facts from the stored blobs.
		dc, err := cache.Open(dbPath)
		if err != nil {
			return fmt.Errorf("open db: %w", err)
		}
		ecl, err := edgar.NewClient("mycase-migrate/1.0 migrate@localhost", dc)
		if err != nil {
			dc.Close()
			return fmt.Errorf("edgar client: %w", err)
		}
		res, err := ecl.MigrateFactsBlobs(ctx)
		if err != nil {
			dc.Close()
			return fmt.Errorf("migrate rows: %w", err)
		}
		dc.Close()

		if res.AlreadyCompact {
			fmt.Println("edgar_facts is already the compact schema — nothing to migrate.")
		} else {
			fmt.Printf("Re-derived %d/%d rows (%d skipped: unparseable blob).\n", res.Migrated, res.Scanned, res.Skipped)
		}

		if c.Bool("no-reclaim") {
			fmt.Println("Skipping space reclaim (--no-reclaim).")
			return nil
		}

		// Reclaim dead pages by copying the whole DB to a fresh file, then
		// atomically swapping it in (original kept as .bak).
		reclaimed, err := reclaimDBFile(ctx, dbPath)
		if err != nil {
			return fmt.Errorf("reclaim space: %w", err)
		}
		after, _ := fileSize(dbPath)
		fmt.Printf("Reclaimed: %.0f MB → %.0f MB (backup at %s).\n",
			float64(before)/(1024*1024), float64(after)/(1024*1024), reclaimed)
		return nil
	},
}

// fileSize returns the size in bytes of a file.
func fileSize(path string) (int64, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return 0, err
	}
	return fi.Size(), nil
}

// reclaimDBFile rewrites a DuckDB database into a fresh file (dropping dead
// pages left by row rewrites), then swaps it in place. The original is preserved
// as "<path>.bak". Returns the backup path.
func reclaimDBFile(ctx context.Context, dbPath string) (string, error) {
	freshPath := dbPath + ".compact"
	_ = os.Remove(freshPath)

	src, err := cache.Open(dbPath)
	if err != nil {
		return "", fmt.Errorf("open source: %w", err)
	}
	// DuckDB aliases the current database by its file-stem; COPY FROM DATABASE
	// needs that alias. Resolve it as the single non-system attached database
	// (the path column is normalized — e.g. /tmp → /private/tmp on macOS — so we
	// don't match on the path string).
	var srcAlias string
	if err := src.Conn().QueryRowContext(ctx,
		`SELECT database_name FROM duckdb_databases() WHERE database_name NOT IN ('system','temp') LIMIT 1`,
	).Scan(&srcAlias); err != nil {
		src.Close()
		return "", fmt.Errorf("resolve source alias: %w", err)
	}
	if _, err := src.Conn().ExecContext(ctx, fmt.Sprintf(`ATTACH '%s' AS compact_target`, freshPath)); err != nil {
		src.Close()
		return "", fmt.Errorf("attach fresh db: %w", err)
	}
	if _, err := src.Conn().ExecContext(ctx, fmt.Sprintf(`COPY FROM DATABASE "%s" TO compact_target`, srcAlias)); err != nil {
		src.Close()
		return "", fmt.Errorf("copy database: %w", err)
	}
	if _, err := src.Conn().ExecContext(ctx, `DETACH compact_target`); err != nil {
		src.Close()
		return "", fmt.Errorf("detach: %w", err)
	}
	src.Close()

	backupPath := dbPath + ".bak"
	_ = os.Remove(backupPath)
	if err := os.Rename(dbPath, backupPath); err != nil {
		return "", fmt.Errorf("backup original: %w", err)
	}
	if err := os.Rename(freshPath, dbPath); err != nil {
		// Best-effort restore.
		_ = os.Rename(backupPath, dbPath)
		return "", fmt.Errorf("swap fresh db in: %w", err)
	}
	return backupPath, nil
}

var dbChecksCmd = &cli.Command{
	Name:    "checks",
	Aliases: []string{"manual-checks", "interventions"},
	Usage:   "List, add, resolve, or reopen persistent manual checks surfaced in pit analysis",
	Flags: []cli.Flag{
		&cli.StringFlag{
			Name:  "db",
			Usage: "Path to mycase.db (defaults to data/mycase.db)",
		},
		&cli.StringFlag{
			Name:  "add",
			Usage: "Add an open manual check summary requiring operator review until resolved",
		},
		&cli.StringFlag{
			Name:  "id",
			Usage: "Custom ID/slug when using --add (auto-generated if omitted)",
		},
		&cli.StringFlag{
			Name:  "scope",
			Value: "ALL",
			Usage: "Scope filter for pit analysis: ALL, NSE, US, or index name",
		},
		&cli.StringFlag{
			Name:  "severity",
			Value: "WARN",
			Usage: "Severity for --add: INFO, WARN, or CRITICAL",
		},
		&cli.StringFlag{
			Name:  "hint",
			Usage: "Optional action hint or command for --add",
		},
		&cli.StringFlag{
			Name:  "resolve",
			Usage: "Mark a manual check ID as RESOLVED so it no longer warns in analysis",
		},
		&cli.StringFlag{
			Name:  "note",
			Usage: "Resolution note stored when using --resolve",
		},
		&cli.StringFlag{
			Name:  "reopen",
			Usage: "Reopen a resolved manual check ID",
		},
		&cli.BoolFlag{
			Name:  "all",
			Usage: "Include RESOLVED manual checks when listing",
		},
	},
	Action: func(ctx context.Context, c *cli.Command) error {
		dbPath := c.String("db")
		if dbPath == "" {
			dbPath = "data/mycase.db"
		}
		dc, err := cache.Open(dbPath)
		if err != nil {
			return fmt.Errorf("open cache db: %w", err)
		}
		defer dc.Close()

		if addSummary := c.String("add"); addSummary != "" {
			created, err := dc.AddManualIntervention(ctx, cache.ManualIntervention{
				ID:         c.String("id"),
				Scope:      c.String("scope"),
				Severity:   c.String("severity"),
				Summary:    addSummary,
				ActionHint: c.String("hint"),
			})
			if err != nil {
				return err
			}
			fmt.Printf("Added manual check [%s] (scope=%s, severity=%s): %s\n", created.ID, created.Scope, created.Severity, created.Summary)
			return nil
		}

		if resolveID := c.String("resolve"); resolveID != "" {
			affected, err := dc.ResolveManualIntervention(ctx, resolveID, c.String("note"))
			if err != nil {
				return err
			}
			if affected == 0 {
				return fmt.Errorf("manual check %q not found", resolveID)
			}
			fmt.Printf("Resolved manual check [%s]. It will no longer appear in System Health.\n", resolveID)
			return nil
		}

		if reopenID := c.String("reopen"); reopenID != "" {
			affected, err := dc.ReopenManualIntervention(ctx, reopenID)
			if err != nil {
				return err
			}
			if affected == 0 {
				return fmt.Errorf("manual check %q not found", reopenID)
			}
			fmt.Printf("Reopened manual check [%s].\n", reopenID)
			return nil
		}

		items, err := dc.ListManualInterventions(ctx, c.Bool("all"))
		if err != nil {
			return err
		}
		if len(items) == 0 {
			fmt.Println("No manual checks found.")
			return nil
		}

		w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(w, "ID\tSTATUS\tSEVERITY\tSCOPE\tSUMMARY\tHINT / RESOLUTION")
		fmt.Fprintln(w, "──\t──────\t────────\t─────\t───────\t─────────────────")
		for _, it := range items {
			detail := it.ActionHint
			if it.Status == "RESOLVED" && it.Resolution != "" {
				detail = "Resolved: " + it.Resolution
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", it.ID, it.Status, it.Severity, it.Scope, it.Summary, detail)
		}
		return w.Flush()
	},
}

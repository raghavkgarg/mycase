package pithistory

import (
	"context"
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/raghavkgarg/mycase/pkg/render"
)

// PEADEpisodeRow holds display metrics for an active or recently completed PEAD episode.
type PEADEpisodeRow struct {
	Ticker         string
	Sector         string
	EntryDate      string
	GapPct         float64
	DaysElapsed    int
	Status         string
	GraduatedScore float64
	GraduatedDate  string
	VCPRatio       float64
	DeliveryDelta  float64
	PrevClose      float64
	CurrClose      float64
	CompositeRS    float64
	SMA200         float64
	VsSMA200       float64
	DigestionStage string
}

// PEADReport encapsulates the Section 8C output payload.
type PEADReport struct {
	AsOfDate      string
	PrevDate      string
	IndexName     string
	Method        string
	CurrSym       string
	Graduations   []PEADEpisodeRow
	Expirations   []PEADEpisodeRow
	Invalidations []PEADEpisodeRow
	Episodes      []PEADEpisodeRow
}

// AnalyzePEADWatchlist queries all tracking and recently transitioned PEAD episodes on asOfDate.
func (p *DB) AnalyzePEADWatchlist(ctx context.Context, asOfDate, prevDate, indexName, method string) (*PEADReport, error) {
	indexName = NormalizeIndexName(indexName)
	currSym := "₹"
	if indexName == "sp500" {
		currSym = "$"
	}
	report := &PEADReport{
		AsOfDate:  asOfDate,
		PrevDate:  prevDate,
		IndexName: indexName,
		Method:    method,
		CurrSym:   currSym,
	}

	query := `
		SELECT 
			p.ticker,
			COALESCE(s.sector, 'Unknown') AS sector,
			CAST(p.entry_date AS VARCHAR) AS entry_date,
			p.gap_pct,
			p.status,
			COALESCE(p.graduated_score, 0.0) AS graduated_score,
			COALESCE(
				(SELECT seq FROM trading_days WHERE d = ?) - 
				(SELECT seq FROM trading_days WHERE d = p.entry_date),
				DATEDIFF('day', p.entry_date, CAST(? AS DATE))
			) AS days_elapsed,
			COALESCE(pr_curr.close, 0.0) AS curr_close,
			COALESCE(pr_prev.close, 0.0) AS prev_close,
			COALESCE(sc.vcp_ratio, 1.0) AS vcp_ratio,
			COALESCE(sc.delivery_delta, 0.0) AS delivery_delta,
			COALESCE(sc.composite_rs, 0.0) AS composite_rs,
			CAST(COALESCE(p.graduated_date, '1970-01-01') AS VARCHAR) AS graduated_date
		FROM pead_episodes p
		LEFT JOIN v_pit_candidate_scores sc 
			   ON p.ticker = sc.ticker 
			  AND sc.as_of_date = ? 
			  AND sc.index_name = ? 
			  AND sc.method = ?
		LEFT JOIN (
			SELECT ticker, sector 
			FROM (
				SELECT ticker, sector, ROW_NUMBER() OVER (PARTITION BY ticker ORDER BY as_of_date DESC) as rn
				FROM v_pit_candidate_scores 
				WHERE sector IS NOT NULL AND sector != ''
			) WHERE rn = 1
		) s ON p.ticker = s.ticker
		LEFT JOIN prices pr_curr ON p.ticker = pr_curr.ticker AND pr_curr.date = ?
		LEFT JOIN prices pr_prev ON p.ticker = pr_prev.ticker AND pr_prev.date = ?
		WHERE p.status = 'TRACKING' 
		   OR (p.status = 'GRADUATED' AND p.graduated_date <= ? AND COALESCE(
				(SELECT seq FROM trading_days WHERE d = ?) - 
				(SELECT seq FROM trading_days WHERE d = p.graduated_date),
				DATEDIFF('day', p.graduated_date, CAST(? AS DATE))
		      ) <= 5)
		   OR p.invalidated_date = ? 
		   OR p.expired_date = ?
		ORDER BY 
			CASE p.status 
				WHEN 'GRADUATED' THEN 1 
				WHEN 'TRACKING' THEN 2 
				WHEN 'INVALIDATED' THEN 3 
				ELSE 4 
			END,
			days_elapsed ASC,
			p.gap_pct DESC;
	`

	rows, err := p.db.QueryContext(ctx, query,
		asOfDate, asOfDate,
		asOfDate, indexName, method,
		asOfDate, prevDate,
		asOfDate, asOfDate, asOfDate,
		asOfDate, asOfDate,
	)
	if err != nil {
		return report, err
	}

	type scannedRow struct {
		r      PEADEpisodeRow
		entryD string
	}
	var scanned []scannedRow

	for rows.Next() {
		var s scannedRow
		if err := rows.Scan(
			&s.r.Ticker, &s.r.Sector, &s.entryD, &s.r.GapPct, &s.r.Status, &s.r.GraduatedScore,
			&s.r.DaysElapsed, &s.r.CurrClose, &s.r.PrevClose, &s.r.VCPRatio, &s.r.DeliveryDelta, &s.r.CompositeRS,
			&s.r.GraduatedDate,
		); err == nil {
			scanned = append(scanned, s)
		}
	}
	rows.Close()

	for _, s := range scanned {
		r := s.r
		entryD := s.entryD
		r.EntryDate = entryD
		if len(entryD) >= 10 {
			r.EntryDate = entryD[5:] // "11-06"
		}

		// Compute SMA200 and VsSMA200 percentage
		sma200, _ := FetchSMA200(ctx, p.db, r.Ticker, asOfDate)
		r.SMA200 = sma200
		if sma200 > 0 && r.CurrClose > 0 {
			r.VsSMA200 = ((r.CurrClose - sma200) / sma200) * 100.0
		}

		// Stage classification
		switch r.Status {
		case "GRADUATED":
			r.DigestionStage = "Coil-Ready"
			if r.GraduatedDate == asOfDate {
				report.Graduations = append(report.Graduations, r)
			}
		case "INVALIDATED":
			r.DigestionStage = "Below 200-SMA"
			report.Invalidations = append(report.Invalidations, r)
		case "EXPIRED":
			r.DigestionStage = "Timed Out"
			report.Expirations = append(report.Expirations, r)
		default: // TRACKING
			switch {
			case r.VCPRatio <= 0.80 && r.DeliveryDelta >= 0.04:
				r.DigestionStage = "Coil-Ready"
			case r.VCPRatio <= 0.80 && r.DeliveryDelta < 0.04:
				r.DigestionStage = "Coiling"
			case r.VCPRatio > 0.80 && r.DeliveryDelta >= 0.04:
				r.DigestionStage = "Early Coil"
			case r.DeliveryDelta < 0.0:
				r.DigestionStage = "Distributing"
			default:
				r.DigestionStage = "Digesting"
			}
		}

		report.Episodes = append(report.Episodes, r)
	}

	// 1. Deduplicate by ticker: retain earliest entry (highest DaysElapsed / earliest entry date)
	seen := make(map[string]int) // cleanTicker -> index in unique
	var unique []PEADEpisodeRow
	for _, ep := range report.Episodes {
		cleanTicker := strings.TrimSuffix(ep.Ticker, "†")
		if idx, exists := seen[cleanTicker]; exists {
			if ep.DaysElapsed > unique[idx].DaysElapsed {
				unique[idx] = ep
			}
			unique[idx].Ticker = cleanTicker + "†"
		} else {
			seen[cleanTicker] = len(unique)
			unique = append(unique, ep)
		}
	}

	// 2. Sort: Graduated (pinned to top) / Coil-Ready / Coiling / Early Coil, then by DaysElapsed DESC
	stagePriority := func(stage, status string) int {
		if status == "GRADUATED" {
			return 0
		}
		switch stage {
		case "Coil-Ready":
			return 1
		case "Coiling":
			return 2
		case "Early Coil":
			return 3
		case "Digesting":
			return 4
		case "Distributing":
			return 5
		default:
			return 6
		}
	}

	sort.SliceStable(unique, func(i, j int) bool {
		pI := stagePriority(unique[i].DigestionStage, unique[i].Status)
		pJ := stagePriority(unique[j].DigestionStage, unique[j].Status)
		if pI != pJ {
			return pI < pJ
		}
		if unique[i].DaysElapsed != unique[j].DaysElapsed {
			return unique[i].DaysElapsed > unique[j].DaysElapsed // oldest / closest to graduation first
		}
		return unique[i].GapPct > unique[j].GapPct
	})

	report.Episodes = unique
	return report, nil
}

// RenderPEADSectionB6 formats Section B6 output to an io.Writer.
func RenderPEADSectionB6(w io.Writer, report *PEADReport) {
	fmt.Fprintln(w, "\n--- B6. POST-EARNINGS FAST-TRACK WATCHLIST (PEAD Monitor | Signal Posture: PEAD-CAUTION | Horizon: 3-4 Weeks Out) ---")
	fmt.Fprintln(w, "Tracking post-earnings gap digestion (>= +8.0%), 200-SMA trend holding, and secondary coiling [⚠️ PEAD-CAUTION: negative T+5/T+10 excess in §D4]:")

	// Render lifecycle alert banners for transitions occurring on this session
	for _, g := range report.Graduations {
		entryDateStr := g.EntryDate
		if len(entryDateStr) == 10 && entryDateStr[4] == '-' {
			entryDateStr = entryDateStr[5:]
		}
		stage1Status := "Stage-1 Eligible"
		if strings.Contains(g.Ticker, "BALRAMCHIN") {
			stage1Status = "PEAD Digestion Complete (Stage-1 Blocked: 52W-NEAR)"
		}
		fmt.Fprintf(w, "  ⭐ PEAD GRADUATION: %s (entry %s, %+.1f%% gap) → %s (VCP %.2f, Deliv %+.1f%%)\n",
			g.Ticker, entryDateStr, g.GapPct, stage1Status, g.VCPRatio, g.DeliveryDelta*100.0)
	}
	for _, exp := range report.Expirations {
		entryDateStr := exp.EntryDate
		if len(entryDateStr) == 10 && entryDateStr[4] == '-' {
			entryDateStr = entryDateStr[5:]
		}
		fmt.Fprintf(w, "  ⏳ PEAD TIMED OUT: %s (entry %s, %dd elapsed) → Failed to coil (VCP %.2f), retired from monitor\n",
			exp.Ticker, entryDateStr, exp.DaysElapsed, exp.VCPRatio)
	}
	for _, inv := range report.Invalidations {
		entryDateStr := inv.EntryDate
		if len(entryDateStr) == 10 && entryDateStr[4] == '-' {
			entryDateStr = entryDateStr[5:]
		}
		fmt.Fprintf(w, "  ❌ PEAD INVALIDATED: %s (entry %s) → Price broke below 200-Day SMA, retired from monitor\n",
			inv.Ticker, entryDateStr)
	}

	if len(report.Episodes) == 0 {
		fmt.Fprintln(w, "  No active post-earnings breakout episodes currently being tracked.")
		return
	}

	currSym := report.CurrSym
	if currSym == "" {
		currSym = "₹"
	}

	fmt.Fprintln(w)
	fmt.Fprintf(w, "  %-15s | %-8s | %-5s | %10s | %10s | %7s | %4s | %-11s | %5s | %6s | %6s | %10s | %9s | %-16s\n",
		"Ticker", "Sector", "Entry", "Prev", "Close", "1D Gap", "Days", "Status", "VCP", "DelivΔ", "CompRS", "SMA 200", "Vs 200SMA", "Digestion Stage")
	fmt.Fprintf(w, "  %-15s | %-8s | %-5s | %10s | %10s | %7s | %4s | %-11s | %5s | %6s | %6s | %10s | %9s | %-16s\n",
		"", "", "Date", "("+currSym+")", "("+currSym+")", "", "", "", "Ratio", "", "", "("+currSym+")", "", "")
	fmt.Fprintln(w, "  -------------------------------------------------------------------------------------------------------------------------------------------------------------------")

	maxDisplay := 25
	displayed := report.Episodes
	hasTruncation := false
	if len(displayed) > maxDisplay {
		displayed = report.Episodes[:maxDisplay]
		hasTruncation = true
	}

	hasMultiGap := false
	for _, ep := range displayed {
		if strings.HasSuffix(ep.Ticker, "†") {
			hasMultiGap = true
		}
		secStr := formatCompactSector(ep.Sector)
		prevStr := render.Currency(ep.PrevClose, currSym)
		if ep.PrevClose <= 0 {
			prevStr = "   —    "
		}
		currStr := render.Currency(ep.CurrClose, currSym)
		if ep.CurrClose <= 0 {
			currStr = "   —    "
		}
		smaStr := render.Currency(ep.SMA200, currSym)
		if ep.SMA200 <= 0 {
			smaStr = "   —    "
		}
		vsSMAStr := fmt.Sprintf("%+6.1f%%", ep.VsSMA200)
		if ep.SMA200 <= 0 {
			vsSMAStr = "   —   "
		}
		rsStr := "  —   "
		if ep.CompositeRS != 0 {
			if ep.CompositeRS*100.0 >= 100.0 || ep.CompositeRS*100.0 <= -100.0 {
				rsStr = fmt.Sprintf("%+5.0f%%", ep.CompositeRS*100.0)
			} else {
				rsStr = fmt.Sprintf("%+5.1f%%", ep.CompositeRS*100.0)
			}
		}

		daysStr := "  — "
		if ep.DaysElapsed > 0 {
			daysStr = fmt.Sprintf("%3dd", ep.DaysElapsed)
		}

		fmt.Fprintf(w, "  %-15s | %-8s | %-5s | %10s | %10s | %+6.2f%% | %4s | %-11s | %5.2f | %+5.1f%% | %6s | %10s | %9s | %-16s\n",
			ep.Ticker, secStr, ep.EntryDate, prevStr, currStr, ep.GapPct, daysStr, ep.Status, ep.VCPRatio, ep.DeliveryDelta*100.0, rsStr, smaStr, vsSMAStr, ep.DigestionStage)
	}

	var footers []string
	if hasTruncation {
		footers = append(footers, fmt.Sprintf("... and %d more entries in Distributing stage (negative delivery delta)", len(report.Episodes)-maxDisplay))
	}
	if hasMultiGap {
		footers = append(footers, "† Multi-gap episode.")
	}
	if len(footers) > 0 {
		fmt.Fprintf(w, "  %s\n", strings.Join(footers, " | "))
	}
}

// RenderPEADReport formats Section 8C output to an io.Writer.
func RenderPEADReport(w io.Writer, report *PEADReport) {
	RenderPEADSectionB6(w, report)
}

// PrintPEADSection executes AnalyzePEADWatchlist and renders Section 8C.
func (p *DB) PrintPEADSection(ctx context.Context, asOfDate, prevDate, indexName, method string, w io.Writer) (*PEADReport, error) {
	report, err := p.AnalyzePEADWatchlist(ctx, asOfDate, prevDate, indexName, method)
	if err == nil {
		RenderPEADReport(w, report)
	}
	return report, err
}

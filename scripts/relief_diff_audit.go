//go:build ignore

// scripts/relief_diff_audit.go
// Standalone audit script evaluating Financial Services and Real Estate Stage-1 relief membership
// specifically for the Early Multibagger ('earlymb') strategy across the 57 historical trading dates in data/mycase.db.
//
// Addresses all methodology points:
//   1. Evaluates specifically method = 'earlymb' (eliminating strategy mixing).
//   2. Reports like-for-like population:
//      - Population A: Exact 518 legacy Stage-1 passes, calculating the distinct union of failures.
//      - Population B: All 3,886 candidates that reached the relief stage (passed Stage 1 or failed Cash Flow Quality).
//   3. Distinguishes between delivery delta bypass (ΔD < 0.0) vs threshold differences (VCP > 1.25, RS <= 0.0).
//   4. Provides session dates and counts for top disqualified tickers.
package main

import (
	"database/sql"
	"fmt"
	"log"
	"os"
	"sort"
	"strings"

	_ "github.com/duckdb/duckdb-go/v2"
)

type DateRecord struct {
	Date            string
	LegacyPasses    []string
	RemediatedPasses []string
	DroppedLegacy   []string
	AddedRelief     []string
}

type TickerSessionStats struct {
	TotalLegacyPasses int
	DelivNegSessions  []string
	VCPLooseSessions  []string
	RSNegSessions     []string
	CleanSessions     []string
}

func main() {
	dbPath := "data/mycase.db"
	if len(os.Args) > 1 {
		dbPath = os.Args[1]
	}

	db, err := sql.Open("duckdb", dbPath+"?access_mode=READ_ONLY")
	if err != nil {
		log.Fatalf("Failed to open DuckDB at %s: %v", dbPath, err)
	}
	defer db.Close()

	query := `
SELECT 
    as_of_date,
    ticker,
    sector,
    passed_stage1,
    COALESCE(rejection_reason, '') as rejection_reason,
    COALESCE(composite_rs, 0.0) as composite_rs,
    COALESCE(vcp_ratio, 0.0) as vcp_ratio,
    delivery_delta
FROM pit_candidate_scores
WHERE method = 'earlymb'
  AND sector IN ('Financial Services', 'Real Estate')
  AND (passed_stage1 = true OR rejection_reason LIKE '%Cash Flow Quality%')
ORDER BY as_of_date, ticker;
`

	rows, err := db.Query(query)
	if err != nil {
		log.Fatalf("Query failed: %v", err)
	}
	defer rows.Close()

	dateMap := make(map[string]*DateRecord)
	var dates []string

	tickerStats := make(map[string]*TickerSessionStats)

	// Counters for legacy passes (Population A: 518)
	totalLegacyPasses := 0
	legacyDelivNegCount := 0
	legacyVCPLooseCount := 0
	legacyRSNegCount := 0
	legacyDelivMissCount := 0

	// Mutually exclusive union buckets
	onlyDelivNeg := 0
	onlyVCPLoose := 0
	onlyRSNeg := 0
	delivNegAndVCPLoose := 0
	delivNegAndRSNeg := 0
	vcpLooseAndRSNeg := 0
	allThreeFailed := 0
	legacySurviving := 0

	// Reaching relief stage totals (Population B: 3,886)
	totalReachingRelief := 0
	totalRemediatedPasses := 0

	for rows.Next() {
		var asOfDate, ticker, sector, rejReason string
		var passedStage1 bool
		var compRS, vcpRatio float64
		var delivDelta sql.NullFloat64

		if err := rows.Scan(&asOfDate, &ticker, &sector, &passedStage1, &rejReason, &compRS, &vcpRatio, &delivDelta); err != nil {
			log.Fatalf("Scan error: %v", err)
		}

		// Normalize date string (strip timestamp if present)
		dStr := asOfDate
		if len(dStr) >= 10 {
			dStr = dStr[:10]
		}

		dRec, exists := dateMap[dStr]
		if !exists {
			dRec = &DateRecord{Date: dStr}
			dateMap[dStr] = dRec
			dates = append(dates, dStr)
		}

		totalReachingRelief++

		// Check remediated relief conditions
		isRSNeg := compRS <= 0.0
		isVCPLoose := vcpRatio > 1.25 || vcpRatio <= 0.0
		isDelivMiss := !delivDelta.Valid
		isDelivNeg := delivDelta.Valid && delivDelta.Float64 < 0.0

		isRemediatedPass := !isRSNeg && !isVCPLoose && !isDelivMiss && !isDelivNeg
		if isRemediatedPass {
			totalRemediatedPasses++
			dRec.RemediatedPasses = append(dRec.RemediatedPasses, ticker)
		}

		if passedStage1 {
			totalLegacyPasses++
			dRec.LegacyPasses = append(dRec.LegacyPasses, ticker)

			ts, tok := tickerStats[ticker]
			if !tok {
				ts = &TickerSessionStats{}
				tickerStats[ticker] = ts
			}
			ts.TotalLegacyPasses++

			if isDelivNeg {
				legacyDelivNegCount++
				ts.DelivNegSessions = append(ts.DelivNegSessions, dStr)
			}
			if isVCPLoose {
				legacyVCPLooseCount++
				ts.VCPLooseSessions = append(ts.VCPLooseSessions, dStr)
			}
			if isRSNeg {
				legacyRSNegCount++
				ts.RSNegSessions = append(ts.RSNegSessions, dStr)
			}
			if isDelivMiss {
				legacyDelivMissCount++
			}

			// Categorize into mutually exclusive union buckets
			if isRemediatedPass {
				legacySurviving++
				ts.CleanSessions = append(ts.CleanSessions, dStr)
			} else {
				dRec.DroppedLegacy = append(dRec.DroppedLegacy, ticker)
				if isDelivNeg && !isVCPLoose && !isRSNeg {
					onlyDelivNeg++
				} else if isVCPLoose && !isDelivNeg && !isRSNeg {
					onlyVCPLoose++
				} else if isRSNeg && !isDelivNeg && !isVCPLoose {
					onlyRSNeg++
				} else if isDelivNeg && isVCPLoose && !isRSNeg {
					delivNegAndVCPLoose++
				} else if isDelivNeg && isRSNeg && !isVCPLoose {
					delivNegAndRSNeg++
				} else if isVCPLoose && isRSNeg && !isDelivNeg {
					vcpLooseAndRSNeg++
				} else if isDelivNeg && isVCPLoose && isRSNeg {
					allThreeFailed++
				}
			}
		} else if isRemediatedPass {
			dRec.AddedRelief = append(dRec.AddedRelief, ticker)
		}
	}

	sort.Strings(dates)

	distinctDisqualified := onlyDelivNeg + onlyVCPLoose + onlyRSNeg + delivNegAndVCPLoose + delivNegAndRSNeg + vcpLooseAndRSNeg + allThreeFailed

	fmt.Println("====================================================================================================")
	fmt.Println("             EARLY MULTIBAGGER ('earlymb') SECTOR RELIEF AUDIT REPORT                               ")
	fmt.Println("====================================================================================================")
	fmt.Printf("Total Historical Trading Dates Evaluated         : %d\n", len(dates))
	fmt.Printf("Candidates Reaching Sector Relief Stage (Pop. B) : %d\n", totalReachingRelief)
	fmt.Printf("Historical Legacy Stage-1 Passes (Pop. A)        : %d\n", totalLegacyPasses)
	fmt.Println("----------------------------------------------------------------------------------------------------")
	fmt.Println("POPULATION A: FAITHFUL AUDIT OF THE 518 LEGACY PASSES UNDER REMEDIATED FAIL-CLOSED RELIEF:")
	fmt.Printf("  • Total Occurrences with Negative Delivery (ΔD < 0.0) : %3d (%5.1f%%)\n",
		legacyDelivNegCount, float64(legacyDelivNegCount)/float64(totalLegacyPasses)*100.0)
	fmt.Printf("  • Total Occurrences with Loose VCP (VCP > 1.25)       : %3d (%5.1f%%)\n",
		legacyVCPLooseCount, float64(legacyVCPLooseCount)/float64(totalLegacyPasses)*100.0)
	fmt.Printf("  • Total Occurrences with Negative RS (RS <= 0.0)       : %3d (%5.1f%%)\n",
		legacyRSNegCount, float64(legacyRSNegCount)/float64(totalLegacyPasses)*100.0)
	fmt.Printf("  • Total Occurrences with Missing Delivery Data         : %3d (%5.1f%%)\n",
		legacyDelivMissCount, float64(legacyDelivMissCount)/float64(totalLegacyPasses)*100.0)
	fmt.Println("  --------------------------------------------------------------------------------------------------")
	fmt.Println("MUTUALLY EXCLUSIVE UNION BREAKDOWN (ZERO DOUBLE COUNTING):")
	fmt.Printf("  1. Failed ONLY on Negative Delivery (Clean RS & VCP)   : %3d (%5.1f%%) [Passed despite negative stored delivery (candidate bypass)]\n",
		onlyDelivNeg, float64(onlyDelivNeg)/float64(totalLegacyPasses)*100.0)
	fmt.Printf("  2. Failed on BOTH Negative Delivery AND Loose VCP      : %3d (%5.1f%%)\n",
		delivNegAndVCPLoose, float64(delivNegAndVCPLoose)/float64(totalLegacyPasses)*100.0)
	fmt.Printf("  3. Failed on BOTH Negative Delivery AND Negative RS    : %3d (%5.1f%%)\n",
		delivNegAndRSNeg, float64(delivNegAndRSNeg)/float64(totalLegacyPasses)*100.0)
	fmt.Printf("  4. Failed ONLY on Loose VCP (Clean RS & Delivery)      : %3d (%5.1f%%) [THRESHOLD / PRICE EFFECT]\n",
		onlyVCPLoose, float64(onlyVCPLoose)/float64(totalLegacyPasses)*100.0)
	fmt.Printf("  5. Failed ONLY on Negative RS (Clean VCP & Delivery)   : %3d (%5.1f%%) [THRESHOLD / PRICE EFFECT]\n",
		onlyRSNeg, float64(onlyRSNeg)/float64(totalLegacyPasses)*100.0)
	fmt.Println("  --------------------------------------------------------------------------------------------------")
	fmt.Printf("  • DISTINCT UNION OF DISQUALIFIED LEGACY PASSES         : %3d (%5.1f%%)\n",
		distinctDisqualified, float64(distinctDisqualified)/float64(totalLegacyPasses)*100.0)
	fmt.Printf("  • LEGITIMATE SURVIVING RELIEF CANDIDATES               : %3d (%5.1f%%)\n",
		legacySurviving, float64(legacySurviving)/float64(totalLegacyPasses)*100.0)
	fmt.Println("====================================================================================================")

	// Sort tickers by total legacy passes
	type tRank struct {
		ticker string
		stats  *TickerSessionStats
	}
	var rankedTickers []tRank
	for t, s := range tickerStats {
		rankedTickers = append(rankedTickers, tRank{ticker: t, stats: s})
	}
	sort.Slice(rankedTickers, func(i, j int) bool {
		return rankedTickers[i].stats.TotalLegacyPasses > rankedTickers[j].stats.TotalLegacyPasses
	})

	fmt.Println("\nTOP DISQUALIFIED TICKERS AUDIT WITH DATES (Negative Delivery vs Clean Sessions):")
	fmt.Println("Ticker          | Legacy | ΔD < 0 Sessions (Sample Dates)             | Clean Sessions (Sample Dates)")
	fmt.Println("----------------+--------+--------------------------------------------+--------------------------------------------")
	for i := 0; i < len(rankedTickers) && i < 10; i++ {
		t := rankedTickers[i].ticker
		s := rankedTickers[i].stats
		negSample := formatSampleDates(s.DelivNegSessions)
		cleanSample := formatSampleDates(s.CleanSessions)
		fmt.Printf("%-15s | %6d | %-42s | %-42s\n", t, s.TotalLegacyPasses, negSample, cleanSample)
	}

	fmt.Println("\n====================================================================================================")
	fmt.Println("               POPULATION B: LIKE-FOR-LIKE CANDIDATES REACHING SECTOR RELIEF                        ")
	fmt.Println("====================================================================================================")
	fmt.Printf("%-10s | %-13s | %-13s | %-10s | %-10s | %s\n",
		"Date", "Legacy Passes", "Remediated", "Dropped", "Added", "Sample Dropped Tickers (Negative Delivery / Loose VCP)")
	fmt.Println("-----------+---------------+---------------+------------+------------+------------------------------------------------------")

	for _, d := range dates {
		rec := dateMap[d]
		sample := ""
		if len(rec.DroppedLegacy) > 0 {
			maxS := 3
			if len(rec.DroppedLegacy) < maxS {
				maxS = len(rec.DroppedLegacy)
			}
			sample = strings.Join(rec.DroppedLegacy[:maxS], ", ")
			if len(rec.DroppedLegacy) > maxS {
				sample += fmt.Sprintf(" (+%d more)", len(rec.DroppedLegacy)-maxS)
			}
		}
		fmt.Printf("%-10s | %13d | %13d | %10d | %10d | %s\n",
			d, len(rec.LegacyPasses), len(rec.RemediatedPasses), len(rec.DroppedLegacy), len(rec.AddedRelief), sample)
	}
	fmt.Println("====================================================================================================")
}

func formatSampleDates(sessions []string) string {
	if len(sessions) == 0 {
		return "0 sessions"
	}
	cnt := len(sessions)
	sample := sessions[0]
	if cnt > 1 {
		sample = fmt.Sprintf("%s..%s (%dd)", sessions[0], sessions[cnt-1], cnt)
	} else {
		sample = fmt.Sprintf("%s (1d)", sessions[0])
	}
	return sample
}

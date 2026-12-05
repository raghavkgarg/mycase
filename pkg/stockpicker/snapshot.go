package stockpicker

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const (
	PITSnapshotDir       = "data/candidates/snapshots"
	legacyPITSnapshotDir = "data/pit_snapshots"
)

type CandidateScoreDetail struct {
	Ticker                     string  `json:"ticker"`
	RejectionReason            string  `json:"rejection_reason,omitempty"`
	Sector                     string  `json:"sector"`
	RawScore                   float64 `json:"raw_score"`
	SmoothedScore              float64 `json:"smoothed_score,omitempty"`
	EffectiveScore             float64 `json:"effective_score"`
	CompositeRS                float64 `json:"composite_rs"`
	VCPRatio                   float64 `json:"vcp_ratio"`
	RVOLZScore                 float64 `json:"rvol_z_score"`
	DecayedPP                  float64 `json:"decayed_pp"`
	DeliveryDelta              float64 `json:"delivery_delta"`
	RDM10                      float64 `json:"rdm_10,omitempty"`
	Pillar4Blended             float64 `json:"pillar4_blended,omitempty"`
	ScoreAccel                 float64 `json:"score_accel,omitempty"`
	Score5DAvg                 float64 `json:"score_5d_avg,omitempty"`
	PoolSigma                  float64 `json:"pool_sigma,omitempty"`
	FinalWeight                float64 `json:"final_weight"`
	PassedStage1               bool    `json:"passed_stage1"`
	DataFetchFailed            bool    `json:"data_fetch_failed"`
	Pillar4InsufficientHistory bool    `json:"pillar4_insufficient_history"`
	Selected                   bool    `json:"selected"`
	FairPrice                  float64 `json:"fair_price,omitempty"`
	UpsidePct                  float64 `json:"upside_pct,omitempty"`
	MOSVerdict                 string  `json:"mos_verdict,omitempty"`
	Outcome                    string  `json:"outcome,omitempty"`
}

type PITRunSnapshot struct {
	Candidates        map[string]CandidateScoreDetail `json:"candidates"`
	AsOfDate          string                          `json:"as_of_date"`
	IndexName         string                          `json:"index_name"`
	Method            string                          `json:"method"`
	RegimeMultiplier  float64                         `json:"regime_multiplier"`
	RRaw              float64                         `json:"r_raw"`
	REff              float64                         `json:"r_eff,omitempty"`
	HurdleRawPts      float64                         `json:"hurdle_raw_pts,omitempty"`
	SelectionPolicy   string                          `json:"selection_policy,omitempty"`
	EngineCommit      string                          `json:"engine_commit,omitempty"`
	ConfigSHA         string                          `json:"config_sha,omitempty"`
	CaptureMode       string                          `json:"capture_mode,omitempty"`
	BenchLastBar      string                          `json:"bench_last_bar,omitempty"`
	BreadthLastBar    string                          `json:"breadth_last_bar,omitempty"`
	Degraded          bool                            `json:"degraded,omitempty"`
	EquityWeight      float64                         `json:"equity_weight,omitempty"`
	TotalConstituents int                             `json:"total_constituents"`
	Stage1Count       int                             `json:"stage1_count"`
	SelectedCount     int                             `json:"selected_count"`
}

func SaveRunSnapshot(snap *PITRunSnapshot) (string, error) {
	if err := os.MkdirAll(PITSnapshotDir, 0755); err != nil {
		return "", err
	}
	cleanIndex := SanitizeName(snap.IndexName)
	fileName := fmt.Sprintf("%s_%s_%s.json", cleanIndex, snap.Method, snap.AsOfDate)
	filePath := filepath.Join(PITSnapshotDir, fileName)

	data, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(filePath, data, 0644); err != nil {
		return "", err
	}
	return filePath, nil
}

func LoadPreviousSnapshot(indexName, method, currentDateStr string) (*PITRunSnapshot, error) {
	if err := os.MkdirAll(PITSnapshotDir, 0755); err != nil {
		return nil, err
	}
	cleanIndex := SanitizeName(indexName)
	prefix := fmt.Sprintf("%s_%s_", cleanIndex, method)

	entries, err := os.ReadDir(PITSnapshotDir)
	if err != nil {
		return nil, err
	}

	var matchedFiles []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if strings.HasPrefix(name, prefix) && strings.HasSuffix(name, ".json") {
			datePart := strings.TrimSuffix(strings.TrimPrefix(name, prefix), ".json")
			if datePart < currentDateStr {
				matchedFiles = append(matchedFiles, name)
			}
		}
	}

	if len(matchedFiles) == 0 {
		// Fall back to legacy data/pit_snapshots if present
		if legacyEntries, err := os.ReadDir(legacyPITSnapshotDir); err == nil {
			for _, e := range legacyEntries {
				if e.IsDir() {
					continue
				}
				name := e.Name()
				if strings.HasPrefix(name, prefix) && strings.HasSuffix(name, ".json") {
					datePart := strings.TrimSuffix(strings.TrimPrefix(name, prefix), ".json")
					if datePart < currentDateStr {
						matchedFiles = append(matchedFiles, filepath.Join(legacyPITSnapshotDir, name))
					}
				}
			}
		}
		if len(matchedFiles) == 0 {
			return nil, nil
		}
		sort.Strings(matchedFiles)
		latestPrevPath := matchedFiles[len(matchedFiles)-1]
		data, err := os.ReadFile(latestPrevPath)
		if err != nil {
			return nil, err
		}
		var snap PITRunSnapshot
		if err := json.Unmarshal(data, &snap); err != nil {
			return nil, err
		}
		return &snap, nil
	}
	sort.Strings(matchedFiles)
	latestPrevFile := matchedFiles[len(matchedFiles)-1]

	data, err := os.ReadFile(filepath.Join(PITSnapshotDir, latestPrevFile))
	if err != nil {
		return nil, err
	}
	var snap PITRunSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return nil, err
	}
	return &snap, nil
}

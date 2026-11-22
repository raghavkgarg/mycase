package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// ScheduleConfig holds configuration for the autopilot scheduler.
type ScheduleConfig struct {
	Frequency       string   `yaml:"frequency"`         // "quarterly", "monthly", "drift-triggered"
	Day             string   `yaml:"day"`               // "first_trading_day", "last_trading_day", or day number ("2", "15")
	Notify          []string `yaml:"notify"`            // alert channels: ["telegram", "discord"]
	AutoExecute     bool     `yaml:"auto_execute"`      // if true, skip confirmation (dangerous)
	DriftTriggerPct float64  `yaml:"drift_trigger_pct"` // mid-cycle drift % that triggers early rebalance (0 = disabled)
	ProposalTTLDays int      `yaml:"proposal_ttl_days"` // days before unconfirmed proposal expires (default 7)
}

// PipelineConfig holds the resolved pipeline configuration.
type PipelineConfig struct {
	Indices                             []string       `yaml:"indices"`
	Files                               []string       `yaml:"files"`
	File                                string         `yaml:"file"`
	Strategy                            string         `yaml:"strategy"`
	Range                               string         `yaml:"range"` // historical lookback range: 3mo, 6mo, 1y
	TopN                                int            `yaml:"top_n"`
	GoldenCopyPath                      string         `yaml:"golden_copy_path"`
	Capital                             int            `yaml:"capital"`
	PurchaseDate                        string         `yaml:"purchase_date"`
	RebalanceTolerancePct               float64        `yaml:"rebalance_tolerance_pct"`
	HysteresisRankBuffer                int            `yaml:"hysteresis_rank_buffer"`
	HysteresisMinScoreDelta             float64        `yaml:"hysteresis_min_score_delta"`
	HysteresisRequireGrowthAcceleration bool           `yaml:"hysteresis_require_growth_acceleration"`
	CooldownDays                        int            `yaml:"cooldown_days"`
	CooldownBypassRank                  int            `yaml:"cooldown_bypass_rank"`
	Broker                              string         `yaml:"broker"`        // "zerodha" or "schwab"
	SchwabConfig                        string         `yaml:"schwab_config"` // path to schwab.json
	SchwabToken                         string         `yaml:"schwab_token"`  // path to schwab_token.json
	Schedule                            ScheduleConfig `yaml:"schedule"`
	Sentry                              bool           `yaml:"sentry"`        // enable Tier-3 Holding Sentry defense overlay
	StagedPath                          string         `yaml:"staged_path"`   // path to pre-production staged candidates CSV
	StrictSector                        bool           `yaml:"strict_sector"` // enforce strict max stocks per sector in Sentry swaps
	SectorMaxStocks                     map[string]int `yaml:"sector_max_stocks"` // sector-specific stock count caps (e.g. "Consumer Defensive": 2)
	MinEntryScore                       float64        `yaml:"min_entry_score"`   // minimum score hurdle for new additions (e.g. 40.0)
	MinHoldingScore                     float64        `yaml:"min_holding_score"` // minimum score floor for incumbents (e.g. 35.0)
	MaxStockWeightCap                   float64        `yaml:"max_stock_weight_cap"` // maximum single stock weight cap (e.g. 0.06 / 6%)
	AllowCashReserve                    bool           `yaml:"allow_cash_reserve"`   // allow excess/unallocated weight to spill into CASH_RESERVE
}

// Snapshot returns a compact JSON snapshot of the resolved config, for recording
// against a pipeline run (reproducibility / decomposition provenance). On the
// unlikely marshal failure it returns "" so callers can treat it as best-effort.
func (cfg PipelineConfig) Snapshot() string {
	b, err := json.Marshal(cfg)
	if err != nil {
		return ""
	}
	return string(b)
}

type rawPipelineConfig struct {
	Indices                             []string       `yaml:"indices"`
	Files                               any            `yaml:"files"`
	File                                any            `yaml:"file"`
	Strategy                            any            `yaml:"strategy"`
	TopN                                any            `yaml:"top_n"`
	GoldenCopyPath                      any            `yaml:"golden_copy_path"`
	Capital                             any            `yaml:"capital"`
	PurchaseDate                        any            `yaml:"purchase_date"`
	RebalanceTolerancePct               any            `yaml:"rebalance_tolerance_pct"`
	HysteresisRankBuffer                any            `yaml:"hysteresis_rank_buffer"`
	HysteresisMinScoreDelta             any            `yaml:"hysteresis_min_score_delta"`
	HysteresisRequireGrowthAcceleration any            `yaml:"hysteresis_require_growth_acceleration"`
	CooldownDays                        any            `yaml:"cooldown_days"`
	CooldownBypassRank                  any            `yaml:"cooldown_bypass_rank"`
	Broker                              string         `yaml:"broker"`
	SchwabConfig                        string         `yaml:"schwab_config"`
	SchwabToken                         string         `yaml:"schwab_token"`
	Schedule                            ScheduleConfig `yaml:"schedule"`
	Sentry                              any            `yaml:"sentry"`
	StagedPath                          any            `yaml:"staged_path"`
	StrictSector                        any            `yaml:"strict_sector"`
	SectorMaxStocks                     map[string]int `yaml:"sector_max_stocks"`
	MinEntryScore                       any            `yaml:"min_entry_score"`
	MinHoldingScore                     any            `yaml:"min_holding_score"`
	MaxStockWeightCap                   any            `yaml:"max_stock_weight_cap"`
	AllowCashReserve                    any            `yaml:"allow_cash_reserve"`
}

// resolveFirst extracts T from val (which may be a scalar or a []any from multi-doc YAML).
func resolveFirst[T any](val any, defaultVal T) T {
	if val == nil {
		return defaultVal
	}
	if v, ok := val.(T); ok {
		return v
	}
	if slice, ok := val.([]any); ok && len(slice) > 0 {
		if v, ok := slice[0].(T); ok {
			return v
		}
		var temp any = slice[0]
		switch any(defaultVal).(type) {
		case int:
			if f, ok := temp.(float64); ok {
				var ret any = int(f)
				return ret.(T)
			}
			if i, ok := temp.(int); ok {
				var ret any = i
				return ret.(T)
			}
		case float64:
			if f, ok := temp.(float64); ok {
				var ret any = f
				return ret.(T)
			}
			if i, ok := temp.(int); ok {
				var ret any = float64(i)
				return ret.(T)
			}
		}
	}
	switch any(defaultVal).(type) {
	case int:
		if f, ok := val.(float64); ok {
			var ret any = int(f)
			return ret.(T)
		}
	case float64:
		if i, ok := val.(int); ok {
			var ret any = float64(i)
			return ret.(T)
		}
	}
	return defaultVal
}

func (cfg *PipelineConfig) UnmarshalYAML(value *yaml.Node) error {
	type alias rawPipelineConfig
	var a alias
	if err := value.Decode(&a); err != nil {
		return err
	}
	cfg.Indices = a.Indices
	var files []string
	extractFiles := func(val any) {
		if val == nil {
			return
		}
		if s, ok := val.(string); ok && s != "" {
			files = append(files, s)
		} else if slice, ok := val.([]any); ok {
			for _, item := range slice {
				if s, ok := item.(string); ok && s != "" {
					files = append(files, s)
				}
			}
		}
	}
	extractFiles(a.File)
	extractFiles(a.Files)
	cfg.Files = files
	if len(files) > 0 {
		cfg.File = files[0]
	}

	cfg.Strategy = resolveFirst(a.Strategy, "balanced")
	cfg.TopN = resolveFirst(a.TopN, 20)
	cfg.GoldenCopyPath = resolveFirst(a.GoldenCopyPath, DataPath("microsmall.csv"))
	cfg.Capital = resolveFirst(a.Capital, 100000)
	cfg.PurchaseDate = resolveFirst(a.PurchaseDate, "2026-01-01")
	tol := resolveFirst(a.RebalanceTolerancePct, 0.10)
	if tol < 0 {
		tol = 0.10
	}
	cfg.RebalanceTolerancePct = tol
	buf := resolveFirst(a.HysteresisRankBuffer, 5)
	if buf < 0 {
		buf = 5
	}
	cfg.HysteresisRankBuffer = buf
	minDelta := resolveFirst(a.HysteresisMinScoreDelta, 3.0)
	if minDelta <= 0 {
		minDelta = 3.0
	}
	cfg.HysteresisMinScoreDelta = minDelta
	cfg.HysteresisRequireGrowthAcceleration = resolveFirst(a.HysteresisRequireGrowthAcceleration, true)
	cooldown := resolveFirst(a.CooldownDays, 30)
	if cooldown < 0 {
		cooldown = 30
	}
	cfg.CooldownDays = cooldown
	bypass := resolveFirst(a.CooldownBypassRank, 5)
	if bypass < 0 {
		bypass = 5
	}
	cfg.CooldownBypassRank = bypass
	// Schedule config — struct fields are decoded directly by YAML, apply defaults.
	cfg.Schedule = a.Schedule
	if cfg.Schedule.Frequency == "" {
		cfg.Schedule.Frequency = "quarterly"
	}
	if cfg.Schedule.Day == "" {
		cfg.Schedule.Day = "first_trading_day"
	}
	if cfg.Schedule.ProposalTTLDays <= 0 {
		cfg.Schedule.ProposalTTLDays = 7
	}

	// Broker config
	cfg.Broker = a.Broker
	if cfg.Broker == "" {
		cfg.Broker = "zerodha"
	}
	cfg.SchwabConfig = a.SchwabConfig
	if cfg.SchwabConfig == "" {
		cfg.SchwabConfig = Path("schwab.json")
	}
	cfg.SchwabToken = a.SchwabToken
	if cfg.SchwabToken == "" {
		cfg.SchwabToken = Path("schwab_token.json")
	}

	// Sentry defense overlay config
	cfg.Sentry = resolveFirst(a.Sentry, true)
	cfg.StagedPath = resolveFirst(a.StagedPath, "")
	cfg.StrictSector = resolveFirst(a.StrictSector, false)
	cfg.SectorMaxStocks = a.SectorMaxStocks
	cfg.MinEntryScore = resolveFirst(a.MinEntryScore, 0.0)
	cfg.MinHoldingScore = resolveFirst(a.MinHoldingScore, 0.0)
	cfg.MaxStockWeightCap = resolveFirst(a.MaxStockWeightCap, 0.0)
	cfg.AllowCashReserve = resolveFirst(a.AllowCashReserve, false)

	return nil
}

// PipelineFile represents the root of a pipeline.yaml file which may define
// named profiles or a legacy single flat pipeline configuration.
type PipelineFile struct {
	DefaultProfile string                    `yaml:"default_profile"`
	Profiles       map[string]PipelineConfig `yaml:"profiles"`
	Fallback       PipelineConfig            `yaml:"-"`
}

func (pf *PipelineFile) UnmarshalYAML(value *yaml.Node) error {
	var aux struct {
		DefaultProfile string                    `yaml:"default_profile"`
		Profiles       map[string]PipelineConfig `yaml:"profiles"`
	}
	if err := value.Decode(&aux); err == nil {
		pf.DefaultProfile = aux.DefaultProfile
		pf.Profiles = aux.Profiles
	}
	return value.Decode(&pf.Fallback)
}

func findPipelinePath(requestedPath string) string {
	if requestedPath != "" {
		if _, err := os.Stat(requestedPath); err == nil {
			return requestedPath
		}
	}
	stdPath := Path("pipeline.yaml")
	if _, err := os.Stat(stdPath); err == nil {
		return stdPath
	}
	if cwd, err := os.Getwd(); err == nil {
		dir := cwd
		for i := 0; i < 5; i++ {
			candidate := filepath.Join(dir, "config", "pipeline.yaml")
			if _, err := os.Stat(candidate); err == nil {
				return candidate
			}
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}
	return requestedPath
}

// LoadPipelineConfigForProfile reads a pipeline config, selecting a specific profile.
// If profile is empty, it chooses doc.DefaultProfile, or falls back to the inlined root config.
func LoadPipelineConfigForProfile(path string, profile string) (*PipelineConfig, error) {
	resolved := findPipelinePath(path)
	f, err := os.Open(resolved)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var file PipelineFile
	if err := yaml.NewDecoder(f).Decode(&file); err != nil {
		return nil, err
	}

	if len(file.Profiles) > 0 {
		if profile == "" {
			profile = file.DefaultProfile
		}
		if p, ok := file.Profiles[profile]; ok {
			return &p, nil
		}
		// Match case-insensitively, suffix (e.g. "earlymb" matches "india-earlymb"), or by strategy
		for k, p := range file.Profiles {
			if strings.EqualFold(k, profile) ||
				strings.HasSuffix(strings.ToLower(k), strings.ToLower(profile)) ||
				strings.EqualFold(p.Strategy, profile) {
				return &p, nil
			}
		}
		if file.DefaultProfile != "" {
			if defP, ok := file.Profiles[file.DefaultProfile]; ok {
				return &defP, nil
			}
		}
	}

	return &file.Fallback, nil
}

// LoadPipelineConfig reads and parses a pipeline YAML config file.
// Returns an error if the file cannot be opened or parsed.
func LoadPipelineConfig(path string) (*PipelineConfig, error) {
	return LoadPipelineConfigForProfile(path, "")
}

package zerodha

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/raghavkgarg/mycase/pkg/kitecli"
)

func TestEnrichIPError_Nil(t *testing.T) {
	if err := enrichIPError(nil); err != nil {
		t.Errorf("expected nil for nil input, got %v", err)
	}
}

func TestEnrichIPError_WithIP(t *testing.T) {
	rawErr := errors.New("API error: IP (203.0.113.195) is not allowed to access this resource")
	enriched := enrichIPError(rawErr)
	if enriched == nil {
		t.Fatal("expected enriched error, got nil")
	}
	if !strings.Contains(enriched.Error(), "203.0.113.195") {
		t.Errorf("expected IP in error message, got %v", enriched)
	}
	if !strings.Contains(enriched.Error(), "[ACTION REQUIRED]") {
		t.Errorf("expected [ACTION REQUIRED] in message, got %v", enriched)
	}
}

func TestEnrichIPError_UnrelatedError(t *testing.T) {
	rawErr := errors.New("timeout connecting to server")
	enriched := enrichIPError(rawErr)
	if enriched == nil {
		t.Fatal("expected non-nil error")
	}
	if enriched.Error() != rawErr.Error() {
		t.Errorf("expected identical error string, got %v", enriched)
	}
}

func TestNew_MockMode(t *testing.T) {
	b := New(false, "config/config.json")
	if !b.IsMock() {
		t.Errorf("expected mock broker when liveMode is false")
	}
}

func TestNew_MissingConfigFile(t *testing.T) {
	b := New(true, "/nonexistent/path/config.json")
	if !b.IsMock() {
		t.Errorf("expected fallback to mock broker when config is missing")
	}
}

func TestNew_ValidConfig(t *testing.T) {
	tmpDir := t.TempDir()
	cfgPath := filepath.Join(tmpDir, "config.json")
	cfgContent := `{"api_key": "test_api_key", "access_token": "test_access_token"}`
	if err := os.WriteFile(cfgPath, []byte(cfgContent), 0644); err != nil {
		t.Fatalf("writing temp config: %v", err)
	}

	b := New(true, cfgPath)
	if b.IsMock() {
		t.Errorf("expected live ZerodhaBroker, got mock")
	}
}

func TestGetQuotes_SDKSuccessSkipsCLI(t *testing.T) {
	cliCalled := false
	z := &ZerodhaBroker{
		sdkGetQuote: func(keys []string) (map[string]float64, error) {
			return map[string]float64{"NSE:INFY": 1105.3}, nil
		},
		cliLTP: func(ctx context.Context, keys []string) (map[string]float64, error) {
			cliCalled = true
			return map[string]float64{"NSE:INFY": 999.0}, nil
		},
	}

	got, err := z.GetQuotes([]string{"NSE:INFY"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cliCalled {
		t.Fatal("expected kite-cli fallback NOT to be called when SDK succeeds")
	}
	if got["NSE:INFY"] != 1105.3 {
		t.Fatalf("got %v, want 1105.3", got["NSE:INFY"])
	}
}

func TestGetQuotes_FallbackToKiteCLIOnInsufficientPermission(t *testing.T) {
	z := &ZerodhaBroker{
		sdkGetQuote: func(keys []string) (map[string]float64, error) {
			return nil, errors.New("Insufficient permission for that call")
		},
		cliLTP: func(ctx context.Context, keys []string) (map[string]float64, error) {
			return map[string]float64{
				"NSE:INFY":       1105.3,
				"NSE:LIQUIDCASE": 117.58,
			}, nil
		},
	}

	got, err := z.GetQuotes([]string{"NSE:INFY", "NSE:LIQUIDCASE"})
	if err != nil {
		t.Fatalf("expected kite-cli fallback to succeed, got error: %v", err)
	}
	if got["NSE:INFY"] != 1105.3 || got["NSE:LIQUIDCASE"] != 117.58 {
		t.Fatalf("unexpected prices: %v", got)
	}
}

func TestGetQuotes_PartialCLIResultReturnsWarningPrices(t *testing.T) {
	z := &ZerodhaBroker{
		sdkGetQuote: func(keys []string) (map[string]float64, error) {
			return nil, errors.New("Insufficient permission")
		},
		cliLTP: func(ctx context.Context, keys []string) (map[string]float64, error) {
			return map[string]float64{"NSE:INFY": 1105.3}, nil
		},
	}

	got, err := z.GetQuotes([]string{"NSE:INFY", "NSE:MISSING"})
	if err != nil {
		t.Fatalf("expected partial prices with nil error, got err=%v", err)
	}
	if got["NSE:INFY"] != 1105.3 || len(got) != 1 {
		t.Fatalf("unexpected partial prices: %v", got)
	}
}

func TestGetQuotes_CLIUnavailablePreservesEnrichedError(t *testing.T) {
	z := &ZerodhaBroker{
		sdkGetQuote: func(keys []string) (map[string]float64, error) {
			return nil, errors.New("Insufficient permission for that call")
		},
		cliLTP: func(ctx context.Context, keys []string) (map[string]float64, error) {
			return nil, kitecli.ErrUnavailable
		},
	}

	_, err := z.GetQuotes([]string{"NSE:INFY"})
	if err == nil {
		t.Fatal("expected error when both SDK and kite-cli fail")
	}
	if !strings.Contains(err.Error(), "Quote API subscription addon") {
		t.Fatalf("expected enriched permission error, got: %v", err)
	}
}

func TestGetQuotes_EmptyKeys(t *testing.T) {
	z := &ZerodhaBroker{}
	got, err := z.GetQuotes(nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("expected empty map, got %v", got)
	}
}

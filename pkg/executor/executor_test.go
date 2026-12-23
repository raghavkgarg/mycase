package executor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/raghavkgarg/mycase/pkg/broker"
	"github.com/raghavkgarg/mycase/pkg/kitecli"
)

func TestSaveSuccessAndErrorLog(t *testing.T) {
	t.Setenv("MYCASE_EXECUTION_DIR", t.TempDir())
	tmpNow := "999999_999999"
	ordersDir := executionOrdersDir()
	errorsDir := executionErrorsDir()

	// Cleanup test artifacts
	defer func() {
		_ = os.Remove(filepath.Join(ordersDir, "Order_"+tmpNow+".txt"))
		_ = os.Remove(filepath.Join(errorsDir, "Order_"+tmpNow+".txt"))
		_ = os.Remove(filepath.Join(errorsDir, "Order_"+tmpNow+".json"))
	}()

	SaveSuccessLog("SNAPSHOT TEST", "Placed 1 order", tmpNow)
	if _, err := os.Stat(filepath.Join(ordersDir, "Order_"+tmpNow+".txt")); os.IsNotExist(err) {
		t.Fatalf("expected Order log to exist in %s", ordersDir)
	}

	failedSpecs := []FailedOrderSpec{
		{TradingSymbol: "TEST", Quantity: 10, ErrorReason: "rate limit"},
	}
	jsonPath := SaveErrorLog("SNAPSHOT TEST", "Failed 1 order", failedSpecs, tmpNow)
	if jsonPath == "" {
		t.Fatalf("expected jsonPath to be returned")
	}
	if _, err := os.Stat(jsonPath); os.IsNotExist(err) {
		t.Fatalf("expected Error JSON payload to exist")
	}

	latest, err := FindLatestErrorPayload()
	if err != nil {
		t.Fatalf("FindLatestErrorPayload failed: %v", err)
	}
	if !strings.HasSuffix(latest, ".json") {
		t.Fatalf("expected latest file to end with .json, got %s", latest)
	}
}

func TestExecuteRetryPayloadMock(t *testing.T) {
	t.Setenv("MYCASE_EXECUTION_DIR", t.TempDir())
	tmpNow := "999999_888888"
	errorsDir := executionErrorsDir()
	ordersDir := executionOrdersDir()
	jsonPath := filepath.Join(errorsDir, "Order_"+tmpNow+".json")

	_ = os.MkdirAll(errorsDir, 0755)
	defer func() {
		_ = os.Remove(jsonPath)
		_ = os.Remove(filepath.Join(errorsDir, "Order_"+tmpNow+".txt"))
	}()

	failedSpecs := []FailedOrderSpec{
		{TradingSymbol: "RELIANCE", Exchange: "NSE", TransactionType: "BUY", Quantity: 5, Price: 2400.0},
	}
	SaveErrorLog("SNAPSHOT TEST", "Failed order", failedSpecs, tmpNow)

	mb := &broker.MockBroker{}
	ExecuteRetryPayload(jsonPath, mb, nil)

	// Since mock broker succeeds, the JSON retry file should be deleted
	if _, err := os.Stat(jsonPath); !os.IsNotExist(err) {
		t.Fatalf("expected JSON retry file to be deleted after 100%% retry success")
	}

	// Verify retry success log contains "BUY"
	orderEntries, _ := os.ReadDir(ordersDir)
	foundBuyLog := false
	for _, entry := range orderEntries {
		if strings.HasPrefix(entry.Name(), "Order_") {
			content, _ := os.ReadFile(filepath.Join(ordersDir, entry.Name()))
			if strings.Contains(string(content), "Placed REGULAR BUY order") {
				foundBuyLog = true
				_ = os.Remove(filepath.Join(ordersDir, entry.Name()))
				break
			}
		}
	}
	if !foundBuyLog {
		t.Fatalf("expected retry success log to contain 'Placed REGULAR BUY order'")
	}
}

func TestFormatFillSummary(t *testing.T) {
	placed := []string{"101", "102", "103"}
	statuses := []kitecli.OrderStatus{
		{
			OrderID:         "101",
			Tradingsymbol:   "HINDCOPPER",
			TransactionType: "SELL",
			Status:          "COMPLETE",
			Quantity:        25,
			FilledQuantity:  25,
			AveragePrice:    434.15,
		},
		{
			OrderID:         "102",
			Tradingsymbol:   "LTTS",
			TransactionType: "BUY",
			Status:          "OPEN",
			Quantity:        2,
			FilledQuantity:  0,
			Price:           4214.6,
		},
		{
			OrderID:         "103",
			Tradingsymbol:   "PAGEIND",
			TransactionType: "BUY",
			Status:          "REJECTED",
			StatusMessage:   "Insufficient funds",
			Quantity:        1,
		},
	}

	got := formatFillSummary(placed, statuses, "₹")
	for _, want := range []string{
		"COMPLETE  SELL HINDCOPPER (101): 25/25 @ avg ₹434.15",
		"OPEN      BUY LTTS (102): 0/2 filled",
		"REJECTED  BUY PAGEIND (103): Insufficient funds",
		"1 complete, 1 open/pending, 1 rejected/cancelled",
		"kite orders cancel --variety regular 102",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("summary missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "--confirm") {
		t.Fatalf("cancel hint must stay dry-run (no --confirm): %s", got)
	}
}

func TestPlanOpenOrderChase(t *testing.T) {
	placed := map[string]broker.Order{
		// Fast breakout BUY: orig LTP 1000, current limit 1005, live ask jumped to 1008 -> proposes ~1013 (within 1.5% cap = 1015)
		"1": {Exchange: "NSE", TradingSymbol: "LTTS", TransactionType: "BUY", Quantity: 2, Ltp: 1000.0, Price: 1005.0},
		// Huge spike BUY: live ask jumped to 1040 -> capped at 1000 * 1.015 = 1015.0
		"2": {Exchange: "NSE", TradingSymbol: "OFSS", TransactionType: "BUY", Quantity: 1, Ltp: 1000.0, Price: 1005.0},
		// Circuit-locked BUY: zero visible ask depth -> skipped
		"3": {Exchange: "NSE", TradingSymbol: "LOCKED", TransactionType: "BUY", Quantity: 5, Ltp: 500.0, Price: 502.5},
		// Already COMPLETE -> skipped
		"4": {Exchange: "NSE", TradingSymbol: "DONE", TransactionType: "BUY", Quantity: 1, Ltp: 200.0, Price: 201.0},
	}
	statuses := []kitecli.OrderStatus{
		{OrderID: "1", Status: "OPEN", Quantity: 2, FilledQuantity: 0, Price: 1005.0},
		{OrderID: "2", Status: "OPEN", Quantity: 1, FilledQuantity: 0, Price: 1005.0},
		{OrderID: "3", Status: "OPEN", Quantity: 5, FilledQuantity: 0, Price: 502.5},
		{OrderID: "4", Status: "COMPLETE", Quantity: 1, FilledQuantity: 1, Price: 201.0},
	}
	quotes := map[string]kitecli.Quote{
		"NSE:LTTS": {
			LastPrice:         1008.0,
			UpperCircuitLimit: 1200.0,
			Depth:             kitecli.MarketDepth{Sell: []kitecli.DepthLevel{{Price: 1008.0, Quantity: 50}}},
		},
		"NSE:OFSS": {
			LastPrice:         1040.0,
			UpperCircuitLimit: 1200.0,
			Depth:             kitecli.MarketDepth{Sell: []kitecli.DepthLevel{{Price: 1040.0, Quantity: 50}}},
		},
		"NSE:LOCKED": {
			LastPrice:         550.0,
			UpperCircuitLimit: 550.0,
			Depth:             kitecli.MarketDepth{Sell: []kitecli.DepthLevel{{Price: 0, Quantity: 0}}},
		},
	}

	cands := planOpenOrderChase(placed, statuses, quotes, MaxChasePct)
	if len(cands) != 2 {
		t.Fatalf("len(cands) = %d, want 2 (LOCKED and DONE must be skipped): %+v", len(cands), cands)
	}
	if cands[0].OrderID != "1" || cands[0].Capped || cands[0].NewLimit <= 1005.0 || cands[0].NewLimit > 1015.0 {
		t.Fatalf("unexpected candidate[0]: %+v", cands[0])
	}
	if cands[1].OrderID != "2" || !cands[1].Capped || cands[1].NewLimit != 1015.0 {
		t.Fatalf("expected candidate[1] to be capped at 1015.0, got: %+v", cands[1])
	}
}

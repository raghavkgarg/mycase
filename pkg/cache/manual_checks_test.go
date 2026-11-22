package cache

import (
	"context"
	"path/filepath"
	"testing"
)

func TestManualInterventions_LifecycleAndScope(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "manual_checks.db")
	c, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open cache: %v", err)
	}
	defer c.Close()

	// Add one NSE check, one US check, and one global CRITICAL check.
	nseItem, err := c.AddManualIntervention(ctx, ManualIntervention{
		ID:         "nse-split-check",
		Scope:      "India",
		Severity:   "warn",
		Summary:    "Verify NSE corporate action bar",
		ActionHint: "mycase db audit-prices",
	})
	if err != nil {
		t.Fatalf("add nse check: %v", err)
	}
	if nseItem.Scope != "NSE" || nseItem.Severity != "WARN" || nseItem.Status != "OPEN" {
		t.Fatalf("unexpected normalized item: %+v", nseItem)
	}

	if _, err := c.AddManualIntervention(ctx, ManualIntervention{
		ID:       "us-gap-check",
		Scope:    "US",
		Severity: "INFO",
		Summary:  "Verify US:MRNA gap",
	}); err != nil {
		t.Fatalf("add us check: %v", err)
	}

	if _, err := c.AddManualIntervention(ctx, ManualIntervention{
		ID:       "global-crit",
		Scope:    "ALL",
		Severity: "CRITICAL",
		Summary:  "Check live execution ledger sync",
	}); err != nil {
		t.Fatalf("add global check: %v", err)
	}

	// NSE scope must see global-crit (CRITICAL first) + nse-split-check, excluding US.
	nseOpen, err := ListOpenManualInterventionsForScope(ctx, c.Conn(), "NSE", "niftytotalmarket")
	if err != nil {
		t.Fatalf("list nse scope: %v", err)
	}
	if len(nseOpen) != 2 || nseOpen[0].ID != "global-crit" || nseOpen[1].ID != "nse-split-check" {
		t.Fatalf("unexpected NSE scoped checks: %+v", nseOpen)
	}

	// Resolve global-crit -> only nse-split-check remains OPEN in NSE scope.
	affected, err := c.ResolveManualIntervention(ctx, "global-crit", "Ledger verified clean")
	if err != nil || affected != 1 {
		t.Fatalf("resolve failed: affected=%d err=%v", affected, err)
	}
	nseOpen, err = ListOpenManualInterventionsForScope(ctx, c.Conn(), "NSE", "niftytotalmarket")
	if err != nil {
		t.Fatalf("re-list nse scope: %v", err)
	}
	if len(nseOpen) != 1 || nseOpen[0].ID != "nse-split-check" {
		t.Fatalf("expected only nse-split-check after resolve, got %+v", nseOpen)
	}

	// includeResolved=true must return all 3 including resolved timestamp/note.
	all, err := c.ListManualInterventions(ctx, true)
	if err != nil {
		t.Fatalf("list all: %v", err)
	}
	if len(all) != 3 {
		t.Fatalf("expected 3 total checks, got %d", len(all))
	}

	// Reopen global-crit.
	reopened, err := c.ReopenManualIntervention(ctx, "global-crit")
	if err != nil || reopened != 1 {
		t.Fatalf("reopen failed: reopened=%d err=%v", reopened, err)
	}
	nseOpen, _ = ListOpenManualInterventionsForScope(ctx, c.Conn(), "NSE")
	if len(nseOpen) != 2 {
		t.Fatalf("expected 2 open NSE checks after reopen, got %d", len(nseOpen))
	}
}


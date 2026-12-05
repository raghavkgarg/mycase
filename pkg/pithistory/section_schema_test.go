package pithistory_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestSectionReferenceSchemaIntegrity(t *testing.T) {
	// Valid canonical section references in EMB reporting architecture
	validSections := map[string]bool{
		"§A1": true, "§A2": true, "§A3": true, "§A4": true, "§A5": true, "§A6": true, "§A7": true,
		"§B1": true, "§B2": true, "§B3": true, "§B4": true, "§B5": true, "§B6": true,
		"§C1": true, "§C2": true, "§C3": true, "§C4": true, "§C5": true,
		"§D1": true, "§D2": true, "§D3": true, "§D4": true, "§D5": true, "§D6": true, "§D7": true,
		"§E1": true, "§E2": true, "§E3": true, "§E4": true, "§E5": true, "§E6": true, "§E7": true, "§E8": true,
	}

	secPattern := regexp.MustCompile(`§[A-E][0-9]`)

	// Scan all go files in pkg/pithistory for section references
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatalf("failed to list files: %v", err)
	}

	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		data, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		matches := secPattern.FindAllString(string(data), -1)
		for _, m := range matches {
			if !validSections[m] {
				t.Errorf("file %s contains invalid section reference %q", file, m)
			}
		}
	}
}

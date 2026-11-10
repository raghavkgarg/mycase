package pithistory

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// VisibleWidth returns the display column width of a string in a terminal,
// stripping ANSI escape sequences and treating double-width runes/emojis as width 2.
func VisibleWidth(s string) int {
	w := 0
	inEscape := false
	for i := 0; i < len(s); {
		if s[i] == '\033' {
			inEscape = true
			i++
			continue
		}
		if inEscape {
			if s[i] == 'm' {
				inEscape = false
			}
			i++
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		i += size
		if (r >= 0x1F300 && r <= 0x1FAFF) || (r >= 0x2600 && r <= 0x27BF) {
			w += 2
		} else {
			w += 1
		}
	}
	return w
}

// PadRightVisible pads s on the right with spaces so its visible display width equals targetWidth.
func PadRightVisible(s string, targetWidth int) string {
	vw := VisibleWidth(s)
	if vw >= targetWidth {
		return s
	}
	return s + strings.Repeat(" ", targetWidth-vw)
}

// PadLeftVisible pads s on the left with spaces so its visible display width equals targetWidth.
func PadLeftVisible(s string, targetWidth int) string {
	vw := VisibleWidth(s)
	if vw >= targetWidth {
		return s
	}
	return strings.Repeat(" ", targetWidth-vw) + s
}

// formatConciseSector truncates or formats long sector names to fit neatly in tables (<= 15 chars).
func formatConciseSector(sec string) string {
	switch sec {
	case "Consumer Defensive":
		return "Cons Defensive"
	case "Consumer Cyclical":
		return "Cons Cyclical"
	case "Financial Services":
		return "Financial Serv"
	case "Communication Services":
		return "Communication"
	default:
		if len(sec) > 15 {
			return sec[:14] + "."
		}
		return sec
	}
}

// formatCompactSector formats sector names into compact strings (<= 8 chars) for dense tables.
func formatCompactSector(sec string) string {
	switch sec {
	case "Consumer Defensive", "Cons Defensive":
		return "Cons Def"
	case "Consumer Cyclical", "Cons Cyclical":
		return "Cons Cyc"
	case "Financial Services", "Financial Serv", "Financial":
		return "Fin Serv"
	case "Communication Services", "Communication":
		return "Comm"
	case "Basic Materials", "Basic Mat":
		return "Basic"
	case "Healthcare":
		return "Health"
	case "Industrials":
		return "Indust"
	case "Technology":
		return "Tech"
	case "Real Estate":
		return "Real Est"
	case "Energy":
		return "Energy"
	case "Utilities":
		return "Util"
	default:
		if len(sec) > 8 {
			return sec[:7] + "."
		}
		return sec
	}
}

// formatConciseBottleneck cleans and abbreviates verbose rejection strings for crisp tabular rendering (<= 28 chars).
func formatConciseBottleneck(reason string) string {
	r := strings.TrimSpace(reason)
	if r == "" || strings.EqualFold(r, "Stage-1 Qualified") || strings.Contains(r, "Qualified") {
		return "Stage-1 Qualified"
	}

	// 1. Base duration
	if strings.Contains(r, "Base duration too short") {
		if start := strings.Index(r, "("); start != -1 {
			if end := strings.Index(r, "<"); end != -1 && end > start {
				val := strings.TrimSpace(r[start+1 : end])
				val = strings.ReplaceAll(val, " weeks", "w")
				val = strings.ReplaceAll(val, " week", "w")
				val = strings.ReplaceAll(val, "weeks", "w")
				val = strings.ReplaceAll(val, "week", "w")
				val = strings.TrimSpace(val)
				return fmt.Sprintf("Base: %s < 4w", val)
			}
		}
		return "Base: < 4w"
	}

	// 2. ROCE / Capital Efficiency
	if strings.Contains(r, "Capital Efficiency") || strings.Contains(r, "ROCE") {
		return "Low ROCE (< 12.0%)"
	}

	// 3. DSO Deterioration
	if strings.Contains(r, "DSO Deterioration") {
		if start := strings.Index(r, "(+"); start != -1 {
			if end := strings.Index(r, ">"); end != -1 && end > start {
				val := strings.TrimSpace(r[start+1 : end])
				return fmt.Sprintf("DSO Deterioration (%s)", val)
			}
		}
		return "DSO Deterioration (> 15%)"
	}

	// 4. Low Promoter Stake
	if strings.Contains(r, "Low promoter stake") {
		if start := strings.Index(r, "("); start != -1 {
			if end := strings.Index(r, "<"); end != -1 && end > start {
				val := strings.TrimSpace(r[start+1 : end])
				return fmt.Sprintf("Low Promoter (%s < 25%%)", val)
			}
		}
		return "Low Promoter Stake (< 25%)"
	}

	// 5. 52-Week High
	if strings.Contains(r, "52-Week High") || strings.Contains(r, "52W High") {
		if start := strings.Index(r, "("); start != -1 {
			if end := strings.Index(r, "%"); end != -1 && end > start {
				val := strings.TrimSpace(r[start+1 : end+1])
				return fmt.Sprintf("Far from 52W High (%s)", val)
			}
		}
		return "Far from 52W High (< 85%)"
	}

	// 6. Below 200-Day SMA
	if strings.Contains(r, "Below 200-Day SMA") || strings.Contains(r, "Below 200-SMA") {
		if start := strings.Index(r, "("); start != -1 {
			if end := strings.Index(r, "<"); end != -1 && end > start {
				val := strings.TrimSpace(r[start+1 : end])
				return fmt.Sprintf("Below 200-SMA (%s < 0.95)", val)
			}
		}
		return "Below 200-SMA (< 0.95)"
	}

	// 7. Market Cap
	if strings.Contains(r, "Market Cap") {
		return "Market Cap Out of Bounds"
	}

	// 8. Financial ROE
	if strings.Contains(r, "Financial ROE") || strings.Contains(r, "Low ROE") {
		return "Low Financial ROE (< 12%)"
	}

	// 9. High Debt to Equity
	if strings.Contains(r, "High Debt/Equity") {
		if start := strings.Index(r, "("); start != -1 {
			if end := strings.Index(r, ">="); end != -1 && end > start {
				val := strings.TrimSpace(r[start+1 : end])
				return fmt.Sprintf("High Debt/Eq (%s >= 1.5)", val)
			}
		}
		return "High Debt/Eq (>= 1.5)"
	}

	// 10. Cash Flow Quality
	if strings.Contains(r, "Cash Flow Quality") || strings.Contains(r, "Operating/Free Cash Flow") {
		return "Weak Cash Flow (CFO < 0.25 × PAT)"
	}

	// Clean fallback capped at 28 chars
	if len(r) > 28 {
		return r[:25] + "..."
	}
	return r
}

// classifyGate categorizes Stage-1 elimination reasons into Fixable vs Structural or Cleared.
func classifyGate(passedStage1 bool, reason string) (gateType string, cleanReason string) {
	if passedStage1 || reason == "" || strings.EqualFold(reason, "Stage-1 Qualified") || strings.Contains(reason, "Qualified") {
		return "[CLEARED]", "Stage-1 Qualified"
	}
	r := strings.ToLower(reason)
	if strings.Contains(r, "roce") || strings.Contains(r, "capital efficiency") || strings.Contains(r, "base duration") {
		return "[Fixable]", reason
	}
	return "[Structural]", reason
}

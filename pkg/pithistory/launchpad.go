package pithistory

import (
	"fmt"
	"math"
	"strings"
)

// Launchpad 9-tier state taxonomy constants
const (
	StateLaunchpadArmed        = "LAUNCHPAD-ARMED"
	StateLaunchpadArmedActive  = "ARMED-ACTIVE"
	StateLaunchpadArmedGuarded = "ARMED-GUARDED"
	StateCoilCompress          = "COIL-COMPRESS"
	StateStealthHigh           = "STEALTH-HIGH"
	StateStealthLow            = "STEALTH-LOW"
	StateBaseStrong            = "BASE-STRONG"
	StateMomLoose              = "MOM-LOOSE"
	StateVelocityPop           = "VELOCITY-POP"
	StateBaseAccum             = "BASE-ACCUM"
	StateUnformed              = "UNFORMED"
	StateQuarantine            = "QUARANTINE"
)

// LaunchpadMetrics encapsulates all kinematic and structural attributes
// required to evaluate a candidate's launchpad state and quarantine status.
type LaunchpadMetrics struct {
	Ticker           string
	Sector           string
	RawScore         float64
	EffectiveScore   float64
	RegimeMultiplier float64
	VCPRatio         float64
	DeliveryDelta    float64
	CompositeRS      float64
	ScoreCV          float64
	Delta1D          *float64
	Delta3D          *float64
	ST0              float64
	ST1              *float64
	ST2              *float64
	ST3              *float64
	IsDecliner       bool
	S1Passed         bool
}

// IsCandidateQuarantined evaluates whether a candidate should be placed in QUARANTINE.
// Canonical rules (v4.1.2):
// 1. 1D score drop <= -4.0pt unless Tight-Coil Guard holds (VCP <= 0.75, Deliv > 0, 1D drop > -10.0pt).
// 2. 3D score bleed <= -8.0pt unless Rebound Guard holds (1D >= +3.0pt, VCP <= 0.75, Deliv > 0).
// 3. Heavy institutional distribution outflow <= -8.0% (deliveryDelta <= -0.08).
func IsCandidateQuarantined(delta1D, delta3D *float64, vcpRatio, deliveryDelta float64) bool {
	// 3. Heavy delivery outflow
	if deliveryDelta <= -0.08 {
		return true
	}

	// 1. 1D score collapse
	if delta1D != nil && *delta1D <= -4.0 {
		isTightCoil := vcpRatio <= 0.75 && deliveryDelta > 0 && *delta1D > -10.0
		if !isTightCoil {
			return true
		}
	}

	// 2. 3D score bleed
	if delta3D != nil && *delta3D <= -8.0 {
		isRebound := delta1D != nil && *delta1D >= 3.0 && vcpRatio <= 0.75 && deliveryDelta > 0
		if !isRebound {
			return true
		}
	}

	return false
}

// SQLTrajectoryDatesCTE returns the canonical SQL CTE for resolving the 4-session trajectory dates:
// d_t0 (T0, rn=1), d_t1 (T-1, rn=2), d_t2 (T-2, rn=3), d_t3 (T-3, rn=4).
func SQLTrajectoryDatesCTE() string {
	return `WITH date_ranks AS (
    SELECT DISTINCT as_of_date
    FROM pit_candidate_scores
    WHERE index_name = ? AND method = ? AND as_of_date <= ?
    ORDER BY as_of_date DESC
    LIMIT 4
),
t_dates AS (
    SELECT 
        MAX(CASE WHEN rn = 1 THEN as_of_date END) AS d_t0,
        MAX(CASE WHEN rn = 2 THEN as_of_date END) AS d_t1,
        MAX(CASE WHEN rn = 3 THEN as_of_date END) AS d_t2,
        MAX(CASE WHEN rn = 4 THEN as_of_date END) AS d_t3
    FROM (SELECT as_of_date, ROW_NUMBER() OVER (ORDER BY as_of_date DESC) as rn FROM date_ranks)
)`
}

// SQLQuarantinePredicate returns the canonical SQL boolean condition that evaluates to TRUE when a candidate is quarantined.
func SQLQuarantinePredicate(d1Col, d3Col, vcpCol, delivCol string) string {
	return fmt.Sprintf(`(((%[1]s IS NOT NULL AND %[1]s <= -4.0 AND NOT (%[3]s <= 0.75 AND %[4]s > 0 AND %[1]s > -10.0)) OR (%[2]s IS NOT NULL AND %[2]s <= -8.0 AND NOT (%[1]s >= 3.0 AND %[3]s <= 0.75 AND %[4]s > 0))) OR (%[4]s IS NOT NULL AND %[4]s <= -0.08))`,
		d1Col, d3Col, vcpCol, delivCol)
}

// SQLNotQuarantinedPredicate returns the canonical SQL boolean condition that evaluates to TRUE when a candidate is NOT quarantined.
func SQLNotQuarantinedPredicate(d1Col, d3Col, vcpCol, delivCol string) string {
	return fmt.Sprintf(`NOT %s`, SQLQuarantinePredicate(d1Col, d3Col, vcpCol, delivCol))
}

// SQLQuarantineClause is an alias for SQLQuarantinePredicate to support alternative naming conventions.
func SQLQuarantineClause(d1Col, d3Col, vcpCol, delivCol string) string {
	return SQLQuarantinePredicate(d1Col, d3Col, vcpCol, delivCol)
}

// IsDefensiveSector returns true if the sector is defensive (e.g. Healthcare, Consumer Defensive).
func IsDefensiveSector(sector string) bool {
	s := strings.ToLower(strings.TrimSpace(sector))
	return strings.Contains(s, "health") || strings.Contains(s, "pharma") || strings.Contains(s, "defensive")
}

// SQLLaunchpadClassificationCase returns the canonical SQL CASE WHEN block that classifies a row into its launchpad_state.
func SQLLaunchpadClassificationCase(d1Col, d3Col, vcpCol, delivCol, compRSCol, scoreCVCol, st0Col, st1Col, st2Col string) string {
	return SQLLaunchpadClassificationCaseWithSector(d1Col, d3Col, vcpCol, delivCol, compRSCol, scoreCVCol, st0Col, st1Col, st2Col, "")
}

// SQLLaunchpadClassificationCaseWithSector returns the canonical SQL CASE WHEN block with sector-specific guards (e.g. defensive Healthcare confirmation).
func SQLLaunchpadClassificationCaseWithSector(d1Col, d3Col, vcpCol, delivCol, compRSCol, scoreCVCol, st0Col, st1Col, st2Col, sectorCol string) string {
	qPred := SQLQuarantinePredicate(d1Col, d3Col, vcpCol, delivCol)

	var armedCondition string
	if sectorCol != "" {
		armedCondition = fmt.Sprintf(`((
            -- Lane 1: Standard Coils (Strict VCP <= 0.60 & RS >= 20%%)
            (%[1]s <= 0.60 AND (
                ((LOWER(%[8]s) LIKE '%%health%%' OR LOWER(%[8]s) LIKE '%%pharma%%' OR LOWER(%[8]s) LIKE '%%defensive%%')
                 AND %[2]s >= 0.08 AND %[7]s >= 0.20)
                OR
                (NOT (LOWER(%[8]s) LIKE '%%health%%' OR LOWER(%[8]s) LIKE '%%pharma%%' OR LOWER(%[8]s) LIKE '%%defensive%%')
                 AND %[2]s >= 0.06 AND %[7]s >= 0.20)
            ))
            OR
            -- Lane 2: Heavy Institutional Delivery Compensatory (Deliv >= 10%%, VCP <= 0.65, RS >= 12%%)
            (%[2]s >= 0.10 AND %[1]s <= 0.65 AND %[7]s >= 0.12)
        ) AND ((%[3]s IS NOT NULL AND %[3]s >= 3.0) OR (%[4]s > %[5]s + 0.5 AND %[5]s > %[6]s + 0.5 AND %[5]s > 0 AND %[6]s > 0)))`,
			vcpCol, delivCol, d1Col, st0Col, st1Col, st2Col, compRSCol, sectorCol)
	} else {
		armedCondition = fmt.Sprintf(`((
            (%[1]s <= 0.60 AND %[2]s >= 0.06 AND %[7]s >= 0.20)
            OR
            (%[2]s >= 0.10 AND %[1]s <= 0.65 AND %[7]s >= 0.12)
        ) AND ((%[3]s IS NOT NULL AND %[3]s >= 3.0) OR (%[4]s > %[5]s + 0.5 AND %[5]s > %[6]s + 0.5 AND %[5]s > 0 AND %[6]s > 0)))`,
			vcpCol, delivCol, d1Col, st0Col, st1Col, st2Col, compRSCol)
	}

	return fmt.Sprintf(`CASE 
            WHEN %[1]s
                THEN 'QUARANTINE'
            WHEN %[2]s
                THEN 'LAUNCHPAD-ARMED'
            WHEN %[3]s <= 0.45 AND (%[4]s IS NULL OR ABS(%[4]s) <= 2.5)
                THEN 'COIL-COMPRESS'
            WHEN %[5]s >= 0.08 AND %[3]s <= 0.85 AND (%[4]s >= 0 OR %[4]s IS NULL)
                THEN CASE WHEN %[6]s <= 0.08 THEN 'STEALTH-HIGH' ELSE 'STEALTH-LOW' END
            WHEN %[7]s >= 0.30 AND %[3]s <= 0.85
                THEN 'BASE-STRONG'
            WHEN %[7]s >= 0.30 AND %[3]s > 0.85
                THEN 'MOM-LOOSE'
            WHEN %[4]s >= 4.0 AND (%[3]s > 0.85 OR %[5]s < 0.02)
                THEN 'VELOCITY-POP'
            WHEN %[3]s <= 0.85
                THEN 'BASE-ACCUM'
            ELSE 'UNFORMED'
        END`,
		qPred,
		armedCondition,
		vcpCol, d1Col, delivCol,
		scoreCVCol, compRSCol,
	)
}

// ClassifyLaunchpad evaluates the Launchpad 9-tier state in pure Go.
func ClassifyLaunchpad(m LaunchpadMetrics) string {
	if m.IsDecliner || IsCandidateQuarantined(m.Delta1D, m.Delta3D, m.VCPRatio, m.DeliveryDelta) {
		return StateQuarantine
	}

	// 1. LAUNCHPAD-ARMED: Two-Lane Quality Predicate
	// Lane 1 (Standard): VCP <= 0.60 & RS >= 20% & Deliv >= 6% (Defensive sectors Deliv >= 8%)
	// Lane 2 (Heavy Institutional Delivery Compensatory): Deliv >= 10% & VCP <= 0.65 & RS >= 12%
	hasRisingScore := false
	if m.ST1 != nil && m.ST2 != nil {
		if *m.ST1 > 0 && *m.ST2 > 0 && m.ST0 > *m.ST1+0.5 && *m.ST1 > *m.ST2+0.5 {
			hasRisingScore = true
		}
	}
	// Ghost velocity guard: requires S1Passed (or ST1 present and > 0)
	has1DVelocity := (m.S1Passed || (m.ST1 != nil && *m.ST1 > 0)) && m.Delta1D != nil && *m.Delta1D >= 3.0

	isDefensive := IsDefensiveSector(m.Sector)
	delivMin := 0.06
	if isDefensive {
		delivMin = 0.08
	}

	lane1Pass := m.VCPRatio <= 0.60 && m.DeliveryDelta >= delivMin && m.CompositeRS >= 0.20
	lane2Pass := m.DeliveryDelta >= 0.10 && m.VCPRatio <= 0.65 && m.CompositeRS >= 0.12

	if (lane1Pass || lane2Pass) && (has1DVelocity || hasRisingScore) {
		if m.RegimeMultiplier > 0 && m.RegimeMultiplier < 0.50 {
			return StateLaunchpadArmedGuarded
		}
		if m.RegimeMultiplier >= 0.50 {
			return StateLaunchpadArmedActive
		}
		return StateLaunchpadArmed
	}

	// 2. COIL-COMPRESS: VCP <= 0.45 & |1D Delta| <= 2.5
	if m.VCPRatio <= 0.45 && (m.Delta1D == nil || math.Abs(*m.Delta1D) <= 2.5) {
		return StateCoilCompress
	}

	// 3. STEALTH: Deliv >= +8.0% & VCP <= 0.85 & Delta1D >= 0
	if m.DeliveryDelta >= 0.08 && m.VCPRatio <= 0.85 && (m.Delta1D == nil || *m.Delta1D >= 0) {
		if m.ScoreCV <= 0.08 {
			return StateStealthHigh
		}
		return StateStealthLow
	}

	// 4. BASE-STRONG: Comp RS >= 0.30 & VCP <= 0.85
	if m.CompositeRS >= 0.30 && m.VCPRatio <= 0.85 {
		return StateBaseStrong
	}

	// 5. MOM-LOOSE: Comp RS >= 0.30 & VCP > 0.85
	if m.CompositeRS >= 0.30 && m.VCPRatio > 0.85 {
		return StateMomLoose
	}

	// 6. VELOCITY-POP: Delta1D >= 4.0 & (VCP > 0.85 or Deliv < 0.02)
	if m.Delta1D != nil && *m.Delta1D >= 4.0 && (m.VCPRatio > 0.85 || m.DeliveryDelta < 0.02) {
		return StateVelocityPop
	}

	// 7. BASE-ACCUM: VCP <= 0.85
	if m.VCPRatio <= 0.85 {
		return StateBaseAccum
	}

	return StateUnformed
}

package stockpicker

import (
	"fmt"
)

// QuarantineVerdict represents the status of a candidate under the Quarantine Sentry.
type QuarantineVerdict string

const (
	VerdictClear        QuarantineVerdict = "CLEAR"
	VerdictQuarantined  QuarantineVerdict = "QUARANTINED"
	VerdictUnverifiable QuarantineVerdict = "UNVERIFIABLE"
)

// QuarantineStatus contains the detailed attribution for a candidate's quarantine evaluation.
type QuarantineStatus struct {
	Verdict        QuarantineVerdict `json:"verdict"`
	Reason         string            `json:"reason,omitempty"`
	DeltaPreMult1D float64           `json:"delta_pre_mult_1d"`
	DeltaPreMult3D float64           `json:"delta_pre_mult_3d"`
	IsTierStep     bool              `json:"is_tier_step"`
}

// EvaluateQuarantineDeltas evaluates canonical quarantine rules on explicit score deltas.
// 1. Heavy institutional distribution outflow <= -8.0% (deliveryDelta <= -0.08).
// 2. 1D score drop <= -4.0pt unless Tight-Coil Guard holds (VCP <= 0.75, Deliv > 0, 1D drop > -10.0pt).
// 3. 3D score bleed <= -8.0pt unless Rebound Guard holds (1D >= +3.0pt, VCP <= 0.75, Deliv > 0).
func EvaluateQuarantineDeltas(delta1D, delta3D *float64, vcpRatio, deliveryDelta float64) bool {
	// 1. Heavy delivery outflow
	if deliveryDelta <= -0.08 {
		return true
	}

	// 2. 1D score collapse
	if delta1D != nil && *delta1D <= -4.0 {
		isTightCoil := vcpRatio <= 0.75 && deliveryDelta > 0 && *delta1D > -10.0
		if !isTightCoil {
			return true
		}
	}

	// 3. 3D score bleed
	if delta3D != nil && *delta3D <= -8.0 {
		isRebound := delta1D != nil && *delta1D >= 3.0 && vcpRatio <= 0.75 && deliveryDelta > 0
		if !isRebound {
			return true
		}
	}

	return false
}

// IsCandidateQuarantined evaluates spot delivery flight, 1D factor drop, and 3D factor bleed
// against historical pre-multiplier scores across tradingCalendarDesc.
func IsCandidateQuarantined(
	currentPreMultScore float64,
	delivDelta float64,
	tradingCalendarDesc []string, // Ordered newest to oldest: [T0, T-1, T-2, T-3, ...]
	preMultHistory map[string]float64, // Keyed by "YYYY-MM-DD"
	vcpRatio float64,
	baseMultT0 float64,
	baseMultT1 float64,
) QuarantineStatus {
	var status QuarantineStatus

	// 1. Independent Delivery-Flight Trigger (D0 <= -8.0%)
	if delivDelta <= -0.08 {
		status.Verdict = VerdictQuarantined
		status.Reason = fmt.Sprintf("DELIVERY_FLIGHT (D0: %.1f%% <= -8.0%%)", delivDelta*100)
		return status
	}

	if baseMultT0 < baseMultT1 {
		status.IsTierStep = true
	}

	if len(tradingCalendarDesc) < 2 {
		status.Verdict = VerdictUnverifiable
		status.Reason = "INSUFFICIENT-CALENDAR-HISTORY"
		return status
	}

	tMinus1Date := tradingCalendarDesc[1]
	scoreT1, hasT1 := preMultHistory[tMinus1Date]
	if !hasT1 {
		status.Verdict = VerdictUnverifiable
		status.Reason = "MISSING-T1-PREMULT-SCORE"
		return status
	}
	status.DeltaPreMult1D = currentPreMultScore - scoreT1

	// 2. Evaluate 1D Factor Drop Trigger (<= -4.0 pt)
	if status.DeltaPreMult1D <= -4.0 {
		isExempt := status.DeltaPreMult1D > -10.0 && vcpRatio <= 0.75 && delivDelta > 0.0
		if !isExempt {
			status.Verdict = VerdictQuarantined
			status.Reason = fmt.Sprintf("FACTOR_DROP_1D (%.1f pt <= -4.0 pt)", status.DeltaPreMult1D)
			return status
		}
	}

	// 3. Evaluate 3D Factor Bleed Trigger (<= -8.0 pt)
	if len(tradingCalendarDesc) < 4 {
		status.Verdict = VerdictClear
		return status
	}
	tMinus3Date := tradingCalendarDesc[3]
	scoreT3, hasT3 := preMultHistory[tMinus3Date]
	if !hasT3 {
		status.Verdict = VerdictClear
		return status
	}
	status.DeltaPreMult3D = currentPreMultScore - scoreT3

	if status.DeltaPreMult3D <= -8.0 {
		isExempt := (currentPreMultScore-scoreT1) >= 3.0 && vcpRatio <= 0.75 && delivDelta > 0.0
		if !isExempt {
			status.Verdict = VerdictQuarantined
			status.Reason = fmt.Sprintf("FACTOR_BLEED_3D (%.1f pt <= -8.0 pt)", status.DeltaPreMult3D)
			return status
		}
	}

	status.Verdict = VerdictClear
	return status
}

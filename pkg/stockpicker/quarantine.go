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

// EvaluateQuarantineDeltas evaluates canonical quarantine rules.
// Sole trigger: heavy institutional distribution outflow <= -8.0% (deliveryDelta <= -0.08).
func EvaluateQuarantineDeltas(delta1D, delta3D *float64, vcpRatio, deliveryDelta float64) bool {
	return deliveryDelta <= -0.08
}

// IsCandidateQuarantined evaluates spot institutional delivery flight (DelivΔ <= -8.0%)
// and populates trailing pre-multiplier score deltas for attribution.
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

	if baseMultT0 < baseMultT1 {
		status.IsTierStep = true
	}

	if len(tradingCalendarDesc) >= 2 {
		if scoreT1, hasT1 := preMultHistory[tradingCalendarDesc[1]]; hasT1 {
			status.DeltaPreMult1D = currentPreMultScore - scoreT1
		}
	}
	if len(tradingCalendarDesc) >= 4 {
		if scoreT3, hasT3 := preMultHistory[tradingCalendarDesc[3]]; hasT3 {
			status.DeltaPreMult3D = currentPreMultScore - scoreT3
		}
	}

	// Sole Quarantine Trigger: Institutional Delivery Flight (D0 <= -8.0%)
	if delivDelta <= -0.08 {
		status.Verdict = VerdictQuarantined
		status.Reason = fmt.Sprintf("DELIVERY_FLIGHT (D0: %.1f%% <= -8.0%%)", delivDelta*100)
		return status
	}

	status.Verdict = VerdictClear
	return status
}

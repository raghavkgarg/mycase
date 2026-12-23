package pithistory

import "testing"

func TestIsMissingFundamentalOrFetchFail_ROCEFetchGap(t *testing.T) {
	cases := []struct {
		name string
		cand paperCandScore
		want bool
	}{
		{
			name: "missing ROCE data holds open position",
			cand: paperCandScore{PassedStage1: false, RejectionReason: "Missing ROCE Data (fetch gap)"},
			want: true,
		},
		{
			name: "genuine low ROCE exits open position",
			cand: paperCandScore{PassedStage1: false, RejectionReason: "Low Capital Efficiency (ROCE < 12.0%)"},
			want: false,
		},
		{
			name: "data fetch failed flag holds open position",
			cand: paperCandScore{PassedStage1: false, DataFetchFailed: true},
			want: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isMissingFundamentalOrFetchFail(tc.cand); got != tc.want {
				t.Fatalf("isMissingFundamentalOrFetchFail(%+v) = %v, want %v", tc.cand, got, tc.want)
			}
		})
	}
}

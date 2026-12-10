package style

import (
	"strings"
	"testing"
)

// Each tier takes the published gauge's color, so no two tiers a reviewer emits today look alike. not-high draws as
// low does, as their gauges do.
func TestRiskToneMatchesTheGauge(t *testing.T) {
	s := reviewStyle(t, true, nil)
	paint := map[string]string{}
	for _, tier := range []string{"high", "medium", "low", "not-high", "unknown"} {
		got := s.RiskTone(tier).Render(tier)
		paint[tier] = strings.TrimSuffix(got, tier+"\x1b[m")
		if !strings.Contains(got, tier) {
			t.Fatalf("%s: %q", tier, got)
		}
	}
	distinct := []string{"high", "medium", "low", "unknown"}
	for i, a := range distinct {
		for _, b := range distinct[i+1:] {
			if paint[a] == paint[b] {
				t.Fatalf("%s and %s share a color: %q", a, b, paint)
			}
		}
	}
	if paint["not-high"] != paint["low"] {
		t.Fatalf("not-high and low differ: %q", paint)
	}
	if paint["medium"] != strings.TrimSuffix(s.Warn.Render("medium"), "medium\x1b[m") {
		t.Fatalf("medium is not the warning tone: %q", paint["medium"])
	}
}

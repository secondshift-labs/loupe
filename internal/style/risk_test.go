package style

import (
	"strings"
	"testing"
)

// Each tier takes the published gauge's color, so no two tiers look alike.
func TestRiskToneMatchesTheGauge(t *testing.T) {
	s := reviewStyle(t, true, nil)
	tiers := []string{"high", "medium", "low", "unknown"}
	paint := map[string]string{}
	for _, tier := range tiers {
		got := s.RiskTone(tier).Render(tier)
		paint[tier] = strings.TrimSuffix(got, tier+"\x1b[m")
		if !strings.Contains(got, tier) {
			t.Fatalf("%s: %q", tier, got)
		}
	}
	for i, a := range tiers {
		for _, b := range tiers[i+1:] {
			if paint[a] == paint[b] {
				t.Fatalf("%s and %s share a color: %q", a, b, paint)
			}
		}
	}
	if paint["medium"] != strings.TrimSuffix(s.Warn.Render("medium"), "medium\x1b[m") {
		t.Fatalf("medium is not the warning tone: %q", paint["medium"])
	}
}

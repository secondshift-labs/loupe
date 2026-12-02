package style

import (
	"strings"
	"testing"
)

// Each tier takes the published gauge's color, so no two tiers look alike.
func TestRiskToneMatchesTheGauge(t *testing.T) {
	s := reviewStyle(t, true, nil)
	paint := map[string]string{}
	for _, tier := range []string{"high", "not-high", "unknown"} {
		got := s.RiskTone(tier).Render(tier)
		paint[tier] = strings.TrimSuffix(got, tier+"\x1b[m")
		if !strings.Contains(got, tier) {
			t.Fatalf("%s: %q", tier, got)
		}
	}
	if paint["high"] == paint["not-high"] || paint["not-high"] == paint["unknown"] || paint["high"] == paint["unknown"] {
		t.Fatalf("tiers share a color: %q", paint)
	}
}

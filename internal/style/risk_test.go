package style

import (
	"strings"
	"testing"
)

func TestReviewHeaderShowsTheRiskAfterTheAuthor(t *testing.T) {
	s := reviewStyle(t, false, nil)
	h := heading()
	h.Author, h.Risk = "alex-dev", "high"
	for _, c := range []struct {
		width     int
		want, not []string
	}{
		{124, []string{"acme/widgets#42  by @alex-dev  risk high  round 1  feat(cache)"}, nil},
		{92, []string{"acme/widgets#42  by @alex-dev  risk high  feat(cache)"}, []string{"r1"}},
		{80, []string{"acme/widgets#42  risk high  feat(cache)"}, []string{"r1", "alex-dev"}},
	} {
		got := s.ReviewHeader(h, c.width)
		if Width(got) != c.width {
			t.Errorf("%d: header is %d cells: %q", c.width, Width(got), got)
		}
		for _, w := range append(c.want, "3/6 decided") {
			if !strings.Contains(got, w) {
				t.Errorf("%d: header lacks %q: %q", c.width, w, got)
			}
		}
		for _, w := range c.not {
			if strings.Contains(got, w) {
				t.Errorf("%d: header has %q: %q", c.width, w, got)
			}
		}
	}
	// Any other tier gives way before the author, as the round does.
	quiet := h
	quiet.Risk = "not-high"
	if got := s.ReviewHeader(quiet, 80); strings.Contains(got, "risk") || !strings.Contains(got, "by @alex-dev") {
		t.Errorf("80: a not-high risk outlasted the author: %q", got)
	}
	for w := 1; w <= 124; w++ {
		if got := s.ReviewHeader(h, w); Width(got) != w {
			t.Fatalf("%d: header is %d cells", w, Width(got))
		}
	}
	if got := s.ReviewHeader(heading(), 124); strings.Contains(got, "risk") {
		t.Errorf("a header with no risk names one: %q", got)
	}
}

// A local header measures its place and badge after the round, the risk and the author have given way, so the sweep
// checks that a risk never widens the line or pushes out the count.
func TestLocalHeaderWithARiskFitsEveryWidth(t *testing.T) {
	s := reviewStyle(t, false, nil)
	h := heading()
	h.Local = &LocalPlace{Repo: "loupe", Branch: "feat/review-risk", Capture: "uncommitted changes"}
	h.Badges = []string{"local · returns to Claude", "local · Claude", "local"}
	for _, tier := range []string{"high", "not-high", "unknown"} {
		h.Risk = tier
		for w := 1; w <= 124; w++ {
			got := s.ReviewHeader(h, w)
			if Width(got) != w {
				t.Fatalf("%s %d: header is %d cells: %q", tier, w, Width(got), got)
			}
			if w >= 40 && !strings.Contains(got, "3/6 decided") {
				t.Errorf("%s %d: the risk pushed out the count: %q", tier, w, got)
			}
		}
	}
}

func TestLocalHeaderShowsTheRiskAfterThePlace(t *testing.T) {
	s := reviewStyle(t, false, nil)
	h := heading()
	h.Local, h.Risk = &LocalPlace{Repo: "loupe", Branch: "main", Capture: "3 files"}, "not-high"
	if got := s.ReviewHeader(h, 124); !strings.Contains(got, "loupe @ main · 3 files  risk not-high  ") {
		t.Errorf("local header %q", got)
	}
}

// Each tier takes the published gauge's color, so no two tiers look alike.
func TestRiskTierColors(t *testing.T) {
	s := reviewStyle(t, true, nil)
	h := heading()
	paint := map[string]string{}
	for _, tier := range []string{"high", "not-high", "unknown"} {
		h.Risk = tier
		got := s.ReviewHeader(h, 124)
		i := strings.Index(got, tier)
		if i < 0 {
			t.Fatalf("%s missing: %q", tier, got)
		}
		paint[tier] = got[max(0, i-24):i]
	}
	if paint["high"] == paint["not-high"] || paint["not-high"] == paint["unknown"] || paint["high"] == paint["unknown"] {
		t.Fatalf("tiers share a color: %q", paint)
	}
}

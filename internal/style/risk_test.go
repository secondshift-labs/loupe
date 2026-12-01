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

func TestLocalHeaderShowsTheRiskAfterThePlace(t *testing.T) {
	s := reviewStyle(t, false, nil)
	h := heading()
	h.Local, h.Risk = &LocalPlace{Repo: "loupe", Branch: "main", Capture: "3 files"}, "not-high"
	if got := s.ReviewHeader(h, 124); !strings.Contains(got, "loupe @ main · 3 files  risk not-high  ") {
		t.Errorf("local header %q", got)
	}
}

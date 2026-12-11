package style

import (
	"bytes"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/colorprofile"

	"github.com/secondshift-labs/loupe/internal/severity"
)

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestNoColorEmitsNoEscapesInEveryTier(t *testing.T) {
	for _, tier := range Tiers {
		s := New(&bytes.Buffer{}, env(map[string]string{"NO_COLOR": "1", "LANG": "en_US.UTF-8", IconsEnv: tier}))
		if s.Color {
			t.Fatalf("%s: NO_COLOR must disable color", tier)
		}
		g := s.Glyphs
		out := strings.Join([]string{
			s.Brand(), s.Heading("findings"), s.Of(Good).Render(g.Accepted + " accepted"),
			strings.Join(s.KeyGroups([]KeyGroup{{{Key: "j", Verb: "move"}}, {{Key: "q", Verb: "quit"}}}, 40), "\n"),
			strings.Join(s.Pane(Pane{Width: 40, Height: 3, Titles: PaneTitles{TopLeft: "Summary"}}), "\n"), s.ReviewHeader(ReviewHeading{Ref: "o/r#1"}, 40), s.Readiness(true, 0, 0),
			s.Rule(40, "src/cli.ts:598", "f whole file"),
			strings.Join(s.Counts(1, 2, 0, 0, 0, 80), "\n"), s.Readiness(false, 2, 0), g.Label("issue"),
		}, "\n")
		if strings.Contains(out, "\x1b") {
			t.Fatalf("%s: escape sequence emitted without color:\n%q", tier, out)
		}
		if !strings.Contains(out, "2 pending") || !strings.Contains(out, "ready to publish") || !strings.Contains(out, "loupe") {
			t.Fatalf("%s: plain fallbacks missing:\n%s", tier, out)
		}
	}
}

func TestNonTerminalWriterEmitsNoEscapes(t *testing.T) {
	s := New(&bytes.Buffer{}, env(map[string]string{}))
	if s.Color {
		t.Fatal("a buffer is not a terminal; color must be off")
	}
	if got := s.Bold.Render("x"); got != "x" {
		t.Fatalf("bold on a buffer rendered %q", got)
	}
}

func TestTierSelection(t *testing.T) {
	cases := []struct {
		env  map[string]string
		want Tier
	}{
		{map[string]string{"LANG": "en_US.UTF-8"}, Unicode},
		{map[string]string{"LANG": "en_US.UTF-8", IconsEnv: "unicode"}, Unicode},
		{map[string]string{"LANG": "en_US.UTF-8", IconsEnv: "ASCII"}, ASCII},
		{map[string]string{"LANG": "en_US.UTF-8", IconsEnv: "nerd"}, Nerd},
		{map[string]string{"LANG": "en_US.UTF-8", IconsEnv: "NERD"}, Nerd},
		{map[string]string{"LANG": "en_US.UTF-8", IconsEnv: "emoji"}, Unicode},
		{map[string]string{"LC_ALL": "C", "LANG": "en_US.UTF-8"}, ASCII},
		{map[string]string{"LC_ALL": "C", "LANG": "en_US.UTF-8", IconsEnv: "nerd"}, ASCII},
		{map[string]string{"LC_CTYPE": "en_US.utf8", "LANG": "C"}, Unicode},
		{map[string]string{"LC_CTYPE": "C.utf8"}, Unicode},
		{map[string]string{"LC_ALL": "de_DE.Utf-8", "LC_CTYPE": "C"}, Unicode},
		{map[string]string{"LC_CTYPE": "POSIX", "LANG": "en_US.UTF-8"}, ASCII},
		{map[string]string{"LC_ALL": "", "LC_CTYPE": "en_US.UTF-8", "LANG": "C"}, Unicode},
		{map[string]string{"LANG": "C"}, ASCII},
		{map[string]string{}, ASCII},
	}
	for _, c := range cases {
		if got := Glyphs(env(c.env)).Tier; got != c.want {
			t.Errorf("%v: tier %v, want %v", c.env, got, c.want)
		}
	}
	if g := Glyphs(env(map[string]string{})); g.Sep != "-" || g.Left != "left" || g.Right != "right" || g.Up != "up" || g.Down != "down" {
		t.Errorf("ASCII separators and arrow names %+v", g)
	}
	if got := Glyphs(env(map[string]string{"LANG": "C.UTF-8", IconsEnv: "unicode"})).Accepted; got != "✓" {
		t.Errorf("unicode accepted %q", got)
	}
	if err := ValidateEnv(env(map[string]string{IconsEnv: "emoji"})); err == nil || !strings.Contains(err.Error(), "ascii, unicode, nerd") {
		t.Errorf("ValidateEnv emoji: %v", err)
	}
	if err := ValidateEnv(env(map[string]string{IconsEnv: "Unicode"})); err != nil {
		t.Errorf("ValidateEnv Unicode: %v", err)
	}
}

// Column math assumes every icon is one cell wide, so a glyph the width library measures otherwise breaks every row.
func TestNerdGlyphsAreOneCell(t *testing.T) {
	g := nerdGlyphs
	icons := map[string]string{
		"Accepted": g.Accepted, "Pending": g.Pending, "Excluded": g.Excluded, "Withdrawn": g.Withdrawn,
		"Blocking": g.Blocking, "Note": g.Note, "Update": g.Update, "Reply": g.Reply, "Cursor": g.Cursor,
		"File": g.File, "General": g.General, "PR": g.PR, "Fix": g.Fix,
		"Error": g.Error, "Published": g.Published, "Canceled": g.Canceled, "Help": g.Help,
		"issue": g.Label("issue"), "suggestion": g.Label("suggestion"),
		"question": g.Label("question"), "nitpick": g.Label("nitpick"),
	}
	for name, icon := range icons {
		if icon == "" {
			t.Errorf("%s: no nerd glyph", name)
			continue
		}
		if r := []rune(icon); len(r) != 1 || r[0] < 0xE000 || r[0] > 0xF8FF {
			t.Errorf("%s: %q is not one private-use rune", name, icon)
		}
		if w := Width(icon); w != 1 {
			t.Errorf("%s: %q measures %d cells", name, icon, w)
		}
	}
	if unicodeGlyphs.Label("issue") != "" || asciiGlyphs.Label("issue") != "" {
		t.Error("label icons belong to the nerd tier only")
	}
}

// No tier carries a Powerline divider, and the ASCII tier prints no arrow characters.
func TestNoTierCarriesPowerlineOrASCIIArrows(t *testing.T) {
	for _, g := range []GlyphSet{nerdGlyphs, unicodeGlyphs, asciiGlyphs} {
		all := fmt.Sprintf("%+v", g)
		if strings.ContainsAny(all, "\ue0b0\ue0b1\ue0b2\ue0b3") {
			t.Errorf("tier %v carries a powerline divider: %s", g.Tier, all)
		}
		if g.Tier == ASCII && strings.ContainsAny(all, "←→↑↓·◆") {
			t.Errorf("ASCII tier carries a non-ASCII character: %s", all)
		}
	}
}

func TestReadinessNamesTheRemainder(t *testing.T) {
	s := New(&bytes.Buffer{}, env(map[string]string{"NO_COLOR": "1", "LANG": "en_US.UTF-8"}))
	for _, c := range []struct {
		ready             bool
		pending, openNote int
		want              string
	}{
		{true, 0, 0, "ready to publish"},
		{false, 2, 0, "2 pending"},
		{false, 0, 1, "1 open note"},
		{false, 3, 2, "3 pending · 2 open notes"},
	} {
		if got := s.Readiness(c.ready, c.pending, c.openNote); got != c.want {
			t.Errorf("Readiness(%v, %d, %d) = %q, want %q", c.ready, c.pending, c.openNote, got, c.want)
		}
	}
	a := New(&bytes.Buffer{}, env(map[string]string{"NO_COLOR": "1", "LANG": "C"}))
	if got := a.Readiness(false, 1, 1); got != "1 pending - 1 open note" {
		t.Errorf("ASCII readiness %q", got)
	}
}

func TestTruncateBothEnds(t *testing.T) {
	s := New(&bytes.Buffer{}, env(map[string]string{"NO_COLOR": "1", "LANG": "en_US.UTF-8"}))
	if got := s.TruncRight("abcdefghij", 5); got != "abcd…" {
		t.Errorf("TruncRight %q", got)
	}
	if got := s.TruncLeft("adapters/pi/skills/post-review/SKILL.md:10", 14); got != "…w/SKILL.md:10" || Width(got) != 14 {
		t.Errorf("TruncLeft %q (width %d)", got, Width(got))
	}
	if got := s.TruncLeft("short", 14); got != "short" {
		t.Errorf("TruncLeft kept %q", got)
	}
	s = New(&bytes.Buffer{}, env(map[string]string{"NO_COLOR": "1", "LANG": "C"}))
	if got := s.TruncRight("abcdefghij", 6); got != "abc..." {
		t.Errorf("ASCII TruncRight %q", got)
	}
}

func TestWrapIndentsEveryLine(t *testing.T) {
	s := New(&bytes.Buffer{}, env(map[string]string{"NO_COLOR": "1"}))
	got := s.Wrap("one two three four five six seven eight nine ten", 20, "  ")
	for _, l := range strings.Split(got, "\n") {
		if !strings.HasPrefix(l, "  ") || Width(l) > 20 {
			t.Fatalf("line %q", l)
		}
	}
	if !strings.Contains(s.Wrap("a\n\nb", 20, ""), "\n\n") {
		t.Fatal("paragraph break lost")
	}
	got = s.Wrap("see adapters/pi/skills/post-review/SKILL.md:10 and gadfly-review-local now", 44, "")
	if strings.Contains(got, "-\n") {
		t.Fatalf("wrapped at a hyphen:\n%s", got)
	}
	if strings.Contains(got, "‑") {
		t.Fatal("placeholder leaked")
	}
}

func TestCountsGiveWay(t *testing.T) {
	s := New(&bytes.Buffer{}, env(map[string]string{"NO_COLOR": "1", "LANG": "C"}))
	full := "+ 2 accepted   . 3 pending   x 0 excluded   - 0 withdrawn   ~ 1 open note"
	if got := s.Counts(2, 3, 0, 0, 1, Width(full)); len(got) != 1 || got[0] != full {
		t.Errorf("full counts %q", got)
	}
	tight := "+ 2 accepted  . 3 pending  ~ 1 open note"
	if got := s.Counts(2, 3, 0, 0, 1, Width(full)-1); len(got) != 1 || got[0] != tight {
		t.Errorf("tight counts %q", got)
	}
	split := s.Counts(2, 3, 1, 1, 2, 30)
	if len(split) != 2 || split[0] != "+ 2 accepted  . 3 pending  x 1 excluded" || split[1] != "- 1 withdrawn  ~ 2 open notes" {
		t.Errorf("split counts %q", split)
	}
}

func TestHeadingIsSentenceCase(t *testing.T) {
	s := New(&bytes.Buffer{}, env(map[string]string{"NO_COLOR": "1", "LANG": "C"}))
	if got := s.Heading("send-back loop"); got != "Send-back loop" {
		t.Errorf("heading %q", got)
	}
}

func TestRelative(t *testing.T) {
	now := time.Date(2026, 9, 14, 12, 0, 0, 0, time.UTC)
	cases := map[time.Duration]string{30 * time.Second: "just now", 5 * time.Minute: "5m ago", 3 * time.Hour: "3h ago", 30 * time.Hour: "30h ago", 5 * 24 * time.Hour: "5d ago"}
	for d, want := range cases {
		if got := Relative(now.Add(-d), now); got != want {
			t.Errorf("%v: %q, want %q", d, got, want)
		}
	}
	if got := Relative(now.Add(-100*24*time.Hour), now); got != "2026-06-06" {
		t.Errorf("old: %q", got)
	}
}

func TestWrapBreaksTokensWiderThanTheLimit(t *testing.T) {
	s := New(&bytes.Buffer{}, env(map[string]string{"NO_COLOR": "1"}))
	url := "https://github.com/o/r/pull/1/files#diff-" + strings.Repeat("ab", 40)
	for _, l := range strings.Split(s.Wrap("see "+url+" now", 40, ""), "\n") {
		if Width(l) > 40 {
			t.Fatalf("line wider than 40: %q", l)
		}
	}
	if got := s.Wrap("keep  as is", 40, ""); got != "keep  as is" {
		t.Fatalf("private-use character altered: %q", got)
	}
}

// The four severity words must be four distinguishable colors, not four roles that collapse onto two.
func TestSeverityRampIsFourDistinctColors(t *testing.T) {
	s := New(io.Discard, func(string) string { return "" })
	s.SetColorProfile(colorprofile.TrueColor)
	seen := map[string]string{}
	for _, word := range severity.Order {
		seen[s.Of(Severity(word)).Render("x")] = word
	}
	if len(seen) != len(severity.Order) {
		t.Errorf("the severity ramp paints %d colors for %d words: %v", len(seen), len(severity.Order), seen)
	}
	if got := Severity("P2"); got != Dim {
		t.Errorf("Severity(%q) = %v, want Dim", "P2", got)
	}
}

// severityKinds is parallel to severity.Order by hand. If a word is ever added to one and not the other, this is
// where it lands, rather than as an out-of-range panic inside whichever package happened to paint first.
func TestSeverityRampCoversEveryWord(t *testing.T) {
	if len(severityKinds) != len(severity.Order) {
		t.Fatalf("severityKinds has %d entries, severity.Order has %d: give the new word a Kind",
			len(severityKinds), len(severity.Order))
	}
}

func TestLinkWrapsOnlyASafeURLAndOnlyWithColor(t *testing.T) {
	const url = "https://github.com/acme/widgets/pull/42#pullrequestreview-7"
	colored := New(io.Discard, env(map[string]string{"LANG": "C"}))
	colored.Color = true
	if got, want := colored.Link(url, "the review"), "\x1b]8;;"+url+"\x07the review\x1b]8;;\x07"; got != want {
		t.Errorf("Link = %q, want %q", got, want)
	}
	for _, unsafe := range []string{"github.com/o/r", "javascript:alert(1)", "https://github.com/o/r/\x1b]8;;evil\x07", "https://github.com/o/r/\x7f", "https://github.com/o/r/\u202e", "https://github.com/o/r/ x"} {
		if got := colored.Link(unsafe, "text"); got != "text" {
			t.Errorf("Link(%q) = %q, want the text alone", unsafe, got)
		}
	}
	plain := New(io.Discard, env(map[string]string{"NO_COLOR": "1", "LANG": "C"}))
	if got := plain.Link(url, "the review"); got != "the review" {
		t.Errorf("NO_COLOR Link = %q, want no escape", got)
	}
}

func TestNoColorValuesOverrideForcedColor(t *testing.T) {
	for _, value := range []string{"1", "true", "yes", "0", "false"} {
		s := New(io.Discard, env(map[string]string{"NO_COLOR": value, "CLICOLOR_FORCE": "1", "TERM": "xterm-256color"}))
		if s.Color || s.Emphasis(s.Bad).Render("error:") != "error:" {
			t.Errorf("NO_COLOR=%q retained styling", value)
		}
	}
}

func TestBackgroundSelectsOnePalette(t *testing.T) {
	s := New(io.Discard, env(map[string]string{"COLORFGBG": "0;15"}))
	s.SetColorProfile(colorprofile.TrueColor)
	light := s.Bad.Render("x")
	s.SetDarkBackground(true)
	dark := s.Bad.Render("x")
	if !strings.Contains(light, "210;15;56") || !strings.Contains(dark, "243;139;168") {
		t.Fatalf("palette: light %q, dark %q", light, dark)
	}
	s.SetColorProfile(colorprofile.ANSI)
	if got := s.Bad.Render("x"); !strings.Contains(got, "95m") {
		t.Fatalf("ANSI critical color: %q", got)
	}
	// On a light background below true color, Bad is red: black would read as plain text, not as an error.
	s.SetDarkBackground(false)
	if got := s.Bad.Render("x"); !strings.Contains(got, "\x1b[31m") {
		t.Errorf("light ANSI critical color: %q", got)
	}
	s.SetColorProfile(colorprofile.ANSI256)
	if got := s.Bad.Render("x"); !strings.Contains(got, "38;5;160m") {
		t.Errorf("light 256-color critical color: %q", got)
	}
}

func TestTruncatesToNothingAtZeroWidth(t *testing.T) {
	s := New(&bytes.Buffer{}, env(map[string]string{"NO_COLOR": "1", "LANG": "en_US.UTF-8"}))
	if got := s.TruncRight("abc", 0); got != "" {
		t.Errorf("TruncRight at 0 = %q", got)
	}
	if got := s.TruncLeft("abc", -1); got != "" {
		t.Errorf("TruncLeft below 0 = %q", got)
	}
}

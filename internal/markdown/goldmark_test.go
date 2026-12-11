package markdown

import (
	"strings"
	"testing"

	"github.com/secondshift-labs/loupe/internal/refusal"
)

// Each input hides from the line scanner what goldmark, following CommonMark, reads as raw HTML or an open fence.
var hiddenFromTheScanner = []struct {
	name string
	text string
	rule string
	line int
}{
	{"backtick in an autolink", "see <https://github.com/o/r/`> </details> `", "depth", 1},
	{"backtick in a link destination", "see [a](x`) </details> `", "depth", 1},
	{"backtick in a link title", "see [a](x \"`\") </details> `", "depth", 1},
	{"fence indented by a non-breaking space", " ```\n</details>\n```", "depth", 2},
	{"fence indented by an ideographic space", "　```\n<!--\n```", "html", 2},
	{"fence in a list item ended by a lazy line", "- a\n\n  ```\nx\n</details>\n```", "depth", 5},
	{"fence left open where the scanner closes it", "- a\n\n  ```\nx\n```", "fence", 5},
	{"pre block behind a hidden fence", "\u00a0```\n<pre>\n```", "html", 2},
	{"details left open behind a hidden fence", "\u00a0```\n<details>\n<summary>x</summary>\n```", "depth", 2},
	{"details with an attribute behind a hidden fence", "\u00a0```\n<details class=x>\n<summary>x</summary>\n\nb\n\n</details>\n```", "html", 2},
	{"summary with an attribute behind a hidden fence", "\u00a0```\n<details>\n<summary title=x>x</summary>\n\nb\n\n</details>\n```", "html", 3},
}

func TestCheckRefusesHTMLThatGoldmarkReads(t *testing.T) {
	for _, c := range hiddenFromTheScanner {
		t.Run(c.name, func(t *testing.T) {
			r, ok := refusal.As(Check(c.text, Body, fix))
			if !ok {
				t.Fatalf("Check accepted %q", c.text)
			}
			if r.Code != refusal.Markdown || r.Details["rule"] != c.rule || r.Details["line"] != c.line || r.Details["field"] != "body" {
				t.Fatalf("details %v, want rule %s line %d (message %q)", r.Details, c.rule, c.line, r.Message)
			}
		})
	}
}

// Whatever Check accepts as a body MUST stay one disclosure once the renderer wraps it.
func FuzzCheckKeepsTheWrapperBalanced(f *testing.F) {
	for _, c := range hiddenFromTheScanner {
		f.Add(c.text)
	}
	f.Add("<details>\n<summary>x</summary>\n\nbody\n\n</details>\n")
	f.Add("text with `</details>` in a code span\n")
	f.Fuzz(func(t *testing.T, text string) {
		if Check(text, Body, fix) != nil {
			return
		}
		wrapped := wrapOpen + strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(text) + wrapClose
		if err := OneDisclosure(wrapped); err != nil {
			t.Fatalf("Check accepted %q, which renders as %v", text, err)
		}
	})
}

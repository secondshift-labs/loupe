package markdown

import (
	"regexp"
	"strings"
)

// The wrapper stands for the <details> the renderer puts around a field, so a fence that goldmark leaves open shows as
// the close it swallows.
const (
	wrapOpen      = "<details>\n<summary>x</summary>\n\n"
	wrapOpenLines = 3
	wrapClose     = "\n\n</details>\n"
)

var summaryTag = regexp.MustCompile(`(?i)^</?summary(\s|/|>|$)`)

// parsed reads text inside the wrapper as goldmark does, and refuses raw HTML that the line scanner did not see. The
// two read CommonMark differently in places, such as a backtick in a link destination or a fence indented by a
// non-ASCII space, and GitHub renders what a parser reads.
func (s *scanner) parsed(text string) error {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	source := wrapOpen + text + wrapClose
	pieces := rawHTML([]byte(source))
	closeAt := len(wrapOpen) + len(text) + 2
	last := strings.Count(text, "\n") + 1
	lineOf := func(offset, before int) int {
		return min(max(strings.Count(source[:offset], "\n")+1-wrapOpenLines-before, 1), last)
	}
	var openers []int
	closed := false
	for _, p := range pieces {
		if !p.raw {
			continue
		}
		for i := 0; i < len(p.text); i++ {
			if p.text[i] != '<' {
				continue
			}
			rest, at := p.text[i:], p.offset+i
			tag := detailsTag.FindString(rest)
			switch {
			case (tag != "" || summaryTag.MatchString(rest)) && !allowedTag(rest):
				reason, _ := htmlAt(rest)
				return s.refuse(ruleHTML, lineOf(at, 0), reason)
			case tag != "" && rest[1] != '/':
				openers = append(openers, at)
			case tag != "" && len(openers) > 1 && at == closeAt:
				return s.refuse(ruleDepth, lineOf(openers[len(openers)-1], 0), "<details> is never closed by </details>")
			case tag != "" && len(openers) <= 1 && at != closeAt:
				return s.refuse(ruleDepth, lineOf(at, 0), "</details> has no matching <details>")
			case tag != "":
				openers = openers[:len(openers)-1]
				closed = at == closeAt
			case summaryTag.MatchString(rest):
			default:
				if reason, found := htmlAt(rest); found {
					return s.refuse(ruleHTML, lineOf(at, 0), reason)
				}
			}
		}
	}
	if closed {
		return nil
	}
	// Only a fence can hide the close: every other block that runs past a blank line opens with HTML refused above.
	line := last
	for _, p := range pieces {
		if p.fenceEnd >= closeAt {
			line = lineOf(p.offset, 1)
		}
	}
	return s.refuse(ruleFence, line, "the fence opened here is never closed as GitHub reads it, so it hides the rest of the review")
}

// allowedTag reports that the tag text opens with is one of the five the allowlist names, with no attribute.
func allowedTag(text string) bool {
	end := strings.IndexByte(text, '>')
	if end < 0 {
		return false
	}
	switch text[:end+1] {
	case "<details>", "<details open>", "</details>", "<summary>", "</summary>":
		return true
	}
	return false
}

package draft

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/secondshift-labs/loupe/internal/markdown"
	"github.com/secondshift-labs/loupe/internal/refusal"
)

const (
	RiskHigh    = "high"
	RiskNotHigh = "not-high"
	RiskUnknown = "unknown"
)

// RiskTiers are the tiers a reviewer reports. loupe gives them no meaning beyond showing high in the warn tone.
var RiskTiers = []string{RiskHigh, RiskNotHigh, RiskUnknown}

const (
	maxRiskReasons     = 10
	maxRiskReasonRunes = 200
)

// Risk is the reviewer's verdict on the whole change, as it reports it.
type Risk struct {
	Tier    string   `json:"tier"`
	Reasons []string `json:"reasons,omitempty"`
}

// CheckRisk returns the risk to store, with an empty list of reasons as absent. fix names the command that repairs
// it, which differs between summary and a recheck at publish.
func CheckRisk(r *Risk, fix string) (*Risk, error) {
	if r == nil {
		return nil, nil
	}
	if !slices.Contains(RiskTiers, r.Tier) {
		return nil, refusal.New(refusal.Input, fmt.Sprintf("risk.tier %q must be high, not-high or unknown", r.Tier), fix)
	}
	if len(r.Reasons) > maxRiskReasons {
		return nil, refusal.New(refusal.Input, fmt.Sprintf("risk.reasons has %d entries; at most %d are allowed", len(r.Reasons), maxRiskReasons), fix)
	}
	for i, reason := range r.Reasons {
		field := fmt.Sprintf("risk.reasons[%d]", i)
		switch {
		case strings.TrimSpace(reason) == "":
			return nil, refusal.New(refusal.Input, field+" is empty", fix)
		case strings.ContainsAny(reason, "\r\n\u0085  "):
			return nil, refusal.New(refusal.Input, field+" holds a line break; write each reason on one line", fix)
		case utf8.RuneCountInString(reason) > maxRiskReasonRunes:
			return nil, refusal.New(refusal.Input, fmt.Sprintf("%s is %d characters; at most %d are allowed", field, utf8.RuneCountInString(reason), maxRiskReasonRunes), fix)
		}
		if err := markdown.Check(reason, markdown.RiskReason, fix); err != nil {
			return nil, err
		}
		if err := markdown.FindingIDs(reason, markdown.RiskReason, fix); err != nil {
			return nil, err
		}
	}
	out := &Risk{Tier: r.Tier}
	if len(r.Reasons) > 0 {
		out.Reasons = slices.Clone(r.Reasons)
	}
	return out, nil
}

// SetContext stores the lenses that ran and the risk. Like the verdict, they are the agent's view of the round: its
// call replaces both, and a human call keeps them.
func SetContext(d *Draft, lenses []string, risk *Risk, by string) error {
	if by == ByHuman {
		return nil
	}
	const fix = "see loupe summary --help for the input shape"
	normalized, err := NormalizeLenses(lenses, "lenses", fix)
	if err != nil {
		return err
	}
	checked, err := CheckRisk(risk, fix)
	if err != nil {
		return err
	}
	d.Lenses, d.Risk = normalized, checked
	return nil
}

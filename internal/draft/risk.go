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
	RiskMedium  = "medium"
	RiskLow     = "low"
	RiskUnknown = "unknown"
	// riskNotHigh is the two-tier reviewer's tier that low replaced. Input refuses it, and a draft from before schema
	// 12 reads it as low.
	riskNotHigh = "not-high"
)

// RiskTiers are the tiers a reviewer reports. loupe gives them no meaning beyond the color each is drawn in.
var RiskTiers = []string{RiskHigh, RiskMedium, RiskLow, RiskUnknown}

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
		message := fmt.Sprintf("risk.tier %q must be high, medium, low or unknown", r.Tier)
		if r.Tier == riskNotHigh {
			message += "; low replaces not-high"
		}
		return nil, refusal.New(refusal.Input, message, fix)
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

// Context is what one summary call says about the review's context. SetLenses and SetRisk record whether the call
// named each key, which only a human call needs: an agent call sets its whole view of the round.
type Context struct {
	Lenses             []string
	Risk               *Risk
	SetLenses, SetRisk bool
}

// KeepsRisk reports whether a summary call from by leaves the risk as it is. A risk that holds the human's reason is
// one they set in review, and it stays their decision until they clear it or empty their reason there.
func KeepsRisk(d *Draft, by string) bool {
	return by != ByHuman && HumanReason(d) != ""
}

// SetContext stores the lenses that ran and the risk. An agent call replaces both, so a call without them clears a
// stale risk, as it clears a stale verdict, except a risk the human set, which it keeps (KeepsRisk). A human call
// changes only the keys it names, so the human can drop or correct the agent's words before they publish under the
// human's name.
func SetContext(d *Draft, c Context, by string) error {
	const fix = "see loupe summary --help for the input shape"
	setLenses, setRisk := c.SetLenses || by != ByHuman, c.SetRisk || by != ByHuman
	keep := KeepsRisk(d, by)
	lenses, risk, mine := d.Lenses, d.Risk, HumanReason(d)
	var err error
	if setLenses {
		if lenses, err = NormalizeLenses(c.Lenses, "lenses", fix); err != nil {
			return err
		}
	}
	if setRisk {
		// The agent's risk is still checked, so it learns of a bad one whether or not the human's stands.
		var checked *Risk
		if checked, err = CheckRisk(c.Risk, fix); err != nil {
			return err
		}
		if !keep {
			risk = checked
		}
	}
	// The mark is read against the risk before the call too, so a summary that brings back its text cannot revive a
	// stale one.
	d.Lenses, d.Risk, d.HumanRiskReason = lenses, risk, mine
	d.HumanRiskReason = HumanReason(d)
	return nil
}

// HumanReason is the reason the human wrote in review, or "" when the risk no longer holds it.
func HumanReason(d *Draft) string {
	if d.Risk == nil || d.HumanRiskReason == "" || !slices.Contains(d.Risk.Reasons, d.HumanRiskReason) {
		return ""
	}
	return d.HumanRiskReason
}

// SetHumanRisk stores the tier the human picked in review, or clears the risk when tier is "", with the human's own
// reason first and the agent's after it in their order. replace is the command, with the run named, that replaces the
// agent's reasons, which the refusals' fixes offer since the editor cannot change them.
func SetHumanRisk(d *Draft, tier, reason, replace string) error {
	fix := "edit your reason, or replace the agent's with " + replace
	reason = strings.TrimSpace(reason)
	if tier == "" {
		if reason != "" {
			return refusal.New(refusal.Input, "a reason needs a tier", "pick a tier, or empty your reason to clear the risk")
		}
		if d.Risk == nil {
			return ErrNoChange
		}
		d.Risk, d.HumanRiskReason = nil, ""
		return nil
	}
	// An agent's echo MAY have moved the human's reason down; saving it unchanged leaves the order as it is.
	if d.Risk != nil && d.Risk.Tier == tier && reason == HumanReason(d) {
		if _, err := CheckRisk(d.Risk, fix); err != nil {
			return err
		}
		return ErrNoChange
	}
	var reasons []string
	if reason != "" {
		reasons = append(reasons, reason)
	}
	if d.Risk != nil {
		// Only the first copy of each is dropped: an agent MAY give the same text twice, and only one copy is the human's.
		agent := slices.Clone(d.Risk.Reasons)
		drops := []string{HumanReason(d)}
		if reason != drops[0] {
			drops = append(drops, reason)
		}
		for _, drop := range drops {
			if i := slices.Index(agent, drop); drop != "" && i >= 0 {
				agent = slices.Delete(agent, i, i+1)
			}
		}
		reasons = append(reasons, agent...)
	}
	if len(reasons) > maxRiskReasons {
		fix := "leave your reason empty, or drop one with " + replace
		if d.Risk == nil || d.Risk.Tier != tier {
			// A new tier needs the human's reason, so emptying it is no way out.
			fix = "drop one of the agent's reasons with " + replace
		}
		return refusal.New(refusal.Input, fmt.Sprintf("the risk already holds %d reasons, the most it can", maxRiskReasons), fix)
	}
	risk, err := CheckRisk(&Risk{Tier: tier, Reasons: reasons}, fix)
	if err != nil {
		return err
	}
	// The agent's reasons explain the agent's tier, so a new tier needs the human's own reason ahead of them.
	if reason == "" && (d.Risk == nil || d.Risk.Tier != tier) {
		return refusal.New(refusal.Input, "a new tier needs your reason: the agent's reasons explain its own tier",
			"write why in your reason, keep the tier, or pick none to clear the risk")
	}
	d.Risk, d.HumanRiskReason = risk, reason
	return nil
}

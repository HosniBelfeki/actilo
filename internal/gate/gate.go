// Package gate is the single check every desktop command passes before it
// runs, whoever sent it: the agent, a routine, an instant shortcut or an MCP
// client. It combines the safety policy with the decision lane.
package gate

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/HosniBelfeki/actilo/internal/decide"
	"github.com/HosniBelfeki/actilo/internal/driver"
	"github.com/HosniBelfeki/actilo/internal/dsl"
	"github.com/HosniBelfeki/actilo/internal/safety"
)

// Result is the policy decision, plus the decision lane's verdict when the
// lane is what turned an allowed step into an approval.
type Result struct {
	safety.Decision
	Lane *decide.Verdict
}

// Check evaluates cmd against the policy, then asks the decision lane for a
// second opinion that can only add an approval. A click by position is judged
// by the named controls under it, like a click on those controls.
func Check(ctx context.Context, policy safety.Policy, decider decide.Decider, cmd dsl.Command, elems []driver.Element) Result {
	lookup := lookupIn(elems)
	dec := policy.Evaluate(cmd, lookup)
	if dec.Blocked || dec.NeedsConfirm {
		return Result{Decision: dec}
	}

	targets := clickTargets(cmd, elems)
	for _, el := range targets {
		named := cmd
		named.Kind, named.ElementID = dsl.CmdClickElement, el.ID
		if d := policy.Evaluate(named, lookupIn([]driver.Element{el})); d.Blocked || d.NeedsConfirm {
			return Result{Decision: d}
		}
	}

	if decider == nil {
		decider = decide.NewLocal()
	}
	for _, step := range describe(cmd, targets, decider.Name() != "local") {
		if v := decider.Risk(ctx, step); v.Yes || v.Score >= decide.RiskThreshold {
			reason := v.Reason
			if strings.TrimSpace(reason) == "" {
				reason = "This step looks risky"
			}
			return Result{
				Decision: safety.Decision{NeedsConfirm: true, RuleID: "decider_risk", Reason: reason},
				Lane:     &v,
			}
		}
	}
	return Result{Decision: dec}
}

// CheckRead is Check with the error of reading elems. When controls are missing
// from the list, a click by position on none of the listed ones needs an
// approval, because nobody knows what is there.
func CheckRead(ctx context.Context, policy safety.Policy, decider decide.Decider, cmd dsl.Command, elems []driver.Element, readErr error) Result {
	res := Check(ctx, policy, decider, cmd, elems)
	missing := errors.Is(readErr, driver.ErrControlsUnread) || errors.Is(readErr, driver.ErrControlsPartial)
	if !missing || res.Blocked || res.NeedsConfirm {
		return res
	}
	switch cmd.Kind {
	case dsl.CmdClick, dsl.CmdDoubleClick, dsl.CmdRightClick:
		if len(clickTargets(cmd, elems)) == 0 {
			return Result{Decision: safety.Decision{
				NeedsConfirm: true,
				RuleID:       "controls_unread",
				Reason:       "The control under this click could not be read",
			}}
		}
	}
	return res
}

func lookupIn(elems []driver.Element) safety.ElementLookup {
	return func(id int) (string, string, bool) {
		for _, el := range elems {
			if el.ID == id {
				return el.Label, el.Role, true
			}
		}
		return "", "", false
	}
}

// clickTargets returns the named controls a click lands on. For a click by
// position these are the smallest named element under the point and the
// smallest named button, link or menu item, because the text inside a button
// is often an element of its own. Larger containers are ignored: a window
// titled "Send feedback" does not make every click inside it risky.
func clickTargets(cmd dsl.Command, elems []driver.Element) []driver.Element {
	switch cmd.Kind {
	case dsl.CmdClickElement:
		for _, el := range elems {
			if el.ID == cmd.ElementID && strings.TrimSpace(el.Label) != "" {
				return []driver.Element{el}
			}
		}
		return nil
	case dsl.CmdClick, dsl.CmdDoubleClick, dsl.CmdRightClick:
	default:
		return nil
	}

	smallest, control := -1, -1
	for i, el := range elems {
		if strings.TrimSpace(el.Label) == "" || !contains(el, cmd.X, cmd.Y) {
			continue
		}
		if smallest < 0 || area(el) < area(elems[smallest]) {
			smallest = i
		}
		if isControl(el.Role) && (control < 0 || area(el) < area(elems[control])) {
			control = i
		}
	}
	var out []driver.Element
	if smallest >= 0 {
		out = append(out, elems[smallest])
	}
	if control >= 0 && control != smallest {
		out = append(out, elems[control])
	}
	return out
}

// contains reports whether the point is inside el, whose X and Y are its center.
func contains(el driver.Element, x, y int) bool {
	return 2*abs(x-el.X) <= el.Width && 2*abs(y-el.Y) <= el.Height
}

func area(el driver.Element) int { return el.Width * el.Height }

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

func isControl(role string) bool {
	role = strings.ReplaceAll(strings.ToLower(role), " ", "")
	for _, k := range []string{"button", "link", "menuitem"} {
		if strings.Contains(role, k) {
			return true
		}
	}
	return false
}

// describe renders a step in plain words for the decision lane. Typed text is
// only included for a model decider: the offline heuristic would flag ordinary
// sentences that mention "send" or "pay".
func describe(cmd dsl.Command, targets []driver.Element, includeTyping bool) []string {
	if cmd.Kind == dsl.CmdType && includeTyping {
		return []string{fmt.Sprintf("type %q", cmd.Text)}
	}
	var out []string
	for _, el := range targets {
		role := el.Role
		if strings.TrimSpace(role) == "" {
			role = "control"
		}
		out = append(out, fmt.Sprintf("click %s %q", role, el.Label))
	}
	return out
}

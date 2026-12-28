package agent

import "strings"

// maxDoneChecks bounds how often one run goes back to check a "done".
const maxDoneChecks = 3

type doneVerdict int

const (
	doneConfirmed   doneVerdict = iota // the result was seen on a new screenshot
	doneNeedsCheck                     // look at the screen again first
	doneUnconfirmed                    // no check left: finish, and say so
)

// doneCheck decides when a "done" from the model can be believed. The model
// often says it in the same reply as its last action, before it could see what
// that action did. So after any action, "done" counts only once the model has
// repeated it on a newer screenshot without acting again.
type doneCheck struct {
	dirty  bool   // something was changed since the last confirmed screenshot
	claim  string // the summary being checked, empty when none is
	checks int
}

func (d *doneCheck) pending() bool { return d.claim != "" }

// acted records an action that may have changed the desktop.
func (d *doneCheck) acted() { d.dirty, d.claim = true, "" }

// reset drops the claim being checked, when the user gives new instructions.
func (d *doneCheck) reset() { d.claim = "" }

// claimDone handles a "done". lastTurn is set when no turn is left for a check.
func (d *doneCheck) claimDone(summary string, lastTurn bool) doneVerdict {
	if !d.dirty || d.pending() {
		return doneConfirmed
	}
	if lastTurn || d.checks >= maxDoneChecks {
		return doneUnconfirmed
	}
	d.checks++
	d.claim = summary
	return doneNeedsCheck
}

// unconfirmedSummary tells the user that nobody checked the result.
func unconfirmedSummary(s string) string {
	return "Not confirmed on the screen: " + strings.TrimSpace(s)
}

package agent

import (
	"strings"

	"github.com/HosniBelfeki/actilo/internal/screen"
)

const (
	// giveUpAfter is how often the same steps on the same screen are tried
	// before the run ends. From the second time on, the model is told to find
	// another way.
	giveUpAfter = 5
	// maxSameSteps ends a run that repeats one reply forever on a screen that
	// keeps moving, such as a video.
	maxSameSteps = 12
)

// progress notices when a run goes in circles: the same steps, chosen on a
// screen that looks the same as when they were tried before. That covers a
// button that does nothing and a run that goes back and forth between two
// pages. Pressing "next" ten times is fine, because each page looks different.
type progress struct {
	tried []attempt
	last  string
	row   int
}

type attempt struct {
	steps  string
	before *screen.Thumb
}

// record notes the steps of one turn with the screen they were chosen on. It
// returns how often they were tried there already.
func (p *progress) record(steps string, before *screen.Thumb) int {
	if steps == p.last {
		p.row++
	} else {
		p.last, p.row = steps, 0
	}
	if onlyWaits(steps) {
		return 0 // something is still loading
	}
	again := 0
	for _, a := range p.tried {
		if a.steps == steps && a.before.Same(before) {
			again++
		}
	}
	p.tried = append(p.tried, attempt{steps, before})
	return again
}

func onlyWaits(steps string) bool {
	for _, line := range strings.Split(steps, "\n") {
		if !strings.HasPrefix(line, "wait") {
			return false
		}
	}
	return true
}

// hopeless reports whether it is time to stop.
func (p *progress) hopeless(again int) bool {
	return again+1 >= giveUpAfter || p.row+1 >= maxSameSteps
}

// reset forgets everything, when the user gives new instructions.
func (p *progress) reset() { *p = progress{} }

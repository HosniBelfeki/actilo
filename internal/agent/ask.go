package agent

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/HosniBelfeki/actilo/internal/companion"
	"github.com/HosniBelfeki/actilo/internal/dsl"
)

// questionTimeout is how long a question to the user stays open.
const questionTimeout = 5 * time.Minute

type question struct {
	id     string
	text   string
	answer chan string
}

// SetUnattended tells the engine that nobody can click Allow or answer a
// question, as behind an MCP client. Both are then refused at once instead of
// waiting for a person who never sees them.
func (e *Engine) SetUnattended(on bool) {
	e.mu.Lock()
	e.unattended = on
	e.mu.Unlock()
}

func (e *Engine) nobodyThere() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.unattended
}

// Question returns the open question to the user, "" when there is none.
func (e *Engine) Question() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.question == nil {
		return ""
	}
	return e.question.text
}

// answerQuestion passes the user's words to the open question, if any.
func (e *Engine) answerQuestion(words string) bool {
	e.mu.Lock()
	q := e.question
	e.question = nil
	e.mu.Unlock()
	if q == nil {
		return false
	}
	q.answer <- words
	return true
}

// ask shows a question to the user and returns the note for the model.
func (e *Engine) ask(ctx context.Context, turn int, cmd dsl.Command) (string, error) {
	const unanswered = "QUESTION: %q\nNO_ANSWER: %s. Take the choice that can be undone, or reply 'done SUMMARY' and say what the user has to decide."
	if e.nobodyThere() {
		return fmt.Sprintf(unanswered, cmd.Text, "nobody can answer here"), nil
	}
	q := &question{id: fmt.Sprintf("ask-%d-%d", turn, time.Now().UnixNano()), text: cmd.Text, answer: make(chan string, 1)}
	e.mu.Lock()
	e.question = q
	clock := e.clock
	e.mu.Unlock()
	clock.pause()
	defer clock.resume()
	defer func() {
		e.mu.Lock()
		if e.question == q {
			e.question = nil
		}
		e.mu.Unlock()
		e.emit(Event{Type: "question_closed", Turn: turn, ConfirmID: q.id})
	}()

	options := cmd.Options
	if options == nil {
		options = []string{}
	}
	e.setState(StateAwaitingReview, cmd.Text)
	e.setLens(companion.Approval, companion.Caption("Question: "+cmd.Text), -1, -1)
	e.emit(Event{Type: "question", State: StateAwaitingReview, Turn: turn, ConfirmID: q.id, Message: cmd.Text,
		Meta: map[string]any{"options": options, "seconds": int(questionTimeout.Seconds())}})

	timer := time.NewTimer(questionTimeout)
	defer timer.Stop()
	select {
	case words := <-q.answer:
		e.backToWork()
		return fmt.Sprintf("QUESTION: %q\nUSER_ANSWER: %q", cmd.Text, strings.TrimSpace(words)), nil
	case <-timer.C:
		e.backToWork()
		return fmt.Sprintf(unanswered, cmd.Text, "the user did not answer"), nil
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

// backToWork goes on after waiting for the user. They moved the mouse to
// answer, which must not count as taking the desktop back.
func (e *Engine) backToWork() {
	e.mu.Lock()
	e.hasAgentPos = false
	e.mu.Unlock()
	e.setState(StateRunning, "")
}

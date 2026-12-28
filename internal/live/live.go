// Package live is a spoken conversation with Actilo. A live voice model
// listens and talks while the engine does the work: the model can only ask for
// a task, change it, stop it or ask how it goes. Every step the engine then
// takes passes the same safety gate as a typed request, and the voice model has
// no way to approve one.
//
// It speaks the realtime protocol of the Vercel AI Gateway, which is the same
// for every voice model it offers.
package live

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/gorilla/websocket"

	"github.com/HosniBelfeki/actilo/internal/egress"
	"github.com/HosniBelfeki/actilo/internal/redact"
	"github.com/HosniBelfeki/actilo/pkg/config"
)

const (
	// DefaultURL is the realtime endpoint of the AI Gateway.
	DefaultURL = "wss://ai-gateway.vercel.sh/v4/ai/realtime-model"
	// InputRate and OutputRate are the sample rates of the 16-bit mono PCM
	// audio, from the microphone and to the speaker.
	InputRate  = 16000
	OutputRate = 24000

	// MaxFrameBytes is the largest picture of the screen that is sent: the gateway
	// closes on messages over 256 KB, and base64 adds a third.
	MaxFrameBytes = 180 << 10
	frameEvery    = 3 * time.Second
	quietBefore   = 700 * time.Millisecond
	minToResume   = 20 * time.Second
	muteAfter     = 4 * time.Second // no answer for this long: the service hangs
	maxRenewals   = 3               // in a row, without a word from the voice
	memoryLines   = 24
	maxSentence   = 300 // pieces of audio, 12 to 30 seconds
)

// Host is what the conversation can do on this computer.
type Host interface {
	// RunTask starts a task, or changes the running one, and says which.
	RunTask(task string) string
	ChangeTask(note string) string
	StopTask() string
	TaskStatus() string
	// TaskRunning reports whether the engine is working.
	TaskRunning() bool
	// Screen returns the current screen as a JPEG.
	Screen(ctx context.Context) ([]byte, error)
}

// Client is the person's side: the pill plays the audio and shows the text.
type Client interface {
	Audio(pcm []byte)
	Event(kind, text string)
}

// Events sent to the Client.
const (
	EventReady       = "ready"
	EventYou         = "you"         // what the person said
	EventActilo      = "actilo"      // next piece of what the voice says
	EventTurnEnd     = "turn_end"    // the voice finished its reply
	EventInterrupted = "interrupted" // the person spoke over it: drop queued audio
	EventEnded       = "ended"       // the conversation is over, with the reason
)

// Settings select the voice model.
type Settings struct {
	URL   string
	Key   string
	Model string
	// IdleTimeout ends a conversation in which nobody speaks and no task runs.
	IdleTimeout time.Duration
}

// FromConfig returns the live settings. Without an AI Gateway key, Key is
// empty and live voice is off.
func FromConfig(cfg config.Config) Settings {
	s := Settings{URL: DefaultURL, Model: cfg.LiveModel, IdleTimeout: 3 * time.Minute}
	if cfg.Provider == config.ProviderVercel {
		s.Key = cfg.APIKey
	}
	// Not ACTILO_API_KEY: it may belong to another vendor.
	for _, name := range []string{"AI_GATEWAY_API_KEY", "VERCEL_AI_GATEWAY_API_KEY"} {
		if s.Key == "" {
			s.Key = strings.TrimSpace(os.Getenv(name))
		}
	}
	return s
}

// Available reports whether a conversation can start, and why not.
func (s Settings) Available() (bool, string) {
	if s.Model == "" {
		return false, "Live voice is turned off."
	}
	if s.Key == "" {
		return false, "Live voice needs an AI Gateway key (AI_GATEWAY_API_KEY)."
	}
	return true, ""
}

type msg = map[string]any

// Session is one conversation. Use Run once.
type Session struct {
	set    Settings
	host   Host
	client Client
	audio  chan []byte
	news   chan string
	now    func() time.Time

	mu         sync.Mutex
	voiceStart time.Time // the person began the current sentence
	lastVoice  time.Time // the person spoke
	lastActive time.Time // anyone spoke, or a task ended
	playUntil  time.Time // when the audio sent so far ends on the speaker
	lastFrame  time.Time
	memory     []string
	said       strings.Builder
	pending    []string
	telling    string    // news or a tool result that needs an answer
	toldAt     time.Time // when it was sent
	replyingAt time.Time // last sign of a reply that has not ended yet
	lastEvent  time.Time // last message from the service
	renewals   int
	voiced     time.Duration // how much of the sentence is voice
	replayed   bool          // the sentence was sent again, and there is still no reaction
	sentence   [][]byte      // the person's current sentence, until the service reacts
	replay     [][]byte      // a sentence the last connection never reacted to
	vad        level
}

// New prepares a conversation.
func New(set Settings, host Host, client Client) *Session {
	return &Session{set: set, host: host, client: client, audio: make(chan []byte, 256), news: make(chan string, 16), now: time.Now}
}

// Hear takes microphone audio. It never blocks: when the network is too slow,
// the oldest audio is dropped so the conversation stays in the present.
func (s *Session) Hear(pcm []byte) {
	for {
		select {
		case s.audio <- pcm:
			return
		default:
		}
		select {
		case <-s.audio:
		default:
		}
	}
}

// Tell gives the voice news from the engine, such as a finished task. It is
// said at the next pause.
func (s *Session) Tell(text string) {
	select {
	case s.news <- text:
	default:
	}
}

// Run talks until ctx ends, nobody speaks for a while, or the service fails.
func (s *Session) Run(ctx context.Context) error {
	if ok, why := s.set.Available(); !ok {
		return errors.New(why)
	}
	s.touch()
	for {
		start := s.now()
		err := s.connect(ctx)
		if ctx.Err() != nil {
			return nil
		}
		if errors.Is(err, errIdle) {
			return err
		}
		if errors.Is(err, errMute) && s.renew() {
			continue
		}
		// A service that drops a working conversation (time limit, restart)
		// is dialled again, with the last lines so it can go on.
		if s.now().Sub(start) < minToResume {
			return err
		}
	}
}

var (
	errIdle = errors.New("nobody spoke for a while")
	errMute = errors.New("the live voice stopped answering")
)

// renew prepares a new connection after the service stopped answering: news it
// never passed on is told again.
func (s *Session) renew() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.renewals++
	if s.telling != "" {
		s.pending = append([]string{s.telling}, s.pending...)
		s.telling = ""
	}
	s.replyingAt = time.Time{}
	s.replay, s.sentence, s.replayed = s.sentence, nil, true
	if s.said.Len() > 0 {
		s.said.Reset()
		go s.client.Event(EventInterrupted, "") // the sentence it did not finish
	}
	return s.renewals <= maxRenewals
}

func (s *Session) connect(parent context.Context) error {
	u, err := url.Parse(s.set.URL)
	if err != nil {
		return fmt.Errorf("live voice address: %w", err)
	}
	if !egress.FromEnv(DefaultURL).Allowed(u.Host) {
		return egress.ErrBlocked{Host: u.Hostname()}
	}
	q := u.Query()
	q.Set("ai-model-id", s.set.Model)
	u.RawQuery = q.Encode()

	dialer := websocket.Dialer{Proxy: http.ProxyFromEnvironment, HandshakeTimeout: 10 * time.Second}
	conn, resp, err := dialer.DialContext(parent, u.String(), http.Header{"Authorization": {"Bearer " + s.set.Key}})
	if err != nil {
		if resp != nil {
			switch resp.StatusCode {
			case http.StatusUnauthorized, http.StatusForbidden:
				return errors.New("the AI Gateway refused the key")
			case http.StatusPaymentRequired:
				return errors.New("the AI Gateway account has no credit left")
			case http.StatusTooManyRequests:
				return errors.New("too many live conversations at once, try again in a moment")
			}
		}
		return errors.New("could not reach the live voice service")
	}
	defer conn.Close()

	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	out := make(chan msg, 64)
	errs := make(chan error, 3)
	go func() { errs <- s.read(ctx, conn, out) }()
	go func() { errs <- s.speakAndShow(ctx, out) }()
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case m := <-out:
				_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
				if err := conn.WriteJSON(m); err != nil {
					errs <- errors.New("the connection to the live voice was lost")
					return
				}
			}
		}
	}()
	s.mu.Lock()
	s.lastEvent = s.now()
	s.mu.Unlock()
	send(ctx, out, s.setup())
	select {
	case err := <-errs:
		return err
	case <-ctx.Done():
		return nil
	}
}

func send(ctx context.Context, out chan<- msg, m msg) {
	select {
	case out <- m:
	case <-ctx.Done():
	}
}

// speakAndShow sends the microphone, a picture of the screen while the person
// speaks, and news from the engine in the pauses.
func (s *Session) speakAndShow(ctx context.Context, out chan msg) error {
	tick := time.NewTicker(200 * time.Millisecond)
	defer tick.Stop()
	s.mu.Lock()
	replay := s.replay
	s.replay = nil
	s.mu.Unlock()
	for _, pcm := range replay {
		send(ctx, out, msg{"type": "input-audio-append", "audio": base64.StdEncoding.EncodeToString(pcm)})
	}
	for {
		select {
		case <-ctx.Done():
			return nil
		case pcm := <-s.audio:
			if s.heard(pcm) && seesScreen(s.set.Model) {
				go s.sendScreen(ctx, out)
			}
			send(ctx, out, msg{"type": "input-audio-append", "audio": base64.StdEncoding.EncodeToString(pcm)})
		case n := <-s.news:
			s.mu.Lock()
			s.pending = append(s.pending, n)
			s.mu.Unlock()
		case <-tick.C:
			if s.idle() {
				return errIdle
			}
			if s.heardOut() {
				s.replyEnded()
			}
			if s.mute() {
				return errMute
			}
			if news := s.takeNews(); news != "" {
				send(ctx, out, msg{"type": "conversation-item-create", "item": msg{"type": "text-message", "role": "user", "text": news}})
				send(ctx, out, msg{"type": "response-create"})
			}
		}
	}
}

// heard measures the audio and reports whether the screen should be sent now:
// when the person starts to speak, then every few seconds while they do.
func (s *Session) heard(pcm []byte) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	voiced := s.vad.speech(pcm)
	if voiced && now.Sub(s.lastVoice) > quietBefore {
		s.voiceStart, s.voiced = now, 0
		s.sentence = s.sentence[max(0, len(s.sentence)-3):] // keep the soft start of the first word
	}
	s.sentence = append(s.sentence, pcm)
	if n := len(s.sentence) - maxSentence; n > 0 {
		s.sentence = s.sentence[n:]
	}
	if !voiced {
		return false
	}
	s.voiced += time.Duration(len(pcm)/2) * time.Second / InputRate
	s.lastVoice, s.lastActive = now, now
	if now.Sub(s.lastFrame) < frameEvery {
		return false
	}
	s.lastFrame = now
	return true
}

// seesScreen reports whether the model takes pictures. Gemini 3.8 Live, for
// example, ends the session when it gets one.
func seesScreen(model string) bool { return model == "google/gemini-live-1" }

func (s *Session) sendScreen(ctx context.Context, out chan<- msg) {
	jpeg, err := s.host.Screen(ctx)
	if err != nil || len(jpeg) == 0 || len(jpeg) > MaxFrameBytes {
		return
	}
	send(ctx, out, msg{"type": "input-video-append", "frame": base64.StdEncoding.EncodeToString(jpeg), "mediaType": "image/jpeg"})
}

// heardOut reports a whole sentence whose end the service never announced. It
// was heard, so it must not be told again.
func (s *Session) heardOut() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	said := strings.TrimSpace(s.said.String())
	now := s.now()
	return said != "" && endsSentence(said) &&
		now.Sub(s.lastEvent) > muteAfter/2 && now.After(s.playUntil)
}

func endsSentence(s string) bool {
	r, _ := utf8.DecodeLastRuneInString(s)
	return strings.ContainsRune(".!?…؟", r)
}

// replyEnded closes the current reply, if there is one.
func (s *Session) replyEnded() {
	s.mu.Lock()
	said := strings.TrimSpace(s.said.String())
	s.said.Reset()
	if said != "" {
		s.replyingAt, s.telling, s.renewals = time.Time{}, "", 0
	}
	s.mu.Unlock()
	if said != "" {
		s.remember("You: " + said)
		s.client.Event(EventTurnEnd, said)
	}
}

// mute reports that the service hangs. Its silence is normal, except when it
// has news to pass on, is in the middle of a reply, or the person spoke.
func (s *Session) mute() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	if now.Sub(s.lastEvent) < muteAfter {
		return false
	}
	owes := s.telling != "" || !s.replyingAt.IsZero()
	if now.Sub(s.lastVoice) < muteAfter {
		// The service reports within a second that somebody started to speak.
		return owes && s.voiceStart.After(s.lastEvent) && now.Sub(s.voiceStart) > muteAfter/2
	}
	return s.telling != "" && now.Sub(s.toldAt) > muteAfter ||
		!s.replyingAt.IsZero() && now.After(s.playUntil) ||
		// A whole second of voice without any reaction. Once only: it may be
		// a noise that the service rightly ignores.
		!s.lastVoice.Before(s.lastEvent) && s.voiced >= time.Second && !s.replayed
}

// takeNews returns the waiting news once nobody is speaking and the voice has
// ended its reply. News in the middle of a reply is sometimes never answered.
func (s *Session) takeNews() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	if s.telling != "" || now.Sub(s.replyingAt) < muteAfter {
		return ""
	}
	if len(s.pending) == 0 || now.Sub(s.lastVoice) < quietBefore || now.Before(s.playUntil.Add(quietBefore/2)) {
		return ""
	}
	s.telling, s.toldAt = strings.Join(s.pending, "\n"+eventMark), now
	s.pending, s.lastActive = nil, now
	return eventMark + s.telling
}

func (s *Session) idle() bool {
	if s.set.IdleTimeout <= 0 || s.host.TaskRunning() {
		s.touch()
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.now().Sub(s.lastActive) > s.set.IdleTimeout
}

func (s *Session) touch() {
	s.mu.Lock()
	s.lastActive = s.now()
	s.mu.Unlock()
}

type serverEvent struct {
	Type       string `json:"type"`
	Delta      string `json:"delta"`
	Transcript string `json:"transcript"`
	Name       string `json:"name"`
	Arguments  string `json:"arguments"`
	CallID     string `json:"callId"`
	Message    string `json:"message"`
}

func (s *Session) read(ctx context.Context, conn *websocket.Conn, out chan<- msg) error {
	for {
		var ev serverEvent
		_, raw, err := conn.ReadMessage()
		if err != nil {
			return errors.New("the live voice service ended the conversation")
		}
		if json.Unmarshal(raw, &ev) != nil {
			continue
		}
		s.mu.Lock()
		s.lastEvent = s.now()
		if ev.Type != "session-created" {
			s.replayed = false
		}
		s.mu.Unlock()
		switch ev.Type {
		case "session-created":
			s.client.Event(EventReady, s.set.Model)
		case "audio-delta":
			pcm, err := base64.StdEncoding.DecodeString(ev.Delta)
			if err != nil || len(pcm) == 0 {
				continue
			}
			s.played(len(pcm))
			s.client.Audio(pcm)
		case "speech-started": // sent when the person speaks over the voice
			s.silenced()
			s.client.Event(EventInterrupted, "")
		case "audio-transcript-delta":
			s.mu.Lock()
			s.said.WriteString(ev.Delta)
			s.replyingAt = s.now()
			s.mu.Unlock()
			s.client.Event(EventActilo, ev.Delta)
		case "input-transcription-completed":
			if t := strings.TrimSpace(ev.Transcript); t != "" {
				s.mu.Lock()
				s.sentence = nil
				s.mu.Unlock()
				s.remember("User: " + t)
				s.client.Event(EventYou, t)
			}
		case "response-done":
			s.replyEnded()
		case "function-call-arguments-done":
			answer := s.call(ev.Name, ev.Arguments)
			result, _ := json.Marshal(msg{"result": answer})
			s.mu.Lock()
			s.replyingAt = s.now()
			// If the service hangs now, the next connection hears about it.
			if s.telling == "" {
				s.telling, s.toldAt = fmt.Sprintf("You just called %s %s. The answer was: %s Tell the person in a few words. Do not call it again.", ev.Name, ev.Arguments, answer), s.now()
			}
			s.mu.Unlock()
			send(ctx, out, msg{"type": "conversation-item-create", "item": msg{
				"type": "function-call-output", "callId": ev.CallID, "name": ev.Name, "output": string(result)}})
		case "error":
			return fmt.Errorf("live voice: %s", redact.String(ev.Message))
		}
	}
}

func (s *Session) call(name, args string) string {
	var in struct {
		Task string `json:"task"`
		Note string `json:"note"`
	}
	if err := json.Unmarshal([]byte(args), &in); err != nil && args != "" {
		return "The arguments were not valid JSON. Nothing was done."
	}
	in.Task, in.Note = strings.TrimSpace(in.Task), strings.TrimSpace(in.Note)
	switch {
	case name == "run_task" && in.Task != "":
		return s.host.RunTask(in.Task)
	case name == "change_task" && in.Note != "":
		return s.host.ChangeTask(in.Note)
	case name == "stop_task":
		return s.host.StopTask()
	case name == "task_status":
		return s.host.TaskStatus()
	}
	return "Unknown tool or missing text. Nothing was done."
}

// played tracks when the audio sent to the speaker will have been heard.
func (s *Session) played(bytes int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	if s.playUntil.Before(now) {
		s.playUntil = now
	}
	s.playUntil = s.playUntil.Add(time.Duration(bytes/2) * time.Second / OutputRate)
	s.lastActive = s.playUntil
}

func (s *Session) silenced() {
	s.mu.Lock()
	s.playUntil = s.now()
	s.lastVoice = s.now()
	s.mu.Unlock()
}

func (s *Session) remember(line string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.memory = append(s.memory, line)
	if n := len(s.memory) - memoryLines; n > 0 {
		s.memory = s.memory[n:]
	}
}

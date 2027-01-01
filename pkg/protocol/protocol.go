// Package protocol defines the public Actilo control protocol: the REST
// endpoints and the WebSocket / Server-Sent Events messages exchanged
// between the Actilo engine and its clients (the dashboard, the floating
// pill, the TypeScript and Python SDKs).
//
// The machine-readable schema is protocol/actilo-protocol.v1.json.
//
// Versioning rules: adding an optional field keeps version 1. Removing,
// renaming or changing the meaning of a field needs version 2.
package protocol

// Version is the protocol version announced in init and snapshot messages.
const Version = "1"

// REST endpoints (all JSON). POST bodies are listed with each request type.
const (
	PathHealth      = "/healthz"
	PathStatus      = "/api/status"
	PathRun         = "/api/run"
	PathVoice       = "/api/voice"
	PathSteer       = "/api/steer"
	PathStop        = "/api/stop"
	PathConfirm     = "/api/confirm"
	PathPreferences = "/api/preferences"
	PathReset       = "/api/reset"
	PathEvents      = "/api/events" // Server-Sent Events stream of Event
	PathReadiness   = "/api/readiness"
	PathRoutines    = "/api/routines"
	PathRoutineRun  = "/api/routines/run"
	PathInstant     = "/api/instant"
	PathWebSocket   = "/ws"
)

// Client to server WebSocket message types.
const (
	MsgRun        = "run"
	MsgSteer      = "steer"
	MsgPrefs      = "prefs"
	MsgReset      = "reset"
	MsgStop       = "stop"
	MsgConfirm    = "confirm"
	MsgClick      = "click"
	MsgAudioPCM   = "audio_pcm"
	MsgRoutineRun = "routine_run"
)

// Server to client message types.
const (
	MsgInit       = "init"
	MsgSnapshot   = "snapshot"
	MsgAgentEvent = "agent_event"
	MsgUITrigger  = "ui_trigger"
)

// Agent event types carried in Event.Type.
const (
	EventState          = "state"
	EventCaption        = "caption"
	EventAction         = "action"
	EventPreview        = "preview" // dry-run: what would have run
	EventConfirmRequest = "confirm_request"
	// EventQuestion asks the user something: Message is the question and
	// Meta["options"] the answers to pick from. A steer message answers it.
	EventQuestion       = "question"
	EventQuestionClosed = "question_closed"
	EventSafetyBlocked  = "safety_blocked"
	EventFrame          = "frame"
	EventError          = "error"
	EventDone           = "done"
	EventInstant        = "instant"
	// EventCompanion updates the Actilo Lens: Meta["state"] is one of the
	// companion states, Message is the caption, X/Y the 0..1000 target when
	// Meta["has_target"] is true.
	EventCompanion = "companion"
)

// RunRequest is the body of POST /api/run.
type RunRequest struct {
	Goal string `json:"goal"`
}

// SteerRequest is the body of POST /api/steer.
type SteerRequest struct {
	Note string `json:"note"`
}

// ConfirmRequest is the body of POST /api/confirm.
type ConfirmRequest struct {
	ConfirmID string `json:"confirm_id"`
	Allow     bool   `json:"allow"`
}

// PreferencesRequest is the body of POST /api/preferences.
// Mode: drive | background | guide | dry-run. Speed: fast | balanced | deliberate.
type PreferencesRequest struct {
	Mode  string `json:"mode,omitempty"`
	Speed string `json:"speed,omitempty"`
}

// RoutineRunRequest is the body of POST /api/routines/run.
type RoutineRunRequest struct {
	Name string `json:"name"`
}

// InstantRequest is the body of POST /api/instant (match only, no action).
type InstantRequest struct {
	Text string `json:"text"`
}

// ClientMessage is any message a client sends over /ws.
type ClientMessage struct {
	Type      string `json:"type"`
	Goal      string `json:"goal,omitempty"`
	Note      string `json:"note,omitempty"`
	Mode      string `json:"mode,omitempty"`
	Speed     string `json:"speed,omitempty"`
	ConfirmID string `json:"confirm_id,omitempty"`
	Allow     bool   `json:"allow,omitempty"`
	X         int    `json:"x,omitempty"`
	Y         int    `json:"y,omitempty"`
	PCMBase64 string `json:"pcm_b64,omitempty"`
	Name      string `json:"name,omitempty"`
}

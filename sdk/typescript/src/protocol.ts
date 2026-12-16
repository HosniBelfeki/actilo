// Types for the Actilo control protocol, version 1.
// Source of truth: pkg/protocol in the Go engine and protocol/actilo-protocol.v1.json.

export const PROTOCOL_VERSION = "1";

export type Mode = "drive" | "background" | "guide" | "dry-run";
export type Speed = "fast" | "balanced" | "deliberate";
export type RunState = "idle" | "running" | "awaiting_review" | "paused" | "completed" | "stopped" | "error";

export type AgentEventType =
  | "state"
  | "caption"
  | "action"
  | "preview"
  | "instant"
  | "companion"
  | "confirm_request"
  | "safety_blocked"
  | "frame"
  | "error"
  | "done";

/** Actilo Lens states (event type "companion", in meta.state). */
export type CompanionState =
  | "idle"
  | "listening"
  | "thinking"
  | "working"
  | "approval"
  | "dry_run"
  | "guide"
  | "error"
  | "done"
  | "handoff";

/** One event from the engine. */
export interface AgentEvent {
  ts: string;
  type: AgentEventType | (string & {});
  state?: RunState;
  turn?: number;
  message?: string;
  command?: string;
  confirm_id?: string;
  x?: number;
  y?: number;
  latency_ms?: number;
  meta?: Record<string, unknown>;
}

export interface DesktopContext {
  active_window: string;
  selected_text?: string;
  screen_width: number;
  screen_height: number;
  cursor_x: number;
  cursor_y: number;
  driver_name: string;
}

export interface Element {
  id: number;
  role: string;
  label: string;
  value?: string;
  x: number;
  y: number;
  width?: number;
  height?: number;
  redacted?: boolean;
}

export interface OverlayShape {
  id?: string;
  kind: string;
  x: number;
  y: number;
  x2?: number;
  y2?: number;
  radius?: number;
  color?: string;
  text?: string;
}

/** Snapshot pushed over the WebSocket (image is a base64 JPEG when frames are on). */
export interface Snapshot {
  type: "snapshot";
  protocol?: string;
  state: RunState;
  mode: Mode | string;
  speed: Speed | string;
  provider: string;
  model: string;
  image?: string;
  context?: DesktopContext;
  elements?: Element[];
  overlays?: OverlayShape[];
}

export interface Health {
  ok: boolean;
  provider: string;
  driver: string;
  state: RunState;
}

export interface ReadinessCheck {
  id: string;
  severity: "ok" | "warn" | "error";
  message: string;
  fix?: string;
}

export interface Readiness {
  version: string;
  checked_at: string;
  os: string;
  provider: string;
  model: string;
  mode: Mode;
  driver: string;
  egress_hosts: string[];
  checks: ReadinessCheck[];
  problems: number;
}

export interface ModeInfo {
  id: Mode;
  label: string;
  acts: boolean;
}

export interface Routine {
  name: string;
  description?: string;
  steps: string[];
  source?: string;
  created_at: string;
}

export interface InstantPlan {
  matched: boolean;
  plan: { intent: string; lines: string[] | null; summary: string };
}

export interface Preferences {
  mode?: Mode;
  speed?: Speed;
}

"""Actilo REST and event-stream client."""

from __future__ import annotations

import json
import time
import urllib.error
import urllib.request
from typing import Any, Callable, Iterator, Optional

PROTOCOL_VERSION = "1"
MODES = ("drive", "background", "guide", "dry-run")
SPEEDS = ("fast", "balanced", "deliberate")
_TERMINAL = {"stopped", "error"}
_NO_ANSWER = "Nobody can answer here. Take the choice that can be undone, or stop and say what has to be decided."


class ActiloError(RuntimeError):
    """Raised for HTTP errors and unreachable engines."""

    def __init__(self, message: str, status: int = 0, body: str = "") -> None:
        super().__init__(message)
        self.status = status
        self.body = body


class Actilo:
    """Client for one Actilo engine.

    :param base_url: engine address, default ``http://127.0.0.1:8080``.
    :param token: API token when the engine runs with ``ACTILO_API_TOKEN``.
    :param timeout: seconds for each REST call.
    """

    def __init__(self, base_url: str = "http://127.0.0.1:8080", token: str = "", timeout: float = 15.0) -> None:
        self.base_url = base_url.rstrip("/")
        self.token = token
        self.timeout = timeout

    # ------------------------------------------------------------------ REST

    def _headers(self, extra: Optional[dict] = None) -> dict:
        h = {"Accept": "application/json"}
        if self.token:
            h["Authorization"] = f"Bearer {self.token}"
        if extra:
            h.update(extra)
        return h

    def _request(self, path: str, body: Any = None) -> Any:
        data = None
        headers = self._headers()
        if body is not None:
            data = json.dumps(body).encode("utf-8")
            headers["Content-Type"] = "application/json"
        req = urllib.request.Request(self.base_url + path, data=data, headers=headers, method="POST" if data is not None else "GET")
        try:
            with urllib.request.urlopen(req, timeout=self.timeout) as resp:  # noqa: S310 (URL is the configured engine)
                raw = resp.read().decode("utf-8")
        except urllib.error.HTTPError as err:
            text = err.read().decode("utf-8", "replace")
            raise ActiloError(f"Actilo {path}: HTTP {err.code} {text.strip()}", err.code, text) from None
        except urllib.error.URLError as err:
            raise ActiloError(f"Actilo {path}: cannot reach {self.base_url} ({err.reason})") from None
        return json.loads(raw) if raw else None

    def health(self) -> dict:
        return self._request("/healthz")

    def status(self) -> dict:
        return self._request("/api/status")

    def readiness(self) -> dict:
        return self._request("/api/readiness")

    def modes(self) -> list:
        return self._request("/api/modes")

    def routines(self) -> list:
        return self._request("/api/routines")

    def instant(self, text: str) -> dict:
        """How a request would be answered locally, without running anything."""
        return self._request("/api/instant", {"text": text})

    def run(self, goal: str) -> dict:
        """Start a task. While a task runs, a new goal steers it instead."""
        if not goal or not goal.strip():
            raise ValueError("goal is required")
        return self._request("/api/run", {"goal": goal})

    def steer(self, note: str) -> Any:
        return self._request("/api/steer", {"note": note})

    def stop(self) -> Any:
        return self._request("/api/stop", {})

    def reset(self) -> Any:
        return self._request("/api/reset", {})

    def confirm(self, confirm_id: str, allow: bool) -> Any:
        return self._request("/api/confirm", {"confirm_id": confirm_id, "allow": bool(allow)})

    def run_routine(self, name: str) -> Any:
        return self._request("/api/routines/run", {"name": name})

    def set_preferences(self, mode: Optional[str] = None, speed: Optional[str] = None) -> Any:
        if mode is not None and mode not in MODES:
            raise ValueError(f"mode must be one of {MODES}")
        if speed is not None and speed not in SPEEDS:
            raise ValueError(f"speed must be one of {SPEEDS}")
        body = {k: v for k, v in (("mode", mode), ("speed", speed)) if v is not None}
        return self._request("/api/preferences", body)

    # ---------------------------------------------------------------- events

    def events(self, timeout: Optional[float] = None) -> Iterator[dict]:
        """Yield engine events from the Server-Sent Events stream.

        The first event has type ``init``. ``timeout`` bounds each read; None
        waits forever (the engine sends a keep-alive every 15 seconds).
        """
        req = urllib.request.Request(self.base_url + "/api/events", headers=self._headers({"Accept": "text/event-stream"}))
        try:
            resp = urllib.request.urlopen(req, timeout=timeout)  # noqa: S310
        except urllib.error.HTTPError as err:
            raise ActiloError(f"Actilo /api/events: HTTP {err.code}", err.code) from None
        except urllib.error.URLError as err:
            raise ActiloError(f"Actilo /api/events: cannot reach {self.base_url} ({err.reason})") from None
        with resp:
            data_lines: list[str] = []
            for raw in resp:
                line = raw.decode("utf-8").rstrip("\r\n")
                if line.startswith(":"):
                    continue  # keep-alive comment
                if line.startswith("data:"):
                    data_lines.append(line[5:].lstrip())
                    continue
                if line == "" and data_lines:
                    payload = "\n".join(data_lines)
                    data_lines = []
                    try:
                        yield json.loads(payload)
                    except json.JSONDecodeError:
                        continue

    def run_and_wait(
        self,
        goal: str,
        on_confirm: Optional[Callable[[dict], bool]] = None,
        timeout: float = 900.0,
        on_question: Optional[Callable[[dict], str]] = None,
    ) -> dict:
        """Run a goal and return the final event (``done``, or a ``state``
        event for stopped/error). Confirmation requests go to ``on_confirm``;
        without it every confirmation is denied. Questions go to
        ``on_question``, which returns the answer."""
        deadline = time.monotonic() + timeout
        stream = self.events(timeout=min(timeout, 30.0))
        first = next(stream, None)  # init: the stream is open before the run starts
        if first is None:
            raise ActiloError("Actilo: event stream closed before the run started")
        self.run(goal)
        for ev in stream:
            if time.monotonic() > deadline:
                break
            kind = ev.get("type")
            if kind == "confirm_request" and ev.get("confirm_id"):
                allow = False
                if on_confirm is not None:
                    try:
                        allow = bool(on_confirm(ev))
                    except Exception:  # a failing callback denies, never allows
                        allow = False
                self.confirm(ev["confirm_id"], allow)
            elif kind == "question":
                answer = ""
                if on_question is not None:
                    try:
                        answer = str(on_question(ev) or "")
                    except Exception:  # a failing callback gives no answer
                        answer = ""
                self.steer(answer or _NO_ANSWER)
            elif kind == "done":
                return ev
            elif kind == "state" and ev.get("state") in _TERMINAL:
                return ev
        raise ActiloError("Actilo: timed out waiting for the run to finish")

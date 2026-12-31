import json
import sys
import threading
import unittest
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "src"))

from actilo_sdk import Actilo, ActiloError  # noqa: E402


class Engine(BaseHTTPRequestHandler):
    """A tiny fake engine: records calls, serves a scripted SSE stream."""

    seen: list = []

    def log_message(self, *args):  # keep test output quiet
        pass

    def _json(self, status, value):
        body = json.dumps(value).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def do_GET(self):
        Engine.seen.append(("GET", self.path, self.headers.get("Authorization"), None))
        if self.path == "/api/events":
            self.send_response(200)
            self.send_header("Content-Type", "text/event-stream")
            self.end_headers()
            for ev in (
                {"type": "init", "state": "idle"},
                {"type": "action", "command": "click_element 1"},
                {"type": "confirm_request", "confirm_id": "cfm-7", "command": "click_element 6"},
                {"type": "question", "message": "Which one?", "meta": {"options": ["A", "B"]}},
                {"type": "done", "message": "Finished"},
            ):
                self.wfile.write(b": ping\n\n")
                self.wfile.write(f"data: {json.dumps(ev)}\n\n".encode())
                self.wfile.flush()
            return
        if self.path == "/api/status":
            self._json(401, {"error": "token"}) if self.headers.get("Authorization") != "Bearer t" else self._json(200, {"state": "idle"})
            return
        self._json(200, {"ok": True})

    def do_POST(self):
        n = int(self.headers.get("Content-Length") or 0)
        body = json.loads(self.rfile.read(n) or b"{}")
        Engine.seen.append(("POST", self.path, self.headers.get("Authorization"), body))
        self._json(202 if self.path == "/api/run" else 200, {"status": "started"})


class ClientTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.httpd = ThreadingHTTPServer(("127.0.0.1", 0), Engine)
        cls.base = f"http://127.0.0.1:{cls.httpd.server_address[1]}"
        threading.Thread(target=cls.httpd.serve_forever, daemon=True).start()

    @classmethod
    def tearDownClass(cls):
        cls.httpd.shutdown()

    def setUp(self):
        Engine.seen.clear()

    def test_token_and_errors(self):
        self.assertEqual(Actilo(self.base, token="t").status(), {"state": "idle"})
        with self.assertRaises(ActiloError) as ctx:
            Actilo(self.base).status()
        self.assertEqual(ctx.exception.status, 401)

    def test_validation(self):
        dive = Actilo(self.base)
        with self.assertRaises(ValueError):
            dive.run("  ")
        with self.assertRaises(ValueError):
            dive.set_preferences(mode="warp")
        dive.set_preferences(mode="dry-run")
        self.assertEqual(Engine.seen[-1][3], {"mode": "dry-run"})

    def test_run_and_wait_denies_by_default(self):
        dive = Actilo(self.base)
        final = dive.run_and_wait("send the report", timeout=10)
        self.assertEqual(final["type"], "done")
        posts = [(p, b) for (m, p, _a, b) in Engine.seen if m == "POST"]
        self.assertIn(("/api/run", {"goal": "send the report"}), posts)
        self.assertIn(("/api/confirm", {"confirm_id": "cfm-7", "allow": False}), posts)

    def test_run_and_wait_callback_can_allow(self):
        Actilo(self.base).run_and_wait("x", on_confirm=lambda ev: ev["command"] == "click_element 6", timeout=10)
        self.assertIn(("POST", "/api/confirm", None, {"confirm_id": "cfm-7", "allow": True}), Engine.seen)

    def test_unreachable(self):
        with self.assertRaises(ActiloError):
            Actilo("http://127.0.0.1:9", timeout=1).health()

    def test_questions(self):
        client = Actilo(self.base)
        client.run_and_wait("pick one", on_question=lambda ev: ev["meta"]["options"][1])
        client.run_and_wait("pick one")
        notes = [body["note"] for method, path, _, body in Engine.seen if path == "/api/steer"]
        self.assertEqual(notes[0], "B")
        self.assertIn("Nobody can answer", notes[1])


if __name__ == "__main__":
    unittest.main()

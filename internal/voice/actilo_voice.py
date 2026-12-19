# /// script
# requires-python = ">=3.10,<3.14"
# dependencies = ["kokoro-onnx==0.6.1", "numpy>=2"]
# ///
"""Actilo voice: a local text-to-speech server that runs on the CPU.

It serves Kokoro-82M (int8, 88 MiB, Apache 2.0) behind the OpenAI speech API
that Actilo already speaks (POST /v1/audio/speech), on Windows, macOS and
Linux. Nothing leaves the computer: the model is downloaded once, checked
against a pinned SHA-256, and runs offline after that.

    actilo voice                      # or: uv run actilo_voice.py
    actilo voice --voice bf_emma --port 8880
"""
from __future__ import annotations

import argparse
import hashlib
import io
import json
import re
import sys
import threading
import time
import urllib.request
import wave
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path

RELEASE = "https://github.com/thewh1teagle/kokoro-onnx/releases/download/model-files-v1.0/"
FILES = {
    "kokoro-v1.0.int8.onnx": "6e742170d309016e5891a994e1ce1559c702a2ccd0075e67ef7157974f6406cb",
    "voices-v1.0.bin": "bca610b8308e8d99f32e6fe4197e7ec01679264efed0cac9140fe9c29f1fbf7d",
}
SAMPLE_RATE = 24000
MAX_INPUT = 1200  # characters per request
MAX_BODY = 64 * 1024

# OpenAI voice names map to Kokoro voices, so clients that send "alloy" work.
ALIASES = {
    "default": "af_heart", "alloy": "af_heart", "nova": "af_bella", "shimmer": "af_nicole",
    "coral": "af_sarah", "echo": "am_michael", "onyx": "am_fenrir", "ash": "am_puck",
    "fable": "bm_george", "sage": "bf_emma", "ballad": "bm_lewis",
}
# The first letter of a Kokoro voice names its language.
LANGS = {"a": "en-us", "b": "en-gb", "f": "fr-fr", "e": "es", "i": "it", "p": "pt-br", "h": "hi"}

VOICE_RE = re.compile(r"^[a-z]{2}_[a-z]+$")


def log(msg: str) -> None:
    print(f"[actilo voice] {msg}", file=sys.stderr, flush=True)


def sha256(path: Path) -> str:
    h = hashlib.sha256()
    with path.open("rb") as f:
        for block in iter(lambda: f.read(1 << 20), b""):
            h.update(block)
    return h.hexdigest()


def fetch_models(folder: Path) -> None:
    """Download any missing model file and check every file's SHA-256."""
    folder.mkdir(parents=True, exist_ok=True)
    for name, want in FILES.items():
        path = folder / name
        if path.exists() and sha256(path) == want:
            continue
        log(f"downloading {name} (once) ...")
        tmp = path.with_suffix(path.suffix + ".part")
        try:
            with urllib.request.urlopen(RELEASE + name, timeout=60) as res, tmp.open("wb") as out:
                total = int(res.headers.get("Content-Length") or 0)
                done = 0
                while chunk := res.read(1 << 20):
                    out.write(chunk)
                    done += len(chunk)
                    if total:
                        print(f"\r  {done * 100 // total:3d}%  {done >> 20} / {total >> 20} MiB", end="", file=sys.stderr, flush=True)
            print(file=sys.stderr)
        except OSError as exc:
            tmp.unlink(missing_ok=True)
            raise SystemExit(f"could not download {name}: {exc}") from exc
        got = sha256(tmp)
        if got != want:
            tmp.unlink(missing_ok=True)
            raise SystemExit(f"{name}: checksum mismatch (got {got}), refusing to use it")
        tmp.replace(path)


def to_wav(samples, rate: int) -> bytes:
    import numpy as np

    pcm = (np.clip(samples, -1.0, 1.0) * 32767).astype("<i2").tobytes()
    buf = io.BytesIO()
    with wave.open(buf, "wb") as w:
        w.setnchannels(1)
        w.setsampwidth(2)
        w.setframerate(rate)
        w.writeframes(pcm)
    return buf.getvalue()


class Voice:
    def __init__(self, folder: Path, default_voice: str):
        from kokoro_onnx import Kokoro

        t0 = time.perf_counter()
        self.kokoro = Kokoro(str(folder / "kokoro-v1.0.int8.onnx"), str(folder / "voices-v1.0.bin"))
        self.voices = set(self.kokoro.get_voices())
        self.default = self.resolve(default_voice) or "af_heart"
        self.lock = threading.Lock()
        self.load_s = time.perf_counter() - t0

    def resolve(self, name: str) -> str | None:
        name = (name or "").strip().lower()
        name = ALIASES.get(name, name)
        return name if name in self.voices else None

    def speak(self, text: str, voice: str, speed: float) -> tuple[bytes, float]:
        v = self.resolve(voice) or self.default
        lang = LANGS.get(v[0], "en-us")
        t0 = time.perf_counter()
        with self.lock:
            samples, rate = self.kokoro.create(text, voice=v, speed=speed, lang=lang)
        return to_wav(samples, rate), time.perf_counter() - t0


def make_handler(voice: Voice, allowed_hosts: set[str]):
    class Handler(BaseHTTPRequestHandler):
        server_version = "ActiloVoice/1"

        def log_message(self, fmt, *args):  # quiet: one line per request below
            pass

        def _host_ok(self) -> bool:
            host = (self.headers.get("Host") or "").rsplit(":", 1)[0].strip("[]").lower()
            return host in allowed_hosts

        def _json(self, code: int, body: dict) -> None:
            data = json.dumps(body).encode()
            self.send_response(code)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(data)))
            self.end_headers()
            self.wfile.write(data)

        def do_GET(self):
            if not self._host_ok():
                return self._json(403, {"error": "host not allowed"})
            if self.path in ("/health", "/v1/health"):
                return self._json(200, {"status": "ok"})
            if self.path in ("/v1/models", "/models"):
                return self._json(200, {"object": "list", "data": [{"id": "kokoro", "object": "model", "owned_by": "local"}]})
            if self.path in ("/v1/audio/voices", "/v1/voices"):
                return self._json(200, {"voices": sorted(voice.voices), "default": voice.default})
            self._json(404, {"error": "not found"})

        def do_POST(self):
            if not self._host_ok():
                return self._json(403, {"error": "host not allowed"})
            if self.path not in ("/v1/audio/speech", "/audio/speech"):
                return self._json(404, {"error": "not found"})
            try:
                size = int(self.headers.get("Content-Length") or 0)
            except ValueError:
                size = -1
            if size <= 0 or size > MAX_BODY:
                return self._json(413 if size > MAX_BODY else 400, {"error": "bad body size"})
            try:
                req = json.loads(self.rfile.read(size))
                text = str(req.get("input") or "").strip()
                name = str(req.get("voice") or "")
                speed = min(2.0, max(0.5, float(req.get("speed") or 1.0)))
            except (ValueError, TypeError, AttributeError):
                return self._json(400, {"error": "invalid JSON"})
            if not text:
                return self._json(400, {"error": "input is empty"})
            if name and not VOICE_RE.match(ALIASES.get(name.lower(), name.lower())):
                name = ""
            try:
                audio, secs = voice.speak(text[:MAX_INPUT], name, speed)
            except Exception as exc:  # the model can fail on odd input; never crash the server
                log(f"synthesis failed: {type(exc).__name__}")
                return self._json(500, {"error": "synthesis failed"})
            dur = (len(audio) - 44) / 2 / SAMPLE_RATE
            log(f"{len(text[:MAX_INPUT])} chars -> {dur:.1f} s of audio in {secs:.2f} s")
            self.send_response(200)
            self.send_header("Content-Type", "audio/wav")
            self.send_header("Content-Length", str(len(audio)))
            self.end_headers()
            self.wfile.write(audio)

    return Handler


def main() -> None:
    home = Path.home() / ".actilo" / "models" / "kokoro-v1.0"
    ap = argparse.ArgumentParser(description="Actilo voice: local Kokoro text-to-speech, OpenAI-compatible.")
    ap.add_argument("--host", default="127.0.0.1", help="bind address (default 127.0.0.1)")
    ap.add_argument("--port", type=int, default=8880)
    ap.add_argument("--voice", default="af_heart", help="default voice, e.g. af_heart, am_michael, bf_emma, ff_siwis")
    ap.add_argument("--models", type=Path, default=home, help=f"model folder (default {home})")
    ap.add_argument("--allow-remote", action="store_true", help="allow a non-loopback --host (the server has no authentication)")
    ap.add_argument("--download-only", action="store_true", help="fetch and check the model, then exit")
    a = ap.parse_args()

    if a.host not in ("127.0.0.1", "localhost", "::1") and not a.allow_remote:
        raise SystemExit("refusing to listen on a non-loopback address without --allow-remote: the server has no authentication")

    fetch_models(a.models)
    if a.download_only:
        log(f"model ready in {a.models}")
        return
    v = Voice(a.models, a.voice)
    _, first = v.speak("Actilo is ready.", v.default, 1.0)  # warm-up, so the first reply is fast
    hosts = {"127.0.0.1", "localhost", "::1", a.host.lower()}
    srv = ThreadingHTTPServer((a.host, a.port), make_handler(v, hosts))
    log(f"ready on http://{a.host}:{a.port}/v1  voice {v.default}  (model loaded in {v.load_s:.1f} s, warm-up {first:.2f} s)")
    log("set ACTILO_TTS_URL=http://127.0.0.1:%d/v1 in Actilo, press Ctrl+C to stop" % a.port)
    try:
        srv.serve_forever()
    except KeyboardInterrupt:
        pass
    finally:
        srv.server_close()


if __name__ == "__main__":
    main()

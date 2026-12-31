# Contributing to Actilo

Thank you for helping. Good first areas: drivers (macOS, Linux), providers, safety rules, instant shortcuts in more languages, and the SDKs.

## Set up

You need Go 1.26 or later. For the SDKs: Node 22+ and Python 3.10+.

```bash
go vet ./...
go test -race ./...
make sdk-test        # TypeScript and Python SDKs
make docker-test     # Go tests inside Docker, no local Go needed
```

Try changes without a desktop or a key: `actilo serve --driver mock --provider mock` and open http://localhost:8080.

UI changes (pill, Lens, dashboard) go in `ui/src` (TypeScript). Run `make ui` and commit the compiled files in `internal/hud/static/js`; CI checks that they match the source. Design tokens: `internal/hud/static/css/tokens.css`.

## Rules

- When you change the Wayland driver, run `test/wayland/run.sh gnome results` and `test/wayland/run.sh kde results` on Linux. The GNOME workflow does the first one when you start it by hand. They let Actilo control a real desktop without a screen.
- Keep dependencies minimal. The engine depends on `github.com/gorilla/websocket`, on `github.com/godbus/dbus` to read controls on Linux, and on WebView2 bindings for the Windows pill; the SDKs have no runtime dependencies.
- Every new DSL command needs parser tests (`internal/dsl`) and a decision in the safety gate (`internal/safety`).
- The decision lane and new checks may only make the gate stricter.
- Never log or persist a key, a goal's secrets or screen content outside traces. Traces go through `internal/redact`.
- Drivers must respect `context.Context` cancellation and always release held keys.
- Protocol changes: update `pkg/protocol`, `protocol/actilo-protocol.v1.json`, `docs/PROTOCOL.md` and both SDKs in the same pull request.
- Run `gofmt` before you commit. CI checks formatting.

## Pull requests

Describe what changes and how you tested it. Small, focused pull requests are reviewed fastest.

## License

By contributing, you agree that your contribution is licensed under the [MIT License](LICENSE).

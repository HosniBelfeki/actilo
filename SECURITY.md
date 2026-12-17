# Security policy

Actilo sends real mouse and keyboard input to a desktop. Safety and human control are core requirements. The full model is in [docs/SAFETY.md](docs/SAFETY.md).

## Built-in protections

1. **Approval gate** for risky controls (Send, Pay, Delete, ...), dangerous shortcuts, installers, destructive shell text and secrets in typed text.
2. **Blocked URL schemes**: only http, https and mailto are opened.
3. **Egress allowlist**: model traffic reaches only the configured hosts and loopback.
4. **Key isolation**: keys come from environment variables, each provider reads only its own, and keys are never written to `config.json`, traces or `readiness.json`.
5. **Local API protection**: cross-site browser requests are refused; `ACTILO_API_TOKEN` adds a bearer token. Bind to `127.0.0.1` on shared networks.
6. **Redaction**: password fields are redacted before observations leave the machine; traces are redacted before they reach disk.
7. **Untrusted screen data**: on-screen text is wrapped as untrusted data in prompts.
8. **Human takeover**: Esc twice, Stop, or moving the mouse halts the run and releases held keys.
9. **Sandbox**: `docker compose up` runs the desktop in an unprivileged container on a virtual display, published on loopback only.

## Reporting a vulnerability

Please report vulnerabilities privately through a [GitHub security advisory](https://github.com/HosniBelfeki/actilo/security/advisories/new), not as a public issue. Include steps to reproduce and the output of `actilo doctor --json`.

## Supported versions

Security fixes go into the latest release.

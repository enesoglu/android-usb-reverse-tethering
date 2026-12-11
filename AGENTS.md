# Repository agent guide

USB Relay is a GPL-3.0-only Android USB reverse-tethering tool. These instructions apply to the whole repository.

## Contribution rules

- Write code, comments, default UI text, documentation, issues and pull requests in English. Use the target language in translations.
- Keep each commit small and scoped to one concern. Explain the user-visible problem the change solves.
- Verify at the boundary you changed. Run `go test ./...` for Go behavior, `python scripts/check-publication.py` for published documentation, and the Windows scripts for desktop or Android packaging. Real phone, VPN consent, OEM policy, cable reconnect and throughput results require a device; state the hardware and method when reporting them.
- Never commit a keystore, signing password, DPAPI file, phone serial, real traffic capture or personal diagnostic data. Use generated development keys, synthetic fixtures and redacted logs.
- Report vulnerabilities privately as described in [SECURITY.md](SECURITY.md).

See [CONTRIBUTING.md](CONTRIBUTING.md) for tool versions, Windows/Linux/macOS commands, change expectations, the publication check and release rules.

## Orchestrated rounds

When a run is coordinated by the repository orchestrator, do not edit `CHANGELOG.md`, `README.md`, `docs/*.md`, `site/**` or `version.json`. Report the needed text change to the orchestrator instead.

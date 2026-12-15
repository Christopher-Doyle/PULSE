# Contributing to PULSE

Thank you for taking an interest. Bug reports, documentation fixes and pull
requests are all welcome.

## Ground rules

- **The agent collects numbers only.** No process lists or command lines, no
  file contents, no user activity, no shell execution, no remote control,
  and no feature that needs administrator rights. A build test
  (`cmd/agent/boundary_test.go`) enforces part of this; changes that weaken
  it will not be accepted. See [docs/data-collection.md](docs/data-collection.md).
- **No runtime network calls** other than agent ↔ server and the service
  checks the owner configures. No telemetry, no CDN assets, no third-party
  APIs.
- **Security controls stay on by default.** Loopback binding, the Host and
  Origin checks, CSRF, rate limits and the probe address rules are not to be
  relaxed for convenience.
- **Honest numbers.** Benchmark figures in the docs come from a documented,
  reproducible run with the machine recorded. Demo data is always labelled
  synthetic.

## Setting up

You need Go 1.27 and Node.js 24. Then:

```powershell
.\scripts\build.ps1          # or: make build
.\scripts\demo.ps1           # or: make demo  (http://127.0.0.1:4320)
```

To work on the dashboard with hot reload, run the server with
`APP_ENV=development` (so it accepts the dev server's origin) and, in `web/`,
`npm run dev` (<http://127.0.0.1:4321>).

Ports: 4320 server, 4321 Vite, 4322 end-to-end tests and the benchmark.

## Before opening a pull request

```powershell
.\scripts\lint.ps1           # gofmt, vet, staticcheck, govulncheck, eslint, tsc, prettier
.\scripts\test.ps1           # Go and dashboard tests
cd web; npm run build; npm run e2e    # Playwright and axe against the demo
```

(`make lint`, `make test` on Linux and macOS.)

- Add or update tests with every behaviour change; a bug fix comes with a
  test that fails without it.
- Keep changes focused. Update the docs, the OpenAPI file and the changelog
  (under "Unreleased") when behaviour changes.
- New dependencies need a reason in the pull request; see
  [ADR 0001](docs/adr/0001-stack-and-dependency-policy.md). Commit `go.sum`
  and `web/package-lock.json`.
- Commit messages follow [Conventional Commits](https://www.conventionalcommits.org/):
  `feat(agent): …`, `fix(server): …`, `docs: …`, `test: …`, `build: …`.
- Dashboard changes must keep zero serious or critical axe findings in both
  themes and stay usable by keyboard and at 390 px wide.

## Reporting security issues

Please do not open a public issue; see [SECURITY.md](SECURITY.md).

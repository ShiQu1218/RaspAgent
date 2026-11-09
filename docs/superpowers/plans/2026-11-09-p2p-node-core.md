# P2P Node Core Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** One `raspagent` binary that runs a standalone node on Windows, Linux and headless Linux, identified by Tailscale, with no central Hub.

**Architecture:** The Hub server becomes the node. A small LocalAPI client gives identity (`whois`), TLS (`cert`) and self status. The website listens on the node's Tailscale IP with HTTPS; MCP for local assistants listens on loopback with task tokens. Local processes run in-process on Linux and through the existing helper pipe on Windows. The agent API handler is mounted in-process on loopback and recorded as computer 1 so file and clipboard proxies keep working.

**Tech Stack:** Go 1.27, SQLite, `github.com/Microsoft/go-winio` (already a dependency) for the Windows pipe, React 19 for the small UI changes.

**Spec:** `docs/superpowers/specs/2026-11-09-p2p-node-design.md` (Decisions, Sub-project 1).

## Global Constraints

- English in code, comments, identifiers, commit messages. UI copy in `web/src/i18n/en.ts` and `zh-TW.ts`.
- No new Go module dependencies. In particular, do not add `tailscale.com`.
- Default ports: website `8443`, loopback MCP `8444`. Both overridable in config.
- Config file is YAML: `data_dir` (required, absolute), `port`, `mcp_port`, `owner_login` (optional), `tailscale_socket` (optional override). The SQLite file is `<data_dir>/node.db`.
- Identity is only LocalAPI `whois`. Never read `Tailscale-User-Login` or any other identity header.
- Keep the existing packages and their tests working unless a task removes them on purpose; run `go test ./...` before every commit.
- Each task ends with `go test ./...`, `go vet ./...`, `npm --prefix web run build`, and a commit with the message given.

## Review Focus

1. **Request from a non-owner device or a shared-in user:** `403 owner_required`, nothing else leaks (no API data, no static app). Test in Task 2.
2. **A local process forging identity:** a request to the loopback MCP port with `Tailscale-User-Login: owner` and no token gets 401; the website port is not bound on loopback at all. Test in Task 2.
3. **Tailscale stopped while the node runs:** `whois` fails → 403, and the node keeps running and recovers when Tailscale returns. Test in Task 2.
4. **Certificate renewal:** the TLS config fetches the certificate through `GetCertificate`, cached and refreshed when it is within 14 days of expiry, so a long-running node does not serve an expired certificate. Test in Task 1.
5. **Windows node with nobody signed in:** starting an assistant returns the existing `no user session` error instead of hanging. Test in Task 3 (unit test on the host selection).

---

### Task 1: Tailscale LocalAPI client

**Files:**
- Create: `internal/node/tailscale/client.go`, `transport_unix.go` (`//go:build !windows`), `transport_windows.go`, `client_test.go`

**Interfaces:**
- `type Client struct` with `func New(socket string) *Client` (empty `socket` = platform default) and `func NewWithTransport(rt http.RoundTripper) *Client` for tests.
- `func (c *Client) Self(ctx) (Self, error)` where `Self{DNSName string /* without trailing dot */; IPv4 netip.Addr; OwnerLogin string /* "" for tagged */; Tagged bool}` from `GET /localapi/v0/status`.
- `func (c *Client) WhoIs(ctx, remoteAddr string) (Caller, error)` where `Caller{Login string; NodeName string; NodeID string}` from `GET /localapi/v0/whois?addr=<ip:port>`.
- `func (c *Client) Certificate(ctx, domain string) (tls.Certificate, error)` from `GET /localapi/v0/cert/<domain>?type=pair` (PEM: certificate then key).
- `func (c *Client) TLSConfig(domain string) *tls.Config` using `GetCertificate`, caching and refreshing within 14 days of `NotAfter`.
- Every request uses `Host: local-tailscaled.sock` and the header `Sec-Tailscale: localapi`.

- [ ] **Step 1: Write failing tests** with a fake LocalAPI (`httptest`-style handler behind `NewWithTransport`): `TestSelfReadsOwnerAndAddress` (user-owned and tagged JSON samples), `TestWhoIsReturnsLogin`, `TestWhoIsErrorOnUnknownPeer` (404 → error), `TestCertificateParsesPair`, `TestTLSConfigRefreshesNearExpiry` (first cert expires in 10 days → second call fetches again; one with 60 days → cached).
- [ ] **Step 2: Run** `go test ./internal/node/tailscale` → FAIL.
- [ ] **Step 3: Implement.** Unix transport dials the socket path (default `/var/run/tailscale/tailscaled.sock`); Windows transport dials `\\.\pipe\ProtectedPrefix\Administrators\Tailscale\tailscaled` with `winio.DialPipeContext`. Take JSON field names from the real LocalAPI (`Self.DNSName`, `Self.TailscaleIPs`, `Self.UserID`, `Self.Tags`, `User[<id>].LoginName`; whois `UserProfile.LoginName`, `Node.Name`, `Node.StableID`).
- [ ] **Step 4: Run** → PASS. **Step 5: Commit** `feat: add Tailscale LocalAPI client for nodes`

### Task 2: Node identity and listeners

**Files:**
- Modify: `internal/hub/identity/identity.go` (new mode `tailnet`), `internal/hub/server/server.go` (owner comes from config, not first visit)
- Create: `internal/node/listen.go`, `internal/node/listen_test.go`

**Interfaces:**
- `identity.ModeTailnet Mode = "tailnet"` and `identity.TailnetMiddleware(owner, origin string, whois func(ctx, remoteAddr string) (string, error)) func(http.Handler) http.Handler`: on success stores the login with the same context key `HumanFrom` reads; on any failure `403 owner_required` (failure reason only logged). Same Origin rule as today for non-GET.
- `node.Serve(ctx, site http.Handler, mcp http.Handler, cfg Listen) error` where `Listen{IP netip.Addr; Port, MCPPort int; TLS *tls.Config}`: website on `IP:Port` with TLS; `/mcp` only on `127.0.0.1:MCPPort`, plain HTTP, every other path 404. Returns when ctx ends, shutting both down.
- The owner is fixed: `cfg.owner_login` if set, else `Self.OwnerLogin`; a tagged node without `owner_login` is a start-up error. `RecordOwner` and the owner-claim route are not used in this mode.

- [ ] **Step 1: Write failing tests:** `TestTailnetOwnerAccepted`, `TestTailnetOtherLoginForbidden`, `TestTailnetWhoisFailureForbidden` (Review Focus 3), `TestTailnetIgnoresIdentityHeaders`, `TestTailnetOriginRequiredForWrites`, `TestLoopbackServesOnlyMCP` (`GET /api/v1/status` → 404, `/mcp` without token → 401 even with `Tailscale-User-Login`; Review Focus 2), `TestNonOwnerGetsNoAppShell` (`GET /` from another login → 403; Review Focus 1).
- [ ] **Step 2: Run** → FAIL. **Step 3: Implement.** **Step 4: Run** → PASS.
- [ ] **Step 5: Commit** `feat: identify node requests with Tailscale whois`

### Task 3: Local execution host

**Files:**
- Create: `internal/hub/enginehost/local_host.go` (+ `local_host_windows.go` / `local_host_other.go` if needed), tests
- Modify: `internal/hub/engines/engines.go` (`ValidateProcess`: host must be `"pc"`; `"pi"` → `invalid engine name, host or type`), `internal/hub/agents/templates.go`, `internal/hub/engines/templates.go` (templates for both OSes: Windows commands for Windows, POSIX for others, chosen by `runtime.GOOS` at request time)

**Interfaces:**
- `enginehost.NewLocalHost() Host`: on non-Windows, `session.NewHelper` with a plain `/bin/sh -c` command factory (the Pi host without `sudo`, same attachment command shape); on Windows, a host whose agent handler and process calls go through `session.NewPipeClient()` to the user-session helper. With no helper connected it returns `session.ErrNoUserSession` (Review Focus 5).
- The server receives `EngineHosts: map[string]enginehost.Host{"pc": enginehost.NewLocalHost()}`.

- [ ] **Step 1: Write failing tests:** `TestLocalHostRunsCommand` (non-Windows: start `printf ok`, read output through the host API used by sessions), `TestPiHostRejected` (agent and engine with `host: pi` fail validation), `TestTemplatesMatchOS`, Windows-only `TestLocalHostWithoutHelperReportsNoSession`.
- [ ] **Step 2: Run** → FAIL. **Step 3: Implement.** Delete `pi_host.go` and its tests once nothing references it. **Step 4: Run** → PASS.
- [ ] **Step 5: Commit** `feat: run assistants and models on the local node`

### Task 4: The `raspagent` binary

**Files:**
- Create: `cmd/raspagent/main.go`, `cmd/raspagent/config.go`, `cmd/raspagent/main_test.go`, `cmd/raspagent/service_windows.go`, `cmd/raspagent/service_other.go`
- Modify: `internal/agentproto/proto.go` (`ValidateURL` also accepts `http://127.0.0.1:<port>` so the in-process agent API can be computer 1), `internal/hub/server` (power routes return `404 not_found` when `Deps.Power` is nil; capture routes absent when `Deps.Capture` is nil — keep whatever already behaves this way)
- Delete: `cmd/hub`, `cmd/agent`, `internal/hub/pairing` and their routes and tests, `internal/agent/service/pairing*`; keep `internal/hub/power` and `internal/hub/capture` packages (sub-project 4 reuses them) but do not wire them.

**Interfaces:**
- `raspagent run --config <path>`: load config → LocalAPI `Self` (fail with the fix-it messages from the spec's Errors section) → open `<data_dir>/node.db` → start the in-process agent API on `127.0.0.1:0` with a random 32-byte token and upsert pairing row 1 to it → build `server.New(Deps{... IdentityMode: identity.ModeTailnet, HubURL: "http://127.0.0.1:<mcp_port>", EngineHosts: {"pc": NewLocalHost()}})` → `node.Serve`.
- `raspagent service` (Windows): runs the same `run` logic under the SCM as service `RaspAgent` with config `%ProgramData%\RaspAgent\node.yaml`, plus `session.Supervise` for the helper. `raspagent helper` = `session.RunHelper`.
- Exit codes: 0 on clean stop, 1 on configuration or Tailscale errors with a one-line message.

- [ ] **Step 1: Write failing tests:** `TestConfigValidation` (relative `data_dir`, bad port, unknown key → error), `TestRunFailsOnTaggedWithoutOwner`, `TestRunFailsWhenLocalAPIDown` (message mentions `tailscale up`), `TestRunServesSiteAndMCP` (fake LocalAPI returning a self-signed cert for `node.example.ts.net` and `100.64.0.5` replaced by `127.0.0.2` via a test hook; GET `/api/v1/status` with whois=owner → 200; loopback `/mcp` → 401 without token).
- [ ] **Step 2: Run** → FAIL. **Step 3: Implement.** **Step 4: Run** `go test ./...`, and cross-builds `GOOS=windows GOARCH=amd64 go build ./cmd/raspagent`, `GOOS=linux GOARCH=amd64 go build ./cmd/raspagent`, `GOOS=linux GOARCH=arm64 go build ./cmd/raspagent` → all succeed.
- [ ] **Step 5: Commit** `feat: add the raspagent node binary and retire the Hub and Agent binaries`

### Task 5: Packaging and release

**Files:**
- Create: `packaging/linux/raspagent.service`, `packaging/linux/install.sh`
- Modify: `packaging/windows/setup.iss` (install `raspagent.exe`, service `RaspAgent`, helper task; remove the pairing page; keep the existing install identity so the installer still upgrades in place), `.github/workflows/release.yml` (build the three targets; drop the Pi image job and `raspagent-hub`), `scripts/dev.sh` (`build` target for the three binaries), `README.md` and `README.zh-TW.md` install sections
- Delete: `packaging/pi/` (the Pi becomes an ordinary Linux node)

**Interfaces:**
- `install.sh --user <name>`: copies the binary to `/usr/local/bin/raspagent`, writes `/etc/raspagent/node.yaml` with `data_dir: /var/lib/raspagent` owned by the user, runs `tailscale set --operator=<name>`, installs and starts the unit, then prints the site URL from `tailscale status --json` (`https://<DNSName>:8443`). Refuses to run without root or when `tailscale status` fails.

- [ ] **Step 1:** Write the files. Run `bash -n packaging/linux/install.sh` and `shellcheck` if available.
- [ ] **Step 2:** `bash scripts/dev.sh build` produces the three binaries.
- [ ] **Step 3: Commit** `build: package raspagent nodes for Windows and Linux`

### Task 6: UI for a single node (Claude subagent)

**Files:** `web/src` screens that assume a Hub: the Setup wizard, `ComputerPicker`, the Computer screen's power actions, Settings entries for pairing and capture, and their e2e tests.

- Setup has one step: add an AI assistant. No owner step, no pairing step, no wake test.
- Hide `ComputerPicker` (a node is one computer until sub-project 2).
- Power actions and the capture view render nothing when their API answers 404.
- Copy says "this computer" instead of "Raspberry Pi"; the topology screen shows only this node's frame.

- [ ] **Step 1:** Update the e2e tests for the new flow first and see them fail. **Step 2:** Implement. **Step 3:** `npm --prefix web test`, `npm --prefix web run build`, `npx playwright test --workers=1` from `web/` pass; screenshots of Setup and Computer at 1440 and 390 checked. **Step 4: Commit** `feat: single-node web UI`

# Raspberry Agent Core Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Build a phone-first private website on a Raspberry Pi that wakes, monitors and shuts down a Windows PC, runs user-configured inference engines, transfers files, and exposes permissioned two-way MCP control.

**Architecture:** A Go Hub on the Pi serves an embedded React UI, REST API and MCP endpoint. A Go Agent on Windows has a service plus a session helper. Every operation passes through one `ops.Runner`, which enforces confirmation, policy, approval and audit.

**Tech Stack:** Go (`net/http` routing, `modernc.org/sqlite`, `github.com/modelcontextprotocol/go-sdk`, `github.com/shirou/gopsutil/v4`, `golang.org/x/sys/windows/svc`, `github.com/Microsoft/go-winio`, `github.com/getkin/kin-openapi`, `oapi-codegen`); Vite, React, TypeScript, `openapi-typescript`, Vitest, Playwright; Inno Setup; pi-gen; GitHub Actions.

**Spec:** `docs/superpowers/specs/2026-11-03-core-remote-control-design.md`

## Execution Model

| Tag | Who | How |
|---|---|---|
| `[Codex]` | Codex implements | `codex exec -C <repo> -s workspace-write "<task text + Global Constraints + Interfaces>"` |
| `[Claude]` | Claude implements | UI, interaction, visual design and copy, in this session |
| `[User]` | The user acts | Physical or account steps Claude cannot perform |

After each `[Codex]` task, Claude reviews the diff and runs its tests before the next task starts. Pushing to GitHub or publishing a release requires the user's explicit approval.

## Global Constraints

- All code, identifiers, comments, commit messages and in-code documentation are in English. UI copy ships in English and Traditional Chinese.
- Web UI, API and MCP are reachable only through Tailscale. Funnel is never used.
- The Hub opens no loopback TCP listener.
- Engines are never hardcoded. Templates only pre-fill editable form fields.
- Wake, shutdown, monitoring and file transfer must work with no engine and no Hermes.
- `permission-admin` is unreachable through MCP.
- No private data in the repo: no real MAC address, IP address, tailnet name, username or token, including in spike results.
- Backend coverage target: 80%.
- Time values from the spec: wake timeout 3 minutes; pairing code 10 minutes and 5 failed attempts; approval timeout 5 minutes; command timeout 120 seconds; command output cap 1 MiB; metrics about every 2 seconds; engine log cap 1,000 lines; audit retention 30 days.

## Review Focus

1. **Phone sleeps or the page reloads during waking, chat or a transfer:** the UI recovers its true state from the server and never shows a stale success. Tested in Tasks 7 and 12.
2. **Double tap, or two open tabs, on wake and shutdown:** only one action happens and both views converge. Tested in Task 6.
3. **The PC changes state outside the app (power button, sleep, crash, reboot with an engine running):** state reconciles without a false "running" engine. Tested in Tasks 6 and 9.
4. **Real-world filenames and sizes:** Chinese names, emoji, spaces, Windows reserved names and files over 4 GiB transfer correctly or fail clearly, with bounded Hub memory. Tested in Task 11.
5. **An engine command with a non-ASCII path or quotes, or one that exits immediately:** it runs as written, or reports the real failure rather than hanging on "starting". Tested in Task 8.

## File Structure

```text
api/openapi.yaml                 Public REST contract
cmd/hub/main.go                  Hub entry point
cmd/agent/main.go                Agent entry point (`service`, `helper`, `pair` modes)
internal/api/                    Generated types from openapi.yaml
internal/agentproto/             Hub-to-Agent request and response types, protocol version
internal/hub/store/              SQLite open, migrations, typed queries
internal/hub/identity/           Human identity, Origin and Host checks
internal/hub/ops/                Operation runner, classes, policy, approvals, audit
internal/hub/pairing/            Pairing codes and token exchange
internal/hub/power/              Wake-on-LAN and PC state machine
internal/hub/agentclient/        HTTP client for the Agent
internal/hub/enginehost/         EngineHost interface, Agent and Pi implementations
internal/hub/engines/            Engine CRUD, validation, templates
internal/hub/chat/               OpenAI and CLI chat streaming
internal/hub/files/              File streaming proxy
internal/hub/metrics/            Pi metrics collection and viewer-driven polling
internal/hub/mcpserver/          MCP tools mapped to ops
internal/hub/update/             Update, rollback, settings export
internal/hub/server/             Routes and web embedding
internal/agent/service/          Windows service and Agent HTTP API
internal/agent/session/          Named pipe and helper process logic
internal/agent/winfiles/         Shared-folder enforcement
internal/agent/winmetrics/       PC metrics
web/                             React UI; builds to internal/hub/server/dist
packaging/pi/                    pi-gen stage, install script, systemd, sudoers
packaging/windows/               Inno Setup script
.github/workflows/               CI and release builds
docs/spikes/results.md           Spike outcomes without private data
docs/release-checklist.md        Real-hardware release checklist
```

---

## Milestone 0: Spikes

### Task 1: Prove the four risky assumptions `[Claude + User]`

The PC may be off during S1, so S1 runs from the Pi. Spike scripts stay in the scratchpad and are not committed.

**Files:**
- Create: `docs/spikes/results.md`

**Interfaces:**
- Produces: pass or fail for S1 to S4. S4 decides the `identity` mode: `serve-socket` or `whois`.

- [ ] **Step 1: `[User]` Enable BIOS Wake-on-LAN** (on ASUS boards usually Advanced > APM: enable "Power On By PCI-E" and disable "ErP Ready"; menu names vary by BIOS version).
- [ ] **Step 2: Apply Windows NIC settings with the user's approval.** Turn on "Wake on Magic Packet" and turn off Fast Startup.
- [ ] **Step 3: Run S1.** Start a Pi script that waits for the PC to go offline, sends a magic packet, and logs seconds until ping responds. `[User]` shuts Windows down three times.
Expected: three of three wakes, with times logged.
- [ ] **Step 4: Run S2.** Build a throwaway service plus logon helper over a named pipe. Trigger `lms server start` and a console command through the service.
Expected: both run in the user's session, verified by `tasklist /v` session number.
- [ ] **Step 5: Run S3.** Reboot and leave Windows at the login screen.
Expected: the throwaway service answers from the Pi and reports no active user session.
- [ ] **Step 6: Run S4.** On the Pi, run a throwaway Go server on a `0600` Unix socket owned by a test user, publish with `tailscale serve`, and print request headers. `[User]` opens it on iPhone and Android.
Expected: `Tailscale-User-Login` is present on both phones; direct LAN access fails; another Unix user gets "permission denied" on the socket.
- [ ] **Step 7: Write `docs/spikes/results.md`** with outcomes and timings and no private data.
- [ ] **Step 8: Gate.** If any spike fails, apply that spike's fallback from spec section 12 to the spec and get the user's approval before Task 2.
- [ ] **Step 9: Commit**

```bash
git add docs/spikes/results.md
git commit -m "docs: record core spike results"
```

---

## Milestone 1: Contract and foundation

### Task 2: Repository scaffold and API contract `[Claude drafts contract, Codex scaffolds]`

**Files:**
- Create: `api/openapi.yaml`, `go.mod`, `internal/api/gen.go`, `internal/api/contract_test.go`, `web/package.json`, `web/src/api/schema.d.ts`, `Makefile`, `.gitignore`, `LICENSE`, `.github/workflows/ci.yml`

**Interfaces:**
- Produces: `/api/v1` paths for `status`, `power/wake`, `power/shutdown`, `power/reboot`, `metrics`, `engines`, `engines/{id}/start|stop|logs`, `chat`, `files`, `shares`, `ai-clients`, `ai-clients/{id}/policy`, `approvals`, `approvals/{id}/decision`, `audit`, `pairing/code`, `pairing/complete`, `update`, `settings/export`. Errors use `{"error":{"code":string,"message":string}}`. High-risk requests carry `"confirmed":true`.

- [ ] **Step 1: `[User]` Approve installing Go**, then install it with `winget install GoLang.Go`.
- [ ] **Step 2: `[Claude]` Write `api/openapi.yaml`** covering every path above, each with its operation class in `x-op-class`.
- [ ] **Step 3: Write the failing test** `TestContractIsValid` in `internal/api/contract_test.go`: load with kin-openapi, assert `doc.Validate(ctx) == nil`, and assert every operation has `x-op-class` in the five spec classes.
- [ ] **Step 4: Run it.** `go test ./internal/api -run TestContractIsValid`. Expected: FAIL until the module and dependencies exist.
- [ ] **Step 5: Implement the scaffold.** Add `go.mod`, generate types with `oapi-codegen` and web types with `openapi-typescript`, add `make test`, `make gen`, `make build-hub` (`linux/arm64`) and `make build-agent` (`windows/amd64`), and add MIT `LICENSE`.
- [ ] **Step 6: Add CI** running `make gen` (failing on a dirty tree), Go tests, web tests and both builds.
- [ ] **Step 7: Verify.** `make test && make build-hub && make build-agent`. Expected: PASS and both binaries produced.
- [ ] **Step 8: Commit**

```bash
git add -A
git commit -m "feat: add project scaffold and API contract"
```

### Task 3: Store and operation runner `[Codex]`

**Files:**
- Create: `internal/hub/store/{store.go,migrations/0001_init.sql,store_test.go}`, `internal/hub/ops/{ops.go,ops_test.go}`

**Interfaces:**
- Produces:

```go
func store.Open(path string) (*store.Store, error) // WAL mode, runs migrations
type ops.Class string // read, control, high-risk, engine-config, permission-admin
type ops.Actor struct { Kind string /* human|ai */; ID string }
type ops.Request struct { Actor Actor; Op string; Class Class; Target string; Params map[string]any; Confirmed bool }
type ops.Decider interface { Decide(ctx context.Context, r Request) error }
func ops.NewRunner(a AuditLog, d Decider) *Runner
func (*Runner) Run(ctx context.Context, r Request, fn func(context.Context) (any, error)) (any, error)
var ops.ErrDenied, ops.ErrConfirmRequired, ops.ErrApprovalTimeout, ops.ErrAuditUnavailable
```

- [ ] **Step 1: Write failing tests** in `ops_test.go`:
  - `TestHumanHighRiskRequiresConfirmation`: unconfirmed human `high-risk` returns `ErrConfirmRequired`, `fn` not called.
  - `TestAuditFailureBlocksExecution`: failing `AuditLog` returns `ErrAuditUnavailable`, `fn` not called.
  - `TestReadIsNotAudited`: `read` writes zero audit rows.
  - `TestAuditRedactsSecrets`: params `token`, `password`, `authorization` are stored as `"[redacted]"`.
  - `TestAuditRecordsResult`: a control op writes actor, time, target, params and result.

  In `store_test.go`: `TestMigrationsAreIdempotent` opens the same file twice with no error.
- [ ] **Step 2: Run.** `go test ./internal/hub/store ./internal/hub/ops`. Expected: FAIL (undefined).
- [ ] **Step 3: Implement.** The audit row is written before `fn` and updated with the result after. Audit pruning deletes rows older than 30 days daily. Add `HumanDecider`, which allows everything except unconfirmed `high-risk` and unconfirmed engine command changes.
- [ ] **Step 4: Run.** Expected: PASS.
- [ ] **Step 5: Commit** `feat: add store and operation runner`.

### Task 4: Identity and HTTP server `[Codex]`

**Files:**
- Create: `internal/hub/identity/{identity.go,identity_test.go}`, `internal/hub/server/{server.go,server_test.go}`, `cmd/hub/main.go`

**Interfaces:**
- Consumes: `store.Store`.
- Produces: `identity.Middleware(owner string, hubURL string, mode Mode) func(http.Handler) http.Handler`; `identity.HumanFrom(ctx) (string, bool)`; `server.New(deps Deps) http.Handler`; `server.ListenUnix(path string, h http.Handler) error`, creating the socket with mode `0600`; `Mode` is `ModeServeSocket` or `ModeWhois` as decided by Task 1.

- [ ] **Step 1: Write failing tests:**
  - `TestRejectsMissingIdentity`: API request with no identity returns `401`.
  - `TestRejectsNonOwner`: other login returns `403`.
  - `TestRejectsForeignOrigin`: `POST` with `Origin: https://evil.example` returns `403`.
  - `TestRejectsPostWithoutOrigin`: `POST` with no `Origin` returns `403`.
  - `TestRejectsWrongHost`: wrong `Host` returns `403`.
  - `TestUnixSocketMode`: `os.Stat` on the socket reports `0600`.
  - `TestFirstOwnerRecordedOnlyOnce`: setup records the first login, and a second login cannot replace it.
- [ ] **Step 2: Run.** `go test ./internal/hub/identity ./internal/hub/server`. Expected: FAIL.
- [ ] **Step 3: Implement.** Serve embedded `dist` with SPA fallback. `cmd/hub` reads `/etc/raspagent/hub.yaml` (`db_path`, `socket_path`, `hub_url`, `lan_interface`, `identity_mode`).
- [ ] **Step 4: Run.** Expected: PASS.
- [ ] **Step 5: Commit** `feat: add Hub server and identity checks`.

---

## Milestone 2: Thin end-to-end path

### Task 5: Pairing and Agent service skeleton `[Codex]`

**Files:**
- Create: `internal/agentproto/proto.go`, `internal/hub/pairing/{pairing.go,pairing_test.go}`, `internal/hub/agentclient/{client.go,client_test.go}`, `internal/agent/service/{service.go,api.go,api_test.go}`, `cmd/agent/main.go`

**Interfaces:**
- Produces:

```go
const agentproto.ProtocolVersion = 1
type agentproto.Health struct { AgentVersion string; Protocol int; MAC string; HasUserSession bool }
func pairing.New(s *store.Store, now func() time.Time) *Pairing
func (*Pairing) IssueCode(ctx) (code string, expires time.Time, err error)
func (*Pairing) Complete(ctx, code, mac, agentURL string) (token string, err error)
func agentclient.New(baseURL, token string) *Client
func (*Client) Health(ctx) (agentproto.Health, error)
func (*Client) Shutdown(ctx) error
func (*Client) Reboot(ctx) error
```

`POST /api/v1/pairing/complete` is reachable through Tailscale without human identity and is protected only by the one-time code.

- [ ] **Step 1: Write failing tests:**
  - `TestCodeExpiresAfterTenMinutes`, `TestFifthFailureInvalidatesCode`, `TestCodeIsSingleUse`, `TestTokenIs256Bits` (decoded length 32), `TestHubStoresTokenFileWithMode0600`, `TestRePairingRevokesOldToken`.
  - `TestAgentRejectsMissingToken`: Agent API without bearer returns `401`.
  - `TestAgentHealthReportsProtocol`.
- [ ] **Step 2: Run.** `go test ./internal/hub/pairing ./internal/hub/agentclient ./internal/agent/service`. Expected: FAIL.
- [ ] **Step 3: Implement.** Agent listens only on its tailnet address from `tailscale ip -4`, retries until available, and keeps its token hash under `%ProgramData%\RaspberryAgent` with an ACL for SYSTEM and Administrators. `agent service` runs under `svc`; `agent pair <hub-url> <code>` performs pairing. Shutdown and reboot use `InitiateSystemShutdownEx`.
- [ ] **Step 4: Run.** Expected: PASS.
- [ ] **Step 5: Commit** `feat: add pairing and Agent service skeleton`.

### Task 6: Wake and PC state machine `[Codex]`

**Files:**
- Create: `internal/hub/power/{wol.go,state.go,state_test.go,wol_test.go}`
- Modify: `internal/hub/server/server.go` (status and power routes)

**Interfaces:**
- Consumes: `ops.Runner`, `agentclient.Client`.
- Produces: `power.State` values `offline`, `waking`, `wake-timeout`, `online-no-session`, `online-ready`, `shutting-down`, `incompatible`; `power.Manager` with `Wake(ctx) error`, `Shutdown(ctx) error`, `Reboot(ctx) error`, `Current() State`, `Subscribe() <-chan State`.

- [ ] **Step 1: Write failing tests** with a fake clock and fake Agent:
  - `TestMagicPacketFormat`: 6 bytes `0xFF` followed by the MAC 16 times, 102 bytes total.
  - `TestWakeTimesOutAfterThreeMinutes`: `waking` becomes `wake-timeout`.
  - `TestWakeDuringWakingSendsNoSecondPacket`: two concurrent `Wake` calls send one packet.
  - `TestShutdownDuringShuttingDownIsIdempotent`: Agent shutdown called once.
  - `TestAgentHealthDrivesSessionStates`: `HasUserSession` selects between `online-no-session` and `online-ready`.
  - `TestExternalPowerOffReconciles`: failed health checks from `online-ready` lead to `offline` with no user action.
  - `TestExternalPowerOnReconciles`: Agent appearing from `offline` leads to `online-*`.
  - `TestProtocolMismatchIsIncompatible`: `incompatible` state, and Agent commands refused.
- [ ] **Step 2: Run.** `go test ./internal/hub/power`. Expected: FAIL.
- [ ] **Step 3: Implement.** Send the UDP packet to the `lan_interface` broadcast on port 9. Poll health every 5 seconds, using 3 consecutive failures to mean offline. Run `Wake` as `control`, and `Shutdown` and `Reboot` as `high-risk`, through `ops.Runner`.
- [ ] **Step 4: Run.** Expected: PASS.
- [ ] **Step 5: Real-hardware check.** Run the Hub on the Pi and the Agent on the PC, then wake and shut down using `curl` through the published URL.
- [ ] **Step 6: Commit** `feat: add wake and PC state machine`.

### Task 7: UI shell and power screen `[Claude]`

**Files:**
- Create: `web/src/{main.tsx,app/,i18n/en.ts,i18n/zh-TW.ts,screens/Home.tsx,api/client.ts}`, `web/tests/e2e/power.spec.ts`
- Modify: `internal/hub/server/server.go` (embed `dist`)

**Interfaces:**
- Consumes: `/api/v1/status`, `/api/v1/power/*`.
- Produces: `api/client.ts` typed fetch wrapper, `useLiveStatus()` hook, `<ConfirmAction>` for high-risk actions, app navigation, the design tokens every later screen uses.

- [ ] **Step 1: Choose the visual direction** with a working mobile prototype of the Home screen, and get the user's approval.
- [ ] **Step 2: Write failing Playwright tests** at a 390x844 viewport against a contract-based mock:
  - `shows every PC state with a next action`: all seven states render distinct text.
  - `reload during waking resumes from server state`.
  - `shutdown requires explicit confirmation`.
  - `double tap on wake sends one request`.
  - `language follows browser and can be changed`.
- [ ] **Step 3: Run.** `npm --prefix web run test:e2e`. Expected: FAIL.
- [ ] **Step 4: Implement the shell and Home screen.** Interactive targets are at least 44 px and all states are reachable by keyboard and screen reader.
- [ ] **Step 5: Run.** Expected: PASS.
- [ ] **Step 6: `[User]` Try it on a real phone** over Tailscale and report anything awkward. Fix before continuing.
- [ ] **Step 7: Commit** `feat: add UI shell and power screen`.

---

## Milestone 3: Monitoring, engines and chat

### Task 8: Session helper and engine hosts `[Codex]`

**Files:**
- Create: `internal/agent/session/{pipe.go,helper.go,jobs_windows.go,helper_test.go}`, `internal/hub/enginehost/{host.go,agent_host.go,pi_host.go,pi_host_test.go}`
- Modify: `internal/agent/service/api.go`

**Interfaces:**
- Produces:

```go
type enginehost.Status struct { State string /* stopped|starting|ready|failed */; Error string; ExitCode *int }
type enginehost.Host interface {
  Start(ctx context.Context, e engines.Definition) error
  Stop(ctx context.Context, id string) error
  Status(ctx context.Context, id string) (Status, error)
  Logs(ctx context.Context, id string) ([]string, error)
  Proxy(id string) http.Handler // only to the running engine's api_base
  RunCommand(ctx context.Context, cmd string, timeout time.Duration) (CommandResult, error)
}
```

`CommandResult` has `Stdout`, `Stderr`, `ExitCode`, `Truncated`, `TimedOut`.

- [ ] **Step 1: Write failing tests:**
  - `TestEngineExitingImmediatelyReportsFailed`: state `failed` with exit code, not stuck on `starting`.
  - `TestCommandWithNonASCIIPathAndQuotes`: runs `echo` from a directory named `測試 資料夾` and returns the exact text.
  - `TestRingBufferCapsAt1000Lines`.
  - `TestStopKillsProcessTree`: child process is gone after `Stop`.
  - `TestCommandTimeoutAndOutputCap`: `TimedOut` after the limit, `Truncated` at 1 MiB.
  - `TestProxyRejectsStoppedEngine`.
  - `TestNoSessionFailsClearly`: PC start returns `ErrNoUserSession` when the helper is absent.
  - `TestPiHostUsesExecUser`: built command begins `sudo -n -u raspagent-exec --`.
- [ ] **Step 2: Run.** `go test ./internal/hub/enginehost ./internal/agent/session`. Expected: FAIL.
- [ ] **Step 3: Implement.** Helper runs at logon through a scheduled task and connects with `go-winio`, with a pipe ACL of SYSTEM and the logged-on user. Windows uses Job Objects; Pi uses process groups. Readiness polls `health_url` until ready, the process exits, or 120 seconds pass.
- [ ] **Step 4: Run.** Expected: PASS on Windows and Linux in CI.
- [ ] **Step 5: Commit** `feat: add session helper and engine hosts`.

### Task 9: Metrics and engine API `[Codex]`

**Files:**
- Create: `internal/agent/winmetrics/{metrics.go,metrics_test.go}`, `internal/hub/metrics/{metrics.go,metrics_test.go}`, `internal/hub/engines/{engines.go,templates.go,engines_test.go}`
- Modify: `internal/hub/server/server.go`

**Interfaces:**
- Produces: `engines.Definition{ID, Name, Host, Type, Start, Stop, HealthURL, APIBase, WorkingDir}`; `engines.Validate(Definition) error`; `engines.Templates() []Definition`; `metrics.Snapshot{CPU, Memory, Disks, Network, GPU *GPU, CPUTemp *float64, PiTemp *float64, Throttled *uint32, Stale bool}`.

- [ ] **Step 1: Write failing tests:**
  - `TestParseNvidiaSmiCSV`: usage, VRAM, temperature and power from a captured sample.
  - `TestMissingNvidiaSmiGivesNilGPU`, `TestMissingCPUTempGivesNil`.
  - `TestMetricsStopWithoutViewers`: no collection calls 10 seconds after the last viewer leaves.
  - `TestAgentOfflineMarksStale`.
  - `TestValidateRequiresTypeFields`: `openai-api` without `health_url` or `api_base` is rejected; `cli` does not need them.
  - `TestValidateRejectsNonLocalURLs`: non-loopback `health_url` and `api_base` are rejected.
  - `TestTemplatesAreNotSaved`: a new install has zero engines.
  - `TestEngineCommandChangeUsesEngineConfigClass`.
  - `TestRebootClearsRunningEngineState`: after the Agent restarts, status is `stopped`.
- [ ] **Step 2: Run.** `go test ./internal/agent/winmetrics ./internal/hub/metrics ./internal/hub/engines`. Expected: FAIL.
- [ ] **Step 3: Implement.** Use gopsutil and `nvidia-smi --query-gpu=... --format=csv,noheader,nounits`. Add SSE at `/api/v1/metrics`. Add engine CRUD and start, stop and logs routes through `ops.Runner`.
- [ ] **Step 4: Run.** Expected: PASS.
- [ ] **Step 5: Commit** `feat: add metrics and engine API`.

### Task 10: Chat backend `[Codex]`

**Files:**
- Create: `internal/hub/chat/{openai.go,cli.go,chat_test.go}`
- Modify: `internal/hub/server/server.go`

**Interfaces:**
- Consumes: `enginehost.Host`, `engines.Definition`.
- Produces: `POST /api/v1/chat` SSE events `delta`, `error`, `done`, `conversation` (`cli` only).

- [ ] **Step 1: `[Codex]` Confirm the Claude Code flags** with `claude --help`. Record the non-interactive, streaming and resume flags in `internal/hub/chat/cli.go` as a template the user can edit in the engine's `start` field.
- [ ] **Step 2: Write failing tests:**
  - `TestOpenAIStreamRelaysDeltas` against a fake SSE server.
  - `TestModelListProxied`.
  - `TestClientDisconnectCancelsUpstream`.
  - `TestUpstreamErrorBecomesErrorEvent`.
  - `TestCLIUsesPromptWithoutShellInjection`: prompt `"; rm -rf ~` is delivered as data through stdin or a safely quoted argument and never interpreted by a shell.
  - `TestCLIConversationIDPersistsBetweenTurns`.
  - `TestCLIPermissionFailureIsVisible`: non-zero exit becomes an `error` event carrying stderr.
  - `TestHubDoesNotStoreChatContent`: no chat text appears in the audit or any table.
- [ ] **Step 3: Run.** `go test ./internal/hub/chat`. Expected: FAIL.
- [ ] **Step 4: Implement.** Use an unbuffered stream and flush per event.
- [ ] **Step 5: Run.** Expected: PASS.
- [ ] **Step 6: Commit** `feat: add chat streaming`.

### Task 11: File transfer backend `[Codex]`

**Files:**
- Create: `internal/agent/winfiles/{files.go,files_test.go}`, `internal/hub/files/{files.go,files_test.go}`
- Modify: `internal/agent/service/api.go`, `internal/hub/server/server.go`

**Interfaces:**
- Produces: `winfiles.New(roots []string) *FS` with `List`, `Open`, `Create(path, overwrite bool)`, `Delete`; `winfiles.ErrOutsideRoot`, `winfiles.ErrExists`, `winfiles.ErrInvalidName`; Hub routes under `/api/v1/files` and `/api/v1/shares`. Shares are `permission-admin`, and uploads are `control` unless overwriting.

- [ ] **Step 1: Write failing tests:**
  - `TestTraversalRejected`: `..\..\Windows\win.ini` returns `ErrOutsideRoot`.
  - `TestSymlinkEscapeRejected`: a link inside a root pointing outside returns `ErrOutsideRoot`.
  - `TestAbsoluteAndUNCPathsRejected`.
  - `TestUnicodeNamesRoundTrip`: `報告 🎉 v2.txt` uploads, lists and downloads unchanged.
  - `TestReservedNamesRejected`: `CON`, `aux.txt` and `name.` return `ErrInvalidName`, shown as a clear message.
  - `TestUploadCollisionReturns409`.
  - `TestFailedUploadLeavesNoFinalFile`: a stream cut mid-way leaves no final name and removes the temporary file.
  - `TestStaleTempFilesCleanedOnStart`.
  - `TestDownloadOverFourGiB`: a sparse 5 GiB file round-trips with the correct size.
  - `TestHubMemoryBoundedDuringStream`: heap growth stays under 64 MiB during the 5 GiB transfer.
  - `TestPCOfflineFilesReturn503`.
- [ ] **Step 2: Run.** `go test ./internal/agent/winfiles ./internal/hub/files`. Expected: FAIL.
- [ ] **Step 3: Implement.** Resolve with `filepath.EvalSymlinks` and check the prefix on the canonical path. Use `io.Copy` with `http.Request` streaming, and disable server write timeouts on these routes only.
- [ ] **Step 4: Run.** Expected: PASS.
- [ ] **Step 5: Commit** `feat: add file transfer`.

### Task 12: Monitoring, engines, chat and files screens `[Claude]`

**Files:**
- Create: `web/src/screens/{Metrics.tsx,Engines.tsx,EngineForm.tsx,Chat.tsx,Files.tsx}`, `web/tests/e2e/{metrics,engines,chat,files}.spec.ts`

**Interfaces:**
- Consumes: Tasks 7, 9, 10, 11 routes and shell components.

- [ ] **Step 1: Write failing Playwright tests** at a 390x844 viewport:
  - `metrics show not supported rather than zero`; `stale metrics are visually marked`.
  - `template pre-fills but stays editable and is unsaved until submitted`; `failed engine shows error and recent output`; `changing a command requires confirmation`.
  - `chat streams text`; `chat history survives reload`; `chat shows engine failure`; `page returning from background shows true state`.
  - `upload shows progress and handles 409 with an explicit overwrite confirmation`; `failed upload offers retry and claims no success`; `Chinese and emoji filenames display correctly`; `files explain why they are unavailable while PC is off`.
- [ ] **Step 2: Run.** `npm --prefix web run test:e2e`. Expected: FAIL.
- [ ] **Step 3: Implement the screens** using shared shell components. Chat history stays in browser local storage only.
- [ ] **Step 4: Run.** Expected: PASS.
- [ ] **Step 5: `[User]` Try it on a real phone** with LM Studio and a large file transfer.
- [ ] **Step 6: Commit** `feat: add monitoring, engine, chat and file screens`.

---

## Milestone 4: Permissions and MCP

### Task 13: AI policy, approvals and MCP `[Codex]`

**Files:**
- Create: `internal/hub/ops/{policy.go,approvals.go,policy_test.go,approvals_test.go}`, `internal/hub/mcpserver/{server.go,tools.go,server_test.go}`
- Modify: `internal/hub/server/server.go`

**Interfaces:**
- Consumes: `ops.Runner`, `power.Manager`, `enginehost.Host`, `engines`, `files`, `metrics`.
- Produces: `ops.PolicyDecider` (implements `Decider`), `ops.Approvals` with `Pending()`, `Decide(id string, allow bool, by string)`, `DenyAllPending()`; `mcpserver.New(deps) http.Handler` mounted at `/mcp`. Tools and classes match spec section 9 exactly.

- [ ] **Step 1: Write failing tests:**
  - `TestDefaultPolicies`: matches the spec's default column for all five classes.
  - `TestPermissionAdminCannotBeAllowedForAI`: setting it to `allow` is rejected.
  - `TestNoMCPToolHasPermissionAdminClass` and `TestMCPToolListMatchesSpec`: exact tool names and classes.
  - `TestApprovalBlocksUntilAllowed`, `TestApprovalTimesOutAtFiveMinutes`, `TestRestartDeniesPending`.
  - `TestAITokenCannotApprove`: the decision route requires human identity and rejects bearer tokens.
  - `TestAITokenCannotReachRESTAdmin`: bearer tokens get `401` on `/api/v1/*`.
  - `TestRevokedTokenRejected`; `TestTokensStoredHashed`; `TestTokenShownOnlyAtCreation`.
  - `TestPolicyIsPerClient`: two clients with different policies behave differently.
  - `TestToolOutputCannotAlterPolicy`: a tool result containing instructions changes nothing; authorization reads only stored policy.
  - `TestCommandRunTargetsBothHosts`: `target` chooses the Agent or Pi host, and audit shows the full command.
- [ ] **Step 2: Run.** `go test ./internal/hub/ops ./internal/hub/mcpserver`. Expected: FAIL.
- [ ] **Step 3: Implement** with the official Go MCP SDK over Streamable HTTP. Call `DenyAllPending` on startup.
- [ ] **Step 4: Run.** Expected: PASS.
- [ ] **Step 5: Real check.** Connect Claude Code on the PC to `/mcp`; call `system_status`, then `command_run` on the Pi with phone approval.
- [ ] **Step 6: Commit** `feat: add AI policies, approvals and MCP`.

### Task 14: AI access, approvals and activity screens `[Claude]`

**Files:**
- Create: `web/src/screens/{AIClients.tsx,PolicyEditor.tsx,Approvals.tsx,Activity.tsx,Shares.tsx}`, `web/tests/e2e/permissions.spec.ts`

**Interfaces:**
- Consumes: Task 13 routes. Task 2 contract routes for shares and audit.

- [ ] **Step 1: Write failing Playwright tests:**
  - `approval shows client, machine and full command without truncation`; `long commands stay readable on a phone`.
  - `deny is as easy to reach as allow`; `approval shows remaining time and expires visibly`.
  - `setting high-risk to allow shows the risk warning`; `permission-admin has no allow control`.
  - `token appears once with a copy action and an MCP setup snippet`.
  - `pending approval is visible from every screen`.
- [ ] **Step 2: Run.** `npm --prefix web run test:e2e -- permissions`. Expected: FAIL.
- [ ] **Step 3: Implement the screens.** Warning copy states plainly that allowing command execution lets that AI run programs on the machine.
- [ ] **Step 4: Run.** Expected: PASS.
- [ ] **Step 5: Commit** `feat: add AI access and approval screens`.

---

## Milestone 5: Packaging and release

### Task 15: Update, rollback, export `[Codex]`

**Files:**
- Create: `internal/hub/update/{update.go,export.go,update_test.go}`, `packaging/pi/raspagent-update.{service,path}`
- Modify: `internal/hub/server/server.go`, `cmd/agent/main.go`

**Interfaces:**
- Produces: `update.Check(ctx) (Release, error)`; `update.Apply(ctx, Release) error`; `update.Rollback(ctx) error`; `update.ExportSettings(ctx) ([]byte, error)`.

- [ ] **Step 1: Write failing tests:**
  - `TestChecksumMismatchAborts`: the current binary stays unchanged.
  - `TestApplyKeepsPreviousBinary`; `TestRollbackRestoresPrevious`.
  - `TestNoAutomaticUpdate`: nothing applies without a user request.
  - `TestExportExcludesTokens`: export contains no token or token hash.
  - `TestHubAndAgentCanUpdateSeparately`: a protocol mismatch reports which side to update.
- [ ] **Step 2: Run.** `go test ./internal/hub/update`. Expected: FAIL.
- [ ] **Step 3: Implement.** Download GitHub Release assets and verify SHA-256. The Hub writes a request file; a root `systemd` path unit swaps binaries, so the Hub keeps no root rights.
- [ ] **Step 4: Run.** Expected: PASS.
- [ ] **Step 5: Commit** `feat: add update, rollback and settings export`.

### Task 16: Installers `[Codex]`

**Files:**
- Create: `packaging/pi/{install.sh,raspagent-hub.service,sudoers-raspagent,firstboot.sh,pi-gen/stage-raspagent/}`, `packaging/windows/{setup.iss,configure-wake.ps1}`, `.github/workflows/release.yml`, `packaging/pi/verify.sh`

**Interfaces:**
- Consumes: built binaries, config format from Task 4, S4 result from Task 1.
- Produces: `raspagent-hub.img.xz`, `install.sh`, `RaspberryAgentSetup.exe`.

- [ ] **Step 1: Write `packaging/pi/verify.sh`** as the failing check. Assert:
  - users `raspagent` and `raspagent-exec` exist
  - the database and token file are unreadable by `raspagent-exec`
  - `sudo -u raspagent-exec cat <db>` fails
  - `raspagent-exec` cannot connect to the Hub socket
  - `sudo -l -U raspagent` lists only running as `raspagent-exec`
  - nothing listens on loopback or LAN from the Hub (`ss -ltnp`)
- [ ] **Step 2: Run on a fresh Pi OS install.** Expected: FAIL.
- [ ] **Step 3: Implement `install.sh`** to be idempotent: install Tailscale if missing, create users and sudoers rule (validated with `visudo -c`), install the service and run `tailscale serve`. Mention before overwriting existing configuration.
- [ ] **Step 4: Run `verify.sh`.** Expected: PASS.
- [ ] **Step 5: Implement the pi-gen stage and `firstboot.sh`.** Read the Tailscale auth key from the boot partition, then delete it immediately after use.
- [ ] **Step 6: Implement `setup.iss`.** Install the service and logon task, prompt for Hub URL and pairing code, ask consent before running `configure-wake.ps1`, and show a clear retry on pairing failure.
- [ ] **Step 7: Test clean installs.** Use a fresh SD card and a Windows VM. Expected: paired without SSH. Physical wake testing belongs to Task 18.
- [ ] **Step 8: Add `release.yml`** building binaries, image, installer and SHA-256 checksums on a version tag. Release assets stay drafts until the user publishes them.
- [ ] **Step 9: Commit** `feat: add installers and release workflow`.

### Task 17: Setup wizard and documentation `[Claude]`

**Files:**
- Create: `web/src/screens/Setup/*.tsx`, `web/tests/e2e/setup.spec.ts`, `README.md`, `README.zh-TW.md`, `docs/troubleshooting.md`, `docs/security.md`

**Interfaces:**
- Consumes: pairing routes, `status`, AI client creation.

- [ ] **Step 1: Write failing Playwright tests:**
  - `first visit starts the wizard and records the owner`.
  - `pairing code displays a countdown and can be renewed`.
  - `wake test step reports failure with BIOS guidance`.
  - `wizard can be left and resumed at the same step`.
  - `MCP step gives a copyable Claude Code command`.
  - `finished wizard does not appear again`.
- [ ] **Step 2: Run.** `npm --prefix web run test:e2e -- setup`. Expected: FAIL.
- [ ] **Step 3: Implement the wizard:** owner, install the Windows Agent, pair, BIOS guidance with a live wake test, optional shared folder, optional engine, optional MCP.
- [ ] **Step 4: Run.** Expected: PASS.
- [ ] **Step 5: Write the docs.** README covers requirements (Tailscale required, same LAN), install, SmartScreen, and adding Hermes as an optional engine at a pinned version with auto-update off. `security.md` covers the threat model and the risk of each AI permission. `troubleshooting.md` covers Wake-on-LAN and pairing.
- [ ] **Step 6: Commit** `feat: add setup wizard and documentation`.

### Task 18: Final acceptance `[Claude + User]`

**Files:**
- Create: `docs/release-checklist.md`

**Interfaces:**
- Consumes: everything above.

- [ ] **Step 1: Write the checklist** with spec section 12's items and a pass or fail column.
- [ ] **Step 2: Run the security review** using the `security-reviewer` agent across identity, ops, MCP, files, sudoers and installer. Fix every CRITICAL and HIGH finding.
- [ ] **Step 3: Check success criteria 1 to 5** from the spec, each with its evidence. For criterion 3, stop Hermes and repeat wake, shutdown, monitoring and transfer.
- [ ] **Step 4: Scan for private data.** Search the full git history for real MACs, IPs, tailnet names and tokens using the `opensource-sanitizer` agent. Expected: PASS.
- [ ] **Step 5: `[User]` Run the phone flow from outside the home network:** wake, start engine, chat, transfer, shut down.
- [ ] **Step 6: Commit** `docs: add release checklist results`.
- [ ] **Step 7: Ask the user** whether to push to GitHub and publish the first release. Do neither without approval.

---

## Milestone 4B: Agents and local models

Implements spec section 15. Run Tasks 19 to 22 after Task 13 and before Task 14, because Task 14 reuses the prompt card built here.

**Review Focus for this milestone:**

1. **Phone sleeps while a permission prompt waits:** on return the card is still there and answerable, and a second tab's answer is not applied twice. Tested in Tasks 19 and 21.
2. **The agent process dies mid-prompt:** the session shows the failure and stderr tail rather than spinning forever. Tested in Task 19.
3. **A model will not load or does not fit:** the chat states the reason, shows engine output and suggests a larger or smaller context. Tested in Task 20.
4. **A user pastes a broken agent command:** the Test button reports the real failure before they rely on it. Tested in Tasks 20 and 22.
5. **A Pi agent uses a PC model while the PC is off:** the session reports that the PC must be on, and turning it on is one tap. Tested in Tasks 21 and 22.

### Task 19: ACP client and session manager `[Codex]`

**Files:**
- Create: `internal/agent/acp/{client.go,client_test.go}`, `internal/agent/session/agents.go`, `internal/agent/session/agents_test.go`

**Interfaces:**
- Produces:

```go
type acp.Event struct { Seq int64; Kind string; Data json.RawMessage }
// Kind: text, thought, tool, permission, permission_resolved, commands, config, usage, done, failed, exited
type acp.Session struct { /* one agent process */ }
func acp.Start(ctx context.Context, cmd *exec.Cmd, cwd string) (*acp.Session, error)
func (*acp.Session) Prompt(ctx context.Context, text string) error
func (*acp.Session) Cancel(ctx context.Context) error
func (*acp.Session) AnswerPermission(id, optionID string) error
func (*acp.Session) SetConfig(ctx context.Context, optionID, value string) error
func (*acp.Session) Events(after int64) ([]acp.Event, <-chan struct{})
func (*acp.Session) Close() error
const acp.EventBufferBytes = 8 << 20
```

The fake agent for tests is a re-executed test binary that speaks JSON-RPC over stdio, as `TestSessionProcess` does.

- [ ] **Step 1: Write failing tests:**
  - `TestInitializeThenNewSession`: sends `protocolVersion: 1`, and a higher version from the agent fails with a clear error.
  - `TestTextChunksBecomeOrderedEvents`: `agent_message_chunk` updates produce `text` events with rising `Seq`.
  - `TestPermissionWaitsWithoutTimeout`: a `session/request_permission` stays pending 2 seconds and resolves only after `AnswerPermission`.
  - `TestSecondPermissionAnswerIsRejected`: returns `ErrAlreadyAnswered`, and the agent receives one response.
  - `TestUnknownOptionIsRejected`: an option the agent did not offer is refused and nothing is sent.
  - `TestAgentDeathFailsPendingPrompt`: the process exiting mid-prompt yields a `failed` event carrying the stderr tail.
  - `TestUnknownUpdatesAreIgnored`: an unknown `sessionUpdate` and an unknown client request get no crash, and the request gets JSON-RPC `-32601`.
  - `TestEventsReplayAfterSeq`: `Events(n)` returns only later events.
  - `TestBufferDropsOldestButKeepsPendingPermission`: past `EventBufferBytes`, old text is dropped and a pending permission survives.
  - `TestCancelSendsSessionCancel`.
  - `TestIdleSessionEndsAfterThirtyMinutes`: with a fake clock, no client and no pending prompt ends it; a pending permission keeps it alive.
- [ ] **Step 2: Run.** `go test ./internal/agent/acp ./internal/agent/session`. Expected: FAIL.
- [ ] **Step 3: Implement** with stdlib JSON-RPC. Advertise no `fs` or `terminal` client capability. Run under the same job object or process group as engines, with the `raspagent-exec` command on the Pi.
- [ ] **Step 4: Run.** Expected: PASS on Windows, and on the real Pi by copying the test binary.
- [ ] **Step 5: Commit** `feat: add ACP client and agent sessions`.

### Task 20: Agents, models and customization API `[Claude drafts contract, Codex implements]`

**Files:**
- Create: `internal/hub/agents/{agents.go,templates.go,agents_test.go}`, `internal/hub/models/{models.go,models_test.go}`, `internal/hub/server/agents.go`, `internal/hub/store/migrations/0007_agents.sql`
- Modify: `api/openapi.yaml`, `internal/hub/engines/{definition.go,engines.go,templates.go}`

**Interfaces:**
- Produces: `agents.Definition{ID, Name, Host, Start, WorkingDir, LocalModelEnv map[string]string}`; `models.Ref{Source string /* agent|local */, EngineID, ID string}`; `models.Manager` with `List(ctx) ([]Model, error)` and `Ensure(ctx, ref) (apiBase string, err error)`.
- Routes: `/agents` CRUD, `/agents/templates`, `/agents/{id}/duplicate`, `POST /agents/test`, `/models`, `/settings/import`.

- [ ] **Step 1: `[Claude]` Add the routes and fields to `api/openapi.yaml`**, with `x-op-class`. `POST /agents/test` is `engine-config`, runs the draft command through ACP `initialize` and `session/new`, and returns its name, version, command count, config options, or the stderr tail.
- [ ] **Step 2: Write failing tests:**
  - `TestAgentCommandChangeNeedsConfirmation`, and the same for `LocalModelEnv`.
  - `TestTemplatesPinVersions`: no template runs an unpinned package or `-y` latest.
  - `TestAgentTestReportsBrokenCommand`: a command that exits returns its stderr tail with status 200 and `ok: false`.
  - `TestDuplicateCreatesEditableCopy`: a new ID, name suffixed, and the source is unchanged.
  - `TestPlaceholdersAreExpanded`: `{apiBase}`, `{model}` and `{context}`; an unknown placeholder is rejected at save with its name.
  - `TestModelNameCannotInjectCommands`: a model ID containing `;` or quotes reaches `loadCommand` as one argument.
  - `TestEnsureStartsEngineAndLoads`: start, ready, load, once under concurrent calls.
  - `TestEnsureStopsPreviousLocalModel`.
  - `TestEnsureReportsLoadFailure`: returns command output and suggests changing `contextLength`.
  - `TestFreeTextModelIsAllowed`: an ID not in any list is accepted for a local engine.
  - `TestImportValidatesEverythingFirst`: one bad item imports nothing.
  - `TestExportImportRoundTrip`: export excludes secret env values, and import reports which values must be re-entered.
  - `TestModelsReportReasoningOptions`: options from LM Studio's `/api/v1/models` appear on the model, and a server without that route gives none.
  - `TestReasoningParameterReachesDirectChat`: a chosen value is sent, and an empty one sends nothing.
- [ ] **Step 3: Run.** `go test ./internal/hub/agents ./internal/hub/models ./internal/hub/server`. Expected: FAIL.
- [ ] **Step 4: Implement.** Env keys matching the secret-name rule from Task 13 are write-only: reads return `"[set]"`. Templates: Claude Code (`claude-agent-acp` pinned to a tested version), Claude Code with a local model, and Hermes (`hermes acp`), which sets its strictest approval option if one exists.
- [ ] **Step 5: Run.** Expected: PASS.
- [ ] **Step 6: Commit** `feat: add agents, model loading and customization API`.

### Task 21: Hub session routes and Pi-to-PC model access `[Codex]`

**Files:**
- Create: `internal/hub/sessions/{sessions.go,sessions_test.go}`, `internal/hub/server/sessions.go`, `internal/hub/modelproxy/{proxy.go,proxy_test.go}`
- Modify: `api/openapi.yaml` (Claude reviews), `internal/agent/service/api.go`
- Delete: the `cli` engine type: `internal/hub/chat/cli.go`, `internal/agent/session/chat.go`, their tests, and its templates and contract value. A migration removes saved `cli` engines.

**Interfaces:**
- Consumes: `acp.Session`, `models.Manager`, `ops.Runner`.
- Routes: `POST /sessions`, `GET /sessions`, `DELETE /sessions/{id}`, `GET /sessions/{id}/events?after=` (SSE), `POST /sessions/{id}/prompt`, `/cancel`, `/config`, `/permissions/{requestId}`.

- [ ] **Step 1: Write failing tests:**
  - `TestSessionCreateEnsuresModelThenStartsAgent`: local model env reaches only that process.
  - `TestReconnectReplaysMissedEvents`.
  - `TestPermissionAnswerIsHumanOnlyAndAudited`: bearer tokens get `401`, and the audit has agent, tool and choice.
  - `TestTwoTabsAnswerOnce`: the second gets `409` and both views converge.
  - `TestMCPCannotAnswerPrompts`: no MCP tool reaches a permission.
  - `TestProxyTokenIsScopedToOneSession`: rejected after the session closes, and rejected for another engine.
  - `TestProxyAllowsOnlyModelPaths`: only `/v1/*` of the selected engine.
  - `TestPiAgentWithPCOffFailsClearly`: returns `pc_offline`, and nothing starts.
  - `TestRemovingCliEnginesMigrates`.
- [ ] **Step 2: Run.** `go test ./internal/hub/sessions ./internal/hub/modelproxy ./internal/hub/server`. Expected: FAIL.
- [ ] **Step 3: Implement.** The proxy listens on loopback on the Pi on a random port for each session, because Pi agents need a plain URL, and requires the session token as the API key. It forwards through the Agent to the engine.
- [ ] **Step 4: Run.** Expected: PASS.
- [ ] **Step 5: Commit** `feat: add agent sessions and scoped model access`.

### Task 22: Agent chat and customization screens `[Claude]`

**Files:**
- Create: `web/src/screens/chat/{ChatScreen.tsx,AgentPicker.tsx,ModelPicker.tsx,PromptCard.tsx,CommandList.tsx,ToolLine.tsx}`, `web/src/screens/Agents.tsx`, `web/src/screens/AgentForm.tsx`, `web/tests/e2e/agents.spec.ts`
- Modify: `web/src/screens/Chat.tsx` (removed), `web/src/screens/EngineForm.tsx`, `web/src/app/Shell.tsx`

**Interfaces:**
- Consumes: Tasks 20 and 21 routes.
- Produces: `<PromptCard>`, which Task 14 reuses for AI approvals.

- [ ] **Step 1: Write failing Playwright tests** at 390x844:
  - `choosing a local model shows loading then opens the session`.
  - `model failure shows the reason and engine output`.
  - `a typed model ID can be used`.
  - `permission card shows full parameters and every option the agent offered`.
  - `question options appear as buttons`.
  - `card survives reload and a second tab's answer clears it`.
  - `typing slash lists commands and filtering 233 commands stays responsive`.
  - `tool activity shows as a compact line`.
  - `agent crash shows the error and a new session action`.
  - `Pi agent with PC off offers turning on the PC`.
  - `test button reports success and failure before saving`.
  - `form opens with only name, command and where it runs; advanced fields are one tap away`.
  - `duplicate opens an editable copy`.
  - `env editor adds, removes and hides secret values`.
  - `export then import restores agents and lists values to re-enter`.
  - `hidden controls: an agent with no commands shows no command list`.
  - `thinking menu shows the reported options and is hidden when none exist`.
- [ ] **Step 2: Run.** `npm --prefix web run test:e2e -- agents`. Expected: FAIL.
- [ ] **Step 3: Implement the screens.** Agents and engines share one settings area. The form states that the agent may act without asking, and that PC agents have the user's rights. Plain words, with command-line detail under Advanced.
- [ ] **Step 4: Run.** Expected: PASS.
- [ ] **Step 5: Real check.** Update the Hub and Agent. `[User]` on a phone: Claude Code with a local model answers a Write prompt, runs a `/` command and answers a question; Hermes on the Pi uses a PC model; Strata as a model. Record any feature that fails, and hide it.
- [ ] **Step 6: Commit** `feat: add agent chat and customization screens`.

### Task 23: Clipboard, folders and upload locations `[Codex]`

**Files:**
- Create: `internal/agent/winfiles/archive.go`, `internal/agent/winfiles/archive_test.go`, `internal/agent/session/clipboard_windows.go`, `internal/agent/session/clipboard_other.go`, `internal/hub/files/settings.go`, `internal/hub/files/settings_test.go`, `internal/hub/server/clipboard.go`, `internal/hub/server/clipboard_test.go`, `internal/hub/store/migrations/0009_upload_settings.sql`
- Modify: `internal/hub/files/files.go`, `internal/agent/service/api.go`, `internal/agent/winfiles/http.go`

**Interfaces:**
- Routes come from `api/openapi.yaml`: `/files/folder`, `/files/archive`, `/clipboard`, `/settings/uploads`.

- [ ] **Step 1: Write failing tests:**
  - `TestArchiveStreamsFolderWithBoundedMemory`: a folder over 1 GiB of sparse files zips with heap growth under 64 MiB.
  - `TestArchiveSkipsLinksEscapingShare`.
  - `TestExtractRejectsZipSlip`: `../evil.txt` and absolute names write nothing.
  - `TestExtractStopsAtSizeLimit`: leaves no partial files.
  - `TestExtractDoesNotOverwriteWithoutConfirmation`: returns `409` listing the conflict.
  - `TestCreateFolderFollowsNameRules`: reserved names and traversal are rejected.
  - `TestClipboardRoutesAreHumanOnly`: bearer tokens get `401`, and no MCP tool matches.
  - `TestClipboardAuditHasNoContent`: the text appears in no audit row.
  - `TestClipboardNeedsSession`: returns `no_user_session`.
  - `TestClipboardRoundTripsUnicode`: Chinese and emoji survive, on Windows.
  - `TestUploadSettingsMustBeInsideShares`: an unknown share or `..` is rejected.
  - `TestUploadSettingsRemovedShareIsReported`: a location whose share was removed reads as invalid and not as a default.
- [ ] **Step 2: Run.** `go test ./internal/agent/winfiles ./internal/hub/files ./internal/hub/server`. Expected: FAIL.
- [ ] **Step 3: Implement.** Clipboard uses the Win32 clipboard API from the helper, in Unicode, limited to 1 MiB of text. Extraction limit is 20 GiB and 100,000 entries.
- [ ] **Step 4: Run.** Expected: PASS.
- [ ] **Step 5: Commit** `feat: add clipboard, folder transfer and upload locations`.

### Task 24: Transfer, camera and attachment screens `[Claude]`

**Files:**
- Create: `web/src/screens/files/{DestinationPicker.tsx,Camera.tsx,Clipboard.tsx}`, `web/src/screens/UploadSettings.tsx`, `web/tests/e2e/transfer.spec.ts`
- Modify: `web/src/screens/Files.tsx`, `web/src/screens/chat/ChatScreen.tsx`

**Interfaces:**
- Consumes: Task 23 routes, `POST /sessions/{id}/attachments` from Task 21.

- [ ] **Step 1: Write failing Playwright tests** at 390x844:
  - `camera input opens the rear camera and uploads to the camera location`.
  - `camera photo name uses the capture time and a collision keeps both`.
  - `every upload shows its destination and can change it once`.
  - `upload settings save and reject a removed share`.
  - `dated subfolder setting creates the folder`.
  - `folder download link requests a zip`.
  - `folder selection falls back to zip when the browser has no folder picker`.
  - `extract conflict asks before replacing`.
  - `send text to PC clipboard and read it back`.
  - `clipboard explains when nobody is signed in`.
  - `chat attaches a file and a photo with removable previews`.
  - `failed attachment does not send the message and can retry`.
  - `new folder can be created`.
- [ ] **Step 2: Run.** `npm --prefix web run test:e2e -- transfer`. Expected: FAIL.
- [ ] **Step 3: Implement.** Use `<input type="file" accept="image/*" capture="environment">`. Show images as previews.
- [ ] **Step 4: Run.** Expected: PASS.
- [ ] **Step 5: Real check.** `[User]` on iPhone and Android: photo to PC, photo into chat, text both ways, folder both ways.
- [ ] **Step 6: Commit** `feat: add camera, clipboard, folder and attachment screens`.

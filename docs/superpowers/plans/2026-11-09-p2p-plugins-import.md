# Node Plugins and Hub Import Implementation Plan

> **For agentic workers:** Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Sub-projects 4 and 5. Three optional plugins are switched on per node in its config: `monitor` (this node's resource use, also shown on other nodes' topology), `wol` (wake an offline peer), `capture` (the existing HDMI capture card). A settings export from the old Hub imports cleanly into a node.

**Architecture:** Plugins are compiled in and read from `plugins:` in `node.yaml`. A node advertises its plugins and its physical MAC addresses in `GET /api/v1/topology` (`node`), so peers cache them; a peer that is off can then be woken by any node with `wol` on the same LAN. The peers collector also fetches `GET /api/v1/metrics/snapshot` from online peers that advertise `monitor`.

**Tech Stack:** Go, gopsutil (already used by `internal/hub/metrics`), React 19, Playwright.

**Spec:** `docs/superpowers/specs/2026-11-09-p2p-node-design.md` (sub-projects 4 and 5, "Plugins").

## Global Constraints

- The API contract (`/metrics/snapshot`, `/peers/{dnsName}/wake`, `Topology.node`, `Peer.metrics`, `MetricsSnapshot.pi` now optional) is fixed in `api/openapi.yaml` and generated. Do not change it.
- Config shape (all optional, all off by default):
  ```yaml
  plugins:
    monitor: true
    wol:
      interface: eth0     # LAN interface for magic packets; required when wol is present
    capture: true         # Linux only; start-up fails on other OS with "the capture plugin needs Linux"
  ```
  Unknown keys are rejected (the decoder already uses `KnownFields(true)`).
- A plugin that is off: its routes answer `404 not_found`, and the UI hides its controls.
- MACs: interfaces that are up, not loopback, have a 6-byte hardware address, and whose name does not start with `tailscale`, `utun`, `docker`, `veth`, `br-`, `vEthernet`. Lower-case `aa:bb:cc:dd:ee:ff`, sorted, deduplicated, at most 8.
- All code, comments and strings in English; zh-TW only in `web/src/i18n/zh-TW.ts`.

## Review Focus

1. Wake for a peer with no cached MACs: 409 `no_mac`, message "That computer has not reported a network card yet. Turn it on once with RaspAgent running." (Task 3 test.)
2. Wake for a DNS name that is not a trusted peer: 404, no packet sent. (Task 3 test.)
3. A peer's metrics fetch fails: the peer is still `online` with its topology, `metrics` absent. (Task 2 test.)
4. Monitor off: `/api/v1/metrics` and `/api/v1/metrics/snapshot` 404; the metrics screen shows "Monitoring is off on this computer." instead of an error. (Task 2 test, Task 5 e2e.)
5. Hub export containing `host: "pi"` items imported into a node: they become `host: "pc"`, `computerId: 1`, and each is listed in `valuesToReenter` as "<name>: moved from the Raspberry Pi; check its command". (Task 4 test.)

---

### Task 1: Plugin config and node advertisement

**Files:** `cmd/raspagent/config.go` (+ `config_test.go`), `internal/node/macs.go` (+ test), `internal/hub/server/server.go` (`Deps.Plugins []string`, `Deps.MACs func() []string`), `internal/hub/server/topology.go`, `cmd/raspagent/main.go`.

**Interfaces:**
- `Config.Plugins struct{ Monitor bool; WOL *struct{ Interface string }; Capture bool }`.
- `node.MACs() []string` per Global Constraints; `node.FilterMACs(ifaces []net.Interface) []string` holds the rules so they are testable.
- `readTopology` adds `"node": {"plugins": deps.Plugins (never null), "macs": deps.MACs() (never null)}`. `Plugins` order: monitor, wol, capture.

- [ ] Tests: config parses each plugin; `wol` without `interface` errors "plugins.wol.interface is required"; `capture: true` on non-Linux errors (guard with `runtime.GOOS`); `FilterMACs` table; topology JSON has `node.plugins` and `node.macs`.
- [ ] Run, implement, run `go test ./cmd/raspagent/ ./internal/node/ ./internal/hub/server/` → PASS.
- [ ] Commit `feat: read node plugins from config and advertise them`.

### Task 2: Monitor plugin

**Files:** `internal/hub/server/metrics.go` (+ test), `internal/node/peers/peers.go` (+ test), `cmd/raspagent/main.go`.

- `registerMetrics` registers its routes only when `Deps.Monitor` is true (new bool, set from config) or when not in `ModeTailnet` (old behaviour kept).
- In `ModeTailnet` the event's `pc` is this node: `metrics.Collect`, plus GPU from the in-process agent snapshot when the agent answers; `pi` is omitted from the JSON.
- `GET /api/v1/metrics/snapshot`: one `metrics.Collect` reading, human owner only, op `metrics_get`, JSON shaped like `HostMetrics` (reuse `hostJSON`, rates null).
- `peers.View` gains `Metrics json.RawMessage json:"metrics,omitempty"`. After a valid topology fetch whose `node.plugins` contains `monitor`, GET `/api/v1/metrics/snapshot` within the same 3 s budget; body must be a JSON object; failures leave it empty. Not cached.

- [ ] Tests: routes 404 with monitor off in tailnet mode; snapshot JSON has `cpuPercent` key; peers collector attaches metrics only for monitor peers and survives a failing metrics fetch.
- [ ] Run, implement, `go test ./...` → PASS.
- [ ] Commit `feat: add the monitor plugin`.

### Task 3: Wake-on-LAN plugin

**Files:** `internal/hub/power/wol.go` (export `SendMagicPacket(ctx, iface, mac string) error`), `internal/node/peers/peers.go` (+ test), `internal/hub/server/peer_grants.go` or new `peer_power.go` (+ test), `cmd/raspagent/main.go`.

- `peers.Collector` gains `MACs(ctx, dnsName string) ([]string, error)`: trusted-peer check as in `SetGrant` (`ErrUnknownPeer`), then `node.macs` from the cached topology.
- `POST /api/v1/peers/{dnsName}/wake`, registered only when `Deps.WakeInterface != ""`; human owner, class `ops.Control`, op `peer_wake`. Sends one packet per MAC through `Deps.SendMagicPacket` (defaults to `power.SendMagicPacket`; tests inject a fake). 202 on success; unknown peer 404; no MACs 409 `no_mac` with the Review Focus message; send failure 502 `wake_failed` "Could not send the wake packet on <interface>."

- [ ] Tests: 404 when plugin off; unknown peer 404 with zero sends; no MAC 409; two MACs → two sends on the configured interface → 202.
- [ ] Run, implement, `go test ./...` → PASS.
- [ ] Commit `feat: add the Wake-on-LAN plugin`.

### Task 4: Capture plugin and Hub import

**Files:** `cmd/raspagent/main.go`, `internal/hub/agents/settings.go` (+ test), `internal/hub/server/agents.go` if needed.

- Capture: when `Plugins.Capture`, pass `Capture: capture.New(capture.Options{})` in `server.Deps` and `Close()` it on exit. The settings record's `computerId` means "the computer wired to this node's capture card"; keep the existing routes and UI unchanged.
- Import: `agents.Repository` gains `Node bool`. When true, `Import` rewrites each agent and engine with `host == "pi"` to `host = "pc"`, `computerId = r.Computer` (1), and appends `"<name>: moved from the Raspberry Pi; check its command"` to `ValuesToReenter`. `registerAgents` sets `Node: deps.IdentityMode == identity.ModeTailnet`.

- [ ] Tests: import bundle with one pi agent, one pi engine, one pc agent with `computerId: 3` → all `pc`, `computerId 1`, two "moved" entries; capture wiring compiles on all OS (build tags not needed: `capture.New` already has `process_other.go`).
- [ ] Run, implement, `go build ./... && go vet ./... && go test ./...` → PASS.
- [ ] Commit `feat: add the capture plugin and import Hub settings into a node`.

### Task 5: Plugin UI

**Files:** `web/src/screens/topology/*`, the metrics screen (find it with `grep -rl "streamMetrics\|/metrics" web/src`), `web/src/i18n/{en,zh-TW}.ts`, e2e mocks and specs.

- Peer frame (desktop and phone): when `peer.metrics` is present, one line "CPU 23% · Memory 6.1 / 16 GB" (omit a part whose value is null); `data-testid="peer-metrics-<dnsName>"`.
- Peer frame when `state !== "online"` and this node's `topology.node.plugins` includes `wol`: a "Wake" button (`peer-wake-<dnsName>`) → POST `/api/v1/peers/<dnsName>/wake`; on 202 show `role="status"` "Wake packet sent. It can take a minute."; on error show `role="alert"` with the server message.
- Metrics screen: with no `pi` in the event, show only this computer's card titled "This computer"; when `/api/v1/metrics` answers 404 show "Monitoring is off on this computer." and no error.

- [ ] E2E tests for each bullet (metrics line text, wake success, wake 409 message, Wake hidden without the wol plugin, metrics screen with no pi, metrics 404 text).
- [ ] Run, implement, `npm --prefix web run build && npx --prefix web playwright test` → PASS.
- [ ] Commit `feat: show plugin controls for monitoring and wake`.

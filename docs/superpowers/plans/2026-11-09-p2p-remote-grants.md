# Cross-node Grants and MCP Implementation Plan

> **For agentic workers:** Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** An assistant on node B operates node C, under a grant that C stores and enforces.

**Architecture:** C keeps a `remote_grants` table keyed by (peer MagicDNS name, agent id). When B starts a task for assistant X, B asks each peer that grants X for a task client (`POST /api/v1/remote-clients`). C identifies B with `whois` (node name), checks the grant, and returns a bearer token bound to B. The assistant on B then calls `https://C:8443/mcp?computer=1` directly over Tailscale; C accepts that request only when the token's bound peer equals the `whois` node of the caller. No forwarding proxy. The owner edits grants from B's topology screen; B forwards those edits to C, which stores them.

**Tech Stack:** Go, SQLite, React 19 + `@xyflow/react`, Playwright.

**Spec:** `docs/superpowers/specs/2026-11-09-p2p-node-design.md` (sub-project 3 row, "Authority to operate a node").

## Global Constraints

- The API contract in `api/openapi.yaml` (`/peers/{dnsName}/remote-grants/{agentId}`, `/remote-grants/{peer}/{agentId}`, `/remote-clients`, `/remote-clients/{id}`, `RemoteGrant`, `Peer.remoteGrants`, `Topology.remoteGrants`) is fixed and already generated. Do not change it.
- The target node checks its own grants. B never decides what B's assistant may do on C.
- A token minted for peer B is refused on C's loopback `/mcp`, and refused on C's TLS `/mcp` from any device other than B.
- A token from a local task (`peer IS NULL`) is refused on the TLS `/mcp`.
- `permission-admin` stays always denied, same as local grants (`ops.NormalizePolicy`).
- Node-to-node requests: TLS verified, no redirects, 3 s timeout for grants and clients, `Origin` set to the target's own origin on non-GET requests, response cap 1 MiB.
- All code, comments and strings in English; zh-TW only in `web/src/i18n/zh-TW.ts`.

## Review Focus

1. A remote token replayed from a third device D (owner-owned) on C's TLS `/mcp`: 403. (Task 2 `TestRemoteTokenBoundToPeer`.)
2. A remote grant deleted on C while B's task runs: the next MCP call is denied. (Task 2 `TestDeleteRemoteGrantRevokesClient`.)
3. B starts a task while C is off: the task starts with only the reachable servers, no error. (Task 3 `TestTaskSkipsUnreachablePeer`.)
4. A peer path segment that is not a MagicDNS name (`../x`, upper case, empty): 400/404 before any network call. (Task 3 `TestPeerGrantRejectsBadName`.)
5. A local bound token used on the TLS `/mcp`: 403. (Task 2 `TestLocalTokenRefusedOverTLS`.)

---

### Task 1: Remote grants storage and C-side routes

**Files:**
- Create: `internal/hub/store/migrations/0016_remote_grants.sql`; modify `internal/hub/store/store.go` (version 16) and tests asserting `user_version` → 16.
- Create: `internal/hub/grants/remote.go`, `internal/hub/grants/remote_test.go`
- Modify: `internal/hub/grants/grants.go` (`Set` live-client update gets `AND peer IS NULL`)
- Modify: `internal/hub/server/grants.go`, `internal/hub/server/topology.go` (topology `remoteGrants`)
- Test: `internal/hub/server/grants_test.go`

Migration 0016:
```sql
CREATE TABLE remote_grants(peer TEXT NOT NULL, agent_id TEXT NOT NULL, policy TEXT NOT NULL, PRIMARY KEY(peer, agent_id));
ALTER TABLE ai_clients ADD COLUMN peer TEXT;
```

**Interfaces:**
- Produces in package `grants`:
  ```go
  type RemoteGrant struct {
      Peer    string     `json:"peer"`
      AgentID string     `json:"agentId"`
      Policy  ops.Policy `json:"policy"`
  }
  func ValidPeerName(name string) bool // ^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$, len ≤ 253
  func (r Repository) ListRemote(ctx) ([]RemoteGrant, error)            // ordered by peer, agent_id
  func (r Repository) RemoteFor(ctx, peer, agentID string) (RemoteGrant, error) // sql.ErrNoRows if none
  func (r Repository) SetRemote(ctx, peer, agentID string, p ops.Policy) error   // normalizes; updates ai_clients policy WHERE peer=? AND agent_id=?
  func (r Repository) DeleteRemote(ctx, peer, agentID string) error             // sql.ErrNoRows if none; denies pending approvals and deletes ai_clients of that peer+agent
  ```
- Routes `PUT/DELETE /api/v1/remote-grants/{peer}/{agentId}` in `registerGrants`, same `run` helper and error mapping; invalid peer name → 400 `invalid_peer`. `agentId` must match `^[A-Za-z0-9]{1,64}$` else 400.
- `readTopology` adds `"remoteGrants": ListRemote(...)` (empty array, never null).

- [ ] **Step 1: Tests:** repository round trip, `ValidPeerName` table (accepts `desk.tail1.ts.net`; rejects `""`, `Desk.ts.net`, `../x`, `desk`, a 254-char name), `SetRemote` updates a live client row's policy, `DeleteRemote` deletes it and denies its pending approval; server: owner PUT → 200 body `RemoteGrant`, bad peer → 400, DELETE missing → 404, topology contains `remoteGrants`. Local `grants.Set` leaves a remote client with the same agent id untouched.
- [ ] **Step 2: Run** `go test ./internal/hub/grants/ ./internal/hub/store/ ./internal/hub/server/` → FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** → PASS.
- [ ] **Step 5: Commit** `feat: store grants for assistants on other nodes`.

### Task 2: Remote task clients and the TLS `/mcp`

**Files:**
- Modify: `internal/hub/ops/policy.go` (+ test), `internal/hub/server/server.go`, `internal/hub/server/grants.go` (or new `remote_clients.go`), `cmd/raspagent/main.go`
- Test: `internal/hub/server/remote_mcp_test.go`, `internal/hub/ops/policy_test.go`

**Interfaces:**
- Produces in `ops`:
  ```go
  func WithPeer(ctx context.Context, peer string) context.Context
  func PeerFrom(ctx context.Context) string
  func (p *PolicyDecider) CreatePeerClient(ctx, name, peer, agentID string, policy Policy) (Client, string, error) // computer_id=1, agent_id, peer set
  func (p *PolicyDecider) RevokePeerClient(ctx, id, peer string) error // sql.ErrNoRows unless the row has that peer
  ```
  `Authenticate` refuses a row unless `peer` equals `PeerFrom(ctx)` (NULL ↔ empty).
- `Deps.WhoIsNode func(ctx context.Context, remoteAddr string) (string, error)` returns the caller's MagicDNS name (trailing dot removed). Wire it in `runNode` from `tsClient.WhoIs(...).NodeName`. `Deps.SelfURL string` = the node origin (already `Deps.Origin`; reuse it, no new field).
- Routes (owner human via `TailnetMiddleware`, plus `WhoIsNode` must succeed with a `ValidPeerName`, else 403 `peer_required`):
  - `POST /api/v1/remote-clients` `{agentId}` → `RemoteFor(node, agentId)` (404 `not_found` if none) → `CreatePeerClient(name "Task from <node>", node, agentId, grant.Policy)` → 201 `{id, token, url: Origin + "/mcp?computer=1"}`.
  - `DELETE /api/v1/remote-clients/{id}` → `RevokePeerClient(id, node)`; 404 if not that peer's.
- TLS `/mcp` in `ModeTailnet` (`r.TLS != nil && r.URL.Path == "/mcp"`): refuse any `Origin` header (403); `WhoIs` login must equal owner and `WhoIsNode` must succeed (else 403 `owner_required`); then serve `routes` with `ops.WithPeer(ctx, node)`. Loopback `/mcp` keeps `PeerFrom == ""`.

- [ ] **Step 1: Tests** (server built with `ModeTailnet`, fake `WhoIs`/`WhoIsNode` keyed by `r.RemoteAddr`, `httptest` requests with `r.TLS = &tls.ConnectionState{}` for TLS):
  - `TestRemoteClientNeedsGrant`: no grant → 404; with grant → 201 with 43-char token and url ending `/mcp?computer=1`.
  - `TestRemoteTokenBoundToPeer`: token from B used over TLS from B → MCP `initialize` succeeds; from D → 403; on loopback (`r.TLS == nil`) → 401/403.
  - `TestLocalTokenRefusedOverTLS`: a `CreateBoundClient` token over TLS → 403.
  - `TestDeleteRemoteGrantRevokesClient`: after `DeleteRemote`, the token is refused.
  - `TestRevokeOnlyOwnPeerClient`: D cannot DELETE B's client (404).
- [ ] **Step 2: Run** → FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `go test ./... && go vet ./...` → PASS.
- [ ] **Step 5: Commit** `feat: let peer nodes run tasks on this node under its grants`.

### Task 3: B side — forwarding grant edits and task MCP servers

**Files:**
- Modify: `internal/node/peers/peers.go` (+ test), `internal/hub/server/topology.go` or new `internal/hub/server/peer_grants.go`, `internal/hub/server/sessions.go`, `internal/hub/server/server.go` (`Deps.Peers` interface widens), `cmd/raspagent/main.go`

**Interfaces:**
- `peers.Collector` gains `Self string` (this node's MagicDNS name) and methods:
  ```go
  func (c *Collector) SetGrant(ctx, peer, agentID string, p ops.Policy) (grants.RemoteGrant, error) // PUT {peerURL}/api/v1/remote-grants/{c.Self}/{agentID}
  func (c *Collector) DeleteGrant(ctx, peer, agentID string) error                                  // DELETE same path; 404 → sql.ErrNoRows
  type RemoteClient struct{ Peer, ID, Token, URL string }
  func (c *Collector) Clients(ctx, agentID string) []RemoteClient // for each cached peer whose View.RemoteGrants has agentID: POST {peerURL}/api/v1/remote-clients; failures skipped (logged)
  func (c *Collector) Release(ctx, rc RemoteClient) error         // DELETE {peerURL}/api/v1/remote-clients/{id}
  ```
  `peer` must be a trusted peer currently listed by `List` (owner, untagged) else `ErrUnknownPeer`; `ValidPeerName` checked first.
  `View` gains `RemoteGrants []grants.RemoteGrant json:"remoteGrants"` = entries of the fetched/cached topology's `remoteGrants` whose `peer == c.Self` (never null).
  Requests use a shared `do(ctx, method, url, body)` helper: `Origin` = peer URL on non-GET, `Content-Type: application/json`, 3 s timeout, 1 MiB cap, no redirects.
- Routes on B: `PUT/DELETE /api/v1/peers/{dnsName}/remote-grants/{agentId}` (owner human, permission-admin class, op `peer_grant_set|peer_grant_delete`); `agentId` must exist locally (404); unknown peer → 404 `not_found`; peer unreachable → 502 `peer_unreachable` with message "That computer is not answering."
- `sessions.go` `SetMCP`: after local grants, if `deps.Peers` is set, append one `acp.MCPServer{Type:"http", Name:"raspagent-" + firstLabel(peer), URL: rc.URL, Headers: Bearer rc.Token}` per `Clients(ctx, d.ID)`; `closeClient` also calls `Release` for each (5 s timeout, errors joined).

- [ ] **Step 1: Tests:** `peers`: `SetGrant` sends PUT to `/api/v1/remote-grants/b.tail1.ts.net/X` with Origin; `Clients` skips a peer that errors and returns the other; `View.RemoteGrants` filters to `Self`. Server: `TestPeerGrantRejectsBadName`, `TestPeerGrantUnreachable` → 502, `TestTaskSkipsUnreachablePeer` (fake Peers returning one client; task MCP config contains local + that remote server; Release called on close).
- [ ] **Step 2: Run** → FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `go build ./... && go vet ./... && go test ./...` → PASS.
- [ ] **Step 5: Commit** `feat: give assistants MCP servers on peer nodes that grant them`.

### Task 4: Cross-node links in the topology UI

**Files:** `web/src/screens/topology/*`, `web/src/i18n/{en,zh-TW}.ts`, `web/tests/e2e/topology-mock.ts`, `web/tests/e2e/topology.spec.ts`

Behaviour:
- Desktop: each peer frame gets a "May operate" socket (`socket-peer-<dnsName>`). Connecting a local assistant's connect handle to it PUTs `/api/v1/peers/<dnsName>/remote-grants/<agentId>` with the default policy (`read allow, control allow, high-risk approve, engine-config deny`), refetches `/peers`, and opens the same policy drawer; Save PUTs the same URL. Delete on the link label asks first, then DELETEs it.
- Links are drawn from the local assistant to the peer frame for each `peer.remoteGrants` entry, labelled like local links (`operate-label-<agentId>-peer-<dnsName>`).
- Offline/unreachable peer: its socket is disabled with the title "Turn that computer on to change this."; existing links still show.
- 502 `peer_unreachable` → `role="alert"` with the server message; nothing saved.
- This computer's frame lists incoming `topology.remoteGrants` as rows "<agentId> on <peer first label> may operate this computer" with the policy summary (read-only here; edit from that node).
- Phone list: under each local assistant, "May operate <peer name>" rows for remote grants (tap opens the policy sheet, saves through the same endpoint).

- [ ] **Step 1: E2E tests** for: connect to peer socket → PUT path/body exactly as above; label Delete → confirm → DELETE; offline peer socket disabled; 502 shows alert text "That computer is not answering."; incoming grant row text on this computer's frame; phone sheet save PUT.
- [ ] **Step 2: Run** `npx --prefix web playwright test topology` → FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `npm --prefix web run build && npx --prefix web playwright test` → PASS.
- [ ] **Step 5: Commit** `feat: link assistants to other computers on the topology screen`.

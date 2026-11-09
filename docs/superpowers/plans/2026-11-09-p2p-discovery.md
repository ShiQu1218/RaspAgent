# P2P Discovery and Topology Implementation Plan

> **For agentic workers:** Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Every node lists the owner's other RaspAgent nodes, and the topology screen shows each of them, live when on and from cache when off.

**Architecture:** The node the browser is on does the collecting (server side), so a phone needs one site and a node that is off still shows its last copy. Peers come from LocalAPI `status`; a peer counts as a node once its `GET /api/v1/topology` has answered. Node B accepts node A's request because Tailscale `whois` on A's address returns A's device owner, which is the owner. Remote frames are read-only; editing a node happens on its own site.

**Tech Stack:** Go (net/http, database/sql SQLite), React 19 + `@xyflow/react`, Playwright.

**Spec:** `docs/superpowers/specs/2026-11-09-p2p-node-design.md` (sub-project 2 row and "Decisions").

## Global Constraints

- No `tailscale.com` Go module. Extend `internal/node/tailscale.Client` only.
- Trusted peer: a non-tagged device whose owner login equals the node owner, that is not the node itself, and whose node has answered `GET /api/v1/topology` at least once.
- A node never writes another node's data. Peer data is a display cache only.
- Peer URL is `https://<peer dnsName>:<this node's port>`. All nodes use the same port.
- Peer fetch: timeout 3 s per peer, all peers in parallel, response cap 4 MiB, TLS verified against system roots, no redirects.
- At most 64 peers are fetched; the rest are ignored.
- The existing API shape is fixed in `api/openapi.yaml` (`/peers`, `Peer` schema) and already generated (`internal/api/api.gen.go`, `web/src/api/schema.d.ts`). Do not change it.
- All code, comments and copy strings in English; zh-TW strings go in the existing i18n file next to their English keys.

## Review Focus

1. A peer that returns 200 with HTML or junk JSON: must not become a peer and must not overwrite a good cache. (Task 2 test `TestJunkResponseKeepsCache`.)
2. A peer owned by another login in a shared tailnet: never fetched. (Task 1/2 test `TestOnlyOwnerPeers`.)
3. All peers off and no cache: `/api/v1/peers` returns `[]`, topology screen shows only this computer, no error. (Task 4 e2e "no peers".)
4. One peer hangs: the response still arrives in about 3 s with the others. (Task 2 test `TestSlowPeerTimesOut`.)
5. The peer's topology text (assistant names) is rendered as text, never HTML. (React default; Task 4 must not use `dangerouslySetInnerHTML`.)

---

### Task 1: LocalAPI peers

**Files:**
- Modify: `internal/node/tailscale/client.go`
- Test: `internal/node/tailscale/client_test.go`

**Interfaces:**
- Produces:
  ```go
  type Peer struct {
      DNSName    string // trailing dot removed
      HostName   string
      OS         string
      OwnerLogin string // "" when tagged
      Tagged     bool
      Online     bool
  }
  func (c *Client) Peers(ctx context.Context) ([]Peer, error)
  ```

- [ ] **Step 1: Test `TestPeers`** with the existing fake transport. Status JSON has `Self` plus `Peer` map of three entries keyed by node key, each with `DNSName`, `HostName`, `OS`, `UserID`, `Tags`, `Online`, and a `User` map. Assert: three peers sorted by DNSName, trailing dot gone, the tagged one has `OwnerLogin == ""`, `Online` copied.
- [ ] **Step 2: Run** `go test ./internal/node/tailscale/` → FAIL (undefined `Peers`).
- [ ] **Step 3: Implement** by adding `Peer map[string]{DNSName, HostName, OS, UserID json.Number, Tags []string, Online bool}` to `statusResponse` and reusing its `User` map. Peers with an empty DNSName are skipped.
- [ ] **Step 4: Run** → PASS.
- [ ] **Step 5: Commit** `feat: list Tailscale peers from LocalAPI status`.

### Task 2: Peer collector with cache

**Files:**
- Create: `internal/node/peers/peers.go`, `internal/node/peers/peers_test.go`
- Create: `internal/hub/store/migrations/0015_peer_cache.sql`
- Modify: `internal/hub/store/store.go` (version 15 step, accept 15 in the switch), and every store test that asserts `user_version == 14` → 15.

**Interfaces:**
- Consumes: `tailscale.Peer` (Task 1).
- Produces:
  ```go
  type View struct {
      Name      string          `json:"name"`
      DNSName   string          `json:"dnsName"`
      URL       string          `json:"url"`
      OS        string          `json:"os"`
      State     string          `json:"state"` // online | offline | unreachable
      FetchedAt *time.Time      `json:"fetchedAt,omitempty"`
      Topology  json.RawMessage `json:"topology,omitempty"`
  }
  type Collector struct {
      List  func(context.Context) ([]tailscale.Peer, error)
      Owner string
      Port  int
      Fetch func(ctx context.Context, url string) ([]byte, error) // nil → default HTTPS client
      DB    *sql.DB
      Now   func() time.Time // nil → time.Now
  }
  func (c *Collector) Views(ctx context.Context) ([]View, error)
  ```

Migration 0015:
```sql
CREATE TABLE peer_cache(dns_name TEXT PRIMARY KEY, topology TEXT NOT NULL, fetched_at TEXT NOT NULL);
```

`Views` algorithm:
1. `List`; keep peers with `!Tagged && OwnerLogin == Owner`; cap at 64.
2. For each online peer, in parallel with a 3 s context, fetch `URL + "/api/v1/topology"`. A body is valid only if it decodes as a JSON object containing an `assistants` array. Valid → upsert cache, state `online`. Invalid or error → state `unreachable`.
3. Offline peers → state `offline`.
4. Attach the cached topology and `fetched_at` to non-online peers. Drop peers that have neither a fresh valid body nor a cache row.
5. Sort by Name. `Name` is the first label of DNSName.

Default fetcher: `http.Client{Timeout: 3s, CheckRedirect: ErrUseLastResponse}`, status must be 200, body read through `io.LimitReader(4<<20 + 1)` and rejected if over 4 MiB.

- [ ] **Step 1: Tests** (fake `List` and `Fetch`, real store from `store.Open(t.TempDir())`):
  - `TestOnlyOwnerPeers`: peers of another login and tagged peers are never passed to Fetch.
  - `TestOnlineFetchCaches`: online peer → state `online`, Topology equals body, a row exists in `peer_cache`.
  - `TestOfflineUsesCache`: second call with peer offline → state `offline`, same Topology, FetchedAt from the first call.
  - `TestNeverAnsweredIsHidden`: online peer whose fetch errors and has no cache → not in result.
  - `TestJunkResponseKeepsCache`: fetch returns `<html>` after a good one → state `unreachable`, Topology is the earlier good body.
  - `TestSlowPeerTimesOut`: one Fetch blocks until ctx done; `Views` returns within 4 s with the other peer `online`.
  - Default fetcher test with `httptest.NewTLSServer` (inject its client via a package var `httpClient`): 302 is an error, over 4 MiB is an error.
- [ ] **Step 2: Run** `go test ./internal/node/peers/ ./internal/hub/store/` → FAIL.
- [ ] **Step 3: Implement** migration, store step and `Collector`.
- [ ] **Step 4: Run** → PASS.
- [ ] **Step 5: Commit** `feat: collect peer node topology with an offline cache`.

### Task 3: `/api/v1/peers` route and node wiring

**Files:**
- Modify: `internal/hub/server/server.go` (Deps field), `internal/hub/server/topology.go` (route, layout key regex)
- Test: `internal/hub/server/topology_test.go`
- Modify: `cmd/raspagent/main.go`; test in `cmd/raspagent` if a start-up test exists there.

**Interfaces:**
- Consumes: `peers.Collector.Views` (Task 2).
- Produces: `Deps.Peers interface{ Views(context.Context) ([]peers.View, error) }`; `GET /api/v1/peers` → JSON array, `[]` when `Deps.Peers` is nil.

- [ ] **Step 1: Tests:** `TestPeersRoute` — with a fake Peers returning one view, owner gets 200 and the array; a request with an `Authorization` header gets 401 `human_required`; nil Peers returns `[]`. `TestLayoutAcceptsPeerKey` — `PUT /api/v1/topology/layout` with key `peer:desk.tail1.ts.net` → 204.
- [ ] **Step 2: Run** `go test ./internal/hub/server/ -run 'Peers|PeerKey'` → FAIL.
- [ ] **Step 3: Implement** the route inside `registerTopology` using its `run` helper with op `peers_read`, class `ops.Read`. Extend `layoutKey` with `|peer:[a-z0-9.-]{1,253}`. In `runNode`, build `&peers.Collector{List: tsClient.Peers, Owner: owner, Port: cfg.Port, DB: s.DB}` and pass it as `Deps.Peers`.
- [ ] **Step 4: Run** `go test ./... && go vet ./...` → PASS (including `internal/api` contract test).
- [ ] **Step 5: Commit** `feat: serve the owner's peer nodes to the topology screen`.

### Task 4: Peer frames in the topology UI

**Files:**
- Modify: `web/src/screens/topology/` (`model.ts` or `graph.ts` for data, `TopologyCanvas.tsx`, `TopologyList.tsx`, `nodes.tsx`, `topology.css`, `Topology.tsx`)
- Modify: i18n strings file (English + zh-TW)
- Modify: `web/tests/e2e/topology-mock.ts`, `web/tests/e2e/topology.spec.ts`

**Interfaces:**
- Consumes: `GET /api/v1/peers` → `components["schemas"]["Peer"][]`.

Behaviour:
- The topology screen loads `/topology` and `/peers` together. A failed `/peers` shows the local topology and nothing else (no error banner).
- Each peer gets one read-only frame after this computer's frame, titled with `name`, showing its assistants and models as cards and its grants as "May operate" rows/labels, the same look as local cards. Not draggable cards, no sockets, no palette drop, no edit drawer.
- State badge in the frame header: online → nothing extra; offline → "Off · last seen <relative time>"; unreachable → "Not answering · last seen <relative time>". Offline and unreachable frames are greyed (reduced opacity, still readable contrast ≥ 4.5:1 for text).
- Each peer frame has a link "Open on <name>" to `${url}/#/topology` (`rel="noopener"`, new tab).
- The peer frame can be moved on desktop; its position saves under layout key `peer:<dnsName>`.
- Phone list: one section per peer after this computer, heading level 2 with the peer name, same rows as local but not tappable.
- Test ids: `topology-peer-<dnsName>`, `peer-state-<dnsName>`, `peer-open-<dnsName>`.

- [ ] **Step 1: E2E tests** (mock `/api/v1/peers` in `topology-mock.ts`, default one online peer `desk.tail1.ts.net` with one assistant "Codex" and one offline peer `nas.tail1.ts.net`):
  - phone: headings are `[/^This computer/, "desk", "nas"]`; `peer-state-nas.tail1.ts.net` contains "Off"; peer rows are not buttons.
  - desktop: `topology-peer-desk.tail1.ts.net` contains "Codex"; dragging that card does not create a PUT to `/agents`; `peer-open-desk.tail1.ts.net` has href `https://desk.tail1.ts.net:8443/#/topology`.
  - no peers: `/peers` returns `[]` → only this computer's frame; `/peers` returns 500 → same, and no `role="alert"`.
  - moving the peer frame header PUTs layout with key `peer:desk.tail1.ts.net`.
- [ ] **Step 2: Run** `npx --prefix web playwright test topology` → new tests FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `npm --prefix web run build && npx --prefix web playwright test` → PASS.
- [ ] **Step 5: Commit** `feat: show the owner's other nodes on the topology screen`.

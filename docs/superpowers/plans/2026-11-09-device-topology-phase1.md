# Device Topology Phase 1 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Pin AI assistants and local models to one computer, store per-link control grants, and give each assistant one MCP server per computer it may operate.

**Architecture:** Definitions keep `host: "pc" | "pi"` and gain `computerId`. Repositories filter by the request's computer scope. A new `grants` package stores `(agent, computer, policy)`. At task start the Hub creates one temporary MCP client per grant, bound to that computer, with the grant's policy; authentication refuses a bound token on any other computer.

**Tech Stack:** Go 1.27, SQLite (`modernc` driver, `foreign_keys(1)`), oapi-codegen (`go generate ./internal/api`), openapi-typescript (`npm --prefix web run gen`).

**Spec:** `docs/superpowers/specs/2026-11-09-device-topology-design.md` (sections Data model, Migration, Permission enforcement, API, Errors). Phase 2 (topology screen) and phase 3 (cross-computer models) are out of scope.

## Global Constraints

- All code, comments, identifiers and commit messages in English.
- No new Go or npm dependencies.
- `host` stays `"pc" | "pi"`. `computerId` is required (> 0, an existing `agent_pairing.id`) for `"pc"` and must be `0`/absent for `"pi"`.
- Policy values are the existing five-class `ops.Policy`; `permission_admin` is always `deny` and never accepted from input (reuse the rules in `PolicyDecider.SetPolicy`).
- New endpoints are owner-only: a human identity and no `Authorization` header, as in `registerSessions`' `run` helper. MCP and external AI tokens are refused.
- MCP servers are only given to assistants whose `Start` contains `@agentclientprotocol/claude-agent-acp`.
- Temporary MCP server name: `raspagent-computer-<id>`. Temporary client name: `Task on computer <id>` (≤ 64 chars).
- Migration is `0013_control_grants.sql`, `PRAGMA user_version = 13`.

## Review Focus

1. **Bound token replayed on another computer** (changing `?computer=` in the URL): must get 401/denied, never the other computer's tools. Test in Task 3.
2. **A task fails to start after some clients were created:** every temporary client created so far is revoked. Test in Task 4 (extend the existing `failStart` case to two grants).
3. **Computer unpaired while grants exist:** grants cascade-delete; the next task start gets no server for it. Test in Task 2.
4. **Import of a settings bundle whose `computerId` does not exist here:** pinned to the importing scope's computer, not rejected. Test in Task 1.
5. **Editing a `"pc"` definition from another computer's scope:** returns 404, and cannot silently re-pin it. Test in Task 1.

---

### Task 1: Pin definitions to a computer

**Files:**
- Create: `internal/hub/store/migrations/0013_control_grants.sql`
- Modify: `internal/hub/store/store.go` (embed + `version < 13` block, same shape as 12)
- Modify: `internal/hub/agents/agents.go`, `internal/hub/agents/settings.go`, `internal/hub/engines/definition.go`, `internal/hub/engines/engines.go`
- Modify: `internal/hub/server/agents.go:38-39`, `internal/hub/server/computers.go:35,45`, `internal/hub/server/engines.go:146`, `internal/hub/server/sessions.go:57` (pass `Computer: computerID(deps)`)
- Modify: `api/openapi.yaml` (add `computerId: { type: integer, format: int64, minimum: 0 }` to Agent, AgentDefinition, AgentInput, Engine, EngineDefinition, EngineInput), regenerate `internal/api/api.gen.go` and `web/src/api/schema.d.ts`
- Test: `internal/hub/store/grants_migration_test.go`, `internal/hub/agents/scope_test.go`, `internal/hub/engines/scope_test.go`

**Interfaces:**
- Produces: `agents.Definition.ComputerID int64 \`json:"computerId,omitempty"\``; `engines.Definition.ComputerID` (same tag); `agents.Repository{DB *sql.DB; Computer int64}` and `engines.Repository{DB; Computer}` where `Computer == 0` means unscoped (all definitions, used by export and phase 2).
- Produces: table `control_grants(agent_id TEXT NOT NULL REFERENCES agents(id) ON DELETE CASCADE, computer_id INTEGER NOT NULL REFERENCES agent_pairing(id) ON DELETE CASCADE, policy TEXT NOT NULL, PRIMARY KEY(agent_id, computer_id))`; column `ai_clients.computer_id INTEGER REFERENCES agent_pairing(id) ON DELETE CASCADE` (NULL = unbound).

- [ ] **Step 1: Write the failing migration test** `TestControlGrantsMigrationPinsPCAndGrantsPiAgents`: build a v12 DB the way `computers_test.go` does, with pairings 1 and 2, agent `a1` (`host:"pc"`), agent `a2` (`host:"pi"`), engine `e1` (`host:"pc"`); open with `Open`. Assert `json_extract(definition,'$.computerId')` is `1` for `a1` and `e1` and NULL for `a2`; `control_grants` has exactly rows `(a2,1)` and `(a2,2)` with policy equal to `json.Marshal(ops.DefaultPolicy())`; `a1` has no rows; `PRAGMA user_version` is 13.
- [ ] **Step 2: Run** `go test ./internal/hub/store -run TestControlGrantsMigration` → FAIL (no such table).
- [ ] **Step 3: Write `0013_control_grants.sql`** creating both schema items, `UPDATE agents/engines SET definition=json_set(definition,'$.computerId',1) WHERE json_extract(definition,'$.host')='pc'`, and `INSERT INTO control_grants SELECT a.id, p.id, '<DefaultPolicy JSON>' FROM agents a CROSS JOIN agent_pairing p WHERE json_extract(a.definition,'$.host')='pi'`. Copy the policy JSON literal from the marshalled `DefaultPolicy()` so the test equality holds. Wire it in `store.go`.
- [ ] **Step 4: Run** the migration test → PASS.
- [ ] **Step 5: Write failing scope tests** in `agents/scope_test.go`:
  - `TestScopedListShowsPiAndOwnComputer`: saved `pi`, `pc@1`, `pc@2`; `Repository{Computer:2}.List` returns the `pi` and `pc@2` IDs only; `Computer:0` returns all three.
  - `TestScopedGetHidesOtherComputer`: `Repository{Computer:2}.Get("pc@1")` returns an error satisfying `errors.Is(err, sql.ErrNoRows)`.
  - `TestSaveDefaultsComputerToScope`: saving `host:"pc"` with `ComputerID:0` through `Repository{Computer:2}` stores `2`; saving `host:"pi"` with `ComputerID:3` fails `Validate`; saving `host:"pc", ComputerID: 9` (unpaired) fails.
  - `TestImportPinsUnknownComputerToScope`: importing a bundle with `computerId: 9` into `Computer:2` stores `2`.
  - Same four for engines in `engines/scope_test.go`.
- [ ] **Step 6: Run** `go test ./internal/hub/agents ./internal/hub/engines` → FAIL.
- [ ] **Step 7: Implement.** Add the field; validation of the host/computer rule goes in `engines.ValidateProcess` (shared by both). The existence check needs the DB, so do it in `Save`/`Import` (`SELECT 1 FROM agent_pairing WHERE id=?`). Filter in `List`/`Get` in Go after decoding (`d.Host == "pi" || r.Computer == 0 || d.ComputerID == r.Computer`), returning `sql.ErrNoRows` from `Get` on mismatch. `Save` with `old` hidden by scope must also return `sql.ErrNoRows` (Review Focus 5). Pass `Computer: computerID(deps)` at every construction listed under Files; `update/export.go` and `agents/settings.go` export stay unscoped.
- [ ] **Step 8: Regenerate API types:** `go generate ./internal/api` and `npm --prefix web run gen`; `go build ./...` and `npm --prefix web run build` succeed.
- [ ] **Step 9: Run** `go test ./...` → PASS. Existing tests that save a `pc` definition without `computerId` through an unscoped repository must now set `ComputerID: 1`; fix those tests, not the rule.
- [ ] **Step 10: Commit** `feat: pin assistants and local models to a computer`

### Task 2: Grants repository and owner API

**Files:**
- Create: `internal/hub/grants/grants.go`, `internal/hub/grants/grants_test.go`
- Create: `internal/hub/server/grants.go`, `internal/hub/server/grants_test.go`
- Modify: `internal/hub/ops/policy.go` (extract validation), `internal/hub/server/computers.go` (register routes once, in `registerComputers`, not per scope)
- Modify: `api/openapi.yaml` (`Grant` schema and three paths), regenerate both clients

**Interfaces:**
- Consumes: `control_grants` table from Task 1.
- Produces:
  - `ops.NormalizePolicy(p Policy) (Policy, error)`: the checks now inside `SetPolicy`, returning the saved form (`permission_admin` forced to `deny`). `SetPolicy` calls it.
  - `grants.Grant{AgentID string \`json:"agentId"\`; ComputerID int64 \`json:"computerId"\`; Policy ops.Policy \`json:"policy"\`}`
  - `grants.Repository{DB *sql.DB}` with `List(ctx) ([]Grant, error)`, `ForAgent(ctx, agentID string) ([]Grant, error)` (ordered by computer), `Set(ctx, agentID string, computerID int64, p ops.Policy) error` (upsert, validates via `NormalizePolicy`), `Delete(ctx, agentID string, computerID int64) error` (`sql.ErrNoRows` when absent).
  - HTTP: `GET /api/v1/grants` → `200 []Grant`; `PUT /api/v1/grants/{agentId}/{computerId}` body `{"policy":{...}}` → `200 Grant`; `DELETE` same path → `204`. Unknown agent or computer → `404 not_found`; invalid policy → `400 invalid_policy`.

- [ ] **Step 1: Write failing repository tests:** `TestSetUpsertsAndForcesPermissionAdminDeny`, `TestSetRejectsUnknownAgentOrComputer` (FK error surfaces as `sql.ErrNoRows`-wrapped error the handler maps to 404), `TestDeletingAgentOrUnpairingCascades` (delete `agents` row and `agent_pairing` row; `List` is empty — Review Focus 3).
- [ ] **Step 2: Run** `go test ./internal/hub/grants` → FAIL.
- [ ] **Step 3: Implement** `NormalizePolicy` and the repository.
- [ ] **Step 4: Run** → PASS; `go test ./internal/hub/ops` still PASS.
- [ ] **Step 5: Write failing handler tests:** `TestGrantsCRUDForOwner` (PUT then GET shows it, DELETE then GET is empty); `TestGrantsRefuseAITokens` (a request with `Authorization: Bearer <valid MCP token>` gets 401 `human_required` on all three); `TestGrantsUnknownComputer404`.
- [ ] **Step 6: Run** `go test ./internal/hub/server -run TestGrants` → FAIL.
- [ ] **Step 7: Implement** the handlers. Writes go through `runner.Run` with `Op: "grant_set" | "grant_delete"`, `Class: ops.PermissionAdmin`, `Target: "hub"`, human actor, so they are audited like other admin changes.
- [ ] **Step 8: Run** `go test ./...` → PASS.
- [ ] **Step 9: Commit** `feat: store per-computer control grants`

### Task 3: Computer-bound MCP clients

**Files:**
- Modify: `internal/hub/ops/policy.go`
- Test: `internal/hub/ops/bound_client_test.go`, `internal/hub/server/computers_test.go` (new case)

**Interfaces:**
- Consumes: `ai_clients.computer_id` from Task 1, `NormalizePolicy` from Task 2.
- Produces: `(*PolicyDecider).CreateBoundClient(ctx, name string, computerID int64, p Policy) (Client, string, error)`. `Authenticate` keeps its signature and refuses (`ErrDenied`) a bound client when `store.ComputerID(ctx) != computer_id`. Unbound clients behave as today. `Clients` lists unbound clients only, so temporary task clients do not appear in the External AI access screen.

- [ ] **Step 1: Write failing tests:** `TestBoundClientAuthenticatesOnlyOnItsComputer` (`Authenticate` with `store.WithComputer(ctx,2)` → OK, with computer 1 → `ErrDenied`); `TestBoundClientUsesGivenPolicy` (`Policy(id)` equals the normalized input); `TestClientsHidesBoundClients`.
- [ ] **Step 2: Run** `go test ./internal/hub/ops -run Bound` → FAIL.
- [ ] **Step 3: Implement.** One `INSERT` with the policy and `computer_id`; `Authenticate` selects `computer_id` alongside `id`.
- [ ] **Step 4: Write the failing end-to-end case** `TestBoundTokenRefusedOnOtherComputerEndpoint` in `server/computers_test.go`: create a bound client for computer 2, call `system_status` over `/mcp?computer=2` → success; same token on `/mcp?computer=1` and `/mcp` → 401 (Review Focus 1).
- [ ] **Step 5: Run** `go test ./internal/hub/...` → PASS.
- [ ] **Step 6: Commit** `feat: bind task MCP clients to one computer`

### Task 4: One MCP server per grant at task start

**Files:**
- Modify: `internal/hub/server/sessions.go:59-74`
- Modify: `internal/hub/server/session_mcp_test.go`

**Interfaces:**
- Consumes: `grants.Repository.ForAgent` (Task 2), `CreateBoundClient` (Task 3), `deps.Policy.Revoke`.
- Produces: no new names. The `SetMCP` closure returns one `acp.MCPServer{Type:"http", Name:"raspagent-computer-<id>", URL: HubURL+"/mcp?computer=<id>", Headers: Bearer token}` per grant, and a closer that revokes every client it created.

- [ ] **Step 1: Update the existing test** `TestPiClaudeReceivesMCPAndRunsWindowsCommandAfterApproval` so it first `PUT`s a grant for `claude` → computer 2; its assertions stay. Add to the same file:
  - `TestPCHostedClaudeReceivesOneServerPerGrant`: a `pc@2` Claude definition with grants to computers 1 and 2 started from `?computer=2` gets exactly two servers named `raspagent-computer-1` and `raspagent-computer-2` with matching URLs, and the token in each authenticates only on its own computer.
  - `TestNoGrantMeansNoMCPServers`: no grants → `MCPServers` is empty and `policy.Clients` is unchanged.
  - `TestNonClaudeAssistantGetsNoMCP`: a definition whose `Start` lacks the adapter package gets none even with grants.
  - In the `failStart` branch, use two grants and assert no `ai_clients` rows remain (query the table directly, since `Clients` now hides bound clients — Review Focus 2).
  - `TestTaskEndRevokesClients`: after `DELETE /api/v1/sessions/{id}`, `ai_clients` has no rows for that task.
- [ ] **Step 2: Run** `go test ./internal/hub/server -run 'MCP|Grant|Revokes'` → FAIL.
- [ ] **Step 3: Implement.** Drop the `d.Host != "pi"` condition, keep the adapter check, loop over `ForAgent(ctx, d.ID)`. On any error mid-loop, revoke the clients already created and return the error.
- [ ] **Step 4: Run** `go test ./...` → PASS.
- [ ] **Step 5: Commit** `feat: give assistants one MCP server per granted computer`

### Task 5: Moving a working assistant is refused

**Files:**
- Modify: `internal/hub/server/agents.go` (the update handler)
- Test: `internal/hub/server/agents_test.go`

**Interfaces:**
- Consumes: the scope's `*sessions.Manager` (`manager.List()` already exposes live sessions with their agent ID).
- Produces: `PUT /api/v1/agents/{id}` returns `409 assistant_busy` with message `This assistant is working. End its task first.` when `computerId` or `host` changes while a live session uses that agent.

- [ ] **Step 1: Write the failing test** `TestMovingWorkingAssistantReturns409`: start a session for `pc@2`, PUT the same definition with `computerId: 1` → 409 and the stored definition still has `computerId: 2`; after ending the session the same PUT → 200.
- [ ] **Step 2: Run** → FAIL.
- [ ] **Step 3: Implement** the check before `repo.Save`, under the handler's existing `mu`. Add `409 assistant_busy` to the endpoint in `api/openapi.yaml`.
- [ ] **Step 4: Run** `go test ./...` and `npm --prefix web run build` → PASS.
- [ ] **Step 5: Commit** `feat: refuse moving an assistant with a live task`

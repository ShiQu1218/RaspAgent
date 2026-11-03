# RaspAgent UI Redesign Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Replace the web UI with the RaspAgent product defined in the spec, and persist task history on the Pi.

**Architecture:** Rebuild on the existing React, Vite and hash routing. A new `web/src/ui/` design system holds all visual decisions; screens compose it. Task history is a new repository inside the Hub, written through by `internal/hub/sessions`.

**Tech Stack:** Go, SQLite migrations, OpenAPI, React 19, TypeScript, Playwright, `react-markdown`, `remark-gfm`.

**Spec:** `docs/superpowers/specs/2026-11-03-raspagent-ui-redesign-design.md`

**Who does what:** The user assigned implementation to Codex, with Claude owning appearance. Claude does Tasks 1 and 7. Codex does Tasks 2 to 6.

## Global Constraints

- All code, comments and commit messages in English. zh-TW appears only in `web/src/i18n/zh-TW.ts`.
- Screens never use raw colors, fonts or new visual decisions: only `web/src/ui/` primitives and tokens from `tokens.css`. Layout-only CSS beside a screen is allowed.
- The only new dependencies are `react-markdown` and `remark-gfm`.
- Old vocabulary (session, agent, engine, share, hub, token, MCP) never appears in visible copy.
- No service, path, Go module, environment variable or MCP server renames.
- Keep existing `data-testid` values where the element still exists.
- Touch targets at least 44px. Every dialog, sheet and drawer supports Escape and returns focus.

## Review Focus

- Computer goes offline mid-send: progress line reports it in plain language and the draft prompt is not lost. Test in Task 3.
- Drawer opened on a task with a very long title or thousands of history rows: titles truncate, list pages. Test in Task 3.
- Hub restarts during a live task: the record shows as ended, and an open conversation switches to read-only rather than spinning. Tests in Tasks 2 and 3.
- History write failure, such as a full SD card: the live task continues. Test in Task 2.
- Assistant returns Markdown with raw HTML or `javascript:` links: rendered inert. Test in Task 3.

---

### Task 1: Design system, shell and routing (Claude)

**Files:**
- Create: `web/src/ui/tokens.css`, `web/src/ui/ui.css`, `web/src/ui/Icon.tsx`, `web/src/ui/primitives.tsx`, `web/src/ui/Sheet.tsx`, `web/src/app/Drawer.tsx`, `web/src/app/routes.ts`
- Modify: `web/src/app/Shell.tsx`, `web/src/main.tsx`, `web/index.html`, `web/package.json`, `web/src/i18n/en.ts`, `web/src/i18n/zh-TW.ts`

**Interfaces:**
- Produces: `Button`, `IconButton`, `Sheet`, `Menu`, `ListGroup`, `ListRow`, `Field`, `Disclosure`, `StatusDot`, `Gauge`, `Icon`, `Alert` from `web/src/ui`.
- Produces: `parseRoute(hash: string): Route` and `useRoute(): Route` from `web/src/app/routes.ts`, where `Route` is `{ name: "new" | "work" | "files" | "computer" | "approvals" | "settings" | "welcome"; params: string[] }`, with the redirects from the spec.

- [ ] **Step 1:** Implement tokens and primitives with the spec's exact values.
- [ ] **Step 2:** Implement the drawer and shell, overlay under 1024px and sidebar from 1024px. Old screens stay mounted through their routes until replaced. The drawer lists `/sessions` until Task 3 switches it to `/work`.
- [ ] **Step 3:** Rewrite shared copy with the vocabulary and product name.
- [ ] **Step 4:** Run `npm run build`. Expected: passes.
- [ ] **Step 5:** Commit: `feat: add RaspAgent design system and drawer shell`.

### Task 2: Task history backend (Codex)

**Files:**
- Create: `internal/hub/store/migrations/0010_work_history.sql`, `internal/hub/work/` (repository, retention, HTTP handlers, tests)
- Modify: `internal/hub/sessions/`, the `/chat` handler, `internal/hub/server/`, `api/openapi.yaml`, `web/src/api/schema.d.ts`, `docs/security.md`

**Interfaces:**
- Produces: the `/work` endpoints, the `prompt` session event, the `workId` request field and `work` stream event on `/chat`, all as defined in the spec.

- [ ] **Step 1:** Write failing tests:
  - events stored in order with text coalesced
  - thought, usage, commands and config not stored
  - `GET /work` merges live state and pages by `before`
  - `DELETE /work/{id}` closes a live task
  - `DELETE /work` keeps live tasks
  - non-human identities get 403 on every `/work` route and no MCP tool exposes history
  - retention prunes older records; forever keeps them
  - Hub start marks open records ended
  - a failing repository leaves the live task working
- [ ] **Step 2:** Run `go test ./internal/hub/...`. Expected: FAIL.
- [ ] **Step 3:** Implement. Store the retention setting with the existing settings pattern and expose it with `GET` and `PUT /settings/history`.
- [ ] **Step 4:** Run `go test ./...` and `npm run gen` in `web`. Expected: tests pass and the schema regenerates.
- [ ] **Step 5:** Commit: `feat: persist task history on the hub`.

### Task 3: New task and conversation (Codex)

**Files:**
- Create: `web/src/screens/work/NewTask.tsx`, `Conversation.tsx`, `Composer.tsx`, `TargetSheet.tsx`, `Message.tsx`, `ToolSteps.tsx`, `ApprovalCard.tsx`, `useSendTask.ts`, `work.css`
- Delete: `web/src/screens/chat/` once replaced, keeping and moving `sessionState.ts` and `useSession.ts`
- Test: `web/tests/e2e/chat.spec.ts`, `web/tests/e2e/permissions.spec.ts`

**Interfaces:**
- Consumes: `web/src/ui`, `useRoute`, the `/work` API.
- Produces: `useSendTask(): { send(text, target, attachments): Promise<void>; progress: string | null; error: string | null }`.

- [ ] **Step 1:** Write failing Playwright tests:
  - sending while off wakes, starts, navigates to `#/work/:id` and displays the prompt
  - going offline mid-send keeps the draft
  - the picker starts and stops a local model
  - Markdown renders tables and code with a copy button
  - `<script>` and `javascript:` links stay inert
  - the approval card shows pink background `rgb(255, 240, 244)` and answers
  - End task requires confirmation
  - switching tasks through the drawer does not close the previous one
  - an ended task shows no composer
  - a Hub restart turns an open conversation read-only
  - a 300-character title truncates in the drawer
- [ ] **Step 2:** Run `npm run test:e2e -- chat permissions`. Expected: FAIL.
- [ ] **Step 3:** Implement per the spec's New task and Task conversation sections, and switch the drawer to `GET /work`.
- [ ] **Step 4:** Run the same command. Expected: PASS.
- [ ] **Step 5:** Commit: `feat: rebuild task composer and conversation`.

### Task 4: Computer and Files (Codex)

**Files:**
- Create: `web/src/screens/computer/Computer.tsx`, `web/src/screens/files/FilesScreen.tsx`, `UploadSheet.tsx`, `TransferTray.tsx`
- Delete: `web/src/screens/Home.tsx`, `Metrics.tsx`, `Files.tsx`, `files/DestinationPicker.tsx`, `files/UploadPanel.tsx` once replaced
- Test: `web/tests/e2e/power.spec.ts`, `metrics.spec.ts`, `files.spec.ts`, `transfer.spec.ts`

**Interfaces:**
- Consumes: `web/src/ui`, existing `files/transfer.ts`, `files/Clipboard.tsx`, `files/Camera.tsx`.

- [ ] **Step 1:** Update tests for the spec's Computer and Files sections, removing one-shot destination cases and adding upload into the viewed folder.
- [ ] **Step 2:** Run the specs. Expected: FAIL.
- [ ] **Step 3:** Implement. Pairing and version display move to Task 5's sections.
- [ ] **Step 4:** Run the specs. Expected: PASS.
- [ ] **Step 5:** Commit: `feat: rebuild computer and files screens`.

### Task 5: Settings and first run (Codex)

**Files:**
- Create: `web/src/screens/settings/SettingsIndex.tsx` and one file per section from the spec
- Modify and move: `AgentForm.tsx`, `EngineForm.tsx`, `Agents.tsx`, `Engines.tsx`, `Shares.tsx`, `UploadSettings.tsx`, `AIClients.tsx`, `PolicyEditor.tsx`, `Activity.tsx` into `settings/`; `Setup/Wizard.tsx`
- Delete: `web/src/app/SetupTabs.tsx`
- Test: `web/tests/e2e/agents.spec.ts`, `engines.spec.ts`, `setup.spec.ts`

**Interfaces:**
- Consumes: `web/src/ui`, `GET` and `PUT /settings/history`, `DELETE /work`.

- [ ] **Step 1:** Update tests: index shows current values; a form opens with Advanced closed; Back leaves a form; retention saves; delete-all confirms; wizard has four steps and advances on pairing; the BIOS checklist is hidden until wake fails.
- [ ] **Step 2:** Run the specs. Expected: FAIL.
- [ ] **Step 3:** Implement per the spec's Settings and First run sections.
- [ ] **Step 4:** Run the specs. Expected: PASS.
- [ ] **Step 5:** Commit: `feat: rebuild settings and first-run setup`.

### Task 6: Cleanup and screenshots (Codex)

**Files:**
- Create: `web/tests/e2e/screenshots.spec.ts`
- Delete: `web/src/styles.css` after moving any required rule
- Modify: `web/src/main.tsx`, `README.md`, `README.zh-TW.md`, `docs/troubleshooting.md`

- [ ] **Step 1:** Add the screenshot spec for every screen at 390×844 and 1280×800 in zh-TW, saved to `web/test-results/screens/`.
- [ ] **Step 2:** Remove dead CSS and code. Update docs to the new names and navigation paths.
- [ ] **Step 3:** Run `npm run build`, `npm run test:e2e`, `go test ./...`. Expected: all pass.
- [ ] **Step 4:** Commit: `chore: remove old UI and document RaspAgent navigation`.

### Task 7: Visual verification (Claude)

- [ ] **Step 1:** Run the screenshot spec and inspect every image against the spec.
- [ ] **Step 2:** Fix drift directly in the code.
- [ ] **Step 3:** Run the full test suite, then a final code review of the branch.
- [ ] **Step 4:** Commit: `fix: align screens with the RaspAgent visual system`.

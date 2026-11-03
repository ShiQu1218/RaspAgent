# RaspAgent UI redesign

Date: 2026-11-03. The user chose every product decision below in conversation and asked implementation to proceed without further review.

## Product definition

- **Name:** RaspAgent. Only user-visible text changes. Services, install paths, the Go module, `RASPAGENT_*` variables and the MCP server name stay, because renaming them would strand existing installs.
- **Position:** a pocket AI workstation: tell the AI on your own computer what to do from your phone.
- **Tagline:** en "Your AI workstation, in your pocket." / zh-TW "你的 AI 工作站，就在口袋裡。"
- **Success:** a new owner can send a first instruction without learning what an engine, agent, session, hub or token is. Daily actions never require entering Settings.

## Vocabulary

Use these words in all UI copy, in both languages. Never show the left column.

| Old | en | zh-TW |
|---|---|---|
| Session | Task | 工作 |
| Agent | AI assistant | AI 助手 |
| Engine | Local model | 本機模型 |
| Share | Folder | 資料夾 |
| Hub | Raspberry Pi | Raspberry Pi |
| AI access, token, MCP client | External AI access | 外部 AI 存取 |
| Approvals, Requests | Needs approval | 待核准 |
| PC | Computer | 電腦 |

## Information architecture

Hash routes. Every sub-view is routable, so the browser Back button always works.

| Route | Screen |
|---|---|
| `#/` | New task (landing screen) |
| `#/work/:id` | Task conversation, live or read-only |
| `#/files` | Send files (Send tab) |
| `#/files/receive` | Receive folders |
| `#/files/receive/<folder>/<path...>` | Receive folder contents; each segment URL-encoded |
| `#/computer` | Computer |
| `#/approvals` | Needs approval |
| `#/settings` | Settings index |
| `#/settings/:section` | Section: `assistants`, `models`, `folders`, `language`, `computer`, `updates`, `history`, `external-ai`, `activity`, `backup` |
| `#/settings/assistants/new`, `/assistants/:id`, `/models/new`, `/models/:id` | Forms |
| `#/welcome` | First-run setup |

Old hashes redirect: `home`→`computer`, `chat`→`#/`, `setup`,`agents`→`settings/assistants`, `engines`→`settings/models`, `shares`→`settings/folders`, `ai`→`settings/external-ai`, `activity`→`settings/activity`.

### Drawer

Contains, top to bottom: wordmark and computer status dot; **New task** (raised, primary); Send files; Computer; **Needs approval** with count, only when external approvals are pending; **In progress** group; **Recent** group; Settings pinned at the bottom.

A task waiting for permission shows a pink "Needs approval" count pill in its row. Groups are paged by "Show more". The bottom navigation, the language toggle in the top bar and all banners are removed, except a resume link for an unfinished first run, which lives in the drawer.

Under 1024px the drawer is a modal overlay opened from a menu button, with focus trap, Escape and scrim close. At 1024px and wider it is a fixed 280px sidebar with no menu button and content centered at max 760px.

### New task

Large headline "What should your computer do today?", the status line above the composer, composer anchored at the bottom. Status copy reflects the computer state; when off: "Sending will wake your computer."

The composer's picker opens a sheet listing AI assistants and local models together. The last choice is remembered per browser. Running a local model is controlled here: each model row shows its state and a start or stop button. An assistant row has a secondary "Model" step offering the assistant's own model, a listed model, or a typed ID. The default path requires no choice at all.

Send orchestrates everything in one visible progress line: wake the computer on `pc_offline` and retry; start the local model if needed; create the task; send the prompt; navigate to `#/work/:id`. The existing `session_conflict` dialog stays. Failures show plain language first with logs in a disclosure.

With nothing configured, the composer is replaced by one card, "Add your first AI assistant", linking to the templates.

### Task conversation

One conversation component for assistants and local models.

- Header: menu, title (first line of the first prompt) with mono subtitle `assistant · computer`, overflow menu. Overflow holds Model and Thinking (from `config` events; the `/effort` fallback must not appear as a user message) and End task, which requires confirmation.
- User messages: right-aligned raised bubble. Assistant replies: full-width, unboxed Markdown rendered with `react-markdown` and `remark-gfm`, raw HTML disabled, links `rel="noreferrer"`.
- Code blocks: dark inset with language label and copy button. `diff` blocks color added and removed lines. No syntax highlighting library.
- Tool steps: adjacent steps group into a quiet mono list with a left rule, status glyphs, collapsed past three lines. Tapping a step reveals its detail. Thoughts collapse under "Thinking".
- Approval card: the pink card defined below, with a one-line summary, parameters in a "Details" disclosure rather than raw JSON up front, and agent-supplied options as buttons.
- Composer: auto-growing textarea, attachments behind `+` (file, camera; hidden for local models), picker chip, send button that becomes stop while running. `/` opens the command list above the composer. Selected attachments show as chips.
- A "Jump to latest" pill appears when scrolled up; autoscroll only follows when already at the bottom.
- Ended tasks replace the composer with "This task has ended" and "Start a new task with the same assistant". They cannot continue.

### Computer

State headline first ("Computer is on"), since-duration in a muted line, four thin gauges (CPU, memory, GPU, VRAM) with mono values, then actions at the bottom in thumb reach: the primary action for the state (Wake when off, Shut down when on) with clipboard actions on Files. Restart sits in the overflow menu. Versions, update status and pairing move to `settings/computer` and `settings/updates`. All power confirmations stay.

### Files

The drawer and screen title are Send files / 傳送檔案. Tabs switch between Send / 傳送 (`#/files`) and Receive / 接收 (`#/files/receive`). Send has File, Photo, Folder and Text tiles; iPhone omits Folder and explains the zip alternative. File and Photo allow multiple selections without capture; Photo accepts images and videos. Selection only adds in-memory queue items. Rows show size (folder count and total size), removal while queued, progress, and retry on failure.

The Computer destination row shows the real Windows path. Change opens the same folder browser and permission note as upload settings. A selection outside configured folders adds a folder entry before saving the default upload location, preserving other settings. Without a valid destination or while offline, sending is disabled; tiles remain usable and an offline warning links to Computer.

The sticky Send button starts the ordered queue, becomes Cancel during transfer, then Clear with a result summary and Retry failed when needed. Each file asks before replacing; zip files ask extract or keep when their turn arrives, and extraction conflicts ask before replacing. Declining skips the item and continues. Photos use the configured camera location when valid, otherwise the default destination; the dated-subfolder preference and timestamp naming with collision retries remain. Folder uploads preserve relative paths. TransferProvider lives inside LiveStatusProvider, so navigation never aborts a transfer. Only Cancel aborts; beforeunload warns while running. Reload clears selected File objects.

Text opens a sheet with an auto-sized textarea, Paste with a plain-language failure message, and Send to computer clipboard. Text sends immediately and reports success in the sheet. Receive starts with Computer clipboard, which reads into a sheet with Copy. Clipboard access requires someone signed in on the computer. Receive retains folder lists, URL-encoded breadcrumbs, file downloads on tap, download/delete menus, folder zip downloads, and delete confirmations. Browsing has no upload button or upload sheet.

### Settings

Index of three grouped lists showing current values on the right:

1. AI assistants, Local models, Folders and uploads.
2. Language, Computer and pairing, Updates, Task history.
3. External AI access, Activity log, Backup and restore, each tagged Advanced.

Forms start from a template card, then show only name, computer-or-Pi location and the template's editable values. Commands, URLs, working folders and environment rows stay inside a closed "Advanced" disclosure. Assistant forms keep Test. Folders use a sheet browser that lists ready local drives, then immediate subdirectories with an Up one level row. It shows the current path (or This computer), can create and enter one new folder, and confirms with Use this folder. It never lists files. An older computer app returning 404 shows an update message. New folders are saved immediately with their base name (the drive letter for a root), appending 2 and so on for a unique name. Each configured folder has Change location, preserving its name and other fields, and Delete. Typed name and path fields remain in a closed Enter a path manually disclosure.

Upload locations use the same browser, starting at their real path when known. Picking a path within an existing folder maps it to that folder and its relative subpath, case-insensitively at path-separator boundaries, including drive-root folders. Picking elsewhere first adds a configured folder and then selects it as the upload location. Both browser flows show: "This folder becomes available to your phone and to external AI you have allowed." Only the registered human owner can browse or create directories through these routes; external AI and MCP cannot.

### First run

Full-screen, no drawer, four steps with a thin progress bar:

1. Create the owner.
2. Connect your computer: installer download, Pi address and pairing code together, advancing automatically on pairing.
3. Test wake; the BIOS checklist appears only if the test fails or the user asks.
4. Add an AI assistant from templates, skippable.

Folders, models and external access leave the wizard and live in Settings. Leaving and resuming keep working.

## Visual system

Direction: **Graphite**, dark only, in the manner of a precise developer tool, with raspberry reserved for what needs action. Implemented as `web/src/ui/tokens.css`. No component uses a raw color.

```text
--bg #141517        app background
--surface #1d1f22   composer, lists, sheets
--raised #26292d    user bubble, secondary button, hovered row
--inset #0e0f11     code blocks
--line #2e3135      hairlines
--text #ececea      primary text
--muted #94979c     secondary text
--accent #c81e5b    primary action only (white text, 5.3:1)
--accent-text #f0628f  links and focus ring on dark
--ok #57c78a   --warn #f0b65c   --danger #f0647c
--approval-bg #fff0f4  --approval-ink #2c1019  --approval-label #a30c3e  --approval-line #e7b6c6
```

- The approval card is the only light surface in the product, which is what makes it impossible to miss.
- **Type:** Public Sans 400/600 with system CJK fallback; JetBrains Mono 500 for metadata, tool steps, code and metric values. Scale 11.5, 13, 15, 17, 22, 28px. Screen headlines 28px at weight 600 with tight tracking.
- **Spacing:** 4, 8, 12, 16, 24, 32, 48px. Lists use hairlines, not separate cards.
- **Radius:** 8 controls, 12 cards, 16 composer and sheets, pill for status and send.
- **Motion:** 150ms for state, 240ms `cubic-bezier(.16,1,.3,1)` for drawer and sheet, transform and opacity only, removed under reduced motion.
- **States:** every interactive element has distinct hover, active and `:focus-visible`. Touch targets are at least 44px.
- **Icons:** one inline SVG `Icon` component, 1.5px stroke, 20px. No emoji, no icon dependency. The raspberry drupelet mark stays.
- **Primitives in `web/src/ui/`:** `Button`, `IconButton`, `Sheet`, `Menu`, `ListGroup`/`ListRow`, `Field`, `Disclosure`, `StatusDot`, `Gauge`, `Icon`, `Alert`. Screens use these rather than new one-off classes.

## Task history backend

Tasks persist on the Pi so they appear on any device. Ended tasks are read-only.

- **Migration `0010_work_history.sql`:** `work_records(id, kind, agent_id, agent_name, model_id, title, state, created_at, updated_at, ended_at)` and `work_events(work_id, seq, kind, payload, at)` with cascade delete.
- **Recording:** `internal/hub/sessions` writes through a small repository. `kind` is `assistant` or `model`.
- **Stored events:** prompt, text, tool (final state), permission, permission_resolved, done, failed, exited. Thought, usage, commands and config are not stored.
- **Write volume:** adjacent text chunks coalesce and flush at most every 2 seconds and at turn end, to limit SD card writes. A recording failure logs and never breaks the live task.
- **Prompts server-side:** prompts become a `prompt` event in the session stream with text and attachment names, replacing the browser's `localStorage` prompt store. Attachment bytes are not stored in history.
- **Local model chat:** `POST /chat` gains an optional `workId`. The first stream event `work` returns the ID. The Hub stores the user message and the final assistant text.
- **API:**
  - `GET /work?limit&before` returns records newest first, merged with live state.
  - `GET /work/{id}/events?after&limit` returns pages.
  - `DELETE /work/{id}` closes the task if live, then deletes it.
  - `DELETE /work` deletes all ended records.
  - All are in `api/openapi.yaml`, regenerate `schema.d.ts`.
- **Access:** human owner only. External AI clients and MCP tools get no access, because transcripts can contain secrets. Enforce with the existing identity middleware and test the refusal.
- **Retention:** default 90 days, settable to 30, 90, 365 days or forever in `settings/history`, pruned at startup and daily. The screen also offers delete all, with confirmation.
- **Interrupted tasks:** on Hub start, records left open are marked ended.
- **Docs:** `docs/security.md` states that transcripts are stored in plain text in the Hub database.

## Internationalization

Both `en.ts` and `zh-TW.ts` are rewritten with the vocabulary above. `t.product` is the only place the name appears in copy. "Raspberry Pi" remains the hardware name. `index.html` title and theme color, `web/package.json` name, the export filename and the Wizard's download copy update. The release URL stays until the repository is renamed.

## Testing

- All Go history behavior has tests, including the external-client refusal and retention.
- Playwright specs are updated for the new routes and flows. Existing `data-testid` values are kept where the element still exists. New specs cover: send from a powered-off computer, approval from the drawer, reading an ended task, Back navigation out of a form, and desktop sidebar layout.
- `web/tests/e2e/screenshots.spec.ts` captures every screen at 390×844 and 1280×800 in zh-TW for visual verification. It is not a pixel-diff gate.
- `npm run build`, `npm run test:e2e` and `go test ./...` pass.

## Out of scope

Light theme; resuming ended tasks; PWA manifest; syntax highlighting; renaming the repository, services or paths; a remote folder browser; backend changes beyond task history.

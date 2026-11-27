# PC keyboard and mouse control through CH9329 USB-HID

Status: approved direction, 2026-11-27. Goal: the owner controls the PC's keyboard and mouse from the phone website (and optionally authorizes external AI MCP clients to send bounded key/mouse actions) through a CH9329 USB-HID serial adapter wired to the Pi. Everything must work without Windows, the PC Agent, or pairing health so it covers BIOS setup, the Windows login screen, and UAC prompts.

Also included in this phase: a one-tap "Screenshot & ask AI" action on the HDMI capture preview that attaches the current frame to a new AI task.

## Hardware facts & protocol (CH9329)

- Module: CH340 USB-to-serial (Pi side) bridged to CH9329 USB-HID (PC side), protocol mode (default), `9600` baud, 8N1 raw mode. Do not send `CMD_SET_PARA_CFG (0x09)` in v1 (EEPROM write risk).
- Discovery: scan `/dev/serial/by-id/usb-*` and match only an explicit USB VID:PID allowlist read from sysfs parents: `1a86:7523` (CH340) and `10c4:ea60` (CP2102). Never transmit bytes to unknown serial devices. Probe matching candidates with `CMD_GET_INFO (0x01)` and accept only a valid CH9329 response frame (`0x57 0xAB 0x00 0x81 ...`). If multiple devices answer `GET_INFO`, report an error rather than picking arbitrarily.
- Frame format: `[0x57, 0xAB, 0x00, CMD, LEN, DATA..., SUM]` where `SUM` is the 8-bit sum of all preceding bytes. Success reply command byte is `CMD | 0x80`; error reply is `CMD | 0xC0`. Resync reads on `0x57 0xAB` and flush input (`TCIFLUSH`) before each command.
- Linux `termios` (pure Go via `golang.org/x/sys/unix`, zero new Go dependencies): open `O_RDWR | O_NOCTTY`, lock with `TIOCEXCL`, configure raw `9600 8N1` (`CS8 | CREAD | CLOCAL`, clear echo/canonical/flow/translation/HUPCL), bounded read timeout (~150 ms per command reply).
- Three power/connection states when a device is present:
  - `ready`: `GET_INFO` succeeds and `usbStatus == 1` (HID side enumerated by PC).
  - `disconnected`: `GET_INFO` succeeds and `usbStatus == 0` (PC asleep or USB HID not enumerated).
  - `no_response`: CH340 device exists on Pi, but `GET_INFO` times out or returns invalid data (PC fully powered off so CH9329 side has no power, or module not in protocol/9600 mode).
- Full status enum: `disabled`, `no_device`, `no_response`, `disconnected`, `ready`.
- Note: exact `GET_INFO` round-trip latency and BIOS absolute-mouse support on the target PC should be verified on the real Pi + PC once deployed; keyboard is the guaranteed BIOS path.

## Security & privacy boundary

- OS isolation: only the Hub account (`raspagent`) may open serial devices (`SupplementaryGroups=video dialout`). `raspagent-exec` must never belong to `dialout` and must not be able to open `/dev/serial/by-id/usb-*` (otherwise MCP `command_run target=pi` could bypass the HID toggles).
- Settings boundary: disabled by default. Two independent toggles: `enabled` (master switch for web + MCP) and `allowMcp` (separate switch for external AI MCP clients). When `enabled` is false, the Hub never opens the serial device and refuses all REST and MCP HID routes.
- Privacy (no secret leakage): typed text and keystrokes may contain Windows login passwords.
  - Centrally strip `text` in `ops.operationParams` (`internal/hub/ops/ops.go`) for any op with prefix `hid_`, replacing it with `length` (mirroring the `files_*` `content` stripping rule). This protects both the `audit` table and `approvals` table.
  - Human REST handlers pass only non-sensitive metadata (`action`, `length`, `stepsCount`) in `ops.Request.Params`.
  - Never wrap user input in returned errors (which `serverError` logs) and map JSON decode errors to fixed 400 error codes.
- MCP risk class: all HID MCP tools are `ops.HighRisk` (same as `command_run` and `pc_shutdown`), target `pc`, gated by `enabled`, `allowMcp`, `computerId`, and the existing client policy/approval flow.
- MCP `hid_text` exclusion in v1: `hid_text` is human-only on REST in v1. Exposing `hid_text` to MCP with stripped approval params would force blind approval. MCP clients use `hid_mouse` and `hid_key` (with `steps[]` sequences) so every approval card is human-readable.

## Backend: `internal/hub/hid`

A single `Service` shared by all computers, created once and passed through `server.Deps`.

- Inject `Lookup func() ([]Device, error)` and `Open func(path string) (Port, error)` (`Port` wraps `Read`/`Write`/`Close`/`Flush`) so all tests run without hardware or Linux syscalls.
- Lifecycle: open lazily on first status/action call and keep the port open (holding `TIOCEXCL` exclusivity). Close immediately on `SetEnabled(false)`, `Close()`, or any I/O error (reopening lazily on the next call, which naturally handles USB replug and `ttyUSB` renumbering). Send a full key/mouse release on startup (when enabled and device ready), on disable, and on any I/O error.
- Concurrency & preemption:
  - Serial I/O is mutex-serialized so frames never interleave.
  - Typing 512 chars at 9600 baud takes ~23 seconds. `ReleaseAll` must preempt any in-flight `TypeText` operation (via a stored cancel function checked between characters), acquire the serial lock, and immediately send empty keyboard (`0x02`, 8 zero bytes) and mouse (`0x04`, buttons `0`) reports.
- Operations:
  - `Status(ctx) Result`: returns `{ state, capsLock? }` (does not touch hardware when disabled).
  - `Mouse(ctx, MouseAction)`: absolute mouse (`CMD 0x04`, data `[0x02, btn, Xlo, Xhi, Ylo, Yhi, wheel]`). Coordinates `x, y` in `[0, 1]` mapped via `round(v * 4095)` and clamped to `0..4095`. Actions:
    - `move`: move pointer to `(x, y)`.
    - `click`: move to `(x, y)`, then press button at `(x, y)`, hold ~25 ms, release at `(x, y)`.
    - `double_click`: move + two press/release cycles within ~120 ms.
    - `scroll`: move to `(x, y)` with signed `wheel` (`-12..12`).
    - Buttons: `left` (`0x01`), `right` (`0x02`), `middle` (`0x04`).
  - `Key(ctx, steps []KeyStep)`: executes 1..32 atomic key steps (press + ~25 ms hold + release per step, ~25 ms gap). Each step has `key` (US-QWERTY key name: `a`–`z`, `0`–`9`, `Enter`, `Escape`, `Tab`, `Backspace`, `Delete`, `Space`, `Up`, `Down`, `Left`, `Right`, `Home`, `End`, `PageUp`, `PageDown`, `F1`–`F12`, etc.) and optional `modifiers` (`ctrl`, `shift`, `alt`, `meta`). Never exposes raw keydown without release.
  - `TypeText(ctx, text string)`: printable ASCII (`0x20`–`0x7E`) plus `\n` (`Enter`) and `\t` (`Tab`), max 512 chars. Reads `GET_INFO` Caps Lock LED state before typing and compensates Shift on letters so text/passwords are not case-inverted. Always sends release on error or cancellation. Add `// shortcut: US layout ASCII only, add layouts when needed`.
  - `ReleaseAll(ctx)`: cancels in-flight text and sends all-zero keyboard and mouse button release reports.

## Settings, REST API & MCP

Add migration `0013_hid_settings.sql` (`hid_settings` single-row JSON table, matching `0012_capture_settings.sql`). Add routes and schemas to `api/openapi.yaml` and regenerate Go (`internal/api`) and TypeScript (`web/src/api/schema.ts`) layers.

- `GET /api/v1/settings/hid` (`ops.Read`) and `PUT /api/v1/settings/hid` (`ops.PermissionAdmin`): `{ enabled, allowMcp, computerId }`. Default `enabled: false`, `allowMcp: false`. Default `computerId` to capture's `computerId` if configured, else the selected computer. Validate `computerId` against `agent_pairing` like capture does.
- `GET /api/v1/hid/status` → `{ state, capsLock? }`.
- `POST /api/v1/hid/mouse` (`ops.Control`) → `{ action, button?, x, y, wheel? }`.
- `POST /api/v1/hid/key` (`ops.Control`) → `{ steps: [{ key, modifiers? }] }` (1..32 steps; also accepts single `{ key, modifiers? }` normalized to 1 step).
- `POST /api/v1/hid/text` (`ops.Control`) → `{ text }` (1..512 printable ASCII/`\n`/`\t`).
- `POST /api/v1/hid/release` (`ops.Control`) → preempts in-flight text and releases all keys/buttons.
- Gating order (mirrors `capture`): `loadErr` (500) → `!enabled` (403 `hid_disabled`) → wrong computer (404 `computer_not_found`) → device unavailable (503 `no_device` / `no_response` / `disconnected`). All routes use `Cache-Control: no-store`, reject Bearer tokens via existing global REST auth, and work when the PC Agent is offline.
- MCP tools (`internal/hub/mcpserver/tools.go` & `internal/hub/server/mcp.go`):
  - `hid_mouse` (`ops.HighRisk`, target `pc`): `{ action, button?, x, y, wheel? }`.
  - `hid_key` (`ops.HighRisk`, target `pc`): `{ steps: [{ key, modifiers? }] }` (1..32 steps).
  - Gated by `enabled`, `allowMcp` (refuse with clear message if either is off), and `computerId`. Tool descriptions note: call `screen_capture` first, single-monitor coordinates (`0..1`), and keyboard is preferred in BIOS.

## Website

Use existing primitives, tokens, and CSS conventions (`ListGroup`, `ListRow`, `Button`, `Alert`, `Sheet`, `SettingsHeader`). Add all strings to `web/src/i18n/en.ts` and `web/src/i18n/zh-TW.ts`. Mobile-first with ≥44px touch targets.

- **Settings (`#/settings/hid`)**: add a "Keyboard & mouse" row next to "Screen capture" in `SettingsIndex`.
  - Switch 1: "USB keyboard & mouse control" with warning that this website can type and click on the PC even at the login screen or BIOS.
  - Switch 2: "Allow external AI (MCP) control" (disabled when Switch 1 is off) with high-risk warning.
  - Computer selector (shown when >1 computer), status line, "Check again" button, and per-state troubleshooting text (`no_device`: check Pi USB cable; `no_response`: PC may be powered off or module not in 9600/protocol mode; `disconnected`: check PC USB cable or wake PC).
- **Computer screen (`CapturePreview.tsx` + HID controls)**:
  - **One-tap "Screenshot & ask AI" button** on `CapturePreview` when a valid frame is available (not `no_signal`): fetches the current JPEG from `/api/v1/capture/frame`, creates/navigates to a new work task with the screenshot attached (or attaches to a new session draft). Check whether local model sessions accept image attachments; if not, keep it clear or default to the active ACP assistant.
  - **Interactive HID control mode**: do not overload the existing fullscreen tap button on the small inline preview. Add an explicit **"Control"** button/toggle (opening expanded/fullscreen control view when capture is active) where tapping the image maps `(clientX, clientY)` using `naturalWidth`/`naturalHeight` and `getBoundingClientRect` letterbox math to normalized `x, y ∈ [0, 1]` and displays a brief tap marker.
  - Mouse mode selector: `Left click`, `Right click`, `Double click`, `Move`, plus `Scroll up` / `Scroll down` buttons.
  - Quick-key bar: `Esc`, `Tab`, `Enter`, `Backspace`, `Del`, `F2`, `F12`, `↑ ↓ ← →`, `Ctrl+Alt+Del`, `Win+L`, and `Release all`.
  - Text input box (`autocapitalize="off" autocomplete="off" autocorrect="off" spellcheck={false}`), with a "Hide text (password)" toggle (`type="password"`), Send button, cleared immediately after send, plus a brief note to switch Windows to English input (IME) and that BIOS primarily uses keyboard.
  - When HID is enabled for the selected computer but HDMI capture is disabled, still render the compact keyboard quick-keys and text input section on the Computer screen.

## Packaging & docs

- `packaging/pi/install.sh`: add `raspagent` to `dialout` (`usermod -aG dialout raspagent`), install a udev rule ignoring CH340/CP2102 in ModemManager (`ENV{ID_MM_DEVICE_IGNORE}="1"`).
- `packaging/pi/raspagent-hub.service`: `SupplementaryGroups=video dialout`.
- `packaging/pi/verify.sh`: verify `raspagent` is in `dialout`, `raspagent-exec` is NOT in `dialout`, `raspagent-exec` cannot open `/dev/serial/by-id/usb-*`, and warn/fail if `brltty` is active.
- Update `docs/security.md`, `docs/troubleshooting.md`, `README.md`, and `README.zh-TW.md`.

## Tests (TDD)

- CH9329 packet framing, checksum, resync on `57 AB`, error reply handling (`CMD | 0xC0`), and `GET_INFO` parsing (`ready`, `disconnected`, `no_response`, Caps Lock LED).
- `Service`: disabled never opens port; VID:PID allowlist skips unknown devices; multiple CH9329 devices error; `ReleaseAll` preempts in-flight `TypeText`; Caps Lock compensation; I/O error closes port and triggers reopen on next call.
- `ops.operationParams` security test: `hid_text` strips `text` to `length` in both `audit` and `approvals`.
- REST & MCP tests: gating order (`disabled`, `allowMcp` off, wrong computer 404, Bearer rejected on REST), `hid_key` steps limit (1..32), fixed error codes on malformed JSON.
- Frontend tests: settings switches/states, letterbox coordinate mapping math, control-mode toggle, text box cleared on send, screenshot-to-AI attachment flow.

## Out of scope

Relative mouse / trackpad mode, multi-monitor coordinate mapping, non-US keyboard layouts, EEPROM baud-rate changes, MCP `hid_text`, and continuous WebSocket key-hold streaming.

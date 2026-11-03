# Raspberry Agent Core: Remote Control Design

- **Status:** Awaiting user review
- **Date:** 2026-11-03
- **Scope:** Sub-project A (core). Screen viewing, human login handoff and the hardware BMC are separate sub-projects.
- **License:** MIT

## 1. Goal

From a phone connected to Tailscale, a user opens a private website served by a Raspberry Pi and can:

- wake and shut down a Windows PC
- monitor PC and Pi hardware
- start, stop and chat with user-configured inference engines
- transfer files between the phone and the PC

AI clients on either machine can control the other machine through one MCP endpoint, under permissions the user chooses.

### Success criteria

1. A new user reaches a working setup by flashing an image and running one Windows installer, without SSH or PuTTY. The BIOS Wake-on-LAN setting remains a guided manual step.
2. From outside the home network, a phone on Tailscale can wake the PC, start an engine, chat with it, transfer a file and shut the PC down.
3. Waking, shutting down, monitoring and file transfer keep working when Hermes is missing or broken.
4. No engine is hardcoded. Templates only fill in form fields, and every field can be edited.
5. An AI client cannot change any AI client's permissions.

### Reference environment

| Item | Value |
|---|---|
| Hub | Raspberry Pi 5, 4 GB, Debian 13 (arm64), wired Ethernet |
| PC | Windows 11, ASUS TUF GAMING B850-PLUS WIFI, RTX 5080, about 32 GB RAM, wired Ethernet |
| Network | Both machines on the same LAN, all devices on one tailnet |

Wake-on-LAN requires the Hub and the PC to share a LAN.

## 2. Non-goals for this version

- Viewing the PC screen, including the HDMI capture path
- Handing logins, CAPTCHAs or verification codes to the phone
- Keyboard and mouse emulation, BIOS control, and forced power control through motherboard headers
- Push notifications
- Resumable file transfers
- Metric history
- Multiple PCs or multiple human users
- Access that does not go through Tailscale

## 3. Architecture

```text
Phone browser
   | HTTPS, tailnet only
   v
Pi Hub ----------------- Hermes (optional engine on the Pi)
   |  - web UI and REST API
   |  - MCP endpoint <-- Claude Code on the PC, Hermes on the Pi
   |  - Wake-on-LAN, permissions, audit log
   | HTTP over tailnet + paired token
   v
PC Agent (Windows)
   |- service: metrics, shutdown, files
   `- session helper: starts engines and commands in the user's desktop session
```

### Components

| Component | Responsibility | Depends on | Owner |
|---|---|---|---|
| **Hub** (Go, arm64, systemd) | REST API, Wake-on-LAN, permissions, approvals, audit log, MCP, proxying to the Agent | Tailscale, SQLite | Codex |
| **Agent service** (Go, Windows service) | Metrics, shutdown, file access, relaying to the helper | Hub token | Codex |
| **Session helper** (Go, runs at user logon) | Starting and stopping engines, running PC commands in the user's session | Agent service | Codex |
| **Web UI** (Vite, React, TypeScript; embedded in the Hub with `go:embed`) | All screens and interaction flows, mobile first | REST API | Claude |
| **API contract** (`api/openapi.yaml`) | The shared source of truth between UI and backend | None | Claude drafts, Codex implements |
| **Packaging** | Pi image, install script, Windows installer, CI | Hub and Agent builds | Codex |

Claude reviews all Codex code and performs integration acceptance.

### Key decisions

- **One MCP endpoint, on the Hub.** Clients on both machines connect to it, so two-way control has a single place for permissions and auditing.
- **Hermes is not special.** It is an engine with `host: pi` and `type: openai-api`. Its version stays pinned and it is never auto-updated. It is replaceable by editing configuration.
- **Two parts on the PC.** A Windows service cannot open desktop applications in the user's session, so the service handles work that must run before logon, and the helper handles anything needing the session. They communicate through a named pipe restricted by ACL to the service and the logged-on user.
- **No application accounts.** The Hub identifies the human through Tailscale.
- **UI languages.** English and Traditional Chinese, chosen from the browser language and changeable in settings.

## 4. Network and authentication

- **Tailnet only.** The web UI, API and MCP are reachable only through Tailscale. They are not exposed to the public internet or directly to the LAN. Tailscale Funnel is never used.
- **Web access.** The Hub listens on a Unix socket accessible only to its service user and is published with `tailscale serve`, which provides HTTPS and identity headers. It opens no loopback TCP listener, because any local process could connect to one and forge identity headers. The Hub only accepts the tailnet owner recorded during setup. If spike S4 fails, the Hub binds to its tailnet address with a `tailscale cert` certificate and identifies peers through the Tailscale local API `whois` call.
- **Browser request checks.** State-changing requests must carry an `Origin` matching the Hub's tailnet URL, and every request must carry the expected `Host`. A malicious website open on the phone must not be able to act with the phone's Tailscale identity.
- **Wake-on-LAN exception.** The Hub sends the magic packet on its LAN interface to the stored PC MAC address. This is outbound only and opens no inbound access.
- **Hub to Agent.** The Agent listens only on its tailnet address and requires a bearer token.
- **Pairing.**
  1. The Hub website displays a one-time code that is valid for 10 minutes.
  2. The Windows installer submits the code to the Hub.
  3. The two sides exchange a generated 256-bit token, and the Agent reports its MAC address.
  4. Five failed attempts invalidate the code.
- **AI clients.** Each client has its own individually revocable bearer token, shown once at creation.
- **Secrets at rest.** The Hub stores inbound tokens only as hashes. The token used to call the Agent is stored in a file readable only by the Hub service user.
- **Service accounts.** The Hub runs as the dedicated non-root user `raspagent` without general sudo rights. Pi commands and Pi-hosted engines run as a second unprivileged user, `raspagent-exec`, which cannot read Hub data or reach the Hub socket. A single sudoers rule lets `raspagent` run processes only as `raspagent-exec`.

## 5. Core flows

### PC power state

`offline -> waking -> online-no-session -> online-ready -> shutting-down -> offline`

`waking` becomes `wake-timeout` after 3 minutes. `online-no-session` means the Agent service is up but nobody has logged on, and the UI displays "waiting for login". Auto-login is off by default and only documented, because it weakens PC security.

| Flow | Steps | Failure behavior |
|---|---|---|
| **Wake** | Send the packet, then poll Agent health until it responds | Show troubleshooting guidance. The user may retry. No automatic resend. |
| **Shut down** | Confirm, call the Agent, then confirm that the Agent went offline | If the Agent is unreachable, state that forced shutdown is unavailable in this version |
| **Start engine** | Send the command to the helper, then poll `health_url` | Show the error and recent output. No automatic retry. |
| **Stop engine** | Run `stop` when it is set, otherwise end the process tree the helper started | Show the error and recent output |

### File transfer

- The Agent exposes only user-configured shared folders.
- Paths are canonicalized. Traversal and any reparse point resolving outside a shared root are rejected.
- Transfers stream through the Hub and are not stored on the Pi. File transfer is unavailable while the PC is off.
- Uploads are written to a temporary name and renamed on completion. A failed upload leaves no partial file under the final name.
- A normal upload to an existing path is rejected with `409`. Overwriting and deleting are separate high-risk operations.

### Chat

| Engine type | Behavior |
|---|---|
| `openai-api` | Stream through the Hub to `api_base`. Models are listed from `{api_base}/models`. |
| `cli` | Run one non-interactive invocation per message and continue the same conversation. Requires an active user session. |

Claude Code uses the PC's existing login and permission settings. This project does not loosen them, so an action requiring interactive approval may fail in non-interactive mode, and the UI displays that failure. The Hub does not store chat content. History stays in the browser's local storage.

## 6. Engine configuration

Engines are created and edited in the website. Templates for LM Studio, Strata and Claude Code only pre-fill the form.

| Field | Required | Description |
|---|---|---|
| `name` | Yes | Display name |
| `host` | Yes | `pc` or `pi` |
| `type` | Yes | `openai-api` or `cli` |
| `start` | Yes | Start command for `openai-api`; per-message command for `cli` |
| `stop` | No | Stop command |
| `health_url` | `openai-api` only | Readiness URL, local to `host` |
| `api_base` | `openai-api` only | OpenAI-compatible base URL, local to `host` |
| `working_dir` | No | Working directory for commands |

```yaml
engines:
  - name: LM Studio
    host: pc
    type: openai-api
    start: lms server start
    stop: lms server stop
    health_url: http://127.0.0.1:1234/v1/models
    api_base: http://127.0.0.1:1234/v1
```

Engines stay bound to their local host and are reached through the Hub and Agent. Several engines may run at once, and the user manages VRAM. The website shows recent output for each engine, capped at 1,000 lines in memory.

## 7. Monitoring

- **PC:** CPU usage, memory, disk, network, plus NVIDIA GPU usage, VRAM, temperature and power through `nvidia-smi`.
- **Pi:** CPU usage, memory, disk, temperature and throttling state.
- **Update rate:** About every 2 seconds, only while a client is viewing. Nothing is stored.
- **CPU temperature:** Optional. It usually needs an extra driver, so the UI shows "not supported" when it is unavailable. The base install adds no kernel driver.
- **Non-NVIDIA GPUs:** The UI shows GPU metrics as "not supported" in this version.

## 8. Permissions

Each AI client has its own policy, set by the user in the website. Each operation class is `allow`, `approve` or `deny`.

| Operation class | Includes | Default | User can change |
|---|---|---|---|
| `read` | Status, metrics, engine list, listing shared folders, reading files | `allow` | Yes |
| `control` | Wake, start or stop an engine, upload without overwriting | `allow` | Yes |
| `high-risk` | Shut down, reboot, overwrite or delete files, run commands on either machine | `approve` | Yes, with a risk warning for `allow` |
| `engine-config` | Create or edit engines, including their commands | `deny` | Yes, with a risk warning for `allow` |
| `permission-admin` | Change any AI policy, create or revoke AI tokens, change shared folders | `deny` | **No** |

### Rules

- The human user may perform every operation. High-risk operations and engine command changes require one explicit confirmation in the UI.
- `permission-admin` is not available through MCP.
- **Approvals.** An `approve` operation blocks the MCP call until the user decides. The approval screen shows the client, target machine and the complete parameters, including the full command text. No decision within 5 minutes means denial. All pending approvals are denied on Hub restart.
- **Approval visibility.** Pending approvals appear only in the website in this version.
- **Audit log.** Every `control`, `high-risk`, `engine-config` and `permission-admin` operation records actor, time, target, parameters and result, with 30-day retention. Secrets are redacted. File contents are never logged.
- **Prompt injection.** Tool output is untrusted data. The permission check runs in the Hub for every call, regardless of what the model claims.
- **Command execution.** Default timeout is 120 seconds, and captured output is capped at 1 MiB. PC commands run in the user's session through the helper and fail when no session exists. Pi commands run as `raspagent-exec`, so an approved command cannot edit Hub permissions or read Hub tokens.

## 9. MCP tools

Transport is Streamable HTTP at `/mcp` with a per-client bearer token. Every tool maps to one operation class.

| Tool | Class |
|---|---|
| `system_status`, `metrics_get`, `engine_list`, `files_list`, `files_read` | `read` |
| `pc_wake`, `engine_start`, `engine_stop`, `files_upload` | `control` |
| `pc_shutdown`, `pc_reboot`, `files_overwrite`, `files_delete`, `command_run` | `high-risk` |
| `engine_upsert`, `engine_delete` | `engine-config` |

`command_run` takes `target: pc | pi`. `files_*` tools operate only on PC shared folders.

## 10. Failure behavior

| Failure | User sees | System behavior |
|---|---|---|
| Agent disconnects | PC offline, metrics marked stale | Keep polling; active transfers fail |
| Hermes or another engine fails | That engine shows an error | All other features continue |
| Hub restarts | Short site interruption | systemd restarts it; pending approvals are denied |
| Hub and Agent versions are incompatible | Which side must update | Refuse the connection |
| Tailscale is down | Site is unreachable | No alternate path, by requirement |
| Database write fails | Clear error | Reject the operation; do not execute without an audit record |

Configuration and audit data live in SQLite on the Hub, and a settings export excludes tokens. Updates never run automatically: the user starts them in the website, the previous binary is kept, and rollback restores it.

## 11. Installation

**New Pi**

1. Flash the project image with Raspberry Pi Imager.
2. Provide a Tailscale auth key through Imager customization or a config file on the boot partition.
3. Boot. The Pi joins the tailnet and displays its setup wizard at its tailnet URL.

**Existing Pi:** one-line install script. This path requires SSH and is intended for existing users and development.

**Windows**

1. Run the installer.
2. Enter the pairing code shown by the setup wizard.
3. Consent to changing NIC wake settings and turning off Fast Startup.

The wizard guides the user through the BIOS Wake-on-LAN setting, which software cannot change, and through registering the Hub MCP endpoint with Claude Code. Early installers may be unsigned, and the documentation must explain the SmartScreen warning.

## 12. Verification

### Customization

Everything here is editable in the website without touching files, and a new user should not need to read a manual.

- The agent form opens with only name, command and where it runs. Other fields sit under Advanced.
- A Test button runs the draft agent before saving and reports its name, what it offers, or the real error.
- Any agent or engine can be duplicated, then edited.
- The model menu accepts a typed model ID as well as listed ones.
- Environment values are edited as a list, and secret values are hidden after saving.
- Agents and engines can be exported and imported as a file so people can share setups. Secrets are never exported, and import lists the values to re-enter.
- Unknown placeholders are rejected on save, naming the placeholder.

### Thinking depth

A thinking menu appears only when the selected agent or model offers one, with the names it reports:

- An ACP config option in a thought-level category.
- `/effort` values for Claude Code, sent as that command.
- A model's reported reasoning options for direct chat. A model may accept the setting without changing its answer, so this is a request and not a guarantee.

Advanced settings can name a request parameter for a model that reports nothing.

### Spike results

| ID | Question | Result |
|---|---|---|
| S5 | Does `claude-agent-acp` 0.100.0 work with a local model? | **Pass.** Text streamed, Read ran, Write raised a permission request with allow once, allow always and reject, and rejecting left no file. It listed 229 to 233 commands. |
| S6 | Does `hermes acp` 0.22.6 on the Pi work with a PC local model? | **Pass.** A prompt with two tools finished in 7 seconds through a temporary loopback tunnel, and it listed 14 commands. It raised no permission request for `rm`. |
| S7 | How is a model chosen per session? | **Pass.** Both agents report a `model` config option. |

Not tested: Strata as the model server, questions sent as permission requests, and running a `/` command through ACP. These are verified during implementation, and a failure hides that control.

### Non-goals

Terminal-only agent commands such as `/login`, a web terminal, push notifications, and more than one local model at once.

## 16. Moving things between phone and PC (added 2026-11-03)

| Feature | Behavior |
|---|---|
| **Files** | Upload and download in both directions, from Task 11 |
| **Folders** | Download streams a folder as a zip without storing it on the Pi. Upload accepts a folder where the browser offers it, or a zip that can be extracted |
| **New folder** | Create a folder inside a share |
| **Text and clipboard** | Send text to the PC clipboard, and read the PC clipboard, each by a button press. Nothing is stored on the Pi |
| **Camera** | Take a photo on the phone and send it to the PC or into a chat |
| **Chat attachments** | Attach files and photos to a message |

### Upload locations

Upload locations are user settings, and every location stays inside a shared folder:

- Default location for uploads
- Location for camera photos, with an optional dated subfolder
- Location for chat attachments, relative to the session's working folder by default

Every upload screen shows where the file will go and lets the user change it for that upload. Camera photos are named from the time they were taken, and a name collision adds a number rather than replacing a file.

### Rules

- Clipboard routes are human-only. No MCP tool or policy can reach them, because clipboards often hold passwords. The audit log records that an action happened and never its content.
- The helper performs clipboard actions in the user's session, so they need a signed-in user.
- Zip extraction applies the same path and name rules as uploads. It rejects entries escaping the target, stops at a size limit, and never overwrites without confirmation.
- A chat attachment is saved to the attachment location. Images go to the agent as image content when it reports support. Other files reach it as a path, so any agent can use them.
- Browsers limit these features. Reading the phone clipboard needs a button press, and iPhone Safari may not offer folder selection, so folder upload falls back to zip.

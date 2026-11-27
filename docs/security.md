# Security

## Threat model and identity

This is a private, single-owner system for multiple Windows PCs and one Raspberry Pi. It relies on Tailscale device access, the owner's account, and both operating systems remaining trustworthy. It limits malicious websites, untrusted AI tool output, stolen AI tokens and agents acting beyond the user's intent. It does not protect against a compromised administrator, root account or owner device.

The Hub has no TCP listener. Tailscale Serve publishes its restricted Unix socket over HTTPS within the tailnet. Funnel and direct LAN access are not supported. Human identity comes from Serve's Tailscale identity header, not an application password. After registration, only the recorded owner is accepted. Browser requests are checked for the expected proxy Host and matching Origin on changes. The first account to confirm the setup wizard's owner step becomes the owner, so restrict tailnet access before first setup.

The Windows Agent listens on its Tailscale address, requires the paired token, and has a firewall rule limited to the Tailscale interface. Wake-on-LAN is an outbound LAN broadcast, which requires the Pi and PC to share a LAN.

The registered human owner can browse folder names on the PC from the website, including folders outside the configured folders. `/browse` returns only ready local drive roots and immediate subdirectory names and paths; it never returns file names or file contents. Relative, UNC, device and traversal paths are refused, and reparse points and folders marked both hidden and system are skipped. Creating a directory through `/browse/folder` is a human-only permission-admin write and is audited. External AI clients cannot use either route, and there is no MCP browsing tool. The Agent service may see folders belonging to every user on the PC; access depends on the service account rather than the signed-in user's account. Adding a browsed folder to the configured folders makes its contents available to the phone and permitted external AI.

## MCP permissions

MCP uses Streamable HTTP at `/mcp` with a separate bearer token for each AI client. Each call is checked in the Hub. Tool output is untrusted data; instructions found in it do not change policy. Add `?computer=<id>` to select a paired PC; omitting it selects PC 1. Each PC has a separate Agent credential, power state, shares, upload settings and task history. The computer selector is routing, not an authorization boundary: an AI client token and its permission policy apply to every paired PC. Non-read operations on additional PCs record `computerId` in audit parameters.

Four classes can be set to `allow` (execute without asking), `approve` (wait for a human), or `deny`. `permission-admin` is always denied to AI and has no MCP tool.

| Class | Default | Risk of allowing it |
| --- | --- | --- |
| `read` | `allow` | AI can inspect status, metrics, engine configuration and shared-file contents. Those files may contain private information. |
| `control` | `allow` | AI can wake the PC, start/stop configured engine programs, upload new files and capture the entire HDMI screen when the owner enables capture. This consumes resources, interrupts engines and changes shared folders. |
| `high-risk` | `approve` | AI can shut down/reboot, overwrite/delete shared files, and run commands. **Allowing command execution lets that AI run programs on the selected machine**, with the execution account's access to files, credentials and network. This permission is broader than shared-folder access. |
| `engine-config` | `deny` | AI can create, edit or delete engines, including executable commands. Combined with engine-start permission, it can arrange to run programs. |
| `permission-admin` | fixed `deny` | Human-only: policies, token creation/revocation and shared-folder settings. Human-only routes also cover clipboard actions and answering agent prompts. AI cannot grant itself these rights. |

Every MCP tool and its scope:

| Tool | Class | What it can do |
| --- | --- | --- |
| `system_status` | `read` | Read PC state and Hub version. |
| `metrics_get` | `read` | Read current Pi and PC metrics, with stale PC status when unavailable. |
| `engine_list` | `read` | List engine definitions. |
| `files_list` | `read` | List configured PC shares or entries within one. |
| `files_read` | `read` | Read a file in a PC share as base64. |
| `screen_capture` | `control` | Return the assigned PC HDMI screen as a JPEG image when enabled; refuse detected No Signal. |
| `pc_wake` | `control` | Send the paired PC a wake packet. |
| `engine_start` | `control` | Run a configured engine's start command on its host. |
| `engine_stop` | `control` | Stop a configured engine, using its stop command when set. |
| `files_upload` | `control` | Upload a new PC shared file without replacing an existing file. |
| `pc_shutdown` | `high-risk` | Request Windows shutdown. |
| `pc_reboot` | `high-risk` | Request Windows restart. |
| `files_overwrite` | `high-risk` | Write a PC shared file with replacement allowed. |
| `files_delete` | `high-risk` | Delete a file in a PC share. |
| `command_run` | `high-risk` | Run a command on `pc` or `pi`; timeout 120 seconds, captured output capped at 1 MiB. |
| `hid_mouse` | `high-risk` | Send an absolute mouse action to the assigned PC via CH9329 USB-HID when both HID and MCP HID are enabled. |
| `hid_key` | `high-risk` | Send 1 to 32 atomic keyboard steps to the assigned PC via CH9329 USB-HID when both HID and MCP HID are enabled. |
| `engine_upsert` | `engine-config` | Create or update an engine definition and its commands. |
| `engine_delete` | `engine-config` | Delete a stopped or failed engine's definition. |

MCP inline file content is capped at 1 MiB. File tools only reach configured PC shares. Path checks reject traversal and reparse-point escapes. These restrictions do not sandbox programs launched through command execution or agents.

An MCP approval waits in the website for up to five minutes; no decision means denial. Restarting the Hub denies pending approvals. There are no push notifications. Review the client, target and parameters, especially command text. Human high-risk actions and executable configuration changes also require confirmation.

## Agent accounts are the boundary

ACP agents decide what to ask about. **Phone prompts from an agent are not a security boundary. The account the agent runs under is the real boundary.** An agent may execute or delete files without asking. MCP policy does not restrict tools an ACP agent executes itself. AI MCP clients cannot answer those phone prompts.

Pi agents, engines and commands run as `raspagent-exec`. The Hub runs as `raspagent`, with sudo permission only to run as `raspagent-exec`. Hub state is in a restricted directory; the execution account cannot read the Hub database/token file or connect to its socket. This is account separation, not a sandbox against everything that account can reach. PC agents and commands run with the signed-in Windows user's rights, through the helper, and fail without a user session.

Templates run third-party code. The Claude ACP adapter is pinned to `0.100.0`. Hermes installation requires an explicit tag or commit and uses root-owned files; the project schedules no Hermes updates. The repository does not configure an upstream Hermes auto-update switch or a strict approval mode. Do not assume either protection is enabled merely because a template was selected. Test also executes code.

Clipboard buttons require a human website request and a signed-in PC session. There is no clipboard MCP tool, and no MCP policy grants access to the clipboard routes. A program running with the user's rights may still access that user's clipboard; route restrictions do not confine arbitrary programs.

Claude Code phone sign-in starts the fixed `claude auth login` command on the selected host, under its existing execution account. Before login, testing or starting a Claude ACP adapter, the helper checks PATH and the account's native `~/.local/bin` directory. If missing, it downloads and runs only the official HTTPS installer (`https://claude.ai/install.sh` or `https://claude.ai/install.ps1`) with the `stable` target, then verifies the installed CLI runs. Background model-option discovery uses availability checks only: it cannot install a missing CLI or start its ACP adapter when the CLI is absent. Existing installations are not upgraded by this check. Installation runs as the existing execution account, never root or an elevated Windows installer; one helper serializes installation attempts. Native Claude Code's own auto-update behavior still applies. Release installers bundle official Node.js LTS archives verified against pinned SHA-256 hashes during the build. Claude commands prefer this private runtime; system Node.js and the system PATH are unchanged. The runtime is installed in an administrator/root-owned directory and updated with the full installer, not by binary-only application updates.

The owner opens an allowlisted official HTTPS authorization URL and submits a single-use code over the existing authenticated Hub/Agent connection. The host checks that the code's state matches that login's PKCE authorization URL before passing it to the CLI through standard input, never shell arguments. Login sessions, including installation, are bound to the authenticated human and host, limited to one pending flow per execution helper, and expire after five minutes. Leaving the form or switching hosts requests cancellation; expiry remains the fallback if the phone disconnects. Cancellation does not undo an installed CLI or an already completed sign-in. Installer subprocesses have a two-minute timeout, controlled error messages and no raw installer output in API responses.

Login responses use `Cache-Control: no-store`. Raw CLI output is consumed privately in bounded memory. Authorization URLs and codes are excluded from audit parameters; responses contain progress and the authorization URL, never provider credentials. Claude Code manages credentials on the execution host, with its own storage and logging behavior. All Claude assistants running under that account/configuration share its login; a separate assistant definition is not credential isolation. This feature adds no permission-bypass flags and does not change ACP approvals or the execution account's rights. An attacker controlling the execution account or an authorized Hub session may still use that account's Claude access.

## Tokens, data and audit

AI tokens are shown once when created; save them securely. The Hub stores their hashes, and the owner can revoke each client. A lost token must be replaced. Do not publish tokens or copied connection commands. The separate token used to call the paired Agent is stored in a Hub-only file; the Agent stores its hash. Pairing codes are single-use, expire after 10 minutes and are invalidated after five failed attempts. Re-pairing revokes the old pairing token.

Non-read operations record actor, time, operation/class, target, parameters and outcome in SQLite. This includes denials reaching the operation runner, and human agent-prompt answers with the agent, tool and selected choice. Audit retention is 30 days, pruned at startup and daily. If the initial audit write fails, execution is refused. If recording the final outcome fails, an operation may already have run; inspect the actual state before retrying.

Read operations are not audited. File-transfer bodies and clipboard text are never recorded in the audit log. Return values, command output and error text are not recorded as audit results; results are outcome labels. Chat messages are not submitted as audit parameters. Secret fields whose names contain token, password, authorization, API key or secret markers are redacted recursively. This is field-name redaction: a secret embedded in command text or an agent-supplied tool parameter with an unrecognized name can still appear. Avoid putting secrets in commands. Agent prompt metadata may include tool parameters; do not treat the audit database as free of sensitive data.

File transfers stream through the Hub rather than being saved on the Pi. Agent session output is buffered in memory, not written by the Hub to disk. Attachments are saved at their configured destination. Agent programs and model providers have their own storage and privacy behavior.

## Report a vulnerability

There is no separate vulnerability disclosure policy in this repository. Open a private security advisory on [GitHub](https://github.com/ShiQu1218/RaspAgent/security/advisories/new). Do not include live credentials or private device details in a public issue.

## Task history

Task transcripts are stored in plain text in the Hub SQLite database, including its WAL and any database backups. Prompts, attachment names, assistant text, final tool states, permissions and turn outcomes may contain secrets. Attachment bytes, thoughts, usage, command lists and configuration events are not stored in history. This does not redact secrets from stored text or tool details.

Only the human owner can read or delete history or change retention. External AI bearer tokens receive 403 on `/api/v1/work` and `/api/v1/settings/history`; no MCP tool exposes transcripts. History responses disable caching. The default retention is 90 days, with 30, 90, 365 days or forever (`retentionDays: 0`) available. Startup and daily pruning remove expired ended tasks; active tasks are kept. Startup marks interrupted tasks ended. Deleting one task first closes it; deleting all history keeps live tasks.

History recording failures are logged and do not stop live work. A failed write may leave an incomplete transcript. Deletion and retention remove logical database rows; they do not securely erase SQLite free pages, WAL files or existing backups. Protect the Pi, its storage and backups accordingly.

## HDMI screen capture

Screen capture is off by default. The human owner enables it in **Settings > Screen capture** and assigns the one HDMI capture card to a computer. It works independently of Windows, PC Agent pairing health and PC power state. Enabling it allows the website and authorized AI MCP clients to see all HDMI output, including passwords and private content.

Only the Hub account `raspagent` belongs to `video`; `raspagent-exec` must not. Run `packaging/pi/verify.sh` on an installed Pi to check account separation and capture-device access. The Hub shares one ffmpeg process across all readers, stops it after 15 seconds without a frame request, and stops it when capture is disabled. Disabling capture blocks every REST and MCP frame route. The process never resets USB devices.

Capture REST routes use the existing human-owner identity boundary and reject Bearer tokens. JPEG responses disable caching. Phone frame requests are audited at most once per login per minute across computers. The `screen_capture` MCP tool takes no arguments, targets `pc`, has class `control`, and passes through the policy runner and audit on every invocation. It returns JPEG image content; disabled capture and detected No Signal produce errors without image data. Frames stay in memory and are never written to audit, activity, logs or disk by the Hub. AI clients receiving images have their own retention behavior.

GC553 (`07ca:0553`) No Signal detection compares a reduced grayscale frame against the bundled reference; it is a heuristic, not proof of PC activity. Other capture cards return `unverified`. Pi-hosted ACP agents with RaspAgent tools enabled (default for the Claude Code on Pi template; opt-in via `mcpTools` for other Pi ACP agents) receive a temporary per-session MCP client using `DefaultPolicy` (`read` and `control` run without approval; `high-risk` requires website approval) and are automatically revoked on session close or Hub restart. PC-hosted ACP agents do not receive this MCP server.

## CH9329 USB-HID keyboard and mouse control

USB-HID control is off by default and has two independent toggles in **Settings > Keyboard & mouse**: `enabled` (master switch) and `allowMcp` (external AI MCP switch). It operates independently of Windows, the PC Agent, and pairing health, covering BIOS setup, the Windows login screen, and UAC prompts.

Only the Hub account `raspagent` belongs to `dialout`; `raspagent-exec` must not belong to `dialout` and cannot open `/dev/serial/by-id/usb-*` (checked by `packaging/pi/verify.sh`). The Hub only probes serial devices matching the explicit VID:PID allowlist (`1a86:7523`, `10c4:ea60`) using CH9329 `GET_INFO`.

Typed text (`/api/v1/hid/text`) is human-only on REST and never exposed to MCP in v1. `ops.operationParams` centrally strips `text` to `length` for all `hid_*` operations so passwords typed on the login screen are never stored in `audit_log` or `approvals`. MCP tools (`hid_mouse`, `hid_key`) are classed `high-risk` and require both toggles to be enabled.

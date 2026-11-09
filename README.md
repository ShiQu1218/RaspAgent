# RaspAgent

[繁體中文](README.zh-TW.md)

Use a private website on a Raspberry Pi to wake, monitor and shut down a Windows PC from your phone. You can also transfer files, chat with local models, and run configurable AI agents. Tailscale is required; there is no public website or direct LAN access.

**Hardware verification status:** installer flows end to end, release update and rollback on a real Pi, and Android browsers have not been verified on real hardware.

Windows keeps the original `Raspberry Agent` installer identity and default directory so upgrades reuse the existing installation, while replacing the legacy `RaspberryAgent` service and helper task with `RaspAgent` and `RaspAgentHelper`.

## Requirements

- Any Linux (`amd64` or `arm64`, including a Raspberry Pi) or Windows x64 computer, and a phone or browser on the same tailnet.
- Tailscale installed and signed in on every device, on the same tailnet, with MagicDNS and HTTPS certificates enabled in the Tailscale admin console.
- The Windows installer bundles a private Node.js LTS runtime with `npx` for the Claude Code ACP adapter; no manual Node.js installation is needed on Windows. A missing Claude Code CLI is installed automatically on first use; sign in there when using its own service.
- Install other model servers or agents you want to use separately.

## Install on Linux

Release filenames below match the [release workflow](.github/workflows/release.yml). It creates drafts; assets are available to users only after a maintainer publishes a release. Download from [Releases](https://github.com/ShiQu1218/RaspAgent/releases) and check `SHA256SUMS` before running downloaded software.

Install and sign in to Tailscale, then run [packaging/linux/install.sh](packaging/linux/install.sh) as root with `--user <name>` set to the local account that should own and run the node:

```sh
sudo tailscale up
sudo bash install.sh --user "$USER"
```

`install.sh --user <name>` copies the `raspagent` binary (`raspagent-linux-amd64` or `raspagent-linux-arm64`) to `/usr/local/bin/raspagent`, writes `/etc/raspagent/node.yaml` with `data_dir: /var/lib/raspagent` owned by `<name>`, runs `tailscale set --operator=<name>`, installs and starts [packaging/linux/raspagent.service](packaging/linux/raspagent.service), and prints the site URL (`https://<DNSName>:8443`). It refuses to run without root or when `tailscale status` fails.

## First run and Windows installation

Open the HTTPS URL for the node, such as `https://<your-node>.<tailnet>.ts.net:8443`, from a device connected to Tailscale under the owner login. Only the tailnet owner (or `owner_login` in `node.yaml` on a tagged device) is accepted.

The Windows installer is built from [packaging/windows/setup.iss](packaging/windows/setup.iss):

1. Install and sign in to Tailscale on the PC, and ensure MagicDNS and HTTPS certificates are enabled on your tailnet.
2. Download and run `RaspAgentSetup.exe` from the release. Administrator rights are required.
3. For an unsigned installer, Windows SmartScreen may show “Windows protected your PC.” After checking the download source and checksum, use **More info → Run anyway** if you trust it. Do not disable SmartScreen globally.
4. Choose whether to keep Tailscale running at the Windows login screen (`tailscale set --unattended`) and whether to enable network adapter wake and disable Fast Startup. Both changes require your consent. BIOS settings remain manual.
5. The installer stops and removes the old `RaspberryAgent` service and `RaspberryAgentHelper` scheduled task if present, installs `raspagent.exe`, registers and starts the `RaspAgent` service (automatic start, `LocalSystem`) and `RaspAgentHelper` logon task, and writes `%ProgramData%\RaspAgent\node.yaml` (`data_dir: C:\ProgramData\RaspAgent\data`) if it does not exist yet. Service logs are written to `%ProgramData%\RaspAgent\node.log`. No Hub URL or pairing code is requested.
6. Sign out and back in if needed to start the session helper registered by the installer. Engines, PC agents, commands and clipboard operations need a signed-in user. See [troubleshooting](docs/troubleshooting.md).

## Add engines and agents on the website

An **engine** serves a model through an OpenAI-compatible API. An **agent** uses ACP over standard input/output to carry out work. Templates pre-fill editable fields. Commands execute on the selected PC or Pi; saving a template does not install its software. Claude Code sign-in, explicit testing and task startup check for its CLI and install it automatically when missing. Selecting an assistant or browsing its model options never installs a missing CLI.

### Local models

In **Settings → Local models**, add a local model and choose where it runs. Commands and URLs are under **Advanced**.

- **LM Studio:** install LM Studio and make `lms` available to the signed-in PC user. Select the template. It uses `lms server start`, `lms server stop`, health URL `http://127.0.0.1:1234/v1/models`, API base `http://127.0.0.1:1234/v1`, and `lms load {model} --context-length {context} -y` with context length `64000`. Review, save and start it.
- **Custom server:** enter a name, host, its actual start command, optional stop command, health URL and OpenAI-compatible API base. URLs must use a literal loopback address such as `127.0.0.1`, not `localhost` or a LAN address. Under Advanced, set an absolute working directory and model listing/loading commands if needed. Use `{model}` and `{context}` in the load command. Keep the server bound to loopback.

### AI assistants

In **Settings → AI assistants**, choose a template, review the command under **Advanced** and where it runs, press **Test**, then save. Test executes the draft command; use only commands you trust.

- **Claude Code:** add or edit an assistant in **Settings → AI assistants**, choose **Raspberry Pi** or **Computer** under **Runs on**, then test and save. Templates preserve a manually selected host. Create one assistant per host to choose between them for new tasks. The template runs `npx --yes @agentclientprotocol/claude-agent-acp@0.100.0`. Node.js must be available to the selected host's execution account; when using Claude's own service, sign in to Claude Code under that account after installation (`raspagent-exec` on the Pi). Choose **Claude Code + local model** to pre-fill `ANTHROPIC_BASE_URL={apiRoot}`, `ANTHROPIC_AUTH_TOKEN=local` and `ANTHROPIC_MODEL={model}` under Advanced.

  Phone sign-in: select the host, press **Sign in to Claude Code → Open official sign-in page**, authorize on the official website, then paste the complete code (including the text after `#`) into **Sign-in code** and press **Complete sign-in**. After success, test and save the assistant. Missing Claude Code is installed using the [official native installer](https://code.claude.com/docs/en/setup) on the stable channel, under the execution account without administrator/root installation. Existing installations are kept. The login screen shows installation progress and supports cancellation and retry. The installers include Node.js/npx for the ACP adapter. PC sign-in also requires an active Windows user session and an updated Agent supporting this feature.

  Login flows expire after five minutes; changing hosts or leaving the settings page cancels a pending flow. Cancellation does not log out a completed login. Claude Code stores credentials on the execution host, not in browser storage or the Hub. Claude assistants sharing the execution account share its login. Sign-in uses that account's default/inherited config directory; a custom start command selecting a different directory needs its own login. Assistant permissions remain governed by user settings and the existing approval flow.

- **Hermes:** it is optional and is not installed by the base installer. On the Pi, download `install-hermes.sh` from the release, inspect it, and replace the placeholder with an exact trusted tag or commit:

  ```sh
  sudo env HERMES_REF='<exact-tag-or-commit>' bash install-hermes.sh --yes
  ```

  [The script](packaging/pi/install-hermes.sh) replaces `/opt/hermes` with a root-owned installation. It does not schedule automatic updates; keep Hermes automatic updates off. It does not set an upstream auto-update option, so that setting cannot be confirmed from this repository. The spec records a spike with Hermes `0.22.6`, but this repository does not establish its upstream tag spelling. Select the Hermes agent template (`hermes acp`, host Pi), test and save it. Its local-model environment is editable.

Pi agents and commands run as the unprivileged `raspagent-exec` account, separate from the Hub's `raspagent` account. PC agents run with the signed-in user's rights. Agents decide when to ask permission; a phone prompt is not a security boundary. Read [security](docs/security.md) before enabling them.

In **New task**, choose an AI assistant or local model in the composer. Sending can wake the computer and start the model. Local-model selection starts the engine and runs its configured load command. Only one local model runs at a time.

## Features and limits

- Wake, shut down and reboot the paired PC; show whether a user is signed in.
- Live PC and Pi metrics; NVIDIA GPU metrics when `nvidia-smi` is available. No metric history.
- Editable engines and ACP agents, model selection, streamed chat and agent permission prompts. No push notifications.
- Shared-folder file uploads/downloads, folder zip transfer, new folders, camera uploads and chat attachments. No resumable transfers.
- Text clipboard exchange by a human button press, with a signed-in PC user.
- Per-client MCP tokens, permissions, website approvals and a 30-day audit log. MCP endpoint: `https://<your-pi>.tailnet.ts.net/mcp`. Use **Settings → External AI access** to get its token and a copyable Claude Code connection command.
- English and Traditional Chinese UI. One PC and one human owner; no screen viewing, remote login or forced power-off.

[Troubleshooting](docs/troubleshooting.md) · [Security and vulnerability reports](docs/security.md) · [GPL-3.0 license](LICENSE)

## Website navigation

The drawer contains **New task**, **Send files**, **Computer**, **Needs approval** (when pending), **In progress**, **Recent**, and **Settings**. Each task has its own `#/work/:id` link. Ending a task keeps a read-only conversation. Idle model tasks appear under Recent.

Settings (`#/settings`) groups AI assistants, local models, folders and uploads, language, computer and pairing, updates, and task history. External AI access, activity log, and backup and restore are marked Advanced. Use Backup and restore to export or import configuration; secret values must be entered again. Language is changed in Settings, and update apply and rollback remain confirmed actions.

Task history is stored on the Raspberry Pi, by default for 90 days. Choose 30, 90, 365 days or forever in **Settings → Task history**; deleting all removes ended tasks only, after confirmation. Transcripts are plain text in the database; see [security](docs/security.md).

## Multiple computers

One Raspberry Pi can pair with multiple Windows computers. Generate a fresh code in Settings → Computer and run the installer on each additional PC. Existing pairings remain intact; pairing the same MAC again updates its endpoint and credential.

Use the computer selector in the navigation to choose a target independently in each browser tab. Switching reloads the page and returns to a new task; assistant sessions remain bound to their original PC. Shared folders, upload destinations, and task history are per computer. Assistant and engine definitions remain shared. Finish file transfers before switching; a page reload interrupts an active model-response stream.

REST/SSE requests accept `?computer=<id>`; `GET /api/v1/computers` lists paired computers. MCP clients can connect to `/mcp?computer=<id>`. Omitting the selector preserves the first PC (ID 1). Existing pairings and `agent-token.json` are retained; additional PCs use separate `agent-token-<id>.json` files. Schema version 11 cannot be opened by an older Hub; restore a backup before downgrading.

### HDMI screen capture

With an HDMI capture card attached to the Pi, enable **Settings > Screen capture** to view the selected PC's screen, including while the PC Agent is offline. Capture is off by default and exposes all screen content to this website and authorized external AI MCP clients (`screen_capture`, class `control`). The Pi installer includes ffmpeg and GC553 USB configuration; replug the card or reboot afterward. See [troubleshooting](docs/troubleshooting.md#hdmi-capture-states) and [security](docs/security.md#hdmi-screen-capture). Website-started ACP agents do not automatically receive MCP tools.

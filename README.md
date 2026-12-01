# RaspAgent

[繁體中文](README.zh-TW.md)

Use a private website on a Raspberry Pi to wake, monitor and shut down a Windows PC from your phone. You can also transfer files, chat with local models, and run configurable AI agents. Tailscale is required; there is no public website or direct LAN access.

**Hardware verification status:** installer flows end to end, release update and rollback on a real Pi, and Android browsers have not been verified on real hardware.

Windows keeps the original `RaspberryAgent` service, task, pipe and directory identifiers, firewall rule name, and installer identity so upgrades preserve pairing and reuse the existing installation. The displayed product name is RaspAgent.

## Requirements

- Raspberry Pi 5 with a 64-bit Debian-based system for the Hub. The image build uses Raspberry Pi OS Bookworm arm64.
- A Windows x64 PC and a phone with a browser.
- Tailscale installed and signed in on every device, on the same tailnet (your private Tailscale network).
- The Pi and PC on the same LAN. The PC needs wired Ethernet and BIOS/UEFI support for Wake-on-LAN; Wi-Fi wake is not supported.
- The Pi installer/image and Windows installer bundle a private Node.js LTS runtime with `npx` for the Claude Code ACP adapter; no manual Node.js installation is needed. A missing Claude Code CLI is installed automatically on first use; sign in there when using its own service.
- Install other model servers or agents you want to use separately. None is required for power, monitoring or file transfer.

## Hardware and wiring

This is the setup the author runs and has verified on real hardware. Other hardware that meets the requirements above also works; the capture card and keyboard/mouse adapter must match the USB IDs listed here.

| Role | Hardware |
| --- | --- |
| Hub | Raspberry Pi 5 (4GB), official 27W USB-C power supply, Wi-Fi |
| PC | ASUS TUF GAMING B850-PLUS WIFI + NVIDIA RTX 5080, wired Ethernet |
| Monitor | ASUS PG27UCDM |
| HDMI capture | AVerMedia GC553 (USB ID `07ca:0553`) |
| HDMI splitter | 1-in, 2-out HDMI splitter |
| Keyboard/mouse | CH9329 + CH340 dual USB-A cable (Pi side USB ID `1a86:7523`; CP2102 `10c4:ea60` also supported) |

```text
                                          ┌── HDMI ──► Monitor (PG27UCDM)
RTX 5080 HDMI out ── HDMI ──► Splitter 1→2 ┤
                                          └── HDMI ──► GC553 capture ── USB ──► Pi blue USB 3.0

PC USB port ◄── CH9329 end ══ dual USB-A cable ══ CH340 end ──► Pi blue USB 3.0

PC Ethernet ── cable ──► Router ◄── Wi-Fi ── Raspberry Pi 5 ◄── official 27W USB-C PSU
```

### Wiring steps

1. **Unplug the monitor's DisplayPort cable.** BIOS and boot screens go to one output only; if DP stays connected, the BIOS uses it and the capture card never sees the BIOS. Run the RTX HDMI output into the splitter instead: one output to the monitor, one to the GC553.
2. **Plug the GC553 USB cable into a blue USB 3.0 port on the Pi.** The Pi installer sets `usbcore.quirks=07ca:0553:c` (without it the card streams once and then stalls); replug the card or reboot afterward. Without an HDMI signal the card streams a fixed "No Signal" frame.
3. **Dual USB-A cable: the CH340 (serial) end goes to the Pi, the CH9329 (keyboard/mouse) end goes to the PC.** Reversed, nothing works. Prefer a rear I/O USB port on the motherboard. Keep the module in its factory protocol mode at 9600 baud. When the PC is fully unpowered, the CH9329 side has no power and the website shows `no_response`; that is expected.
4. **Use the official 27W supply.** The Pi 5 only allows full USB current on a 5V/5A supply; do not run both USB devices from an ordinary phone charger.
5. **Network: the PC must be wired; the Pi may use Wi-Fi.** The Pi broadcasts the wake packet on its default-route interface (detected by the installer and written to `lan_interface` in `/etc/raspagent/hub.yaml`; `wlan0` on Wi-Fi), and the router delivers it to the wired PC. If you later switch interfaces, edit `lan_interface` and run `sudo systemctl restart raspagent-hub`. If wake fails, check that the router has no AP/client isolation between wireless and wired.

### BIOS and Windows settings

- BIOS: enable wake from the network adapter (ASUS: `Advanced → APM Configuration → Power On By PCI-E`) and disable `ErP Ready`, otherwise the adapter loses power after shutdown.
- Windows: the Windows installer can enable Wake on Magic Packet and turn off Fast Startup for you, with your consent.

### Check the wiring

Run `lsusb` on the Pi; it should list `07ca:0553` (GC553) and `1a86:7523` (CH340). Then open **Settings > Screen capture** and **Settings > Keyboard & mouse** on the website, select this PC, enable each and press **Check again**. States are explained in [troubleshooting](docs/troubleshooting.md#hdmi-capture-states).

## Install the Pi Hub

Release filenames below match the [release workflow](.github/workflows/release.yml). It creates drafts; assets are available to users only after a maintainer publishes a release. Download from [Releases](https://github.com/ShiQu1218/RaspAgent/releases) and check `SHA256SUMS` before running downloaded software.

### New Pi

1. Download `raspagent-hub.img.xz` and write it with Raspberry Pi Imager.
2. On the card's boot partition, create a plain text file named `raspagent-authkey` containing your Tailscale auth key. Linux mounts this partition at `/boot/firmware`.
3. Boot the Pi. `packaging/pi/firstboot.sh` removes the key file before attempting to join Tailscale, then publishes the Hub with Tailscale Serve. A failed join needs a new key file. SSH is disabled in the image build.

The scripts do not read a Tailscale auth key from Imager customization fields; use the file above.

### Existing Pi

Use a terminal on the Pi. Download `install.sh` from the release, inspect it, and install and sign in to Tailscale before running it:

```sh
sudo tailscale up
sudo bash install.sh
```

The actual script is [packaging/pi/install.sh](packaging/pi/install.sh). It can install Tailscale if missing, but completing setup requires Tailscale to be signed in. In that case, run `sudo tailscale up`, then finish with:

```sh
sudo bash /usr/local/lib/raspagent/install.sh --finish
```

The installer downloads the Hub and service files, checks downloaded assets against release checksums, creates service accounts, and publishes `/run/raspagent/hub.sock` through `tailscale serve --bg`. Configuration is in `/etc/raspagent/hub.yaml`.

## First run and Windows installation

Open the HTTPS URL printed by the Pi installer, such as `https://<your-pi>.tailnet.ts.net`, from a device connected to Tailscale.

The first visit has four steps: create the owner, connect your computer (installer, Raspberry Pi address and pairing code), test wake, then optionally add an AI assistant. Pairing advances automatically. Wake troubleshooting stays closed until requested or wake fails. Leave and resume from the drawer in the same browser. Folders, local models and external AI access live in Settings.

The Windows installer is built from [packaging/windows/setup.iss](packaging/windows/setup.iss):

1. Install and sign in to Tailscale on the PC.
2. Download and run `RaspAgentSetup.exe` from the release. Administrator rights are required.
3. For an unsigned installer, Windows SmartScreen may show “Windows protected your PC.” After checking the download source and checksum, use **More info → Run anyway** if you trust it. Do not disable SmartScreen globally.
4. Enter the Hub HTTPS URL without a port and a current pairing code. The wizard's pairing step shows both.
5. Choose whether to keep Tailscale running at the Windows login screen and whether to enable network adapter wake and disable Fast Startup. Both changes require your consent. BIOS settings remain manual.
6. Sign out and back in to start the session helper registered by the installer. Engines, PC agents, commands and clipboard operations need a signed-in user.
7. After sign-in, a RaspAgent icon appears in the notification area. Use **Turn off / Turn on** in its menu to pause or resume the Agent (the service keeps its port; the Hub sees the Agent as offline while paused).

Pairing codes last 10 minutes, work once, and are invalidated after five failed attempts. The installer supports retrying with a new code. See [troubleshooting](docs/troubleshooting.md).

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

With an HDMI capture card attached to the Pi, enable **Settings > Screen capture** to view the selected PC's screen, including while the PC Agent is offline. Capture is off by default and exposes all screen content to this website and authorized AI MCP clients (`screen_capture`, class `control`). The Pi installer includes ffmpeg and GC553 USB configuration; replug the card or reboot afterward. See [troubleshooting](docs/troubleshooting.md#hdmi-capture-states) and [security](docs/security.md#hdmi-screen-capture). Pi-hosted ACP agents with RaspAgent tools enabled (default for Claude Code on Pi) receive a temporary per-session MCP client (`DefaultPolicy`); PC-hosted agents do not.

### CH9329 USB keyboard and mouse control

USB-HID keyboard and mouse control is available in **Settings > Keyboard & mouse** (`#/settings/hid`) and is off by default (with a separate toggle for external AI MCP clients). Using a CH9329 serial-to-HID adapter wired between the Pi and PC, you can click the screen in Control mode, send BIOS/system keys, or type ASCII text even when Windows or the PC Agent is offline. Typed text is never stored in audit logs. See [troubleshooting](docs/troubleshooting.md#ch9329-usb-hid-states) and [security](docs/security.md#ch9329-usb-hid-keyboard-and-mouse-control).

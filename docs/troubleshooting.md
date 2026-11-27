# Troubleshooting

## The PC does not wake

- Enable Wake-on-LAN or PCI-E power-on in BIOS/UEFI. Menu names vary. Disable ErP if it removes network adapter power after shutdown; the installer cannot change BIOS settings.
- Use wired Ethernet on the PC. Wi-Fi wake is not supported. Keep the Pi and PC on the same LAN; Tailscale does not carry the LAN wake broadcast between networks.
- Turn off Windows Fast Startup. In the wired adapter's properties, enable Wake on Magic Packet and, where the driver offers them, allow the device to wake the computer and restrict wake to magic packets. Check power-management settings that disable wake or cut adapter power after shutdown.
- The Windows installer's optional wake step runs `configure-wake.ps1`. It enables magic-packet wake on active physical Ethernet adapters and disables Fast Startup; it does not configure every driver setting.
- Check `lan_interface` in `/etc/raspagent/hub.yaml`. It must be the Pi interface on the PC's LAN, not its Tailscale interface.

The Hub waits up to three minutes and does not resend automatically. After correcting settings, retry. There is no forced power-on or forced shutdown fallback.

Power status comes from the Windows Agent, not a physical power sensor. Manually powering on into BIOS does not make the Agent reachable. Clicking Wake in BIOS waits for Windows for up to three minutes; turning the PC off in BIOS cannot end that wait early. A timeout means Windows did not respond, not proof that the PC never powered on. An unreachable Agent also cannot prove the PC is off.

## BIOS video is not shown

Enable capture in **Settings > Screen capture** and select the computer connected to the card. Capture is independent of the Windows Agent and can show BIOS if the GPU sends its BIOS output to the card. Turning off the main monitor does not guarantee that firmware switches to another GPU port. Check the capture status and HDMI routing; do not treat an HDMI signal as proof that Windows is ready. BIOS routing with the main monitor off still needs hardware verification.

## Pairing fails

The code lasts 10 minutes, is single-use, and is invalidated after five failed attempts. Generate a fresh code and retry in the installer. Both machines must be signed in to Tailscale and permitted to reach each other. Use the Hub's HTTPS URL without a port, not a LAN address. Hub and Agent protocols must match. Pairing currently requires exactly one active physical wired adapter so it can choose the wake address; no active wired adapter or several active ones will fail.

Get a code from the setup wizard's pairing step, or from **Settings → Computer and pairing** (`#/settings/computer`). A code that expired or failed five times needs a new one.

To pair later, run this in an administrator PowerShell after replacing the placeholders (the path assumes the default installation directory):

```powershell
& "$env:ProgramFiles\RaspberryAgent\raspagent-agent.exe" pair 'https://<your-pi>.tailnet.ts.net' '<pairing-code>'
Start-Service RaspberryAgent
```

Re-pairing revokes the previous pairing token. If the PC is unreachable only before login, check whether you consented to Tailscale unattended mode during installation. Sign out and back in if desktop-dependent operations report no user session.

## The Tailscale Serve URL does not open

Check that Tailscale is connected on the phone and Pi and that you are using the printed HTTPS URL. On the Pi:

```sh
tailscale status
tailscale serve status
systemctl status raspagent-hub.service
journalctl -u raspagent-hub.service
```

If Tailscale is not signed in, run `sudo tailscale up`. To finish publishing again:

```sh
sudo bash /usr/local/lib/raspagent/install.sh --finish
```

Follow any Tailscale instructions to enable HTTPS/Serve for your tailnet. Do not use Funnel or open a LAN port as a workaround. The Hub uses `/run/raspagent/hub.sock`, not a TCP port. `hub_url` in `/etc/raspagent/hub.yaml` must match the public-facing Serve URL. Only the recorded Tailscale owner can use the website after registration; a different login is rejected. The current identity mode is `serve-socket`; there is no implemented `whois` fallback.

## A local model fails to start

Read its error and recent output in **Settings → Local models** (`#/settings/models`). Check the selected host, installed executable, command quoting, absolute working directory and available memory/VRAM. Templates do not install software. On Windows, sign in so the session helper can start the process; a running Agent service alone is insufficient.

Health and API URLs refer to the selected host and must use a literal loopback address. Check the port and API path. A process that exits immediately or never passes its health check is not ready. Correct the configuration and start it again; there is no automatic retry.

## A model's context is too small

In the local model's Advanced settings, increase the context length (`contextLength` in the website API) and check that its load command uses `{context}`. The LM Studio template uses `lms load {model} --context-length {context} -y` and `64000`. Select the model again to reload it. Allow enough memory/VRAM; a larger context uses more memory. LM Studio's implicit model loading can choose a smaller context, so use the explicit load command rather than assuming its default is sufficient.

## An AI assistant fails Test

Test runs the draft command before saving and displays its error and captured output. Check that the command starts an ACP agent over standard input/output, not an interactive terminal application or a model API server. Verify the executable, exact package version, working directory and login credentials on the selected host. PC agents need a signed-in user and helper. Pi agents run as `raspagent-exec`; installations and credentials in another account's home are not automatically available to them.

## Claude Code on the Pi cannot run Windows commands

For website tasks using the Claude Code ACP template with host **Pi**, the Hub supplies its MCP endpoint when creating a new task. Ask Claude to use `command_run` with `target: "pc"` and a PowerShell command; its ordinary shell tools run on the Pi. The MCP endpoint stays on the computer selected when the task started. The Pi must be able to reach the configured Hub HTTPS URL over Tailscale.

Windows must be running with the Agent reachable and a user signed in for the session helper. Commands use the default AI-client policy and wait in **Needs approval** before running; an ACP tool permission prompt may also need a response. This does not execute commands in BIOS or provide forced power control.

After updating the Hub, start a new task so it receives the MCP configuration. Each task gets a separate AI-client credential, revoked on start failure, task failure or task close. If the Hub is stopped uncleanly, leftover **Claude Code on Pi** clients can be revoked in Settings; normal cleanup cannot run after a crash. Claude started directly over SSH still needs its own MCP configuration.

## Node.js or npx is missing

If Pi installation fails before downloading Claude Code, confirm `id raspagent-exec` succeeds and `systemctl show -p NoNewPrivileges --value raspagent-hub` reports `no`. A missing execution account or an old service/drop-in setting `NoNewPrivileges=yes` prevents the Hub's restricted `sudo -u raspagent-exec` command from running. Repair these installation prerequisites as an administrator; do not run Claude Code as root or give the Hub unrestricted sudo. Run `packaging/pi/verify.sh` as root to check the account separation and service configuration.

The Pi installer/image and Windows installer bundle Node.js LTS and `npx`, without changing the system Node.js or PATH. Claude commands use `/usr/local/lib/raspagent/node/bin` on the Pi and the `node` directory beside `raspagent-agent.exe` on Windows. If an older installation reports `npx: not found`, rerun the new full installer on that host; a binary-only in-app update does not add the runtime. Restart the Windows user session after reinstalling. Source builds without the bundled runtime still need Node.js 22+ and `npx` on PATH. The template is `npx --yes @agentclientprotocol/claude-agent-acp@0.100.0`; its first run also needs access to the package registry. Successful Claude sign-in alone does not verify the ACP adapter.

Claude Code itself is installed automatically when missing, on first login, test or startup of its ACP adapter. It uses the official native stable installer under the execution account, including `raspagent-exec` on the Pi. Installation failures report a controlled reason or exit code; check outbound HTTPS to the official installer/download service, free disk space and write access to that account's home. The install subprocess times out after two minutes. Retry after fixing the cause. Cancellation stops a pending operation; it does not uninstall a completed installation. Installations in another user's home are not shared automatically.

## iPhone does not offer folder upload

Use the zip fallback: compress the folder in Files, upload the zip, and choose extraction on the website. Check the displayed destination first. Extraction rejects paths outside the destination and asks before overwriting existing files. Folder downloads are streamed as zip files. Browser folder-selection support varies; Android browsers have not been verified on real hardware.

## Clipboard is unavailable

Sign in to Windows and ensure the session helper is running. Clipboard actions use that user's desktop session; the service cannot provide a clipboard at the login screen. Use the website buttons over HTTPS and grant browser clipboard access if requested. Phone clipboard reads need a button press and may be limited by the browser. Clipboard routes are human-only and have no MCP tool.

## Finding settings and task history

Open the drawer for New task, Files, Computer, Needs approval, and Settings. Pairing and installed versions are under **Settings → Computer and pairing**; update apply and rollback are under **Settings → Updates**. Upload defaults are under **Settings → Folders and uploads → Upload locations**. Configuration export and import are under **Settings → Backup and restore**.

Ended tasks stay readable in Recent and cannot continue. Start a new task with the same assistant instead. **Settings → Task history** controls retention and confirms deletion of all ended tasks. The four-step first-run flow can be resumed through the drawer; its BIOS checklist stays collapsed until requested or a wake test fails.

## HDMI capture states

Open **Settings > Screen capture** (`#/settings/capture`), select the computer wired to the card, enable capture and use **Check again**. Capture works while Windows and the PC Agent are offline; it does not wake the PC.

| State | Next step |
| --- | --- |
| `disabled` | Enable capture only if the website and authorized AI clients may view all screen content. |
| `no_device` | Check the USB cable and that `/dev/v4l/by-id/usb-*-video-index0` exists. |
| `stream_failed` | Run `sudo bash packaging/pi/install.sh --capture`, then replug the USB cable or reboot. Check the Hub journal for the short stream error. |
| `no_signal` | Check the HDMI cable and that the PC is on. The card can stream its own No Signal image while HDMI is disconnected. |
| `signal` | A GC553 frame differs from the No Signal reference. |
| `unverified` | A frame is available, but this card has no signal-detection template. |

The AVerMedia GC553 requires `usbcore.quirks=07ca:0553:c`. The installer merges this with other quirks in the single-line `/boot/firmware/cmdline.txt`, preserving its original `.bak`. It also sets the live kernel parameter only if empty; image builds skip the live write. The quirk applies only to devices enumerated afterward, so replug the card or reboot. A missing quirk can make ffmpeg fail with ENOENT. Never reset the USB device from software: the card may disappear until physically replugged.

The installer installs ffmpeg, adds only `raspagent` to `video`, and configures the Hub service's supplementary group. `raspagent-exec` must remain outside `video`. Capture uses uncompressed `yuyv422` input at 1920x1080 and skips startup frames. One Hub process reads the card; do not start a second reader alongside it. No other resolutions, audio, recording, keyboard or mouse emulation are provided.

## CH9329 USB-HID states

Open **Settings > Keyboard & mouse** (`#/settings/hid`), select the computer wired to the CH9329 adapter, enable control, and use **Check again**.

| State | Next step |
| --- | --- |
| `disabled` | Enable USB keyboard and mouse control in settings. |
| `no_device` | Check the USB cable connected to the Raspberry Pi (`ls -l /dev/serial/by-id/usb-*`). Confirm the CH340/serial side is on the Pi and the HID side is on the PC. |
| `no_response` | The PC may be powered off (CH9329 side unpowered), or the module is not in default 9600 baud protocol mode, or `brltty` / `ModemManager` claimed the port. |
| `disconnected` | The CH9329 responded over serial, but its USB-HID side is not enumerated by the PC. Check the PC USB cable or wake the PC. |
| `ready` | Both serial and PC USB-HID connections are active. |

Switch Windows to English input (IME) before typing ASCII text. Absolute mouse taps assume a single display matching the HDMI capture; BIOS setup screens typically require keyboard input.

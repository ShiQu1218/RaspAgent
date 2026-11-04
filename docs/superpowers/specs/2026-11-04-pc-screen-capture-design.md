# PC screen capture through the HDMI capture card

Status: approved direction, 2026-11-04. Goal: the owner sees the PC screen on the phone website, and an AI client can take a screenshot, both through an HDMI capture card on the Pi. A later phase adds USB keyboard and mouse emulation for BIOS control, so nothing here may depend on Windows, the PC Agent or pairing health.

## Hardware facts (measured on the real Pi, 2026-11-04)

- Card: AVerMedia GC553, USB `07ca:0553`, uncompressed formats only. Use `yuyv422` at `1920x1080`.
- Device path: `/dev/v4l/by-id/usb-*-video-index0`. Do not hardcode `/dev/video0`.
- Required kernel setting: `usbcore.quirks=07ca:0553:c`. Without it streaming fails with ENOENT, even after a replug. It only applies to devices enumerated after it is set.
- Working command shape: `ffmpeg -hide_banner -loglevel error -f v4l2 -input_format yuyv422 -video_size 1920x1080 -framerate 30 -i DEVICE ...`.
- Skip the first frames after a stream starts.
- With HDMI unplugged, streaming succeeds and returns a fixed `No Signal` image. The card's input status stays `ok`, so it cannot be used for detection.
- Reference frame: `internal/hub/capture/testdata/nosignal-gc553.png`.
- Encoding 1080p at 15 fps to MJPEG used about 0.5 of a CPU core.
- Assume one process can read the card at a time. All readers go through one Hub service.
- Never reset the USB device from code. A software reset dropped the card until it was replugged.

## Security boundary

Only the Hub account (`raspagent`) can read the card. `raspagent-exec` must never be in the `video` group. The setting is therefore a real boundary: when it is off, no frame leaves the Hub by any route.

## Backend: `internal/hub/capture`

A `Service` shared by all computers, created once and passed through `server.Deps`. It owns one ffmpeg process.

- `Frame(ctx)` returns the newest JPEG. It starts ffmpeg if needed and waits for a frame with a bounded timeout. Output about 10 fps of MJPEG on stdout and split frames on JPEG SOI/EOI markers, with a maximum frame size.
- ffmpeg stops after 15 seconds without a `Frame` call, and at once when capture is disabled. It must never be left running or orphaned. Inject the process start and the device lookup so tests run without hardware or ffmpeg.
- `Status(ctx)` returns one of:
  - `disabled`: setting is off; do not touch the device.
  - `no_device`: no matching device path.
  - `stream_failed`: device exists but no frame arrived. Include a short error for the log, not the response.
  - `no_signal`: frame matches the template.
  - `signal`: frame differs from the template and the card is known to have a template.
  - `unverified`: a frame arrived but this card has no template, so the signal cannot be judged.
- Detection, in pure Go: decode the JPEG, reduce to a 64x36 grayscale grid, compare by mean absolute difference with a stored GC553 grid. Match only on USB ID `07ca:0553`, read from the device's sysfs parents. Generate the stored grid from the reference frame in a test helper or embedded asset, and add `// shortcut: template covers GC553 only, add templates when other cards are reported`.

## Settings and API

Add to `api/openapi.yaml`, then regenerate both API layers using the repo's existing commands.

- `GET /api/v1/settings/capture` returns `{ enabled, computerId }`. `PUT` changes them with the same class and audit style as other settings. Default is off. Persist with a new migration, following the existing settings pattern.
- `computerId` names the computer wired to the card. It defaults to the currently selected computer when enabled.
- `GET /api/v1/capture/status` returns `{ state, width?, height? }`.
- `GET /api/v1/capture/frame` returns `image/jpeg` with `Cache-Control: no-store`. If disabled, respond 403 `capture_disabled`. If the requested computer is not `computerId`, respond 404. For `no_device` or `stream_failed`, respond 503 with the state as the error code. A `No Signal` frame is returned with header `X-Capture-State: no_signal`.
- Audit: the phone polls this route, so write at most one audit row per login per minute. Never store image data in audit rows, activity or logs.
- These routes follow the same human and identity rules as the other REST routes. Bearer tokens remain rejected.
- All routes must work while the PC is offline.

## MCP tool `screen_capture`

- Add to `ToolClasses()` with class `ops.Control`, target `pc`, no arguments.
- Runs through the existing runner, so policy and audit apply on every call.
- Returns MCP image content (`image/jpeg`), not JSON. `No Signal` returns an error explaining that the PC has no HDMI output, never the image. Disabled returns a clear refusal.
- Update `mcpserver` tests and `docs/security.md`.
- Find out whether website-started agents on the Pi and PC receive this MCP server automatically. Do not add new wiring if none exists; state the answer in your final report.

## Website

Use existing primitives, tokens and CSS conventions only: `ListGroup`, `ListRow`, `Button`, `Alert`, `Sheet`, `SettingsHeader`. Add no new colors, fonts, shadows or dependencies. All text goes in both `web/src/i18n/en.ts` and `zh-TW.ts`. Mobile first, with at least 44px touch targets and a proper label on the switch.

**Settings.** Add a `capture` row to the second group in `SettingsIndex`, route `#/settings/capture`.

- A switch labelled "PC screen capture", with text stating that AI assistants and this website can then see everything shown on that PC's screen, including passwords and private content.
- A state line for the status values, a "Check again" button, and a preview image when a frame exists.
- A computer selector, only with more than one computer.
- Next-step text per state:
  - `no_device`: check the USB cable.
  - `stream_failed`: run the installer's capture step, then replug the USB cable.
  - `no_signal`: check the HDMI cable and that the PC is on.

**Computer screen.** When enabled and the selected computer matches, show a "Screen" section above the metrics, in every PC state including offline.

- A 16:9 image with `object-fit: contain`. Tap opens it full screen, using the Fullscreen API where available and an overlay otherwise.
- Update by polling `/capture/frame`: request the next frame only after the last one loaded, about 5 per second at most, using object URLs that are revoked. Stop while the document is hidden or the screen unmounts.
- Show the state text in place of the image when no frame is available, and a `No signal` label when the header says so. Back off to one request every 5 seconds after errors.
- When capture is off, show nothing on this screen.

## Packaging

- `install.sh`: install `ffmpeg`; add `raspagent` to `video` with `usermod -aG`; add `usbcore.quirks=07ca:0553:c` to `/boot/firmware/cmdline.txt` when that file exists. Keep the file a single line, merge with any existing `usbcore.quirks` value, stay idempotent, and keep a `.bak` copy. Also write the value to `/sys/module/usbcore/parameters/quirks` when it is empty. Announce the change with `say`, and say that the card needs a replug or reboot. Honor `RASPAGENT_IMAGE_BUILD=1`.
- `raspagent-hub.service`: add `SupplementaryGroups=video`.
- `verify.sh`: check `raspagent` is in `video`, `raspagent-exec` is not, and the exec account cannot open a capture device if one exists.
- `docs/troubleshooting.md`: add the capture states and the quirk. Update both READMEs briefly.

## Tests

Follow TDD. Cover at least:

- Frame splitting across read boundaries and oversized frames.
- Idle stop, stop on disable, and restart after an ffmpeg crash, without leaked processes.
- Detection of the reference frame as `no_signal`, and of synthetic frames as `signal`. Never commit a real desktop screenshot.
- Unknown card returns `unverified`.
- Setting off blocks REST and MCP, with no process started.
- Wrong computer returns 404, Bearer tokens are rejected, and audit is throttled.
- MCP returns image content and refuses `No Signal`.
- React tests for the settings screen and for polling stop and backoff.
- Script checks for the `cmdline.txt` merge.

## Out of scope

Keyboard and mouse input, BIOS test, audio, resolutions other than 1920x1080, recording, and multiple capture cards.

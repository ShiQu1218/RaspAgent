# Core Spike Results

Run on 2026-11-03 against the reference environment in the design spec. Spike code was throwaway and is not kept.

| ID | Question | Result | Evidence |
|---|---|---|---|
| S1 | Can the Pi wake the PC from full shutdown? | **Pass, 3 of 3** | Each cycle was a Windows power-off. The PC answered 60 to 63 seconds after the magic packet. |
| S2 | Can a service-triggered helper start GUI apps in the user's session? | **Pass** | A SYSTEM client in session 0 reached a logon-task helper over a named pipe. Notepad and LM Studio started in session 1, and the LM Studio API returned 200. |
| S3 | What is reachable with no user session? | **Pass** | During sign-out, a SYSTEM process answered over LAN and Tailscale and reported no user session. The helper returned at next logon. |
| S4 | Do `tailscale serve` identity headers work through a Unix socket? | **Pass on iPhone** | `Tailscale-User-Login` arrived, direct LAN access failed, and another Unix user was denied the `0600` socket. Android is on the release checklist. |

## Findings that affect implementation

- **Tailscale unattended mode is required.** Otherwise the tailnet may be unavailable without a user session. The Windows installer must request it with consent.
- **Windows Firewall needs an inbound rule** for the Agent port, limited to the Tailscale interface.
- **Timing.** The tailnet path was ready about 50 seconds after boot, within the 3-minute wake timeout.
- **Tailnet blips.** Tailnet connections dropped for up to about 12 seconds shortly after logon, while LAN stayed up. The offline threshold must tolerate this.
- **`Host` header.** With a Unix socket target, the Hub receives `Host: localhost`, so Host checks must use that value in socket mode. `Origin` still carries the real URL.
- **Helper exit.** The helper exited once during its first `lms server start`, and a repeat did not reproduce it. The service must restart a lost helper.
- **Accounts without a password.** Such a PC signs in by itself, so `online-no-session` is brief. Accounts with a password stay in that state until logon.

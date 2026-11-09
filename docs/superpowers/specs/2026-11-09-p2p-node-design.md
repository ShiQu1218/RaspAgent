# P2P nodes

Status: approved direction, 2026-11-09. Replaces the central Pi Hub with equal nodes. The owner chose: Tailscale stays the network layer; one owner; each node keeps only its own data; no automatic upgrade from the Hub (export and import only).

## Goal

The same program runs on Windows, Linux with a desktop, and headless Linux. Every node serves the website. The owner reaches the whole network from any node that is on. Any node can be off without stopping the others. Wake-on-LAN, resource monitoring and the capture card are optional plugins.

## Sub-projects

Each ships on its own and gets its own plan.

| # | Sub-project | Result |
|---|---|---|
| 1 | Node core | Each computer runs a standalone node: website, owner identity from Tailscale, local assistants, local models, files, tasks, MCP |
| 2 | Discovery and P2P topology | Every node lists the owner's other nodes; the topology screen collects data from all online nodes |
| 3 | Cross-node grants and MCP forwarding | An assistant on B operates C under C's grants |
| 4 | Plugins | Wake-on-LAN, resource monitoring, capture card |
| 5 | Hub export and import | Move settings from the old Hub |

## Decisions that hold for every sub-project

- **Network and identity:** Tailscale. A node talks to its local `tailscaled` LocalAPI (Linux socket `/var/run/tailscale/tailscaled.sock`, Windows named pipe `\\.\pipe\ProtectedPrefix\Administrators\Tailscale\tailscaled`). It uses `status` (self, peers, users), `whois` (who is calling) and `cert` (TLS for its MagicDNS name). No `tailscale.com` Go module; a small HTTP client is enough.
- **Owner:** the Tailscale login that owns the node's own device. A tagged device has no owner login, so its config must name `owner_login`. Only the owner's requests are accepted on the website and API.
- **Trusted peers (sub-project 2):** devices owned by the owner login that answer as RaspAgent nodes.
- **Data ownership:** a node stores only its own data: its assistants, its local models, its folders, its task history, and the grants saying who may operate it. Nothing is replicated; other nodes show a cached, read-only copy while it is offline.
- **Authority to operate a node:** the target node checks its own grants. The trust boundary is the node: a compromised B can impersonate any assistant on B, never another computer.
- **Plugins:** compiled into the same binary and switched on per node in its config. No plugin protocol.

## Sub-project 1: node core

### What changes from the Hub

- New binary `raspagent` replaces `raspagent-hub` and `raspagent-agent`. Subcommands: `run` (foreground; Linux, headless and systemd), `service` (Windows service), `helper` (Windows user-session helper, unchanged role).
- **Listening:** the website and API listen on the node's Tailscale IPv4 address, port `8443` by default, HTTPS with the certificate from LocalAPI `cert` for the node's MagicDNS name. The site is `https://<node>.<tailnet>.ts.net:8443`. `tailscale serve` and the Unix socket are no longer used.
- **Request identity:** every request is identified by LocalAPI `whois` on its remote address. The login must equal the owner, else `403 owner_required`. Identity headers are never trusted. CSRF stays as today: non-GET requests need `Origin` equal to the node's own origin.
- **MCP for local assistants:** a second listener on `127.0.0.1` (port `8444` by default) serves only `/mcp`, authenticated only by the existing per-task bearer tokens. The `HubURL` given to assistants becomes this loopback URL.
- **Local execution:** definitions keep `host: "pc"` meaning "this node"; `"pi"` is rejected. `computerId` is always `1` (the node itself); the Phase 1 grant and `computerId` code stays and is reused by sub-project 3.
  - Linux: assistants and model commands run in-process through `session.NewHelper` as the node's own user (the Pi host without `sudo`).
  - Windows: the node runs as a service and starts processes in the signed-in user's session through the existing helper pipe, as the Agent service does today.
- **Files, clipboard, browse:** served by the existing agent API handler, mounted in-process on a loopback listener with a random token, and recorded as computer 1's pairing so the existing proxy code is reused.
- **Removed from the core:** pairing codes and the pairing UI, the Pi engine host, power and Wake-on-LAN, the capture card, the Hub update flow. Power and capture return as plugins in sub-project 4. The power API answers `404` and the UI hides power actions when it is absent.
- **First run:** no owner claim step. The setup screen only offers adding an AI assistant.

### Packaging

- Linux (desktop and headless): systemd system unit running `raspagent run` as a chosen user. The installer runs `tailscale set --operator=<user>` so that user can use LocalAPI, and checks that HTTPS certificates are enabled on the tailnet.
- Windows: the existing Inno Setup installer installs `raspagent.exe` as the `RaspAgent` service plus the helper task, with no pairing step.
- Release: `raspagent` for `windows/amd64`, `linux/amd64`, `linux/arm64`.

### Errors

- LocalAPI unreachable or HTTPS certificates disabled: `raspagent run` exits with a message naming the fix (`tailscale up`, `tailscale set --operator`, enable HTTPS in the admin console).
- Tagged device without `owner_login`: exits with a message asking for it.
- `whois` fails for a request: `403 owner_required`; the reason is logged, not returned.

### Testing

- LocalAPI client against a fake server over an injected transport.
- Identity: owner accepted, other login refused, whois failure refused, identity headers ignored.
- Loopback MCP listener refuses requests without a valid task token and serves nothing but `/mcp`.
- Node start-up on Linux in a test with a fake LocalAPI: website and MCP listeners up, a local assistant definition starts through the in-process helper.
- Existing Hub tests that depend on pairing, power or capture are removed or moved with their code.

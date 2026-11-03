# Updates and settings export

Release builds embed the same version used by each running binary:

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -ldflags "-X main.version=v1.2.3" -o dist/raspagent-hub ./cmd/hub
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -ldflags "-X main.version=v1.2.3" -o dist/raspagent-agent.exe ./cmd/agent
(cd dist && sha256sum raspagent-hub raspagent-agent.exe > SHA256SUMS)
```

Publish these three assets on a non-draft, non-prerelease GitHub Release. The
supported platforms are Linux arm64 (Hub) and Windows amd64 (Agent). The default
repository is `ShiQu1218/raspberry-agent`. Override it with
`RASPAGENT_RELEASE_REPOSITORY=owner/repository` in the process environment.
An unreadable or unpublished release, missing assets or unreadable checksums
reports no available update. Checks only read releases; they never apply them.

For the Pi installer (Task 16): install the Hub at
`/usr/local/bin/raspagent-hub`, owned by root and not writable by `raspagent`.
Create `/var/lib/raspagent/update` with owner `raspagent` and mode `0700`.
Install both adjacent systemd units and enable `raspagent-update.path`.
Configure the same repository for the Hub and root worker; the worker reads the
optional root-owned `/etc/raspagent/update.env` environment file. The Hub must
not be able to modify that file or `/usr/local/bin`. The worker independently
checks release metadata and SHA-256 before installing a staged binary. Its
request contains no destination path or shell command. A failed request is
removed to prevent a path-unit retry loop; inspect the unit's journal for the
error. A failed staged asset may be removed after inspecting that error.
SHA-256 detects corruption; GitHub and the configured repository remain trusted
release sources. There is no periodic update timer.

The owner explicitly requests Hub updates through `POST /api/v1/update` and
rollback through `POST /api/v1/update/rollback`, both with `{"confirmed":true}`.
The Hub records the operation and publishes a request without root privileges;
the worker applies it and restarts `raspagent-hub.service`. The binary replaced
by either operation is retained as `.previous`. The database is never replaced.

On Windows, run `raspagent-agent.exe update-check` to check. From an elevated
terminal, explicitly run `raspagent-agent.exe update` or
`raspagent-agent.exe rollback`, then restart the `RaspberryAgent` service.
No service startup or health check applies an update. The public update contract
has no target selector; remote Agent update orchestration is not exposed.

`GET /api/v1/settings/export` returns engine metadata, share settings and AI
client names/policies. It excludes authentication records, hashes, tokens,
inline command text and endpoint URLs (which may embed credentials). It is a
settings reference, not a database backup. Re-enter commands, endpoints and
credentials when restoring. Settings import belongs to Task 20.

# Custom Beszel fork for SmartHouse

This branch (`custom/v0.21.2`) is based on upstream Beszel **v0.21.2**
(`c97759f0ca4badc824ab0ff43f1571cc3c8f3a72`) with generic services/UI and
agent additions:

## Hub / UI

- Services are presented generically instead of systemd-only:
  - UI component moved from `systemd-table/` to `services-table/`; types and
    components renamed (`ServicesTable`, `ServiceRecord`, `ServiceDetails`).
  - Card title is **Services**; labels are **Service state**, **Startup state**,
    and **Service file**. Failed-services alert text says "monitored service".
  - The legacy database collection `systemd_services` and stored alert key
    `SystemdFailed` are retained for compatibility with existing records.
  - Canonical API routes `GET /api/beszel/services/info` and
    `GET /api/beszel/services/logs` (legacy `/api/beszel/systemd/*` routes kept
    as aliases). Agent methods are `FetchServiceInfoFromAgent` and
    `FetchServiceLogsFromAgent`.
  - Package Updates already displays the reporting manager; all package
    manager payloads pass through unchanged.
  - The Services card displays the agent-reported generic service manager
    (`smgr` in system info, CBOR key 28) next to service totals, matching the
    package manager display. C agents report `systemd`, `openrc`, `procd`,
    `qnap-daemon-mgr`, or `rc.d`.

## Go agent

- **FreeBSD `pkg` package updates** (from upstream PR #3077): checks
  `pkg version -R -U -v -l '<'` without refreshing repository catalogues.
- **QNAP QTS App Center updates**: runs `qpkg_cli -G all`, counts
  `upgradeStatus = 0`, and enriches packages with installed versions from
  `/etc/config/qpkg.conf` and available versions from QTS's cached App Center
  RSS feed.
- **OpenRC service monitoring**: falls back to OpenRC when systemd is not
  available (`rc-status --all --format ini`), mapping `started`/`stopped`/
  `crashed` services to the existing services panel and alerts.
- **OpenWrt procd service monitoring**: falls back to procd on OpenWrt
  (`ubus call service list`), reporting services with instances, running PIDs,
  and failed instances. Services with no instances (triggers/config-only
  objects such as `firewall`/`system`) are skipped.
- **FreeBSD rc.d service monitoring**: on FreeBSD, enabled services from
  `service -e` are checked with `service <name> onestatus`; rc.d scripts without
  a `status` directive are skipped, active/not-running scripts are mapped to
  active/inactive, and unexpected errors count as failed.
- **QNAP QTS daemon service monitoring**: on QNAP, parses
  `/etc/daemon_mgr.conf` and matches each daemon against running `/proc`
  processes (comm/argv0/path candidates, including wrapper entries like
  `php-fpm-proxy` and `nmd`); disabled (`action = stop`) entries are inactive,
  enabled entries with no process are failed.

OpenRC, procd, FreeBSD rc.d, and QNAP daemon_mgr services have no per-service
cgroup CPU/memory metrics, so CPU/memory show N/A and service logs remain
unavailable.

## Build / test

Requires Go 1.27.3+ and bun/npm for the web UI.

```sh
# agent
go test -tags='testing no_ui' ./agent -count=1
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "-w -s" -o beszel-agent_linux_amd64 ./internal/cmd/agent
CGO_ENABLED=0 GOOS=freebsd GOARCH=amd64 go build -trimpath -ldflags "-w -s" -o beszel-agent_freebsd_amd64 ./internal/cmd/agent

# hub/UI
(cd internal/site && bun install && bun run build)
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "-w -s" -o beszel-hub ./internal/cmd/hub
```

The sibling `SmartHouse/beszel/build-agent.sh` and `build-hub.sh` provide
reproducible builds. Avoid running `beszel-agent update` on hosts using the
agent build, or the patched binary will be replaced with the upstream release.

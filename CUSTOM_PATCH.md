# Custom agent patch for Beszel v0.21.2

This branch (`custom/v0.21.2`) is based on upstream Beszel **v0.21.2**
(`c97759f0ca4badc824ab0ff43f1571cc3c8f3a72`) with agent-only additions:

- **FreeBSD `pkg` package updates** (from upstream PR #3077): checks
  `pkg version -R -U -v -l '<'` without refreshing repository catalogues.
- **QNAP QTS App Center updates**: runs `qpkg_cli -G all`, counts
  `upgradeStatus = 0`, and enriches packages with installed versions from
  `/etc/config/qpkg.conf` and available versions from QTS's cached App Center
  RSS feed.
- **OpenRC service monitoring**: falls back to OpenRC when systemd is not
  available (`rc-status --all --format ini`), mapping `started`/`stopped`/
  `crashed` services to the existing Beszel services panel and alerts.
  CPU/memory show N/A (OpenRC has no per-service cgroup metrics) and logs remain
  unavailable.

## Build / test

Requires Go 1.27.3+.

```sh
go test -tags='testing no_ui' ./agent -count=1
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "-w -s" -o beszel-agent_linux_amd64 ./internal/cmd/agent
CGO_ENABLED=0 GOOS=freebsd GOARCH=amd64 go build -trimpath -ldflags "-w -s" -o beszel-agent_freebsd_amd64 ./internal/cmd/agent
```

No hub or web UI changes are required; the stock v0.21.2 hub accepts the new
agent data. Verified on FreeBSD/OPNsense, QNAP QTS, and Alpine/OpenRC. Avoid
running `beszel-agent update` on hosts using this build, or the patched binary
will be replaced with the upstream release.

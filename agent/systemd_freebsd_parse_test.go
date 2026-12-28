//go:build testing

package agent

import (
	"testing"

	"github.com/henrygd/beszel/internal/entities/systemd"
	"github.com/stretchr/testify/assert"
)

func TestParseFreeBSDServiceList(t *testing.T) {
	out := "/etc/rc.d/devd\n/usr/local/etc/rc.d/beszel_agent\n/etc/rc.d/cron\n/etc/rc.d/cron\n"
	assert.Equal(t, []freeBSDService{
		{Name: "devd", Path: "/etc/rc.d/devd"},
		{Name: "beszel_agent", Path: "/usr/local/etc/rc.d/beszel_agent"},
		{Name: "cron", Path: "/etc/rc.d/cron"},
	}, parseFreeBSDServiceList(out))
	assert.Empty(t, parseFreeBSDServiceList(""))
}

func TestParseFreeBSDStatus(t *testing.T) {
	state, sub, pid, ok := parseFreeBSDStatus("beszel_agent is running as pid 83002.\n", 0)
	assert.True(t, ok)
	assert.Equal(t, systemd.StatusActive, state)
	assert.Equal(t, systemd.SubStateUnknown, sub)
	assert.Equal(t, 83002, pid)

	state, sub, pid, ok = parseFreeBSDStatus("flowd is running as pid 52952 52966.", 0)
	assert.True(t, ok)
	assert.Equal(t, systemd.StatusActive, state)
	assert.Equal(t, 52952, pid)

	state, sub, pid, ok = parseFreeBSDStatus("newsyslog is not running.", 1)
	assert.True(t, ok)
	assert.Equal(t, systemd.StatusInactive, state)
	assert.Equal(t, systemd.SubStateDead, sub)
	assert.Zero(t, pid)

	_, _, _, ok = parseFreeBSDStatus("/etc/rc.d/motd: unknown directive 'status'. Usage: ...", 1)
	assert.False(t, ok)

	state, sub, pid, ok = parseFreeBSDStatus("eval: cannot open pidfile", 2)
	assert.True(t, ok)
	assert.Equal(t, systemd.StatusFailed, state)
	assert.Equal(t, systemd.SubStateFailed, sub)
	assert.Zero(t, pid)

	// custom status commands may succeed with no "running as pid" line
	state, sub, pid, ok = parseFreeBSDStatus("", 0)
	assert.True(t, ok)
	assert.Equal(t, systemd.StatusActive, state)
	assert.Equal(t, systemd.SubStateUnknown, sub)
	assert.Zero(t, pid)
}

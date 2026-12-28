//go:build linux && testing

package agent

import (
	"testing"

	"github.com/henrygd/beszel/internal/entities/systemd"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseProcdServices(t *testing.T) {
	data := []byte(`{
		"beszel-agent": {"instances": {"instance1": {"running": true, "pid": 7776}}},
		"firewall": {},
		"urandom_seed": {"instances": {"urandom_seed": {"running": false, "exit_code": 0}}},
		"broken": {"instances": {"instance1": {"running": false, "exit_code": 1}}},
		"two": {"instances": {"a": {"running": true, "pid": 10}, "b": {"running": true, "pid": 11}}},
		"mixed": {"instances": {"a": {"running": true, "pid": 20}, "b": {"running": false, "exit_code": 2}}}
	}`)
	states, err := parseProcdServices(data)
	require.NoError(t, err)
	require.Len(t, states, 5)
	assert.NotContains(t, states, "firewall")
	assert.Equal(t, procdServiceInfo{Instances: 1, Running: 1, PID: 7776}, states["beszel-agent"])
	assert.Equal(t, procdServiceInfo{Instances: 1}, states["urandom_seed"])
	assert.Equal(t, procdServiceInfo{Instances: 1, Failed: true}, states["broken"])
	assert.Equal(t, procdServiceInfo{Instances: 2, Running: 2, PID: 10}, states["two"])
	assert.Equal(t, procdServiceInfo{Instances: 2, Running: 1, Failed: true, PID: 20}, states["mixed"])

	_, err = parseProcdServices([]byte("not json"))
	assert.Error(t, err)
}

func TestProcdServiceState(t *testing.T) {
	state, sub, pid := procdServiceState(procdServiceInfo{Running: 1, PID: 42})
	assert.Equal(t, systemd.StatusActive, state)
	assert.Equal(t, systemd.SubStateUnknown, sub)
	assert.Equal(t, 42, pid)

	state, sub, pid = procdServiceState(procdServiceInfo{Instances: 1})
	assert.Equal(t, systemd.StatusInactive, state)
	assert.Equal(t, systemd.SubStateDead, sub)
	assert.Zero(t, pid)

	state, sub, pid = procdServiceState(procdServiceInfo{Failed: true})
	assert.Equal(t, systemd.StatusFailed, state)
	assert.Equal(t, systemd.SubStateFailed, sub)
	assert.Zero(t, pid)
}

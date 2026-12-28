//go:build linux && testing

package agent

import (
	"testing"

	"github.com/henrygd/beszel/internal/entities/systemd"
	"github.com/stretchr/testify/assert"
)

func TestParseOpenRCStatus(t *testing.T) {
	out := `[boot]
modules =  started 
hwclock =  started 

[default]
beszel-agent =  started 
tailscale =  started 4 day(s) 03:41:12 (0)
crashed-svc =  crashed 

[shutdown]
savecache =  stopped 
`
	assert.Equal(t, map[string]string{
		"modules":      "started",
		"hwclock":      "started",
		"beszel-agent": "started",
		"tailscale":    "started",
		"crashed-svc":  "crashed",
		"savecache":    "stopped",
	}, parseOpenRCStatus(out))
	// a service listed as started and stopped keeps the started state
	assert.Equal(t, "started", parseOpenRCStatus("svc = started \nother\nsvc = stopped\n")["svc"])
}

func TestParseOpenRCState(t *testing.T) {
	tests := []struct {
		status string
		state  systemd.ServiceState
		sub    systemd.ServiceSubState
	}{
		{"started", systemd.StatusActive, systemd.SubStateUnknown},
		{"stopped", systemd.StatusInactive, systemd.SubStateDead},
		{"crashed", systemd.StatusFailed, systemd.SubStateFailed},
		{"starting", systemd.StatusActivating, systemd.SubStateUnknown},
		{"stopping", systemd.StatusDeactivating, systemd.SubStateUnknown},
		{"unexpected", systemd.StatusInactive, systemd.SubStateDead},
	}
	for _, tt := range tests {
		state, sub := parseOpenRCState(tt.status)
		assert.Equal(t, tt.state, state, tt.status)
		assert.Equal(t, tt.sub, sub, tt.status)
	}
}

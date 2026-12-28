//go:build linux && testing

package agent

import (
	"testing"

	"github.com/henrygd/beszel/internal/entities/systemd"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseQnapDaemonConfig(t *testing.T) {
	daemons := parseQnapDaemonConfig(`DAEMON0 = hal_daemon, start, /sbin/hal_daemon -f
DAEMON20 = smbd, start, QNAP_QPKG=samba /usr/local/samba/sbin/smbd -l /var/log -D -s /etc/config/smb.conf
DAEMON22 = php-fpm-proxy, start, /etc/init.d/thttpd.sh start_php_fpm &>/dev/null
DAEMON31 = pn_daemon, stop, QNAP_QPKG=myQNAPcloud /usr/local/bin/pn_daemon -d 7 > /dev/null 2>&1
ignore me
`)
	require.Len(t, daemons, 4)
	assert.Equal(t, qnapDaemon{Name: "hal_daemon", Action: "start", Command: "/sbin/hal_daemon -f"}, daemons[0])
	assert.Equal(t, "smbd", daemons[1].Name)
	assert.Equal(t, "start", daemons[1].Action)
	assert.Equal(t, "QNAP_QPKG=samba /usr/local/samba/sbin/smbd -l /var/log -D -s /etc/config/smb.conf", daemons[1].Command)
	assert.Equal(t, "stop", daemons[3].Action)
}

func TestQnapCommandExecutable(t *testing.T) {
	tests := map[string]string{
		"/sbin/hal_daemon -f":                                                 "/sbin/hal_daemon",
		"QNAP_QPKG=samba /usr/local/samba/sbin/smbd -D &":                     "/usr/local/samba/sbin/smbd",
		"QNAP_QPKG=NotificationCenter LD_LIBRARY_PATH=/mnt/lib /usr/sbin/ncd": "/usr/sbin/ncd",
		"/etc/init.d/thttpd.sh start_php_fpm &>/dev/null":                     "/etc/init.d/thttpd.sh",
	}
	for command, expected := range tests {
		assert.Equal(t, expected, qnapCommandExecutable(command), command)
	}
}

func TestMatchQnapDaemons(t *testing.T) {
	daemons := []qnapDaemon{
		{Name: "smbd", Action: "start", Command: "QNAP_QPKG=samba /usr/local/samba/sbin/smbd -D"},
		{Name: "php-fpm-proxy", Action: "start", Command: "/etc/init.d/thttpd.sh start_php_fpm &>/dev/null"},
		{Name: "nmd", Action: "start", Command: "/usr/sbin/nmd.sh"},
		{Name: "qwatchdogd", Action: "start", Command: "/sbin/qwatchdogd -t 5 &"},
		{Name: "nfsd", Action: "start", Command: "/usr/sbin/rpc.nfsd -u 64"},
		{Name: "pn_daemon", Action: "stop", Command: "/usr/local/bin/pn_daemon -d 7"},
		{Name: "porter", Action: "stop", Command: "/usr/local/bin/porter -d 7"},
	}
	procs := []qnapProcess{
		{PID: 12478, Comm: "smbd", Args: []string{"/usr/local/samba/sbin/smbd", "-D"}},
		{PID: 17357, Comm: "nmbd", Args: []string{"/usr/local/samba/sbin/nmbd", "-D"}},
		{PID: 20527, Comm: "php-fpm", Args: []string{"php-fpm: master process (/etc/php-fpm-sys-proxy.conf)"}},
		{PID: 10419, Comm: "python", Args: []string{"python", "/usr/local/network/nmd/nmd.pyc"}},
		{PID: 5548, Comm: "qWatchdogd", Args: []string{"qWatchdogd: keeping alive every 5 seconds..."}},
		{PID: 26134, Comm: "nfsd", Args: nil},
		{PID: 1, Comm: "bash", Args: []string{"grep", "smbd"}},
	}
	matched := matchQnapDaemons(daemons, procs)
	assert.Equal(t, map[string]int{
		"smbd":          12478,
		"php-fpm-proxy": 20527,
		"nmd":           10419,
		"qwatchdogd":    5548,
		"nfsd":          26134,
	}, matched)
}

func TestQnapDaemonState(t *testing.T) {
	state, sub := qnapDaemonState(qnapDaemon{Action: "start"}, 1234)
	assert.Equal(t, systemd.StatusActive, state)
	assert.Equal(t, systemd.SubStateUnknown, sub)

	state, sub = qnapDaemonState(qnapDaemon{Action: "start"}, 0)
	assert.Equal(t, systemd.StatusFailed, state)
	assert.Equal(t, systemd.SubStateFailed, sub)

	state, sub = qnapDaemonState(qnapDaemon{Action: "stop"}, 0)
	assert.Equal(t, systemd.StatusInactive, state)
	assert.Equal(t, systemd.SubStateDead, sub)
}

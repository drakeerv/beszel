//go:build linux

package agent

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path"
	"strconv"
	"strings"

	"github.com/henrygd/beszel/internal/entities/systemd"
)

const qnapDaemonConfigPath = "/etc/daemon_mgr.conf"

type qnapDaemon struct {
	Name    string
	Action  string
	Command string
}

type qnapProcess struct {
	PID  int
	Comm string
	Args []string
}

// newQnapServiceManager returns a service manager backed by QTS daemon_mgr
// when running on a QNAP NAS.
func newQnapServiceManager() *systemdManager {
	if _, err := os.Stat(qnapDaemonConfigPath); err != nil {
		return nil
	}
	if _, err := os.Stat("/sbin/daemon_mgr"); err != nil {
		return nil
	}
	manager := &systemdManager{
		serviceStatsMap: make(map[string]*systemd.Service),
		servicePIDs:     make(map[string]int),
		serviceEnabled:  make(map[string]bool),
		qnap:            true,
	}
	manager.startWorker(nil)
	return manager
}

func (sm *systemdManager) getQnapServiceStats(refresh bool) []*systemd.Service {
	if !refresh {
		sm.Lock()
		defer sm.Unlock()
		services := make([]*systemd.Service, 0, len(sm.serviceStatsMap))
		for _, service := range sm.serviceStatsMap {
			services = append(services, service)
		}
		sm.hasFreshStats = false
		return services
	}

	data, err := os.ReadFile(qnapDaemonConfigPath)
	if err != nil {
		slog.Error("Error reading QNAP daemon config", "err", err)
		return nil
	}
	daemons := parseQnapDaemonConfig(string(data))
	if len(daemons) == 0 {
		slog.Error("No QNAP daemons found in config")
		return nil
	}
	matched := matchQnapDaemons(daemons, readQnapProcesses())

	sm.Lock()
	defer sm.Unlock()
	if sm.servicePIDs == nil {
		sm.servicePIDs = make(map[string]int)
	}
	if sm.serviceEnabled == nil {
		sm.serviceEnabled = make(map[string]bool)
	}
	current := make(map[string]struct{}, len(daemons))
	for _, daemon := range daemons {
		current[daemon.Name] = struct{}{}
		service, ok := sm.serviceStatsMap[daemon.Name]
		if !ok {
			service = &systemd.Service{Name: daemon.Name}
			sm.serviceStatsMap[daemon.Name] = service
		}
		pid := matched[daemon.Name]
		service.State, service.Sub = qnapDaemonState(daemon, pid)
		// QNAP daemon_mgr has no per-service cgroup metrics; leave CPU and
		// memory at zero so the UI reports them as unavailable.
		service.Cpu = 0
		service.Mem = 0
		sm.serviceEnabled[daemon.Name] = daemon.Action == "start"
		if pid > 0 {
			sm.servicePIDs[daemon.Name] = pid
		} else {
			delete(sm.servicePIDs, daemon.Name)
		}
	}
	for name := range sm.serviceStatsMap {
		if _, ok := current[name]; !ok {
			delete(sm.serviceStatsMap, name)
			delete(sm.servicePIDs, name)
			delete(sm.serviceEnabled, name)
		}
	}
	sm.hasFreshStats = true
	services := make([]*systemd.Service, 0, len(sm.serviceStatsMap))
	for _, service := range sm.serviceStatsMap {
		services = append(services, service)
	}
	return services
}

// parseQnapDaemonConfig parses QTS /etc/daemon_mgr.conf lines like:
//
//	DAEMON20 = smbd, start, QNAP_QPKG=samba /usr/local/samba/sbin/smbd ...
func parseQnapDaemonConfig(data string) []qnapDaemon {
	var daemons []qnapDaemon
	scanner := bufio.NewScanner(strings.NewReader(data))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "DAEMON") {
			continue
		}
		_, rest, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		parts := strings.SplitN(rest, ",", 3)
		if len(parts) != 3 {
			continue
		}
		daemon := qnapDaemon{
			Name:    strings.TrimSpace(parts[0]),
			Action:  strings.ToLower(strings.TrimSpace(parts[1])),
			Command: strings.TrimSpace(parts[2]),
		}
		if daemon.Name == "" || daemon.Command == "" {
			continue
		}
		daemons = append(daemons, daemon)
	}
	return daemons
}

func qnapCommandExecutable(command string) string {
	for _, field := range strings.Fields(command) {
		if field == "" || field == "&" || isQnapEnvAssignment(field) {
			continue
		}
		return strings.Trim(field, "\"'")
	}
	return ""
}

func isQnapEnvAssignment(field string) bool {
	i := strings.IndexByte(field, '=')
	if i <= 0 || strings.ContainsAny(field[:i], "/.-") {
		return false
	}
	for j, r := range field[:i] {
		if r == '_' || (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || (j > 0 && r >= '0' && r <= '9') {
			continue
		}
		return false
	}
	return true
}

func qnapDaemonCandidates(daemon qnapDaemon) map[string]struct{} {
	candidates := make(map[string]struct{})
	add := func(value string, minLen int) {
		value = strings.ToLower(strings.TrimSpace(value))
		if len(value) >= minLen {
			candidates[value] = struct{}{}
		}
	}
	add(daemon.Name, 3)
	if exe := qnapCommandExecutable(daemon.Command); exe != "" {
		add(path.Base(exe), 3)
	}
	// Wrapper entries such as php-fpm-proxy launch php-fpm.
	if i := strings.LastIndexByte(daemon.Name, '-'); i >= 4 {
		add(daemon.Name[:i], 4)
	}
	return candidates
}

func matchQnapDaemons(daemons []qnapDaemon, procs []qnapProcess) map[string]int {
	matched := make(map[string]int, len(daemons))
	for _, daemon := range daemons {
		candidates := qnapDaemonCandidates(daemon)
		best := 0
		for _, proc := range procs {
			if !qnapProcessMatches(proc, candidates) {
				continue
			}
			if best == 0 || proc.PID < best {
				best = proc.PID
			}
		}
		if best > 0 {
			matched[daemon.Name] = best
		}
	}
	return matched
}

func qnapProcessMatches(proc qnapProcess, candidates map[string]struct{}) bool {
	if _, ok := candidates[strings.ToLower(strings.TrimSpace(proc.Comm))]; ok {
		return true
	}
	if len(proc.Args) == 0 {
		return false
	}
	arg0 := strings.TrimSpace(strings.Trim(proc.Args[0], "[]"))
	if arg0 != "" && !strings.HasPrefix(arg0, "-") {
		lower := strings.ToLower(arg0)
		if _, ok := candidates[lower]; ok {
			return true
		}
		if _, ok := candidates[path.Base(lower)]; ok {
			return true
		}
	}
	// Only consider path-like arguments after argv[0] so a process whose
	// argument happens to contain a daemon name (grep foo, etc.) doesn't match.
	for _, arg := range proc.Args[1:] {
		arg = strings.TrimSpace(strings.Trim(arg, "[]"))
		if arg == "" || strings.HasPrefix(arg, "-") || !strings.Contains(arg, "/") {
			continue
		}
		lower := strings.ToLower(arg)
		if _, ok := candidates[lower]; ok {
			return true
		}
		if _, ok := candidates[path.Base(lower)]; ok {
			return true
		}
		for _, component := range strings.Split(lower, "/") {
			if component == "" {
				continue
			}
			if _, ok := candidates[component]; ok {
				return true
			}
		}
	}
	return false
}

func readQnapProcesses() []qnapProcess {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	procs := make([]qnapProcess, 0, len(entries))
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil || pid <= 0 {
			continue
		}
		procDir := "/proc/" + entry.Name()
		commData, err := os.ReadFile(procDir + "/comm")
		if err != nil {
			continue
		}
		proc := qnapProcess{PID: pid, Comm: strings.TrimSpace(string(commData))}
		if cmdData, err := os.ReadFile(procDir + "/cmdline"); err == nil {
			for _, part := range bytes.Split(cmdData, []byte{0}) {
				if len(part) > 0 {
					proc.Args = append(proc.Args, string(part))
				}
			}
		}
		procs = append(procs, proc)
	}
	return procs
}

func qnapDaemonState(daemon qnapDaemon, pid int) (systemd.ServiceState, systemd.ServiceSubState) {
	if pid > 0 {
		return systemd.StatusActive, systemd.SubStateUnknown
	}
	if daemon.Action == "start" {
		return systemd.StatusFailed, systemd.SubStateFailed
	}
	return systemd.StatusInactive, systemd.SubStateDead
}

func (sm *systemdManager) getQnapDetails(serviceName string) (systemd.ServiceDetails, error) {
	if serviceName == "" || path.Base(serviceName) != serviceName {
		return nil, errors.New("invalid QNAP service name")
	}
	sm.Lock()
	service, ok := sm.serviceStatsMap[serviceName]
	pid := sm.servicePIDs[serviceName]
	enabled := sm.serviceEnabled[serviceName]
	var state systemd.ServiceState
	if ok {
		state = service.State
	}
	sm.Unlock()
	if !ok {
		return nil, fmt.Errorf("service %q is not monitored", serviceName)
	}
	activeState := "inactive"
	switch state {
	case systemd.StatusActive:
		activeState = "active"
	case systemd.StatusFailed:
		activeState = "failed"
	case systemd.StatusActivating:
		activeState = "activating"
	case systemd.StatusDeactivating:
		activeState = "deactivating"
	}
	subState := "dead"
	if state == systemd.StatusActive {
		subState = "running"
	}
	if state == systemd.StatusFailed {
		subState = "failed"
	}
	unitFileState := "disabled"
	if enabled {
		unitFileState = "enabled"
	}
	details := systemd.ServiceDetails{
		"Id":            serviceName,
		"LoadState":     "loaded",
		"ActiveState":   activeState,
		"SubState":      subState,
		"FragmentPath":  qnapDaemonConfigPath,
		"UnitFileState": unitFileState,
	}
	if state == systemd.StatusFailed {
		details["Result"] = "failed"
	}
	if pid > 0 {
		details["MainPID"] = pid
	}
	return details, nil
}

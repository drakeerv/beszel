//go:build linux

package agent

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/henrygd/beszel/internal/entities/systemd"
)

// newOpenRCServiceManager returns a service manager backed by OpenRC when
// systemd is not available on the host.
func newOpenRCServiceManager() *systemdManager {
	if !commandExists("rc-status") {
		return nil
	}
	if _, err := os.Stat("/run/openrc"); err != nil {
		return nil
	}
	manager := &systemdManager{
		serviceStatsMap: make(map[string]*systemd.Service),
		openrc:          true,
	}
	manager.startWorker(nil)
	return manager
}

func (sm *systemdManager) getOpenRCServiceStats(refresh bool) []*systemd.Service {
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

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "rc-status", "--all", "--format", "ini").Output()
	if err != nil {
		slog.Error("Error listing OpenRC services", "err", err)
		return nil
	}
	states := parseOpenRCStatus(string(out))
	current := make(map[string]struct{}, len(states))

	sm.Lock()
	defer sm.Unlock()
	for name, status := range states {
		current[name] = struct{}{}
		service, ok := sm.serviceStatsMap[name]
		if !ok {
			service = &systemd.Service{Name: name}
			sm.serviceStatsMap[name] = service
		}
		service.State, service.Sub = parseOpenRCState(status)
		// OpenRC does not expose per-service cgroup metrics; leave CPU and
		// memory at zero so the UI reports them as unavailable.
		service.Cpu = 0
		service.Mem = 0
	}
	for name := range sm.serviceStatsMap {
		if _, ok := current[name]; !ok {
			delete(sm.serviceStatsMap, name)
		}
	}
	sm.hasFreshStats = true
	services := make([]*systemd.Service, 0, len(sm.serviceStatsMap))
	for _, service := range sm.serviceStatsMap {
		services = append(services, service)
	}
	return services
}

func parseOpenRCStatus(out string) map[string]string {
	states := make(map[string]string)
	scanner := bufio.NewScanner(strings.NewReader(out))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "[") {
			continue
		}
		name, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		name = strings.TrimSpace(name)
		fields := strings.Fields(value)
		if name == "" || len(fields) == 0 {
			continue
		}
		status := fields[0]
		// A service can appear in more than one runlevel; keep an active or
		// failed state over a stopped one if that happens.
		if existing, exists := states[name]; exists && existing != "stopped" && status == "stopped" {
			continue
		}
		states[name] = status
	}
	return states
}

func parseOpenRCState(status string) (systemd.ServiceState, systemd.ServiceSubState) {
	switch status {
	case "started":
		return systemd.StatusActive, systemd.SubStateUnknown
	case "crashed":
		return systemd.StatusFailed, systemd.SubStateFailed
	case "starting":
		return systemd.StatusActivating, systemd.SubStateUnknown
	case "stopping":
		return systemd.StatusDeactivating, systemd.SubStateUnknown
	default:
		return systemd.StatusInactive, systemd.SubStateDead
	}
}

func (sm *systemdManager) getOpenRCDetails(serviceName string) (systemd.ServiceDetails, error) {
	if serviceName == "" || filepath.Base(serviceName) != serviceName {
		return nil, errors.New("invalid OpenRC service name")
	}
	sm.Lock()
	service, ok := sm.serviceStatsMap[serviceName]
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
	details := systemd.ServiceDetails{
		"Id":            serviceName,
		"Description":   openRCDescription(serviceName),
		"LoadState":     "loaded",
		"ActiveState":   activeState,
		"SubState":      subState,
		"FragmentPath":  "/etc/init.d/" + serviceName,
		"UnitFileState": openRCEnabledState(serviceName),
	}
	if state == systemd.StatusFailed {
		details["Result"] = "failed"
	}
	if pid := openRCMainPID(serviceName); pid > 0 {
		details["MainPID"] = pid
	}
	return details, nil
}

func openRCDescription(serviceName string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "rc-service", serviceName, "describe").Output()
	if err != nil {
		return ""
	}
	scanner := bufio.NewScanner(strings.NewReader(string(out)))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		line = strings.TrimSpace(strings.TrimPrefix(line, "*"))
		if line != "" && !strings.Contains(line, ": no description") {
			return line
		}
	}
	return ""
}

func openRCEnabledState(serviceName string) string {
	matches, _ := filepath.Glob("/etc/runlevels/*/" + serviceName)
	if len(matches) > 0 {
		return "enabled"
	}
	return "disabled"
}

func openRCMainPID(serviceName string) int {
	for _, path := range []string{
		"/run/" + serviceName + ".pid",
		"/run/supervise-" + serviceName + ".pid",
	} {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
		if err == nil && pid > 0 {
			return pid
		}
	}
	return 0
}

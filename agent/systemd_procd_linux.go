//go:build linux

package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/henrygd/beszel/internal/entities/systemd"
)

type procdServiceInfo struct {
	Instances int
	Running   int
	Failed    bool
	PID       int
}

func procdUbusPath() string {
	if path, err := exec.LookPath("ubus"); err == nil {
		return path
	}
	for _, path := range []string{"/bin/ubus", "/sbin/ubus"} {
		if _, err := os.Stat(path); err == nil {
			return path
		}
	}
	return ""
}

// newProcdServiceManager returns a service manager backed by OpenWrt procd
// when neither systemd nor OpenRC is available.
func newProcdServiceManager() *systemdManager {
	if procdUbusPath() == "" {
		return nil
	}
	if _, err := os.Stat("/sbin/procd"); err != nil {
		return nil
	}
	if _, err := os.Stat("/etc/openwrt_release"); err != nil {
		return nil
	}
	manager := &systemdManager{
		serviceStatsMap: make(map[string]*systemd.Service),
		servicePIDs:     make(map[string]int),
		procd:           true,
	}
	manager.startWorker(nil)
	return manager
}

func (sm *systemdManager) getProcdServiceStats(refresh bool) []*systemd.Service {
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
	out, err := exec.CommandContext(ctx, procdUbusPath(), "call", "service", "list").Output()
	if err != nil {
		slog.Error("Error listing procd services", "err", err)
		return nil
	}
	states, err := parseProcdServices(out)
	if err != nil {
		slog.Error("Error parsing procd services", "err", err)
		return nil
	}
	current := make(map[string]struct{}, len(states))

	sm.Lock()
	defer sm.Unlock()
	if sm.servicePIDs == nil {
		sm.servicePIDs = make(map[string]int)
	}
	for name, info := range states {
		current[name] = struct{}{}
		service, ok := sm.serviceStatsMap[name]
		if !ok {
			service = &systemd.Service{Name: name}
			sm.serviceStatsMap[name] = service
		}
		state, sub, pid := procdServiceState(info)
		service.State = state
		service.Sub = sub
		// procd has no per-service cgroup metrics; leave CPU and memory at
		// zero so the UI reports them as unavailable.
		service.Cpu = 0
		service.Mem = 0
		if pid > 0 {
			sm.servicePIDs[name] = pid
		} else {
			delete(sm.servicePIDs, name)
		}
	}
	for name := range sm.serviceStatsMap {
		if _, ok := current[name]; !ok {
			delete(sm.serviceStatsMap, name)
			delete(sm.servicePIDs, name)
		}
	}
	sm.hasFreshStats = true
	services := make([]*systemd.Service, 0, len(sm.serviceStatsMap))
	for _, service := range sm.serviceStatsMap {
		services = append(services, service)
	}
	return services
}

// parseProcdServices summarizes `ubus call service list` output. Services
// without instances (firewall rules, triggers, config-only objects) are not
// process services and are skipped.
func parseProcdServices(data []byte) (map[string]procdServiceInfo, error) {
	var services map[string]struct {
		Instances map[string]struct {
			Running  bool `json:"running"`
			PID      int  `json:"pid"`
			ExitCode *int `json:"exit_code"`
		} `json:"instances"`
	}
	if err := json.Unmarshal(data, &services); err != nil {
		return nil, err
	}
	result := make(map[string]procdServiceInfo, len(services))
	for name, service := range services {
		if len(service.Instances) == 0 {
			continue
		}
		info := procdServiceInfo{Instances: len(service.Instances)}
		for _, instance := range service.Instances {
			if instance.Running {
				info.Running++
				if instance.PID > 0 && (info.PID == 0 || instance.PID < info.PID) {
					info.PID = instance.PID
				}
			} else if instance.ExitCode != nil && *instance.ExitCode != 0 {
				info.Failed = true
			}
		}
		result[name] = info
	}
	return result, nil
}

func procdServiceState(info procdServiceInfo) (systemd.ServiceState, systemd.ServiceSubState, int) {
	switch {
	case info.Running > 0:
		return systemd.StatusActive, systemd.SubStateUnknown, info.PID
	case info.Failed:
		return systemd.StatusFailed, systemd.SubStateFailed, 0
	default:
		return systemd.StatusInactive, systemd.SubStateDead, 0
	}
}

func (sm *systemdManager) getProcdDetails(serviceName string) (systemd.ServiceDetails, error) {
	if serviceName == "" || filepath.Base(serviceName) != serviceName {
		return nil, errors.New("invalid procd service name")
	}
	sm.Lock()
	service, ok := sm.serviceStatsMap[serviceName]
	var state systemd.ServiceState
	pid := sm.servicePIDs[serviceName]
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
	if matches, _ := filepath.Glob("/etc/rc.d/S??" + serviceName); len(matches) > 0 {
		unitFileState = "enabled"
	}
	details := systemd.ServiceDetails{
		"Id":            serviceName,
		"LoadState":     "loaded",
		"ActiveState":   activeState,
		"SubState":      subState,
		"FragmentPath":  "/etc/init.d/" + serviceName,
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

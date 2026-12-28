//go:build freebsd

package agent

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os/exec"
	"sync"
	"time"

	"github.com/henrygd/beszel/internal/entities/systemd"
)

// systemdManager manages FreeBSD rc.d service statistics.
type systemdManager struct {
	sync.Mutex
	serviceStatsMap map[string]*systemd.Service
	servicePaths    map[string]string
	servicePIDs     map[string]int
	isRunning       bool
	hasFreshStats   bool
	logsEnabled     bool
}

// newSystemdManager creates a FreeBSD rc.d service manager.
func newSystemdManager() (*systemdManager, error) {
	if !commandExists("service") {
		return &systemdManager{}, nil
	}
	manager := &systemdManager{
		serviceStatsMap: make(map[string]*systemd.Service),
		servicePaths:    make(map[string]string),
		servicePIDs:     make(map[string]int),
	}
	manager.startWorker()
	return manager, nil
}

func (sm *systemdManager) startWorker() {
	if sm.isRunning {
		return
	}
	sm.isRunning = true
	_ = sm.getServiceStats(nil, true)
	go func() {
		for {
			time.Sleep(10 * time.Minute)
			_ = sm.getServiceStats(nil, true)
		}
	}()
}

func (sm *systemdManager) getServiceStats(_ any, refresh bool) []*systemd.Service {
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

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "service", "-e").Output()
	if err != nil {
		slog.Error("Error listing FreeBSD services", "err", err)
		return nil
	}
	entries := parseFreeBSDServiceList(string(out))

	type collectedService struct {
		state systemd.ServiceState
		sub   systemd.ServiceSubState
		pid   int
		path  string
	}
	collected := make(map[string]collectedService)
	for _, entry := range entries {
		cmd := exec.CommandContext(ctx, "service", entry.Name, "onestatus")
		output, err := cmd.CombinedOutput()
		exitCode := 0
		if err != nil {
			var exitErr *exec.ExitError
			if errors.As(err, &exitErr) {
				exitCode = exitErr.ExitCode()
			} else {
				if ctx.Err() != nil {
					slog.Error("Timed out listing FreeBSD services", "err", ctx.Err())
					return nil
				}
				slog.Debug("Error checking FreeBSD service", "service", entry.Name, "err", err)
				continue
			}
		}
		state, sub, pid, ok := parseFreeBSDStatus(string(output), exitCode)
		if !ok {
			continue
		}
		collected[entry.Name] = collectedService{state: state, sub: sub, pid: pid, path: entry.Path}
	}

	sm.Lock()
	defer sm.Unlock()
	if sm.servicePaths == nil {
		sm.servicePaths = make(map[string]string)
	}
	if sm.servicePIDs == nil {
		sm.servicePIDs = make(map[string]int)
	}
	for name, info := range collected {
		service, ok := sm.serviceStatsMap[name]
		if !ok {
			service = &systemd.Service{Name: name}
			sm.serviceStatsMap[name] = service
		}
		service.State = info.state
		service.Sub = info.sub
		// rc.d has no per-service cgroup metrics; leave CPU and memory at
		// zero so the UI reports them as unavailable.
		service.Cpu = 0
		service.Mem = 0
		sm.servicePaths[name] = info.path
		if info.pid > 0 {
			sm.servicePIDs[name] = info.pid
		} else {
			delete(sm.servicePIDs, name)
		}
	}
	for name := range sm.serviceStatsMap {
		if _, ok := collected[name]; !ok {
			delete(sm.serviceStatsMap, name)
			delete(sm.servicePaths, name)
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

func (sm *systemdManager) getServiceStatsCount() int {
	sm.Lock()
	defer sm.Unlock()
	return len(sm.serviceStatsMap)
}

func (sm *systemdManager) getFailedServiceCount() uint16 {
	sm.Lock()
	defer sm.Unlock()
	count := uint16(0)
	for _, service := range sm.serviceStatsMap {
		if service.State == systemd.StatusFailed {
			count++
		}
	}
	return count
}

func (sm *systemdManager) getServiceDetails(serviceName string) (systemd.ServiceDetails, error) {
	sm.Lock()
	service, ok := sm.serviceStatsMap[serviceName]
	path := sm.servicePaths[serviceName]
	pid := sm.servicePIDs[serviceName]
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
		"LoadState":     "loaded",
		"ActiveState":   activeState,
		"SubState":      subState,
		"FragmentPath":  path,
		"UnitFileState": "enabled",
	}
	if state == systemd.StatusFailed {
		details["Result"] = "failed"
	}
	if pid > 0 {
		details["MainPID"] = pid
	}
	return details, nil
}

func (sm *systemdManager) getServiceLogs(string) (string, error) {
	return "", errors.New("service logs are unavailable for FreeBSD rc.d")
}

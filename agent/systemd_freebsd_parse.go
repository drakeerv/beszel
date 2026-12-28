package agent

import (
	"strconv"
	"strings"

	"github.com/henrygd/beszel/internal/entities/systemd"
)

type freeBSDService struct {
	Name string
	Path string
}

// parseFreeBSDServiceList parses `service -e` output (one rc.d script path
// per line), keeping the first path for each script name.
func parseFreeBSDServiceList(out string) []freeBSDService {
	seen := make(map[string]struct{})
	var services []freeBSDService
	for _, line := range strings.Split(out, "\n") {
		path := strings.TrimSpace(line)
		if path == "" || !strings.HasPrefix(path, "/") {
			continue
		}
		name := path[strings.LastIndexByte(path, '/')+1:]
		if name == "" {
			continue
		}
		if _, ok := seen[name]; ok {
			continue
		}
		seen[name] = struct{}{}
		services = append(services, freeBSDService{Name: name, Path: path})
	}
	return services
}

// parseFreeBSDStatus classifies `service <name> onestatus` output. Scripts
// without a status directive are skipped rather than reported as failed.
func parseFreeBSDStatus(out string, exitCode int) (state systemd.ServiceState, sub systemd.ServiceSubState, pid int, supported bool) {
	msg := strings.TrimSpace(out)
	if strings.Contains(msg, "unknown directive 'status'") {
		return 0, 0, 0, false
	}
	if exitCode == 0 {
		return systemd.StatusActive, systemd.SubStateUnknown, parseFreeBSDPID(msg), true
	}
	if strings.Contains(msg, "is not running") {
		return systemd.StatusInactive, systemd.SubStateDead, 0, true
	}
	return systemd.StatusFailed, systemd.SubStateFailed, 0, true
}

func parseFreeBSDPID(out string) int {
	const marker = "is running as pid "
	idx := strings.Index(out, marker)
	if idx < 0 {
		return 0
	}
	rest := out[idx+len(marker):]
	i := 0
	for i < len(rest) && rest[i] >= '0' && rest[i] <= '9' {
		i++
	}
	if i == 0 {
		return 0
	}
	pid, err := strconv.Atoi(rest[:i])
	if err != nil {
		return 0
	}
	return pid
}

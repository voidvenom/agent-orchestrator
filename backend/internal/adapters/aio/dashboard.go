package aio

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/process"
)

const dashboardAddress = "127.0.0.1:8765"

var dashboardClient = &http.Client{
	Timeout:       750 * time.Millisecond,
	Transport:     &http.Transport{DisableKeepAlives: true}, // Do not use environment proxies for loopback.
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// Sentinel errors returned when inspecting or managing the local AIO dashboard process.
var (
	ErrDashboardStopped  = errors.New("start the AIO dashboard before managing AGY accounts")
	ErrDashboardExternal = errors.New("stop this dashboard from the terminal that started it")
	ErrDashboardPort     = errors.New("port 8765 is already in use")
	ErrDashboardStart    = errors.New("the AIO dashboard did not start")
	ErrDashboardStop     = errors.New("the AIO dashboard did not stop")
)

type dashboardChild struct {
	process *os.Process
	done    chan struct{}
}

func dashboardRunning(ctx context.Context) bool {
	if !Supported() {
		return false
	}
	return checkDashboard(ctx, dashboardAddress)
}

func checkDashboard(ctx context.Context, address string) bool {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+address+"/api/health", http.NoBody)
	if err != nil {
		return false
	}
	resp, err := dashboardClient.Do(req)
	if err != nil {
		return false
	}
	defer func() { _ = resp.Body.Close() }()
	var health struct {
		OK      bool   `json:"ok"`
		Version string `json:"version"`
		Time    int64  `json:"ts"`
	}
	return resp.StatusCode == http.StatusOK && json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&health) == nil && health.OK && health.Version != "" && health.Time > 0
}

// DashboardStatus separates HTTP readiness from ownership of the child. An
// externally started dashboard can serve accounts but is never a signal target.
func (a *Adapter) DashboardStatus(ctx context.Context) (running, owned bool) {
	running = dashboardRunning(ctx)
	a.mu.Lock()
	defer a.mu.Unlock()
	return running, a.dashboard != nil
}

// SetDashboard starts the local AIO dashboard or stops an Orchestrator-owned dashboard child.
func (a *Adapter) SetDashboard(ctx context.Context, running bool) error {
	if !Supported() || a.closed.Load() {
		return ErrUnavailable
	}
	if !a.lifecycle.TryLock() {
		return ErrBusy
	}
	defer a.lifecycle.Unlock()
	if a.closed.Load() {
		return ErrUnavailable
	}
	if a.Job().State == "running" {
		return ErrBusy
	}
	if !running {
		return a.stopDashboard(ctx)
	}
	if dashboardRunning(ctx) {
		return nil
	}
	bin := executable()
	if bin == "" {
		return ErrUnavailable
	}
	return a.startDashboard(ctx, process.Command(bin, "ui", "--port", "8765", "--no-browser"), dashboardAddress)
}

// startDashboard runs under lifecycle. The address and argv are server-owned;
// neither comes from the request.
func (a *Adapter) startDashboard(ctx context.Context, cmd *exec.Cmd, address string) error {
	if a.currentDashboard() != nil {
		return ErrBusy
	}
	conn, err := (&net.Dialer{Timeout: 250 * time.Millisecond}).DialContext(ctx, "tcp", address)
	if err == nil {
		_ = conn.Close()
		return ErrDashboardPort
	}
	if ctx.Err() != nil {
		return ErrDashboardStart
	}
	cmd.Env = dashboardEnv(os.Environ())
	if err := cmd.Start(); err != nil {
		return ErrDashboardStart
	}
	child := &dashboardChild{process: cmd.Process, done: make(chan struct{})}
	a.mu.Lock()
	a.dashboard = child
	a.mu.Unlock()
	go func() {
		_ = cmd.Wait()
		a.mu.Lock()
		if a.dashboard == child {
			a.dashboard = nil
		}
		a.mu.Unlock()
		close(child.done)
	}()

	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-child.done:
			return ErrDashboardStart
		case <-ctx.Done():
			cleanupDashboard(child)
			return ErrDashboardStart
		case <-ticker.C:
			if checkDashboard(ctx, address) {
				select {
				case <-child.done:
					return ErrDashboardStart
				default:
					return nil
				}
			}
		}
	}
}

func (a *Adapter) currentDashboard() *dashboardChild {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.dashboard
}

func (a *Adapter) stopDashboard(ctx context.Context) error {
	child := a.currentDashboard()
	if child == nil {
		if dashboardRunning(ctx) {
			return ErrDashboardExternal
		}
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if !interruptDashboard(ctx, child) {
		return ErrDashboardStop
	}
	return nil
}

func interruptDashboard(ctx context.Context, child *dashboardChild) bool {
	if err := child.process.Signal(os.Interrupt); err != nil && !errors.Is(err, os.ErrProcessDone) {
		return false
	}
	select {
	case <-child.done:
		return true
	case <-ctx.Done():
		return false
	}
}

func cleanupDashboard(child *dashboardChild) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if !interruptDashboard(ctx, child) {
		// Failed launch or daemon shutdown: never leave our child behind.
		_ = child.process.Kill()
		select {
		case <-child.done:
		case <-time.After(time.Second):
		}
	}
}

// CloseDashboard is called on daemon exit. It never adopts a listener by PID.
func (a *Adapter) CloseDashboard() {
	a.closed.Store(true)
	a.lifecycle.Lock()
	defer a.lifecycle.Unlock()
	if child := a.currentDashboard(); child != nil {
		cleanupDashboard(child)
	}
}

// Pass the desktop and AIO configuration, not the daemon's provider keys,
// agent/session environment or Python injection variables.
func dashboardEnv(environ []string) []string {
	env := make([]string, 0, 22)
	for _, entry := range environ {
		key, _, _ := strings.Cut(entry, "=")
		switch key {
		case "HOME", "PATH", "LANG", "LC_ALL", "TZ", "USER", "LOGNAME", "DISPLAY", "WAYLAND_DISPLAY", "DBUS_SESSION_BUS_ADDRESS", "XDG_RUNTIME_DIR", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_CACHE_HOME", "XDG_DATA_DIRS", "XDG_CURRENT_DESKTOP", "BROWSER", "AIO_HOME", "AIO_SECRET_TOOL", "AIO_ANTIGRAVITY_BIN", "AIO_ANTIGRAVITY_LS", "AIO_ANTIGRAVITY_DATA":
			env = append(env, entry)
		}
	}
	return env
}

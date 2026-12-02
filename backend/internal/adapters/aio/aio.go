// Package aio delegates Antigravity account management to the local all-in-one CLI.
package aio

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/process"
)

// Sentinel errors returned by the AIO adapter when validating or dispatching actions.
var (
	ErrUnavailable = errors.New("all-in-one is not available")
	ErrBusy        = errors.New("an all-in-one action is already running")
	ErrAGYRunning  = errors.New("close open AGY sessions and Antigravity before switching accounts")
	ErrInvalid     = errors.New("invalid all-in-one account action or profile name")
)

// Adapter serializes AO's AIO actions. AIO itself owns the cross-process keyring lock.
type Adapter struct {
	lifecycle sync.Mutex // serializes dashboard control with admission of account jobs
	closed    atomic.Bool
	mu        sync.Mutex // protects the observations below, not I/O
	job       Job
	dashboard *dashboardChild
}

// Job describes the latest asynchronous AIO account action tracked by the adapter.
type Job struct {
	Action string
	State  string
	Reason string
}

// Profile represents a saved Antigravity account profile reported by the AIO CLI.
type Profile struct {
	Name       string `json:"name"`
	Label      string `json:"label"`
	Email      string `json:"email"`
	Primary    bool   `json:"primary"`
	NeedsLogin bool   `json:"needs_login"`
}

// Snapshot holds the decoded account status returned by `aio status --json`.
type Snapshot struct {
	Version  string    `json:"version"`
	Profiles []Profile `json:"accounts"`
	Live     struct {
		KnownProfile string `json:"known_profile"`
	} `json:"live"`
	Storage struct {
		Keyring bool `json:"keyring"`
	} `json:"storage"`
}

// Supported reports whether the current OS supports AIO integration.
func Supported() bool { return runtime.GOOS == "linux" }

func executable() string {
	if !Supported() {
		return ""
	}
	if bin, err := exec.LookPath("aio"); err == nil && filepath.IsAbs(bin) {
		return bin
	}
	if home, err := os.UserHomeDir(); err == nil && filepath.IsAbs(home) {
		if bin, err := exec.LookPath(filepath.Join(home, ".local", "bin", "aio")); err == nil {
			return bin
		}
	}
	return ""
}

// Installed reports whether the aio CLI executable can be resolved on this host.
func Installed() bool { return executable() != "" }

// Job returns a copy of the current or most recently completed AIO background job.
func (a *Adapter) Job() Job {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.job
}

// Snapshot queries `aio status --json` and returns the parsed profile state.
func (a *Adapter) Snapshot(ctx context.Context) (Snapshot, error) {
	var out Snapshot
	bin := executable()
	if bin == "" {
		return out, ErrUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	b, err := run(ctx, bin, 2<<20, false, "status", "--json")
	if err != nil || json.Unmarshal(b, &out) != nil || out.Version == "" || out.Profiles == nil {
		return Snapshot{}, errors.New("aio status did not return a valid account list")
	}
	return out, nil
}

var profileName = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

func actionArgs(action, name string) ([]string, time.Duration, error) {
	if action == "login" && name == "" {
		return []string{"login"}, 6 * time.Minute, nil
	}
	if !profileName.MatchString(name) || name == "." || name == ".." {
		return nil, 0, ErrInvalid
	}
	switch action {
	case "capture":
		return []string{"accounts", "capture", "--", name}, time.Minute, nil
	case "switch":
		// AIO validates the target and rolls back on failure. Never pass --stop,
		// --force, or --no-validate; AO does not own those other processes.
		return []string{"accounts", "use", "--no-launch", "--", name}, 2 * time.Minute, nil
	default:
		return nil, 0, ErrInvalid
	}
}

// Start validates and launches an asynchronous AIO account action (login, capture, or switch).
func (a *Adapter) Start(ctx context.Context, action, name string) error {
	args, budget, err := actionArgs(action, name)
	if err != nil {
		return err
	}
	bin := executable()
	if bin == "" {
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
	if !dashboardRunning(ctx) {
		return ErrDashboardStopped
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	// This is an action-time guard, never a renderer polling task.
	if action == "switch" && agyRunning() {
		return ErrAGYRunning
	}
	a.mu.Lock()
	a.job = Job{Action: action, State: "running"}
	a.mu.Unlock()
	bgCtx := context.WithoutCancel(ctx)
	go func() {
		runCtx, cancel := context.WithTimeout(bgCtx, budget)
		defer cancel()
		b, err := run(runCtx, bin, 64<<10, true, args...)
		job := Job{Action: action, State: "complete"}
		if reason := failureReason(action, b, err, runCtx.Err()); reason != "" {
			job.State, job.Reason = "failed", reason
		}
		a.mu.Lock()
		a.job = job
		a.mu.Unlock()
	}()
	return nil
}

func failureReason(action string, b []byte, err, contextErr error) string {
	switch {
	case contextErr != nil:
		return "timeout"
	case action == "switch" && bytes.Contains(b, []byte("Antigravity açık")):
		return "agy_running"
	case action == "login" && bytes.Contains(b, []byte("oauth-client.local.json")):
		return "oauth_setup"
	case err != nil:
		return "command_failed"
	case action == "login" && !bytes.Contains(b, []byte("Hesap eklendi:")) && !bytes.Contains(b, []byte("Hesap güncellendi:")):
		// AIO 0.4.x prints final OAuth failures but can still return exit 0.
		return "command_failed"
	default:
		return ""
	}
}

// Older AIO versions do not recognize AGY's separately installed ACP server.
// AIO's own switch check handles AGY and Antigravity; also guard the ACP binary.
func agyRunning() bool {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return true
	}
	for _, entry := range entries {
		if !entry.IsDir() || entry.Name()[0] < '0' || entry.Name()[0] > '9' {
			continue
		}
		exe, err := os.Readlink("/proc/" + entry.Name() + "/exe")
		if err == nil {
			switch filepath.Base(strings.TrimSuffix(exe, " (deleted)")) {
			case "agy", "agy_acp_server", "agy_acp_server.par":
				return true
			}
		}
	}
	return false
}

// Command output stays in the daemon and is never logged or returned. Cap it
// without closing the pipe mid-command (which could interrupt a keyring swap).
func run(ctx context.Context, bin string, limit int, captureStderr bool, args ...string) ([]byte, error) {
	cmd := process.CommandContext(ctx, bin, args...)
	cmd.WaitDelay = time.Second
	cmd.Env = append(dashboardEnv(os.Environ()), "NO_COLOR=1", "COLUMNS=240", "PYTHONUNBUFFERED=1")
	out := &boundedOutput{limit: limit}
	cmd.Stdout = out
	if captureStderr {
		cmd.Stderr = out
	}
	err := cmd.Run()
	if out.exceeded() && err == nil {
		err = errors.New("all-in-one command output exceeded limit")
	}
	return out.bytes(), err
}

type boundedOutput struct {
	mu        sync.Mutex
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func (b *boundedOutput) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := min(b.limit-b.buf.Len(), len(p))
	b.truncated = b.truncated || n < len(p)
	_, _ = b.buf.Write(p[:n])
	return len(p), nil
}

func (b *boundedOutput) exceeded() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.truncated
}

func (b *boundedOutput) bytes() []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	return bytes.Clone(b.buf.Bytes())
}

package aio

import (
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestDashboardChildHelper(t *testing.T) {
	if len(os.Args) < 2 || os.Args[len(os.Args)-2] != "--" {
		return
	}
	h := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"ok":true,"version":"0.4.1","ts":1}`)
	})
	if err := http.ListenAndServe(os.Args[len(os.Args)-1], h); err != nil {
		t.Fatal(err)
	}
}

func TestDashboardStopsOnlyOwnedChild(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("AIO is Linux-only")
	}
	ctx := t.Context()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	address := ln.Addr().String()
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	a := &Adapter{}
	t.Cleanup(a.CloseDashboard)
	cmd := exec.Command(bin, "-test.run=^TestDashboardChildHelper$", "--", address)
	if err := a.startDashboard(ctx, cmd, address); !errors.Is(err, ErrDashboardPort) {
		t.Fatalf("occupied port: got %v, want %v", err, ErrDashboardPort)
	}
	if cmd.Process != nil {
		t.Fatal("launched a duplicate dashboard")
	}
	_ = ln.Close()
	if err := a.startDashboard(ctx, cmd, address); err != nil {
		t.Fatal(err)
	}
	if err := a.stopDashboard(ctx); err != nil {
		t.Fatal(err)
	}
	if a.currentDashboard() != nil || checkDashboard(ctx, address) {
		t.Fatal("owned dashboard is still running after stop")
	}
}

func TestDashboardEnvironmentDoesNotForwardDaemonCredentials(t *testing.T) {
	safe := []string{"HOME=/home/user", "AIO_HOME=/home/user/aio", "DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/1000/bus"}
	got := dashboardEnv(slices.Concat(safe, []string{"OPENAI_API_KEY=secret", "PYTHONPATH=/unexpected", "AO_SESSION_ID=123", "UVICORN_HOST=0.0.0.0"}))
	if !slices.Equal(got, safe) {
		t.Errorf("unexpected dashboard environment: %s", strings.Join(got, ", "))
	}
}

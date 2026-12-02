package aio

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
)

func TestAccountActionKeepsAIOValidationAndNeverStopsAGY(t *testing.T) {
	argv, _, err := actionArgs("switch", "--stop")
	if err != nil || !slices.Equal(argv, []string{"accounts", "use", "--no-launch", "--", "--stop"}) {
		t.Fatalf("unexpected switch command: %v, %v", argv, err)
	}
	for _, name := range []string{"", "..", "../main", "a b"} {
		if _, _, err := actionArgs("capture", name); !errors.Is(err, ErrInvalid) {
			t.Errorf("capture %q accepted: %v", name, err)
		}
	}
}

func TestAIOLoginTreatsZeroExitFailureAsFailure(t *testing.T) {
	for _, tc := range []struct {
		output, want string
		contextErr   error
	}{
		{output: "Giriş tamamlanamadı. oauth-client.local.json bulunamadı", want: "oauth_setup"},
		{output: "Giriş tamamlanamadı. Tarayıcı kapatıldı.", want: "command_failed"},
		{output: "Hesap eklendi: user@example.test. Canlı hesap değişmedi."},
		{output: "Hesap güncellendi: user@example.test"},
		{contextErr: context.DeadlineExceeded, want: "timeout"},
	} {
		if got := failureReason("login", []byte(tc.output), nil, tc.contextErr); got != tc.want {
			t.Errorf("output %q: got %q, want %q", tc.output, got, tc.want)
		}
	}
}

func TestRunHelper(t *testing.T) {
	if len(os.Args) < 3 || os.Args[len(os.Args)-2] != "--" || os.Args[len(os.Args)-1] != "run-helper" {
		return
	}
	_, _ = os.Stdout.WriteString("out;")
	_, _ = os.Stderr.WriteString("err;key=" + os.Getenv("OPENAI_API_KEY") + ";browser=" + os.Getenv("BROWSER"))
	os.Exit(0)
}

func TestRunCapturesStderrWhenRequestedAndSanitizesEnv(t *testing.T) {
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("OPENAI_API_KEY", "secret-should-not-leak")
	t.Setenv("BROWSER", "custom-browser")

	outOnly, err := run(t.Context(), bin, 1024, false, "-test.run=^TestRunHelper$", "--", "run-helper")
	if err != nil {
		t.Fatalf("stdout-only run failed: %v", err)
	}
	if string(outOnly) != "out;" {
		t.Fatalf("stdout-only got %q, want %q", outOnly, "out;")
	}

	combined, err := run(t.Context(), bin, 1024, true, "-test.run=^TestRunHelper$", "--", "run-helper")
	if err != nil {
		t.Fatalf("combined run failed: %v", err)
	}
	if !strings.Contains(string(combined), "out;") || !strings.Contains(string(combined), "err;key=;browser=custom-browser") {
		t.Fatalf("unexpected combined output: %q", combined)
	}
}

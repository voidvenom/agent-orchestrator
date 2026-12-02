package aio

import (
	"context"
	"errors"
	"slices"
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

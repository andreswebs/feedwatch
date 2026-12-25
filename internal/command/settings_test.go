package command

import (
	"context"
	"testing"

	cliv3 "github.com/urfave/cli/v3"

	"github.com/andreswebs/feedwatch"
)

// resolvedConfig returns the configuration an invocation with the given global
// flags resolves to, with the environment as the test set it.
func resolvedConfig(t *testing.T, args ...string) feedwatch.Config {
	t.Helper()
	var cfg feedwatch.Config
	res := runWithStub(t, func(ctx context.Context, _ *cliv3.Command) error {
		cfg = configFrom(ctx)
		return nil
	}, append(args, "stub")...)
	if res.code != 0 {
		t.Fatalf("%v: exit code = %d, want 0\nstderr: %s", args, res.code, res.err)
	}
	return cfg
}

func TestUserAgentIsTakenVerbatim(t *testing.T) {
	if got, want := resolvedConfig(t).UserAgent, feedwatch.DefaultUserAgent(); got != want {
		t.Errorf("default user agent = %q, want %q", got, want)
	}
	if got := resolvedConfig(t, "--user-agent", "feedwatch").UserAgent; got != "feedwatch" {
		t.Errorf("user agent = %q, want it verbatim", got)
	}
	t.Setenv("FEEDWATCH_USER_AGENT", "custom/1.0")
	if got := resolvedConfig(t).UserAgent; got != "custom/1.0" {
		t.Errorf("user agent from the environment = %q, want custom/1.0", got)
	}
}

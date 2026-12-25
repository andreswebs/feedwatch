package command

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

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

// politeness is the four settings under test, compared as one value.
type politeness struct {
	Delay     time.Duration
	Attempts  int
	Threshold int
	Backoff   time.Duration
}

func politenessOf(c feedwatch.Config) politeness {
	return politeness{c.PerHostDelay, c.RetryAttempts, c.FailureThreshold, c.MaxBackoff}
}

func TestPolitenessSettingsPrecedence(t *testing.T) {
	flags := []string{"--per-host-delay", "0s", "--retry-attempts", "1", "--failure-threshold", "0", "--max-backoff", "1h"}
	fromFlags := politeness{0, 1, 0, time.Hour}

	if got, want := politenessOf(resolvedConfig(t)), (politeness{time.Second, 3, 10, 24 * time.Hour}); got != want {
		t.Errorf("defaults = %+v, want %+v", got, want)
	}
	if got := politenessOf(resolvedConfig(t, flags...)); got != fromFlags {
		t.Errorf("flags = %+v, want %+v", got, fromFlags)
	}

	t.Setenv("FEEDWATCH_PER_HOST_DELAY", "5s")
	t.Setenv("FEEDWATCH_RETRY_ATTEMPTS", "7")
	t.Setenv("FEEDWATCH_FAILURE_THRESHOLD", "4")
	t.Setenv("FEEDWATCH_MAX_BACKOFF", "2h")
	if got, want := politenessOf(resolvedConfig(t)), (politeness{5 * time.Second, 7, 4, 2 * time.Hour}); got != want {
		t.Errorf("environment = %+v, want %+v", got, want)
	}
	if got := politenessOf(resolvedConfig(t, flags...)); got != fromFlags {
		t.Errorf("flags over environment = %+v, want %+v", got, fromFlags)
	}
}

// TestUnparseablePolitenessValue pins the framework's half of the split: a value
// that is not a duration or an integer never reaches Config.Validate. A flag is
// a usage error. An environment value fails outside the framework's usage hook,
// so the boundary cannot classify it and reports an internal error, as it always
// has for FEEDWATCH_CONCURRENCY.
func TestUnparseablePolitenessValue(t *testing.T) {
	if res := runCLI(t, "1.2.3", "feedwatch", "--per-host-delay", "abc", "list"); res.code != 64 {
		t.Errorf("flag: exit code = %d, want 64\nstderr: %s", res.code, res.err)
	}
	t.Setenv("FEEDWATCH_RETRY_ATTEMPTS", "abc")
	if res := runCLI(t, "1.2.3", "feedwatch", "list"); res.code != 70 {
		t.Errorf("environment: exit code = %d, want 70\nstderr: %s", res.code, res.err)
	}
}

func TestSchemaReportsEnvironmentVariables(t *testing.T) {
	res := runCLI(t, "1.2.3", "feedwatch", "schema")
	var env struct {
		GlobalFlags []struct {
			Name string   `json:"name"`
			Env  []string `json:"env"`
		} `json:"global_flags"`
	}
	if err := json.Unmarshal([]byte(res.out), &env); err != nil {
		t.Fatalf("decode schema: %v", err)
	}
	got := map[string][]string{}
	for _, f := range env.GlobalFlags {
		got[f.Name] = f.Env
	}
	for name, want := range map[string][]string{
		"--db":                {"FEEDWATCH_DB"},
		"--format":            {"FEEDWATCH_FORMAT"},
		"--user-agent":        {"FEEDWATCH_USER_AGENT"},
		"--concurrency":       {"FEEDWATCH_CONCURRENCY"},
		"--per-host-delay":    {"FEEDWATCH_PER_HOST_DELAY"},
		"--retry-attempts":    {"FEEDWATCH_RETRY_ATTEMPTS"},
		"--failure-threshold": {"FEEDWATCH_FAILURE_THRESHOLD"},
		"--max-backoff":       {"FEEDWATCH_MAX_BACKOFF"},
		"--header":            {"FEEDWATCH_HEADERS"},
		"--host-header":       {"FEEDWATCH_HOST_HEADERS"},
		"--quiet":             nil,
	} {
		if !slices.Equal(got[name], want) {
			t.Errorf("%s env = %v, want %v", name, got[name], want)
		}
	}
}

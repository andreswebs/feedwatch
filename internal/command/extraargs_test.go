package command

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	cliv3 "github.com/urfave/cli/v3"

	"github.com/andreswebs/feedwatch/core"
	"github.com/andreswebs/feedwatch/internal/testsupport"
)

// wantUnexpected asserts that a run refused arg as a usage error and printed no
// result, and returns the message.
func wantUnexpected(t *testing.T, res runResult, arg string) string {
	t.Helper()
	if res.code != 64 {
		t.Errorf("exit code = %d, want 64", res.code)
	}
	if res.out != "" {
		t.Errorf("stdout = %q, want empty", res.out)
	}
	var env errEnvelope
	if err := json.Unmarshal([]byte(res.err), &env); err != nil {
		t.Fatalf("stderr is not one JSON error object: %v\ngot: %q", err, res.err)
	}
	if env.Error.Code != core.ErrUsage.Code() {
		t.Errorf("code = %q, want %q", env.Error.Code, core.ErrUsage.Code())
	}
	if !strings.Contains(env.Error.Message, `"`+arg+`"`) {
		t.Errorf("message %q does not name %q", env.Error.Message, arg)
	}
	return env.Error.Message
}

// TestEveryCommandRefusesExtraArguments walks the real command tree, so a command
// added later is held to the rule without a new case. The store must not exist
// afterwards: a refused invocation opens nothing.
func TestEveryCommandRefusesExtraArguments(t *testing.T) {
	root := newRoot(Deps{Version: "1.2.3"}, new(error))
	variadic := 0
	for _, c := range root.Commands {
		args := []string{c.Name}
		takesAny := false
		for _, a := range c.Arguments {
			if _, ok := a.(*cliv3.StringArgs); ok {
				takesAny = true
			}
			args = append(args, "declared")
		}
		if takesAny {
			variadic++
			continue
		}
		t.Run(c.Name, func(t *testing.T) {
			db := filepath.Join(t.TempDir(), "fw.db")
			argv := append([]string{"feedwatch", "--db", db}, args...)
			message := wantUnexpected(t, runCLI(t, "1.2.3", append(argv, "stray", "s3cret")...), "stray")
			if strings.Contains(message, "s3cret") {
				t.Errorf("message %q names more than the first unexpected argument", message)
			}
			if _, err := os.Stat(db); !os.IsNotExist(err) {
				t.Errorf("the store was opened (stat: %v)", err)
			}
		})
	}
	if variadic != 2 {
		t.Errorf("%d commands take any number of arguments, want 2 (poll and check)", variadic)
	}
}

func TestFrameworkCommandsRefuseExtraArguments(t *testing.T) {
	for _, args := range [][]string{
		{"help", "list", "stray"},
		{"h", "list", "stray"},
		{"list", "help", "stray"},
		{"list", "--help", "stray"},
		{"completion", "bash", "stray"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			wantUnexpected(t, runCLI(t, "1.2.3", append([]string{"feedwatch"}, args...)...), "stray")
		})
	}
	for _, args := range [][]string{{"help"}, {"help", "list"}, {"list", "help"}, {"completion", "bash"}} {
		if res := runCLI(t, "1.2.3", append([]string{"feedwatch"}, args...)...); res.code != 0 || res.out == "" {
			t.Errorf("%v: exit code = %d with %d bytes on stdout, want 0 and some", args, res.code, len(res.out))
		}
	}
}

func TestImportFlagAfterStdinIsRefused(t *testing.T) {
	const doc = `<opml version="2.0"><body><outline type="rss" text="a" xmlUrl="https://a.example/feed.xml"/></body></opml>`
	stdin := func() *os.File {
		f, err := os.Open(writeOPML(t, doc))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = f.Close() })
		return f
	}
	st := testsupport.NewInMemoryStore(testsupport.FixedClock(pollFixedTime()))

	message := wantUnexpected(t, runImport(t, st, stdin(), "-", "--no-validate"), "--no-validate")
	if !strings.Contains(message, "import --no-validate -") {
		t.Errorf("message %q does not show the working flag order", message)
	}
	if feeds, err := st.ListFeeds(t.Context(), core.ListFilter{}); err != nil || len(feeds) != 0 {
		t.Errorf("feeds after a refused import = %v (%v), want none", feeds, err)
	}

	if res := runImport(t, st, stdin(), "--no-validate", "-"); res.code != 0 {
		t.Errorf("import --no-validate - exit code = %d, want 0\nstderr: %s", res.code, res.err)
	}
}

func TestKeepArgsAfterDash(t *testing.T) {
	root := newRoot(Deps{Version: "1.2.3"}, new(error))
	for in, want := range map[string]string{
		"import -":                       "import -- -",
		"import - --no-validate":         "import -- - --no-validate",
		"import --no-validate - x":       "import --no-validate -- - x",
		"--db - import - x":              "--db - import -- - x",
		"import --db=x - y":              "import --db=x -- - y",
		"ingest a --alias - --create":    "ingest a --alias - --create",
		"export -o - --tag -":            "export -o - --tag -",
		"items --feed - --match any - x": "items --feed - --match any -- - x",
		"import -- - x":                  "import -- - x",
		"list -1 - x":                    "list -1 - x",
		"poll --force a":                 "poll --force a",
	} {
		if got := strings.Join(keepArgsAfterDash(root, strings.Fields(in)), " "); got != want {
			t.Errorf("%q became %q, want %q", in, got, want)
		}
	}
}

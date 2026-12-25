package command

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	cliv3 "github.com/urfave/cli/v3"
)

// repeatableFault reports how f breaks the repeatable-flag convention, or ""
// when it holds: the type, the help wording, and the schema's separator key must
// all tell the caller the same thing about commas.
func repeatableFault(t *testing.T, f cliv3.Flag) string {
	t.Helper()
	raw, err := json.Marshal(flagSchema(f))
	if err != nil {
		t.Fatalf("marshal schema of %v: %v", f.Names(), err)
	}
	var entry map[string]any
	if err := json.Unmarshal(raw, &entry); err != nil {
		t.Fatalf("decode schema of %v: %v", f.Names(), err)
	}
	sep, hasSep := entry["separator"]
	usage, _ := entry["usage"].(string)

	if _, ok := f.Get().([]string); !ok {
		if hasSep {
			return "a flag that is not repeatable reports a separator"
		}
		return ""
	}
	if entry["type"] != "stringSlice" {
		return "schema type is not stringSlice"
	}
	switch f.(type) {
	case *cliv3.StringSliceFlag:
		if !strings.Contains(usage, "(repeatable, or comma-separated)") {
			return "list flag usage lacks '(repeatable, or comma-separated)'"
		}
		if sep != "," {
			return "list flag schema lacks separator ','"
		}
	case *verbatimFlag:
		if !strings.Contains(usage, "(repeatable)") || strings.Contains(strings.ToLower(usage), "comma") {
			return "verbatim flag usage must say '(repeatable)' and not mention commas"
		}
		if hasSep {
			return "verbatim flag schema reports a separator"
		}
	default:
		return "repeatable flag is neither a list nor a verbatim flag"
	}
	return ""
}

// TestRepeatableFlagsAgree walks the real command tree, so a flag added with the
// wrong type, wording, or schema entry fails here. The list flag names are spelled
// out to make a new comma-splitting flag a deliberate choice.
func TestRepeatableFlagsAgree(t *testing.T) {
	root := newRoot(Deps{Version: "1.2.3"}, new(error))
	var listNames []string

	var walk func(where string, c *cliv3.Command)
	walk = func(where string, c *cliv3.Command) {
		if c.DisableSliceFlagSeparator || c.SliceFlagSeparator != "" {
			t.Errorf("%s changes the slice separator for its whole subtree", where)
		}
		for _, f := range c.Flags {
			if fault := repeatableFault(t, f); fault != "" {
				t.Errorf("%s --%s: %s", where, f.Names()[0], fault)
			}
			if _, ok := f.(*cliv3.StringSliceFlag); ok {
				listNames = append(listNames, f.Names()[0])
			}
		}
		for _, sub := range c.Commands {
			walk(where+" "+sub.Name, sub)
		}
	}
	walk(root.Name, root)

	slices.Sort(listNames)
	if got, want := slices.Compact(listNames), []string{"add", "fields", "remove", "set", "tag"}; !slices.Equal(got, want) {
		t.Errorf("list flag names = %v, want %v", got, want)
	}
}

// TestRepeatableFaultDetects proves the guard can fail.
func TestRepeatableFaultDetects(t *testing.T) {
	for name, f := range map[string]cliv3.Flag{
		"list wording":       &cliv3.StringSliceFlag{Name: "x", Usage: "a thing (repeatable)"},
		"verbatim wording":   &verbatimFlag{Name: "x", Usage: "a thing"},
		"verbatim and comma": &verbatimFlag{Name: "x", Usage: "a thing (repeatable), no comma splitting"},
		"third type":         &thirdFlag{Name: "x", Usage: "a thing (repeatable)"},
	} {
		t.Run(name, func(t *testing.T) {
			if repeatableFault(t, f) == "" {
				t.Error("the guard accepted a flag that breaks the convention")
			}
		})
	}
}

type (
	thirdValue struct{ verbatimValue }
	thirdFlag  = cliv3.FlagBase[[]string, cliv3.NoConfig, thirdValue]
)

// TestSchemaItemsSeparator pins the key a caller reads: present for the list
// flags, absent for --feed.
func TestSchemaItemsSeparator(t *testing.T) {
	res := runCLI(t, "1.2.3", "feedwatch", "schema", "items")
	var env struct {
		Flags []map[string]any `json:"flags"`
	}
	if err := json.Unmarshal([]byte(res.out), &env); err != nil {
		t.Fatalf("decode: %v", err)
	}
	got := map[string]any{}
	for _, f := range env.Flags {
		if sep, ok := f["separator"]; ok {
			got[f["name"].(string)] = sep
		}
	}
	if len(got) != 2 || got["--tag"] != "," || got["--fields"] != "," {
		t.Errorf("separators = %v, want ',' for --tag and --fields only", got)
	}
}

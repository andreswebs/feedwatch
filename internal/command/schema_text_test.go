package command

import (
	"regexp"
	"strings"
	"testing"
)

// rawGoValue matches a struct slice or a map printed with %v. A bracket and brace
// followed by a quote is JSON, which output_schema prints on purpose.
var rawGoValue = regexp.MustCompile(`\[\{[^"]|map\[`)

func TestSchemaRendersText(t *testing.T) {
	collapse := regexp.MustCompile(` {2,}`)

	one := runCLI(t, "1.2.3", "feedwatch", "--format", "text", "schema", "poll")
	text := collapse.ReplaceAllString(one.out, " | ")
	for _, want := range []string{
		"command: poll\n",
		"\nargs:\nNAME | VARIADIC\nfeed | true\n",
		"\nflags:\nNAME | ALIASES | TYPE | DEFAULT | SEPARATOR | ENV | USAGE\n",
		"\n--force | --all | bool | - | - | - | poll every active feed, ignoring the schedule\n",
		"\nexit_codes:\nCODE | MEANING\n0 | ",
		"\noutput_schema: {",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("schema poll text is missing %q:\n%s", want, text)
		}
	}
	if two, three := strings.Index(text, "\n2 | "), strings.Index(text, "\n3 | "); two < 0 || three < two {
		t.Errorf("exit codes are not in numeric order:\n%s", text)
	}

	all := runCLI(t, "1.2.3", "feedwatch", "--format", "text", "schema")
	text = collapse.ReplaceAllString(all.out, " | ")
	for _, want := range []string{
		"tool: feedwatch\nversion: 1.2.3\nexit_codes: 0, 2, 3, ",
		"\nglobal_flags:\nNAME | ",
		"\n--db | - | string | - | - | FEEDWATCH_DB | ",
		"\nerrors:\nCODE | EXIT_CODE | HINT\n",
		"\ncommand: poll\n",
		"\ncommand: export\n",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("schema text is missing %q", want)
		}
	}
	for name, out := range map[string]string{"schema poll": one.out, "schema": all.out} {
		if m := rawGoValue.FindString(out); m != "" {
			t.Errorf("%s prints a raw Go value %q", name, m)
		}
	}
}

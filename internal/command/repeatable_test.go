package command

import (
	"context"
	"encoding/json"
	"math/rand"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/quick"

	cliv3 "github.com/urfave/cli/v3"

	"github.com/andreswebs/feedwatch"
)

type repeatableRequest struct {
	List     []string `flag:"list" values:"list" usage:"a list flag"`
	Verbatim []string `flag:"verbatim" values:"verbatim" usage:"a verbatim flag"`
}

func bindRepeatable(t *testing.T, args ...string) repeatableRequest {
	t.Helper()
	var got repeatableRequest
	runBind(t, repeatableRequest{}, &got, args...)
	return got
}

func TestItemsFeedTakesItsValueWhole(t *testing.T) {
	var got feedwatch.ItemsRequest
	runBind(t, feedwatch.ItemsRequest{}, &got, "--feed", "https://example.com/a,b.xml")
	if want := []string{"https://example.com/a,b.xml"}; !slices.Equal(got.Feeds, want) {
		t.Errorf("Feeds = %q, want %q", got.Feeds, want)
	}
}

func TestVerbatimFlagKeepsValuesAsGiven(t *testing.T) {
	want := []string{"  a, b,,c ", "host=Name: x=y", ""}
	var args []string
	for _, v := range want {
		args = append(args, "--verbatim", v)
	}
	if got := bindRepeatable(t, args...).Verbatim; !slices.Equal(got, want) {
		t.Errorf("Verbatim = %q, want %q", got, want)
	}
	if got := bindRepeatable(t).Verbatim; len(got) != 0 {
		t.Errorf("Verbatim without the flag = %q, want none", got)
	}
}

func TestVerbatimFlagReplacesItsDefault(t *testing.T) {
	run := func(args ...string) (got []string) {
		cmd := &cliv3.Command{
			Name:   "probe",
			Flags:  []cliv3.Flag{&verbatimFlag{Name: "v", Value: []string{"default"}}},
			Action: func(_ context.Context, c *cliv3.Command) error { got = c.StringSlice("v"); return nil },
		}
		if err := cmd.Run(context.Background(), append([]string{"probe"}, args...)); err != nil {
			t.Fatal(err)
		}
		return got
	}
	if got := run(); !slices.Equal(got, []string{"default"}) {
		t.Errorf("unset = %q, want the default", got)
	}
	if got := run("--v", "a", "--v", "b"); !slices.Equal(got, []string{"a", "b"}) {
		t.Errorf("set = %q, want [a b]", got)
	}
}

// TestRootVerbatimFlagIsPositionIndependent covers a verbatim flag declared
// globally beside a subcommand's list flag: it stays whole on either side of the
// command name while the list flag still splits.
func TestRootVerbatimFlagIsPositionIndependent(t *testing.T) {
	const value = "A: 1, 2"
	for name, args := range map[string][]string{
		"before": {"--whole", value, "sub", "--list", "a,b"},
		"after":  {"sub", "--whole", value, "--list", "a,b"},
	} {
		t.Run(name, func(t *testing.T) {
			var whole, list []string
			root := &cliv3.Command{
				Name:  "root",
				Flags: []cliv3.Flag{&verbatimFlag{Name: "whole"}},
				Commands: []*cliv3.Command{{
					Name:  "sub",
					Flags: []cliv3.Flag{&cliv3.StringSliceFlag{Name: "list"}},
					Action: func(_ context.Context, c *cliv3.Command) error {
						whole, list = c.StringSlice("whole"), c.StringSlice("list")
						return nil
					},
				}},
			}
			if err := root.Run(context.Background(), append([]string{"root"}, args...)); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(whole, []string{value}) || !slices.Equal(list, []string{"a", "b"}) {
				t.Errorf("whole = %q, list = %q", whole, list)
			}
		})
	}
}

// TestListFlagSpellingsAgreeOnEveryRequest covers every list flag of every
// request type: one comma-separated occurrence and one occurrence per value bind
// to the same request.
func TestListFlagSpellingsAgreeOnEveryRequest(t *testing.T) {
	seen := 0
	for _, tc := range requestSurfaceCases() {
		for _, f := range flagsFor(tc.req) {
			if _, ok := f.(*cliv3.StringSliceFlag); !ok {
				continue
			}
			seen++
			name := "--" + f.Names()[0]
			joined, repeated := reflect.New(reflect.TypeOf(tc.req)), reflect.New(reflect.TypeOf(tc.req))
			runBind(t, tc.req, joined.Interface(), name, "a,b")
			runBind(t, tc.req, repeated.Interface(), name, "a", name, "b")
			if !reflect.DeepEqual(joined.Interface(), repeated.Interface()) {
				t.Errorf("%s %s: joined = %+v, repeated = %+v", tc.name, name, joined.Elem(), repeated.Elem())
			}
		}
	}
	if seen == 0 {
		t.Fatal("no list flags found; the test would pass vacuously")
	}
}

func TestSeparateVerbatimValues(t *testing.T) {
	root := &cliv3.Command{
		Flags:    []cliv3.Flag{&verbatimFlag{Name: "whole"}, &cliv3.StringSliceFlag{Name: "list"}},
		Commands: []*cliv3.Command{{Name: "sub", Flags: []cliv3.Flag{&verbatimFlag{Name: "feed", Aliases: []string{"f2"}}}}},
	}
	got := separateVerbatimValues(root, []string{
		"--whole=a=b ", "--list=x ", "--whole", "c", "sub", "--feed=", "--f2=d", "--", "--feed=positional",
	})
	want := []string{
		"--whole", "a=b ", "--list=x ", "--whole", "c", "sub", "--feed", "", "--f2", "d", "--", "--feed=positional",
	}
	if !slices.Equal(got, want) {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}

type undeclaredKind struct {
	Many []string `flag:"many" usage:"no kind"`
}

type unknownKind struct {
	Many []string `flag:"many" values:"other" usage:"unknown kind"`
}

type kindOnScalar struct {
	One string `flag:"one" values:"list" usage:"not repeatable"`
}

func TestRepeatableFlagMustDeclareItsKind(t *testing.T) {
	for _, req := range []any{undeclaredKind{}, unknownKind{}, kindOnScalar{}} {
		msg := recoverMessage(t, func() { flagsFor(req) })
		for _, want := range []string{reflect.TypeOf(req).Name(), "values"} {
			if !strings.Contains(msg, want) {
				t.Errorf("%T: panic message %q does not name %q", req, msg, want)
			}
		}
	}
}

// TestListFlagRejectionsAreUnchanged pins the spellings that never worked: an
// empty or space-padded element reaches the existing validation as written.
func TestListFlagRejectionsAreUnchanged(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"list", "--tag", "a,,b"}, "tag must not be empty"},
		{[]string{"list", "--tag", ""}, "tag must not be empty"},
		{[]string{"list", "--tag", " a , b "}, "whitespace"},
		{[]string{"items", "--fields", "title,,link"}, "unknown field"},
		{[]string{"items", "--fields", ""}, "unknown field"},
		{[]string{"items", "--fields", "title, link"}, `" link"`},
	} {
		args := append([]string{"feedwatch", "--db", t.TempDir() + "/fw.db"}, tc.args...)
		res := runCLI(t, "1.2.3", args...)
		var env errEnvelope
		if err := json.Unmarshal([]byte(res.err), &env); err != nil {
			t.Fatalf("%q: stderr is not an error envelope: %v\n%s", tc.args, err, res.err)
		}
		if res.code != 64 || !strings.Contains(env.Error.Message, tc.want) {
			t.Errorf("%q: exit %d, message %q; want 64 and %q", tc.args, res.code, env.Error.Message, tc.want)
		}
	}
}

type flagText string

func (flagText) Generate(r *rand.Rand, _ int) reflect.Value {
	alphabet := []rune("ab c,,==\"'\\:;-/?\t\n\u00e9\u4e16#%")
	v := make([]rune, r.Intn(20))
	for i := range v {
		v[i] = alphabet[r.Intn(len(alphabet))]
	}
	return reflect.ValueOf(flagText(v))
}

var quickConfig = &quick.Config{MaxCount: 200}

// **Feature: 004-improvements, Property 15: For all strings v and all positions
// of a verbatim flag relative to the command name, parsing --flag=v yields exactly
// the one value v, byte for byte, and parsing n occurrences yields the n values in
// order.**
func TestPropertyVerbatimValuesArriveWhole(t *testing.T) {
	if err := quick.Check(func(values []flagText, split uint8) bool {
		var want, before, after []string
		at := int(split) % (len(values) + 1)
		for i, v := range values {
			want = append(want, string(v))
			if arg := "--whole=" + string(v); i < at {
				before = append(before, arg)
			} else {
				after = append(after, arg)
			}
		}
		var got []string
		root := &cliv3.Command{
			Name:  "root",
			Flags: []cliv3.Flag{&verbatimFlag{Name: "whole"}},
			Commands: []*cliv3.Command{{
				Name:   "sub",
				Action: func(_ context.Context, c *cliv3.Command) error { got = c.StringSlice("whole"); return nil },
			}},
		}
		args := separateVerbatimValues(root, slices.Concat(before, []string{"sub"}, after))
		return root.Run(context.Background(), append([]string{"root"}, args...)) == nil && slices.Equal(got, want)
	}, quickConfig); err != nil {
		t.Error(err)
	}
}

// **Feature: 004-improvements, Property 16: For all non-empty lists of non-empty
// strings that contain no comma, parsing one occurrence of a list flag holding the
// list joined by commas yields the same values, in the same order, as parsing one
// occurrence per element.**
func TestPropertyListSpellingsAgree(t *testing.T) {
	if err := quick.Check(func(first flagText, rest []flagText) bool {
		var values, repeated []string
		for _, v := range append([]flagText{first}, rest...) {
			s := strings.ReplaceAll(string(v), ",", "")
			if s == "" {
				s = "x"
			}
			values = append(values, s)
			repeated = append(repeated, "--list", s)
		}
		one := bindRepeatable(t, "--list", strings.Join(values, ","))
		many := bindRepeatable(t, repeated...)
		return slices.Equal(one.List, values) && slices.Equal(many.List, values)
	}, quickConfig); err != nil {
		t.Error(err)
	}
}

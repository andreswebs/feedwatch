package command

import (
	"slices"
	"strings"

	cliv3 "github.com/urfave/cli/v3"
)

// verbatimFlag is a repeatable string flag that takes each occurrence as one
// whole value, commas included. The framework's own slice flag splits on commas,
// and its only switch for that belongs to a command rather than a flag, so it
// could not keep --tag a,b splitting beside a flag that must not split.
//
// Read it with cmd.StringSlice, like any other slice flag.
type verbatimFlag = cliv3.FlagBase[[]string, cliv3.NoConfig, verbatimValue]

// verbatimValue is both the framework's ValueCreator and the Value it creates.
// It deliberately does not accept the framework's separator setting, which is
// what makes it independent of the command it is declared on.
type verbatimValue struct {
	dst *[]string
	set bool
}

// Create implements cliv3.ValueCreator.
func (verbatimValue) Create(def []string, dst *[]string, _ cliv3.NoConfig) cliv3.Value {
	*dst = slices.Clone(def)
	return &verbatimValue{dst: dst}
}

// ToString implements cliv3.ValueCreator. It is empty so the framework has no
// value to print: a verbatim flag may carry a credential.
func (verbatimValue) ToString([]string) string { return "" }

// Set implements flag.Value. The first occurrence replaces the default.
func (v *verbatimValue) Set(s string) error {
	if !v.set {
		*v.dst, v.set = nil, true
	}
	*v.dst = append(*v.dst, s)
	return nil
}

// Get implements flag.Getter.
func (v *verbatimValue) Get() any { return *v.dst }

// String implements flag.Value. It is empty for the reason ToString is.
func (*verbatimValue) String() string { return "" }

// separateVerbatimValues rewrites "--flag=value" into "--flag", "value" for each
// verbatim flag in the tree. The framework trims every argument it inspects, so
// the joined spelling would lose the value's trailing whitespace; a value given
// as its own argument is taken as it is. Arguments after "--" are positional and
// are left alone.
func separateVerbatimValues(root *cliv3.Command, args []string) []string {
	names := map[string]bool{}
	collectVerbatimNames(root, names)

	out := make([]string, 0, len(args))
	for i, arg := range args {
		if arg == "--" {
			return append(out, args[i:]...)
		}
		name, value, joined := strings.Cut(arg, "=")
		if joined && names[name] {
			out = append(out, name, value)
			continue
		}
		out = append(out, arg)
	}
	return out
}

func collectVerbatimNames(cmd *cliv3.Command, names map[string]bool) {
	for _, f := range cmd.Flags {
		if _, ok := f.(*verbatimFlag); !ok {
			continue
		}
		for _, n := range f.Names() {
			names["--"+n] = true
		}
	}
	for _, sub := range cmd.Commands {
		collectVerbatimNames(sub, names)
	}
}

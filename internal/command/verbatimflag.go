package command

import (
	"slices"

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

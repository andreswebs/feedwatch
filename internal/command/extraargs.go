package command

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"unicode"

	cliv3 "github.com/urfave/cli/v3"

	"github.com/andreswebs/feedwatch/core"
)

// refuseExtraArgs makes c fail before its action runs when the invocation leaves
// more than accepted arguments over once the declared ones are taken. The
// framework ignores leftovers, so a mistyped invocation would look like a success.
func refuseExtraArgs(c *cliv3.Command, accepted int) {
	action := c.Action
	c.Action = func(ctx context.Context, cmd *cliv3.Command) error {
		if left := cmd.Args().Slice(); len(left) > accepted {
			return unexpectedArgErr(cmd.Name, left[accepted])
		}
		return action(ctx, cmd)
	}
}

func unexpectedArgErr(command, arg string) *core.FeedError {
	message := fmt.Sprintf("unexpected argument %q for %s", arg, command)
	switch {
	case strings.HasPrefix(arg, "-"):
		message += `; write flags before the "-" argument, as in 'feedwatch import --no-validate -'`
	case command == "tags":
		message = fmt.Sprintf("tags takes no arguments, got %q; "+
			"run 'feedwatch list --tag %s' to list the feeds in a lane", arg, arg)
	}
	return &core.FeedError{Category: core.CatUsage, Message: message, Err: core.ErrUsage}
}

// keepArgsAfterDash inserts "--" before the first positional "-". The framework
// stops parsing at a bare "-" and discards everything after it, so without this
// "import - --no-validate" would validate, and nothing could tell that a flag was
// dropped. After "--" the rest arrives as positional arguments, which
// refuseExtraArgs reports.
//
// A "-" can also be the value of a flag, so the flags that take one are looked up
// on the command being invoked.
func keepArgsAfterDash(root *cliv3.Command, args []string) []string {
	cmd := root
	for i := 0; i < len(args); i++ {
		arg := strings.TrimSpace(args[i])
		switch {
		case arg == "-":
			out := append([]string{}, args[:i]...)
			return append(append(out, "--", arg), args[i+1:]...)
		case arg == "--":
			return args
		case !strings.HasPrefix(arg, "-"):
			if sub := cmd.Command(arg); sub != nil && cmd == root {
				cmd = sub
			}
		case !strings.HasPrefix(arg, "--") && !unicode.IsLetter(rune(arg[1])):
			// The framework reads "-1" as the first of the positional arguments.
			return args
		case takesValue(root, arg) || takesValue(cmd, arg):
			i++
		}
	}
	return args
}

// takesValue reports whether arg names a flag of c whose value is the next
// argument.
func takesValue(c *cliv3.Command, arg string) bool {
	name := strings.TrimPrefix(strings.TrimPrefix(arg, "-"), "-")
	for _, f := range c.Flags {
		if slices.Contains(f.Names(), name) {
			d, ok := f.(cliv3.DocGenerationFlag)
			return ok && d.TakesValue()
		}
	}
	return false
}

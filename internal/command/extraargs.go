package command

import (
	"context"
	"fmt"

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
	if command == "tags" {
		message = fmt.Sprintf("tags takes no arguments, got %q; "+
			"run 'feedwatch list --tag %s' to list the feeds in a lane", arg, arg)
	}
	return &core.FeedError{Category: core.CatUsage, Message: message, Err: core.ErrUsage}
}

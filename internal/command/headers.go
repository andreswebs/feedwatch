package command

import (
	"errors"
	"fmt"
	"os"
	"strings"

	cliv3 "github.com/urfave/cli/v3"

	"github.com/andreswebs/feedwatch/core"
)

const (
	flagHeader     = "header"
	flagHostHeader = "host-header"
)

// headerEnv names the variable behind each header flag. The flags do not declare
// it as a framework source, because a set flag would then replace the whole
// variable, while a header flag must replace only the header it names. The schema
// reads the names from here.
var headerEnv = map[string]string{
	flagHeader:     "FEEDWATCH_HEADERS",
	flagHostHeader: "FEEDWATCH_HOST_HEADERS",
}

// headerFlags are verbatim because a header value routinely contains commas.
func headerFlags() []cliv3.Flag {
	return []cliv3.Flag{
		&verbatimFlag{
			Name: flagHeader,
			Usage: "request header sent to every host, as 'Name: Value' (repeatable); also read from " +
				headerEnv[flagHeader] + ", one per line",
		},
		&verbatimFlag{
			Name: flagHostHeader,
			Usage: "request header sent to one host only, as 'host=Name: Value' (repeatable); required for credentials; also read from " +
				headerEnv[flagHostHeader] + ", one per line",
		},
	}
}

// resolveHeaders merges the header flags over the header environment variables.
func resolveHeaders(cmd *cliv3.Command) (core.HeaderSet, error) {
	flags, err := parseHeaderSet(
		"--"+flagHeader, cmd.StringSlice(flagHeader),
		"--"+flagHostHeader, cmd.StringSlice(flagHostHeader))
	if err != nil {
		return core.HeaderSet{}, err
	}
	env, err := parseHeaderSet(
		headerEnv[flagHeader], envLines(headerEnv[flagHeader]),
		headerEnv[flagHostHeader], envLines(headerEnv[flagHostHeader]))
	if err != nil {
		return core.HeaderSet{}, err
	}
	return core.MergeHeaders(flags, env), nil
}

func parseHeaderSet(globalSource string, global []string, hostSource string, host []string) (core.HeaderSet, error) {
	var (
		hs  core.HeaderSet
		err error
	)
	if hs.Global, err = parseEntries(globalSource, global, core.ParseHeader); err != nil {
		return core.HeaderSet{}, err
	}
	if hs.Host, err = parseEntries(hostSource, host, core.ParseHostHeader); err != nil {
		return core.HeaderSet{}, err
	}
	return hs, nil
}

// parseEntries parses each entry of one source. An error says where
// the entry is instead of what it holds, since it may be a credential.
func parseEntries[T any](source string, entries []string, parse func(string) (T, error)) ([]T, error) {
	var out []T
	for i, entry := range entries {
		v, err := parse(entry)
		if err != nil {
			msg := err.Error()
			if fe, ok := errors.AsType[*core.FeedError](err); ok {
				msg = fe.Message
			}
			return nil, &core.FeedError{
				Category: core.CatUsage,
				Message:  fmt.Sprintf("entry %d of %s: %s", i+1, source, msg),
				Err:      core.ErrUsage,
			}
		}
		out = append(out, v)
	}
	return out, nil
}

// envLines returns the non-blank lines of an environment variable.
func envLines(name string) []string {
	var out []string
	for line := range strings.SplitSeq(os.Getenv(name), "\n") {
		if line = strings.TrimSuffix(line, "\r"); strings.TrimSpace(line) != "" {
			out = append(out, line)
		}
	}
	return out
}

package command

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	cliv3 "github.com/urfave/cli/v3"

	"github.com/andreswebs/feedwatch"
	"github.com/andreswebs/feedwatch/core"
)

// ingestCommand registers the ingest subcommand: record a feed document the
// caller supplies against a local feed.
func (d Deps) ingestCommand() *cliv3.Command {
	return &cliv3.Command{
		Name:      "ingest",
		Usage:     "record a feed document from stdin or a file against a local feed",
		ArgsUsage: "FEED",
		Arguments: argsFor(feedwatch.IngestRequest{}),
		Flags: withUsage(flagsFor(feedwatch.IngestRequest{}), "fields",
			"project new items to a subset of item fields (repeatable, or comma-separated), from "+strings.Join(core.ItemFieldNames(), ", ")+"; full item when omitted"),
		Action: d.ingestAction,
	}
}

// ingestAction opens the document, hands it to the library, and renders the
// result. Opening the source is the frontend's job, so an unreadable file (exit
// 74) and a terminal on stdin (exit 64) are reported from here. The request is
// validated first, so a usage error never depends on what the source holds.
func (d Deps) ingestAction(ctx context.Context, cmd *cliv3.Command) error {
	var req feedwatch.IngestRequest
	if err := bind(cmd, &req); err != nil {
		return err
	}
	if err := req.Validate(); err != nil {
		return err
	}
	doc, closeDoc, err := d.ingestSource(req.File)
	if err != nil {
		return err
	}
	defer closeDoc()

	app, err := d.app(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = app.Close() }()

	res, err := app.Ingest(ctx, req, ioErrReader{doc})
	if err != nil {
		return err
	}
	return rendererFrom(ctx).Result(req.Envelope(res))
}

// ingestSource opens the named file, or stdin when file is empty. The returned
// closer is a no-op for stdin.
func (d Deps) ingestSource(file string) (io.Reader, func(), error) {
	if file != "" {
		f, err := os.Open(file) //nolint:gosec // G304: operator-supplied document path, not network/item input
		if err != nil {
			return nil, nil, fmt.Errorf("%w: %w", core.ErrIO, err)
		}
		return f, func() { _ = f.Close() }, nil
	}

	in := d.In
	if in == nil {
		in = os.Stdin
	}
	if isTerminal(in) {
		return nil, nil, &core.FeedError{
			Category: core.CatUsage,
			Message:  "no feed document on standard input",
			Err:      core.ErrUsage,
			Remedy:   "pipe a document to feedwatch ingest, or name one with --file",
		}
	}
	return in, func() {}, nil
}

// isTerminal reports whether r is a character device: a terminal, which would
// wait forever for a document nobody is typing, or the null device, which has
// none. A reader that is not a file is neither.
func isTerminal(r io.Reader) bool {
	f, ok := r.(interface{ Stat() (os.FileInfo, error) })
	if !ok {
		return false
	}
	fi, err := f.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}

// ioErrReader classifies a failure to read the document as an I/O error, which
// the library cannot do for a reader it knows nothing about.
type ioErrReader struct{ r io.Reader }

func (e ioErrReader) Read(p []byte) (int, error) {
	n, err := e.r.Read(p)
	if err != nil && !errors.Is(err, io.EOF) {
		err = fmt.Errorf("%w: %w", core.ErrIO, err)
	}
	return n, err
}

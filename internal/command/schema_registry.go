package command

import (
	"encoding/json"

	"github.com/andreswebs/feedwatch"
	"github.com/andreswebs/feedwatch/internal/jsonschema"
)

// cmdMeta holds the parts of a command's contract that introspection of the
// urfave tree cannot derive: the exit-code table and the output JSON Schema.
// It lives beside the command definitions so schema augments, rather than
// guesses, what the framework does not track.
type cmdMeta struct {
	exitCodes map[string]string
	output    json.RawMessage
}

// registryFor returns the registered metadata for a command, falling back to
// the conventional store-command contract (success or a usage/config error)
// and a permissive object schema for any command without an explicit entry,
// such as one injected by a test.
func registryFor(name string) cmdMeta {
	if m, ok := schemaRegistry[name]; ok {
		return cmdMeta{exitCodes: m.exitCodes, output: m.output}
	}
	return cmdMeta{exitCodes: defaultExitCodes(), output: json.RawMessage(`{"type":"object"}`)}
}

// failureExitCodes is the shared whole-invocation failure table of ADR 0001
// (docs/adr/0001-exit-code-taxonomy.md): the BSD sysexits.h classes feedwatch
// can actually produce from any command. Store I/O is routed through the
// store-unavailable class (69); EX_IOERR (74) is declared by ingest alone, the one
// command that reports an unreadable input file with it.
func failureExitCodes() map[string]string {
	return map[string]string{
		"64": "usage error: the CLI surface was misused (EX_USAGE)",
		"65": "data error: stored schema is newer than this binary supports (EX_DATAERR)",
		"69": "store unavailable: the store could not be opened or reached (EX_UNAVAILABLE)",
		"70": "internal error, a bug (EX_SOFTWARE)",
		"78": "configuration error: invalid configuration (EX_CONFIG)",
	}
}

// defaultExitCodes is the exit-code table shared by every command that either
// fully succeeds (0) or fails as a whole-invocation error in the sysexits.h
// range (ADR 0001).
func defaultExitCodes() map[string]string {
	codes := failureExitCodes()
	codes["0"] = "success"
	return codes
}

// pollExitCodes is the poll table. Codes 2 and 3 are result sub-codes (the
// command completed): 2 when every targeted feed failed, 3 when some did. They
// are not failures. The whole-invocation failure classes of ADR 0001 also apply.
func pollExitCodes() map[string]string {
	codes := failureExitCodes()
	codes["0"] = "all targeted feeds succeeded"
	codes["2"] = "result: all targeted feeds failed (command completed)"
	codes["3"] = "result: some feeds succeeded and some failed (command completed)"
	return codes
}

// checkExitCodes mirrors pollExitCodes for the check command. Codes 2 and 3 are
// result sub-codes (the command completed), not failures.
func checkExitCodes() map[string]string {
	codes := failureExitCodes()
	codes["0"] = "all checked feeds passed (or nothing to check)"
	codes["2"] = "result: all checked feeds failed (command completed)"
	codes["3"] = "result: some feeds passed and some failed (command completed)"
	return codes
}

// ingestExitCodes adds the input failures of ingest: 65 also covers a document
// that is not a feed, and 74 an unreadable source.
func ingestExitCodes() map[string]string {
	codes := failureExitCodes()
	codes["0"] = "document recorded"
	codes["65"] = "data error: the document is not a feed, or the stored schema is newer than this binary supports (EX_DATAERR)"
	codes["74"] = "input/output error: the document could not be read (EX_IOERR)"
	return codes
}

// schemaRegistry maps each command to its exit codes and output JSON Schema.
// The flag and argument halves of a command's contract are introspected from
// the live tree; only these two fields are hand-maintained here.
// schemaRegistry maps each command to its exit codes and output JSON Schema.
// Each output schema is derived at init from the command's Go result struct, so
// the result type is the single source of truth and the schema cannot drift
// from what the command returns. Two outputs are not plain objects: migrate has
// two shapes (oneOf) and export/schema are non-object scalars.
var schemaRegistry = map[string]cmdMeta{
	"migrate":  {exitCodes: defaultExitCodes(), output: jsonschema.OneOf(jsonschema.Reflect(feedwatch.MigrateApplied{}), jsonschema.Reflect(feedwatch.MigrateStatus{}))},
	"poll":     {exitCodes: pollExitCodes(), output: jsonschema.Reflect(feedwatch.PollResult{})},
	"check":    {exitCodes: checkExitCodes(), output: jsonschema.Reflect(feedwatch.CheckResult{})},
	"add":      {exitCodes: defaultExitCodes(), output: jsonschema.Reflect(feedwatch.AddResult{})},
	"list":     {exitCodes: defaultExitCodes(), output: jsonschema.Reflect(feedwatch.ListResult{})},
	"rm":       {exitCodes: defaultExitCodes(), output: jsonschema.Reflect(feedwatch.RmResult{})},
	"enable":   {exitCodes: defaultExitCodes(), output: jsonschema.Reflect(feedwatch.EnableResult{})},
	"disable":  {exitCodes: defaultExitCodes(), output: jsonschema.Reflect(feedwatch.DisableResult{})},
	"tag":      {exitCodes: defaultExitCodes(), output: jsonschema.Reflect(feedwatch.TagResult{})},
	"tags":     {exitCodes: defaultExitCodes(), output: jsonschema.Reflect(feedwatch.TagsResult{})},
	"items":    {exitCodes: defaultExitCodes(), output: jsonschema.Reflect(feedwatch.ItemsResult{})},
	"ingest":   {exitCodes: ingestExitCodes(), output: jsonschema.Reflect(feedwatch.IngestResult{})},
	"prune":    {exitCodes: defaultExitCodes(), output: jsonschema.Reflect(feedwatch.PruneResult{})},
	"discover": {exitCodes: defaultExitCodes(), output: jsonschema.Reflect(feedwatch.DiscoverResult{})},
	"import":   {exitCodes: defaultExitCodes(), output: jsonschema.Reflect(feedwatch.ImportResult{})},
	"export":   {exitCodes: defaultExitCodes(), output: jsonschema.Scalar("string", "OPML 2.0 XML document written to the output file or stdout; not a JSON envelope")},
	// schema stays a described Scalar rather than a reflected projection: the
	// SchemaResult and Schema structs carry a json.RawMessage output_schema field,
	// which the reflector would misrender as an array of bytes, so a reflected
	// oneOf would not describe the envelope cleanly (ADR 0005).
	"schema": {exitCodes: defaultExitCodes(), output: jsonschema.Scalar("object", "a Schema when narrowed to one command, otherwise the SchemaResult envelope: {tool, version, commands, exit_codes, errors, global_flags} atop the schema head")},
}

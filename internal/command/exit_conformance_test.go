package command

import (
	"errors"
	"strconv"
	"testing"

	"github.com/andreswebs/feedwatch/core"
	"github.com/andreswebs/feedwatch/internal/output"
	"github.com/andreswebs/feedwatch/internal/terr"
)

// singleCommandCodes are the failure codes only one command can produce, by the
// name of that command. Every other failure code belongs to every table.
var singleCommandCodes = map[string]string{"74": "ingest"}

// TestExitCodeTablesCoverExitCodeFor is the ADR 0001 conformance guard: every
// whole-invocation failure code that output.ExitCodeFor can return must be
// declared as data in each command's exit-code table. Prose alone is not
// acceptable (ADR 0001), so this test pins the two halves together and fails if
// ExitCodeFor grows a class the registry does not describe.
func TestExitCodeTablesCoverExitCodeFor(t *testing.T) {
	// One representative error per whole-invocation failure class ExitCodeFor
	// can classify, spanning both the sentinels and the FeedError categories.
	failureErrs := []error{
		core.ErrUsage,
		core.ErrSchemaTooNew,
		core.ErrDataInvalid,
		core.ErrIO,
		core.ErrStoreUnavailable,
		core.ErrConfig,
		&core.FeedError{Category: core.CatUsage},
		&core.FeedError{Category: core.CatConfig},
		&core.FeedError{Category: core.CatStore},
		&core.FeedError{Category: core.CatInternal},
		errors.New("unclassified"),
	}

	// Collect the distinct non-zero codes ExitCodeFor actually produces.
	produced := map[string]bool{}
	for _, err := range failureErrs {
		code := output.ExitCodeFor(err)
		if code == 0 {
			t.Errorf("ExitCodeFor(%v) = 0, want a whole-invocation failure code", err)
			continue
		}
		if code >= 1 && code <= 63 {
			t.Errorf("ExitCodeFor(%v) = %d, but 1-63 is reserved for result classes (ADR 0001)", err, code)
		}
		produced[strconv.Itoa(code)] = true
	}

	// Every command's declared table must be a superset of the produced failure
	// codes, less those that only another command produces. defaultExitCodes
	// underlies every command without a table of its own.
	tables := map[string]map[string]string{
		"default": defaultExitCodes(),
		"poll":    pollExitCodes(),
		"check":   checkExitCodes(),
		"ingest":  ingestExitCodes(),
	}
	for name, table := range tables {
		for code := range produced {
			_, declared := table[code]
			if only, ok := singleCommandCodes[code]; ok && only != name {
				if declared {
					t.Errorf("%s table declares %q, which only %s produces", name, code, only)
				}
				continue
			}
			if !declared {
				t.Errorf("%s table missing failure code %q that ExitCodeFor produces: %v", name, code, table)
			}
		}
		if _, ok := table["0"]; !ok {
			t.Errorf("%s table missing success code 0: %v", name, table)
		}
	}

	// The poll and check tables must declare the result sub-codes 2 and 3, which
	// the e2e suite asserts as real exits for the all_failed and partial
	// scenarios.
	for _, name := range []string{"poll", "check"} {
		for _, code := range []string{"2", "3"} {
			if _, ok := tables[name][code]; !ok {
				t.Errorf("%s table missing result sub-code %q: %v", name, code, tables[name])
			}
		}
	}
}

// TestRegisteredCodesDeclaredInTables is the reciprocal of
// TestExitCodeTablesCoverExitCodeFor: every code in terr.All() must map to an
// exit code the command tables declare. The first test proves the tables cover
// what ExitCodeFor produces; this one proves they cover what the error registry
// registers, so the documented error surface and the exit-code tables cannot
// drift apart in either direction (ADR 0001/0002).
func TestRegisteredCodesDeclaredInTables(t *testing.T) {
	registered := terr.All()
	if len(registered) == 0 {
		t.Fatal("terr.All() is empty; the error registry should carry the coded sentinels")
	}

	// defaultExitCodes underlies every command; the other tables only extend it,
	// so a code declared in default is declared everywhere.
	def := defaultExitCodes()
	for _, e := range registered {
		code := strconv.Itoa(e.ExitCode())
		table := def
		if only, ok := singleCommandCodes[code]; ok {
			table = registryFor(only).exitCodes
		}
		if _, ok := table[code]; !ok {
			t.Errorf("registered error %q maps to exit %s, not declared in the command tables: %v", e.Code(), code, table)
		}
	}
}

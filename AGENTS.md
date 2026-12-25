# AGENTS.md

feedwatch is an agent-first Go library for watching RSS and Atom feeds, with a
command-line frontend over it: it fetches, parses, normalizes, stores,
deduplicates, and queries feed content, leaving all content intelligence to the
calling agent. The library is the substance and the CLI is one frontend
([ADR 0007](docs/adr/0007-library-and-frontends.md)).

## Essentials

- Go source lives at the repository root (`go.mod`, `cmd/`, `internal/`). All
  commands run from the project root via `make`.
- After any code change, run `make build`. It is the full quality gate
  (`fmt-check`, `vet`, `lint`, `test`, then compile) and must pass before a task
  is complete. Details: [docs/build.md](docs/build.md).
- Work is driven by tickets in `.tickets/`, managed with the `tk` CLI. Read the
  ticket before starting and record decisions as you go. Details:
  [docs/tickets.md](docs/tickets.md).

## Reference

Load these on demand for the task at hand:

| Topic                                 | File                                         |
| ------------------------------------- | -------------------------------------------- |
| Build targets and the quality gate    | [docs/build.md](docs/build.md)               |
| Ticket workflow and Markdown rules     | [docs/tickets.md](docs/tickets.md)           |
| Design rationale and architecture      | [docs/cli-design.md](docs/cli-design.md)     |
| Functional requirements (EARS)         | [docs/specs/001-initial-implementation/requirements.md](docs/specs/001-initial-implementation/requirements.md) |
| Rate limits, headers, and local feeds (EARS) | [docs/specs/004-improvements/requirements.md](docs/specs/004-improvements/requirements.md) |
| CLI usage reference (commands, flags)  | [docs/usage.md](docs/usage.md)               |
| Embedding the library (public API)     | [docs/library.md](docs/library.md)           |
| Manual QA plan (full CLI surface)      | [docs/specs/001-initial-implementation/manual-qa.md](docs/specs/001-initial-implementation/manual-qa.md)       |
| Manual QA plan (rate limits, headers, local feeds) | [docs/specs/004-improvements/manual-qa.md](docs/specs/004-improvements/manual-qa.md) |
| Implementation learnings, newest last  | [docs/specs/learnings.md](docs/specs/learnings.md)       |

When you solve a non-obvious problem or make a design decision during a ticket,
append it to [docs/specs/learnings.md](docs/specs/learnings.md) under that ticket's heading.

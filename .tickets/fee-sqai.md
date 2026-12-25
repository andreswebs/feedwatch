---
id: fee-sqai
status: closed
deps: [fee-ep6c, fee-p843, fee-d6ob, fee-h5f4, fee-vkex, fee-eauz, fee-0c00, fee-1plo]
links: []
created: 2026-12-25T02:45:31Z
type: task
priority: 2
assignee: Andre Silva
parent: fee-0jfd
tags: [gate, improvements]
---
# gate: execute the 004 manual QA plan

Owner gate, not for an unattended agent: run the manual QA plan for the 004 improvements by hand on a native binary and record the execution report.

## Design

**Owner gate.** This ticket carries no `implementation` tag on purpose: it
needs a person, and an unattended run must stop here and hand over. Part of
epic `fee-0jfd`; first of the two gates that close it. Depends on `fee-ep6c`,
and on the seven fixes approved on 2026-12-25, which amend the plan. `fee-ep6c`
writes the plan this gate executes and adds the fixture-server
endpoints it needs.

The automated suites prove the contract through the command boundary. This
gate proves the release on a real binary, a real terminal, and a real
network, where things the harness fakes (the clock, standard input as a
terminal, process listings, an actual throttling host) are real.

## Steps

1. Build a native binary with `make build`.
2. Follow
   [docs/specs/004-improvements/manual-qa.md](docs/specs/004-improvements/manual-qa.md)
   module by module, against the fixture server it names.
3. Fill in the execution report template at the end of the plan: one result
   per case, with the binary version and date.
4. For every failed case, file a ticket under `fee-0jfd` with the
   `implementation` tag, make this ticket depend on it, and re-run the case
   when it closes.

## Gotchas

- Do not run the plan against a store you care about; each module starts from
  an empty store.
- A case whose expected output no longer matches because the plan is wrong,
  not the binary, is fixed in the plan and noted in the report.

## Acceptance Criteria

- Every case of the plan has a recorded result, and the execution report is
  saved beside the plan in `docs/specs/004-improvements/`.
- No case is failing or skipped without a linked ticket or a written reason.
- The close note states the binary version and the date of the run.

## Notes

**2026-12-25T19:27:10Z**

Plan executed on 2026-12-25 by an agent, at the owner's request, on a native
binary `v0.0.8-31-gf9660e6-dirty` (the uncommitted change was table formatting in
the plan). All 42 cases pass, no defects, nothing skipped. Report:
`docs/specs/004-improvements/qa-report.md`. Left open for the owner to review the
report and close.

**2026-12-25T19:44:51Z**

Closed by the owner's decision on 2026-12-25, on the strength of the recorded run: binary `v0.0.8-31-gf9660e6-dirty`, 42 of 42 cases passing. The raw rendering of nested values under `--format text`, seen during the run, is older than this release and is filed as `fee-0y8l`.

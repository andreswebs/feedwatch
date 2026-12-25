# Execution Report: feedwatch Rate Limits, Headers, and Local Feeds

Results of running [manual-qa.md](manual-qa.md).

## Summary

- **Result:** all 42 cases pass (22 P0, 19 P1, 1 P2). None was skipped or
  blocked, and no defect was found.
- **Date:** 2026-12-25.
- **Binary:** `v0.0.8-31-gf9660e6-dirty`, from `make build`. The only uncommitted
  change was table formatting in the test plan.
- **Platform:** macOS 27.3 on arm64, Go 1.27.5.
- **Executed by:** an AI coding agent, at the owner's request. A script ran the
  plan's steps as written, and the expected results were asserted on stdout,
  stderr, exit codes, and the fixture server's request log. No person repeated the
  steps by hand.

## Entry and Exit Criteria

- [x] `make build` passes.
- [x] `feedwatch migrate --status` reports `"store_schema_version":4`.
- [x] The fixture server answers on both host names.
- [x] All P0 and P1 cases executed, with every P0 case passing.
- [x] No open defect in which a header value is printed, stored, or sent to a host
      it was not meant for.

## Results

The exit codes are those the steps print, in order.

| Test Case         | Priority | Result | Exit Code                      | Defect ID | Notes                                                                                    |
| ----------------- | -------- | ------ | ------------------------------ | --------- | ---------------------------------------------------------------------------------------- |
| TC-RATELIMIT-001  | P0       | Pass   | 3                              |           |                                                                                          |
| TC-RATELIMIT-002  | P0       | Pass   | 0                              |           |                                                                                          |
| TC-RATELIMIT-003  | P0       | Pass   | 2                              |           |                                                                                          |
| TC-RATELIMIT-004  | P0       | Pass   | 0                              |           |                                                                                          |
| TC-RATELIMIT-005  | P0       | Pass   | not printed                    |           |                                                                                          |
| TC-RATELIMIT-006  | P1       | Pass   | not printed                    |           |                                                                                          |
| TC-RATELIMIT-007  | P1       | Pass   | not printed                    |           |                                                                                          |
| TC-RATELIMIT-008  | P1       | Pass   | not printed                    |           | First poll 1.03 s with two requests, second 0.03 s with one.                             |
| TC-RATELIMIT-009  | P2       | Pass   | not printed                    |           |                                                                                          |
| TC-RATELIMIT-010  | P1       | Pass   | 2                              |           |                                                                                          |
| TC-RATELIMIT-011  | P1       | Pass   | not printed                    |           |                                                                                          |
| TC-SETTINGS-001   | P0       | Pass   | not printed                    |           | Requests counted per command: 1, 2, 1.                                                   |
| TC-SETTINGS-002   | P0       | Pass   | 78, 78, 78, 78                 |           |                                                                                          |
| TC-SETTINGS-003   | P1       | Pass   | not printed                    |           |                                                                                          |
| TC-SETTINGS-004   | P1       | Pass   | not printed                    |           |                                                                                          |
| TC-SETTINGS-005   | P1       | Pass   | 78, 78, 64, 0                  |           |                                                                                          |
| TC-SITE-001       | P1       | Pass   | not printed                    |           | 4.03 s.                                                                                  |
| TC-SITE-002       | P1       | Pass   | not printed                    |           | 0.03 s.                                                                                  |
| TC-HEADERS-001    | P0       | Pass   | 64, 0                          |           |                                                                                          |
| TC-HEADERS-002    | P0       | Pass   | 2, 2                           |           |                                                                                          |
| TC-HEADERS-003    | P0       | Pass   | not printed                    |           |                                                                                          |
| TC-HEADERS-004    | P0       | Pass   | 64, 64, 64, 64, 64, 64, 64, 64 |           |                                                                                          |
| TC-HEADERS-005    | P0       | Pass   | not printed                    |           | The write-ahead files beside the store were searched too.                                |
| TC-HEADERS-006    | P1       | Pass   | not printed                    |           |                                                                                          |
| TC-FLAGVALUES-001 | P0       | Pass   | not printed                    |           |                                                                                          |
| TC-FLAGVALUES-002 | P0       | Pass   | not printed                    |           |                                                                                          |
| TC-FLAGVALUES-003 | P1       | Pass   | 64, 64                         |           |                                                                                          |
| TC-FLAGVALUES-004 | P1       | Pass   | not printed                    |           |                                                                                          |
| TC-ARGS-001       | P0       | Pass   | 64, 64, 64, 64, 64, 64         |           |                                                                                          |
| TC-ARGS-002       | P0       | Pass   | 64, 0                          |           |                                                                                          |
| TC-HINT-001       | P1       | Pass   | not printed                    |           |                                                                                          |
| TC-UA-001         | P1       | Pass   | not printed                    |           |                                                                                          |
| TC-INGEST-001     | P0       | Pass   | not printed                    |           |                                                                                          |
| TC-INGEST-002     | P0       | Pass   | 64, 64, 64, 64, 65, 74         |           | The terminal check ran in a pseudo-terminal and exited 64 at once.                       |
| TC-INGEST-003     | P1       | Pass   | not printed                    |           |                                                                                          |
| TC-LOCAL-001      | P0       | Pass   | 64, 64                         |           |                                                                                          |
| TC-LOCAL-002      | P1       | Pass   | 0                              |           |                                                                                          |
| TC-LOCAL-003      | P1       | Pass   | not printed                    |           | The steps do not print exit codes, so the commands were run again to confirm 0 for each. |
| TC-OPML-LOCAL-001 | P0       | Pass   | not printed                    |           |                                                                                          |
| TC-OPML-LOCAL-002 | P0       | Pass   | not printed                    |           |                                                                                          |
| TC-OPML-LOCAL-003 | P1       | Pass   | 0                              |           |                                                                                          |
| TC-MIGRATE-001    | P0       | Pass   | 65                             |           | Old binary built from the `v0.0.8` tag.                                                  |

## Additional Checks

These go beyond the plan. Each one behaved as the requirements state.

- A redirect within one host keeps that host's credential.
- A redirect to another host and back sends the credential to its own host only,
  and not to the host in between.
- A feed on another host that redirects to the credential's host receives the
  credential there, since headers follow the destination of each request.

## Limits of This Run

Every request went to the fixture server on the loopback interface. No real
publisher was contacted, so how a live site throttles was not observed. The plan
puts that out of scope.

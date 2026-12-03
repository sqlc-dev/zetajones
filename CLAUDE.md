# Claude Development Guide

## Next Steps

To find the next parser test case to work on (files closest to fully passing
first), run from the repository root:

```bash
go run ./cmd/next-test
```

This prints the case's SQL, the expected parse tree, and overall progress.

## Running Tests

Always run parser tests with a 60 second timeout:

```bash
go test ./... -timeout 60s
```

The tests are fast. If a test times out, it almost certainly indicates an
infinite loop in the parser.

## Checking for Newly Passing Cases

**IMPORTANT:** After implementing parser/dump changes, ALWAYS run check-parse
to update metadata files:

```bash
go test ./parser -check-parse -v 2>&1 | grep "PARSE PASSES NOW"
```

This command:

1. Runs all cases listed in `parse_todo` in the metadata files
2. Automatically removes now-passing cases from `parse_todo`
3. Reports which cases now pass

**You must run this after every change to parser, lexer, ast, or dump code**,
then commit the updated `.metadata.json` files along with your code changes.

## Test Structure

`parser/testdata/*.test` files are vendored unmodified from
[google/googlesql](https://github.com/google/googlesql) release 2026.12.1
(`googlesql/parser/testdata/`). Each file contains cases separated by `==`
lines; each case has the SQL input, the expected parse tree (or `ERROR:`
message), and the expected unparse output, separated by `--` lines. See
`internal/testfile` for the format parser.

Each `<name>.metadata.json` sidecar (ours, not vendored) tracks:

- `parse_todo` — cases whose output doesn't match yet. Keys are `case_N` for
  ordinary cases and `case_N.alt_K` for the K-th expansion of an alternation
  case (`{{a|b}}` groups; see below).
- `alternations` — alternation cases the harness cannot confidently expand and
  therefore skips entirely (currently none; kept for safety). Expandable
  alternation cases are tracked per-expansion in `parse_todo` instead.
- `skip` — reason string to skip the whole file

A `.test` file with no sidecar passes completely.

## Spanner Corpus

`parser/testdata/spanner/` holds golden cases generated (not vendored) from the
GoogleSQL examples in Cloud Spanner's docs: the reference pages
(docs.cloud.google.com/spanner/docs/reference/standard-sql/) at the top level
and the guide pages under `guides/` (page list in `cmd/spanner-corpus/pages.go`).
The parser tests run them alongside the vendored files, as subtests named
`spanner/<page>`, with the same `parse_todo` sidecars.

- `<page>.test` — examples the reference parser accepts (statement, script
  or expression mode), with its output as the golden tree.
- `<page>.spanner.sql` — Spanner-only syntax the reference parser rejects
  (e.g. `GRANT ... TO ROLE`, change streams, `CREATE PROTO BUNDLE`,
  `vector_length`), which zetajones parses under `SPANNER_DDL` (see Spanner
  Extensions below). No golden output; `TestSpannerOnlySyntax` checks that
  every statement parses with `SPANNER_DDL` and is rejected without it.
- `<page>.rejected.sql` — rejected examples not yet triaged. Classify each by
  id in `cmd/spanner-corpus/triage.txt` as `spanner`, `typo` (broken in the
  docs) or `fragment`, then regenerate; this file should not exist after.

Grammar templates, partial clauses, bare graph patterns and examples marked
`-- Error:` are dropped automatically (see `fragmentReason`; `-v` lists
them), as are PostgreSQL tabs and query-result comments.

Regenerate (pages are cached in `.spanner-docs/`; `-refresh` re-downloads),
then re-record the todos, since regeneration renumbers cases and drops the
sidecars:

```bash
go run ./cmd/spanner-corpus
go test ./parser -check-parse
```

After bumping the reference release when the docs are unreachable,
`go run ./cmd/spanner-corpus -regolden` re-runs the new reference over the
statements already in the generated files (no download) and moves any
Spanner-only statement it now accepts into the golden cases; drop that
statement's `triage.txt` entry, then run check-parse as above.

`go run ./cmd/spanner-corpus -discover` lists guide pages with GoogleSQL
examples that `pages.go` does not include yet. Do not hand-edit generated
files; change `cmd/spanner-corpus` instead.

## Spanner Extensions

`SPANNER_DDL` is a zetajones-only feature (not a GoogleSQL LanguageFeature,
not in `MAXIMUM`) gating the Spanner syntax in `*.spanner.sql`. It also makes
ROLE and PLACEMENT generic entity types and SYNONYM a generic sub-entity type.
Parsing lives in `parser/spanner.go` (plus small hooks in `parser.go`), the
new nodes in `ast/spanner.go`, and their debug strings in
`internal/dump/spanner.go`. Reuse a reference node whenever the Spanner syntax
has a GoogleSQL equivalent, and check its shape against the reference output
for that equivalent spelling (e.g. `, OPTIONS (...)` after `PRIMARY KEY` vs
the reference's `OPTIONS (...)` without the comma).

Expected trees for this syntax are hand-written in
`parser/testdata/extensions/spanner/*.test` (same format; run by `TestParser`
as `extensions/...`). There is no reference output, so draft a tree with
`go run ./cmd/debug-parse -features MAXIMUM,+SPANNER_LEGACY_DDL,+TTL,+CREATE_LOCALITY_GROUP,+SPANNER_DDL "<sql>"`,
review it node by node, and include a case showing the error without
`SPANNER_DDL`. When a Spanner example becomes reference syntax (a new feature
flag or release), move it to the generated corpus instead.

## Alternation Groups

Cases whose SQL or option lines contain `{{a|b|c}}` groups expand into the
cartesian product of the groups' alternatives (last group varies fastest),
matching file_based_test_driver. `internal/testfile` substitutes each
combination and matches it to its expected parse tree by the driver's
`ALTERNATION GROUP` label; each expansion runs as its own sub-test
(`case_N/alt_K`) with independent `parse_todo` tracking. Byte offsets in an
expansion's expected tree are relative to that expansion's substituted SQL.
Regenerate per-expansion todos the same way as ordinary cases, with
`go test ./parser -check-parse` (it re-triages every expansion, harvesting
ones that now pass and recording ones that still fail).

## Important Rules

- **NEVER modify `.test` files** — they are vendored golden files from the
  reference implementation. If output doesn't match, fix the Go code. (The
  hand-written `parser/testdata/extensions/` files are the exception; see
  Spanner Extensions.)
- **NEVER hand-edit expected output into metadata** — metadata only marks
  what is not implemented yet.
- The dump format must match ZetaSQL's `ASTNode::DebugString`
  (googlesql/parser/parse_tree.cc) byte-for-byte, including the summarized
  source text (see `GetSummaryString` in googlesql/common/utf_util.cc, ported
  in `internal/dump`).
- Parse error output must match ZetaSQL's error format:
  `Syntax error: <message> [at line:col]` plus the source line and a caret.
- When porting logic or tables (keywords, precedence) from googlesql source,
  keep the attribution note in the file header. GoogleSQL is Apache 2.0.

## Reference Implementation

The grammar and AST are defined in
[google/googlesql](https://github.com/google/googlesql):

- `googlesql/parser/parse_tree.h` — AST node definitions and details
- `googlesql/parser/parse_tree.cc` — `SingleNodeDebugString` per-node output
- `googlesql/parser/keywords.cc` — keyword and reserved word tables
- `googlesql/parser/*.tm` / grammar files — syntax reference

For new test queries, golden output comes from the prebuilt reference binary
(pinned in `internal/refparse/refparse.go`, must match the vendored testdata
release):

```bash
go run ./cmd/regenerate-parse -sql "select 1 + 2"
```

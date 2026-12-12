# Session intake verification

See [WORKERS.md](WORKERS.md) for cutover and retention.

- `internal/transcript/transcript_test.go` checks Claude and Codex JSONL, redaction, external results and fork boundaries.
- `internal/cli/e2e_test.go` runs the CLI against a test server.
- `internal/server/session_wiki_test.go` exercises gzip receipts, retries, source publication, analysis and cutover with a temporary store and fake runner.
- `make check` runs Go and Codex packaging checks. Run `make build` and `KIOKU_TEST_BINARY="$PWD/bin/kioku" python3 -m unittest discover -s plugin/tests` for the Claude plugin.

Before deployment, verify real Claude Code local and Cloud and Codex with an isolated project. Read a synthetic document, change a decision, compact, then disable. Check cursor progression and absence of uploads after disable. Generate manually, verify the session and document sources, analysis links, Views and temporary file cleanup. An offline test cannot confirm provider behavior.

# Submit source material

## Capture in Claude Code

PostToolUse adds sources from eligible tools to the queue of the selected writable project. It does not store the body in the queue. Eligible calls include WebFetch, successful Artifact reads and publishes, reads of GitHub Issues and PRs, read-only MCP tools, and MCP tools that create or update a resource. A write is recorded as a `created:` source that keeps only the identifiers and URLs from its result; capture reads the resource back with a read tool on the same server and never repeats the write. The parent does not register sources or launch capture manually. Check local state with `kioku status`. If the user wants immediate submission, tell them when capture will next be triggered.

Stop and SessionEnd check the selected project. SessionStart checks all registered projects. If there is at least one queued item and no valid lock, the hook launches capture. Stop and SessionStart report launch failures and failed items. SessionEnd does not notify. The lock is released when all rows have results, or expires after 30 minutes.

Capture follows the launch instructions and reads and writes only in the temporary directory. For public HTTPS, `capture fetch` allows up to nine HTTPS redirects on the same host, 20 MiB, and 30 seconds. Fetching a GitHub blob through a raw URL is an exception. The original URL remains the blob URL. Read authenticated originals through connectors permitted for the snapshot. If not permitted, report the source as unsaved and do not broaden permissions.

The first stdout line is the actual path. HTML is converted to Markdown and saved as `.md`. Other formats are left byte-for-byte unchanged. After `fetched_at:` and a valid `last_modified:`, HTML output includes `title:` on one line if a nonempty candidate of up to 300 characters exists. Prefer `<title>`, falling back to the first `<h1>` if it meets the conditions. Read the file in full and use this metadata in the submission frontmatter.

Report exactly one result per row: `accepted` (HTTP 202 confirmed), `unsaved` (retrieval or submission failed, or HTTP 202 was unconfirmed), or `skipped` (not a document or no identifiable original HTTPS URL). Give a reason for unsaved and skipped. Do not retry in the same capture session. Unsaved items and items with no result can be attempted up to twice in total across sessions. Confirm acceptance from the source_url in `capture.log` or `claude logs <id>`. Registration or launch does not mean acceptance or Wiki generation. For requests not to save, follow [SKILL.md](../SKILL.md).

## Markdown without an original URL

In local mode, use `kioku -n NAMESPACE put file:///PATH`, replacing the path placeholder with the file's absolute path. Frontmatter is optional. If present, use `kioku:local` for source_url. The CLI uses the file's mtime for the submitted updated_at without changing the original.
In remote mode, write `source_url: kioku:local` in the frontmatter. MCP uses the receive time as updated_at. See [remote.md](remote.md) for the procedure.
Show the user the full local key returned. Submitting modified content produces a different key. Use the original key to delete the old material.

## Common retrieval rules

The user's own Claude reads the original through connectors or the CLI (command-line tool).
Local files and text supplied by the user are also usable. The server does not retrieve source material.

1. Read the entire original and convert it to Markdown. Preserve headings, lists, tables, and code without summarizing.
   Go beyond search results and previews. Read all subsequent pages and child items.
   Retrieve attachments that are part of the source. A link alone does not count as retrieving content.
   Do not browse unrelated links.
   List the pages, sheets, images, and attachments, and compare their count and scope with the extraction.
   Arrange all conversations, comments, and reviews in chronological order with authors and timestamps.
2. Before adding a title or frontmatter, verify the actual document using the title and body of the original.
   Do not treat JavaScript loading screens, bot checks, or cookie-consent walls as the body.
   Also reject sign-in screens, 404s, permission errors, and pages showing only a title.
   Check the body even if the HTTP response status is 200.
   If you cannot retrieve the document or full text, try another method, including browser automation if available.
   If you cannot fill the gaps, do not submit. Report the missing scope and that it was not saved. The size limit is handled below.
3. For sources with an original URL, put a single block of submission frontmatter at the very top of the file.
   Write each of these five YAML keys once.
   Set `source_url` to the URL of the original and `title` to the title verified from the original.
   Set `fetched_at` to the fetch time and `version` to the version identifier or last update time.
   Set `updated_at` to the original's last update time as verified in step 4.
   If there is no version, use the fetch time as `version`. Include a time zone on timestamps.
   The server requires `source_url` and `updated_at`.
   Keep the original frontmatter in a fenced code block in the body. Do not mix its keys into the submission frontmatter.
   List the scope and reasons for exclusions, gaps, or truncation at the start of the body, immediately after the frontmatter.
   After those notes, put the title heading, then the original timestamps in a list, then the original text.
   A note about a gap does not excuse incomplete retrieval.
4. **Get the timestamps for each original from its metadata.**
   Use metadata from the source's API or interface even if the body has no dates.
   Write the last update time as `updated_at` in frontmatter.
   In the body, list the creation time, the times of state changes, and the state at each of those times.
   Examples of state changes include merging, closing, publishing, approval, release, and a decision.
   For a PR, use `createdAt`, `updatedAt`, `mergedAt`, `closedAt`, and `state`.
   For Notion, use the creation and last update times. For Slack, use each message's timestamp and the final reply's timestamp.
   Always include `updated_at`. If the original has no update-time metadata, as with some external web pages, use the fetch time as `updated_at` and note this at the start of the body.
   Use RFC 3339 timestamps with explicit offsets, such as `+09:00` or `Z` (UTC).
   If another timestamp cannot be determined, mark it unknown rather than omitting it. Include the time zone for timestamps.
   Do not rely on frontmatter `version` alone. The Wiki uses `updated_at` and the timestamps in the body to determine when and in what order facts occurred.
5. Use the `.md` extension and UTF-8 encoding.
   If a validation check below fails, do not submit and report it as unsaved. For sources with no public original URL, follow the local-source procedure above.
   Do not invent or alter substitute URLs, or publish an original just to obtain a URL.

```markdown
---
source_url: "https://example.com/docs/design"
title: "Design document"
fetched_at: "2026-11-08T10:00:00+09:00"
version: "2026-11-07T18:00:00+09:00"
updated_at: "2026-11-07T18:00:00+09:00"
---
# Design document

- Created: 2026-11-01T09:00:00+09:00
- Status: Approved (2026-11-07T18:00:00+09:00)

Full original text
```

Use `source_url` as the key for replacing or deleting the same material.
The sender declares the original URL. The server creates local keys. The server does not verify that the submitted text matches the original.

## Check before submitting

Check each source against these requirements. If a requirement cannot be met, do not submit and report it as unsaved.

- If there is an original URL, it must use HTTPS, have a host, and be at most 4,096 bytes.
  It must not include user information (username or password), tabs, or newlines. It may require sign-in. Distinguish validation as an identifier from restrictions on retrieving it.
- The submission text must be valid UTF-8 and contain no NUL characters.
  Verify that the original body contains more than whitespace, a title, or an error message.
  Validate the frontmatter with a YAML parser and check for duplicates. For a source with an original URL, verify that all five keys have values.
  For a source with an original URL, `updated_at` must be an RFC 3339 timestamp with an explicit offset.
  For file submissions, write `source_url` and `updated_at` only in frontmatter, not as submission arguments.
  Use the top-level `source_url` argument only for deletion.
- In both modes, the server re-encodes requests with Go's `encoding/json`.
  The JSON request limit is 1 MiB (1,048,576 bytes).
  For a conservative estimate, add the UTF-8 byte counts of `content` and `name`.
  Include frontmatter and notes in `content`. Increase the count for characters in each value as follows.
  Add five bytes per `<`, `>`, `&`, double quote `"`, backslash, or U+0000–U+001F character.
  Add three bytes per U+2028 or U+2029 character (Unicode line and paragraph separators).
  Add 1,024 bytes for the request structure and keep the total below 900 KiB (921,600 bytes).
  At 900 KiB or above, truncate the end of the body at a character or paragraph boundary. Note the scope and reason at the start of the body.
  Keep the title and original structure, then remeasure with the note included. Do not split a submission into several requests for the same URL.
  If you cannot measure and confirm that it is below the limit, do not submit.

## Examples by source

Follow the common retrieval rules for sources not listed here too.

- **GitHub files**: In a capture session, use the snapshot's `https://github.com/O/R/blob/REF/PATH` as `source_url` and run the command line exactly as given in the capture prompt. The CLI converts the URL to the corresponding raw URL for retrieval.
  If REF is a SHA, use it as `version`. If REF is a branch, use REF as `version` and note in the body that the SHA is not pinned. Do not mark it unsaved solely because the SHA is not pinned.
  In other environments, resolve the commit SHA and read that revision. Use the `blob` URL containing the SHA as `source_url` and the SHA as `version`. You can use `gh api 'repos/O/R/contents/PATH?ref=SHA' -H 'Accept: application/vnd.github.raw+json'`.
- **GitHub Issues**: Include the title, body, and all comments.
  For example, `gh issue view N --repo O/R --json title,body,author,createdAt,updatedAt,url,comments`.
- **GitHub pull requests (PRs)**: Include the title, body, all comments, and all reviews.
  For example, `gh pr view N --repo O/R --json title,body,author,createdAt,updatedAt,url,comments,reviews,changedFiles`.
  In a capture session, read the diff with `gh pr diff N --repo O/R` and check the changed-file list with `gh pr view N --repo O/R --json files`.
  In other environments, read every page of changed files with `gh api --paginate repos/O/R/pulls/N/files`.
  Compare the file count with `changedFiles`. In a capture session, if `gh pr view --json files` hits its limit and files are missing, note the missing count in the body and put the document. In other environments, if some remain missing after trying to fill the gaps, report the missing count and that the document was not saved.
  Do not use gh api in a capture session. Retrieve and save the body and conversation with `gh pr view` and note in the document that inline comments were not retrieved.
  In other environments, read inline comments using `gh api --paginate repos/O/R/pulls/N/comments` and include the file and line.
  For outdated inline comments, include the original line and revision. Include the changed-file list, but do not submit the diff.
  Also check the number of comments and reviews for Issues and PRs. Fill gaps by paging only outside capture sessions. In a capture session, note what could not be retrieved in the body.
- **Google Docs**: Use the connector to read all tabs and nested tabs. Preserve the tab names and bodies.
- **Slack**: Read the parent message and all thread replies. Follow reply links back to the parent thread as well.
  Use the thread permalink as `source_url`.
- **Notion**: Read page child blocks recursively and use the last update time for `version` and `updated_at`.
  Read embedded and inline databases (`child_database` and linked views) as well.
  Respect the view's filters and sort order, and retrieve every page of applicable rows and relevant properties.
  Do not stop at the title or browse an entire out-of-scope database or its relations.
  If you cannot retrieve the view conditions or rows, follow the common rules to fill gaps. If you cannot fill them, report that the material was not saved.
- **PDFs, images, and attachments**: Compare the list of all pages, images, and attachments against the extraction.
  Transcribe readable text in images and retain page numbers and attachment names. Note anything unreadable.
- **Spreadsheets**: List every sheet and read the data in all relevant sheets.
  State whether you used values or formulas, and include both when needed.
  Keep sheet names and row and column headings. List excluded sheets and reasons at the start of the body.
- **Public web pages**: Read the page body, excluding navigation and ads.
  In a Claude Code capture session, use the `capture fetch` command listed for each row and read the file from the first stdout line inside the temporary directory.
  In other environments with a shell, retrieve the original using, for example, `curl -fsSL -- 'https://example.com/page'`.
  Do not use WebFetch because it returns a model summary. Verify that any other retrieval tool returns the full text.
  If you only have a loading screen, summary, or excerpt, try another method under the common rules.

## Sharing scope and submission

In Claude Code local mode, use PostToolUse registration and follow the local Markdown and do-not-save procedures in [SKILL.md](../SKILL.md).
In other environments, submit when you consult or create an important document, or confirm one that changes the conclusion.
Stay within the scope the user authorized. Exclude confidential material, other teams' material, and anything the user asked not to save.
If the destination is unclear, confirm it before submitting. Honor restrictions on automatic submission such as `auto_put:false`.
Do not submit summaries of operations, event IDs, or records of failed retrieval as separate material.
Do not save credentials or secret parts of signed URLs. Do not submit the same version of a document twice in one conversation.
Do not submit copy edits, routine command output, or rereads of the generated Wiki.

In remote mode, prepare the body and submit via MCP (Model Context Protocol) as described in [remote.md](remote.md).
In a Claude Code capture session, use the temporary directory from the prompt. The CLI removes it when all results are in.
In local mode outside Claude Code, run `mktemp -d` as a standalone Bash invocation to create a temporary directory.
Write the returned absolute path literally, without shell variables or `$(...)`.
Write the source Markdown there and submit it with `kioku -n "$NAMESPACE" put PATH`.
`kioku` means the CLI path from [SKILL.md](../SKILL.md), and `PATH` means the absolute path of the `.md` file.
Write the actual absolute path as `PATH`. Do not store receipt status locally.
In Claude Code local mode, the CLI saves the conversation's selection in a state file.
The state file expires 30 days after the last write.
The hook writes the state file only for automatic selection by trigger words.
Check receipt status on the server.
Verify the command succeeded, then tell the user Kioku accepted the file.
The CLI submits multiple files one at a time. If one fails midway, distinguish accepted files from unsaved files.

When asked to remove material, use `kioku -n "$NAMESPACE" delete SOURCE`.
For `SOURCE`, use the captured source, original HTTPS URL, or complete local key. A tool: or created: source that has not been accepted is only removed from the queue. An HTTPS URL is removed from the queue and a deletion request is sent to the server.
In the next generation, the server removes the source page and references.

## Failures and freshness

With read-only credentials, do not run put or delete.
If you cannot read the original, ask the user for the full text and the original URL, if there is one.
When permissions are insufficient or you are offline, report that it was not saved. Do not switch accounts or projects.
Do not run status or version in a capture session. If HTTP 202 is not confirmed, report unsaved with a reason. Do not retry in the same capture session.
If acceptance of `put file:` is unclear, you may rerun the same command without modifying the body. If acceptance of `put PATH` is unclear, do not automatically resend. Check the server inbox through `kioku -n "$NAMESPACE" status`.
An item missing from the inbox may not have been accepted or may already have been used for generation. If you cannot tell, report that acceptance is unknown.

The server does not refetch changed originals. For an update, Claude rereads the full text and submits it again.
When a submission uses the same `source_url`, the server replaces an item not yet taken for generation.
Items currently being used for generation are retained, and the new item is used in the next generation.
The server does not compare versions. It uses the last accepted content, even if an older version overwrites a newer one.

A file put is accepted into the inbox without waiting for Wiki generation. A queued state in the queue means it has not yet been accepted.
The Wiki updates automatically about 10 seconds after the last put, or with `kioku -n "$NAMESPACE" generate --wait` when the user requests immediate generation.
`generate --wait` pulls after generation completes. Acceptance alone does not mean the Wiki was generated.

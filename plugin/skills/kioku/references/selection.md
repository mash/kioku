# Project selection and retrieval

## Responsibilities

The skill manages the selection in the conversation and decides when to pull.
The CLI chooses the storage path and creates the directory and `.kioku/config`.
Binding means that the CLI writes the server and namespace to `.kioku/config`, linking the directory to one project.
The CLI records the mapping between projects and storage paths in `~/.config/kioku/projects.json`.
The skill reads projects.json only. Do not write the configuration or its entries by hand.
In this document, `kioku` refers to the CLI path defined in [SKILL.md](../SKILL.md).
Start commands with that path, without a variable assignment or `cd` prefix.

`SERVER` is the server. The default is `https://kioku.magicians.ee`.
Only when using a non-default server, add `--server "$SERVER"` before the subcommand (after `kioku`) in this skill and its references.
`NAMESPACE` is the project name in the form `organization/project`.
`P` is the absolute storage path chosen by the CLI. After retrieval, find it in the `path` field in projects.json.
Target all project operations with `-n "$NAMESPACE"`. Do not pass the namespace as a positional argument.
If the user specifies a storage path, use `kioku -C DIR -n "$NAMESPACE" pull`.
`-C` requires an existing directory. If the directory does not exist, ask the user to prepare it.
If DIR is already bound to a different server or namespace, the CLI stops without overwriting the configuration.
Use `-C DIR -n "$NAMESPACE"` for later operations in that explicitly chosen directory as well.
If the CLI warns that another path is registered, tell the user which path it is. Do not change it yourself.
Without `-n`, the CLI uses `.kioku/config` in cwd (the working directory) or `-C DIR`.

## Confirm the project

To select the account's General, use the namespace of the entry with `"general": true` from `kioku project list` for the signed-in account, or from the connector's `projects_list`. Do not identify it by slug or display name.

In Claude Code or Codex with the local plugin, respect the saved CLI selection. Use the existing hook selection if present. Otherwise choose the explicit namespace first, then an unambiguous match by trigger, repository or description, then the account’s General. Authenticate as below and run `kioku -n "$NAMESPACE" session select`. Read the resulting Wiki entry and open relevant pages. Report the selection and actual retrieval status. Do not reselect after resume, fork or compaction. To switch an active selection on explicit user request, use `kioku -n NAMESPACE session select` on the same server and account. Initial selection includes the first message unless uploads were disabled. Selection alone never resumes sharing. Only after explicit user permission to share future records with the selected project, run `kioku session enable`. Reselecting the same project keeps the upload cursor. After a switch, only later messages are eligible. Earlier uploads remain in their original project. If switching fails and the previous selection is wrong, disable uploads immediately.

## Confirm descriptions and create projects

For an existing project, suggest a description with `--description "Description"` after confirmation. Do not stop while waiting for approval of the description. For project creation and in other environments, follow the steps below.

When creating a project or its projects.json entry has no description or an empty description, draft one. Do not draft one for a projects.json entry with `"general": true`.
Use the project name, conversation, and readable Wiki to write a short description that identifies the project.
Show the draft to the user and pass it to the CLI with `--description "$DESCRIPTION"` after they confirm or revise it.
`DESCRIPTION` is the text the user confirmed. If the user does not reply, do not write the description.
If an existing project's Wiki is not local yet, do the normal pull and read it before drafting.
If several entries lack descriptions, show the drafts together for confirmation.

When creating a project, pass the user's conversation language as a BCP 47 tag (e.g. `ja` or `en-GB`) with `--wiki-language`.
For a creation request, confirm the description, then run:

```sh
kioku -n "$NAMESPACE" project create --description "$DESCRIPTION" --wiki-language "$WIKI_LANGUAGE"
```

After creation, proceed with normal retrieval. Save an existing project's description at the next pull.

```sh
kioku -n "$NAMESPACE" pull --description "$DESCRIPTION"
```

To accept an invitation, use `kioku project join --description "$DESCRIPTION" INVITE_URL`.
Join binds the current working directory. Tell the user that path before running it.
Do not pass `-n` to join.

## Choose an account

Use the CLI's default selection for a named project. The CLI uses `--account` for one command, then falls back to the organization mapping in `org-accounts.json` if the flag is absent. Project entries never select a login. If the configured account is missing, report that and ask the user to sign in. Never substitute another login on the basis of shared membership. If no organization mapping applies and several accounts are signed in, the CLI checks project membership. It selects a unique match.

If the CLI asks for an account or more than one General appears, ask the user which account to use. Show the candidate addresses and include IDs for duplicate addresses. Never infer the account from the order or domain. After confirmation, add `--account EMAIL_OR_ID` before the command to both `whoami` and `session select` or `pull`. For example, use `kioku --account user@example.com -n "$NAMESPACE" session select`. Do not edit the registry. Start a new session to change an existing session's account.

To add a login, have the human run `kioku login` again. This keeps other logins. With multiple logins, `whoami`, `project list` and `org list` without `-n` or `--account` return arrays with account_id and email. If a saved login is missing, expired or denied, report it and wait for the user. Do not retry with a different account or switch to connector login.

## Authenticate before retrieval

Run `kioku -n "$NAMESPACE" whoami`.
The CLI prepares the storage path and checks that the existing binding matches the chosen project.
If the binding does not match, stop and confirm the intended storage path with the user.
If a server call fails with a connection or DNS error before mode selection is complete, return to mode selection in [SKILL.md](../SKILL.md). After mode selection, report the failure.
For membership permission errors, follow “If retrieval fails.”
The CLI prefers the selected human login. Otherwise, it uses agent credentials in the bound directory.
Use the `whoami` response to choose an authentication method in this order.

1. If `whoami` succeeds with a human identity, use those credentials even if `cli_login_code` is available.
2. If there is no human login but a valid agent credential and a matching configuration, retrieve using that credential.
3. If there is no valid credential and `CLAUDE_CODE_REMOTE_SESSION_ID` is set, use connector login. The same applies in Cloud when only `CLAUDE_CODE_REMOTE=true` is set and no valid credential is available. Follow [connector.md](connector.md) for agent authentication and pull.
4. If there is no valid credential and this is a local terminal, ask the human to log in with `!` and wait. Fill in the CLI path, NAMESPACE, and SERVER, and quote only values that require quoting. For example, `! /abs/path/to/kioku -n acme/platform login`. A browser is required for `kioku login`, so Claude must not run it. Do not ask the user to copy credential files. If the prompt does not support `!`, use connector login in [connector.md](connector.md). After human login, follow “Retrieve all projects after human login.”

- If the user asks for connector login while a human login exists, explain that logout ends the human session. Run `kioku -n "$NAMESPACE" logout` only with their consent, then start the authentication sequence again.
- If `agent login` fails with `a human login exists` and `whoami` returns an authentication error, other human logins may still be valid. Get consent before logging out a specific account. Connector login requires that no human logins remain for that server.
- If the agent credential expired, the CLI returns an error containing `run kioku agent login` without calling the server. Get a new code and repeat `agent login`. No logout is needed.

## Retrieve the Wiki

After choosing the project and confirming authentication, run pull and wait for it to finish.
If the connector procedure or the post-login retrieval of all projects already retrieved it, do not pull again.

1. Run `kioku -n "$NAMESPACE" pull`. Set the Bash tool timeout to `600000` ms. For a confirmed description, use `kioku -n "$NAMESPACE" pull --description "$DESCRIPTION"`.
2. The CLI adds an entry to projects.json and reflects the listing's `general` flag. Read `path` as P, then use grep and file tools to read `P/wiki/index.md` and the necessary pages.
3. If the entry does not have `"general": true` and has no description, follow “Confirm descriptions and create projects.”

If only the write to projects.json fails, the CLI exits with code 0 and a warning.
Report the retrieval result and warning separately. The next successful pull adds the entry.
If the JSON is broken, the CLI reports the filename and stops. Do not work around it by recreating the file.

After that, pull only on request, to save a confirmed description, or when the task requires fresh content.
Publishing and retrieval update files in sequence, so old and new content can coexist.
`wiki/` mirrors the server. The next pull may overwrite local edits.
Record corrections in the conversation with the speaker and reason.

### If retrieval fails

- If the CLI is missing from the CLI path, return to mode selection in SKILL.md. After `/reload-plugins`, also explain how to restore local mode in a new session.
- If the first pull after selection fails with a connection or DNS error, return to mode selection. Look for Kioku MCP only for `https://kioku.magicians.ee`. For a different server do not switch modes. Report the local error and stop.
- If the remote mode call fails as well and `P/wiki/` exists, read it as an outdated copy. Tell the user that the local copy is not current. Do not retry under a different project or account.
- For authentication or permission errors, or when a second or later pull fails, retain and read any existing copy. Tell the user that it is not current. If no copy exists, follow the login sequence above. If valid credentials still lack permission, report the error and stop.

## Retrieve all projects after human login

After human login succeeds, the skill follows the steps below.
Pull the selected project first to bind the session. Do not change this binding during later pulls.

## Without the plugin (Codex and similar clients)

Use `kioku` from PATH as the command name.
Follow the same procedure above for selection, authentication, retrieval, and reading projects.json.
Keep SERVER, NAMESPACE, P, and selection in the conversation.

## Scope of shared records

Record only to projects where the user has authorized sharing ordinary work.
Honor requests not to save and any user restrictions. Do not submit with read-only credentials.
Do not bypass permission errors by switching accounts or projects.

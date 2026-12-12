# Authenticate the CLI through a connector and retrieve the Wiki

In local mode, use the confirmed `SERVER` (server) and `NAMESPACE` (project name in organization/project form).
The CLI chooses the storage path. Follow the `-C` procedure in [selection.md](selection.md) only if the user explicitly specifies a storage path.
Check whether Kioku's `cli_login_code` is available. In Claude Code Cloud, search deferred tools with `+kioku`. If the plugin MCP server is unauthenticated, check the connected Claude.ai Kioku connector for the same server before asking the user to sign in.
Choose the namespace according to [selection.md](selection.md). Only on the first attempt, if there is no human login and the target is unclear, find the account's General namespace in the `"general": true` entry from `projects_list`.
In this document, `kioku` refers to the CLI path defined in [SKILL.md](../SKILL.md).
Start commands with that path, without a variable assignment prefix.

## Authentication and pull

For connection or DNS errors, follow “If retrieval fails” in [selection.md](selection.md).
Follow the same failure procedure for membership errors. Do not change the project or account.

1. Verify that the tool's server matches SERVER. If the CLI reports a binding mismatch, stop. Do not overwrite the configuration or switch accounts to work around it.
2. Run `kioku -n "$NAMESPACE" whoami`. Reuse the immediately preceding result if you just ran the same command. Run it again after logout. Check the exit code and the **`agent_id`** in the JSON. If the identity is human, use the existing credentials. Skip the code exchange and go to step 5. If the human asks for connector login, get their consent to log out as described in [selection.md](selection.md), then restart this procedure. If the project is configured and a valid agent identity is confirmed, use the existing credential.
3. If `whoami` fails with an authentication error, obtain a code.
   Pass `project: NAMESPACE` to `cli_login_code`. The default role is `write` for session uploads. For reference-only use explicitly pass `role: read`.
   Do not elevate a read credential for automatic recording.
4. **Immediately** pass the tool's code as `CODE` in the CLI command below. It is valid for 60 seconds and can only be used once. Do not do other research between these steps.

   ```sh
   kioku -n "$NAMESPACE" agent login CODE
   kioku -n "$NAMESPACE" whoami
   ```

   If `agent login` fails with `a human login exists`, follow [selection.md](selection.md).
   The CLI sends NAMESPACE during the exchange and stops if the server returns a different namespace.
   Check that the namespace in the login result matches the intended project.
   Verify that the follow-up `whoami` contains `agent_id`.
   The CLI stores the configuration and a 24-hour agent credential.
   Do not echo, save, or report the code. Do not read credential files.
   The CLI manages the agent token.
5. After confirming authentication, pull using “Retrieve the Wiki” in [selection.md](selection.md). Run `kioku -n "$NAMESPACE" pull`. Use a Bash timeout of `600000` ms and wait for completion.

   The CLI adds an entry to projects.json. Read its `path` as the absolute storage path P.
   If there is no description, follow “Confirm descriptions and create projects” in selection.md.
   Read `P/wiki/index.md` and relevant pages with grep and file tools.
   This is the initial pull for the conversation. Do not repeat it by returning to project selection.

## Revoked or unavailable credentials

- If the code expired or was already used, obtain a new one and retry once. If the agent credential expired or was revoked (the error includes `run kioku agent login`), get a new code and repeat `agent login`. No logout is needed. If the same failure persists, report it and stop.
- If `cli_login_code` is unavailable and there is no valid agent credential, explain how to connect to `/mcp` on the same SERVER. Do not ask for pasted credential files or tokens.
- Do not work around membership errors by switching projects or accounts. With read credentials, do not write, and report that the material was not saved. Get a write code for the selected project only if the human explicitly asks for write access.
- After pull failure, do not call the local copy current. After updating the credential, you may explicitly run a normal pull.

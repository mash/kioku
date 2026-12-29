package cli

import (
	"flag"
	"fmt"
	"io"
)

func printHelp(out io.Writer, help string) error {
	_, err := io.WriteString(out, help)
	return err
}

func newFlagSet(name string, out io.Writer) *flag.FlagSet {
	f := flag.NewFlagSet(name, flag.ContinueOnError)
	f.SetOutput(out)
	return f
}

func usageError(command string) error {
	return fmt.Errorf("usage: %s", command)
}

const commandHelp = `kioku — shared project context

Global flags (before command): -n ORG/PROJECT; -C DIRECTORY; --server ORIGIN; --account EMAIL_OR_ID
  -n selects a projects.json path or ~/.local/share/kioku/projects/ORG/PROJECT.
  It creates the directory; use pull first to bind an existing project.
  -C with -n binds the specified directory to that namespace on pull.
  project set with -n updates the remote project without binding a directory.
  Without -n, commands use cwd (or -C) .kioku/config; create requires -n.
  Command flags must precede positional arguments.
  -n cannot be combined with project join.

  version                             Show client build information
  session select                      Select and read the wiki entry
  session disable                     Pause uploads for this session
  session enable                      Resume from now on for the selected project
  session list                        List local projects and trigger words
  session hook [--event EVENT] --prompts DIR     Handle Claude Code hook JSON on stdin
  agent login CODE | list|revoke      Manage project-scoped agent credentials
  account status|sessions|revoke-session|revoke-all|unlink|delete
  login [--provider google|github]      Browser login
  logout | whoami
  org create SLUG | org list
  project create [--description TEXT] [--wiki-language TAG]          Create and bind the selected directory
    --wiki-language TAG uses a BCP 47 language tag and defaults to en when omitted.
  project set --wiki-language TAG             Set the Wiki language
  project join [--description TEXT] INVITE_URL       Join and bind cwd (or -C)
  project triggers [WORD...]                  Replace trigger words
  project list                                List participating projects
  project share list
  project share invite [EMAIL]                 Single-use invite; expires in 7 days
  project share transfer --yes EMAIL_OR_ID     Transfer project ownership
  org transfer --yes ORG EMAIL_OR_ID    Transfer organization ownership
  org add-owner --yes ORG EMAIL_OR_ID   Add an organization co-owner
  project share remove EMAIL_OR_ID
  view list|show|set         Inspect and update View settings
  generate [--rewrite] [--wait]         Generate Wiki (--rewrite rewrites all non-source pages; --wait also pulls)
  pull [--description TEXT]           Bind on first pull; fetch one project
  status | open                     Show project and Wiki status
  project usage | project audit
  project delete --yes                         Delete project and cloud objects
  job status|wait JOB_ID

The first accepted upload schedules generation in 1 hour. Each later batch is due
12 hours after its first upload. Further uploads do not postpone generation.
Check next_generate_at in status for the scheduled time.
Use generate --wait to generate immediately and pull the completed wiki.
Stop uploads filtered session text to the selected project, including prior history
on first use. Sharing follows project settings. Run session disable to stop future
uploads. Only run session enable with explicit permission. It skips all pending
history and requires a selected project and a complete transcript boundary.
Use session enable without global flags. It keeps the original sender and project.
Selecting the same project keeps the upload position. Selecting another
project on the same server and account shares only messages after the switch.
Exceeding 64 MiB of Wiki content discards pending input.
The selected directory's .kioku/config selects server and namespace; no parent search.
Namespace directory selection resolves server from --server, KIOKU_SERVER, then the default.
The CLI maintains ~/.config/kioku/projects.json; --description updates its entry.
A different existing path stays in projects.json; the CLI prints it to stderr.
First authentication to a non-default server requires approval in a terminal.
Default server: https://kioku.magicians.ee
wiki/ lives in the selected directory; transfer metadata lives in .kioku/.
Run login again to add an account on the same server. Logins live in ~/.config/kioku/auth.
With multiple logins, whoami, project list and org list show all accounts unless
you pass -n or --account. Other server-wide commands require an account choice.
Project commands use --account, then ~/.config/kioku/org-accounts.json
(server origin -> organization -> email or ID). Otherwise pull selects the
sole member or asks for --account. To select a login for one command, run
kioku --account EMAIL_OR_ID -n ORG/PROJECT pull in a new session.
Logout removes only the selected account. Stop uses the session's original account.
Connector agent credentials are stored per project in ~/.config/kioku/agents.
With CLAUDE_CODE_SESSION_ID or CODEX_THREAD_ID, successful pull/create/join remember selection in
${XDG_STATE_HOME:-~/.local/state}/kioku/sessions/SID.json; no source acceptance ledger.
State keeps server, namespace, mode, path, optional account_id, and optional last_pull_at/last_pull_result.
Hooks write selection only on trigger auto-selection; background pull only updates
the same selection. Failed create/join do not write state. Failed pull
updates the last pull only for the same server, namespace, and path.
session select also records a failed pull when the local copy exists.
State expires 30 days after file mtime; every write refreshes mtime.
`

const viewHelp = `Usage: kioku [-n ORG/PROJECT] view COMMAND

  list                          List project Views and generation status
  show SLUG                     Show the saved settings and last result
  set --prompt-file FILE SLUG    Save a UTF-8 prompt as the project owner

Use generate --wait to run the project pipeline and see each View's result.
`

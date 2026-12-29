# Kioku automatic context

When working on a project linked to Kioku, read the `kioku` skill first. If trigger words match exactly one project, the Claude Code hook selects it, provides the local Wiki entry, and starts a background pull. If the hook lists candidates, follow its `session select` instructions. The local Wiki may be outdated while the pull runs. Start at the entry and read the relevant pages.

Follow the [kioku skill](../skills/kioku/SKILL.md) for session sharing and requests not to save. For work spanning several stages, read the recorded progress and evidence.

Follow the skill's selection procedure to identify the project and confirm sharing permission. URLs and quotes may help with selection. If no project can be determined unambiguously, use the account's General. Honor requests not to save and the team's sharing boundaries. Stop sends filtered conversation and tool text to the selected project. Run `kioku session disable` before reading restricted material. Only with explicit user permission to resume sharing with the selected project, run `kioku session enable`. This shares only subsequent records and does not grant new access to the source.

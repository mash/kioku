# Account administration

These commands use a human login. With multiple logins, specify the user before the command, for example `kioku --account user@example.com account status`. Use the Kioku user ID if two logins share an email address. Agent credentials cannot call them. Sensitive mutations revalidate the current identity with the OAuth provider and confirm that the login session still exists inside the transaction. If an older login has no identity proof, sign in again.

```bash
kioku account status
kioku account sessions
kioku account revoke-session SESSION_ID
kioku account revoke-all --yes
kioku account unlink --yes github
kioku project share transfer --yes ACCOUNT_ID_OR_EMAIL
kioku org transfer --yes ORGANIZATION ACCOUNT_ID_OR_EMAIL
kioku org add-owner --yes ORGANIZATION ACCOUNT_ID_OR_EMAIL
kioku account delete --yes
```

Session listings contain opaque revocation IDs, expiry and provider names, not bearer tokens or provider credentials. `revoke-all` invalidates all of the account's current sessions, outstanding bound login flows, and all its delegated agent credentials. It does not prevent a later legitimate OAuth sign-in.

`unlink` removes a login identity, revokes sessions issued through that provider and revokes all delegated agent credentials. The last login identity cannot be removed. To unlink a provider, sign in through another linked provider first.

A project owner can transfer ownership to another project member and remain a member. An organization owner can add a co-owner or transfer ownership to an existing organization or project member. General does not allow project ownership transfer. An organization that contains General allows adding a co-owner, but not transferring ownership. Organization owners do not gain access to projects they have not joined.

Account deletion requires explicit confirmation. Before deleting your account, delete other projects in your personal organization and transfer or delete any other projects you own. Resolve ownership of other nonempty organizations as well. Deletion removes General, its content, the personal organization and any empty organizations the account owns alone. Kioku reserves the user slug for 90 days after deletion. Kioku also removes the profile, identities and memberships, revokes sessions and agents, and removes unused invitations the account created. Historical source attribution and audit references remain. Shared project content stays in place.

There is no unauthenticated recovery endpoint or account-merge shortcut. If all linked provider accounts are lost, recovery needs an operator to verify ownership outside the service before a separate administrative migration. No endpoint permits account recovery based solely on an unverified email address.

## Project source authorization policy

The selected project's sharing settings apply to all session inputs. The CLI uses a signed-in member or a project write credential to submit filtered conversation and tool text. A connector can issue a CLI login code with write access by default. Choose read explicitly for reference only. MCP does not submit content directly.

Extraction reads temporary session files. Members see published sources and analysis. Kioku checks source URL format and fetch timestamps but cannot verify that text came from the identified document or that the sender can share it. A more recent fetch can replace a document with partial text. Use `kioku session disable` before sensitive work. This pauses uploads and leaves earlier receipts in place. With explicit permission, `kioku session enable` resumes sharing only subsequent records with the selected project.

GitHub and Google OAuth authorize login only. Kioku relies on captured tool results for documents and does not request source-access credentials. Managed attempts exchange temporary files through provider APIs. See [retention and access](WORKERS.md).

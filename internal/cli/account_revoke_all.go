package cli

func (a *App) accountRevokeAll(args []string) error {
	if len(args) != 2 || args[1] != "--yes" {
		return messageError("usage.revoke_all", messageArgs{"Command": "kioku account revoke-all --yes"})
	}
	return a.accountRequest("POST", "/api/account/revoke-all", nil, true)
}

package cli

func (a *App) accountDelete(args []string) error {
	if len(args) != 2 || args[1] != "--yes" {
		return usageError("kioku account delete --yes")
	}
	return a.accountRequest("DELETE", "/api/account", map[string]string{"confirm": "delete-account"}, true)
}

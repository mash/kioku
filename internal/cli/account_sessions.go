package cli

func (a *App) accountSessions(args []string) error {
	if len(args) != 1 {
		return messageError("account.unexpected_args", nil)
	}
	return a.accountRequest("GET", "/api/account", nil, false)
}

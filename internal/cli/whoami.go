package cli

func (a *App) whoami() error {
	if len(a.accounts) > 1 {
		return a.aggregateAccounts("/api/me")
	}
	var v any
	if _, err := a.request("GET", "/api/me", nil, &v); err != nil {
		return err
	}
	return a.print(v)
}

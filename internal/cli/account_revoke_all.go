package cli

import "fmt"

func (a *App) accountRevokeAll(args []string) error {
	if len(args) != 2 || args[1] != "--yes" {
		return fmt.Errorf("usage: %s (also revokes agent credentials)", "kioku account revoke-all --yes")
	}
	return a.accountRequest("POST", "/api/account/revoke-all", nil, true)
}

package cli

// Seed the pre-multi-account format for existing CLI compatibility tests.
func (a *App) saveCredentials() error {
	return a.updateLogins(func(c *credentials) error {
		c.Token = a.Config.Token
		return nil
	})
}

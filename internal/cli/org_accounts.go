package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Only the user's local settings may choose a login for an organization.
// Neither the checkout nor a project shared with another account can set it.
func (a *App) orgAccount(namespace string) (string, error) {
	org, _, ok := strings.Cut(namespace, "/")
	if !ok {
		return "", nil
	}
	path := filepath.Join(filepath.Dir(a.AuthDir), "org-accounts.json")
	data, err := readRegular(path)
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var rules map[string]map[string]string
	if err := decodeJSON(data, &rules); err != nil {
		return "", fmt.Errorf("%s: %w", path, err)
	}
	name, configured := rules[a.Config.Server][org]
	if configured && strings.TrimSpace(name) == "" {
		return "", fmt.Errorf("%s: empty account for %s", path, org)
	}
	return name, nil
}

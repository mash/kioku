package cli

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
)

type humanLogin struct {
	ID    string `json:"id"`
	Email string `json:"email"`
	Token string `json:"token"`
}

func legacyLogin(accounts []humanLogin) bool {
	return len(accounts) == 1 && accounts[0].ID == ""
}

type credentials struct {
	Server   string       `json:"server"`
	Token    string       `json:"token,omitempty"` // Single login written by v0.6.1 and earlier.
	Accounts []humanLogin `json:"accounts,omitempty"`
}

func (a *App) credentialPath() string {
	return filepath.Join(a.AuthDir, hashText(a.Config.Server)+".json")
}

func (a *App) decodeCredentials(b []byte) (credentials, error) {
	if b == nil {
		return credentials{Server: a.Config.Server}, nil
	}
	var c credentials
	if err := decodeJSON(b, &c); err != nil {
		return c, err
	}
	if c.Server != a.Config.Server {
		return c, errors.New("credential origin mismatch")
	}
	ids := map[string]bool{}
	for _, login := range c.Accounts {
		if c.Token != "" || !safeID(login.ID) || ids[login.ID] || login.Token == "" {
			return c, errors.New("invalid human credentials")
		}
		ids[login.ID] = true
	}
	return c, nil
}

func (a *App) humanLogins() ([]humanLogin, error) {
	if info, err := os.Lstat(a.AuthDir); err == nil && !info.IsDir() {
		return nil, errors.New("authentication directory must be a real directory")
	} else if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	b, err := readRegular(a.credentialPath())
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	c, err := a.decodeCredentials(b)
	if err != nil {
		return nil, err
	}
	if c.Token != "" {
		return []humanLogin{{Token: c.Token}}, nil
	}
	return c.Accounts, nil
}

// The browser provider's address may differ from the linked Kioku account.
func (a *App) identify() (humanLogin, int, error) {
	var me struct{ ID, Email string }
	status, err := a.request("GET", "/api/me", nil, &me)
	if err == nil && !safeID(me.ID) {
		err = errors.New("invalid account identity")
	}
	return humanLogin{ID: me.ID, Email: me.Email, Token: a.Config.Token}, status, err
}

func (a *App) updateLogins(change func(*credentials) error) error {
	if a.kind == credentialAgent {
		return errors.New("agent credentials cannot update human login state")
	}
	if a.AuthDir == "" {
		return errors.New("authentication directory is required")
	}
	return updateLockedFile(a.credentialPath(), func(b []byte) ([]byte, bool, error) {
		c, err := a.decodeCredentials(b)
		if err != nil {
			return nil, false, err
		}
		if err := change(&c); err != nil {
			return nil, false, err
		}
		data, err := json.Marshal(c)
		return data, true, err
	})
}

func (a *App) storeLogin(login humanLogin) error {
	// Resolve the old login only on upgrade, outside the file lock.
	accounts, err := a.humanLogins()
	if err != nil {
		return err
	}
	var old humanLogin
	if legacyLogin(accounts) {
		var status int
		old, status, err = a.asHuman(accounts[0]).identify()
		if err != nil && status != 401 {
			return err
		}
	}
	return a.updateLogins(func(c *credentials) error {
		if c.Token != "" {
			if c.Token != old.Token {
				return errors.New("login changed during upgrade; retry login")
			}
			if old.ID != "" {
				c.Accounts = append(c.Accounts, old)
			}
			c.Token = ""
		}
		for i, saved := range c.Accounts {
			if saved.ID == login.ID {
				c.Accounts[i] = login
				return nil
			}
		}
		c.Accounts = append(c.Accounts, login)
		return nil
	})
}

// A concurrent login may already have refreshed the same account.
func (a *App) removeLogin() error {
	return a.updateLogins(func(c *credentials) error {
		if c.Token == a.Config.Token {
			c.Token = ""
		}
		c.Accounts = slices.DeleteFunc(c.Accounts, func(login humanLogin) bool {
			return login.Token == a.Config.Token
		})
		return nil
	})
}

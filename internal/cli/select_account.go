package cli

import (
	"errors"
	"fmt"
	"strings"

	"github.com/mash/kioku/internal/model"
)

type accountError struct{ error }

func accountChoiceError(accounts []humanLogin, message string) error {
	var choices []string
	for _, c := range accounts {
		choices = append(choices, fmt.Sprintf("%s (id: %s)", c.Email, c.ID))
	}
	return &accountError{fmt.Errorf("%s; pass --account EMAIL_OR_ID: %s", message, strings.Join(choices, ", "))}
}

func (a *App) useHuman(c humanLogin) {
	a.accountID, a.Config.Token, a.kind = c.ID, c.Token, credentialHuman
}

func (a *App) selectCommandAccount(cmd []string) error {
	// Never infer a server-wide mutation's identity from an untrusted cwd.
	if a.projectNamespace != "" || a.accountName != "" {
		return a.selectCredential(cmd[0] == "logout")
	}
	sub := ""
	if len(cmd) > 1 {
		sub = cmd[1]
	}
	aggregate := cmd[0] == "whoami" || sub == "list" && (cmd[0] == "org" || cmd[0] == "project")
	serverWide := aggregate || cmd[0] == "account" || cmd[0] == "org" || cmd[0] == "logout" || cmd[0] == "project" && sub == "join"
	if !serverWide {
		return a.selectCredential(false)
	}
	accounts, err := a.humanLogins()
	if err != nil {
		return err
	}
	switch len(accounts) {
	case 0:
		return a.selectAgent(cmd[0] == "logout")
	case 1:
		a.useHuman(accounts[0])
	default:
		if !aggregate {
			return accountChoiceError(accounts, "multiple accounts are logged in")
		}
		a.accounts = accounts
	}
	return nil
}

func (a *App) selectCredential(allowExpiredAgent bool) error {
	if err := a.loadCredentials(); err != nil {
		return err
	}
	if a.kind == credentialHuman {
		return nil
	}
	return a.selectAgent(allowExpiredAgent)
}

func (a *App) selectAgent(allowExpiredAgent bool) error {
	if err := a.loadAgentCredentials(allowExpiredAgent); err != nil {
		return err
	}
	if a.AgentToken != "" {
		a.kind = credentialAgent
	}
	return nil
}

func (a *App) loadCredentials() error {
	accounts, err := a.humanLogins()
	if err != nil {
		return err
	}
	if a.accountName != "" {
		return a.selectNamedAccount(accounts, a.accountName)
	}
	return a.selectProjectAccount(accounts)
}

func (a *App) selectNamedAccount(accounts []humanLogin, name string) error {
	if len(accounts) == 1 && accounts[0].ID == "" {
		client := *a
		client.useHuman(accounts[0])
		var err error
		accounts[0], _, err = client.identify()
		if err != nil {
			return &accountError{err}
		}
	}
	login, err := namedAccount(accounts, name)
	if err != nil {
		return err
	}
	a.useHuman(login)
	return nil
}

func namedAccount(accounts []humanLogin, name string) (humanLogin, error) {
	var matches []humanLogin
	for _, c := range accounts {
		if c.ID == name || strings.EqualFold(c.Email, name) {
			matches = append(matches, c)
		}
	}
	if len(matches) == 0 {
		return humanLogin{}, &accountError{fmt.Errorf("account %q is not logged in; run kioku login for that account", name)}
	}
	if len(matches) > 1 {
		return humanLogin{}, accountChoiceError(matches, "ambiguous email; select by id")
	}
	return matches[0], nil
}

func (a *App) selectProjectAccount(accounts []humanLogin) error {
	ns := a.Config.Namespace
	if a.projectNamespace != "" {
		ns = a.projectNamespace
	}
	name, err := a.orgAccount(ns)
	if err != nil {
		return &accountError{err}
	}
	if name != "" {
		return a.selectNamedAccount(accounts, name)
	}
	if len(accounts) == 0 {
		return nil
	}
	if ns != "" && accounts[0].ID != "" && !a.creating {
		p, err := readProjects(a.projectsPath())
		if err != nil {
			return err
		}
		if i := p.find(a.Config.Server, ns); i >= 0 && p.Projects[i].AccountID != "" {
			id := p.Projects[i].AccountID
			for _, c := range accounts {
				if c.ID == id {
					a.useHuman(c)
					return nil
				}
			}
			return &accountError{fmt.Errorf("account %s for %s is logged out; log in again or use --account EMAIL_OR_ID to pull", id, ns)}
		}
	}
	if len(accounts) == 1 {
		a.useHuman(accounts[0])
		return nil
	}
	if ns == "" || a.creating {
		return accountChoiceError(accounts, "multiple accounts are logged in")
	}
	// Probe membership only for a project that has no saved account. A failed
	// lookup cannot establish that the remaining match is unique.
	var matches []humanLogin
	for _, c := range accounts {
		client := *a
		client.useHuman(c)
		list, err := client.fetchProjectList()
		if err != nil {
			return &accountError{fmt.Errorf("cannot check membership for %s: %w; use --account EMAIL_OR_ID", c.ID, err)}
		}
		for _, p := range list {
			if p.Namespace == ns {
				matches = append(matches, c)
				break
			}
		}
	}
	switch len(matches) {
	case 0:
		return &accountError{fmt.Errorf("project %s not found, or none of the logged-in accounts are members", ns)}
	case 1:
		a.useHuman(matches[0])
		return nil
	default:
		return accountChoiceError(matches, "multiple accounts can use "+ns)
	}
}

// Server-wide reads retain the original output shape for one login.
func (a *App) aggregateAccounts(path string) error {
	rows := []map[string]any{}
	var projects []model.ProjectEntry
	for _, c := range a.accounts {
		client := *a
		client.useHuman(c)
		var entries []map[string]any
		switch path {
		case "/api/projects":
			list, err := client.fetchProjectList()
			if err != nil {
				return fmt.Errorf("account %s: %w", c.ID, err)
			}
			projects = append(projects, list...)
			entries = projectRows(list)
		case "/api/me":
			var me map[string]any
			if _, err := client.request("GET", path, nil, &me); err != nil {
				return fmt.Errorf("account %s: %w", c.ID, err)
			}
			entries = []map[string]any{me}
		default:
			if _, err := client.request("GET", path, nil, &entries); err != nil {
				return fmt.Errorf("account %s: %w", c.ID, err)
			}
		}
		for _, row := range entries {
			if row == nil {
				return errors.New("invalid account response")
			}
			row["account_id"], row["email"] = c.ID, c.Email
			rows = append(rows, row)
		}
	}
	if path == "/api/projects" {
		if err := a.projectEntryResult(a.updateGeneralFlags(projects), "the next project list will refresh the General flag"); err != nil {
			return err
		}
	}
	return a.print(rows)
}

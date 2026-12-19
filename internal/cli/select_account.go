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
	a.accountProjects = nil
	a.accountID, a.Config.Token, a.kind = c.ID, c.Token, credentialHuman
}

func (a App) asHuman(login humanLogin) *App {
	a.useHuman(login)
	return &a
}

func (a *App) selectCommandAccount(cmd, sub string) error {
	// Never infer a server-wide mutation's identity from an untrusted cwd.
	aggregate := cmd == "whoami" || sub == "list" && (cmd == "org" || cmd == "project")
	serverWide := aggregate || cmd == "account" || cmd == "org" || cmd == "logout" || cmd == "project" && sub == "join"
	if !serverWide || a.projectNamespace != "" || a.accountName != "" {
		return a.selectCredential(cmd == "logout")
	}
	accounts, err := a.humanLogins()
	if err != nil {
		return err
	}
	switch len(accounts) {
	case 0:
		return a.selectAgent(cmd == "logout")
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
	if err := a.loadCredentials(true); err != nil {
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

// Triggers resolve only local information. Interactive commands may also
// identify a legacy login or check membership on the server.
func (a *App) loadCredentials(allowLookup bool) error {
	accounts, err := a.humanLogins()
	if err != nil {
		return err
	}
	ns := a.targetNamespace()
	name := a.accountName
	if name == "" {
		name, err = a.orgAccount(ns)
		if err != nil {
			return &accountError{err}
		}
	}
	switch {
	case name != "":
		if !allowLookup && legacyLogin(accounts) {
			return errors.New("legacy login requires account lookup")
		}
		return a.selectNamedAccount(accounts, name)
	case len(accounts) == 0:
		return nil
	case len(accounts) == 1:
		a.useHuman(accounts[0])
		return nil
	case !allowLookup || ns == "" || a.creating:
		return accountChoiceError(accounts, "multiple accounts are logged in")
	default:
		return a.selectByMembership(accounts, ns)
	}
}

func (a *App) selectNamedAccount(accounts []humanLogin, name string) error {
	if legacyLogin(accounts) {
		login, _, err := a.asHuman(accounts[0]).identify()
		if err != nil {
			return &accountError{err}
		}
		accounts[0] = login
	}
	var matches []humanLogin
	for _, c := range accounts {
		if c.ID == name || strings.EqualFold(c.Email, name) {
			matches = append(matches, c)
		}
	}
	if len(matches) == 0 {
		return &accountError{fmt.Errorf("account %q is not logged in; run kioku login for that account", name)}
	}
	if len(matches) > 1 {
		return accountChoiceError(matches, "ambiguous email; select by id")
	}
	a.useHuman(matches[0])
	return nil
}

func (a *App) selectByMembership(accounts []humanLogin, ns string) error {
	var selected []model.ProjectEntry
	// A failed lookup cannot establish that the remaining match is unique.
	var matches []humanLogin
	for _, c := range accounts {
		list, err := a.asHuman(c).fetchProjectList()
		if err != nil {
			return &accountError{fmt.Errorf("cannot check membership for %s: %w; use --account EMAIL_OR_ID", c.ID, err)}
		}
		if findProject(list, ns) != nil {
			matches = append(matches, c)
			selected = list
		}
	}
	switch len(matches) {
	case 0:
		return &accountError{fmt.Errorf("project %s not found, or none of the logged-in accounts are members", ns)}
	case 1:
		a.useHuman(matches[0])
		a.accountProjects = selected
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
		client := a.asHuman(c)
		var entries []map[string]any
		var err error
		switch path {
		case "/api/projects":
			var list []model.ProjectEntry
			list, err = client.fetchProjectList()
			projects = append(projects, list...)
			entries = projectRows(list)
		case "/api/me":
			var me map[string]any
			_, err = client.request("GET", path, nil, &me)
			entries = []map[string]any{me}
		default:
			_, err = client.request("GET", path, nil, &entries)
		}
		if err != nil {
			return fmt.Errorf("account %s: %w", c.ID, err)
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

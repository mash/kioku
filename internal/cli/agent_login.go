package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/mash/kioku/internal/atomicfile"
)

type agentCredentials struct {
	Server    string    `json:"server"`
	ID        string    `json:"id"`
	Token     string    `json:"token"`
	Role      string    `json:"role"`
	Expires   time.Time `json:"expires"`
	Namespace string    `json:"namespace"`
}

func (a *App) agentCredentialPath() string {
	return filepath.Join(filepath.Dir(a.AuthDir), "agents", hashText(a.Config.Server), filepath.FromSlash(a.Config.Namespace)+".json")
}

func (a *App) loadAgentCredentials(allowExpired bool) error {
	if a.Config.Namespace == "" {
		return nil
	}
	path := a.agentCredentialPath()
	b, err := readRegular(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	var saved agentCredentials
	if err = decodeJSON(b, &saved); err != nil {
		return messageError("agent.invalid_credential", nil)
	}
	if saved.Server != a.Config.Server || saved.Namespace != a.Config.Namespace {
		return messageError("agent.credential_scope", nil)
	}
	if err = saved.validate(allowExpired); err != nil {
		return err
	}
	a.AgentToken, a.storedAgentPath, a.agentRole = saved.Token, path, saved.Role
	return nil
}

func (c agentCredentials) validate(allowExpired bool) error {
	parts := strings.Split(c.Token, ".")
	if c.ID == "" || len(parts) != 3 || parts[0] != "kioku_agent" || parts[1] != c.ID || parts[2] == "" || c.Role != "read" && c.Role != "write" || !validNamespace(c.Namespace) {
		return messageError("agent.invalid_credential", nil)
	}
	if !allowExpired && !c.Expires.After(time.Now()) {
		return messageError("agent.expired_credential", nil)
	}
	return nil
}

func (a *App) agentLogin(args []string) error {
	if len(args) != 1 || !strings.HasPrefix(args[0], "kioku_code.") {
		return usageError("kioku agent login CODE")
	}
	// A human credential wins over any agent credential, so refuse before the
	// code exchange and leave the code unused.
	human := *a
	if err := human.loadCredentials(); err != nil {
		return err
	}
	if human.Config.Token != "" {
		return messageError("agent.human_login_exists", nil)
	}
	name, err := os.Hostname()
	if err != nil {
		return err
	}
	if len(strings.TrimSpace(name)) == 0 || len(name) > 100 {
		return messageError("agent.hostname_length", nil)
	}
	unlock, err := a.localLock()
	if err != nil {
		return err
	}
	defer unlock()
	if err = a.preflightProjectStorage(); err != nil {
		return err
	}
	current, err := a.readProjectConfig()
	if err != nil {
		return err
	}
	if current.Server != "" && current.Server != a.Config.Server {
		return messageError("cli.server_conflict", nil)
	}
	namespace := current.Namespace
	if namespace == "" {
		namespace = a.projectNamespace
	}
	// The one-use code is the only credential sent to the exchange endpoint.
	client := *a
	client.AgentToken, client.Config.Token, client.kind = "", "", credentialNone
	var issued struct {
		agentCredentials
		General bool `json:"general"`
	}
	if _, err = client.request("POST", "/api/agent/login", map[string]string{"code": args[0], "name": name, "namespace": namespace}, &issued); err != nil {
		return err
	}
	stored := false
	defer func() {
		if !stored && issued.Token != "" {
			client.AgentToken, client.kind = issued.Token, credentialAgent
			_, _ = client.request("POST", "/api/logout", nil, nil)
		}
	}()
	if err = issued.validate(false); err != nil {
		return err
	}
	if namespace != "" && namespace != issued.Namespace {
		return messageError("project.other_binding", nil)
	}
	issued.Server = a.Config.Server
	a.Config.Namespace = issued.Namespace
	a.projectGeneral = &issued.General
	path := a.agentCredentialPath()
	if err = ensureDirectory(filepath.Dir(path)); err != nil {
		return err
	}
	if info, e := os.Lstat(path); e == nil && !info.Mode().IsRegular() {
		return messageError("agent.credential_not_file", nil)
	} else if e != nil && !os.IsNotExist(e) {
		return e
	}
	if err = a.saveProjectConfig(); err != nil {
		return err
	}
	b, err := json.Marshal(issued.agentCredentials)
	if err != nil {
		return err
	}
	if err = atomicfile.Write(path, b, 0600); err != nil {
		return err
	}
	stored = true
	a.AgentToken, a.storedAgentPath, a.kind = issued.Token, path, credentialAgent
	return a.print(map[string]any{"id": issued.ID, "role": issued.Role, "expires": issued.Expires, "namespace": issued.Namespace})
}

package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"github.com/mash/kioku/internal/buildinfo"
)

type App struct {
	cliLocale
	backgroundPull   bool
	AuthDir          string
	Dir              string
	Config           Config
	Client           *http.Client
	Out, Err         io.Writer
	ctx              context.Context
	AgentToken       string
	storedAgentPath  string
	projectNamespace string
	projectGeneral   *bool
	description      *string
	kind             credentialKind
	agentRole        string
}

// credentialKind names the credential that Run selects for every request.
type credentialKind int

const (
	credentialNone credentialKind = iota
	credentialHuman
	credentialAgent
)

func defaultAuthDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "kioku", "auth"), nil
}

func Run(ctx context.Context, args []string, out, errOut io.Writer) (result error) {
	locale := terminalLocale()
	defer func() {
		if result != nil {
			if text := locale.errorText(result); text != result.Error() {
				result = displayedError{text: text, error: result}
			}
		}
	}()
	if len(args) == 1 && args[0] == "version" {
		return json.NewEncoder(out).Encode(buildinfo.Info())
	}
	if slices.Equal(args, []string{"hook", "tool-guard"}) {
		return hookToolGuard(os.Stdin, out)
	}
	if slices.Equal(args, []string{"hook", "tool"}) {
		hookTool(ctx, os.Stdin)
		return nil
	}
	authDir, err := defaultAuthDir()
	if err != nil {
		return err
	}
	global := locale.flags("kioku", errOut)
	dir := global.String("C", ".", locale.text("flag.directory", nil))
	project := global.String("n", "", locale.text("flag.namespace", nil))
	server := global.String("server", os.Getenv("KIOKU_SERVER"), locale.text("flag.server", nil))
	if err = parseFlags(global, args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return locale.printHelp(out, "help")
		}
		return err
	}
	commands := global.Args()
	if len(commands) == 0 || commands[0] == "help" {
		return locale.printHelp(out, "help")
	}
	if commands[0] == "view" && (len(commands) == 1 ||
		len(commands) == 2 && slices.Contains([]string{"help", "--help", "-h"}, commands[1])) {
		return locale.printHelp(out, "help.view")
	}
	if len(commands) >= 2 && commands[0] == "capture" && commands[1] == "fetch" {
		return fetchCommand(ctx, commands[2:], out)
	}
	if commands[0] == "session" && (len(commands) < 2 || commands[1] != "select") {
		return locale.runSession(commands[1:], out, errOut)
	}
	if commands[0] == "session" || (len(commands) >= 2 && commands[0] == "capture" && (commands[1] == "put" || commands[1] == "result")) {
		locale = cliLocale{}
	}
	if os.Getenv("KIOKU_AGENT_TOKEN") != "" {
		return messageError("cli.agent_token", nil)
	}
	a := &App{
		cliLocale:      locale,
		AuthDir:        authDir,
		backgroundPull: os.Getenv("KIOKU_SESSION_PULL") == "background",
		Client:         &http.Client{Timeout: 2 * time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		Out:            out, Err: errOut, ctx: ctx,
	}
	var projectSet, dirSet, serverSet bool
	global.Visit(func(f *flag.Flag) {
		projectSet = projectSet || f.Name == "n"
		dirSet = dirSet || f.Name == "C"
		serverSet = serverSet || f.Name == "server"
	})
	setLanguage := len(commands) >= 2 && commands[0] == "project" && commands[1] == "set"
	var origin string
	if projectSet {
		if !validNamespace(*project) {
			return messageError("cli.invalid_namespace", nil)
		}
		a.projectNamespace = *project
		if setLanguage && !serverSet {
			a.Dir = *dir
			local, err := a.readProjectConfig()
			if err != nil {
				return err
			}
			if local.Namespace == *project {
				*server = local.Server
			}
		}
		origin, err = resolveServer(*server)
		if err != nil {
			return err
		}
		if setLanguage {
			a.Config = Config{Server: origin, Namespace: *project}
			err := a.setProjectLanguage(commands[2:])
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return err
		}
		if !dirSet {
			*dir, err = a.resolveProjectDir(origin, *project)
			if err != nil {
				return err
			}
		}
	}
	a.Dir, err = filepath.Abs(*dir)
	if err != nil {
		return err
	}
	info, err := os.Stat(a.Dir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return messageError("cli.not_directory", nil)
	}
	local, err := a.readProjectConfig()
	if err != nil {
		return err
	}
	if projectSet {
		if local.Server != "" && (local.Server != origin || local.Namespace != *project) {
			return messageError("cli.binding_conflict", nil)
		}
		if local.Server == "" && !allowsUnboundProject(commands) {
			return messageError("cli.unbound_target", messageArgs{"Namespace": *project})
		}
	}
	a.Config = local
	if origin == "" && (*server != "" || local.Server == "") {
		origin, err = resolveServer(*server)
		if err != nil {
			return err
		}
	}
	if origin != "" {
		if local.Server != "" && local.Server != origin {
			return messageError("cli.server_conflict", nil)
		}
		a.Config.Server = origin
	}
	// Project configuration may come from an untrusted checkout. It cannot
	// authorize sending login codes or establishing credentials on another server.
	authenticating := commands[0] == "login" ||
		(len(commands) >= 2 && commands[0] == "agent" && commands[1] == "login")
	if authenticating {
		if err := a.trustAuthenticationServer(); err != nil {
			return err
		}
	}
	switch {
	case commands[0] == "put", commands[0] == "status", commands[0] == "capture", commands[0] == "delete":
		// These commands also have local-only paths. Select credentials only when sending.
	case setLanguage, commands[0] == "session", commands[0] == "login", len(commands) >= 2 && commands[0] == "agent" && commands[1] == "login":
		// These commands handle credential selection themselves.
	default:
		if commands[0] == "logout" && a.Config.Namespace != "" {
			// logout must not call localLock again: a second flock in one process blocks.
			unlock, err := a.localLock()
			if err != nil {
				return err
			}
			defer unlock()
		}
		if err := a.selectCredential(commands[0] == "logout"); err != nil {
			if commands[0] == "pull" {
				a.recordSessionPull(err)
			}
			return err
		}
	}
	err = a.dispatch(global.Args())
	if errors.Is(err, flag.ErrHelp) {
		return nil
	}
	return err
}

// The flag value includes KIOKU_SERVER's default from global flag parsing.
func resolveServer(flag string) (string, error) {
	if flag == "" {
		flag = defaultServer
	}
	return normalizeOrigin(flag)
}

// selectCredential prefers the human credential. Only without one does a bound
// directory select its agent credential.
func (a *App) selectCredential(allowExpiredAgent bool) error {
	if err := a.loadCredentials(); err != nil {
		return err
	}
	if a.Config.Token != "" {
		a.kind = credentialHuman
		return nil
	}
	if err := a.loadAgentCredentials(allowExpiredAgent); err != nil {
		return err
	}
	if a.AgentToken != "" {
		a.kind = credentialAgent
	}
	return nil
}

func (a *App) dispatch(args []string) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" {
		return a.printHelp(a.Out, "help")
	}
	switch args[0] {
	case "session":
		return a.sessionSelect(args[2:], time.Now().UTC())
	case "version":
		return a.versionCommand()
	case "agent":
		return a.agent(args[1:])
	case "account":
		return a.account(args[1:])
	case "login":
		return a.login(args[1:])
	case "logout":
		return a.logout()
	case "whoami":
		return a.whoami()
	case "org":
		return a.organization(args[1:])
	case "project":
		return a.project(args[1:])
	case "delete":
		return a.deleteSources(args[1:])
	case "capture":
		return a.capture(args[1:], time.Now().UTC())
	case "put":
		return a.put(args[1:])
	case "view":
		return a.view(args[1:])
	case "generate":
		return a.generate(args[1:])
	case "pull":
		return a.pullCommand(args[1:])
	case "status":
		return a.status()
	case "job":
		return a.job(args[1:])
	case "open":
		return a.open()
	default:
		return messageError("cli.unknown_command", messageArgs{"Command": strconv.Quote(args[0])})
	}
}

// Creation establishes a new project; other project operations require pull.
func allowsUnboundProject(commands []string) bool {
	switch commands[0] {
	case "session":
		return len(commands) >= 2 && commands[1] == "select"
	case "pull", "whoami", "login", "logout":
		return true
	case "agent":
		return len(commands) >= 2 && commands[1] == "login"
	case "project":
		return len(commands) >= 2 && (commands[1] == "create" || commands[1] == "join")
	}
	return false
}

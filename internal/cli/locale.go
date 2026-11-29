package cli

import (
	"embed"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/mash/kioku/internal/l10n"
)

//go:embed locales/*.json
var localeFiles embed.FS

var cliCatalog = loadCLICatalog()

func loadCLICatalog() *l10n.Catalog {
	catalog, err := l10n.LoadCatalog(localeFiles, "locales")
	if err != nil {
		panic(err)
	}
	return catalog
}

type cliLocale struct {
	language string
	wikiTag  string
}

func terminalLocale() cliLocale {
	ui, tag := l10n.ParseCLILocale(os.Getenv("LC_ALL"), os.Getenv("LC_MESSAGES"), os.Getenv("LANG"))
	return cliLocale{language: ui, wikiTag: tag}
}

func (l cliLocale) uiLanguage() string {
	if l.language == "" {
		return l10n.English
	}
	return l.language
}

type messageArgs = map[string]any

func (l cliLocale) text(key string, args messageArgs) string {
	return catalogText(l.uiLanguage(), key, args)
}

func catalogText(lang, key string, args messageArgs) string {
	text, err := cliCatalog.Render(lang, key, args)
	if err != nil {
		panic(err)
	}
	return text
}

func (l cliLocale) diagnostic(raw string) string {
	if l.uiLanguage() == l10n.English {
		return raw
	}
	switch raw {
	case "login required":
		return l.text("api.login_required", nil)
	case "project not found":
		return l.text("api.project_not_found", nil)
	case "project deletion is in progress":
		return l.text("api.project_deleting", nil)
	case "agent credential does not permit this operation":
		return l.text("api.agent_denied", nil)
	case "organization not found or owner permission required":
		return l.text("api.organization_not_found", nil)
	case "project name is already in use in this organization":
		return l.text("api.project_name_conflict", nil)
	}
	return cliCatalog.Diagnostic(l.uiLanguage(), raw)
}

type cliMessageError struct {
	key   string
	args  messageArgs
	cause error
}

func messageError(key string, args messageArgs) *cliMessageError {
	return &cliMessageError{key: key, args: args}
}

func usageError(command string) *cliMessageError {
	return messageError("usage", messageArgs{"Command": command})
}

func (e *cliMessageError) Error() string { return (cliLocale{}).errorText(e) }

func (e *cliMessageError) Unwrap() error { return e.cause }

type displayedError struct {
	text string
	error
}

func (e displayedError) Error() string { return e.text }
func (e displayedError) Unwrap() error { return e.error }

func (l cliLocale) errorText(err error) string {
	switch e := err.(type) {
	case *cliMessageError:
		args := e.args
		if e.cause != nil {
			args = make(messageArgs, len(e.args)+1)
			for key, value := range e.args {
				args[key] = value
			}
			args["Detail"] = l.errorText(e.cause)
		}
		return l.text(e.key, args)
	case *apiError:
		return l.diagnostic(e.raw)
	case flagDiagnostic:
		return l.flagText(e.Error())
	case interface{ Unwrap() []error }:
		var parts []string
		for _, cause := range e.Unwrap() {
			parts = append(parts, l.errorText(cause))
		}
		return strings.Join(parts, "\n")
	default:
		// Standard wrappers put the original detail last.
		raw := err.Error()
		if cause := errors.Unwrap(err); cause != nil {
			if prefix, ok := strings.CutSuffix(raw, ": "+cause.Error()); ok {
				return prefix + ": " + l.errorText(cause)
			}
		}
		switch raw {
		case "authentication directory must be a real directory":
			return l.text("error.auth_dir_type", nil)
		case "credential origin mismatch":
			return l.text("error.credential_origin", nil)
		case "project access lost":
			return l.text("error.project_access_lost", nil)
		case "invalid namespace":
			return l.text("error.invalid_namespace", nil)
		case "invalid server origin":
			return l.text("error.invalid_server_origin", nil)
		}
		if path, ok := strings.CutPrefix(raw, "expected a regular file: "); ok {
			return l.text("error.regular_file_expected", messageArgs{"Path": path})
		}
		return raw
	}
}

func (l cliLocale) flags(name string, out io.Writer) *flag.FlagSet {
	f := flag.NewFlagSet(name, flag.ContinueOnError)
	f.SetOutput(flagOutput{out: out, locale: l})
	f.Usage = func() {
		_, _ = fmt.Fprintln(out, l.text("flag.usage", messageArgs{"Command": name}))
		f.PrintDefaults()
	}
	return f
}

type flagOutput struct {
	out    io.Writer
	locale cliLocale
}

func (w flagOutput) Write(p []byte) (int, error) {
	raw, newline := strings.CutSuffix(string(p), "\n")
	text := w.locale.flagText(raw)
	if newline {
		text += "\n"
	}
	_, err := io.WriteString(w.out, text)
	if err != nil {
		return 0, err
	}
	return len(p), nil
}

type flagDiagnostic struct{ error }

func parseFlags(f *flag.FlagSet, args []string) error {
	err := f.Parse(args)
	if err == nil || errors.Is(err, flag.ErrHelp) {
		return err
	}
	return flagDiagnostic{err}
}

func (l cliLocale) flagText(raw string) string {
	if l.uiLanguage() == l10n.English {
		return raw
	}
	for _, prefix := range []struct{ raw, key string }{
		{"flag provided but not defined: ", "flag.unknown"},
		{"flag needs an argument: ", "flag.missing"},
		{"bad flag syntax: ", "flag.bad_syntax"},
	} {
		if detail, ok := strings.CutPrefix(raw, prefix.raw); ok {
			return l.text(prefix.key, messageArgs{"Detail": detail})
		}
	}
	if value, ok := strings.CutPrefix(raw, "invalid boolean value "); ok {
		return l.text("flag.invalid_boolean", messageArgs{"Detail": value})
	}
	if value, ok := strings.CutPrefix(raw, "invalid value "); ok {
		return l.text("flag.invalid_value", messageArgs{"Detail": value})
	}
	return raw
}

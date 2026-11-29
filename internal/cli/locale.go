package cli

import (
	"embed"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"strings"

	"github.com/mash/kioku/internal/l10n"
)

//go:embed locales/*.json
var localeFiles embed.FS

var cliCatalog = l10n.MustLoadCatalog(localeFiles, "locales")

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
	return cliCatalog.MustRender(l.uiLanguage(), key, args)
}

func (l cliLocale) jobStatusLabel(status string) string {
	return cliCatalog.TextOr(l.uiLanguage(), "job.status."+status, status)
}

func (l cliLocale) diagnostic(raw string) string {
	if l.uiLanguage() == l10n.English {
		return raw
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
			maps.Copy(args, e.args)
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
		{"invalid boolean value ", "flag.invalid_boolean"},
		{"invalid value ", "flag.invalid_value"},
	} {
		if detail, ok := strings.CutPrefix(raw, prefix.raw); ok {
			return l.text(prefix.key, messageArgs{"Detail": detail})
		}
	}
	return raw
}

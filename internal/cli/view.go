package cli

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/mash/kioku/internal/model"
)

func (a *App) view(args []string) error {
	method := http.MethodGet
	var suffix string
	var input any
	switch args[0] {
	case "list":
		if len(args) != 1 {
			return usageError("kioku view list")
		}
	case "show":
		if len(args) != 2 || !safeSlug(args[1]) {
			return usageError("kioku view show SLUG")
		}
		suffix = "/" + args[1]
	case "set":
		flags := a.flags("view set", a.Err)
		file := flags.String("prompt-file", "", a.text("flag.prompt_file", nil))
		if err := parseFlags(flags, args[1:]); err != nil {
			return err
		}
		if flags.NArg() != 1 || !safeSlug(flags.Arg(0)) || *file == "" {
			return usageError("kioku view set --prompt-file FILE SLUG")
		}
		prompt, err := readViewPrompt(*file)
		if err != nil {
			return err
		}
		method = http.MethodPatch
		suffix = "/" + flags.Arg(0)
		payload, err := json.Marshal(map[string]string{"prompt": prompt})
		if err != nil {
			return err
		}
		if len(payload) > model.MaxJSONRequestBytes {
			return messageError("view.settings_too_large", nil)
		}
		input = json.RawMessage(payload)
	default:
		return messageError("view.unknown_command", messageArgs{"Command": strconv.Quote(args[0])})
	}
	project, err := a.projectPath()
	if err != nil {
		return err
	}
	var result any
	if _, err := a.request(method, project+"/views"+suffix, input, &result); err != nil {
		return err
	}
	return a.print(result)
}

func readViewPrompt(name string) (string, error) {
	file, err := os.Open(name)
	if err != nil {
		return "", err
	}
	defer func() { _ = file.Close() }()
	body, err := io.ReadAll(io.LimitReader(file, model.MaxJSONRequestBytes+1))
	if err != nil {
		return "", err
	}
	if len(body) > model.MaxJSONRequestBytes {
		return "", messageError("view.prompt_too_large", nil)
	}
	prompt := string(body)
	if !utf8.ValidString(prompt) || strings.TrimSpace(prompt) == "" {
		return "", messageError("view.prompt_utf8", nil)
	}
	return prompt, nil
}

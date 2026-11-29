package cli

import (
	"github.com/mash/kioku/internal/model"
)

func (a *App) generate(args []string) error {
	flags := a.flags("generate", a.Err)
	wait := flags.Bool("wait", false, a.text("flag.wait_generation", nil))
	rewrite := flags.Bool("rewrite", false, a.text("flag.rewrite", nil))
	if err := parseFlags(flags, args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return usageError("kioku generate [--rewrite] [--wait]")
	}
	p, err := a.projectPath()
	if err != nil {
		return err
	}
	var body any
	if *rewrite {
		body = map[string]bool{"rewrite": true}
	}
	var job model.Job
	if _, err = a.request("POST", p+"/generate", body, &job); err != nil {
		return err
	}
	if *wait {
		command := "kioku generate --wait"
		if *rewrite {
			command = "kioku generate --rewrite --wait"
		}
		return a.waitGeneration(job, command)
	}
	return a.print(job)
}

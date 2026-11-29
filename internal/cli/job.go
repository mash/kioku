package cli

func (a *App) job(args []string) error {
	p, err := a.projectPath()
	if err != nil {
		return err
	}
	if len(args) == 0 {
		return usageError("kioku job status|wait JOB_ID")
	}
	f := a.flags("job "+args[0], a.Err)
	wait := f.Bool("wait", false, a.text("flag.wait_job", nil))
	if err = parseFlags(f, args[1:]); err != nil {
		return err
	}
	if f.NArg() != 1 || !safeID(f.Arg(0)) {
		return usageError("kioku job status|wait JOB_ID")
	}
	switch args[0] {
	case "status":
		return a.jobStatus(p+"/jobs/"+f.Arg(0), *wait)
	case "wait":
		return a.jobWait(p + "/jobs/" + f.Arg(0))
	default:
		return messageError("job.unknown_command", nil)
	}
}

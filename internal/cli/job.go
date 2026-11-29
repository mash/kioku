package cli

import "errors"

func (a *App) job(args []string) error {
	p, err := a.projectPath()
	if err != nil {
		return err
	}
	if len(args) == 0 {
		return usageError("kioku job status|wait JOB_ID")
	}
	f := newFlagSet("job "+args[0], a.Err)
	wait := f.Bool("wait", false, "wait for completion; pull only generation results")
	if err = f.Parse(args[1:]); err != nil {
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
		return errors.New("unknown job command")
	}
}

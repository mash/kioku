package cli

import "strconv"

func (a *App) project(args []string) error {
	if len(args) == 0 {
		return usageError("kioku project create|join|set|list|delete|share|usage|audit|triggers")
	}
	switch args[0] {
	case "triggers":
		return a.projectTriggers(args[1:])
	case "create":
		return a.createProject(args[1:])
	case "set":
		return a.setProjectLanguage(args[1:])
	case "join":
		return a.join(args[1:])
	case "list":
		return a.list()
	case "delete":
		return a.deleteProject(args[1:])
	case "share":
		return a.share(args[1:])
	case "usage":
		return a.usage()
	case "audit":
		return a.audit()
	default:
		return messageError("project.unknown_command", messageArgs{"Command": strconv.Quote(args[0])})
	}
}

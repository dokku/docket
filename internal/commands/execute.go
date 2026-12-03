package commands

import (
	"strconv"
	"strings"

	"github.com/josegonzalez/cli-skeleton/command"
)

// exitStatus turns the exit code of a command body into the error
// command.Execute expects. The bodies report their own errors, masked and in
// the shape their output mode needs, so the code is passed through without
// printing anything more.
func exitStatus(code int) error {
	if code == 0 {
		return nil
	}
	return &command.ExitStatus{Code: code}
}

// tasksFileArgument is the optional positional recipe that apply, plan and
// validate accept in place of --tasks.
func tasksFileArgument() command.Argument {
	return command.Argument{
		Name:        "tasks-file",
		Description: "recipe to read, in place of --tasks; pass - to read it from stdin",
		Optional:    true,
		Type:        command.ArgumentString,
	}
}

// detailedUsageExitCode keeps exit 2 meaning "changed" (apply) or "drift"
// (plan) under --detailed-exitcode. A usage error is reported before the
// command body runs, and exits 2 like any other usage error, unless
// --detailed-exitcode was passed, where it exits 1 like every other error.
func detailedUsageExitCode(code int, ran bool, args []string) int {
	if ran || code != command.ExitCodeUsage || !hasDetailedExitCode(args) {
		return code
	}
	return command.ExitCodeError
}

// hasDetailedExitCode reports whether args turn --detailed-exitcode on. The
// args are scanned rather than the parsed flag read, because parsing stops at
// the first bad flag and may never reach it.
func hasDetailedExitCode(args []string) bool {
	enabled := false
	for _, arg := range args {
		if arg == "--" {
			break
		}
		if arg == "--detailed-exitcode" {
			enabled = true
			continue
		}
		if value, ok := strings.CutPrefix(arg, "--detailed-exitcode="); ok {
			b, err := strconv.ParseBool(value)
			enabled = err == nil && b
		}
	}
	return enabled
}

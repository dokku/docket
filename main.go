package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/dokku/docket/internal/commands"

	"github.com/josegonzalez/cli-skeleton/command"
	"github.com/mitchellh/cli"
)

var AppName = "docket"

var Version string

func main() {
	os.Exit(Run(os.Args[1:]))
}

func Run(args []string) int {
	// command.Main cancels the run context on the first SIGINT or SIGTERM and
	// exits on the second. SIGHUP and SIGQUIT are not covered by it, so they
	// cancel the run context here. Cancelling the context is what makes an
	// interrupt abort the run instead of only the task in flight.
	ctx, stop := signal.NotifyContext(context.Background(),
		syscall.SIGHUP,
		syscall.SIGQUIT)
	defer stop()

	return command.Main(ctx, AppName, Version, args, Commands,
		command.WithUi(func(u cli.Ui) cli.Ui {
			return command.HumanZerologUiWithFields(u, make(map[string]interface{}, 0))
		}),
		// A cancelled run stops on its own once the task in flight returns,
		// so wait for it rather than exiting mid-task; a second interrupt
		// still forces the exit.
		command.WithGracePeriod(0),
	)
}

func Commands(ctx context.Context, meta command.Meta) map[string]cli.CommandFactory {
	return map[string]cli.CommandFactory{
		"apply": func() (cli.Command, error) {
			return &commands.ApplyCommand{Meta: meta, Ctx: ctx, Argv: os.Args, Version: Version}, nil
		},
		"export": func() (cli.Command, error) {
			return &commands.ExportCommand{Meta: meta, Ctx: ctx, Stdout: os.Stdout, Stderr: os.Stderr}, nil
		},
		"fmt": func() (cli.Command, error) {
			return &commands.FmtCommand{Meta: meta, Stdout: os.Stdout}, nil
		},
		"init": func() (cli.Command, error) {
			return &commands.InitCommand{Meta: meta, Stdout: os.Stdout}, nil
		},
		"plan": func() (cli.Command, error) {
			return &commands.PlanCommand{Meta: meta, Ctx: ctx, Argv: os.Args, Version: Version}, nil
		},
		"read": func() (cli.Command, error) {
			return &commands.ReadCommand{Meta: meta, Ctx: ctx, Stdout: os.Stdout}, nil
		},
		"schema": func() (cli.Command, error) {
			return &commands.SchemaCommand{Meta: meta, Stdout: os.Stdout}, nil
		},
		"validate": func() (cli.Command, error) {
			return &commands.ValidateCommand{Meta: meta, Argv: os.Args}, nil
		},
		"version": func() (cli.Command, error) {
			return &command.VersionCommand{Meta: meta}, nil
		},
	}
}

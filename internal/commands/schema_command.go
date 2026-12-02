package commands

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/dokku/docket/internal/tasks"

	"github.com/josegonzalez/cli-skeleton/command"
	"github.com/posener/complete"
	flag "github.com/spf13/pflag"
)

// SchemaCommand prints the machine-readable catalog of task types.
//
// docket knows the full shape of every task it registers - fields, types,
// defaults, choices, which values are secrets, what each task addresses, and
// for a property task the exact set of property names it accepts. Until this
// command existed, the only way to get at that was to read the generated
// markdown under docs/tasks/ or to vendor the reflection (#422). The catalog is
// the same data the reference pages are rendered from, so the two can never
// disagree.
//
// It is offline by contract: no subprocess, no server, and no recipe. The
// answer depends only on which docket binary is running, which is why the
// catalog is not a committed file - it cannot go stale.
//
// --task narrows it to named task types (#459). The document keeps its shape -
// a version and a tasks array - so a consumer parses one format either way and
// the published JSON Schema covers both.
type SchemaCommand struct {
	command.Meta

	// flags is the flag set Execute parsed, for run to read.
	flags *flag.FlagSet

	// BaseDir is the directory relative paths resolve against - the recipe
	// probed when --tasks is absent, and any output written to a relative
	// path. Populated from main.go; empty means the process working
	// directory, which is what it always was.
	//
	// It exists so a test can point a command at a temp directory instead of
	// chdir'ing the whole process, which no test can do while another runs
	// beside it.
	BaseDir string

	// Stdout is where a streamed recipe, diff or catalog is written. Populated
	// from main.go; nil writes to the process's standard output. These writes
	// bypass Ui on purpose - it is wrapped in a log formatter - so a test that
	// asserts on them needs somewhere of its own to capture.
	Stdout io.Writer

	output    string
	taskTypes []string
}

func (c *SchemaCommand) Name() string {
	return "schema"
}

func (c *SchemaCommand) Synopsis() string {
	return "Prints the machine-readable catalog of task types"
}

func (c *SchemaCommand) Help() string {
	return command.CommandHelp(c)
}

func (c *SchemaCommand) Examples() []command.Example {
	appName := c.AppName()
	return []command.Example{
		{Description: "Print the catalog to stdout", Command: fmt.Sprintf("%s %s", appName, c.Name())},
		{Description: "Write the catalog to a file", Command: fmt.Sprintf("%s %s --output catalog.json", appName, c.Name())},
		{Description: "List every task type", Command: fmt.Sprintf("%s %s | jq -r '.tasks[].type'", appName, c.Name())},
		{Description: "Narrow the catalog to two task types", Command: fmt.Sprintf("%s %s --task dokku_config --task dokku_domains", appName, c.Name())},
		{Description: "Show one task's fields", Command: fmt.Sprintf("%s %s | jq '.tasks[] | select(.type==\"dokku_config\") | .fields'", appName, c.Name())},
		{Description: "List a property task's settings", Command: fmt.Sprintf("%s %s | jq -r '.tasks[] | select(.type==\"dokku_nginx_property\") | .property_schema.properties[].name'", appName, c.Name())},
	}
}

// Arguments declares no real argument. The optional list only exists so a
// stray one is rejected with a pointer at --task, the mistake it usually is,
// instead of a bare argument count.
func (c *SchemaCommand) Arguments() []command.Argument {
	return []command.Argument{{
		Name:        "task-type",
		Description: "not accepted; narrow the catalog with --task instead",
		Optional:    true,
		Type:        command.ArgumentList,
		Validate:    rejectSchemaArgument,
	}}
}

// rejectSchemaArgument refuses any positional argument, suggesting --task
// when it names a task type.
func rejectSchemaArgument(value string) error {
	msg := fmt.Sprintf("unexpected argument %q: schema takes no arguments", value)
	if _, ok := tasks.Lookup(value); ok {
		msg += fmt.Sprintf("; did you mean --task %s?", value)
	}
	return errors.New(msg)
}

func (c *SchemaCommand) AutocompleteArgs() complete.Predictor {
	return complete.PredictNothing
}

// FlagSet returns the command's flags, keeping the set so run can read the
// one Execute parsed.
func (c *SchemaCommand) FlagSet() *flag.FlagSet {
	c.flags = c.buildFlagSet()
	return c.flags
}

func (c *SchemaCommand) buildFlagSet() *flag.FlagSet {
	f := c.Meta.FlagSet(c.Name(), command.FlagSetClient)
	f.StringVar(&c.output, "output", "-", "path to write the catalog to; - writes to stdout")
	f.StringArrayVar(&c.taskTypes, "task", nil, "restrict the catalog to the named task type, e.g. dokku_config (repeatable); the whole catalog is emitted when omitted")
	return f
}

func (c *SchemaCommand) AutocompleteFlags() complete.Flags {
	return command.MergeAutocompleteFlags(
		c.Meta.AutocompleteFlags(command.FlagSetClient),
		complete.Flags{
			"--output": complete.PredictFiles("*.json"),
			"--task":   complete.PredictSet(tasks.TaskTypes()...),
		},
	)
}

// validateTaskTypeFilter checks every --task value against the registry before
// any work happens, so a typo fails before the catalog is built and, with
// --output, before anything touches the disk.
//
// An unknown type names the closest registered one the same way an unknown task
// type in a recipe address does (tasks.ParseResourceSelectors). Matching is
// exact: type keys are case-sensitive at every other lookup, so a case-folded
// match here would be the only place the vocabulary bent.
func validateTaskTypeFilter(values []string) error {
	for _, value := range values {
		if value == "" {
			return fmt.Errorf("invalid --task %q: a task type is required", value)
		}
		if _, ok := tasks.Lookup(value); ok {
			continue
		}
		msg := fmt.Sprintf("unknown task type %q", value)
		if near := nearestInputName(value, tasks.TaskTypes()); near != "" {
			msg += fmt.Sprintf(" (did you mean %q?)", near)
		}
		return fmt.Errorf("%s", msg)
	}
	return nil
}

// Run builds the catalog and writes it. Exit codes:
//
//	0 - catalog written
//	1 - unknown --task type, or IO error
//	2 - an unknown flag or a positional argument
func (c *SchemaCommand) Run(args []string) int {
	return command.Execute(c, args, func(map[string]command.Argument) error {
		return exitStatus(c.run())
	})
}

// run is the body of Run, once Execute has parsed the flags and arguments.
func (c *SchemaCommand) run() int {
	// No CommandErrorText here: --help cannot list task types, so pointing at
	// it would be noise. Same as export's unknown --resource task type.
	if err := validateTaskTypeFilter(c.taskTypes); err != nil {
		c.Ui.Error(err.Error())
		return 1
	}

	catalog, err := tasks.CatalogFor(c.taskTypes)
	if err != nil {
		c.Ui.Error(fmt.Sprintf("failed to build the task catalog: %v", err))
		return 1
	}

	// Encode into memory first so a serialization failure cannot leave a
	// half-written document on stdout or a truncated file on disk.
	var buf bytes.Buffer
	if err := catalog.Encode(&buf); err != nil {
		c.Ui.Error(fmt.Sprintf("failed to encode the task catalog: %v", err))
		return 1
	}

	// The catalog goes straight to stdout rather than through c.Ui, which is
	// wrapped in a human log formatter. Same reason init and export write
	// their rendered output directly.
	if c.output == "-" {
		if _, err := c.stdout().Write(buf.Bytes()); err != nil {
			c.Ui.Error(fmt.Sprintf("write error: %v", err))
			return 1
		}
		return 0
	}

	if err := os.WriteFile(inDir(c.baseDir(), c.output), buf.Bytes(), 0o644); err != nil {
		c.Ui.Error(fmt.Sprintf("write error: %v", err))
		return 1
	}
	return 0
}

// stdout returns the writer this command streams bytes to.
func (c *SchemaCommand) stdout() io.Writer { return commandStdout(c.Stdout) }

// baseDir returns the directory this command resolves relative paths against.
func (c *SchemaCommand) baseDir() string { return c.BaseDir }

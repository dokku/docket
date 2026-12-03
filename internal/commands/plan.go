package commands

import (
	"context"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/dokku/docket/internal/subprocess"
	"github.com/dokku/docket/internal/tasks"

	"github.com/josegonzalez/cli-skeleton/command"
	"github.com/posener/complete"
	flag "github.com/spf13/pflag"
)

// PlanCommand reports the drift each task in a docket recipe would produce
// against the live server, without mutating it. Plan is fully driven by the
// per-task Plan() method; the apply path is never invoked.
type PlanCommand struct {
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

	// Stdin is where a `--tasks -` recipe is read from. Populated from
	// main.go; nil reads the process's standard input. A test hands over its
	// own pipe instead of swapping os.Stdin, which no two tests can do at
	// once.
	Stdin io.Reader

	stdin *stdinRecipeSource

	// Argv is the process argv this command resolves its --tasks and
	// --tasks-format from, before pflag has parsed anything. Populated from
	// main.go; nil falls back to os.Args, which is what a command built
	// directly gets. It exists so a test can hand the command its own argv
	// instead of assigning to the process global and putting it back.
	Argv []string

	// Ctx is the run context, populated from main.go with the process signal
	// context. It carries cancellation down through every task's Plan and
	// Execute. Nil when the command was constructed directly (tests do this),
	// in which case Run falls back to context.Background().
	Ctx context.Context

	tasksFile string
	// tasksFormatFlag is the raw --tasks-format value; tasksFormat is
	// the format actually used, after override / extension / sniff.
	tasksFormatFlag   string
	tasksFormat       string
	json              bool
	detailedExitCode  bool
	host              string
	sudo              bool
	acceptNewHostKeys bool
	sshIdentityFile   string
	sshOptions        []string
	tags              []string
	skipTags          []string
	varsFiles         []string
	play              string
	listTasks         bool
	ignoreVersion     bool
	output            string
	force             bool
	arguments         map[string]*Argument

	// Version is the running docket's version, stamped into a saved plan so
	// apply can refuse one a different build wrote. Populated from main.go;
	// empty falls back to the version the cli framework was started with.
	Version string

	// tasksData caches the recipe bytes read while building the FlagSet (to
	// pre-register input flags). Run reuses them instead of reading the
	// source a second time, so a --tasks URL is fetched once per
	// invocation. tasksDataSource records where those bytes came from; the
	// cache is honored only when Run resolves the same source.
	tasksData       []byte
	tasksDataSource string
}

func (c *PlanCommand) Name() string {
	return "plan"
}

func (c *PlanCommand) Synopsis() string {
	return "Reports the drift a docket task file would produce, without mutating state"
}

func (c *PlanCommand) Help() string {
	return command.CommandHelp(c)
}

func (c *PlanCommand) Examples() []command.Example {
	appName := c.AppName()
	return []command.Example{
		{Description: "Plan tasks from the default tasks.yml", Command: fmt.Sprintf("%s %s", appName, c.Name())},
		{Description: "Plan tasks from a specific YAML file", Command: fmt.Sprintf("%s %s --tasks path/to/task.yml", appName, c.Name())},
		{Description: "Plan tasks from a JSON5 file", Command: fmt.Sprintf("%s %s --tasks path/to/tasks.json", appName, c.Name())},
		{Description: "Plan tasks from a remote URL", Command: fmt.Sprintf("%s %s --tasks http://dokku.com/docket/example.yml", appName, c.Name())},
		{Description: "Plan a recipe piped in on stdin", Command: fmt.Sprintf("cat tasks.yml | %s %s -", appName, c.Name())},
		{Description: "Override a task input", Command: fmt.Sprintf("%s %s --name lollipop", appName, c.Name())},
		{Description: "Save the plan for a later apply --plan", Command: fmt.Sprintf("%s %s --output plan.json", appName, c.Name())},
	}
}

func (c *PlanCommand) Arguments() []command.Argument {
	return []command.Argument{tasksFileArgument()}
}

func (c *PlanCommand) AutocompleteArgs() complete.Predictor {
	return complete.PredictNothing
}

// FlagSet returns the command's flags, keeping the set so run can read the
// one Execute parsed.
func (c *PlanCommand) FlagSet() *flag.FlagSet {
	c.flags = c.buildFlagSet()
	return c.flags
}

func (c *PlanCommand) buildFlagSet() *flag.FlagSet {
	f := c.Meta.FlagSet(c.Name(), command.FlagSetClient)
	f.StringVar(&c.tasksFile, "tasks", "", "task file (YAML or JSON5) containing a task list. Pass - to read the recipe from stdin. When omitted, docket probes tasks.yml -> tasks.yaml -> tasks.json in the current directory. An http(s):// URL is fetched over HTTP.")
	f.StringVar(&c.tasksFormatFlag, "tasks-format", "", "parse the recipe as this format ("+recipeFormatList()+") instead of detecting it from the file extension. Required only when the extension is absent or wrong; stdin is otherwise sniffed from its first byte.")
	f.BoolVar(&c.json, "json", false, "emit one JSON-lines event per play/task/summary instead of human-readable output. Schema is keyed by `version: 1`; sensitive values mask to `***`.")
	f.BoolVar(&c.detailedExitCode, "detailed-exitcode", false, "exit 0 when no drift is detected, 2 when drift is detected, 1 on error. Without this flag plan exits 0 regardless of drift.")
	f.StringVar(&c.host, "host", "", "remote dokku host as [user@]host[:port]; equivalent to DOKKU_HOST. Routes every dokku invocation through ssh.")
	f.BoolVar(&c.sudo, "sudo", false, "run dokku as root via `sudo -n` - remotely with --host, locally without. Covers dokku only, not docket's own reads of local files. Equivalent to DOKKU_SUDO=1.")
	f.BoolVar(&c.acceptNewHostKeys, "accept-new-host-keys", false, "for SSH transport, accept new host keys on first connection (`-o StrictHostKeyChecking=accept-new`). MITM risk on first connect.")
	f.StringVar(&c.sshIdentityFile, "ssh-identity-file", "", "for SSH transport, authenticate with this private key only (`-i <file> -o IdentitiesOnly=yes`). A path on this machine. Equivalent to DOKKU_SSH_IDENTITY_FILE.")
	f.StringArrayVar(&c.sshOptions, "ssh-option", nil, "for SSH transport, pass an extra ssh option as `-o <option>`, e.g. ConnectTimeout=10 (repeatable). ControlMaster, ControlPath, ControlPersist and BatchMode are managed by docket and refused.")
	f.BoolVar(&c.ignoreVersion, "ignore-version", false, "plan tasks even when Dokku or a required plugin is older than the task declares")
	f.StringSliceVar(&c.tags, "tags", nil, "comma-separated tag list; only tasks whose `tags:` set intersects this list are planned")
	f.StringSliceVar(&c.skipTags, "skip-tags", nil, "comma-separated tag list; tasks whose `tags:` set intersects this list are skipped")
	f.StringArrayVar(&c.varsFiles, "vars-file", nil, "load input values from a file in any recipe format ("+recipeFormatList()+"; repeatable; later files override earlier; CLI --name=value flags always win). The format follows the extension, defaulting to YAML.")
	f.StringVar(&c.play, "play", "", "plan only the play with this name (matches the play's `name:` field; auto-named plays use `play #N`)")
	f.BoolVar(&c.listTasks, "list-tasks", false, "print the resolved task plan and exit without contacting the server. Honors --play / --tags / --skip-tags and shows expanded loop iterations and [skipped] markers for when:-skipped tasks.")
	f.StringVar(&c.output, "output", "", "save the plan to this file for `docket apply --plan`. The file holds the recipe and every resolved input, secrets included, and is written 0600. Not written when the plan has errors.")
	f.BoolVar(&c.force, "force", false, "overwrite an existing --output file")

	data, format, source := preloadRecipeForFlags(c.baseDir(), c.argv(), true, c.stdinSource())
	if data == nil {
		return f
	}
	c.tasksData = data
	c.tasksDataSource = source

	// The only error registerInputFlags still returns is an unreadable or
	// unparseable recipe, which leaves nothing to register. Run re-resolves the
	// recipe through loadRecipe and reports that properly, with the diagnostics
	// the raw bytes deserve, so swallowing it here costs nothing - the same
	// contract preloadRecipeForFlags already relies on. A malformed *input* no
	// longer reaches this line: it is registered anyway, and rejected by the
	// loader with a positioned diagnostic (#493).
	arguments, err := registerInputFlags(f, data, format)
	if err != nil {
		return f
	}
	c.arguments = arguments

	return f
}

func (c *PlanCommand) AutocompleteFlags() complete.Flags {
	return command.MergeAutocompleteFlags(
		c.Meta.AutocompleteFlags(command.FlagSetClient),
		complete.Flags{
			"--tasks":                taskFileAutocomplete(),
			"--tasks-format":         recipeFormatAutocomplete(),
			"--json":                 complete.PredictNothing,
			"--detailed-exitcode":    complete.PredictNothing,
			"--host":                 complete.PredictAnything,
			"--sudo":                 complete.PredictNothing,
			"--accept-new-host-keys": complete.PredictNothing,
			"--ssh-identity-file":    complete.PredictFiles("*"),
			"--ssh-option":           complete.PredictAnything,
			"--ignore-version":       complete.PredictNothing,
			"--tags":                 complete.PredictAnything,
			"--skip-tags":            complete.PredictAnything,
			"--vars-file":            complete.PredictFiles("*"),
			"--play":                 complete.PredictAnything,
			"--list-tasks":           complete.PredictNothing,
			"--output":               complete.PredictFiles("*"),
			"--force":                complete.PredictNothing,
		},
	)
}

// Run iterates every task in the parsed recipe, invokes Plan() (read-only
// by contract), and prints a one-line summary per task plus a final
// summary line.
//
// Exit codes (default):
//
//	0 - plan completed successfully (regardless of drift)
//	1 - read error, parse error, or read-state probe error
//	2 - an unknown flag or more than one recipe argument
//
// Exit codes (--detailed-exitcode):
//
//	0 - plan completed cleanly; no drift detected
//	1 - read error, parse error, read-state probe error (errors win), or an
//	    unknown flag or more than one recipe argument
//	2 - plan completed; at least one task reported drift
func (c *PlanCommand) Run(args []string) int {
	ran := false
	code := command.Execute(c, args, func(map[string]command.Argument) error {
		ran = true
		return exitStatus(c.run())
	})
	return detailedUsageExitCode(code, ran, args)
}

// run is the body of Run, once Execute has parsed the flags and arguments.
func (c *PlanCommand) run() int {
	flags := c.flags

	if err := c.checkOutputFlags(flags); err != nil {
		c.Ui.Error(err.Error())
		return 1
	}

	varsFileKeys, varsWarnings, err := applyVarsFiles(c.arguments, flags, c.varsFiles)
	if err != nil {
		c.Ui.Error(err.Error())
		return 1
	}
	// Warned about on stderr in every mode, --json included: the JSON stream
	// goes to stdout through the emitter, so this cannot land in it (#489).
	for _, w := range varsWarnings {
		c.Ui.Warn(w)
	}

	target, err := resolveSshFlags(os.Getenv, c.host, c.sudo, c.acceptNewHostKeys, c.sshIdentityFile, c.sshOptions)
	if err != nil {
		c.Ui.Error(err.Error())
		return 1
	}

	formatOverride, err := parseRecipeFormatFlag("--tasks-format", c.tasksFormatFlag)
	if err != nil {
		c.Ui.Error(err.Error())
		return 1
	}

	taskFile, err := resolveTaskFileArg(c.tasksFile, flags.Args())
	if err != nil {
		c.Ui.Error(err.Error())
		return 1
	}
	// The cached bytes are the ones FlagSet already read for this source
	// (see tasksData); for a --tasks URL this avoids a second HTTP fetch
	// of the same recipe.
	recipe, err := loadRecipe(c.baseDir(), taskFile, formatOverride, true, c.tasksData, c.tasksDataSource, c.stdinSource())
	if err != nil {
		c.Ui.Error(fmt.Sprintf("read error: %v", err))
		return 1
	}
	if msg := ambiguousTaskFileWarning(recipe.Path, recipe.Ambiguous); msg != "" {
		c.Ui.Warn(msg)
	}
	c.tasksFile = recipe.Path
	c.tasksFormat = recipe.Format
	data := recipe.Data

	userSet := userSetKeys(flags, varsFileKeys, c.arguments)

	inputCtx, sensitiveValues, err := buildInputContext(c.arguments, userSet)
	if err != nil {
		c.Ui.Error(err.Error())
		return 1
	}

	// Register the sensitive CLI/vars-file input values before the recipe is
	// parsed and rendered, so a template or parse error that interpolated one
	// of them is masked. Task-declared sensitive values are added once the
	// recipe parses (below).
	// The masker belongs to this run and goes out of scope with it, so there
	// is no teardown: the deferred clear this replaces is exactly what made a
	// second run in the same process lose its secrets.
	masker := subprocess.NewMasker(sensitiveValues...)

	// The session puts the target and masker on the run context, so every task
	// planned below routes to the same server without any of them holding a
	// reference to it - and a second run in the same process can carry a
	// different one. It also records every SSH connection the run opens, a
	// play's own `host:` included, and closes them all on the way out.
	// The session owns the version gate too, the way an sdk caller installs
	// it, so every context it hands out shares one version cache per target.
	var sessionOpts []subprocess.SessionOption
	if !c.ignoreVersion {
		sessionOpts = append(sessionOpts, tasks.SessionVersionGate())
	}
	session := subprocess.NewSession(masker, sessionOpts...)
	defer func() { _ = session.Close() }()
	ctx := session.Context(runContext(c.Ctx), target)

	plays, err := tasks.GetPlaysWithFormat(data, c.tasksFormat, inputCtx, userSet)
	if err != nil {
		c.Ui.Error(masker.String(fmt.Sprintf("task error: %v", err)))
		return 1
	}

	// Compute file-level input names from the *unfiltered* play list so
	// --play does not accidentally hide an inputs-only play whose
	// declared inputs the surviving play's when: depends on.
	fileLevelKeys := tasks.FileLevelInputNames(plays)

	selected, err := filterPlaysByName(masker, plays, c.play)
	if err != nil {
		// The hint names every play in the file, so a value any of their tasks
		// declares sensitive is in scope for this message - unlike the filtered
		// collection below, which deliberately leaves out a play --play
		// excluded. Registering the whole file costs nothing here: this branch
		// prints one line and returns.
		masker.Add(tasks.CollectPlaySensitiveValues(plays)...)
		c.Ui.Error(err.Error())
		return 1
	}
	plays = selected

	// Task-declared sensitive values join the input-level ones registered
	// above, ahead of the --list-tasks branch below: it renders the whole
	// resolved plan and returns without reaching the run loop. Collecting
	// from the filtered play list rather than the whole file keeps a value
	// that is only secret in a play --play excluded from masking output it
	// never appears in. The unmatched --play branch above is the one place
	// that collects from the whole file, and says why.
	masker.Add(tasks.CollectPlaySensitiveValues(plays)...)

	if c.listTasks {
		return renderListTasks(c.Ui, listTasksOptions{
			plays:         plays,
			includes:      c.tags,
			skips:         c.skipTags,
			fileLevelKeys: fileLevelKeys,
			userSet:       userSet,
			context:       inputCtx,
			jsonOut:       c.json,
			masker:        masker,
			target:        target,
		})
	}

	emitter := c.newEmitter(masker)
	// --output records the plan's events as it streams them, so the saved
	// fingerprint is exactly what this run showed.
	var recorder *recordingEmitter
	if c.output != "" {
		recorder = newRecordingEmitter(emitter, masker)
		emitter = recorder
	}

	walk := runPlanWalk(ctx, planWalkOptions{
		plays:         plays,
		target:        target,
		inputCtx:      inputCtx,
		userSet:       userSet,
		fileLevelKeys: fileLevelKeys,
		tags:          c.tags,
		skipTags:      c.skipTags,
		emitter:       emitter,
	})

	// An interrupt that lands mid-probe also fails that task, so the loop
	// leaves through the error path rather than its own cancellation check;
	// asking here catches every route out. See ApplyCommand.runExit.
	if ctx.Err() != nil {
		c.Ui.Error("run cancelled")
		return 1
	}
	if c.output != "" {
		// A plan that could not read every task is not a plan anyone can
		// review, so there is nothing to save; terraform refuses the same way.
		if walk.hasError {
			c.Ui.Error(fmt.Sprintf("plan has errors; not writing %s", c.output))
			return 1
		}
		saved := newSavedPlan(docketVersion(c.Version, &c.Meta), recipe, c.arguments, userSet, c.play, c.tags, c.skipTags, target, recorder.events)
		if err := writeSavedPlan(inDir(c.baseDir(), c.output), saved, c.Ui.Warn); err != nil {
			c.Ui.Error(fmt.Sprintf("could not write %s: %v", c.output, err))
			return 1
		}
		// stderr, so a --json stream on stdout stays nothing but events.
		c.Ui.Warn(fmt.Sprintf("Saved plan to %s", c.output))
	}
	if walk.hasError {
		return 1
	}
	if c.detailedExitCode && walk.hasDrift {
		return 2
	}
	return 0
}

// checkOutputFlags rejects the --output / --force combinations that cannot be
// honoured, before anything is read or probed. The existence check runs here
// rather than at write time so a missing --force costs no server round trips.
func (c *PlanCommand) checkOutputFlags(flags *flag.FlagSet) error {
	if flags.Changed("force") && !flags.Changed("output") {
		return fmt.Errorf("--force only applies to --output")
	}
	if !flags.Changed("output") {
		return nil
	}
	switch {
	case c.output == "":
		return fmt.Errorf("--output needs a path")
	case c.output == taskFileStdin:
		return fmt.Errorf("--output cannot be -; stdout carries the plan output, so name a file instead")
	case c.listTasks:
		return fmt.Errorf("--output cannot be used with --list-tasks; --list-tasks probes nothing, so there is no plan to save")
	}
	exists, err := pathExists(c.baseDir(), c.output)
	if err != nil {
		return err
	}
	if exists && !c.force {
		return fmt.Errorf("file %s already exists; pass --force to overwrite", c.output)
	}
	return nil
}

// planWalkOptions is everything runPlanWalk needs from the command that
// resolved the recipe.
type planWalkOptions struct {
	plays         []*tasks.Play
	target        subprocess.Target
	inputCtx      map[string]interface{}
	userSet       map[string]bool
	fileLevelKeys map[string]bool
	tags          []string
	skipTags      []string
	emitter       EventEmitter
}

// planWalkResult is the run-level verdict of a plan walk.
type planWalkResult struct {
	counts   PlanCounts
	hasError bool
	hasDrift bool
}

// runPlanWalk probes every play and task, emitting one event per play and
// task and a closing summary. It is the whole of `docket plan` once the recipe
// is resolved, and it is also how `docket apply --plan` checks a saved plan
// before running anything: one walk for both, so what plan printed and what
// apply compares can never drift apart.
func runPlanWalk(ctx context.Context, o planWalkOptions) planWalkResult {
	emitter := o.emitter
	start := time.Now()
	counts := PlanCounts{}
	hasError := false
	hasDrift := false
	playWhenExprCtx := buildEnvelopeExprContext(buildPlayWhenContext(o.inputCtx, o.fileLevelKeys, o.userSet))
	// registered + loopAccum carry the same role as in apply: predicates
	// in plan mode see `.registered.<name>` based on the
	// post-override synthesized TaskOutputState of prior tasks.
	// `ignore_errors` is a no-op in plan because plan never aborts the
	// run.
	registered := map[string]tasks.RegisteredValue{}
	loopAccum := loopRegisterAccumulator{}

playLoop:
	for _, play := range o.plays {
		// Checked per play as well as per task so a cancelled run does not
		// print the header of a play whose tasks will never be probed.
		if ctx.Err() != nil {
			break playLoop
		}
		if play.IsFileLevel() {
			// Inputs-only plays carry no tasks; their inputs are
			// already folded into fileLevelKeys above. They produce
			// no output and do not count toward play totals.
			continue
		}
		if play.HasWhen() {
			ok, err := tasks.EvalBool(play.WhenProgram(), playWhenExprCtx)
			if err != nil {
				counts.PlaysSkipped++
				hasError = true
				emitter.PlaySkipped(play.Name, fmt.Sprintf("%s (error: %v)", play.When, err))
				continue
			}
			if !ok {
				counts.PlaysSkipped++
				emitter.PlaySkipped(play.Name, play.When)
				continue
			}
		}

		// A play may send its tasks somewhere other than the run-wide
		// target. Resolving here and deriving a child context is the whole
		// of the per-play routing: the tasks below read the target off the
		// context they are handed and need to know nothing about plays.
		playTarget := play.ResolveTarget(o.target)
		playCtx := subprocess.ContextWithTarget(ctx, playTarget)

		emitter.PlayStart(play.Name, playTarget.Host)

		playExprCtx := buildEnvelopeExprContext(tasks.BuildPerPlayContext(o.inputCtx, play.Inputs, o.userSet))

		pc := &planContext{
			ctx:         playCtx,
			play:        play,
			playExprCtx: playExprCtx,
			registered:  registered,
			loopAccum:   loopAccum,
			emitter:     emitter,
			counts:      &counts,
		}

		for _, name := range tasks.FilterByTags(play.Tasks, o.tags, o.skipTags) {
			if ctx.Err() != nil {
				break playLoop
			}
			env := play.Tasks.GetEnvelope(name)
			outcome := planTask(env, name, pc, nil, "")
			if outcome.errored {
				hasError = true
			}
			if outcome.drift {
				hasDrift = true
			}
		}
	}

	emitter.PlanSummary(counts, time.Since(start))
	return planWalkResult{counts: counts, hasError: hasError, hasDrift: hasDrift}
}

// newEmitter constructs the EventEmitter for this run. --json builds a
// JSONEmitter; otherwise the human Formatter is used.
func (c *PlanCommand) newEmitter(masker *subprocess.Masker) EventEmitter {
	if c.json {
		return NewJSONEmitter(c.Ui, masker)
	}
	return NewFormatter(c.Ui, false, c.IsQuiet(), masker)
}

// planContext bundles the run-wide plan state per-task helpers share so
// planTask / planLeaf / planGroup signatures stay tractable.
type planContext struct {
	// ctx is the run context. Every task this play plans is probed under it,
	// so cancelling it stops the run rather than only the probe in flight.
	ctx         context.Context
	play        *tasks.Play
	playExprCtx map[string]interface{}
	registered  map[string]tasks.RegisteredValue
	loopAccum   loopRegisterAccumulator
	emitter     EventEmitter
	counts      *PlanCounts
}

// planTaskOutcome is the per-task verdict the plan loop reads back. The
// errored / drift flags drive the run-level hasError / hasDrift booleans
// the executor uses to compute the exit code; the synthesized state is
// propagated up to a parent group walker so a rescue child's predicates
// can reference `.failed_task`.
type planTaskOutcome struct {
	state   tasks.TaskOutputState
	errored bool
	drift   bool
	skipped bool
}

// planTask plans one envelope - leaf or group. The phase string labels
// child events emitted from a group walk ("block", "rescue", "always");
// top-level callers pass "". failedTask is non-nil only when called
// from a rescue walker so the rescue child's predicates can reference
// `.failed_task`.
func planTask(env *tasks.TaskEnvelope, name string, pc *planContext, failedTask interface{}, phase string) planTaskOutcome {
	if env.IsGroup() {
		return planGroup(env, name, pc, failedTask, phase)
	}
	return planLeaf(env, name, pc, failedTask, phase)
}

// planLeaf runs a single non-group envelope through Plan() with the
// post-override pipeline mirroring apply.
func planLeaf(env *tasks.TaskEnvelope, name string, pc *planContext, failedTask interface{}, phase string) planTaskOutcome {
	taskStart := time.Now()

	if env.HasWhen() {
		ok, err := tasks.EvalBool(env.WhenProgram(), envelopeExprContext(pc.playExprCtx, env, nil, pc.registered, failedTask))
		if err != nil {
			pc.counts.Tasks++
			pc.counts.Errors++
			pc.emitter.PlanTask(PlanTaskEvent{
				Play:      pc.play.Name,
				Name:      name,
				Phase:     phase,
				WhenError: err,
				Duration:  time.Since(taskStart),
				Timestamp: time.Now().UTC(),
			})
			return planTaskOutcome{errored: true}
		}
		if !ok {
			pc.counts.Tasks++
			pc.counts.Skipped++
			pc.emitter.PlanTask(PlanTaskEvent{
				Play:      pc.play.Name,
				Name:      name,
				Phase:     phase,
				Skipped:   true,
				Duration:  time.Since(taskStart),
				Timestamp: time.Now().UTC(),
			})
			return planTaskOutcome{skipped: true}
		}
	}

	if msg := tasks.TaskDeprecation(env.Task); msg != "" {
		pc.emitter.TaskWarning(pc.play.Name, name, "deprecated", msg)
	}

	var result tasks.PlanResult
	if err := tasks.CheckMinimumVersions(pc.ctx, env.TypeName, env.Task); err != nil {
		result = tasks.PlanResult{Status: tasks.PlanStatusError, Error: ignoreVersionHint(err)}
	} else {
		result = env.Task.Plan(pc.ctx)
	}
	pc.counts.Tasks++

	// Probe diagnostics raised during planning surface as informational
	// warning lines/events above the task's own result line.
	// They render through tasks.Diagnostics, as an sdk caller's do.
	for _, d := range tasks.Diagnostics(pc.ctx, result) {
		if d.Severity == tasks.DiagnosticWarning {
			pc.emitter.TaskWarning(pc.play.Name, name, d.Reason, d.Message)
		}
	}

	synth := tasks.TaskOutputState{
		Changed:      !result.InSync,
		Error:        result.Error,
		State:        result.DesiredState,
		DesiredState: result.DesiredState,
		Commands:     result.Commands,
		Stdout:       result.Stdout,
		Stderr:       result.Stderr,
		ExitCode:     result.ExitCode,
	}
	postState, overrideErr := applyEnvelopeOverrides(env, synth, pc.playExprCtx, pc.registered, failedTask)
	if overrideErr != nil {
		pc.counts.Errors++
		pc.emitter.PlanTask(PlanTaskEvent{
			Play:      pc.play.Name,
			Name:      name,
			Phase:     phase,
			WhenError: overrideErr,
			Duration:  time.Since(taskStart),
			Timestamp: time.Now().UTC(),
		})
		return planTaskOutcome{errored: true}
	}
	synth = postState
	recordRegister(env, synth, pc.loopAccum, pc.registered)

	result.Error = synth.Error
	result.InSync = !synth.Changed && synth.Error == nil
	result.Status = planStatusForVerdict(result)

	out := planTaskOutcome{state: synth}
	switch {
	case result.Error != nil:
		pc.counts.Errors++
		out.errored = true
	case result.InSync:
		pc.counts.InSync++
	default:
		pc.counts.WouldChange++
		out.drift = true
	}

	pc.emitter.PlanTask(PlanTaskEvent{
		Play:      pc.play.Name,
		Name:      name,
		Phase:     phase,
		Result:    result,
		Duration:  time.Since(taskStart),
		Timestamp: time.Now().UTC(),
	})
	return out
}

// planStatusForVerdict recomputes the drift marker after envelope
// overrides (changed_when / failed_when) may have flipped the InSync /
// Error verdict, so the marker and JSON status agree with it (#313). It
// is called with result.Error / result.InSync already set to the
// post-override verdict but result.Status still at the value Plan()
// returned. A probe error is `!`; an in-sync task is `ok`; otherwise the
// task would change and keeps its original create/destroy/modify marker,
// defaulting to modify when the pre-override marker was ok/error/empty.
func planStatusForVerdict(r tasks.PlanResult) tasks.PlanStatus {
	switch {
	case r.Error != nil:
		return tasks.PlanStatusError
	case r.InSync:
		return tasks.PlanStatusOK
	default:
		switch r.Status {
		case tasks.PlanStatusCreate, tasks.PlanStatusDestroy, tasks.PlanStatusModify:
			return r.Status
		default:
			return tasks.PlanStatusModify
		}
	}
}

// planGroup plans a try/catch/finally group entry (#211). Block
// children plan unconditionally. Rescue and always children only plan
// when at least one block child reports drift or a probe error, since
// Plan() never triggers an apply-time error and walking
// rescue/always when no block child is going to change is misleading
// noise. The group's own envelope predicates apply to the synthesized
// outcome the same way they do for a leaf task.
func planGroup(env *tasks.TaskEnvelope, name string, pc *planContext, failedTask interface{}, phase string) planTaskOutcome {
	taskStart := time.Now()

	if env.HasWhen() {
		ok, err := tasks.EvalBool(env.WhenProgram(), envelopeExprContext(pc.playExprCtx, env, nil, pc.registered, failedTask))
		if err != nil {
			pc.counts.Tasks++
			pc.counts.Errors++
			pc.emitter.PlanTask(PlanTaskEvent{
				Play:      pc.play.Name,
				Name:      name,
				Phase:     phase,
				Group:     true,
				WhenError: err,
				Duration:  time.Since(taskStart),
				Timestamp: time.Now().UTC(),
			})
			return planTaskOutcome{errored: true}
		}
		if !ok {
			pc.counts.Tasks++
			pc.counts.Skipped++
			pc.emitter.PlanTask(PlanTaskEvent{
				Play:      pc.play.Name,
				Name:      name,
				Phase:     phase,
				Group:     true,
				Skipped:   true,
				Duration:  time.Since(taskStart),
				Timestamp: time.Now().UTC(),
			})
			return planTaskOutcome{skipped: true}
		}
	}

	var (
		anyChanged       bool
		anyDrift         bool
		blockFailedState tasks.TaskOutputState
		blockFailed      bool
		lastChildState   tasks.TaskOutputState
	)
	for i, child := range env.Block {
		if pc.ctx.Err() != nil {
			break
		}
		childName := child.Name
		if childName == "" {
			childName = fmt.Sprintf("%s.block[%d]", name, i)
		}
		childOutcome := planTask(child, childName, pc, nil, "block")
		if childOutcome.state.Changed {
			anyChanged = true
		}
		lastChildState = childOutcome.state
		if childOutcome.errored && !blockFailed {
			blockFailed = true
			blockFailedState = childOutcome.state
		}
		if childOutcome.drift {
			anyDrift = true
		}
	}

	walkRescueAlways := blockFailed || anyDrift
	if walkRescueAlways {
		var failedTaskCtx interface{}
		if blockFailed {
			failedTaskCtx = blockFailedState
		}
		for i, child := range env.Rescue {
			if pc.ctx.Err() != nil {
				break
			}
			childName := child.Name
			if childName == "" {
				childName = fmt.Sprintf("%s.rescue[%d]", name, i)
			}
			childOutcome := planTask(child, childName, pc, failedTaskCtx, "rescue")
			if childOutcome.state.Changed {
				anyChanged = true
			}
			lastChildState = childOutcome.state
		}
		for i, child := range env.Always {
			if pc.ctx.Err() != nil {
				break
			}
			childName := child.Name
			if childName == "" {
				childName = fmt.Sprintf("%s.always[%d]", name, i)
			}
			childOutcome := planTask(child, childName, pc, nil, "always")
			if childOutcome.state.Changed {
				anyChanged = true
			}
			lastChildState = childOutcome.state
		}
	}

	groupSynth := tasks.TaskOutputState{
		Changed:      anyChanged,
		DesiredState: lastChildState.DesiredState,
		State:        lastChildState.DesiredState,
		Stdout:       lastChildState.Stdout,
		Stderr:       lastChildState.Stderr,
		ExitCode:     lastChildState.ExitCode,
		Commands:     lastChildState.Commands,
	}
	if blockFailed && len(env.Rescue) == 0 {
		groupSynth.Error = blockFailedState.Error
	}

	postState, overrideErr := applyEnvelopeOverrides(env, groupSynth, pc.playExprCtx, pc.registered, failedTask)
	if overrideErr != nil {
		pc.counts.Errors++
		pc.emitter.PlanTask(PlanTaskEvent{
			Play:      pc.play.Name,
			Name:      name,
			Phase:     phase,
			Group:     true,
			WhenError: overrideErr,
			Duration:  time.Since(taskStart),
			Timestamp: time.Now().UTC(),
		})
		return planTaskOutcome{errored: true}
	}
	groupSynth = postState
	recordRegister(env, groupSynth, pc.loopAccum, pc.registered)
	pc.counts.Tasks++

	result := tasks.PlanResult{
		Error:        groupSynth.Error,
		InSync:       !groupSynth.Changed && groupSynth.Error == nil,
		DesiredState: groupSynth.DesiredState,
		Commands:     groupSynth.Commands,
		Stdout:       groupSynth.Stdout,
		Stderr:       groupSynth.Stderr,
		ExitCode:     groupSynth.ExitCode,
	}
	if !result.InSync && result.Error == nil {
		result.Status = tasks.PlanStatusModify
		result.Reason = "block: would mutate state"
	}
	out := planTaskOutcome{state: groupSynth}
	switch {
	case result.Error != nil:
		pc.counts.Errors++
		out.errored = true
	case result.InSync:
		pc.counts.InSync++
	default:
		pc.counts.WouldChange++
		out.drift = true
	}

	pc.emitter.PlanTask(PlanTaskEvent{
		Play:      pc.play.Name,
		Name:      name,
		Phase:     phase,
		Group:     true,
		Result:    result,
		Duration:  time.Since(taskStart),
		Timestamp: time.Now().UTC(),
	})
	return out
}

// argv returns the argv this command resolves its pre-parse flags from.
func (c *PlanCommand) argv() []string { return commandArgv(c.Argv) }

// stdinSource returns this command's memoized standard-input reader, creating
// it on first use. One per command: the recipe is read more than once per
// invocation (FlagSet, Run, and Help on a flag error) but standard input only
// yields its bytes once.
func (c *PlanCommand) stdinSource() *stdinRecipeSource {
	if c.stdin == nil {
		c.stdin = newStdinRecipeSource(c.Stdin)
	}
	return c.stdin
}

// baseDir returns the directory this command resolves relative paths against.
func (c *PlanCommand) baseDir() string { return c.BaseDir }

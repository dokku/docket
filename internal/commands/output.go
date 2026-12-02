package commands

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/dokku/docket/internal/subprocess"
	"github.com/dokku/docket/internal/tasks"
	"github.com/fatih/color"
	"github.com/mitchellh/cli"
)

// EventEmitter is the structured event sink consumed by `apply` and `plan`.
// Both the human Formatter and the JSONEmitter implement it. The executor
// in apply.go / plan.go constructs the right emitter at the top of Run()
// based on the --json flag and funnels each per-task branch through the
// interface so the two output modes stay in lock-step.
type EventEmitter interface {
	// PlayStart announces the beginning of a play. host is the optional
	// remote host annotation, "" for local execution.
	PlayStart(name, host string)
	// PlaySkipped announces a play that was filtered out by its `when:`
	// predicate. whenSrc is the raw expr source so the human formatter
	// can quote it back at the user.
	PlaySkipped(name, whenSrc string)
	// ApplyTask emits one event per task in an `apply` run.
	ApplyTask(ev ApplyTaskEvent)
	// PlanTask emits one event per task in a `plan` run.
	PlanTask(ev PlanTaskEvent)
	// TaskWarning emits a non-fatal warning associated with a task, such
	// as a task-type deprecation notice or a property probe diagnostic. It
	// does not affect task counts or exit codes. reason is a stable machine
	// key ("deprecated", or a tasks.WarnReason* value) the JSON emitter
	// surfaces and the human emitter maps to a marker. The warning is
	// emitted before the per-task event so it appears above the task's
	// result line.
	TaskWarning(play, name, reason, message string)
	// ApplySummary emits the end-of-run footer for `apply`.
	ApplySummary(c ApplyCounts, d time.Duration)
	// PlanSummary emits the end-of-run footer for `plan`.
	PlanSummary(c PlanCounts, d time.Duration)
}

// ApplyTaskEvent describes a single task outcome from an apply run. The
// run-loop in internal/commands/apply.go populates this once per task and hands it
// to the active emitter; the emitter decides how to render it.
type ApplyTaskEvent struct {
	// Play is the name of the enclosing play (today always "tasks").
	Play string
	// Name is the task's envelope name.
	Name string
	// State is the post-execute state returned by Task.Execute.
	// Zero-value State is acceptable for the WhenError / Skipped branches.
	State tasks.TaskOutputState
	// WhenError, when non-nil, indicates the `when:` predicate raised an
	// expr error and the task did not run. Mutually exclusive with the
	// other branches.
	WhenError error
	// Skipped indicates the `when:` predicate evaluated to false and the
	// task was filtered out. Mutually exclusive with the other branches.
	Skipped bool
	// SkipReason carries a short human-readable annotation rendered as a
	// parenthetical suffix after the [skipped] marker. Set when the
	// skip is driven by something other than `when:` (e.g.
	// "before --start-at-task"). Empty for plain `when:`-driven skips so
	// the line stays terse.
	SkipReason string
	// InvalidState, when true, indicates Execute reported success but the
	// final State did not match DesiredState; treated as an error in
	// counts and exit logic.
	InvalidState bool
	// Ignored, when true, indicates the task errored but `ignore_errors:
	// true` suppressed the fatal-exit decision. The event is still
	// emitted with the `[error]` marker so the user sees what failed,
	// but the run continues and the error does not count toward the
	// summary.
	Ignored bool
	// Phase labels group children (#211): "block", "rescue", or
	// "always". Empty for top-level tasks and for the group's own
	// summary event. The formatter indents children one level and
	// surfaces the phase as a marker on the continuation line; the
	// JSON emitter exposes the same value under a `phase` key.
	Phase string
	// Group, when true, marks the event as a group summary (#211)
	// rather than a leaf or child task. The formatter renders these
	// with a `(group)` annotation so the user can spot the group's
	// own outcome at a glance.
	Group bool
	// Duration is the wall-clock time Execute took (or zero for the
	// when-skipped / when-error branches).
	Duration time.Duration
	// Timestamp is when the event was produced (UTC). The JSON emitter
	// serialises this as the `ts` field; the human emitter ignores it.
	Timestamp time.Time
}

// PlanTaskEvent describes a single task outcome from a plan run.
type PlanTaskEvent struct {
	Play      string
	Name      string
	Result    tasks.PlanResult
	WhenError error
	Skipped   bool
	// Phase labels group children (#211): "block", "rescue", or
	// "always". Empty for top-level tasks and for the group's own
	// summary event.
	Phase string
	// Group, when true, marks the event as a group summary (#211).
	Group bool
	Duration  time.Duration
	Timestamp time.Time
}

// Marker is the bracketed status marker that prefixes a task line. The
// concrete strings (without brackets) match the conventions documented
// in issue #202: apply uses ok/changed/skipped/error, plan uses
// ok/+/~/-/!.
type Marker string

const (
	// Apply markers
	MarkerOK      Marker = "ok"
	MarkerChanged Marker = "changed"
	MarkerSkipped Marker = "skipped"
	MarkerError   Marker = "error"

	// Plan markers (PlanStatusOK reuses MarkerOK)
	MarkerCreate     Marker = "+"
	MarkerModify     Marker = "~"
	MarkerDestroy    Marker = "-"
	MarkerProbeError Marker = "!"

	// MarkerDeprecated prefixes a TaskWarning line emitted when a task
	// type implements DeprecationDocer. Distinct from the apply/plan
	// markers because the warning is informational and does not feed
	// the run counts or exit code.
	MarkerDeprecated Marker = "deprecated"

	// MarkerWarning prefixes a TaskWarning line for a non-deprecation
	// diagnostic (for example a property probe that found no matching
	// report key). Like MarkerDeprecated it is informational and does not
	// feed the run counts or exit code.
	MarkerWarning Marker = "warning"
)

// markerWidth is the fixed column width that every bracketed marker is
// padded to. Wide enough for the longest marker `[changed]` (9 chars)
// plus a trailing space.
const markerWidth = 10

// continuationIndent matches markerWidth so continuation lines align
// under the task name column.
var continuationIndent = strings.Repeat(" ", markerWidth)

// ApplyCounts holds the running totals printed by the apply summary
// line.
type ApplyCounts struct {
	Tasks        int
	Changed      int
	OK           int
	Skipped      int
	Errors       int
	PlaysSkipped int
}

// PlanCounts holds the running totals printed by the plan summary line.
type PlanCounts struct {
	Tasks        int
	WouldChange  int
	InSync       int
	Skipped      int
	Errors       int
	PlaysSkipped int
}

// Formatter renders the structured per-task output for `apply` and
// `plan`. It owns marker padding, color decisions, and the play /
// summary line shapes so both subcommands stay visually consistent.
//
// Color is resolved once at construction. It follows the framework's
// decision when the Ui reports one (--no-color, NO_COLOR,
// DOCKET_NO_COLOR, FORCE_COLOR, stdout-isatty), and otherwise honours
// NO_COLOR plus stdout-isatty, matching fatih/color's defaults. A Ui
// that is not the real terminal Ui (e.g. cli.MockUi in tests) reports
// nothing, so color stays off and test assertions stay stable.
//
// Under quiet, play headers and the lines of tasks that are ok or
// skipped are left out, with their continuation lines; changed, error
// and warning lines and the summary still print.
type Formatter struct {
	ui      cli.Ui
	verbose bool
	quiet   bool
	color   bool
	paint   map[Marker]*color.Color
	// masker holds the run's sensitive values. An emitter renders text at
	// points that have no context to carry one, so it is handed the run's
	// masker at construction instead. A nil masker masks nothing, which is
	// what a caller that registered no secrets wants.
	masker  *subprocess.Masker
	// hidden is set while the last task line was left out under quiet, so
	// its continuation lines are left out with it.
	hidden bool
}

// NewFormatter constructs a Formatter bound to the given Ui. verbose
// controls whether `→`-prefixed continuation lines are emitted under
// each task line in apply mode; quiet leaves out play headers and the
// lines of tasks that are ok or skipped.
func NewFormatter(ui cli.Ui, verbose bool, quiet bool, masker *subprocess.Masker) *Formatter {
	return &Formatter{
		ui:      ui,
		verbose: verbose,
		quiet:   quiet,
		color:   stdoutColor(ui, os.Stdout),
		masker:  masker,
		paint:   newPaintMap(),
	}
}

// newPaintMap builds this formatter's own marker colors. Each one has
// color explicitly enabled, because a `*color.Color` left on its default
// otherwise consults the package-global `color.NoColor` at print time -
// which would put a second, process-wide switch behind `f.color` and make
// a parallel test that flips it a data race. `f.color` is the only switch.
func newPaintMap() map[Marker]*color.Color {
	paint := map[Marker]*color.Color{
		MarkerOK:         color.New(color.FgGreen),
		MarkerChanged:    color.New(color.FgYellow),
		MarkerSkipped:    color.New(color.Faint),
		MarkerError:      color.New(color.FgRed),
		MarkerCreate:     color.New(color.FgGreen),
		MarkerModify:     color.New(color.FgYellow),
		MarkerDestroy:    color.New(color.FgRed),
		MarkerProbeError: color.New(color.FgRed),
		MarkerDeprecated: color.New(color.FgYellow, color.Faint),
		MarkerWarning:    color.New(color.FgYellow, color.Faint),
	}
	for _, c := range paint {
		c.EnableColor()
	}
	return paint
}

// TaskWarning renders a `[<marker>] <name>  (<message>)` line above the
// task's result line. It is informational, so the line goes to
// Ui.Output (not Ui.Error) and does not affect counts. The marker is
// `[deprecated]` for a deprecation notice and `[warning]` for any other
// diagnostic. The message is masked against the global sensitive set.
func (f *Formatter) TaskWarning(_, name, reason, message string) {
	if message == "" {
		return
	}
	marker := MarkerWarning
	if reason == "deprecated" {
		marker = MarkerDeprecated
	}
	suffix := "(" + message + ")"
	f.TaskLine(marker, name, suffix)
}

// Verbose reports whether the formatter is in verbose mode.
func (f *Formatter) Verbose() bool { return f.verbose }

// PlayHeader emits a `==> Play: <name>` line above the per-task
// listing. Used once per play; until #208 lands, callers emit one
// header per run.
func (f *Formatter) PlayHeader(name string) {
	if f.quiet {
		return
	}
	f.ui.Output(fmt.Sprintf("==> Play: %s", f.masker.String(name)))
}

// PlayHeaderWithHost is like PlayHeader but appends a `(host: <name>)`
// annotation when the apply/plan run targets a remote dokku host
// (DOKKU_HOST set). When host is empty it delegates to PlayHeader so
// callers can pass `os.Getenv("DOKKU_HOST")` unconditionally.
func (f *Formatter) PlayHeaderWithHost(name, host string) {
	if f.quiet {
		return
	}
	if host == "" {
		f.PlayHeader(name)
		return
	}
	f.ui.Output(fmt.Sprintf("==> Play: %s  (host: %s)", f.masker.String(name), host))
}

// PlayStart satisfies EventEmitter; delegates to PlayHeaderWithHost.
func (f *Formatter) PlayStart(name, host string) {
	f.PlayHeaderWithHost(name, host)
}

// PlaySkipped renders a `==> Play: <name>  (skipped: when "<src>")`
// line for a play whose `when:` predicate evaluated to false. whenSrc
// is the raw expr source; the formatter quotes it back so the user can
// see which predicate caused the skip. Both the name and whenSrc are
// masked against the global sensitive value set: a play predicate can
// sigil-interpolate a sensitive input, so whenSrc (and the same string
// wrapped with an eval error by apply/plan) may contain the literal
// secret.
func (f *Formatter) PlaySkipped(name, whenSrc string) {
	if f.quiet {
		return
	}
	name = f.masker.String(name)
	if whenSrc == "" {
		f.ui.Output(fmt.Sprintf("==> Play: %s  (skipped)", name))
		return
	}
	f.ui.Output(fmt.Sprintf("==> Play: %s  (skipped: when %q)", name, f.masker.String(whenSrc)))
}

// ApplyTask renders one apply task line plus optional continuations,
// matching the legacy formatter dispatch in internal/commands/apply.go.
func (f *Formatter) ApplyTask(ev ApplyTaskEvent) {
	displayName := decoratePhaseName(ev.Name, ev.Phase, ev.Group)
	switch {
	case ev.WhenError != nil:
		f.TaskLine(MarkerError, displayName, "")
		f.Continuation('!', fmt.Sprintf("when expression error: %v", ev.WhenError))
	case ev.Skipped:
		suffix := ""
		if ev.SkipReason != "" {
			suffix = "(" + ev.SkipReason + ")"
		}
		f.TaskLine(MarkerSkipped, displayName, suffix)
	case ev.State.Error != nil:
		suffix := ""
		if ev.Ignored {
			suffix = "(ignored)"
		}
		f.TaskLine(MarkerError, displayName, suffix)
		d := resultError(f.masker, ev.State)
		f.Continuation('!', errorText(d))
		// Stderr already surfaces via the dokku-prefixed continuation:
		// subprocess.CallExecCommand wraps stderr into the error itself.
		// Stdout is otherwise lost on the error path.
		if d.Stdout != "" {
			f.Continuation('!', d.Stdout)
		}
		if f.verbose {
			for _, cmd := range ev.State.Commands {
				f.Continuation('\u2192', cmd)
			}
		}
	case ev.InvalidState:
		suffix := ""
		if ev.Ignored {
			suffix = "(ignored)"
		}
		f.TaskLine(MarkerError, displayName, suffix)
		f.Continuation('!', fmt.Sprintf("invalid state: expected=%v actual=%v", ev.State.DesiredState, ev.State.State))
	case ev.State.Changed:
		f.TaskLine(MarkerChanged, displayName, "")
		if f.verbose {
			for _, cmd := range ev.State.Commands {
				f.Continuation('\u2192', cmd)
			}
		}
	default:
		f.TaskLine(MarkerOK, displayName, "")
		if f.verbose {
			for _, cmd := range ev.State.Commands {
				f.Continuation('\u2192', cmd)
			}
		}
	}
}

// PlanTask renders one plan task line plus optional continuations,
// matching the legacy formatter dispatch in internal/commands/plan.go.
func (f *Formatter) PlanTask(ev PlanTaskEvent) {
	displayName := decoratePhaseName(ev.Name, ev.Phase, ev.Group)
	switch {
	case ev.WhenError != nil:
		f.TaskLine(MarkerProbeError, displayName, fmt.Sprintf("(when expression error: %v)", ev.WhenError))
	case ev.Skipped:
		f.TaskLine(MarkerSkipped, displayName, "(when: false)")
	case ev.Result.Error != nil:
		f.TaskLine(MarkerProbeError, displayName, fmt.Sprintf("(%s)", errorText(resultError(f.masker, ev.Result))))
	case ev.Result.InSync:
		f.TaskLine(MarkerOK, displayName, "(in sync)")
	default:
		marker := Marker(ev.Result.Status)
		if marker == "" {
			marker = Marker(tasks.PlanStatusModify)
		}
		suffix := ""
		if ev.Result.Reason != "" {
			suffix = "(" + ev.Result.Reason + ")"
		}
		f.TaskLine(marker, displayName, suffix)
		for _, m := range ev.Result.Mutations {
			f.Continuation('-', m)
		}
	}
}

// decoratePhaseName prefixes a group child's display name with its
// clause label and tags a group's own summary line with `(group)` so
// the user can distinguish nested events from the rest of the play.
// Top-level non-group tasks pass through unchanged.
func decoratePhaseName(name, phase string, group bool) string {
	if phase != "" {
		name = fmt.Sprintf("[%s] %s", phase, name)
	}
	if group {
		name = name + "  (group)"
	}
	return name
}

// PrefixErrorMessage prepends `ssh:` or `dokku:` to err.Error() based
// on whether err unwraps to a *subprocess.SSHError. The saved plan
// records a probe error with it. It renders err through
// tasks.Diagnostics, as every error the run stream prints is, and masks
// nothing.
func PrefixErrorMessage(err error) string {
	if err == nil {
		return ""
	}
	return errorText(resultError(nil, err))
}

// resultError returns the error diagnostic tasks.Diagnostics reports for
// result - a PlanResult, a TaskOutputState or an error - masked with masker.
// The human and JSON emitters both render a task's error from it, so the two
// stay in step with each other and with what an sdk caller is shown. It is the
// zero Diagnostic when result carries no error.
func resultError(masker *subprocess.Masker, result any) tasks.Diagnostic {
	ctx := subprocess.ContextWithMasker(context.Background(), masker)
	for _, d := range tasks.Diagnostics(ctx, result) {
		if d.Severity == tasks.DiagnosticError {
			return d
		}
	}
	return tasks.Diagnostic{}
}

// errorText is how the run stream prints an error diagnostic: its message
// behind `ssh:` for a failure of the ssh transport (connect, auth, host key)
// and `dokku:` for anything else.
func errorText(d tasks.Diagnostic) string {
	if d.Reason == tasks.DiagnosticReasonSSH {
		return "ssh: " + d.Message
	}
	return "dokku: " + d.Message
}

// TaskLine emits one structured task line: a colored, bracketed,
// padded marker followed by the task name. suffix, when non-empty, is
// appended after two spaces (matching the legacy plan-line layout).
//
// Errored task lines are routed through Ui.Error so they land on stderr
// and inherit the cli-skeleton error styling. Both the name and the
// suffix are masked against the global sensitive value set: the name can
// carry a secret via a loop expansion (`… (item=<value>)`), and the
// suffix can carry a secret via a plan reason or stderr context.
func (f *Formatter) TaskLine(m Marker, name, suffix string) {
	f.hidden = f.quiet && (m == MarkerOK || m == MarkerSkipped)
	if f.hidden {
		return
	}
	marker := f.paintMarker(m)
	line := marker + f.masker.String(name)
	if suffix != "" {
		line = line + "  " + f.masker.String(suffix)
	}
	if m == MarkerError || m == MarkerProbeError {
		f.ui.Error(line)
		return
	}
	f.ui.Output(line)
}

// Continuation emits an indented continuation line under the most
// recent task line. prefix is the leading rune (`!` for errors,
// `→` for the verbose command echo, `-` for plan mutation items).
// Each line of `body` is emitted as its own continuation so multi-line
// stderr renders cleanly under the marker column. The body is masked
// against the global sensitive value set before output.
func (f *Formatter) Continuation(prefix rune, body string) {
	if body == "" || f.hidden {
		return
	}
	body = f.masker.String(body)
	for _, line := range strings.Split(strings.TrimRight(body, "\n"), "\n") {
		out := fmt.Sprintf("%s%c %s", continuationIndent, prefix, line)
		f.ui.Output(out)
	}
}

// ApplySummary emits the blank line and `Summary: ...` footer that
// follows an apply run. elapsed is rendered with one decimal of
// seconds, matching the spec in issue #202.
//
// When one or more plays were filtered out by their `when:` predicate
// (#208), an extra `· N play(s) skipped` segment is appended before the
// duration so the user sees both the per-task skip count and the
// per-play skip count.
func (f *Formatter) ApplySummary(c ApplyCounts, elapsed time.Duration) {
	errWord := "errors"
	if c.Errors == 1 {
		errWord = "error"
	}
	playSegment := ""
	if c.PlaysSkipped > 0 {
		playWord := "plays"
		if c.PlaysSkipped == 1 {
			playWord = "play"
		}
		playSegment = fmt.Sprintf(" · %d %s skipped", c.PlaysSkipped, playWord)
	}
	f.ui.Output("")
	f.ui.Output(fmt.Sprintf(
		"Summary: %d tasks · %d changed · %d ok · %d skipped · %d %s%s  (took %.1fs)",
		c.Tasks, c.Changed, c.OK, c.Skipped, c.Errors, errWord, playSegment, elapsed.Seconds(),
	))
}

// PlanSummary emits the blank line and `Plan: ...` footer that
// follows a plan run. The format intentionally matches the legacy
// shape so existing CI consumers (and the bats partial-match
// assertions in tests/bats/plan.bats) keep working. The skipped
// count is appended only when at least one task was filtered out by
// `when:`, so recipes that do not exercise envelope predicates still
// produce the legacy summary.
//
// The elapsed duration is accepted for parity with ApplySummary and
// EventEmitter, but the human plan summary line does not render it
// (the legacy format omits timing). The JSON emitter consumes it.
func (f *Formatter) PlanSummary(c PlanCounts, _ time.Duration) {
	f.ui.Output("")
	playSegment := ""
	if c.PlaysSkipped > 0 {
		playWord := "plays"
		if c.PlaysSkipped == 1 {
			playWord = "play"
		}
		playSegment = fmt.Sprintf(", %d %s skipped", c.PlaysSkipped, playWord)
	}
	if c.Skipped > 0 {
		f.ui.Output(fmt.Sprintf(
			"Plan: %d task(s); %d would change, %d in sync, %d skipped, %d error(s)%s.",
			c.Tasks, c.WouldChange, c.InSync, c.Skipped, c.Errors, playSegment,
		))
		return
	}
	f.ui.Output(fmt.Sprintf(
		"Plan: %d task(s); %d would change, %d in sync, %d error(s)%s.",
		c.Tasks, c.WouldChange, c.InSync, c.Errors, playSegment,
	))
}

// paintMarker pads the bracketed marker text to markerWidth and applies
// color when enabled.
func (f *Formatter) paintMarker(m Marker) string {
	text := fmt.Sprintf("[%s]", string(m))
	pad := markerWidth - len(text)
	if pad < 1 {
		pad = 1
	}
	padded := text + strings.Repeat(" ", pad)
	if !f.color {
		return padded
	}
	if c, ok := f.paint[m]; ok {
		// Only color the bracketed text; keep trailing whitespace
		// uncolored so the indent is unaffected by ANSI resets.
		return c.Sprint(text) + strings.Repeat(" ", pad)
	}
	return padded
}

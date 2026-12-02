package commands

import (
	"bytes"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/dokku/docket/internal/subprocess"

	"github.com/mitchellh/cli"
	flag "github.com/spf13/pflag"
)

func TestHasDetailedExitCode(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		args []string
		want bool
	}{
		"absent":             {[]string{"--json", "--bogus"}, false},
		"bare":               {[]string{"--bogus", "--detailed-exitcode"}, true},
		"true":               {[]string{"--detailed-exitcode=true"}, true},
		"one":                {[]string{"--detailed-exitcode=1"}, true},
		"false":              {[]string{"--detailed-exitcode=false"}, false},
		"last one wins":      {[]string{"--detailed-exitcode", "--detailed-exitcode=false"}, false},
		"after terminator":   {[]string{"--", "--detailed-exitcode"}, false},
		"unparseable value":  {[]string{"--detailed-exitcode=maybe"}, false},
		"other flag's value": {[]string{"--detailed-exitcodes"}, false},
	}
	for name, tc := range cases {
		if got := hasDetailedExitCode(tc.args); got != tc.want {
			t.Errorf("%s: hasDetailedExitCode(%q) = %v, want %v", name, tc.args, got, tc.want)
		}
	}
}

func TestDetailedUsageExitCode(t *testing.T) {
	t.Parallel()
	detailed := []string{"--detailed-exitcode"}
	cases := map[string]struct {
		code int
		ran  bool
		args []string
		want int
	}{
		"usage error with the flag":       {2, false, detailed, 1},
		"usage error without the flag":    {2, false, nil, 2},
		"changed run with the flag":       {2, true, detailed, 2},
		"other error before the body ran": {1, false, detailed, 1},
		"help before the body ran":        {0, false, detailed, 0},
	}
	for name, tc := range cases {
		if got := detailedUsageExitCode(tc.code, tc.ran, tc.args); got != tc.want {
			t.Errorf("%s: got %d, want %d", name, got, tc.want)
		}
	}
}

// TestDetailedExitCodeUsageErrors runs apply and plan with a bad flag: exit 2
// is a usage error, except under --detailed-exitcode, where 2 means changed
// (apply) or drift (plan), so the usage error exits 1. A run that does change
// something still exits 2.
func TestDetailedExitCodeUsageErrors(t *testing.T) {
	t.Parallel()
	stubSet(t, "detailed-usage", StubFixture{Changed: true})
	path := writeTasksFile(t, `---
- tasks:
    - name: changes
      dokku_stub: { key: detailed-usage }
`)
	runners := map[string]func(*testing.T, string, ...string) (string, string, int){
		"apply": runApply,
		"plan":  runPlan,
	}
	for name, run := range runners {
		if _, stderr, exit := run(t, path, "--bogus"); exit != 2 || !strings.Contains(stderr, "unknown flag: --bogus") {
			t.Errorf("%s --bogus: exit = %d, want 2; stderr:\n%s", name, exit, stderr)
		}
		if _, stderr, exit := run(t, path, "--detailed-exitcode", "--bogus"); exit != 1 || !strings.Contains(stderr, "unknown flag: --bogus") {
			t.Errorf("%s --detailed-exitcode --bogus: exit = %d, want 1; stderr:\n%s", name, exit, stderr)
		}
		if _, stderr, exit := run(t, path, "--bogus", "--detailed-exitcode"); exit != 1 {
			t.Errorf("%s --bogus --detailed-exitcode: exit = %d, want 1; stderr:\n%s", name, exit, stderr)
		}
		if _, stderr, exit := run(t, path, "--detailed-exitcode"); exit != 2 {
			t.Errorf("%s --detailed-exitcode on a changing recipe: exit = %d, want 2; stderr:\n%s", name, exit, stderr)
		}
	}
}

// quietRecipe has one task of each kind --quiet treats differently: one that
// changes, one already in sync, one skipped by when:, and one that fails.
const quietRecipe = `---
- name: quiet-play
  tasks:
    - name: changes-task
      dokku_stub: { key: quiet-changes }
    - name: in-sync-task
      dokku_stub: { key: quiet-in-sync }
    - name: skipped-task
      when: 'false'
      dokku_stub: { key: quiet-skipped }
    - name: failing-task
      dokku_stub: { key: quiet-fails }
`

func setQuietStubs(t *testing.T) {
	t.Helper()
	stubSet(t, "quiet-changes", StubFixture{Changed: true})
	stubSet(t, "quiet-in-sync", StubFixture{Changed: false})
	stubSet(t, "quiet-skipped", StubFixture{Changed: true})
	stubSet(t, "quiet-fails", StubFixture{ExecuteError: errors.New("boom"), PlanError: errors.New("boom")})
}

func TestApplyQuietHidesHeadersAndUnchangedTasks(t *testing.T) {
	t.Parallel()
	setQuietStubs(t)
	path := writeTasksFile(t, quietRecipe)

	stdout, stderr, _ := runApply(t, path)
	for _, want := range []string{"==> Play: quiet-play", "changes-task", "in-sync-task", "skipped-task", "Summary:"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("apply: stdout should contain %q; got:\n%s", want, stdout)
		}
	}
	if !strings.Contains(stderr, "failing-task") {
		t.Errorf("apply: stderr should contain the failing task; got:\n%s", stderr)
	}

	stdout, stderr, _ = runApply(t, path, "--quiet")
	for _, want := range []string{"changes-task", "Summary:"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("apply --quiet: stdout should contain %q; got:\n%s", want, stdout)
		}
	}
	for _, unwanted := range []string{"==> Play:", "in-sync-task", "skipped-task"} {
		if strings.Contains(stdout, unwanted) {
			t.Errorf("apply --quiet: stdout should not contain %q; got:\n%s", unwanted, stdout)
		}
	}
	if !strings.Contains(stderr, "failing-task") {
		t.Errorf("apply --quiet: stderr should still report the failing task; got:\n%s", stderr)
	}
	if !strings.Contains(stdout, "boom") {
		t.Errorf("apply --quiet: stdout should still carry the failing task's error line; got:\n%s", stdout)
	}
}

func TestPlanQuietHidesHeadersAndInSyncTasks(t *testing.T) {
	t.Parallel()
	setQuietStubs(t)
	path := writeTasksFile(t, quietRecipe)

	stdout, stderr, _ := runPlan(t, path)
	for _, want := range []string{"==> Play: quiet-play", "changes-task", "in-sync-task", "skipped-task", "Plan:"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("plan: stdout should contain %q; got:\n%s", want, stdout)
		}
	}
	if !strings.Contains(stderr, "failing-task") {
		t.Errorf("plan: stderr should contain the failing task; got:\n%s", stderr)
	}

	stdout, stderr, _ = runPlan(t, path, "-q")
	for _, want := range []string{"changes-task", "Plan:"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("plan -q: stdout should contain %q; got:\n%s", want, stdout)
		}
	}
	for _, unwanted := range []string{"==> Play:", "in-sync-task", "skipped-task"} {
		if strings.Contains(stdout, unwanted) {
			t.Errorf("plan -q: stdout should not contain %q; got:\n%s", unwanted, stdout)
		}
	}
	if !strings.Contains(stderr, "failing-task") {
		t.Errorf("plan -q: stderr should still report the failing task; got:\n%s", stderr)
	}
}

// TestFormatterQuietMarkers checks each marker under quiet: ok and skipped
// lines are left out with their continuation lines, every other marker
// prints.
func TestFormatterQuietMarkers(t *testing.T) {
	t.Parallel()
	shown := []Marker{MarkerChanged, MarkerCreate, MarkerModify, MarkerDestroy, MarkerError, MarkerProbeError, MarkerWarning, MarkerDeprecated}
	hidden := []Marker{MarkerOK, MarkerSkipped}

	for _, m := range shown {
		ui := cli.NewMockUi()
		f := NewFormatter(ui, true, true, nil)
		f.TaskLine(m, "task", "")
		f.Continuation('-', "detail")
		out := ui.OutputWriter.String() + ui.ErrorWriter.String()
		if !strings.Contains(out, "task") || !strings.Contains(out, "detail") {
			t.Errorf("marker %q under quiet: want the line and its continuation, got %q", m, out)
		}
	}
	for _, m := range hidden {
		ui := cli.NewMockUi()
		f := NewFormatter(ui, true, true, nil)
		f.TaskLine(m, "task", "")
		f.Continuation('-', "detail")
		if out := ui.OutputWriter.String() + ui.ErrorWriter.String(); out != "" {
			t.Errorf("marker %q under quiet: want nothing, got %q", m, out)
		}
	}

	ui := cli.NewMockUi()
	f := NewFormatter(ui, false, true, nil)
	f.PlayHeader("p")
	f.PlayHeaderWithHost("p", "h")
	f.PlaySkipped("p", "false")
	if out := ui.OutputWriter.String(); out != "" {
		t.Errorf("play headers under quiet: want nothing, got %q", out)
	}
}

// colorReporterUi is a Ui that reports a color decision the way the cli
// framework's own Ui does.
type colorReporterUi struct {
	*cli.MockUi
	stdout bool
}

func (u colorReporterUi) ColorEnabled() (bool, bool) { return u.stdout, false }

func TestStdoutColorFollowsTheFramework(t *testing.T) {
	t.Parallel()
	on := colorReporterUi{MockUi: cli.NewMockUi(), stdout: true}
	off := colorReporterUi{MockUi: cli.NewMockUi(), stdout: false}

	if !stdoutColor(on, os.Stdout) {
		t.Error("stdout with a ui reporting color: want color")
	}
	if stdoutColor(off, os.Stdout) {
		t.Error("stdout with a ui reporting no color: want none")
	}
	if stdoutColor(on, &bytes.Buffer{}) {
		t.Error("a buffer is never colored, whatever the ui reports")
	}
	if !NewFormatter(on, false, false, nil).color {
		t.Error("formatter with a ui reporting color: want color")
	}
	if NewFormatter(off, false, false, nil).color {
		t.Error("formatter with a ui reporting no color: want none")
	}
	if got, err := resolveColorMode("auto", on, os.Stdout); err != nil || !got {
		t.Errorf("fmt --color auto with a ui reporting color = %v, %v; want true", got, err)
	}
	if got, err := resolveColorMode("auto", off, os.Stdout); err != nil || got {
		t.Errorf("fmt --color auto with a ui reporting no color = %v, %v; want false", got, err)
	}
	if got, err := resolveColorMode("always", off, os.Stdout); err != nil || !got {
		t.Errorf("fmt --color always = %v, %v; want true", got, err)
	}
}

// TestSensitiveInputFlagPrintsMasked: the cli framework prints every flag's
// value under --debug, so a sensitive input's flag prints as the mask while
// the input still resolves to what was passed.
func TestSensitiveInputFlagPrintsMasked(t *testing.T) {
	t.Parallel()
	data := []byte(`---
- inputs:
    - { name: token, sensitive: true }
    - { name: enabled, type: bool, sensitive: true }
    - { name: plain }
  tasks:
    - dokku_app: { app: web }
`)
	f := flag.NewFlagSet("apply", flag.ContinueOnError)
	arguments, err := registerInputFlags(f, data, "yaml")
	if err != nil {
		t.Fatalf("registerInputFlags: %v", err)
	}
	if err := f.Parse([]string{"--token=hunter2", "--enabled", "--plain=visible"}); err != nil {
		t.Fatalf("parse: %v", err)
	}

	if got := f.Lookup("token").Value.String(); got != subprocess.MaskPlaceholder {
		t.Errorf("token flag prints %q, want the mask", got)
	}
	if got := f.Lookup("enabled").Value.String(); got != subprocess.MaskPlaceholder {
		t.Errorf("enabled flag prints %q, want the mask", got)
	}
	if got := f.Lookup("plain").Value.String(); got != "visible" {
		t.Errorf("plain flag prints %q, want its value", got)
	}
	if got := arguments["token"].StringValue(); got != "hunter2" {
		t.Errorf("token resolved to %q, want hunter2", got)
	}
	if got := arguments["enabled"].StringValue(); got != "true" {
		t.Errorf("enabled resolved to %q, want true", got)
	}
	if usage := f.FlagUsages(); strings.Contains(usage, "enabled bool") {
		t.Errorf("a sensitive bool input should still render as a bool flag; got:\n%s", usage)
	}
}

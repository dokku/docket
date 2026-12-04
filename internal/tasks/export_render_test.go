package tasks

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/dokku/docket/internal/subprocess"
)

// renderExportConfig holds one config value per way the render or the parse
// after it could change text.
var renderExportConfig = map[string]string{
	"LINES":       "line one\nline two",
	"BLANK_LINES": "one\n\n\n  indented\n\ttabbed\n",
	"CRLF":        "one\r\ntwo\r\n",
	"NEL":         "one\u0085two",
	"CONTROL":     "a\fb\bc\x7f",
	"QUOTES":      `it's "quoted" \ and 'single'`,
	"HCL":         "${a} %{b} $${c}",
	"BRACES":      `dokku/{{.APP}}-{{{ "x" }}}`,
	"PLAIN":       "plain",
}

const renderExportTemplate = "dokku/{{.APP}}-prod"

// renderExportFixture is a one-app server with a config, an imported
// certificate and a registry property whose value is a template of dokku's own.
func renderExportFixture(t *testing.T) map[string]string {
	t.Helper()
	config, err := json.Marshal(renderExportConfig)
	if err != nil {
		t.Fatal(err)
	}
	return withInstalledPlugins(map[string]string{
		"--quiet apps:list":                                         "web",
		"--quiet config:export --format json web":                   string(config),
		"--quiet registry:report web --format json":                 `{"image-repo-template":"` + renderExportTemplate + `"}`,
		"--quiet global-cert:report --global --global-cert-enabled": "true",
		"--quiet global-cert:show crt":                              "-----BEGIN CERTIFICATE-----\nMIIFAKECERT\n-----END CERTIFICATE-----",
		"--quiet global-cert:show key":                              "-----BEGIN PRIVATE KEY-----\nMIIFAKEKEY\n-----END PRIVATE KEY-----",
	}, "global-cert")
}

// loadExport applies the loader to an exported recipe and its vars-file, and
// returns every task it holds.
func loadExport(t *testing.T, codec Codec, res *ExportResult, recipe []byte) []Task {
	t.Helper()
	varsFile, err := res.MarshalVars(codec.Name())
	if err != nil {
		t.Fatalf("MarshalVars: %v", err)
	}
	vars, err := codec.UnmarshalVars(varsFile)
	if err != nil {
		t.Fatalf("UnmarshalVars: %v\n%s", err, varsFile)
	}
	plays, err := GetPlaysWithFormat(recipe, codec.Name(), vars, nil)
	if err != nil {
		t.Fatalf("GetPlaysWithFormat: %v\n%s", err, recipe)
	}
	var out []Task
	for _, play := range plays {
		for _, name := range play.Tasks.Keys() {
			out = append(out, play.Tasks.Get(name))
		}
	}
	return out
}

// checkExportedValues compares what the loader read with what the server held.
func checkExportedValues(t *testing.T, loaded []Task, recipe []byte) {
	t.Helper()
	var config, certs, template bool
	for _, task := range loaded {
		switch task := task.(type) {
		case *ConfigTask:
			config = true
			for key, want := range renderExportConfig {
				if got := task.Config[key]; got != want {
					t.Errorf("config %s = %q, want %q", key, got, want)
				}
			}
		case *CertsTask:
			certs = true
			if want := "-----BEGIN CERTIFICATE-----\nMIIFAKECERT\n-----END CERTIFICATE-----"; task.CertContent != want {
				t.Errorf("cert_content = %q, want %q", task.CertContent, want)
			}
			if want := "-----BEGIN PRIVATE KEY-----\nMIIFAKEKEY\n-----END PRIVATE KEY-----"; task.KeyContent != want {
				t.Errorf("key_content = %q, want %q", task.KeyContent, want)
			}
		case *RegistryPropertyTask:
			template = true
			if task.Value != renderExportTemplate {
				t.Errorf("%s = %q, want %q", task.Property, task.Value, renderExportTemplate)
			}
		}
	}
	if !config || !certs || !template {
		t.Errorf("recipe is missing a task: config=%v certs=%v registry property=%v\n%s", config, certs, template, recipe)
	}
}

// TestExportedValuesSurviveTheRender is the regression lock on #688: a recipe
// is rendered as text and only then parsed, so an exported value has to come
// back from both steps as the server held it, in every format and whether it
// was lifted into the vars-file or left inline.
func TestExportedValuesSurviveTheRender(t *testing.T) {
	t.Parallel()
	for _, codec := range Codecs() {
		for _, inline := range []bool{false, true} {
			name := codec.Name() + "/vars-file"
			if inline {
				name = codec.Name() + "/inline"
			}
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				ctx := subprocess.ContextWithRunner(testCtx(), fakeDokku(renderExportFixture(t)))
				res, err := ExportRecipe(ctx, ExportOptions{Inline: inline, IgnoreVersion: true})
				if err != nil {
					t.Fatalf("ExportRecipe: %v", err)
				}
				recipe, err := res.MarshalRecipe(codec.Name())
				if err != nil {
					t.Fatalf("MarshalRecipe: %v", err)
				}
				checkExportedValues(t, loadExport(t, codec, res, recipe), recipe)

				formatted, err := codec.Format(recipe)
				if err != nil {
					t.Fatalf("Format: %v", err)
				}
				if string(formatted) != string(recipe) {
					t.Errorf("fmt changes the exported recipe:\nwant:\n%s\ngot:\n%s", recipe, formatted)
				}
				for _, to := range Codecs() {
					converted, err := Convert(recipe, codec, to)
					if err != nil {
						t.Errorf("Convert into %s: %v", to.Name(), err)
						continue
					}
					checkExportedValues(t, loadExport(t, to, res, converted), converted)
				}
			})
		}
	}
}

// TestExportPlaysKeepUnescapedValues pins that the escaping belongs to the
// recipe file: a Go caller reading Plays() gets the server's own text, and the
// plain spelling of a reference.
func TestExportPlaysKeepUnescapedValues(t *testing.T) {
	t.Parallel()
	ctx := subprocess.ContextWithRunner(testCtx(), fakeDokku(renderExportFixture(t)))
	res, err := ExportRecipe(ctx, ExportOptions{IgnoreVersion: true})
	if err != nil {
		t.Fatalf("ExportRecipe: %v", err)
	}
	if _, err := res.MarshalRecipe(FormatYAML); err != nil {
		t.Fatalf("MarshalRecipe: %v", err)
	}
	found := 0
	for _, play := range res.Plays() {
		for _, task := range play.Tasks {
			if b, ok := As[ConfigTask](task); ok {
				found++
				if got, want := b.Config["PLAIN"], "{{ .web_PLAIN }}"; got != want {
					t.Errorf("PLAIN = %q, want %q", got, want)
				}
			}
			if b, ok := As[RegistryPropertyTask](task); ok {
				found++
				if b.Value != renderExportTemplate {
					t.Errorf("%s = %q, want %q", b.Property, b.Value, renderExportTemplate)
				}
			}
		}
	}
	if found != 2 {
		t.Errorf("checked %d bodies, want 2", found)
	}
}

// TestMarshalPlaysTreatsEveryBraceAsText pins that a body with no inputs behind
// it holds no references, however much a value looks like one.
func TestMarshalPlaysTreatsEveryBraceAsText(t *testing.T) {
	t.Parallel()
	out, err := MarshalPlays(FormatYAML, []ExportedPlay{{Name: "web", Tasks: []ExportedTask{
		{Type: "dokku_config", Body: ConfigTask{App: "web", Config: map[string]string{"A": "{{ .web_A }}"}}},
	}}})
	if err != nil {
		t.Fatalf("MarshalPlays: %v", err)
	}
	if want := "A: \"{{`{{`}} .web_A }}\""; !strings.Contains(string(out), want) {
		t.Errorf("recipe missing %q:\n%s", want, out)
	}
}

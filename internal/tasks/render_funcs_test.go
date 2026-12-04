package tasks

import (
	"testing"
)

func TestYAMLScalar(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"billing", "billing"},
		// A quote or apostrophe mid-value is a valid plain scalar, so it
		// stays unquoted; yaml.Marshal quotes only when it must.
		{`ab"cd`, `ab"cd`},
		{"has'apostrophe", "has'apostrophe"},
		{"foo: bar", "'foo: bar'"},
		{"@web", "'@web'"},
		{"true", `"true"`},
		{"", `""`},
	}
	for _, tc := range cases {
		got, err := YAMLScalar(tc.in)
		if err != nil {
			t.Fatalf("YAMLScalar(%q): %v", tc.in, err)
		}
		if got != tc.want {
			t.Errorf("YAMLScalar(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestJSONScalar(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"billing", `"billing"`},
		{`say "hi"`, `"say \"hi\""`},
		{"line1\nline2", `"line1\nline2"`},
	}
	for _, tc := range cases {
		got, err := JSONScalar(tc.in)
		if err != nil {
			t.Fatalf("JSONScalar(%q): %v", tc.in, err)
		}
		if got != tc.want {
			t.Errorf("JSONScalar(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestDoubleQuoteEscape(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"plain", "plain"},
		{`ab"cd`, `ab\"cd`},
		{`say "hi"`, `say \"hi\"`},
		{"line1\nline2", `line1\nline2`},
		{`back\slash`, `back\\slash`},
		{"a<b>&c", "a<b>&c"},
		{"cr\r\ttab", `cr\r\ttab`},
		// HCL reads neither \b nor \f, so both are spelled as \u escapes.
		{"a\bb\fc", `a\u0008b\u000cc`},
		// YAML folds these like a newline, or rejects them, when they are raw.
		{"a\u0085b\u2028c\u2029d", `a\u0085b\u2028c\u2029d`},
		{"a\x7fb\ufeffc", `a\u007fb\ufeffc`},
		{"caf\u00e9 \U0001f600", "caf\u00e9 \U0001f600"},
	}
	for _, tc := range cases {
		got, err := DoubleQuoteEscape(tc.in)
		if err != nil {
			t.Fatalf("DoubleQuoteEscape(%q): %v", tc.in, err)
		}
		if got != tc.want {
			t.Errorf("DoubleQuoteEscape(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
	// A missing key arrives as nil and must render as empty, not error, so the
	// filter survives the empty-context render used for input discovery.
	if got, err := DoubleQuoteEscape(nil); err != nil || got != "" {
		t.Errorf("DoubleQuoteEscape(nil) = %q, %v; want \"\", nil", got, err)
	}
	// A context assembled outside the flag path can still hold a *string, and
	// sigil passes that pointer to the filter verbatim; it must be
	// dereferenced, not formatted as an address.
	s := `say "hi"`
	if got, err := DoubleQuoteEscape(&s); err != nil || got != `say \"hi\"` {
		t.Errorf("DoubleQuoteEscape(*string) = %q, %v; want %q", got, err, `say \"hi\"`)
	}
	var nilPtr *string
	if got, err := DoubleQuoteEscape(nilPtr); err != nil || got != "" {
		t.Errorf("DoubleQuoteEscape((*string)(nil)) = %q, %v; want \"\", nil", got, err)
	}
}

// TestGetTasksDoubleQuoteEscapePointerValue guards the #371 apply path end to
// end. The apply/plan context held *string values (pflag hands back pointers)
// until #497 moved it to concrete ones; scalarArg's deref stays as the guard
// for a context built anywhere else, and this pins it - the dq filter must
// dereference a pointer rather than render its address.
func TestGetTasksDoubleQuoteEscapePointerValue(t *testing.T) {
	data := []byte(`---
- tasks:
    - name: configure
      dokku_config:
        app: test-app
        config:
          MOTD: "{{ .motd | dq }}"
`)
	motd := `say "hi"`
	context := map[string]interface{}{"motd": &motd}

	tasks, err := GetTasks(data, context)
	if err != nil {
		t.Fatalf("GetTasks with *string context failed: %v", err)
	}
	task := tasks.Get("configure")
	if task == nil {
		t.Fatal("task 'configure' not found")
	}
	configTask, ok := task.(*ConfigTask)
	if !ok {
		ct, ok2 := task.(ConfigTask)
		if !ok2 {
			t.Fatalf("task is not a ConfigTask (type is %T)", task)
		}
		configTask = &ct
	}
	if got := configTask.Config["MOTD"]; got != motd {
		t.Errorf("Config[MOTD] = %q, want %q", got, motd)
	}
}

// TestGetTasksDoubleQuoteEscapeSpecialValue is the #371 regression: an input
// value containing characters that would break the surrounding double-quoted
// scalar must render into a task body correctly when piped through `dq`. A
// config value is used because it (unlike an app name) legitimately holds
// arbitrary characters.
func TestGetTasksDoubleQuoteEscapeSpecialValue(t *testing.T) {
	for _, value := range []string{`say "hi"`, `he said "don't"`, "line1\nline2"} {
		t.Run(value, func(t *testing.T) {
			data := []byte(`---
- tasks:
    - name: configure
      dokku_config:
        app: test-app
        config:
          MOTD: "{{ .motd | dq }}"
`)
			context := map[string]interface{}{"motd": value}

			tasks, err := GetTasks(data, context)
			if err != nil {
				t.Fatalf("GetTasks with dq filter failed for %q: %v", value, err)
			}

			task := tasks.Get("configure")
			if task == nil {
				t.Fatal("task 'configure' not found")
			}
			configTask, ok := task.(*ConfigTask)
			if !ok {
				ct, ok2 := task.(ConfigTask)
				if !ok2 {
					t.Fatalf("task is not a ConfigTask (type is %T)", task)
				}
				configTask = &ct
			}
			if got := configTask.Config["MOTD"]; got != value {
				t.Errorf("Config[MOTD] = %q, want %q", got, value)
			}
		})
	}
}

// TestHCLDoubleQuoteEscape covers `dq` for the one format whose quoted string
// is a template of its own: HCL reads `${` and `%{` as syntax, and a value
// carrying either would be read as an interpolation rather than as text.
func TestHCLDoubleQuoteEscape(t *testing.T) {
	t.Parallel()
	tests := map[string]string{
		"plain":            "plain",
		`a"b`:              `a\"b`,
		`a\b`:              `a\\b`,
		"a\nb":             `a\nb`,
		"${foo}":           "$${foo}",
		"%{if true}":       "%%{if true}",
		"$ alone":          "$ alone",
		"% alone":          "% alone",
		"a$${b}c":          "a$$${b}c",
		"nested ${a${b}}c": "nested $${a$${b}}c",
	}
	for in, want := range tests {
		got, err := HCLDoubleQuoteEscape(in)
		if err != nil {
			t.Errorf("HCLDoubleQuoteEscape(%q) returned error: %v", in, err)
			continue
		}
		if got != want {
			t.Errorf("HCLDoubleQuoteEscape(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestHCLDoubleQuoteEscapeSurvivesAParse is the behavioural half: whatever the
// escaping spells, HCL has to read it back as the value it started as.
func TestHCLDoubleQuoteEscapeSurvivesAParse(t *testing.T) {
	t.Parallel()
	for _, value := range []string{
		`plain`, `a"b`, `a\b`, "a\nb\tc", "${foo}", "%{if true}", "a$${b}c", "$", "%", "$${", "\\u0024{",
	} {
		escaped, err := HCLDoubleQuoteEscape(value)
		if err != nil {
			t.Fatalf("HCLDoubleQuoteEscape(%q): %v", value, err)
		}
		back, err := (hclCodec{}).UnmarshalVars([]byte(`app = "` + escaped + `"` + "\n"))
		if err != nil {
			t.Errorf("hcl cannot read back %q escaped as %q: %v", value, escaped, err)
			continue
		}
		if back["app"] != value {
			t.Errorf("hcl read %q escaped as %q back as %q", value, escaped, back["app"])
		}
	}
}

// TestHCLScalar covers the init scaffold's helper, which unlike `dq` carries
// its own quotes.
func TestHCLScalar(t *testing.T) {
	t.Parallel()
	tests := map[string]string{
		"web":    `"web"`,
		`a"b`:    `"a\"b"`,
		"${foo}": `"$${foo}"`,
	}
	for in, want := range tests {
		got, err := HCLScalar(in)
		if err != nil {
			t.Errorf("HCLScalar(%q) returned error: %v", in, err)
			continue
		}
		if got != want {
			t.Errorf("HCLScalar(%q) = %q, want %q", in, got, want)
		}
	}
}

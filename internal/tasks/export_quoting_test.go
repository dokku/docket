package tasks

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/dokku/docket/internal/subprocess"
)

func TestExportConfigPreservesValues(t *testing.T) {
	t.Parallel()
	values := map[string]string{
		"MULTILINE":   "line one\nline two\n",
		"BLANK_LINES": "first\n\n  indented\nlast",
		"QUOTES":      "he said \"don't\"",
		"ESCAPES":     "C:\\path\\file\r\n\tend",
		"UNICODE":     "caf\u00e9 \u7532",
		"EMPTY":       "",
	}
	for name, value := range values {
		t.Run(name, func(t *testing.T) {
			testExportConfigValues(t, map[string]string{name: value})
		})
	}
}

func testExportConfigValues(t *testing.T, values map[string]string) {
	t.Helper()
	payload, err := json.Marshal(values)
	if err != nil {
		t.Fatal(err)
	}
	ctx := subprocess.ContextWithRunner(testCtx(), fakeDokku(map[string]string{
		"--quiet apps:list":                        "demo",
		"--quiet config:export --format json demo": string(payload),
	}))
	selectors, err := ParseResourceSelectors([]string{"dokku_config[app=demo]"})
	if err != nil {
		t.Fatal(err)
	}
	res, err := ExportRecipe(ctx, ExportOptions{Resources: selectors})
	if err != nil {
		t.Fatal(err)
	}
	for _, codec := range Codecs() {
		t.Run(codec.Name(), func(t *testing.T) {
			recipe, err := res.MarshalRecipe(codec.Name())
			if err != nil {
				t.Fatal(err)
			}
			vars, err := res.MarshalVars(codec.Name())
			if err != nil {
				t.Fatal(err)
			}
			context, err := codec.UnmarshalVars(vars)
			if err != nil {
				t.Fatal(err)
			}
			plays, err := GetPlaysWithFormat(recipe, codec.Name(), context, nil)
			if err != nil {
				t.Fatal(err)
			}
			for _, play := range plays {
				for _, key := range play.Tasks.Keys() {
					task := play.Tasks.Get(key)
					if config, ok := task.(*ConfigTask); ok {
						if !reflect.DeepEqual(config.Config, values) {
							t.Errorf("config = %#v, want %#v", config.Config, values)
						}
						return
					}
				}
			}
			t.Fatal("exported config task not found")
		})
	}
}

func TestExportCertificatePreservesPEM(t *testing.T) {
	t.Parallel()
	cert := "-----BEGIN CERTIFICATE-----\nY2VydA==\n-----END CERTIFICATE-----"
	key := "-----BEGIN PRIVATE KEY-----\na2V5\n-----END PRIVATE KEY-----"
	ctx := subprocess.ContextWithRunner(testCtx(), fakeDokku(map[string]string{
		"--quiet apps:list":                      "web",
		"--quiet certs:report web --ssl-enabled": "true",
		"--quiet certs:show web crt":             cert,
		"--quiet certs:show web key":             key,
	}))
	selectors, err := ParseResourceSelectors([]string{"dokku_certs[app=web]"})
	if err != nil {
		t.Fatal(err)
	}
	res, err := ExportRecipe(ctx, ExportOptions{Resources: selectors})
	if err != nil {
		t.Fatal(err)
	}
	for _, codec := range Codecs() {
		t.Run(codec.Name(), func(t *testing.T) {
			recipe, err := res.MarshalRecipe(codec.Name())
			if err != nil {
				t.Fatal(err)
			}
			context := make(map[string]interface{}, len(res.Vars))
			for name, value := range res.Vars {
				context[name] = value
			}
			plays, err := GetPlaysWithFormat(recipe, codec.Name(), context, nil)
			if err != nil {
				t.Fatal(err)
			}
			for _, play := range plays {
				for _, name := range play.Tasks.Keys() {
					if task, ok := play.Tasks.Get(name).(*CertsTask); ok {
						if task.CertContent != cert || task.KeyContent != key {
							t.Fatal("certificate or key changed during export/reload")
						}
						return
					}
				}
			}
			t.Fatal("exported certificate task not found")
		})
	}
}

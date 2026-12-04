package tasks

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"

	yaml "gopkg.in/yaml.v3"
)

// render_funcs.go defines the `dq` template filter so a recipe can
// interpolate an input value that contains YAML-special characters without
// breaking the surrounding scalar. Because docket renders the whole file as
// text before parsing it (see renderRecipeBytes), an input value like `ab"cd`
// substituted into `app: "{{ .app }}"` produces the invalid `app: "ab"cd"`.
//
// `dq` escapes the value for a double-quoted scalar and is used INSIDE the
// existing double quotes, so the value stays safe even alongside other text:
//
//	app:     "{{ .app | dq }}"                 // -> app: "ab\"cd"
//	domains: ["{{ .app | dq }}.example.com"]   // -> ["ab\"cd.example.com"]
//
// Keeping the quotes means the raw recipe is still valid YAML/JSON5, so
// `docket validate` and `docket fmt` (which parse the file before it is
// rendered) keep working - unlike a self-quoting unquoted filter would.
//
// The name differs from sigil's `tojson` built-in, which emits a value WITH its
// surrounding quotes and so cannot be used inside an existing quoted scalar.
// It joins the other filters in renderFuncs (render.go).

// DoubleQuoteEscape escapes v for interpolation inside a double-quoted YAML (or
// JSON5) scalar, returning the escaped body WITHOUT the surrounding quotes so
// the caller keeps its own. It writes only the escapes YAML, JSON5 and HCL all
// read, so `\b` and `\f`, which HCL rejects, are spelled as `\u` escapes.
func DoubleQuoteEscape(v interface{}) (string, error) {
	var b strings.Builder
	for _, r := range scalarArg(v) {
		switch {
		case r == '"' || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\r':
			b.WriteString(`\r`)
		case r == '\t':
			b.WriteString(`\t`)
		case needsUnicodeEscape(r):
			fmt.Fprintf(&b, `\u%04x`, r)
		default:
			b.WriteRune(r)
		}
	}
	return b.String(), nil
}

// needsUnicodeEscape reports whether r cannot sit raw in a double-quoted YAML
// scalar: control characters and the byte order mark are rejected, and the
// line breaks U+0085, U+2028 and U+2029 are folded like a newline.
func needsUnicodeEscape(r rune) bool {
	return r < 0x20 || (r >= 0x7f && r <= 0x9f) ||
		r == 0x2028 || r == 0x2029 ||
		r == 0xfeff || r == 0xfffe || r == 0xffff
}

// YAMLScalar renders s as a complete YAML scalar, quoting and escaping only
// when necessary so ordinary values stay unquoted. Used by internal/commands/init.go to
// emit an input's `default:` in the scaffold; it is not a recipe-render filter
// because its output carries its own quoting and so cannot sit inside an
// existing quoted scalar.
func YAMLScalar(v interface{}) (string, error) {
	b, err := yaml.Marshal(scalarArg(v))
	if err != nil {
		return "", err
	}
	return strings.TrimRight(string(b), "\n"), nil
}

// JSONScalar renders s as a JSON string literal (also valid JSON5), used by the
// JSON5 init scaffold so an embedded quote or backslash is escaped.
func JSONScalar(v interface{}) (string, error) {
	b, err := json.Marshal(scalarArg(v))
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// scalarArg coerces a template argument to a string.
//
// A missing template key arrives as nil (text/template's zero value), which
// must render as an empty string rather than error so a filter survives the
// empty-context render used for input discovery and the validate syntax check.
//
// The pointer loop is a guard. The apply/plan context holds concrete values
// since #497, but text/template auto-dereferences a pointer for a bare
// `{{ .x }}` and passes it verbatim to a filter argument (`{{ .x | dq }}`), so
// a context assembled anywhere else that still carried a *string would have its
// address escaped rather than its value.
func scalarArg(v interface{}) string {
	if v == nil {
		return ""
	}
	rv := reflect.ValueOf(v)
	for rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return ""
		}
		rv = rv.Elem()
	}
	v = rv.Interface()
	switch t := v.(type) {
	case string:
		return t
	case fmt.Stringer:
		return t.String()
	default:
		return fmt.Sprintf("%v", t)
	}
}

// hclInterpOpen and hclTemplateOpen are the two sequences HCL reads as the
// start of one of its own template expressions inside a quoted string.
// Doubling the leading sigil is how HCL spells the literal.
const (
	hclInterpOpen    = "${"
	hclInterpEscape  = "$${"
	hclControlOpen   = "%{"
	hclControlEscape = "%%{"
)

// HCLDoubleQuoteEscape is `dq` for an HCL recipe.
//
// HCL's quoted string is a template of its own: `${` opens an interpolation
// and `%{` a control sequence, neither of which YAML or JSON5 attaches any
// meaning to. A substituted value carrying either would be read as HCL syntax
// rather than as text, so both are doubled on the way in - the escape HCL
// itself defines. Everything else is DoubleQuoteEscape's escaping, which HCL's
// quoted string accepts unchanged.
//
// The doubling runs after that escaping and is safe to apply blindly: a
// value that already contains `$${` lands as `$$${`, which HCL scans as a
// literal `$` followed by the escape, giving `$${` back.
func HCLDoubleQuoteEscape(v interface{}) (string, error) {
	escaped, err := DoubleQuoteEscape(v)
	if err != nil {
		return "", err
	}
	return escapeHCLTemplateSequences(escaped), nil
}

// escapeHCLTemplateSequences doubles the sigil of every HCL template opener in
// s. Split out because the recipe emitter needs it for a string it has escaped
// itself rather than through the `dq` filter.
func escapeHCLTemplateSequences(s string) string {
	s = strings.ReplaceAll(s, hclInterpOpen, hclInterpEscape)
	return strings.ReplaceAll(s, hclControlOpen, hclControlEscape)
}

// HCLScalar renders v as a complete HCL string literal, quotes included, for
// the `docket init` scaffold. It is the HCL sibling of YAMLScalar and
// JSONScalar and, like them, is not a recipe-render filter: its output carries
// its own quoting and so cannot sit inside an existing quoted scalar.
func HCLScalar(v interface{}) (string, error) {
	body, err := HCLDoubleQuoteEscape(v)
	if err != nil {
		return "", err
	}
	return `"` + body + `"`, nil
}

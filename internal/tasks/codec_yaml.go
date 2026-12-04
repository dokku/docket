package tasks

import (
	"fmt"

	yaml "gopkg.in/yaml.v3"
)

// FormatYAML is the canonical name of the YAML codec, one of the recipe
// formats ExportResult.MarshalRecipe accepts.
//
//sdk:export
const FormatYAML = "yaml"

// yamlCodec reads and writes recipes as YAML, docket's original and
// default surface syntax. It is codecs[0], which makes it the format an
// empty or unrecognised format string resolves to.
type yamlCodec struct{}

func (yamlCodec) Name() string { return FormatYAML }

func (yamlCodec) Aliases() []string { return []string{"yml"} }

func (yamlCodec) Extensions() []string { return []string{"yml", "yaml"} }

// Sniff never claims bytes. YAML is the default codec, so it is what
// SniffCodec falls back to; claiming here as well would mean no other
// codec is ever reached.
func (yamlCodec) Sniff([]byte) bool { return false }

// ToYAML is the identity: the rest of the pipeline already reads YAML.
func (yamlCodec) ToYAML(data []byte) ([]byte, *Problem) { return data, nil }

// Lint has nothing to add. A duplicate YAML key is rejected by yaml.v3
// itself during the parse that follows normalisation.
func (yamlCodec) Lint([]byte) []Problem { return nil }

func (yamlCodec) Format(data []byte) ([]byte, error) { return Format(data) }

// DecodeDocument and EncodeDocument are the two halves Format is built
// from, so the interchange tree for a YAML recipe is the same tree the
// formatter has always walked and there is no second parser to keep in
// step.
//
// The one thing Format does that EncodeDocument does not is restore a
// leading `---`, which it reads off the original bytes. A document handed
// over from another format has no such bytes, so conversion into YAML
// never emits a marker.
func (yamlCodec) DecodeDocument(data []byte) (*yaml.Node, error) {
	return decodeSingleYAMLDocument(data)
}

func (yamlCodec) EncodeDocument(doc *yaml.Node) ([]byte, error) {
	return encodeCanonicalYAML(doc)
}

// Marshal renders v as YAML and then canonicalises it, so an exported
// recipe comes out byte-identical to one `docket fmt` has been run over.
func (yamlCodec) Marshal(v interface{}) ([]byte, error) {
	var doc yaml.Node
	if err := doc.Encode(v); err != nil {
		return nil, err
	}
	quoteEscapedInterpolations(&doc)
	return encodeCanonicalYAML(&doc)
}

// quoteEscapedInterpolations keeps dq's backslash escapes inside double
// quotes. yaml.v3 otherwise chooses single quotes for template references.
func quoteEscapedInterpolations(node *yaml.Node) {
	if node.Kind == yaml.ScalarNode && node.Tag == "!!str" && len(interpolationsMatching(node.Value, func(body string) bool {
		return firstWord(lastPipelineStage(trimActionMarkers(body))) == "dq"
	})) > 0 {
		node.Style = yaml.DoubleQuotedStyle
	}
	for _, child := range node.Content {
		quoteEscapedInterpolations(child)
	}
}

// MarshalVars emits the vars mapping as plain YAML. Unlike Marshal it gets
// no canonical-form pass: a vars-file is a flat mapping of input name to
// value, not a recipe, so the play/envelope key ordering has nothing to
// say about it.
func (yamlCodec) MarshalVars(v interface{}) ([]byte, error) { return yaml.Marshal(v) }

// UnmarshalVars reads a vars-file back into a string-keyed map.
//
// yaml.v3 decodes mapping keys as interface{}, so the result is converted
// to string keys and nested maps normalised, giving JSON-like consumers
// the same shape regardless of which codec produced the file. Errors come
// back unwrapped; the caller names the path.
func (yamlCodec) UnmarshalVars(data []byte) (map[string]interface{}, error) {
	out := map[string]interface{}{}
	var raw interface{}
	if err := yaml.Unmarshal(data, &raw); err != nil {
		return nil, err
	}
	if raw == nil {
		return out, nil
	}
	if asMap, ok := raw.(map[string]interface{}); ok {
		return asMap, nil
	}
	// yaml.v3 returns map[string]interface{} for the common case but
	// older fixtures sometimes round-trip as map[interface{}]interface{};
	// normalise that path too.
	if generic, ok := raw.(map[interface{}]interface{}); ok {
		return normaliseYAMLMap(generic)
	}
	return nil, fmt.Errorf("top-level document must be a mapping of input names to values")
}

// normaliseYAMLMap converts an interface-keyed YAML mapping to a
// string-keyed one, rejecting a key that is not a string.
func normaliseYAMLMap(in map[interface{}]interface{}) (map[string]interface{}, error) {
	if k, ok := firstNonStringKey(in); ok {
		return nil, fmt.Errorf("non-string key %v", k)
	}
	out := make(map[string]interface{}, len(in))
	for k, v := range in {
		out[k.(string)] = v
	}
	return out, nil
}

// firstNonStringKey returns the key of m that is not a string and prints
// first, so an error naming one of several names the same one every run.
func firstNonStringKey(m map[interface{}]interface{}) (interface{}, bool) {
	var first interface{}
	found := false
	for k := range m {
		if _, ok := k.(string); ok {
			continue
		}
		if !found || fmt.Sprint(k) < fmt.Sprint(first) {
			first, found = k, true
		}
	}
	return first, found
}

// EscapeDoubleQuoted is the plain JSON-style escaping a double-quoted YAML
// scalar reads.
func (yamlCodec) EscapeDoubleQuoted(v interface{}) (string, error) {
	return DoubleQuoteEscape(v)
}

// DoubleQuotesOnly is false: YAML canonical form leaves every scalar's
// quoting as it found it, so there is never anything to refuse.
func (yamlCodec) DoubleQuotesOnly() bool { return false }

package adapter

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"

	"gopkg.in/yaml.v3"
)

// injectMihomo rewrites the management endpoint. The source profile is never
// modified; the generated runtime copy is what the core reads.
func injectMihomo(data []byte, apiPort int, secret string) ([]byte, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("parse YAML: %w", err)
	}
	if len(doc.Content) == 0 || doc.Content[0] == nil {
		return nil, fmt.Errorf("empty YAML document")
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("YAML root must be a mapping")
	}
	addr := fmt.Sprintf("127.0.0.1:%d", apiPort)
	setMapString(root, "external-controller", addr)
	setMapString(root, "secret", secret)
	// Remove every other controller surface so the only management listener is
	// the authenticated loopback endpoint chosen by TermClash.
	for _, key := range []string{
		"external-controller-tls",
		"external-controller-unix",
		"external-controller-pipe",
		"external-ui",
		"external-ui-url",
		"external-ui-name",
	} {
		deleteMapKey(root, key)
	}
	out, err := yaml.Marshal(&doc)
	if err != nil {
		return nil, fmt.Errorf("encode runtime YAML: %w", err)
	}
	return out, nil
}

func setMapString(m *yaml.Node, key, value string) {
	keyNode := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}
	valNode := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: value}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			m.Content[i+1] = valNode
			return
		}
	}
	m.Content = append(m.Content, keyNode, valNode)
}

func deleteMapKey(m *yaml.Node, key string) {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			m.Content = append(m.Content[:i], m.Content[i+2:]...)
			return
		}
	}
}

// injectSingBox injects experimental.clash_api into a JSON config. This API is
// sing-box's own supported Clash-compatible controller.
func injectSingBox(data []byte, apiPort int, secret string) ([]byte, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var root map[string]any
	if err := dec.Decode(&root); err != nil {
		return nil, fmt.Errorf("parse JSON: %w", err)
	}
	if root == nil {
		return nil, fmt.Errorf("JSON root must be an object")
	}
	// Reject trailing non-whitespace content.
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return nil, fmt.Errorf("unexpected data after JSON document")
		}
		return nil, fmt.Errorf("parse JSON: %w", err)
	}
	experimental, err := objectField(root, "experimental")
	if err != nil {
		return nil, err
	}
	clashAPI, err := objectField(experimental, "clash_api")
	if err != nil {
		return nil, fmt.Errorf("experimental.clash_api: %w", err)
	}
	clashAPI["external_controller"] = fmt.Sprintf("127.0.0.1:%d", apiPort)
	clashAPI["secret"] = secret
	experimental["clash_api"] = clashAPI
	root["experimental"] = experimental
	out, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encode runtime JSON: %w", err)
	}
	return append(out, '\n'), nil
}

// objectField returns m[key] as an object, creating it when absent or null.
// A non-object value is rejected rather than overwritten.
func objectField(m map[string]any, key string) (map[string]any, error) {
	v, ok := m[key]
	if !ok || v == nil {
		child := map[string]any{}
		m[key] = child
		return child, nil
	}
	child, ok := v.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("field %q must be an object", key)
	}
	return child, nil
}

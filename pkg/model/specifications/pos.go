package specifications

import (
	"strconv"

	"gopkg.in/yaml.v3"
)

// Pos is where a named entry was declared: the file name given to the loader
// and the 1-based line of the entry's key (or list item). Line 0 means the
// position is unknown.
type Pos struct {
	// File is the spec file, as it was named when it was loaded.
	File string
	// Line is the line in File, starting at 1. Zero means unknown.
	Line int
}

// String renders the position as file:line, or just the file when the line is
// unknown, which is the form compiler diagnostics lead with.
func (p Pos) String() string {
	if p.Line == 0 {
		return p.File
	}
	return p.File + ":" + strconv.Itoa(p.Line)
}

// nodeRoot returns the top-level mapping of a parsed document, or nil when the
// document is empty or not a mapping.
func nodeRoot(doc *yaml.Node) *yaml.Node {
	if doc == nil {
		return nil
	}
	if doc.Kind == yaml.DocumentNode {
		if len(doc.Content) == 0 {
			return nil
		}
		doc = doc.Content[0]
	}
	if doc.Kind != yaml.MappingNode {
		return nil
	}
	return doc
}

// nodeEntry returns the key and value nodes of key in mapping m.
func nodeEntry(m *yaml.Node, key string) (k, v *yaml.Node) {
	if m == nil || m.Kind != yaml.MappingNode {
		return nil, nil
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i], m.Content[i+1]
		}
	}
	return nil, nil
}

// nodeValue returns the value node of key in mapping m, or nil.
func nodeValue(m *yaml.Node, key string) *yaml.Node {
	_, v := nodeEntry(m, key)
	return v
}

// nodeLine returns the line of n, or 0 when n is nil.
func nodeLine(n *yaml.Node) int {
	if n == nil {
		return 0
	}
	return n.Line
}

// keyLines maps each key of mapping m to the line its key sits on.
func keyLines(m *yaml.Node) map[string]int {
	out := map[string]int{}
	if m == nil || m.Kind != yaml.MappingNode {
		return out
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		out[m.Content[i].Value] = m.Content[i].Line
	}
	return out
}

// itemLines returns the line of each item of sequence s, in order.
func itemLines(s *yaml.Node) []int {
	if s == nil || s.Kind != yaml.SequenceNode {
		return nil
	}
	out := make([]int, len(s.Content))
	for i, c := range s.Content {
		out[i] = c.Line
	}
	return out
}

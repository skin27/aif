// Package dil is what the Factory knows of the structure of a DIL document,
// without parsing DIL itself: the workbench turns a document into canonical
// DIL JSON, and this package reads that JSON. It keeps the order of every
// object exactly, derives the graph of a document, applies edits to its
// options, compares two graphs and two canonical texts.
//
// Nothing here does I/O; every function is pure.
package dil

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"unicode/utf8"
)

// maxDepth bounds how deeply a document may nest. DIF's own reader allows
// less than this.
const maxDepth = 512

// Kind is what a Node holds.
type Kind uint8

// The kinds of a Node.
const (
	KindObject Kind = iota + 1
	KindArray
	KindScalar // a string, number, true, false or null
)

// Node is one JSON value that remembers how it was written: the members of
// an object in their order, and every scalar and key as its literal bytes.
// Encoding a Node that was decoded gives the bytes it was decoded from, as
// long as those were laid out as DIF lays out JSON (see Encode).
type Node struct {
	Kind    Kind
	Members []Member // KindObject
	Items   []*Node  // KindArray
	// Raw is the literal of a scalar, as written: "a b", 1e3, true.
	Raw []byte
}

// Member is one key of an object and its value.
type Member struct {
	Key    string // decoded
	RawKey []byte // the literal, with its quotes
	Value  *Node
}

// ErrSyntax is wrapped by every error of Decode.
var ErrSyntax = errors.New("not a JSON document")

// Decode reads one JSON value, and nothing after it but white space.
func Decode(data []byte) (*Node, error) {
	if !json.Valid(data) {
		return nil, fmt.Errorf("%w: invalid JSON", ErrSyntax)
	}
	p := parser{data: data}
	p.space()
	n, err := p.value(0)
	if err != nil {
		return nil, err
	}
	p.space()
	if p.pos != len(p.data) {
		return nil, fmt.Errorf("%w: data after the value at byte %d", ErrSyntax, p.pos)
	}
	return n, nil
}

type parser struct {
	data []byte
	pos  int
}

func (p *parser) space() {
	for p.pos < len(p.data) {
		switch p.data[p.pos] {
		case ' ', '\t', '\r', '\n':
			p.pos++
		default:
			return
		}
	}
}

func (p *parser) value(depth int) (*Node, error) {
	if depth > maxDepth {
		return nil, fmt.Errorf("%w: nested deeper than %d", ErrSyntax, maxDepth)
	}
	if p.pos >= len(p.data) {
		return nil, fmt.Errorf("%w: unexpected end", ErrSyntax)
	}
	switch p.data[p.pos] {
	case '{':
		return p.object(depth)
	case '[':
		return p.array(depth)
	case '"':
		raw, err := p.str()
		if err != nil {
			return nil, err
		}
		return &Node{Kind: KindScalar, Raw: raw}, nil
	default:
		start := p.pos
		for p.pos < len(p.data) && !delimiter(p.data[p.pos]) {
			p.pos++
		}
		if p.pos == start {
			return nil, fmt.Errorf("%w: unexpected %q at byte %d", ErrSyntax, p.data[start], start)
		}
		return &Node{Kind: KindScalar, Raw: p.data[start:p.pos:p.pos]}, nil
	}
}

func delimiter(c byte) bool {
	switch c {
	case ' ', '\t', '\r', '\n', ',', ':', '{', '}', '[', ']', '"':
		return true
	}
	return false
}

// str reads a string literal and returns it with its quotes. json.Valid has
// checked its escapes.
func (p *parser) str() ([]byte, error) {
	start := p.pos
	p.pos++ // the opening quote
	for p.pos < len(p.data) {
		switch p.data[p.pos] {
		case '\\':
			p.pos += 2
		case '"':
			p.pos++
			return p.data[start:p.pos:p.pos], nil
		default:
			p.pos++
		}
	}
	return nil, fmt.Errorf("%w: unterminated string at byte %d", ErrSyntax, start)
}

func (p *parser) expect(c byte) error {
	p.space()
	if p.pos >= len(p.data) || p.data[p.pos] != c {
		return fmt.Errorf("%w: expected %q at byte %d", ErrSyntax, c, p.pos)
	}
	p.pos++
	return nil
}

func (p *parser) object(depth int) (*Node, error) {
	p.pos++ // {
	n := &Node{Kind: KindObject, Members: []Member{}}
	p.space()
	if p.pos < len(p.data) && p.data[p.pos] == '}' {
		p.pos++
		return n, nil
	}
	for {
		p.space()
		if p.pos >= len(p.data) || p.data[p.pos] != '"' {
			return nil, fmt.Errorf("%w: expected a key at byte %d", ErrSyntax, p.pos)
		}
		rawKey, err := p.str()
		if err != nil {
			return nil, err
		}
		var key string
		if err := json.Unmarshal(rawKey, &key); err != nil {
			return nil, fmt.Errorf("%w: key at byte %d: %w", ErrSyntax, p.pos, err)
		}
		if err := p.expect(':'); err != nil {
			return nil, err
		}
		p.space()
		v, err := p.value(depth + 1)
		if err != nil {
			return nil, err
		}
		n.Members = append(n.Members, Member{Key: key, RawKey: rawKey, Value: v})
		p.space()
		if p.pos < len(p.data) && p.data[p.pos] == ',' {
			p.pos++
			continue
		}
		if err := p.expect('}'); err != nil {
			return nil, err
		}
		return n, nil
	}
}

func (p *parser) array(depth int) (*Node, error) {
	p.pos++ // [
	n := &Node{Kind: KindArray, Items: []*Node{}}
	p.space()
	if p.pos < len(p.data) && p.data[p.pos] == ']' {
		p.pos++
		return n, nil
	}
	for {
		p.space()
		v, err := p.value(depth + 1)
		if err != nil {
			return nil, err
		}
		n.Items = append(n.Items, v)
		p.space()
		if p.pos < len(p.data) && p.data[p.pos] == ',' {
			p.pos++
			continue
		}
		if err := p.expect(']'); err != nil {
			return nil, err
		}
		return n, nil
	}
}

// Encode writes n as DIF writes canonical DIL JSON: the layout of
// json.Indent with an indent of two spaces, and a line break at the end.
// Scalars and keys are written as their literals.
func Encode(n *Node) []byte {
	var b bytes.Buffer
	encode(&b, n, 0)
	b.WriteByte('\n')
	return b.Bytes()
}

func encode(b *bytes.Buffer, n *Node, depth int) {
	switch n.Kind {
	case KindObject:
		if len(n.Members) == 0 {
			b.WriteString("{}")
			return
		}
		b.WriteByte('{')
		for i, m := range n.Members {
			newline(b, depth+1)
			b.Write(m.RawKey)
			b.WriteString(": ")
			encode(b, m.Value, depth+1)
			if i < len(n.Members)-1 {
				b.WriteByte(',')
			}
		}
		newline(b, depth)
		b.WriteByte('}')
	case KindArray:
		if len(n.Items) == 0 {
			b.WriteString("[]")
			return
		}
		b.WriteByte('[')
		for i, item := range n.Items {
			newline(b, depth+1)
			encode(b, item, depth+1)
			if i < len(n.Items)-1 {
				b.WriteByte(',')
			}
		}
		newline(b, depth)
		b.WriteByte(']')
	default:
		b.Write(n.Raw)
	}
}

func newline(b *bytes.Buffer, depth int) {
	b.WriteByte('\n')
	for range depth {
		b.WriteString("  ")
	}
}

// Clone returns a deep copy of n. Literals are shared: they are never
// changed in place.
func (n *Node) Clone() *Node {
	if n == nil {
		return nil
	}
	c := &Node{Kind: n.Kind, Raw: n.Raw}
	if n.Members != nil {
		c.Members = make([]Member, len(n.Members))
		for i, m := range n.Members {
			c.Members[i] = Member{Key: m.Key, RawKey: m.RawKey, Value: m.Value.Clone()}
		}
	}
	if n.Items != nil {
		c.Items = make([]*Node, len(n.Items))
		for i, item := range n.Items {
			c.Items[i] = item.Clone()
		}
	}
	return c
}

// Get returns the value of the first member named key of an object, or nil.
func (n *Node) Get(key string) *Node {
	if n == nil || n.Kind != KindObject {
		return nil
	}
	for _, m := range n.Members {
		if m.Key == key {
			return m.Value
		}
	}
	return nil
}

// index returns the position of the first member named key, or -1.
func (n *Node) index(key string) int {
	for i, m := range n.Members {
		if m.Key == key {
			return i
		}
	}
	return -1
}

// String returns the text of a string scalar, and false for anything else.
func (n *Node) String() (string, bool) {
	if n == nil || n.Kind != KindScalar || len(n.Raw) == 0 || n.Raw[0] != '"' {
		return "", false
	}
	var s string
	if err := json.Unmarshal(n.Raw, &s); err != nil {
		return "", false
	}
	return s, true
}

// Compact returns n as compact JSON: what a Scalar holds, or an object or
// array on one line.
func (n *Node) Compact() json.RawMessage {
	var b bytes.Buffer
	if err := json.Compact(&b, Encode(n)); err != nil {
		// Encode of a decoded or built node is valid JSON; this is a bug.
		return json.RawMessage("null")
	}
	return b.Bytes()
}

// StringLiteral is the JSON literal of a string as DIF writes one in
// canonical DIL JSON: only what JSON requires is escaped, the quote, the
// backslash and the control characters (\n, \r and \t short, the rest,
// backspace and form feed too, as \u00XX); <, >, &, U+2028 and U+2029 are
// written as they are. A real workbench checks this byte for byte.
// Invalid UTF-8 becomes U+FFFD.
func StringLiteral(s string) []byte {
	const hex = "0123456789abcdef"
	b := make([]byte, 0, len(s)+2)
	b = append(b, '"')
	for _, r := range s { // ranging decodes invalid bytes as U+FFFD
		switch {
		case r == '"' || r == '\\':
			b = append(b, '\\', byte(r))
		case r == '\n':
			b = append(b, '\\', 'n')
		case r == '\r':
			b = append(b, '\\', 'r')
		case r == '\t':
			b = append(b, '\\', 't')
		case r < 0x20:
			b = append(b, '\\', 'u', '0', '0', hex[r>>4], hex[r&0xf])
		default:
			b = utf8.AppendRune(b, r)
		}
	}
	return append(b, '"')
}

// newScalar returns a scalar node of a literal.
func newScalar(raw []byte) *Node { return &Node{Kind: KindScalar, Raw: raw} }

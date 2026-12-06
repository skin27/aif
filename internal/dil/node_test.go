package dil

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestEncodeGivesBackCanonicalBytes(t *testing.T) {
	routes, err := os.ReadFile(filepath.Join("testdata", "routes.json"))
	if err != nil {
		t.Fatal(err)
	}
	tests := map[string][]byte{
		"orders":  ordersCanonical(t),
		"routes":  routes,
		"escapes": []byte("{\n  \"a\\u0041\": \"x\\\"y\\u00e9<&>\",\n  \"b\": [],\n  \"c\": {},\n  \"d\": [\n    1e3,\n    -0.5,\n    true,\n    null\n  ]\n}\n"),
		"scalar":  []byte("\"just a string\"\n"),
	}
	for name, raw := range tests {
		t.Run(name, func(t *testing.T) {
			got := Encode(mustDecode(t, raw))
			if !bytes.Equal(got, raw) {
				t.Errorf("encode(decode(x)) != x\ngot:\n%s\nwant:\n%s", got, raw)
			}
		})
	}
}

func TestDecodeRefuses(t *testing.T) {
	deep := bytes.Repeat([]byte("["), maxDepth+2)
	deep = append(deep, bytes.Repeat([]byte("]"), maxDepth+2)...)
	for name, raw := range map[string][]byte{
		"empty":    nil,
		"broken":   []byte(`{"a":`),
		"two":      []byte(`{} {}`),
		"too deep": deep,
	} {
		if _, err := Decode(raw); !errors.Is(err, ErrSyntax) {
			t.Errorf("%s: err = %v, want ErrSyntax", name, err)
		}
	}
}

func TestStringLiteral(t *testing.T) {
	tests := map[string]string{
		`plain`:           `"plain"`,
		`a"b\c`:           `"a\"b\\c"`,
		"<&>":             `"<&>"`,
		"line\nnext":      `"line\nnext"`,
		"\x01":            `"\u0001"`,
		"\x1b\b\f\r\t":    `"\u001b\u0008\u000c\r\t"`,
		"a\u2028b\u2029c": "\"a\u2028b\u2029c\"",
		"\x7f é ☃":        "\"\x7f é ☃\"",
		"\xff":            `"` + "�" + `"`,
	}
	for in, want := range tests {
		if got := string(StringLiteral(in)); got != want {
			t.Errorf("StringLiteral(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestCloneIsDeep(t *testing.T) {
	n := mustDecode(t, []byte(`{"a":{"b":[1,2]}}`))
	c := n.Clone()
	c.Get("a").Get("b").Items[0] = newScalar([]byte("9"))
	c.Get("a").Members = append(c.Get("a").Members, Member{Key: "x", RawKey: []byte(`"x"`), Value: newScalar([]byte("1"))})
	if got := string(n.Compact()); got != `{"a":{"b":[1,2]}}` {
		t.Errorf("the original changed: %s", got)
	}
}

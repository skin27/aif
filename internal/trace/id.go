package trace

import (
	"encoding/base64"
	"errors"
	"regexp"
	"strings"
)

// MaxIDLength is the longest traceId, as api/openapi.yaml bounds it.
const MaxIDLength = 200

// idPrefix starts every traceId of this form, so that another form can
// follow without guessing.
const idPrefix = "t1."

// ID is what a traceId names: an execution (by the state that began it) on
// an instance of an integration, and its message, when the id has room for
// it. A traceId is opaque to a client; the Factory checks the integration
// and routes to the instance, never to one of another integration.
type ID struct {
	Integration string
	Instance    string
	Exec        string
	MessageID   string
}

// statePattern is what a state id of DIF's history is: its segment, the
// offset of its record and its depth, in hexadecimal, such as 1.3f20.0
// (history's stateID). It is checked before it goes into a URL.
var statePattern = regexp.MustCompile(`^[0-9a-f]{1,16}\.[0-9a-f]{1,16}\.[0-9a-f]{1,8}$`)

// ValidState reports whether s can be a state id.
func ValidState(s string) bool { return statePattern.MatchString(s) }

// stepPattern is what a step id of a DIL document may be, as a replay
// names it in from.
var stepPattern = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.:-]{0,199}$`)

// validStep reports whether s can be a step id.
func validStep(s string) bool { return stepPattern.MatchString(s) && s != "." && s != ".." }

// String encodes the id: URL-safe, at most MaxIDLength characters. A
// message id that does not fit is left out.
func (id ID) String() string {
	enc := func(parts ...string) string {
		return idPrefix + base64.RawURLEncoding.EncodeToString([]byte(strings.Join(parts, "\x00")))
	}
	out := enc(id.Integration, id.Instance, id.Exec, id.MessageID)
	if len(out) > MaxIDLength {
		out = enc(id.Integration, id.Instance, id.Exec, "")
	}
	return out
}

// errBadID is the error of a traceId that is not one the Factory made.
var errBadID = errors.New("not a trace id of the Factory")

// ParseID decodes a traceId.
func ParseID(s string) (ID, error) {
	if len(s) > MaxIDLength || !strings.HasPrefix(s, idPrefix) {
		return ID{}, errBadID
	}
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(s, idPrefix))
	if err != nil {
		return ID{}, errBadID
	}
	parts := strings.Split(string(raw), "\x00")
	if len(parts) != 4 {
		return ID{}, errBadID
	}
	id := ID{Integration: parts[0], Instance: parts[1], Exec: parts[2], MessageID: parts[3]}
	if id.Integration == "" || id.Instance == "" || !ValidState(id.Exec) || len(id.Instance) > 253 {
		return ID{}, errBadID
	}
	return id, nil
}

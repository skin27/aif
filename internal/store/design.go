package store

import (
	"errors"
	"time"
)

// ErrStale is returned by AddVersion when another version was added since
// the one the new version is based on.
var ErrStale = errors.New("not based on the latest version")

// Derived is what the workbench made of a document. The store keeps the
// graph as the JSON it is given; it reads nothing in it.
type Derived struct {
	// Parsed says whether the document parses. When it does not, the rest
	// is empty.
	Parsed        bool
	CanonicalText string
	CanonicalJSON string
	Graph         string // JSON
	FlowCount     int
	EntryFlows    []string
	// CountsAll: every flow of the version counts for the integration,
	// because it was counted before its entry flows were known.
	CountsAll bool
	// Scaling is the scaling class of the version, ScalingSingleton or
	// ScalingScalable; "" when it is not known (a version derived before the
	// class was kept). ScalingReason says, for a singleton, why.
	Scaling       string
	ScalingReason string
	// Capabilities is the manifest of the document, as DIF's validation
	// reports it, when HasCapabilities: a version derived before slice 6
	// has none known, and a draft that is not valid has none.
	Capabilities    []Capability
	HasCapabilities bool
}

// The scaling classes of a version.
const (
	ScalingSingleton = "singleton"
	ScalingScalable  = "scalable"
)

// NewVersion is a version to store.
type NewVersion struct {
	Source    string
	Author    string // human or an agent session
	Message   string
	CreatedAt time.Time
	// ByID and ByName are the user on whose behalf it was made, kept as
	// they are given; versions from before they were kept hold LocalUser.
	ByID   string
	ByName string
	// Derived is nil when the document was not looked at yet.
	Derived *Derived
}

// VersionHead is a version without its documents.
type VersionHead struct {
	Number    int
	SHA256    string // of the source, hexadecimal
	Author    string
	Message   string
	CreatedAt time.Time
	ByID      string
	ByName    string
	// IsDerived says whether Derived was filled in; FlowCount and Parsed
	// mean something only then.
	IsDerived bool
	Parsed    bool
	FlowCount int
}

// Version is a version with its documents.
type Version struct {
	VersionHead
	Source  string
	Derived *Derived // nil until it was derived
}

// VersionEntries are the entry flows of one version whose document parsed,
// and whether all its flows count all the same (see Derived.CountsAll).
type VersionEntries struct {
	IntegrationID string
	Version       int
	Flows         []string
	CountsAll     bool
	// Scaling and ScalingReason as in Derived.
	Scaling       string
	ScalingReason string
}

// Draft is the draft of an integration.
type Draft struct {
	IntegrationID string
	BaseVersion   int
	Source        string
	Derived       Derived
	Validation    string // JSON, opaque to the store
	UpdatedAt     time.Time
}

// Note is the note of a target of an integration: the integration itself
// (Flow and Step empty), a flow (Step empty) or a step.
type Note struct {
	IntegrationID string
	Flow          string
	Step          string
	Markdown      string
	Author        string // human or ai
	UpdatedAt     time.Time
	// ByID and By are the id and the name of whom it was written for, kept
	// as they are given; notes from before they were kept hold LocalUser.
	ByID string
	By   string
}

// FlowGauge is the most messages seen in flight at once in one flow within
// one minute. The store keeps the larger of this and what it has.
type FlowGauge struct {
	IntegrationID string
	FlowID        string
	Minute        time.Time
	InFlightMax   int64
}

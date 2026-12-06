package orchestrator

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"log/slog"
	"time"
)

// The trace profiles of a Spec: what a runtime records in DIF's message
// history. They are the TracingProfile values of api/openapi.yaml.
const (
	TraceOff    = "off"
	TraceMarked = "marked"
	TraceAll    = "all"
)

// The bounds of the message history of every runtime that records one:
// per instance, 512 MiB, 24 hours, and a value larger than 256 KiB recorded
// as omitted.
const (
	HistoryMaxBytes      = 512 << 20
	HistoryRetention     = 24 * time.Hour
	HistoryMaxValueBytes = 256 << 10
)

// ChannelsConfig is the channels block of a runtime's service.json: the
// directory of its channel journal and message history, and the history,
// absent when it records nothing.
type ChannelsConfig struct {
	Directory string         `json:"directory"`
	History   *HistoryConfig `json:"history,omitempty"`
}

// HistoryConfig is the history block of DIF's channel configuration.
// Retention is in milliseconds.
type HistoryConfig struct {
	Record        string `json:"record"`
	MaxBytes      int64  `json:"maxBytes"`
	Retention     int64  `json:"retention"`
	MaxValueBytes int64  `json:"maxValueBytes"`
}

// Channels returns the channels block of a runtime whose channels live in
// dir, recording what profile says ("" records all, as an integration made
// before there were profiles does).
func Channels(dir, profile string) ChannelsConfig {
	out := ChannelsConfig{Directory: dir}
	switch profile {
	case TraceOff:
	case TraceMarked:
		out.History = historyConfig("marked")
	default:
		out.History = historyConfig("all")
	}
	return out
}

func historyConfig(record string) *HistoryConfig {
	return &HistoryConfig{Record: record, MaxBytes: HistoryMaxBytes, Retention: HistoryRetention.Milliseconds(), MaxValueBytes: HistoryMaxValueBytes}
}

// ProfileOf is the profile a Spec records: "" is all.
func ProfileOf(profile string) string {
	if profile == "" {
		return TraceAll
	}
	return profile
}

// The environment variables of DIF that hold a runtime's tokens.
const (
	InspectTokenEnv = "DIF_INSPECT_TOKEN"
	ReplayTokenEnv  = "DIF_REPLAY_TOKEN"
)

// tokenBytes is the size of a token's random part: DIF's inspect token
// must have 32 bytes at least.
const tokenBytes = 32

// Tokens are the tokens of the runtimes of one integration: DIF's inspect
// token, which reads the message at a state, and its replay token, which
// replays. They never leave the Factory and are never logged: String and
// LogValue hide them.
type Tokens struct {
	Inspect string
	Replay  string
}

// NewTokens returns two new tokens of 32 random bytes each.
func NewTokens() Tokens {
	return Tokens{Inspect: newToken(), Replay: newToken()}
}

func newToken() string {
	b := make([]byte, tokenBytes)
	_, _ = rand.Read(b) // crypto/rand.Read does not fail
	return base64.RawURLEncoding.EncodeToString(b)
}

// Valid reports whether both tokens are set.
func (t Tokens) Valid() bool { return len(t.Inspect) >= tokenBytes && len(t.Replay) >= tokenBytes }

// String hides the tokens.
func (t Tokens) String() string { return "[tokens]" }

// LogValue hides the tokens from a log record.
func (t Tokens) LogValue() slog.Value { return slog.StringValue("[tokens]") }

// TokenSource is implemented by an orchestrator that gives its runtimes
// tokens of their own, per integration.
type TokenSource interface {
	// RuntimeTokens returns the tokens the runtimes of an integration hold.
	RuntimeTokens(ctx context.Context, integrationID string) (Tokens, error)
}

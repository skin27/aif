package api

import (
	"time"

	"github.com/skin27/aif/internal/fleet"
	"github.com/skin27/aif/internal/orchestrator"
	"github.com/skin27/aif/internal/store"
)

// The types in this file are the schemas of api/openapi.yaml, field for
// field. Nothing else in the Factory knows the wire names.

// utc is a time on the wire: RFC 3339 in UTC. With the omitzero option a
// time that never was is left out.
type utc time.Time

func (t utc) IsZero() bool { return time.Time(t).IsZero() }

func (t utc) MarshalJSON() ([]byte, error) {
	return time.Time(t).UTC().MarshalJSON()
}

type health struct {
	Status  string `json:"status"`
	Version string `json:"version"`
}

type problem struct {
	Title       string       `json:"title"`
	Status      int          `json:"status"`
	Detail      string       `json:"detail,omitempty"`
	Field       string       `json:"field,omitempty"`
	Code        string       `json:"code,omitempty"`
	Diagnostics []diagnostic `json:"diagnostics,omitempty"`
	// Capabilities are, with code ungrantable, what cannot be granted.
	Capabilities []capability `json:"capabilities,omitempty"`
}

type counters struct {
	Processed int64 `json:"processed"`
	Failed    int64 `json:"failed"`
	InFlight  int64 `json:"inFlight"`
}

type replicas struct {
	Desired int `json:"desired"`
	Ready   int `json:"ready"`
	Wanted  int `json:"wanted"`
}

type integrationSummary struct {
	ID              string   `json:"id"`
	Name            string   `json:"name"`
	DesiredState    string   `json:"desiredState"`
	State           string   `json:"state"`
	Reason          string   `json:"reason,omitempty"`
	Version         int      `json:"version"`
	LatestVersion   int      `json:"latestVersion"`
	HasDraft        bool     `json:"hasDraft"`
	Replicas        replicas `json:"replicas"`
	Scaling         scaling  `json:"scaling"`
	Rollout         *rollout `json:"rollout,omitempty"`
	Counters        counters `json:"counters"`
	LastProcessedAt utc      `json:"lastProcessedAt,omitzero"`
	LastFailedAt    utc      `json:"lastFailedAt,omitzero"`
	UpdatedAt       utc      `json:"updatedAt"`
}

type flowSummary struct {
	ID              string   `json:"id"`
	Entry           bool     `json:"entry"`
	State           string   `json:"state"`
	Source          string   `json:"source,omitempty"`
	Counters        counters `json:"counters"`
	LastProcessedAt utc      `json:"lastProcessedAt,omitzero"`
	LastFailedAt    utc      `json:"lastFailedAt,omitzero"`
	MeanDurationMs  *float64 `json:"meanDurationMs,omitempty"`
	MaxDurationMs   *float64 `json:"maxDurationMs,omitempty"`
	LastDurationMs  *float64 `json:"lastDurationMs,omitempty"`
}

type scaling struct {
	Class         string         `json:"class"`
	Reason        string         `json:"reason,omitempty"`
	MinReplicas   int            `json:"minReplicas"`
	MaxReplicas   int            `json:"maxReplicas"`
	Autoscale     autoscale      `json:"autoscale"`
	LastAutoscale *autoscaleStep `json:"lastAutoscale,omitempty"`
}

type autoscale struct {
	Enabled         bool               `json:"enabled"`
	TargetInFlight  int                `json:"targetInFlight"`
	CooldownSeconds int                `json:"cooldownSeconds"`
	Disabled        *autoscaleDisabled `json:"disabled,omitempty"`
}

type autoscaleDisabled struct {
	At    utc       `json:"at"`
	Cause string    `json:"cause"`
	By    *scaledBy `json:"by,omitempty"`
}

type autoscaleStep struct {
	At     utc    `json:"at"`
	From   int    `json:"from"`
	To     int    `json:"to"`
	Reason string `json:"reason"`
}

// scaledBy is api/openapi.yaml's UserRef, of who turned autoscaling off.
type scaledBy struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type rollout struct {
	FromVersion int    `json:"fromVersion,omitempty"`
	ToVersion   int    `json:"toVersion"`
	Phase       string `json:"phase"`
	Reason      string `json:"reason,omitempty"`
	Updated     int    `json:"updated"`
	Ready       int    `json:"ready"`
	StartedAt   utc    `json:"startedAt"`
	EndedAt     utc    `json:"endedAt,omitzero"`
}

type instance struct {
	ID        string `json:"id"`
	Version   int    `json:"version,omitempty"`
	Node      string `json:"node,omitempty"`
	State     string `json:"state"`
	StartedAt utc    `json:"startedAt,omitzero"`
	Restarts  int    `json:"restarts"`
	Reason    string `json:"reason,omitempty"`
}

type integrationDetail struct {
	integrationSummary
	Flows     []flowSummary `json:"flows"`
	Instances []instance    `json:"instances"`
	CreatedAt utc           `json:"createdAt"`
	Grants    []capability  `json:"grants"`
	Sandboxed bool          `json:"sandboxed"`
	Tracing   tracing       `json:"tracing"`
}

// tracing is the Tracing of api/openapi.yaml.
type tracing struct {
	Profile       string            `json:"profile"`
	MaxBytes      int64             `json:"maxBytes"`
	RetentionMs   int64             `json:"retentionMs"`
	MaxValueBytes int64             `json:"maxValueBytes"`
	Instances     []tracingInstance `json:"instances"`
}

type tracingInstance struct {
	Instance string `json:"instance"`
	Oldest   utc    `json:"oldest,omitzero"`
	Bytes    int64  `json:"bytes"`
	Failed   bool   `json:"failed"`
}

func tracingView(t fleet.Tracing) tracing {
	out := tracing{
		Profile: t.Profile, MaxBytes: orchestrator.HistoryMaxBytes, RetentionMs: orchestrator.HistoryRetention.Milliseconds(),
		MaxValueBytes: orchestrator.HistoryMaxValueBytes, Instances: make([]tracingInstance, 0, len(t.Instances)),
	}
	if out.Profile == "" {
		out.Profile = orchestrator.TraceAll
	}
	for _, in := range t.Instances {
		out.Instances = append(out.Instances, tracingInstance{Instance: in.Instance, Oldest: utc(in.Oldest), Bytes: in.Bytes, Failed: in.Failed})
	}
	return out
}

type integrationList struct {
	Integrations []integrationSummary `json:"integrations"`
}

type createIntegration struct {
	ID     *string `json:"id"`
	Name   *string `json:"name"`
	Source *string `json:"source"`
}

type statsBucket struct {
	Start       utc   `json:"start"`
	Processed   int64 `json:"processed"`
	Failed      int64 `json:"failed"`
	InFlightMax int64 `json:"inFlightMax"`
}

type statsSeries struct {
	BucketSeconds int           `json:"bucketSeconds"`
	Buckets       []statsBucket `json:"buckets"`
}

type fleetSnapshot struct {
	At           utc                  `json:"at"`
	Integrations []integrationSummary `json:"integrations"`
}

type fleetDelta struct {
	At      utc                  `json:"at"`
	Changed []integrationSummary `json:"changed"`
	Removed []string             `json:"removed"`
}

type ping struct {
	At utc `json:"at"`
}

func counterView(c fleet.Counters) counters {
	return counters{Processed: c.Processed, Failed: c.Failed, InFlight: c.InFlight}
}

func summaryView(s fleet.Summary) integrationSummary {
	return integrationSummary{
		ID:              s.ID,
		Name:            s.Name,
		DesiredState:    string(s.Desired),
		State:           string(s.State),
		Reason:          s.Reason,
		Version:         s.Version,
		LatestVersion:   s.LatestVersion,
		HasDraft:        s.HasDraft,
		Replicas:        replicas{Desired: s.ReplicasDesired, Ready: s.ReplicasReady, Wanted: s.Replicas},
		Scaling:         scalingView(s.Scaling),
		Rollout:         rolloutView(s.Rollout),
		Counters:        counterView(s.Counters),
		LastProcessedAt: utc(s.LastProcessedAt),
		LastFailedAt:    utc(s.LastFailedAt),
		UpdatedAt:       utc(s.UpdatedAt),
	}
}

func scalingView(s fleet.Scaling) scaling {
	a := s.Autoscale
	out := scaling{Class: s.Class, Reason: s.Reason, MinReplicas: s.Min, MaxReplicas: s.Max,
		Autoscale: autoscale{Enabled: a.Enabled, TargetInFlight: a.TargetInFlight, CooldownSeconds: a.CooldownSeconds}}
	// A review made before slice 6 kept no autoscaling: the defaults.
	if out.Autoscale.TargetInFlight == 0 {
		out.Autoscale.TargetInFlight = store.DefaultTargetInFlight
	}
	if out.Autoscale.CooldownSeconds == 0 {
		out.Autoscale.CooldownSeconds = store.DefaultCooldownSeconds
	}
	if a.DisabledCause != "" {
		d := &autoscaleDisabled{At: utc(a.DisabledAt), Cause: a.DisabledCause}
		if a.DisabledBy.ID != "" {
			d.By = &scaledBy{ID: a.DisabledBy.ID, Name: a.DisabledBy.Name}
		}
		out.Autoscale.Disabled = d
	}
	if !a.Last.At.IsZero() {
		out.LastAutoscale = &autoscaleStep{At: utc(a.Last.At), From: a.Last.From, To: a.Last.To, Reason: a.Last.Reason}
	}
	return out
}

func rolloutView(r fleet.Rollout) *rollout {
	if !r.Active() {
		return nil
	}
	return &rollout{
		FromVersion: r.From, ToVersion: r.To, Phase: r.Phase, Reason: r.Reason, Updated: r.Updated, Ready: r.Ready,
		StartedAt: utc(r.StartedAt), EndedAt: utc(r.EndedAt),
	}
}

func summaryViews(list []fleet.Summary) []integrationSummary {
	out := make([]integrationSummary, 0, len(list))
	for _, s := range list {
		out = append(out, summaryView(s))
	}
	return out
}

func detailView(d fleet.Detail) integrationDetail {
	out := integrationDetail{
		integrationSummary: summaryView(d.Summary),
		Flows:              make([]flowSummary, 0, len(d.Flows)),
		Instances:          make([]instance, 0, len(d.Instances)),
		CreatedAt:          utc(d.CreatedAt),
		Grants:             make([]capability, 0, len(d.Grants)),
		// Every runtime runs in DIF's sandbox with its grants.
		Sandboxed: true,
		Tracing:   tracingView(d.Tracing),
	}
	for _, g := range d.Grants {
		out.Grants = append(out.Grants, capability{Kind: g.Kind, Target: g.Target})
	}
	for _, f := range d.Flows {
		fl := flowSummary{
			ID:              f.ID,
			Entry:           f.Entry,
			State:           f.State,
			Source:          f.Source,
			Counters:        counterView(f.Counters),
			LastProcessedAt: utc(f.LastProcessedAt),
			LastFailedAt:    utc(f.LastFailedAt),
		}
		if f.HasDurations {
			fl.MeanDurationMs, fl.MaxDurationMs, fl.LastDurationMs = &f.MeanDurationMs, &f.MaxDurationMs, &f.LastDurationMs
		}
		out.Flows = append(out.Flows, fl)
	}
	for _, in := range d.Instances {
		out.Instances = append(out.Instances, instance{
			ID:        in.ID,
			Version:   in.Version,
			Node:      in.Node,
			State:     string(in.State),
			StartedAt: utc(in.StartedAt),
			Restarts:  in.Restarts,
			Reason:    in.Reason,
		})
	}
	return out
}

func statsView(buckets []store.Bucket) statsSeries {
	out := statsSeries{BucketSeconds: 60, Buckets: make([]statsBucket, 0, len(buckets))}
	for _, b := range buckets {
		out.Buckets = append(out.Buckets, statsBucket{
			Start: utc(b.Start), Processed: b.Processed, Failed: b.Failed, InFlightMax: b.InFlightMax,
		})
	}
	return out
}

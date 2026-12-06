package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/skin27/aif/internal/auth"
	"github.com/skin27/aif/internal/fleet"
)

// The bounds of a number of replicas in a request.
const (
	minReplicas = 1
	maxReplicas = 100
)

func (s *server) scaleIntegration(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Replicas *int `json:"replicas"`
	}
	if status, detail := decodeBody(w, r, &req, "replicas"); status != 0 {
		s.problem(w, status, detail)
		return
	}
	switch {
	case req.Replicas == nil:
		s.problemAbout(w, http.StatusBadRequest, "", "replicas is required", "replicas", "")
		return
	case *req.Replicas < minReplicas || *req.Replicas > maxReplicas:
		s.problemAbout(w, http.StatusBadRequest, "", fmt.Sprintf("replicas must be a whole number from %d to %d", minReplicas, maxReplicas), "replicas", codeOutOfBounds)
		return
	}
	// A scale by a person turns autoscaling off; the fleet records who.
	u := auth.Actor(r.Context())
	ctx := fleet.WithActor(r.Context(), fleet.Actor{ID: u.ID, Name: u.Name})
	summary, err := s.cfg.Fleet.Scale(ctx, r.PathValue("id"), *req.Replicas)
	if err != nil {
		s.scalingError(w, r, err, "replicas")
		return
	}
	s.ok(w, http.StatusAccepted, summaryView(summary))
}

func (s *server) setScaling(w http.ResponseWriter, r *http.Request) {
	var req struct {
		MinReplicas *int            `json:"minReplicas"`
		MaxReplicas *int            `json:"maxReplicas"`
		Autoscale   json.RawMessage `json:"autoscale"`
	}
	if status, detail := decodeBody(w, r, &req, "minReplicas", "maxReplicas", "autoscale"); status != 0 {
		s.problem(w, status, detail)
		return
	}
	settings, field, detail := readAutoscale(req.Autoscale)
	if detail != "" {
		s.problemAbout(w, http.StatusBadRequest, "", detail, field, "")
		return
	}
	inRange := func(n int) bool { return n >= minReplicas && n <= maxReplicas }
	outOfRange := fmt.Sprintf("must be a whole number from %d to %d", minReplicas, maxReplicas)
	switch {
	case req.MinReplicas == nil:
		s.problemAbout(w, http.StatusBadRequest, "", "minReplicas is required", "minReplicas", "")
		return
	case req.MaxReplicas == nil:
		s.problemAbout(w, http.StatusBadRequest, "", "maxReplicas is required", "maxReplicas", "")
		return
	case !inRange(*req.MinReplicas):
		s.problemAbout(w, http.StatusBadRequest, "", "minReplicas "+outOfRange, "minReplicas", "")
		return
	case !inRange(*req.MaxReplicas):
		s.problemAbout(w, http.StatusBadRequest, "", "maxReplicas "+outOfRange, "maxReplicas", "")
		return
	case *req.MinReplicas > *req.MaxReplicas:
		s.problemAbout(w, http.StatusBadRequest, "", "maxReplicas must not be below minReplicas", "maxReplicas", "")
		return
	}
	summary, err := s.cfg.Fleet.ConfigureScaling(r.Context(), r.PathValue("id"), *req.MinReplicas, *req.MaxReplicas, settings)
	if err != nil {
		field := "maxReplicas"
		var single *fleet.SingletonError
		if errors.As(err, &single) && settings != nil && settings.Enabled && *req.MaxReplicas <= 1 {
			field = "autoscale.enabled"
		}
		s.scalingError(w, r, err, field)
		return
	}
	s.ok(w, http.StatusOK, summaryView(summary))
}

// readAutoscale reads the optional autoscale of a ScalingRequest: nil when
// absent. A problem with it is the field it is about and a detail.
func readAutoscale(raw json.RawMessage) (*fleet.AutoscaleSettings, string, string) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, "", ""
	}
	var a struct {
		Enabled         *bool `json:"enabled"`
		TargetInFlight  *int  `json:"targetInFlight"`
		CooldownSeconds *int  `json:"cooldownSeconds"`
	}
	if status, detail := decodeExact(raw, "autoscale", &a, "enabled", "targetInFlight", "cooldownSeconds"); status != 0 {
		return nil, "autoscale", detail
	}
	switch {
	case a.Enabled == nil:
		return nil, "autoscale.enabled", "autoscale.enabled is required"
	case a.TargetInFlight == nil:
		return nil, "autoscale.targetInFlight", "autoscale.targetInFlight is required"
	case a.CooldownSeconds == nil:
		return nil, "autoscale.cooldownSeconds", "autoscale.cooldownSeconds is required"
	case *a.TargetInFlight < fleet.MinTargetInFlight || *a.TargetInFlight > fleet.MaxTargetInFlight:
		return nil, "autoscale.targetInFlight", fmt.Sprintf("autoscale.targetInFlight must be a whole number from %d to %d", fleet.MinTargetInFlight, fleet.MaxTargetInFlight)
	case *a.CooldownSeconds < fleet.MinCooldownSeconds || *a.CooldownSeconds > fleet.MaxCooldownSeconds:
		return nil, "autoscale.cooldownSeconds", fmt.Sprintf("autoscale.cooldownSeconds must be a whole number from %d to %d", fleet.MinCooldownSeconds, fleet.MaxCooldownSeconds)
	}
	return &fleet.AutoscaleSettings{Enabled: *a.Enabled, TargetInFlight: *a.TargetInFlight, CooldownSeconds: *a.CooldownSeconds}, "", ""
}

// scalingError answers for an error of scaling: 409 with code singleton for
// more than one instance of a singleton, 400 with code out-of-bounds for a
// number outside the bounds, and as fleetError for the rest. field is the
// request's field a refusal is about.
func (s *server) scalingError(w http.ResponseWriter, r *http.Request, err error, field string) {
	var single *fleet.SingletonError
	var bounds *fleet.BoundsError
	switch {
	case errors.As(err, &single):
		s.problemAbout(w, http.StatusConflict, "The integration is a singleton",
			fmt.Sprintf("it may run only one instance: %s fires or polls by itself", single.Reason), field, codeSingleton)
	case errors.As(err, &bounds):
		s.problemAbout(w, http.StatusBadRequest, "",
			fmt.Sprintf("%d replicas is outside the scaling bounds, %d to %d", bounds.Replicas, bounds.Min, bounds.Max), field, codeOutOfBounds)
	case errors.Is(err, fleet.ErrInvalidBounds):
		s.problemAbout(w, http.StatusBadRequest, "", err.Error(), field, "")
	case errors.Is(err, fleet.ErrInvalidAutoscale):
		s.problemAbout(w, http.StatusBadRequest, "", err.Error(), "autoscale", "")
	default:
		s.fleetError(w, r, err)
	}
}

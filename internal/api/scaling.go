package api

import (
	"errors"
	"fmt"
	"net/http"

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
		s.problem(w, http.StatusBadRequest, "replicas is required")
		return
	case *req.Replicas < minReplicas || *req.Replicas > maxReplicas:
		s.problemWith(w, http.StatusBadRequest, "", fmt.Sprintf("replicas must be a whole number from %d to %d", minReplicas, maxReplicas), codeOutOfBounds, nil)
		return
	}
	summary, err := s.cfg.Fleet.Scale(r.Context(), r.PathValue("id"), *req.Replicas)
	if err != nil {
		s.scalingError(w, r, err)
		return
	}
	s.ok(w, http.StatusAccepted, summaryView(summary))
}

func (s *server) setScaling(w http.ResponseWriter, r *http.Request) {
	var req struct {
		MinReplicas *int `json:"minReplicas"`
		MaxReplicas *int `json:"maxReplicas"`
	}
	if status, detail := decodeBody(w, r, &req, "minReplicas", "maxReplicas"); status != 0 {
		s.problem(w, status, detail)
		return
	}
	switch {
	case req.MinReplicas == nil || req.MaxReplicas == nil:
		s.problem(w, http.StatusBadRequest, "minReplicas and maxReplicas are required")
		return
	case *req.MinReplicas < minReplicas || *req.MinReplicas > maxReplicas || *req.MaxReplicas < minReplicas || *req.MaxReplicas > maxReplicas:
		s.problem(w, http.StatusBadRequest, fmt.Sprintf("minReplicas and maxReplicas must be whole numbers from %d to %d", minReplicas, maxReplicas))
		return
	case *req.MinReplicas > *req.MaxReplicas:
		s.problem(w, http.StatusBadRequest, "minReplicas must not be above maxReplicas")
		return
	}
	summary, err := s.cfg.Fleet.SetBounds(r.Context(), r.PathValue("id"), *req.MinReplicas, *req.MaxReplicas)
	if err != nil {
		s.scalingError(w, r, err)
		return
	}
	s.ok(w, http.StatusOK, summaryView(summary))
}

// scalingError answers for an error of scaling: 409 with code singleton for
// more than one instance of a singleton, 400 with code out-of-bounds for a
// number outside the bounds, and as fleetError for the rest.
func (s *server) scalingError(w http.ResponseWriter, r *http.Request, err error) {
	var single *fleet.SingletonError
	var bounds *fleet.BoundsError
	switch {
	case errors.As(err, &single):
		s.problemWith(w, http.StatusConflict, "The integration is a singleton",
			fmt.Sprintf("it may run only one instance: %s fires or polls by itself", single.Reason), codeSingleton, nil)
	case errors.As(err, &bounds):
		s.problemWith(w, http.StatusBadRequest, "",
			fmt.Sprintf("%d replicas is outside the scaling bounds, %d to %d", bounds.Replicas, bounds.Min, bounds.Max), codeOutOfBounds, nil)
	case errors.Is(err, fleet.ErrInvalidBounds):
		s.problem(w, http.StatusBadRequest, err.Error())
	default:
		s.fleetError(w, r, err)
	}
}

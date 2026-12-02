package controllers

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/aio"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/envelope"
)

// AIOController exposes desktop-only endpoints for local all-in-one AGY profile and dashboard control.
type AIOController struct{ Adapter *aio.Adapter }

// Register mounts the AIO status, dashboard, and profile action endpoints.
func (c *AIOController) Register(r chi.Router) {
	r.Get("/agents/agy/aio", c.status)
	r.Put("/agents/agy/aio/dashboard", c.setDashboard)
	r.Get("/agents/agy/aio/profiles", c.profiles)
	r.Post("/agents/agy/aio/profiles", c.start)
}

func (c *AIOController) status(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	running, owned := c.Adapter.DashboardStatus(r.Context())
	envelope.WriteJSON(w, http.StatusOK, AIOStatusResponse{
		Supported: aio.Supported(), Installed: aio.Installed(), DashboardRunning: running, DashboardOwned: owned,
	})
}

func (c *AIOController) setDashboard(w http.ResponseWriter, r *http.Request) {
	var body AIODashboardRequest
	if !decodeConversationBodyLimit(w, r, &body, 1024) {
		return
	}
	if body.Running == nil {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "validation", "AIO_INVALID_DASHBOARD", "Set the requested dashboard state.", nil)
		return
	}
	if err := c.Adapter.SetDashboard(r.Context(), *body.Running); err != nil {
		switch {
		case errors.Is(err, aio.ErrDashboardExternal):
			envelope.WriteAPIError(w, r, http.StatusConflict, "conflict", "AIO_DASHBOARD_EXTERNAL", err.Error(), nil)
		case errors.Is(err, aio.ErrDashboardPort):
			envelope.WriteAPIError(w, r, http.StatusConflict, "conflict", "AIO_DASHBOARD_PORT_IN_USE", err.Error(), nil)
		case errors.Is(err, aio.ErrBusy):
			envelope.WriteAPIError(w, r, http.StatusConflict, "conflict", "AIO_ACTION_BLOCKED", err.Error(), nil)
		default:
			code := "AIO_UNAVAILABLE"
			switch {
			case errors.Is(err, aio.ErrDashboardStart):
				code = "AIO_DASHBOARD_START_FAILED"
			case errors.Is(err, aio.ErrDashboardStop):
				code = "AIO_DASHBOARD_STOP_FAILED"
			}
			envelope.WriteAPIError(w, r, http.StatusServiceUnavailable, "unavailable", code, err.Error(), nil)
		}
		return
	}
	c.status(w, r)
}

func (c *AIOController) profiles(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	job := c.Adapter.Job()
	out := AIOProfilesResponse{Profiles: []AIOProfileResponse{}}
	if job.State != "" {
		out.Job = &AIOJobResponse{Action: job.Action, State: job.State, Reason: job.Reason}
	}
	// AIO status can acquire the same keyring lock as a write. Poll only the
	// job until that write settles, rather than queueing up status commands.
	if job.State != "running" {
		running, _ := c.Adapter.DashboardStatus(r.Context())
		if !running {
			writeAIODashboardStopped(w, r)
			return
		}
		snapshot, err := c.Adapter.Snapshot(r.Context())
		out.Unavailable = err != nil
		if err == nil {
			out.KeyringAvailable = snapshot.Storage.Keyring
			for _, profile := range snapshot.Profiles {
				out.Profiles = append(out.Profiles, AIOProfileResponse{
					Name: profile.Name, Label: profile.Label, Email: profile.Email,
					Active: profile.Name == snapshot.Live.KnownProfile, Primary: profile.Primary, NeedsLogin: profile.NeedsLogin,
				})
			}
		}
	}
	envelope.WriteJSON(w, http.StatusOK, out)
}

func (c *AIOController) start(w http.ResponseWriter, r *http.Request) {
	var body AIOActionRequest
	if !decodeConversationBodyLimit(w, r, &body, 1024) {
		return
	}
	switch err := c.Adapter.Start(r.Context(), body.Action, body.Name); {
	case errors.Is(err, aio.ErrInvalid):
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "validation", "AIO_INVALID_ACTION", err.Error(), nil)
	case errors.Is(err, aio.ErrAGYRunning):
		envelope.WriteAPIError(w, r, http.StatusConflict, "conflict", "AIO_AGY_RUNNING", err.Error(), nil)
	case errors.Is(err, aio.ErrBusy):
		envelope.WriteAPIError(w, r, http.StatusConflict, "conflict", "AIO_ACTION_BLOCKED", err.Error(), nil)
	case errors.Is(err, aio.ErrDashboardStopped):
		writeAIODashboardStopped(w, r)
	case err == nil:
		w.WriteHeader(http.StatusNoContent)
	default:
		envelope.WriteAPIError(w, r, http.StatusServiceUnavailable, "unavailable", "AIO_UNAVAILABLE", aio.ErrUnavailable.Error(), nil)
	}
}

func writeAIODashboardStopped(w http.ResponseWriter, r *http.Request) {
	envelope.WriteAPIError(w, r, http.StatusConflict, "conflict", "AIO_DASHBOARD_STOPPED", aio.ErrDashboardStopped.Error(), nil)
}

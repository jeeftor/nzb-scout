package api

import (
	"net/http"
	"time"

	"github.com/jeeftor/nzb-scout/internal/domain"
)

// restartDelay gives the response time to flush before shutdown begins.
const restartDelay = 250 * time.Millisecond

// restartRun describes the archive run that blocked a restart request.
type restartRun struct {
	Provider  string `json:"provider"`
	Group     string `json:"group"`
	State     string `json:"state"`
	ElapsedMs int64  `json:"elapsedMs"`
}

type restartConflict struct {
	Error *domain.Problem `json:"error"`
	Run   *restartRun     `json:"run"`
}

func mountServer(routes *http.ServeMux, handlers searchHandlers) {
	routes.HandleFunc("POST /api/v1/server/restart", handlers.mutation(handlers.restartServer))
}

// restartServer asks the process to exit so a container restart policy brings
// it back with the saved configuration active. The response is written before
// the shutdown trigger fires. An active header archive run blocks the restart
// with 409 unless the request confirms, which cancels the run first.
func (h searchHandlers) restartServer(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Confirm bool `json:"confirm"`
	}
	if err := decodeJSON(w, r, &input, true); err != nil {
		h.failure(w, err)
		return
	}
	if h.options.Restart == nil {
		writeProblem(w, http.StatusServiceUnavailable, &domain.Problem{Code: "restart_unavailable", Message: "This server cannot restart itself. Restart the nzb-scout process or container instead."})
		return
	}
	if pilot := h.options.HeaderArchive; pilot != nil {
		if provider, group, status, running := pilot.ActiveRun(); running {
			if !input.Confirm {
				writeJSON(w, http.StatusConflict, restartConflict{
					Error: &domain.Problem{Code: "archive_running", Message: "A header archive run is active. Confirm to cancel it and restart the server."},
					Run:   &restartRun{Provider: provider, Group: group, State: status.State, ElapsedMs: status.ElapsedMs},
				})
				return
			}
			pilot.CancelActive()
			h.logger.InfoContext(r.Context(), "Cancelled header archive run for server restart", "provider", provider, "group", group)
		}
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"status": "restarting"})
	go func() {
		time.Sleep(restartDelay)
		h.options.Restart()
	}()
}

package api

import "net/http"

func (h searchHandlers) latestCheck(w http.ResponseWriter, r *http.Request) {
	report, err := h.service.LatestCheck(r.Context(), r.PathValue("id"))
	if err != nil {
		h.failure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, report)
}

func (h searchHandlers) startCheck(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Full      bool     `json:"full"`
		Providers []string `json:"providers"`
	}
	if err := decodeJSON(w, r, &input, true); err != nil {
		h.failure(w, err)
		return
	}
	id, _, err := h.service.StartCheck(r.Context(), r.PathValue("id"), input.Full, input.Providers)
	if err != nil {
		h.failure(w, err)
		return
	}
	w.Header().Set("Location", "/api/v1/results/"+r.PathValue("id")+"/check")
	writeJSON(w, http.StatusAccepted, struct {
		ID string `json:"checkId"`
	}{ID: id})
}

package control

import (
	"net/http"

	"github.com/gesta-run/subpool/internal/domain"
)

func (s *Server) setDefaultModel(w http.ResponseWriter, r *http.Request) {
	var choice domain.DefaultModel
	if !decode(w, r, &choice) {
		return
	}
	if err := choice.Validate(); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.store.SetDefaultModel(r.Context(), choice); err != nil {
		writeStoreError(w, err)
		return
	}
	s.audit(r.Context(), "settings.default_model.update", "settings", "global", "success")
	writeJSON(w, http.StatusOK, choice)
}

// setAPIKeyDefaultModel overrides the default for one key. An empty choice
// removes the override.
func (s *Server) setAPIKeyDefaultModel(w http.ResponseWriter, r *http.Request) {
	var choice domain.DefaultModel
	if !decode(w, r, &choice) {
		return
	}
	if choice != (domain.DefaultModel{}) {
		if err := choice.Validate(); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	keyID := r.PathValue("id")
	if err := s.store.SetAPIKeyDefaultModel(r.Context(), keyID, choice); err != nil {
		writeStoreError(w, err)
		return
	}
	s.audit(r.Context(), "api_key.default_model.update", "api_key", keyID, "success")
	writeJSON(w, http.StatusOK, choice)
}

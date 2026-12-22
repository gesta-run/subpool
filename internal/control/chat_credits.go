package control

import (
	"net/http"
	"regexp"

	"github.com/gesta-run/subpool/internal/domain"
)

var chatRouteModel = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,99}$`)

func (s *Server) configureChatCredits(w http.ResponseWriter, r *http.Request) {
	var route domain.ChatCreditRoute
	if !decode(w, r, &route) {
		return
	}
	route.AccountIDs = normalizeIDs(route.AccountIDs)
	if len(route.AccountIDs) == 0 || len(route.AccountIDs) > 4 || len(route.Models) > 32 {
		writeError(w, http.StatusBadRequest, "provide 1–4 promotional accounts and at most 32 model mappings")
		return
	}
	// Requests for the default model need no mapping, so an empty map is valid.
	if route.Models == nil {
		route.Models = map[string]string{}
	}
	for alias, model := range route.Models {
		if !chatRouteModel.MatchString(alias) || !chatRouteModel.MatchString(model) {
			writeError(w, http.StatusBadRequest, "invalid chat model mapping")
			return
		}
	}
	for _, accountID := range route.AccountIDs {
		account, err := s.store.GetProviderAccount(r.Context(), accountID)
		if err != nil {
			writeStoreError(w, err)
			return
		}
		credentials, official := s.openAICredentials(account)
		if !official || account.CredentialType != domain.CredentialAPIKey || credentials.OpenAIBilling == nil || credentials.OpenAIBilling.AdminKey == "" || !credentials.OpenAIBilling.Valid() {
			writeError(w, http.StatusBadRequest, "accounts must be official OpenAI API accounts with a configured promotional grant")
			return
		}
	}
	poolID := r.PathValue("id")
	if err := s.store.ConfigurePoolChatCredits(r.Context(), poolID, route); err != nil {
		writeStoreError(w, err)
		return
	}
	s.audit(r.Context(), "pool.chat_credits.configure", "pool", poolID, "success")
	writeJSON(w, http.StatusOK, route)
}

func (s *Server) toggleChatCredits(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Enabled *bool `json:"enabled"`
	}
	if !decode(w, r, &request) {
		return
	}
	if request.Enabled == nil {
		writeError(w, http.StatusBadRequest, "enabled is required")
		return
	}
	poolID := r.PathValue("id")
	if err := s.store.SetPoolChatCreditsEnabled(r.Context(), poolID, *request.Enabled); err != nil {
		writeStoreError(w, err)
		return
	}
	action := "pool.chat_credits.disable"
	if *request.Enabled {
		action = "pool.chat_credits.enable"
	}
	s.audit(r.Context(), action, "pool", poolID, "success")
	writeJSON(w, http.StatusOK, request)
}

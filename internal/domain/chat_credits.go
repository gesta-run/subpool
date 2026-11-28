package domain

// ChatCreditRoute opts selected Chat Completions and stateless Responses models
// into promotional inference before the pool's existing route. It does not create memberships.
type ChatCreditRoute struct {
	Enabled    bool              `json:"enabled"`
	AccountIDs []string          `json:"account_ids"`
	Models     map[string]string `json:"models"`
}

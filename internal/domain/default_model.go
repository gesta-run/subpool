package domain

import (
	"errors"
	"regexp"
)

// DefaultModelAlias is the model name clients send to follow the administrator's choice.
const DefaultModelAlias = "default"

var (
	defaultModelName       = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,99}$`)
	defaultReasoningEffort = regexp.MustCompile(`^[a-z]{1,16}$`)
)

// DefaultModel is always chosen as a pair, so an effort never carries over to a
// model that was selected without it.
type DefaultModel struct {
	Model           string `json:"model"`
	ReasoningEffort string `json:"reasoning_effort"`
}

func (choice DefaultModel) Validate() error {
	if choice.Model == DefaultModelAlias || !defaultModelName.MatchString(choice.Model) {
		return errors.New("model must be a concrete model name")
	}
	if !defaultReasoningEffort.MatchString(choice.ReasoningEffort) {
		return errors.New("reasoning_effort is required")
	}
	return nil
}

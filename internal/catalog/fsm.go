package catalog

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

type State string

const (
	StateDraft        State = "DRAFT"
	StateReview       State = "REVIEW"
	StateDRCClean     State = "DRC_CLEAN"
	StateLVSClean     State = "LVS_CLEAN"
	StateVerified     State = "VERIFIED"
	StateTapeoutReady State = "TAPEOUT_READY"
	StateFrozen       State = "FROZEN"
)

var (
	ErrInvalidState   = errors.New("invalid release state")
	ErrReleaseFrozen  = errors.New("release is frozen and immutable")
	ErrInvalidAdvance = errors.New("invalid release state transition")
)

var stateOrder = map[State]int{
	StateDraft:        1,
	StateReview:       2,
	StateDRCClean:     3,
	StateLVSClean:     4,
	StateVerified:     5,
	StateTapeoutReady: 6,
	StateFrozen:       7,
}

func OrderedStates() []State {
	return []State{
		StateDraft,
		StateReview,
		StateDRCClean,
		StateLVSClean,
		StateVerified,
		StateTapeoutReady,
		StateFrozen,
	}
}

func ParseState(raw string) (State, error) {
	s := State(strings.ToUpper(strings.TrimSpace(raw)))
	if _, ok := stateOrder[s]; !ok {
		return "", fmt.Errorf("%w: %q", ErrInvalidState, raw)
	}
	return s, nil
}

func CanTransition(from, to State) error {
	fromRank, okFrom := stateOrder[from]
	if !okFrom {
		return fmt.Errorf("%w: %q", ErrInvalidState, from)
	}
	toRank, okTo := stateOrder[to]
	if !okTo {
		return fmt.Errorf("%w: %q", ErrInvalidState, to)
	}
	if from == StateFrozen {
		return ErrReleaseFrozen
	}
	if toRank < fromRank {
		return fmt.Errorf("%w: cannot demote from %s to %s", ErrInvalidAdvance, from, to)
	}
	return nil
}

func MeetsMinState(actual, required State) bool {
	actualRank, okActual := stateOrder[actual]
	reqRank, okReq := stateOrder[required]
	if !okActual || !okReq {
		return false
	}
	return actualRank >= reqRank
}

type Release struct {
	ID         string    `json:"id"`
	IPName     string    `json:"ip_name"`
	Version    string    `json:"version"`
	Repo       string    `json:"repo"`
	CommitSHA  string    `json:"commit_sha"`
	State      State     `json:"state"`
	TreeSHA256 string    `json:"tree_sha256,omitempty"`
	Notes      string    `json:"notes,omitempty"`
	CreatedBy  string    `json:"created_by"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

type PublishRequest struct {
	IPName     string `json:"ip_name"`
	Version    string `json:"version"`
	Repo       string `json:"repo"`
	CommitSHA  string `json:"commit_sha"`
	State      State  `json:"state,omitempty"`
	TreeSHA256 string `json:"tree_sha256,omitempty"`
	Notes      string `json:"notes,omitempty"`
	Actor      string `json:"actor"`
	Host       string `json:"host,omitempty"`
}

type PromoteRequest struct {
	IPName  string `json:"ip_name"`
	Version string `json:"version"`
	ToState State  `json:"to_state"`
	Notes   string `json:"notes,omitempty"`
	Actor   string `json:"actor"`
	Host    string `json:"host,omitempty"`
}

type ProjectDep struct {
	Project        string    `json:"project"`
	ProjectVersion string    `json:"project_version"`
	IPName         string    `json:"ip_name"`
	IPVersion      string    `json:"ip_version"`
	CommitSHA      string    `json:"commit_sha"`
	UpdatedAt      time.Time `json:"updated_at"`
}

type RegisterDepsRequest struct {
	Project        string       `json:"project"`
	ProjectVersion string       `json:"project_version"`
	Actor          string       `json:"actor"`
	Host           string       `json:"host,omitempty"`
	Deps           []ProjectDep `json:"deps"`
}

package catalog

import (
	"errors"
	"testing"
)

func TestFSMTransitionsAndGates(t *testing.T) {
	if err := CanTransition(StateDraft, StateDRCClean); err != nil {
		t.Fatalf("expected DRAFT -> DRC_CLEAN to succeed: %v", err)
	}
	if err := CanTransition(StateDRCClean, StateFrozen); err != nil {
		t.Fatalf("expected DRC_CLEAN -> FROZEN to succeed: %v", err)
	}
	if err := CanTransition(StateFrozen, StateVerified); !errors.Is(err, ErrReleaseFrozen) {
		t.Fatalf("expected ErrReleaseFrozen, got: %v", err)
	}
	if err := CanTransition(StateVerified, StateDraft); !errors.Is(err, ErrInvalidAdvance) {
		t.Fatalf("expected ErrInvalidAdvance on demotion, got: %v", err)
	}

	if !MeetsMinState(StateTapeoutReady, StateDRCClean) {
		t.Fatalf("expected TAPEOUT_READY to meet DRC_CLEAN gate")
	}
	if MeetsMinState(StateReview, StateDRCClean) {
		t.Fatalf("expected REVIEW not to meet DRC_CLEAN gate")
	}
}

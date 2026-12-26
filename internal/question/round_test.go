package question

import "testing"

func TestCallsRunTogetherShareARoundUntilItLapses(t *testing.T) {
	ctx := WithRounds(t.Context())
	first := JoinRound(ctx)
	if JoinRound(ctx) != first {
		t.Fatal("a second call did not join the standing round")
	}

	first.Lapse()
	<-first.End
	next := JoinRound(ctx)
	select {
	case <-next.End:
		t.Fatal("a call after the lapse joined a lapsed round")
	default:
	}
	if JoinRound(ctx) != next {
		t.Error("the calls after a lapse did not share a round")
	}
}

func TestCallsRunApartNeverShareARound(t *testing.T) {
	first := JoinRound(t.Context())
	if JoinRound(t.Context()) == first {
		t.Error("calls run apart shared a round")
	}
}

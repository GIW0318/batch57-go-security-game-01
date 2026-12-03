package task

import (
	"errors"
	"testing"

	impl "gsb/batch57-go-game-av-02"
)

func newSwitcher(preRoll int) *impl.PlaybackAnchorSwitcher {
	return impl.NewPlaybackAnchorSwitcher(impl.AnchorConfig{PreRollFrames: preRoll})
}

func mustSeek(t *testing.T, s *impl.PlaybackAnchorSwitcher, position int64) impl.Anchor {
	t.Helper()
	anchor, err := s.SeekTo(position)
	if err != nil {
		t.Fatalf("Seek(%d) failed: %v", position, err)
	}
	return anchor
}

func feedN(t *testing.T, s *impl.PlaybackAnchorSwitcher, gen uint64, count int, start int64) impl.Anchor {
	t.Helper()
	var anchor impl.Anchor
	for i := 0; i < count; i++ {
		next, err := s.Feed(gen, start+int64(i))
		if err != nil {
			t.Fatalf("Feed(%d, %d) failed: %v", gen, start+int64(i), err)
		}
		anchor = next
	}
	return anchor
}

func mustCurrent(t *testing.T, s *impl.PlaybackAnchorSwitcher) impl.Anchor {
	t.Helper()
	anchor, ok := s.Current()
	if !ok {
		t.Fatalf("Current() not found")
	}
	return anchor
}

func TestSeekStartsPreRoll(t *testing.T) {
	s := newSwitcher(3)
	if err := s.BeginTick(1); err != nil {
		t.Fatalf("BeginTick failed: %v", err)
	}
	anchor := mustSeek(t, s, 100)
	if anchor.Gen != 1 || anchor.Target != 100 || anchor.State != impl.AnchorPreRoll {
		t.Fatalf("anchor = %+v, want gen 1 preroll target 100", anchor)
	}
	if anchor.PreRollLeft != 3 {
		t.Fatalf("pre-roll left = %d, want 3", anchor.PreRollLeft)
	}
	if current := mustCurrent(t, s); current.Gen != 1 {
		t.Fatalf("current gen = %d, want 1", current.Gen)
	}
	if _, ok := s.Presented(); ok {
		t.Fatalf("Presented() reported a position before any lock")
	}
	if s.Generation() != 1 {
		t.Fatalf("generation = %d, want 1", s.Generation())
	}
	if s.Config().PreRollFrames != 3 {
		t.Fatalf("config = %+v, want pre-roll 3", s.Config())
	}
}

func TestFeedAdvancesPreRoll(t *testing.T) {
	s := newSwitcher(3)
	mustSeek(t, s, 100)
	first := feedN(t, s, 1, 1, 1000)
	if first.PreRollLeft != 2 || first.State != impl.AnchorPreRoll {
		t.Fatalf("after first feed = %+v, want preroll with 2 left", first)
	}
	second := feedN(t, s, 1, 1, 1001)
	if second.PreRollLeft != 1 {
		t.Fatalf("after second feed left = %d, want 1", second.PreRollLeft)
	}
	third := feedN(t, s, 1, 1, 1002)
	if third.PreRollLeft != 0 || third.State != impl.AnchorPrimed {
		t.Fatalf("after third feed = %+v, want primed", third)
	}
	if _, ok := s.Presented(); ok {
		t.Fatalf("Presented() reported a position before commit")
	}
}

func TestFeedRejectsNonMonotonicTimestamp(t *testing.T) {
	s := newSwitcher(3)
	mustSeek(t, s, 100)
	if _, err := s.Feed(1, 1000); err != nil {
		t.Fatalf("first feed failed: %v", err)
	}
	if _, err := s.Feed(1, 1000); !errors.Is(err, impl.ErrNonMonotonic) {
		t.Fatalf("equal timestamp error = %v, want ErrNonMonotonic", err)
	}
	if _, err := s.Feed(1, 999); !errors.Is(err, impl.ErrNonMonotonic) {
		t.Fatalf("decreasing timestamp error = %v, want ErrNonMonotonic", err)
	}
	if got := mustCurrent(t, s); got.PreRollLeft != 2 || got.State != impl.AnchorPreRoll {
		t.Fatalf("anchor after rejected feeds = %+v, want untouched preroll", got)
	}
	if _, err := s.Feed(1, 1001); err != nil {
		t.Fatalf("feed after recovery failed: %v", err)
	}
}

func TestCommitRequiresFullPreRoll(t *testing.T) {
	s := newSwitcher(3)
	mustSeek(t, s, 100)
	if _, err := s.Commit(1); !errors.Is(err, impl.ErrPreRollIncomplete) {
		t.Fatalf("commit at start error = %v, want ErrPreRollIncomplete", err)
	}
	if _, err := s.Feed(1, 500); err != nil {
		t.Fatalf("feed failed: %v", err)
	}
	if _, err := s.Commit(1); !errors.Is(err, impl.ErrPreRollIncomplete) {
		t.Fatalf("commit mid pre-roll error = %v, want ErrPreRollIncomplete", err)
	}
	if got := mustCurrent(t, s); got.State != impl.AnchorPreRoll {
		t.Fatalf("anchor state = %q, want preroll", got.State)
	}
}

func TestCommitLocksAndPresents(t *testing.T) {
	s := newSwitcher(3)
	mustSeek(t, s, 100)
	feedN(t, s, 1, 3, 1000)
	anchor, err := s.Commit(1)
	if err != nil {
		t.Fatalf("Commit failed: %v", err)
	}
	if anchor.State != impl.AnchorLocked || anchor.Gen != 1 {
		t.Fatalf("locked anchor = %+v, want gen 1 locked", anchor)
	}
	pos, ok := s.Presented()
	if !ok || pos != 100 {
		t.Fatalf("presented = %d/%v, want 100", pos, ok)
	}
	again, err := s.Commit(1)
	if err != nil || again.State != impl.AnchorLocked || again.Target != 100 {
		t.Fatalf("second commit = %+v/%v, want same locked anchor", again, err)
	}
}

func TestStaleGenerationRejected(t *testing.T) {
	s := newSwitcher(3)
	mustSeek(t, s, 100)
	mustSeek(t, s, 200)
	if _, err := s.Feed(1, 1000); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("stale feed error = %v, want ErrStaleGeneration", err)
	}
	if _, err := s.Commit(1); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("stale commit error = %v, want ErrStaleGeneration", err)
	}
	if _, err := s.Feed(2, 1000); err != nil {
		t.Fatalf("current generation feed failed: %v", err)
	}
}

func TestDiscontinuitySwitchesGeneration(t *testing.T) {
	s := newSwitcher(3)
	if err := s.BeginTick(1); err != nil {
		t.Fatalf("BeginTick failed: %v", err)
	}
	first, err := s.Discontinuity(100)
	if err != nil {
		t.Fatalf("first Discontinuity failed: %v", err)
	}
	if first.Gen != 1 {
		t.Fatalf("first generation = %d, want 1", first.Gen)
	}
	if err := s.BeginTick(2); err != nil {
		t.Fatalf("second BeginTick failed: %v", err)
	}
	second, err := s.Discontinuity(200)
	if err != nil {
		t.Fatalf("second Discontinuity failed: %v", err)
	}
	if second.Gen != 2 {
		t.Fatalf("second generation = %d, want 2", second.Gen)
	}
	current := mustCurrent(t, s)
	if current.Gen != 2 || current.Target != 200 {
		t.Fatalf("current = %+v, want second discontinuity", current)
	}
	if s.Generation() != 2 {
		t.Fatalf("generation = %d, want 2", s.Generation())
	}
	if _, err := s.Feed(1, 10); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("feed on dropped generation error = %v, want ErrStaleGeneration", err)
	}
	feedN(t, s, 2, 3, 10)
	if _, err := s.Commit(2); err != nil {
		t.Fatalf("Commit failed: %v", err)
	}
	if pos, _ := s.Presented(); pos != 200 {
		t.Fatalf("presented = %d, want 200", pos)
	}
}

func TestPresentFreezesDuringPreRoll(t *testing.T) {
	s := newSwitcher(3)
	mustSeek(t, s, 100)
	feedN(t, s, 1, 3, 1000)
	if _, err := s.Commit(1); err != nil {
		t.Fatalf("first Commit failed: %v", err)
	}
	mustSeek(t, s, 200)
	if pos, ok := s.Presented(); !ok || pos != 100 {
		t.Fatalf("presented during second pre-roll = %d/%v, want frozen at 100", pos, ok)
	}
	feedN(t, s, 2, 3, 2000)
	if pos, _ := s.Presented(); pos != 100 {
		t.Fatalf("presented before second commit = %d, want 100", pos)
	}
	if _, err := s.Commit(2); err != nil {
		t.Fatalf("second Commit failed: %v", err)
	}
	if pos, _ := s.Presented(); pos != 200 {
		t.Fatalf("presented after second commit = %d, want 200", pos)
	}
}

func TestTickMustIncrease(t *testing.T) {
	s := newSwitcher(3)
	if err := s.BeginTick(5); err != nil {
		t.Fatalf("BeginTick(5) failed: %v", err)
	}
	if s.Tick() != 5 {
		t.Fatalf("tick = %d, want 5", s.Tick())
	}
	if err := s.BeginTick(5); !errors.Is(err, impl.ErrTickOrder) {
		t.Fatalf("same tick error = %v, want ErrTickOrder", err)
	}
	if err := s.BeginTick(4); !errors.Is(err, impl.ErrTickOrder) {
		t.Fatalf("decreasing tick error = %v, want ErrTickOrder", err)
	}
	if err := s.BeginTick(-1); !errors.Is(err, impl.ErrTickOrder) {
		t.Fatalf("negative tick error = %v, want ErrTickOrder", err)
	}
}

func TestGenerationMonotonicAcrossSeeks(t *testing.T) {
	s := newSwitcher(3)
	targets := []int64{10, 20, 30, 40}
	for i, target := range targets {
		anchor := mustSeek(t, s, target)
		wantGen := uint64(i + 1)
		if anchor.Gen != wantGen || anchor.Target != target {
			t.Fatalf("seek %d anchor = %+v, want gen %d target %d", i, anchor, wantGen, target)
		}
	}
	if s.Generation() != uint64(len(targets)) {
		t.Fatalf("final generation = %d, want %d", s.Generation(), len(targets))
	}
}

func TestFeedAfterPrimedRejected(t *testing.T) {
	s := newSwitcher(3)
	mustSeek(t, s, 100)
	feedN(t, s, 1, 3, 1000)
	if _, err := s.Feed(1, 2000); !errors.Is(err, impl.ErrPreRollComplete) {
		t.Fatalf("feed after primed error = %v, want ErrPreRollComplete", err)
	}
	if _, err := s.Commit(1); err != nil {
		t.Fatalf("Commit failed: %v", err)
	}
	if _, err := s.Feed(1, 2001); !errors.Is(err, impl.ErrAnchorLocked) {
		t.Fatalf("feed after lock error = %v, want ErrAnchorLocked", err)
	}
}

func TestCommitIdempotent(t *testing.T) {
	s := newSwitcher(2)
	mustSeek(t, s, 55)
	feedN(t, s, 1, 2, 100)
	first, err := s.Commit(1)
	if err != nil {
		t.Fatalf("first Commit failed: %v", err)
	}
	second, err := s.Commit(1)
	if err != nil {
		t.Fatalf("second Commit failed: %v", err)
	}
	if first.Gen != second.Gen || first.State != impl.AnchorLocked || second.State != impl.AnchorLocked {
		t.Fatalf("commits = %+v/%+v, want same locked anchor", first, second)
	}
	if pos, ok := s.Presented(); !ok || pos != 55 {
		t.Fatalf("presented = %d/%v, want 55", pos, ok)
	}
	if s.Generation() != 1 {
		t.Fatalf("generation = %d, want 1", s.Generation())
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	s := newSwitcher(3)
	if err := s.BeginTick(7); err != nil {
		t.Fatalf("BeginTick failed: %v", err)
	}
	mustSeek(t, s, 100)
	feedN(t, s, 1, 1, 1000)
	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newSwitcher(1)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Tick() != 7 {
		t.Fatalf("restored tick = %d, want 7", restored.Tick())
	}
	current := mustCurrent(t, restored)
	if current.Gen != 1 || current.Target != 100 || current.State != impl.AnchorPreRoll || current.PreRollLeft != 2 {
		t.Fatalf("restored anchor = %+v, want gen 1 preroll with 2 left", current)
	}
	feedN(t, restored, 1, 2, 1001)
	if _, err := restored.Commit(1); err != nil {
		t.Fatalf("Commit after restore failed: %v", err)
	}
	if pos, ok := restored.Presented(); !ok || pos != 100 {
		t.Fatalf("presented after restore = %d/%v, want 100", pos, ok)
	}
}

func TestRestoreMalformedKeepsState(t *testing.T) {
	s := newSwitcher(3)
	if err := s.BeginTick(7); err != nil {
		t.Fatalf("BeginTick failed: %v", err)
	}
	mustSeek(t, s, 100)
	if err := s.Restore([]byte("not a snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	bad := []byte(`{"Config":{"PreRollFrames":3},"Tick":7,"HasCurrent":true,"Current":{"Gen":1,"Target":100,"State":"preroll","PreRollLeft":0}}`)
	if err := s.Restore(bad); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("inconsistent anchor restore error = %v, want ErrBadSnapshot", err)
	}
	current := mustCurrent(t, s)
	if current.Gen != 1 || current.Target != 100 || current.State != impl.AnchorPreRoll {
		t.Fatalf("anchor after failed restore = %+v, want preserved", current)
	}
}

func TestInvalidPositions(t *testing.T) {
	s := newSwitcher(3)
	if _, err := s.SeekTo(-1); !errors.Is(err, impl.ErrInvalidPosition) {
		t.Fatalf("negative seek error = %v, want ErrInvalidPosition", err)
	}
	if _, err := s.Discontinuity(-5); !errors.Is(err, impl.ErrInvalidPosition) {
		t.Fatalf("negative discontinuity error = %v, want ErrInvalidPosition", err)
	}
	if s.Generation() != 0 {
		t.Fatalf("generation after rejected positions = %d, want 0", s.Generation())
	}
}

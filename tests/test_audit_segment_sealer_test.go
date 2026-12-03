package task

import (
	"bytes"
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-sys-19"
)

func newSealer(cfg impl.SealerConfig) *impl.AuditSegmentSealer {
	return impl.NewAuditSegmentSealer(cfg)
}

func sealerConfig() impl.SealerConfig {
	return impl.SealerConfig{
		MaxSegments:         8,
		MaxEventsPerSegment: 8,
		MaxSeqJump:          4,
		SigningKey:          "chain-key-1",
	}
}

func mustOpen(t *testing.T, s *impl.AuditSegmentSealer) impl.SegmentInfo {
	t.Helper()
	seg, err := s.OpenSegment()
	if err != nil {
		t.Fatalf("OpenSegment failed: %v", err)
	}
	return seg
}

func mustAppend(t *testing.T, s *impl.AuditSegmentSealer, seq uint64, payload string) impl.EventRecord {
	t.Helper()
	rec, err := s.AppendEvent(seq, payload)
	if err != nil {
		t.Fatalf("AppendEvent(%d, %q) failed: %v", seq, payload, err)
	}
	return rec
}

func mustSeal(t *testing.T, s *impl.AuditSegmentSealer) impl.SegmentInfo {
	t.Helper()
	seg, err := s.SealSegment()
	if err != nil {
		t.Fatalf("SealSegment failed: %v", err)
	}
	return seg
}

func TestOpenSegmentStateMachineAndLimits(t *testing.T) {
	cfg := impl.SealerConfig{MaxSegments: 2, MaxEventsPerSegment: 4, MaxSeqJump: 4, SigningKey: "k1"}
	s := newSealer(cfg)
	if got := s.Config(); got != cfg {
		t.Fatalf("Config() = %+v, want %+v", got, cfg)
	}
	first := mustOpen(t, s)
	if first.ID != "seg-1" || first.Index != 1 || first.State != impl.SegmentOpenState || first.EventCount != 0 {
		t.Fatalf("first segment = %+v, want seg-1 open with no events", first)
	}
	if _, err := s.OpenSegment(); !errors.Is(err, impl.ErrSegmentOpen) {
		t.Fatalf("second open error = %v, want ErrSegmentOpen", err)
	}
	mustAppend(t, s, 1, "boot")
	mustSeal(t, s)
	second := mustOpen(t, s)
	if second.ID != "seg-2" || second.Index != 2 {
		t.Fatalf("second segment = %+v, want seg-2", second)
	}
	mustAppend(t, s, 2, "login")
	mustSeal(t, s)
	if _, err := s.OpenSegment(); !errors.Is(err, impl.ErrSegmentLimit) {
		t.Fatalf("third open error = %v, want ErrSegmentLimit", err)
	}
}

func TestAppendEventValidation(t *testing.T) {
	s := newSealer(sealerConfig())
	if _, err := s.AppendEvent(1, "x"); !errors.Is(err, impl.ErrNoOpenSegment) {
		t.Fatalf("append without open segment = %v, want ErrNoOpenSegment", err)
	}
	mustOpen(t, s)
	if _, err := s.AppendEvent(1, "   "); !errors.Is(err, impl.ErrInvalidPayload) {
		t.Fatalf("blank payload error = %v, want ErrInvalidPayload", err)
	}
	if _, err := s.AppendEvent(0, "x"); !errors.Is(err, impl.ErrInvalidSeq) {
		t.Fatalf("zero sequence error = %v, want ErrInvalidSeq", err)
	}
	mustAppend(t, s, 1, "one")
	if _, err := s.AppendEvent(1, "again"); !errors.Is(err, impl.ErrSeqConflict) {
		t.Fatalf("duplicate sequence error = %v, want ErrSeqConflict", err)
	}
	mustAppend(t, s, 5, "five")
	if _, err := s.AppendEvent(3, "three"); !errors.Is(err, impl.ErrSeqOrder) {
		t.Fatalf("backwards sequence error = %v, want ErrSeqOrder", err)
	}
}

func TestAppendTracksSegmentRange(t *testing.T) {
	s := newSealer(sealerConfig())
	mustOpen(t, s)
	first := mustAppend(t, s, 1, "boot")
	if first.SegmentID != "seg-1" || first.Late || first.OriginSegmentID != "" {
		t.Fatalf("first event = %+v, want regular event in seg-1", first)
	}
	mustAppend(t, s, 2, "auth")
	mustAppend(t, s, 3, "policy")
	info, ok := s.SegmentInfoOf("seg-1")
	if !ok {
		t.Fatal("SegmentInfoOf(seg-1) not found")
	}
	if info.FirstSeq != 1 || info.LastSeq != 3 || info.EventCount != 3 || info.LateCount != 0 {
		t.Fatalf("segment info = %+v, want range 1..3 with three events", info)
	}
	if info.State != impl.SegmentOpenState {
		t.Fatalf("segment state = %q, want open", info.State)
	}
	events := s.EventsOf("seg-1")
	if len(events) != 3 || events[0].Seq != 1 || events[1].Payload != "auth" || events[2].Payload != "policy" {
		t.Fatalf("segment events = %+v, want arrival order", events)
	}
	if _, ok := s.SegmentInfoOf("seg-9"); ok {
		t.Fatal("unknown segment reported as found")
	}
}

func TestJumpCreatesGapMarks(t *testing.T) {
	s := newSealer(sealerConfig())
	mustOpen(t, s)
	mustAppend(t, s, 1, "one")
	mustAppend(t, s, 4, "four")
	gaps := s.Gaps()
	if len(gaps) != 2 || gaps[0].Seq != 2 || gaps[1].Seq != 3 {
		t.Fatalf("gaps = %+v, want seq 2 and 3", gaps)
	}
	if gaps[0].Note != impl.GapNoteUnobserved || gaps[1].Note != impl.GapNoteUnobserved {
		t.Fatalf("gap notes = %+v, want unobserved", gaps)
	}
	if gaps[0].Filled || gaps[1].Filled {
		t.Fatalf("new gap marks = %+v, want unfilled", gaps)
	}
	entries := s.Sequence()
	if len(entries) != 4 {
		t.Fatalf("sequence = %+v, want four entries", entries)
	}
	if entries[0].Kind != impl.EntryEvent || entries[1].Kind != impl.EntryGap ||
		entries[2].Kind != impl.EntryGap || entries[3].Kind != impl.EntryEvent {
		t.Fatalf("sequence kinds = %+v, want event gap gap event", entries)
	}
	if entries[1].SegmentID != "" || entries[1].Note != impl.GapNoteUnobserved {
		t.Fatalf("gap entry = %+v, want segment-free mark with note", entries[1])
	}
	if info, _ := s.SegmentInfoOf("seg-1"); info.EventCount != 2 {
		t.Fatalf("segment event count = %d, want 2 (gap marks are not events)", info.EventCount)
	}
}

func TestJumpBeyondBudget(t *testing.T) {
	cfg := sealerConfig()
	cfg.MaxSeqJump = 2
	s := newSealer(cfg)
	mustOpen(t, s)
	mustAppend(t, s, 1, "one")
	if _, err := s.AppendEvent(5, "five"); !errors.Is(err, impl.ErrSeqJumpTooLarge) {
		t.Fatalf("oversized jump error = %v, want ErrSeqJumpTooLarge", err)
	}
	if gaps := s.Gaps(); len(gaps) != 0 {
		t.Fatalf("gaps after rejected jump = %+v, want none", gaps)
	}
	if entries := s.Sequence(); len(entries) != 1 {
		t.Fatalf("sequence after rejected jump = %+v, want only seq 1", entries)
	}
	mustAppend(t, s, 4, "four")
	if gaps := s.Gaps(); len(gaps) != 2 || gaps[0].Seq != 2 || gaps[1].Seq != 3 {
		t.Fatalf("gaps after accepted jump = %+v, want seq 2 and 3", gaps)
	}
}

func TestRegisterGapIdempotent(t *testing.T) {
	s := newSealer(sealerConfig())
	mustOpen(t, s)
	mustAppend(t, s, 1, "one")
	gap, err := s.RegisterGap(5, "source_lost")
	if err != nil {
		t.Fatalf("RegisterGap(5) failed: %v", err)
	}
	if gap.Seq != 5 || gap.Note != "source_lost" || gap.Filled {
		t.Fatalf("registered gap = %+v, want seq 5 with note", gap)
	}
	again, err := s.RegisterGap(5, "different")
	if err != nil {
		t.Fatalf("second RegisterGap(5) failed: %v", err)
	}
	if again.Note != "source_lost" {
		t.Fatalf("second register note = %q, want first note", again.Note)
	}
	if gaps := s.Gaps(); len(gaps) != 1 {
		t.Fatalf("gaps = %+v, want a single mark for seq 5", gaps)
	}
	blank, err := s.RegisterGap(6, "   ")
	if err != nil {
		t.Fatalf("RegisterGap(6) failed: %v", err)
	}
	if blank.Note != impl.GapNoteManual {
		t.Fatalf("blank note = %q, want %q", blank.Note, impl.GapNoteManual)
	}
	if _, err := s.RegisterGap(1, "dup"); !errors.Is(err, impl.ErrSeqConflict) {
		t.Fatalf("gap on existing event error = %v, want ErrSeqConflict", err)
	}
	if _, err := s.RegisterGap(0, "x"); !errors.Is(err, impl.ErrInvalidSeq) {
		t.Fatalf("zero gap error = %v, want ErrInvalidSeq", err)
	}
	entries := s.Sequence()
	if len(entries) != 3 || entries[2].Seq != 6 || entries[2].Kind != impl.EntryGap {
		t.Fatalf("sequence = %+v, want event then two gap marks", entries)
	}
}

func TestSealBuildsDigestChain(t *testing.T) {
	s := newSealer(sealerConfig())
	mustOpen(t, s)
	mustAppend(t, s, 1, "one")
	mustAppend(t, s, 2, "two")
	first := mustSeal(t, s)
	if first.State != impl.SegmentSealedState || first.Digest == "" || first.PrevDigest != "" {
		t.Fatalf("first sealed segment = %+v, want sealed with digest and no predecessor", first)
	}
	mustOpen(t, s)
	mustAppend(t, s, 3, "three")
	second := mustSeal(t, s)
	if second.PrevDigest != first.Digest {
		t.Fatalf("second prev digest = %q, want %q", second.PrevDigest, first.Digest)
	}
	if second.Digest == first.Digest || second.Digest == "" {
		t.Fatalf("second digest = %q, want a fresh digest", second.Digest)
	}
	head, ok := s.ChainHead()
	if !ok {
		t.Fatal("ChainHead missing after two sealed segments")
	}
	if head.SegmentID != "seg-2" || head.Digest != second.Digest || head.PrevDigest != first.Digest || head.Signature == "" {
		t.Fatalf("chain head = %+v, want signed seg-2 head", head)
	}
	segments := s.Segments()
	if len(segments) != 2 || segments[0].ID != "seg-1" || segments[1].ID != "seg-2" {
		t.Fatalf("segments = %+v, want seg-1 then seg-2", segments)
	}
}

func TestSealEmptySegmentRejected(t *testing.T) {
	s := newSealer(sealerConfig())
	mustOpen(t, s)
	if _, err := s.SealSegment(); !errors.Is(err, impl.ErrEmptySegment) {
		t.Fatalf("empty seal error = %v, want ErrEmptySegment", err)
	}
	info, ok := s.SegmentInfoOf("seg-1")
	if !ok || info.State != impl.SegmentOpenState {
		t.Fatalf("segment after empty seal = %+v, %v; want still open", info, ok)
	}
	mustAppend(t, s, 1, "one")
	mustSeal(t, s)
	if _, err := s.SealSegment(); !errors.Is(err, impl.ErrNoOpenSegment) {
		t.Fatalf("seal without open segment = %v, want ErrNoOpenSegment", err)
	}
}

func TestLateEventRelocated(t *testing.T) {
	s := newSealer(sealerConfig())
	mustOpen(t, s)
	mustAppend(t, s, 1, "one")
	mustAppend(t, s, 3, "three")
	sealed := mustSeal(t, s)
	mustOpen(t, s)
	mustAppend(t, s, 4, "four")
	late := mustAppend(t, s, 2, "two-late")
	if !late.Late || late.SegmentID != "seg-2" || late.OriginSegmentID != "seg-1" {
		t.Fatalf("late event = %+v, want seg-2 record with seg-1 origin", late)
	}
	sealedAgain, _ := s.SegmentInfoOf("seg-1")
	if sealedAgain.Digest != sealed.Digest || sealedAgain.EventCount != 2 {
		t.Fatalf("sealed segment changed: %+v vs %+v", sealedAgain, sealed)
	}
	open, _ := s.SegmentInfoOf("seg-2")
	if open.EventCount != 2 || open.LateCount != 1 {
		t.Fatalf("open segment = %+v, want two events with one late", open)
	}
	if lateEvents := s.LateEvents("seg-2"); len(lateEvents) != 1 || lateEvents[0].Seq != 2 {
		t.Fatalf("late events = %+v, want seq 2", lateEvents)
	}
	entries := s.Sequence()
	if len(entries) != 4 {
		t.Fatalf("sequence = %+v, want four entries", entries)
	}
	if entries[1].Kind != impl.EntryEvent || !entries[1].Late || entries[1].SegmentID != "seg-2" {
		t.Fatalf("relocated entry = %+v, want late event in seg-2", entries[1])
	}
	if _, err := s.AppendEvent(2, "again"); !errors.Is(err, impl.ErrSeqConflict) {
		t.Fatalf("duplicate late event error = %v, want ErrSeqConflict", err)
	}
}

func TestLateEventAfterThreeSegments(t *testing.T) {
	s := newSealer(sealerConfig())
	mustOpen(t, s)
	mustAppend(t, s, 1, "one")
	mustAppend(t, s, 2, "two")
	mustSeal(t, s)
	mustOpen(t, s)
	mustAppend(t, s, 4, "four")
	mustAppend(t, s, 5, "five")
	mustSeal(t, s)
	mustOpen(t, s)
	late := mustAppend(t, s, 3, "three-late")
	if !late.Late || late.SegmentID != "seg-3" {
		t.Fatalf("late event = %+v, want stored in seg-3", late)
	}
	if late.OriginSegmentID != "seg-2" {
		t.Fatalf("origin segment = %q, want last sealed seg-2", late.OriginSegmentID)
	}
	if info, _ := s.SegmentInfoOf("seg-2"); info.EventCount != 2 || info.LateCount != 0 {
		t.Fatalf("sealed seg-2 = %+v, want untouched two events", info)
	}
	if info, _ := s.SegmentInfoOf("seg-3"); info.LateCount != 1 || info.EventCount != 1 {
		t.Fatalf("open seg-3 = %+v, want one late event", info)
	}
}

func TestSegmentEventBudget(t *testing.T) {
	cfg := sealerConfig()
	cfg.MaxEventsPerSegment = 2
	s := newSealer(cfg)
	mustOpen(t, s)
	mustAppend(t, s, 1, "a")
	mustAppend(t, s, 2, "b")
	if _, err := s.AppendEvent(3, "c"); !errors.Is(err, impl.ErrSegmentFull) {
		t.Fatalf("over budget error = %v, want ErrSegmentFull", err)
	}
	info, _ := s.SegmentInfoOf("seg-1")
	if info.EventCount != 2 || info.LastSeq != 2 {
		t.Fatalf("segment after rejected append = %+v, want unchanged", info)
	}
	if entries := s.Sequence(); len(entries) != 2 {
		t.Fatalf("sequence after rejected append = %+v, want unchanged", entries)
	}
	mustSeal(t, s)
	mustOpen(t, s)
	mustAppend(t, s, 3, "c")
}

func TestSnapshotRestoreStable(t *testing.T) {
	s := newSealer(sealerConfig())
	mustOpen(t, s)
	mustAppend(t, s, 1, "one")
	mustAppend(t, s, 3, "three")
	mustSeal(t, s)
	mustOpen(t, s)
	mustAppend(t, s, 4, "four")
	mustAppend(t, s, 2, "two-late")
	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newSealer(sealerConfig())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	headBefore, ok := s.ChainHead()
	if !ok {
		t.Fatal("ChainHead missing before snapshot")
	}
	headAfter, ok := restored.ChainHead()
	if !ok || headAfter != headBefore {
		t.Fatalf("restored chain head = %+v, %v; want %+v", headAfter, ok, headBefore)
	}
	infoBefore, _ := s.SegmentInfoOf("seg-1")
	infoAfter, _ := restored.SegmentInfoOf("seg-1")
	if infoAfter != infoBefore {
		t.Fatalf("restored seg-1 = %+v, want %+v", infoAfter, infoBefore)
	}
	if got, want := len(restored.Sequence()), len(s.Sequence()); got != want {
		t.Fatalf("restored sequence length = %d, want %d", got, want)
	}
	lateEvents := restored.LateEvents("seg-2")
	if len(lateEvents) != 1 || lateEvents[0].Seq != 2 || lateEvents[0].OriginSegmentID != "seg-1" {
		t.Fatalf("restored late events = %+v, want relocated seq 2", lateEvents)
	}
	if err := restored.Restore([]byte("{not a snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if head, ok := restored.ChainHead(); !ok || head != headBefore {
		t.Fatalf("state changed after malformed restore: %+v, %v", head, ok)
	}
	tampered := bytes.Replace(data, []byte("three"), []byte("threex"), 1)
	if err := restored.Restore(tampered); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("tampered restore error = %v, want ErrBadSnapshot", err)
	}
	if head, ok := restored.ChainHead(); !ok || head != headBefore {
		t.Fatalf("state changed after tampered restore: %+v, %v", head, ok)
	}
}

func TestDeterministicChainSignature(t *testing.T) {
	build := func(key string) *impl.AuditSegmentSealer {
		cfg := sealerConfig()
		cfg.SigningKey = key
		s := newSealer(cfg)
		mustOpen(t, s)
		mustAppend(t, s, 1, "one")
		mustAppend(t, s, 2, "two")
		mustSeal(t, s)
		mustOpen(t, s)
		mustAppend(t, s, 3, "three")
		mustSeal(t, s)
		return s
	}
	observe := func(s *impl.AuditSegmentSealer) (string, string) {
		t.Helper()
		head, ok := s.ChainHead()
		if !ok {
			t.Fatal("ChainHead missing")
		}
		return head.Digest, head.Signature
	}
	digestA, sigA := observe(build("key-alpha"))
	digestB, sigB := observe(build("key-alpha"))
	if digestA != digestB || sigA != sigB {
		t.Fatalf("same operations differ: digest %q vs %q, signature %q vs %q", digestA, digestB, sigA, sigB)
	}
	digestC, sigC := observe(build("key-beta"))
	if digestC != digestA {
		t.Fatalf("digest depends on signing key: %q vs %q", digestC, digestA)
	}
	if sigC == sigA {
		t.Fatal("signature ignores the signing key")
	}
}

func TestConcurrentAppendSingleWinner(t *testing.T) {
	s := newSealer(sealerConfig())
	mustOpen(t, s)
	const workers = 24
	var wg sync.WaitGroup
	var mu sync.Mutex
	okCount := 0
	conflictCount := 0
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := s.AppendEvent(1, "same")
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				okCount++
			case errors.Is(err, impl.ErrSeqConflict):
				conflictCount++
			}
		}()
	}
	wg.Wait()
	if okCount != 1 || conflictCount != workers-1 {
		t.Fatalf("concurrent append results: ok=%d conflict=%d, want 1/%d", okCount, conflictCount, workers-1)
	}
	info, _ := s.SegmentInfoOf("seg-1")
	if info.EventCount != 1 {
		t.Fatalf("segment event count = %d, want a single event", info.EventCount)
	}

	sealOK := 0
	sealMissing := 0
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := s.SealSegment()
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				sealOK++
			case errors.Is(err, impl.ErrNoOpenSegment):
				sealMissing++
			}
		}()
	}
	wg.Wait()
	if sealOK != 1 || sealMissing != 11 {
		t.Fatalf("concurrent seal results: ok=%d missing=%d, want 1/11", sealOK, sealMissing)
	}
}

func TestGapMarkedSeqFilledByLateEvent(t *testing.T) {
	s := newSealer(sealerConfig())
	mustOpen(t, s)
	mustAppend(t, s, 1, "one")
	if _, err := s.RegisterGap(2, "source_lost"); err != nil {
		t.Fatalf("RegisterGap(2) failed: %v", err)
	}
	mustAppend(t, s, 3, "three")
	mustSeal(t, s)
	mustOpen(t, s)
	late := mustAppend(t, s, 2, "two-late")
	if !late.Late || late.OriginSegmentID != "seg-1" {
		t.Fatalf("late event = %+v, want origin seg-1", late)
	}
	gaps := s.Gaps()
	if len(gaps) != 1 || gaps[0].Seq != 2 || !gaps[0].Filled {
		t.Fatalf("gaps = %+v, want filled mark for seq 2", gaps)
	}
	entries := s.Sequence()
	if len(entries) != 3 {
		t.Fatalf("sequence = %+v, want three entries", entries)
	}
	if entries[1].Kind != impl.EntryEvent || entries[1].Seq != 2 || !entries[1].Late {
		t.Fatalf("sequence position 2 = %+v, want the late event", entries[1])
	}
}

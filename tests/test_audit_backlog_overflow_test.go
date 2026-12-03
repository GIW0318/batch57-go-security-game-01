package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-sys-05"
)

func newAudit(t *testing.T) *impl.AuditBacklogOverflow {
	t.Helper()
	a := impl.NewAuditBacklogOverflow(impl.AuditConfig{Capacity: 10, DropReserve: 4})
	if cfg := a.Config(); cfg.Capacity != 10 || cfg.DropReserve != 4 {
		t.Fatalf("Config() = %+v, want capacity 10 drop reserve 4", cfg)
	}
	mustRegisterCategory(t, a, "debug", 0, 1, true)
	mustRegisterCategory(t, a, "app", 0, 5, true)
	mustRegisterCategory(t, a, "vault", 0, 0, false)
	mustRegisterCategory(t, a, "security", 0, 9, false)
	return a
}

func mustRegisterCategory(t *testing.T, a *impl.AuditBacklogOverflow, name string, reserved, priority int, droppable bool) impl.CategoryQuota {
	t.Helper()
	quota, err := a.RegisterCategory(name, reserved, priority, droppable)
	if err != nil {
		t.Fatalf("RegisterCategory(%q) failed: %v", name, err)
	}
	return quota
}

func writeAudit(t *testing.T, a *impl.AuditBacklogOverflow, category, recordID, payload string) impl.WriteResult {
	t.Helper()
	result, err := a.Write(category, recordID, payload)
	if err != nil {
		t.Fatalf("Write(%q, %q) failed: %v", category, recordID, err)
	}
	if !result.Written {
		t.Fatalf("Write(%q, %q) = %+v, want written", category, recordID, result)
	}
	return result
}

func TestConfigAndCategoryValidation(t *testing.T) {
	badConfigs := []impl.AuditConfig{
		{Capacity: 0, DropReserve: 0},
		{Capacity: 4, DropReserve: 4},
		{Capacity: 4, DropReserve: 0},
		{Capacity: -1, DropReserve: 1},
	}
	for _, cfg := range badConfigs {
		a := impl.NewAuditBacklogOverflow(cfg)
		if _, err := a.RegisterCategory("x", 0, 0, true); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("RegisterCategory with config %+v error = %v, want ErrInvalidConfig", cfg, err)
		}
	}

	a := impl.NewAuditBacklogOverflow(impl.AuditConfig{Capacity: 4, DropReserve: 1})
	if _, err := a.RegisterCategory("  ", 0, 0, true); !errors.Is(err, impl.ErrInvalidCategory) {
		t.Fatalf("blank category error = %v, want ErrInvalidCategory", err)
	}
	if _, err := a.RegisterCategory("x", -1, 0, true); !errors.Is(err, impl.ErrQuotaRange) {
		t.Fatalf("negative quota error = %v, want ErrQuotaRange", err)
	}
	if _, err := a.RegisterCategory("x", 0, -1, true); !errors.Is(err, impl.ErrQuotaRange) {
		t.Fatalf("negative priority error = %v, want ErrQuotaRange", err)
	}
	if _, err := a.RegisterCategory("x", 4, 0, true); !errors.Is(err, impl.ErrQuotaExceeded) {
		t.Fatalf("oversized quota error = %v, want ErrQuotaExceeded", err)
	}
	quota := mustRegisterCategory(t, a, "x", 2, 3, true)
	if quota.Name != "x" || quota.Reserved != 2 || quota.Used != 0 || quota.Priority != 3 || !quota.Droppable {
		t.Fatalf("registered quota = %+v, want x reserved 2 priority 3 droppable", quota)
	}
}

func TestCategoryDuplicateAndUnknown(t *testing.T) {
	a := newAudit(t)
	if _, err := a.RegisterCategory("app", 0, 5, true); !errors.Is(err, impl.ErrCategoryExists) {
		t.Fatalf("duplicate category error = %v, want ErrCategoryExists", err)
	}
	if _, err := a.Write("missing", "r1", "p"); !errors.Is(err, impl.ErrCategoryNotFound) {
		t.Fatalf("unknown category write error = %v, want ErrCategoryNotFound", err)
	}
	quota, ok := a.Usage("app")
	if !ok || quota.Reserved != 0 || quota.Priority != 5 || quota.Used != 0 {
		t.Fatalf("Usage(app) = %+v, %v; want reserved 0 priority 5 used 0", quota, ok)
	}
	if _, ok := a.Usage("missing"); ok {
		t.Fatalf("Usage(missing) reported an unknown category")
	}
	if a.LastSeq() != 0 {
		t.Fatalf("LastSeq() = %d, want 0 after rejected writes", a.LastSeq())
	}
}

func TestWriteSequenceAndUsage(t *testing.T) {
	a := newAudit(t)
	first := writeAudit(t, a, "debug", "r1", "payload-one")
	second := writeAudit(t, a, "app", "r2", "payload-two")
	if first.Seq != 1 || second.Seq != 2 {
		t.Fatalf("sequence numbers = %d, %d; want 1, 2", first.Seq, second.Seq)
	}
	if first.DropCount != 0 || first.DropSeq != 0 {
		t.Fatalf("clean write result = %+v, want no drop mark", first)
	}
	record, ok := a.RecordOf(1)
	if !ok || record.RecordID != "r1" || record.Category != "debug" || record.Payload != "payload-one" {
		t.Fatalf("RecordOf(1) = %+v, %v; want stored r1", record, ok)
	}
	if _, ok := a.RecordOf(99); ok {
		t.Fatalf("RecordOf(99) reported a missing record")
	}
	quota, ok := a.Usage("debug")
	if !ok || quota.Used != 1 {
		t.Fatalf("Usage(debug) = %+v, %v; want used 1", quota, ok)
	}
	stats := a.Stats()
	if stats.Capacity != 10 || stats.NormalLimit != 6 || stats.Used != 2 || stats.LastSeq != 2 || stats.Dropped != 0 {
		t.Fatalf("Stats() = %+v, want capacity 10 normal 6 used 2 last 2 dropped 0", stats)
	}
	if a.Full() {
		t.Fatalf("Full() = true with 2 of 6 normal slots used")
	}
	if _, err := a.Write("debug", " ", "p"); !errors.Is(err, impl.ErrInvalidRecord) {
		t.Fatalf("blank record id error = %v, want ErrInvalidRecord", err)
	}
}

func TestFullEvictsLowestPriorityOldest(t *testing.T) {
	a := newAudit(t)
	for i := 1; i <= 3; i++ {
		writeAudit(t, a, "debug", fmt.Sprintf("d%d", i), "payload")
	}
	for i := 1; i <= 3; i++ {
		writeAudit(t, a, "app", fmt.Sprintf("a%d", i), "payload")
	}
	if !a.Full() {
		t.Fatalf("Full() = false with all 6 normal slots used")
	}

	first := writeAudit(t, a, "security", "s1", "payload")
	if first.Seq != 7 || first.DropSeq != 8 || first.DropFrom != 1 || first.DropTo != 1 || first.DropCount != 1 {
		t.Fatalf("first eviction result = %+v, want seq 7 drop 8 covering 1", first)
	}
	if _, ok := a.RecordOf(1); ok {
		t.Fatalf("evicted record 1 is still present")
	}
	if quota, _ := a.Usage("debug"); quota.Used != 2 {
		t.Fatalf("debug usage = %d, want 2 after one eviction", quota.Used)
	}

	second := writeAudit(t, a, "security", "s2", "payload")
	if second.Seq != 9 || second.DropFrom != 2 {
		t.Fatalf("second eviction result = %+v, want seq 9 covering 2", second)
	}
	third := writeAudit(t, a, "security", "s3", "payload")
	if third.DropFrom != 3 {
		t.Fatalf("third eviction covered %d, want 3", third.DropFrom)
	}
	fourth := writeAudit(t, a, "security", "s4", "payload")
	if fourth.DropFrom != 4 {
		t.Fatalf("fourth eviction covered %d, want 4 from app", fourth.DropFrom)
	}
	if quota, _ := a.Usage("debug"); quota.Used != 0 {
		t.Fatalf("debug usage = %d, want 0 after debug records are gone", quota.Used)
	}
	if quota, _ := a.Usage("app"); quota.Used != 2 {
		t.Fatalf("app usage = %d, want 2", quota.Used)
	}

	marks := a.DropMarks()
	if len(marks) != 4 {
		t.Fatalf("drop marks = %d, want 4", len(marks))
	}
	wantFrom := []uint64{1, 2, 3, 4}
	wantCategory := []string{"debug", "debug", "debug", "app"}
	for i, mark := range marks {
		if mark.From != wantFrom[i] || mark.To != wantFrom[i] || mark.Count != 1 {
			t.Fatalf("drop mark %d = %+v, want range %d count 1", i, mark, wantFrom[i])
		}
		if mark.Category != wantCategory[i] {
			t.Fatalf("drop mark %d category = %q, want %q", i, mark.Category, wantCategory[i])
		}
	}
}

func TestFullWithoutCandidateReturnsBufferFull(t *testing.T) {
	a := impl.NewAuditBacklogOverflow(impl.AuditConfig{Capacity: 8, DropReserve: 4})
	mustRegisterCategory(t, a, "debug", 0, 1, true)
	mustRegisterCategory(t, a, "security", 0, 9, false)
	for i := 1; i <= 4; i++ {
		writeAudit(t, a, "debug", fmt.Sprintf("d%d", i), "payload")
	}
	for i := 1; i <= 4; i++ {
		writeAudit(t, a, "security", fmt.Sprintf("s%d", i), "payload")
	}
	stats := a.Stats()
	if stats.Used != 4 || stats.Dropped != 4 || stats.LastSeq != 12 {
		t.Fatalf("stats after four evictions = %+v, want used 4 dropped 4 last 12", stats)
	}
	if _, err := a.Write("security", "s5", "payload"); !errors.Is(err, impl.ErrBufferFull) {
		t.Fatalf("write without eviction candidate error = %v, want ErrBufferFull", err)
	}
	if a.LastSeq() != 12 {
		t.Fatalf("LastSeq() = %d after rejected write, want 12", a.LastSeq())
	}
	if got := a.Stats(); got.Used != 4 || got.Dropped != 4 || got.Marks != 4 {
		t.Fatalf("stats after rejected write = %+v, want unchanged", got)
	}
	if len(a.DropMarks()) != 4 {
		t.Fatalf("drop marks = %d after rejected write, want 4", len(a.DropMarks()))
	}
}

func TestDropReserveExhaustedKeepsMarks(t *testing.T) {
	a := impl.NewAuditBacklogOverflow(impl.AuditConfig{Capacity: 6, DropReserve: 1})
	mustRegisterCategory(t, a, "debug", 0, 1, true)
	mustRegisterCategory(t, a, "security", 0, 9, false)
	for i := 1; i <= 5; i++ {
		writeAudit(t, a, "debug", fmt.Sprintf("d%d", i), "payload")
	}
	first := writeAudit(t, a, "security", "s1", "payload")
	if first.Seq != 6 || first.DropSeq != 7 || first.DropFrom != 1 {
		t.Fatalf("first eviction = %+v, want seq 6 drop 7 covering 1", first)
	}
	if _, err := a.Write("security", "s2", "payload"); !errors.Is(err, impl.ErrDropReserveFull) {
		t.Fatalf("write after drop reserve exhaustion error = %v, want ErrDropReserveFull", err)
	}
	if a.LastSeq() != 7 {
		t.Fatalf("LastSeq() = %d, want 7", a.LastSeq())
	}
	marks := a.DropMarks()
	if len(marks) != 1 || marks[0].Seq != 7 || marks[0].From != 1 || marks[0].Count != 1 {
		t.Fatalf("drop marks = %+v, want the single preserved mark", marks)
	}
	if record, ok := a.RecordOf(2); !ok || record.RecordID != "d2" {
		t.Fatalf("RecordOf(2) = %+v, %v; want preserved d2", record, ok)
	}
	if quota, _ := a.Usage("debug"); quota.Used != 4 {
		t.Fatalf("debug usage = %d, want 4", quota.Used)
	}
	if quota, _ := a.Usage("security"); quota.Used != 1 {
		t.Fatalf("security usage = %d, want 1", quota.Used)
	}
}

func TestDuplicateRecordIdempotent(t *testing.T) {
	a := newAudit(t)
	first := writeAudit(t, a, "debug", "r1", "payload-one")
	writeAudit(t, a, "app", "r2", "payload-two")
	again, err := a.Write("app", "r1", "payload-two")
	if err != nil {
		t.Fatalf("duplicate Write(r1) failed: %v", err)
	}
	if !again.Written || again.Seq != first.Seq || again.RecordID != "r1" || again.Category != "debug" {
		t.Fatalf("duplicate result = %+v, want first result seq %d", again, first.Seq)
	}
	stats := a.Stats()
	if stats.Used != 2 || stats.LastSeq != 2 {
		t.Fatalf("stats after duplicate = %+v, want used 2 last 2", stats)
	}
	record, ok := a.RecordOf(first.Seq)
	if !ok || record.Payload != "payload-one" {
		t.Fatalf("record after duplicate = %+v, %v; want original payload", record, ok)
	}
	quota, _ := a.Usage("app")
	if quota.Used != 1 {
		t.Fatalf("app usage = %d, want 1; duplicate must not consume quota", quota.Used)
	}
}

func TestQuotaAdjustment(t *testing.T) {
	a := impl.NewAuditBacklogOverflow(impl.AuditConfig{Capacity: 6, DropReserve: 1})
	mustRegisterCategory(t, a, "alpha", 2, 1, true)
	mustRegisterCategory(t, a, "beta", 2, 2, true)
	writeAudit(t, a, "alpha", "r1", "payload")

	quota, err := a.SetQuota("alpha", 3)
	if err != nil {
		t.Fatalf("SetQuota(alpha, 3) failed: %v", err)
	}
	if quota.Reserved != 3 || quota.Used != 1 {
		t.Fatalf("SetQuota(alpha, 3) = %+v, want reserved 3 used 1", quota)
	}
	if _, err := a.SetQuota("alpha", 6); !errors.Is(err, impl.ErrQuotaExceeded) {
		t.Fatalf("oversized quota adjustment error = %v, want ErrQuotaExceeded", err)
	}
	if _, err := a.SetQuota("alpha", -1); !errors.Is(err, impl.ErrQuotaRange) {
		t.Fatalf("negative quota adjustment error = %v, want ErrQuotaRange", err)
	}
	if _, err := a.SetQuota("missing", 0); !errors.Is(err, impl.ErrCategoryNotFound) {
		t.Fatalf("unknown category adjustment error = %v, want ErrCategoryNotFound", err)
	}
	quota, err = a.SetQuota("alpha", 1)
	if err != nil {
		t.Fatalf("SetQuota(alpha, 1) failed: %v", err)
	}
	if quota.Reserved != 1 || quota.Used != 1 {
		t.Fatalf("SetQuota(alpha, 1) = %+v, want reserved 1 used 1", quota)
	}
}

func TestLastSeqContinuityAcrossDrop(t *testing.T) {
	a := newAudit(t)
	for i := 1; i <= 6; i++ {
		writeAudit(t, a, "debug", fmt.Sprintf("d%d", i), "payload")
	}
	result := writeAudit(t, a, "security", "s1", "payload")
	if result.Seq != 7 || result.DropSeq != 8 || a.LastSeq() != 8 {
		t.Fatalf("allocation = result %+v last %d, want record 7 mark 8", result, a.LastSeq())
	}
	markSeqs := make(map[uint64]bool)
	covered := make(map[uint64]bool)
	for _, mark := range a.DropMarks() {
		markSeqs[mark.Seq] = true
		for seq := mark.From; seq <= mark.To; seq++ {
			covered[seq] = true
		}
	}
	present := 0
	for seq := uint64(1); seq <= a.LastSeq(); seq++ {
		if _, ok := a.RecordOf(seq); ok {
			present++
			continue
		}
		if markSeqs[seq] || covered[seq] {
			present++
		}
	}
	if present != int(a.LastSeq()) {
		t.Fatalf("gapless sequences present = %d of %d", present, a.LastSeq())
	}
	if a.DropMarks()[0].Seq <= result.Seq {
		t.Fatalf("drop mark seq %d is not after record seq %d", a.DropMarks()[0].Seq, result.Seq)
	}
}

func TestDropMarksRecordRangeAndCategory(t *testing.T) {
	a := newAudit(t)
	for i := 1; i <= 6; i++ {
		writeAudit(t, a, "app", fmt.Sprintf("a%d", i), "payload")
	}
	writeAudit(t, a, "security", "s1", "payload")
	marks := a.DropMarks()
	if len(marks) != 1 {
		t.Fatalf("drop marks = %d, want 1", len(marks))
	}
	mark := marks[0]
	if mark.From != 1 || mark.To != 1 || mark.Count != 1 || mark.Category != "app" || mark.Seq != 8 {
		t.Fatalf("drop mark = %+v, want app range 1..1 count 1 seq 8", mark)
	}
	if a.Dropped() != 1 {
		t.Fatalf("Dropped() = %d, want 1", a.Dropped())
	}
}

func TestSnapshotRestoreKeepsSequenceAndIdempotency(t *testing.T) {
	a := newAudit(t)
	writeAudit(t, a, "debug", "r1", "payload-one")
	writeAudit(t, a, "debug", "r2", "payload-two")
	writeAudit(t, a, "debug", "r3", "payload-three")
	writeAudit(t, a, "app", "r4", "payload-four")
	writeAudit(t, a, "app", "r5", "payload-five")
	writeAudit(t, a, "app", "r6", "payload-six")
	writeAudit(t, a, "security", "s1", "payload-security")
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	restored := impl.NewAuditBacklogOverflow(impl.AuditConfig{Capacity: 10, DropReserve: 4})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.LastSeq() != 8 {
		t.Fatalf("restored LastSeq() = %d, want 8", restored.LastSeq())
	}
	stats := restored.Stats()
	if stats.Used != 6 || stats.DropUsed != 1 || stats.Dropped != 1 || stats.Categories != 4 {
		t.Fatalf("restored Stats() = %+v, want used 6 drop used 1 dropped 1 categories 4", stats)
	}
	if len(restored.DropMarks()) != 1 || restored.DropMarks()[0].From != 1 {
		t.Fatalf("restored drop marks = %+v, want one covering 1", restored.DropMarks())
	}
	record, ok := restored.RecordOf(2)
	if !ok || record.RecordID != "r2" || record.Payload != "payload-two" {
		t.Fatalf("restored RecordOf(2) = %+v, %v; want r2", record, ok)
	}
	again, err := restored.Write("app", "r1", "other")
	if err != nil {
		t.Fatalf("duplicate after restore failed: %v", err)
	}
	if again.Seq != 1 || !again.Written {
		t.Fatalf("duplicate after restore = %+v, want first result seq 1", again)
	}
	if restored.LastSeq() != 8 {
		t.Fatalf("LastSeq() = %d after duplicate, want 8", restored.LastSeq())
	}
}

func TestRestoreRejectsBadPayload(t *testing.T) {
	a := newAudit(t)
	writeAudit(t, a, "debug", "r1", "payload")
	if err := a.Restore([]byte("{not-json")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad payload error = %v, want ErrBadSnapshot", err)
	}
	if err := a.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil payload error = %v, want ErrBadSnapshot", err)
	}
	if a.LastSeq() != 1 {
		t.Fatalf("LastSeq() = %d after failed restore, want 1", a.LastSeq())
	}
	record, ok := a.RecordOf(1)
	if !ok || record.RecordID != "r1" {
		t.Fatalf("RecordOf(1) = %+v, %v after failed restore; want r1", record, ok)
	}
}

func TestConcurrentWritesUniqueSequences(t *testing.T) {
	a := impl.NewAuditBacklogOverflow(impl.AuditConfig{Capacity: 40, DropReserve: 4})
	mustRegisterCategory(t, a, "bulk", 0, 1, true)

	const workers = 20
	var wg sync.WaitGroup
	results := make(chan impl.WriteResult, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			result, err := a.Write("bulk", fmt.Sprintf("rec-%02d", n), "payload")
			results <- result
			errs <- err
		}(i)
	}
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent Write failed: %v", err)
		}
	}
	seen := make(map[uint64]bool)
	for result := range results {
		if result.Seq == 0 || seen[result.Seq] {
			t.Fatalf("concurrent sequence %d is zero or duplicated", result.Seq)
		}
		seen[result.Seq] = true
	}
	stats := a.Stats()
	if stats.Used != workers || stats.LastSeq != workers || len(seen) != workers {
		t.Fatalf("concurrent stats = %+v seen %d, want used and last %d", stats, len(seen), workers)
	}
}

func TestStatsAndFullReflectUsage(t *testing.T) {
	a := newAudit(t)
	stats := a.Stats()
	if stats.Capacity != 10 || stats.NormalLimit != 6 || stats.DropReserve != 4 {
		t.Fatalf("initial Stats() = %+v, want capacity 10 normal 6 reserve 4", stats)
	}
	if stats.Used != 0 || stats.DropUsed != 0 || stats.Dropped != 0 || stats.Marks != 0 || stats.LastSeq != 0 || stats.Categories != 4 {
		t.Fatalf("initial counters = %+v, want all zero with 4 categories", stats)
	}
	if a.Full() {
		t.Fatalf("Full() = true on an empty buffer")
	}
	for i := 1; i <= 6; i++ {
		writeAudit(t, a, "debug", fmt.Sprintf("d%d", i), "payload")
	}
	if !a.Full() {
		t.Fatalf("Full() = false after filling the normal budget")
	}
	if got := a.Stats(); got.Used != 6 || got.Marks != 0 || got.DropUsed != 0 {
		t.Fatalf("full Stats() = %+v, want used 6 and no marks", got)
	}
	writeAudit(t, a, "security", "s1", "payload")
	stats = a.Stats()
	if stats.Used != 6 || stats.DropUsed != 1 || stats.Dropped != 1 || stats.Marks != 1 || stats.LastSeq != 8 {
		t.Fatalf("post-eviction Stats() = %+v, want used 6 drop used 1 dropped 1 marks 1 last 8", stats)
	}
}

func TestNonDroppableRecordsAreNeverEvicted(t *testing.T) {
	a := impl.NewAuditBacklogOverflow(impl.AuditConfig{Capacity: 8, DropReserve: 2})
	mustRegisterCategory(t, a, "debug", 0, 1, true)
	mustRegisterCategory(t, a, "vault", 0, 0, false)
	mustRegisterCategory(t, a, "app", 0, 5, true)
	mustRegisterCategory(t, a, "security", 0, 9, false)
	writeAudit(t, a, "debug", "d1", "payload")
	writeAudit(t, a, "debug", "d2", "payload")
	writeAudit(t, a, "vault", "v1", "payload")
	writeAudit(t, a, "vault", "v2", "payload")
	writeAudit(t, a, "app", "a1", "payload")
	writeAudit(t, a, "app", "a2", "payload")

	writeAudit(t, a, "security", "s1", "payload")
	writeAudit(t, a, "security", "s2", "payload")
	for _, seq := range []uint64{3, 4, 5, 6} {
		if _, ok := a.RecordOf(seq); !ok {
			t.Fatalf("record %d was evicted although it is protected", seq)
		}
	}
	if quota, _ := a.Usage("vault"); quota.Used != 2 {
		t.Fatalf("vault usage = %d, want 2", quota.Used)
	}
	if quota, _ := a.Usage("debug"); quota.Used != 0 {
		t.Fatalf("debug usage = %d, want 0 after two evictions", quota.Used)
	}
	if quota, _ := a.Usage("security"); quota.Used != 2 {
		t.Fatalf("security usage = %d, want 2", quota.Used)
	}
	if marks := a.DropMarks(); len(marks) != 2 || marks[0].Category != "debug" || marks[1].Category != "debug" {
		t.Fatalf("drop marks = %+v, want two debug evictions", marks)
	}
}

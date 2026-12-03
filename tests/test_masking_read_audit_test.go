package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-other-04"
)

func newMaskingAudit() *impl.MaskingReadAudit {
	return impl.NewMaskingReadAudit(impl.MaskingConfig{WindowTicks: 5, MaxCountPerEntry: 8})
}

func installBaseRules(t *testing.T, a *impl.MaskingReadAudit) {
	t.Helper()
	err := a.InstallRules(1, []impl.RuleSpec{
		{FieldPath: "user.email", Label: "contact"},
		{FieldPath: "payment", Prefix: true, Label: "financial"},
	})
	if err != nil {
		t.Fatalf("InstallRules(1) failed: %v", err)
	}
}

func submitRead(t *testing.T, a *impl.MaskingReadAudit, readID, subject, object string, paths ...string) []impl.AuditEntry {
	t.Helper()
	entries, err := a.SubmitRead(impl.ReadRequest{ReadID: readID, Subject: subject, Object: object, Paths: paths})
	if err != nil {
		t.Fatalf("SubmitRead(%q) failed: %v", readID, err)
	}
	return entries
}

func TestInstallRulesAndResolvePath(t *testing.T) {
	a := newMaskingAudit()
	if err := a.InstallRules(1, []impl.RuleSpec{{FieldPath: "  ", Label: "blank"}}); !errors.Is(err, impl.ErrInvalidRule) {
		t.Fatalf("blank rule path error = %v, want ErrInvalidRule", err)
	}
	if err := a.InstallRules(1, nil); !errors.Is(err, impl.ErrInvalidRule) {
		t.Fatalf("empty rule list error = %v, want ErrInvalidRule", err)
	}
	if got := a.ActiveVersion(); got != 0 {
		t.Fatalf("active version before install = %d, want 0", got)
	}
	installBaseRules(t, a)
	if got := a.ActiveVersion(); got != 1 {
		t.Fatalf("active version = %d, want 1", got)
	}
	if err := a.InstallRules(1, []impl.RuleSpec{{FieldPath: "user.name"}}); !errors.Is(err, impl.ErrRuleVersionConflict) {
		t.Fatalf("duplicate version error = %v, want ErrRuleVersionConflict", err)
	}
	if err := a.InstallRules(2, []impl.RuleSpec{{FieldPath: "user.email"}, {FieldPath: "user.email"}}); !errors.Is(err, impl.ErrInvalidRule) {
		t.Fatalf("duplicate rule path error = %v, want ErrInvalidRule", err)
	}
	if got := a.ActiveVersion(); got != 1 {
		t.Fatalf("active version after rejected install = %d, want 1", got)
	}
	if rule, ok := a.ResolvePath(1, "user.email"); !ok || rule.Label != "contact" || rule.Prefix {
		t.Fatalf("ResolvePath(user.email) = %+v, %v; want exact contact rule", rule, ok)
	}
	if rule, ok := a.ResolvePath(1, "payment.card"); !ok || !rule.Prefix || rule.Label != "financial" {
		t.Fatalf("ResolvePath(payment.card) = %+v, %v; want prefix financial rule", rule, ok)
	}
	if _, ok := a.ResolvePath(1, "user.email_verified"); ok {
		t.Fatalf("ResolvePath(user.email_verified) matched, want no match")
	}
	if _, ok := a.ResolvePath(1, "payments"); ok {
		t.Fatalf("ResolvePath(payments) matched, want no match at separator boundary")
	}
	if _, ok := a.ResolvePath(7, "user.email"); ok {
		t.Fatalf("ResolvePath on unknown version matched, want no match")
	}
}

func TestSubmitReadRecordsOnlyMaskedFields(t *testing.T) {
	a := newMaskingAudit()
	installBaseRules(t, a)
	entries := submitRead(t, a, "r1", "s1", "o1", "user.email", "user.name")
	if len(entries) != 1 {
		t.Fatalf("entries = %d, want 1", len(entries))
	}
	entry := entries[0]
	if entry.Path != "user.email" || entry.Version != 1 || entry.Label != "contact" {
		t.Fatalf("entry = %+v, want masked user.email under version 1", entry)
	}
	if entry.Count != 1 || entry.Window != 0 || entry.Sealed || entry.Truncated {
		t.Fatalf("entry counters = %+v, want count 1 in window 0 unsealed", entry)
	}
	if entry.EntryID == "" || entry.Subject != "s1" || entry.Object != "o1" {
		t.Fatalf("entry identity = %+v, want bound subject and object", entry)
	}
	all := a.Entries("s1", "o1")
	if len(all) != 1 || all[0].EntryID != entry.EntryID {
		t.Fatalf("Entries(s1, o1) = %+v, want the recorded entry", all)
	}
	if other := a.Entries("s2", "o1"); len(other) != 0 {
		t.Fatalf("Entries(s2, o1) = %+v, want none", other)
	}
}

func TestSubmitReadValidation(t *testing.T) {
	a := newMaskingAudit()
	if _, err := a.SubmitRead(impl.ReadRequest{ReadID: "r1", Subject: "s", Object: "o", Paths: []string{"user.email"}}); !errors.Is(err, impl.ErrRuleNotFound) {
		t.Fatalf("read without rules error = %v, want ErrRuleNotFound", err)
	}
	installBaseRules(t, a)
	if _, err := a.SubmitRead(impl.ReadRequest{ReadID: " ", Subject: "s", Object: "o", Paths: []string{"user.email"}}); !errors.Is(err, impl.ErrInvalidRead) {
		t.Fatalf("blank read id error = %v, want ErrInvalidRead", err)
	}
	if _, err := a.SubmitRead(impl.ReadRequest{ReadID: "r", Subject: "s", Object: "o"}); !errors.Is(err, impl.ErrInvalidRead) {
		t.Fatalf("empty path list error = %v, want ErrInvalidRead", err)
	}
	if _, err := a.SubmitRead(impl.ReadRequest{ReadID: "r", Subject: "s", Object: "o", Paths: []string{" "}}); !errors.Is(err, impl.ErrInvalidRead) {
		t.Fatalf("blank path error = %v, want ErrInvalidRead", err)
	}
	entries := submitRead(t, a, "r-ok", "s", "o", "payment.card")
	if len(entries) != 1 || entries[0].Path != "payment" {
		t.Fatalf("valid read entries = %+v, want canonical payment path", entries)
	}
}

func TestDuplicateReadIDIsIdempotent(t *testing.T) {
	a := newMaskingAudit()
	installBaseRules(t, a)
	first := submitRead(t, a, "r1", "s1", "o1", "user.email")
	if len(first) != 1 {
		t.Fatalf("first read entries = %d, want 1", len(first))
	}
	if err := a.AdvanceTo(9); err != nil {
		t.Fatalf("AdvanceTo(9) failed: %v", err)
	}
	second := submitRead(t, a, "r1", "s1", "o1", "user.email")
	if len(second) != 1 {
		t.Fatalf("second read entries = %d, want 1", len(second))
	}
	if second[0].EntryID != first[0].EntryID {
		t.Fatalf("second entry id = %q, want %q", second[0].EntryID, first[0].EntryID)
	}
	if second[0].Count != 1 || second[0].Window != 0 {
		t.Fatalf("second read entry = %+v, want unchanged count 1 in window 0", second[0])
	}
	if all := a.Entries("s1", "o1"); len(all) != 1 {
		t.Fatalf("stored entries = %d, want 1", len(all))
	}
}

func TestSameWindowMergeCounts(t *testing.T) {
	a := newMaskingAudit()
	installBaseRules(t, a)
	submitRead(t, a, "r1", "s1", "o1", "user.email")
	submitRead(t, a, "r2", "s1", "o1", "user.email")
	entries := submitRead(t, a, "r3", "s1", "o1", "user.email")
	if len(entries) != 1 || entries[0].Count != 3 {
		t.Fatalf("merged entries = %+v, want one entry with count 3", entries)
	}
	if all := a.Entries("s1", "o1"); len(all) != 1 || all[0].Count != 3 {
		t.Fatalf("stored entries = %+v, want one merged entry", all)
	}
}

func TestDifferentFieldsStaySeparate(t *testing.T) {
	a := newMaskingAudit()
	installBaseRules(t, a)
	entries := submitRead(t, a, "r1", "s1", "o1", "user.email", "payment.card")
	if len(entries) != 2 {
		t.Fatalf("entries = %d, want 2", len(entries))
	}
	if entries[0].Path != "user.email" || entries[1].Path != "payment" {
		t.Fatalf("entry paths = %q, %q; want user.email then payment", entries[0].Path, entries[1].Path)
	}
	if entries[0].EntryID == entries[1].EntryID {
		t.Fatalf("entry ids equal = %q, want distinct entries", entries[0].EntryID)
	}
	entries = submitRead(t, a, "r2", "s1", "o1", "payment.card")
	if len(entries) != 1 || entries[0].Count != 2 {
		t.Fatalf("second read entries = %+v, want payment count 2", entries)
	}
	if email := a.Entries("s1", "o1")[0]; email.Count != 1 {
		t.Fatalf("email entry count = %d, want untouched 1", email.Count)
	}
}

func TestCountCapMarksTruncated(t *testing.T) {
	a := impl.NewMaskingReadAudit(impl.MaskingConfig{WindowTicks: 10, MaxCountPerEntry: 2})
	installBaseRules(t, a)
	submitRead(t, a, "r1", "s1", "o1", "user.email")
	entries := submitRead(t, a, "r2", "s1", "o1", "user.email")
	if entries[0].Count != 2 || entries[0].Truncated {
		t.Fatalf("entry at cap = %+v, want count 2 without truncation", entries[0])
	}
	entries = submitRead(t, a, "r3", "s1", "o1", "user.email")
	if entries[0].Count != 2 || !entries[0].Truncated {
		t.Fatalf("entry past cap = %+v, want count 2 truncated", entries[0])
	}
	entries = submitRead(t, a, "r4", "s1", "o1", "user.email")
	if entries[0].Count != 2 || !entries[0].Truncated {
		t.Fatalf("entry far past cap = %+v, want count 2 truncated", entries[0])
	}
}

func TestNewWindowStartsNewEntry(t *testing.T) {
	a := impl.NewMaskingReadAudit(impl.MaskingConfig{WindowTicks: 5, MaxCountPerEntry: 8})
	installBaseRules(t, a)
	first := submitRead(t, a, "r1", "s1", "o1", "user.email")
	if first[0].Window != 0 {
		t.Fatalf("first window = %d, want 0", first[0].Window)
	}
	if err := a.AdvanceTo(6); err != nil {
		t.Fatalf("AdvanceTo(6) failed: %v", err)
	}
	second := submitRead(t, a, "r2", "s1", "o1", "user.email")
	if len(second) != 1 || second[0].Window != 1 {
		t.Fatalf("second read = %+v, want one entry in window 1", second)
	}
	if second[0].EntryID == first[0].EntryID {
		t.Fatalf("entry id reused across windows = %q", second[0].EntryID)
	}
	all := a.Entries("s1", "o1")
	if len(all) != 2 || all[0].Window != 0 || all[1].Window != 1 {
		t.Fatalf("entries = %+v, want window 0 then window 1", all)
	}
	if all[0].Count != 1 || all[1].Count != 1 {
		t.Fatalf("entry counts = %d, %d; want 1 each", all[0].Count, all[1].Count)
	}
}

func TestSealCurrentBlocksNewReads(t *testing.T) {
	a := newMaskingAudit()
	installBaseRules(t, a)
	entries := submitRead(t, a, "r1", "s1", "o1", "user.email")
	sealed, err := a.SealCurrent()
	if err != nil {
		t.Fatalf("SealCurrent failed: %v", err)
	}
	if sealed != 0 {
		t.Fatalf("sealed window = %d, want 0", sealed)
	}
	stored, ok := a.Entry(entries[0].EntryID)
	if !ok || !stored.Sealed {
		t.Fatalf("stored entry = %+v, %v; want sealed", stored, ok)
	}
	if _, err := a.SubmitRead(impl.ReadRequest{ReadID: "r2", Subject: "s1", Object: "o1", Paths: []string{"user.email"}}); !errors.Is(err, impl.ErrWindowSealed) {
		t.Fatalf("read in sealed window error = %v, want ErrWindowSealed", err)
	}
	repeat := submitRead(t, a, "r1", "s1", "o1", "user.email")
	if len(repeat) != 1 || repeat[0].Count != 1 {
		t.Fatalf("repeated read after seal = %+v, want original entry", repeat)
	}
	if err := a.AdvanceTo(6); err != nil {
		t.Fatalf("AdvanceTo(6) failed: %v", err)
	}
	next := submitRead(t, a, "r3", "s1", "o1", "user.email")
	if len(next) != 1 || next[0].Window != 1 || next[0].Sealed {
		t.Fatalf("read in new window = %+v, want open window 1 entry", next)
	}
}

func TestRuleVersionChangeAffectsOnlyNewReads(t *testing.T) {
	a := newMaskingAudit()
	installBaseRules(t, a)
	first := submitRead(t, a, "r1", "s1", "o1", "user.email")
	if len(first) != 1 || first[0].Version != 1 {
		t.Fatalf("version 1 read = %+v, want one entry at version 1", first)
	}
	if err := a.InstallRules(2, []impl.RuleSpec{{FieldPath: "payment", Prefix: true, Label: "financial_v2"}}); err != nil {
		t.Fatalf("InstallRules(2) failed: %v", err)
	}
	if got := a.ActiveVersion(); got != 2 {
		t.Fatalf("active version = %d, want 2", got)
	}
	if entries := submitRead(t, a, "r2", "s1", "o1", "user.email"); len(entries) != 0 {
		t.Fatalf("email read under version 2 = %+v, want no entry", entries)
	}
	second := submitRead(t, a, "r3", "s2", "o2", "payment.card")
	if len(second) != 1 || second[0].Version != 2 || second[0].Label != "financial_v2" {
		t.Fatalf("payment read under version 2 = %+v, want version 2 entry", second)
	}
	old := a.EntriesByVersion(1)
	if len(old) != 1 || old[0].Version != 1 || old[0].Label != "contact" {
		t.Fatalf("entries by version 1 = %+v, want original entry untouched", old)
	}
	if got := a.EntriesByVersion(2); len(got) != 1 || got[0].Path != "payment" {
		t.Fatalf("entries by version 2 = %+v, want one payment entry", got)
	}
	if got := a.EntriesByVersion(3); len(got) != 0 {
		t.Fatalf("entries by version 3 = %+v, want none", got)
	}
}

func TestEntryLookupAndOrdering(t *testing.T) {
	a := impl.NewMaskingReadAudit(impl.MaskingConfig{WindowTicks: 4, MaxCountPerEntry: 8})
	installBaseRules(t, a)
	submitRead(t, a, "r1", "s1", "o1", "user.email")
	if err := a.AdvanceTo(5); err != nil {
		t.Fatalf("AdvanceTo(5) failed: %v", err)
	}
	second := submitRead(t, a, "r2", "s1", "o1", "user.email")
	all := a.Entries("s1", "o1")
	if len(all) != 2 || all[0].Window != 0 || all[1].Window != 1 {
		t.Fatalf("entries = %+v, want ascending window order", all)
	}
	if all[0].EntryID >= all[1].EntryID {
		t.Fatalf("entry ids = %q, %q; want ascending ids", all[0].EntryID, all[1].EntryID)
	}
	found, ok := a.Entry(second[0].EntryID)
	if !ok || found.Window != 1 {
		t.Fatalf("Entry(%q) = %+v, %v; want window 1", second[0].EntryID, found, ok)
	}
	if _, ok := a.Entry("aq-999999"); ok {
		t.Fatalf("Entry(unknown) found, want false")
	}
}

func TestTickRegressionRejected(t *testing.T) {
	a := newMaskingAudit()
	installBaseRules(t, a)
	if err := a.AdvanceTo(11); err != nil {
		t.Fatalf("AdvanceTo(11) failed: %v", err)
	}
	if got := a.Tick(); got != 11 {
		t.Fatalf("tick = %d, want 11", got)
	}
	if err := a.AdvanceTo(9); !errors.Is(err, impl.ErrTickRegression) {
		t.Fatalf("AdvanceTo(9) error = %v, want ErrTickRegression", err)
	}
	if got := a.Tick(); got != 11 {
		t.Fatalf("tick after rejected move = %d, want 11", got)
	}
	entries := submitRead(t, a, "r1", "s1", "o1", "user.email")
	if len(entries) != 1 || entries[0].Window != 2 {
		t.Fatalf("read at tick 10 = %+v, want window 2", entries)
	}
}

func TestConcurrentReadsMergeIntoOneEntry(t *testing.T) {
	a := impl.NewMaskingReadAudit(impl.MaskingConfig{WindowTicks: 100, MaxCountPerEntry: 64})
	installBaseRules(t, a)
	const workers = 24
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			_, err := a.SubmitRead(impl.ReadRequest{
				ReadID:  "read-" + string(rune('a'+idx)),
				Subject: "s1",
				Object:  "o1",
				Paths:   []string{"user.email"},
			})
			errs <- err
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent SubmitRead failed: %v", err)
		}
	}
	all := a.Entries("s1", "o1")
	if len(all) != 1 || all[0].Count != workers {
		t.Fatalf("entries = %+v, want one entry with count %d", all, workers)
	}
}

func TestSnapshotRestoreKeepsEntriesAndReadIDs(t *testing.T) {
	a := newMaskingAudit()
	installBaseRules(t, a)
	submitRead(t, a, "r1", "s1", "o1", "user.email")
	submitRead(t, a, "r2", "s1", "o1", "user.email")
	if err := a.AdvanceTo(7); err != nil {
		t.Fatalf("AdvanceTo(7) failed: %v", err)
	}
	submitRead(t, a, "r3", "s1", "o1", "payment.card")
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newMaskingAudit()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.ActiveVersion(); got != 1 {
		t.Fatalf("restored version = %d, want 1", got)
	}
	all := restored.Entries("s1", "o1")
	if len(all) != 2 || all[0].Count != 2 || all[1].Window != 1 {
		t.Fatalf("restored entries = %+v, want merged window 0 and window 1 entries", all)
	}
	repeat := submitRead(t, restored, "r1", "s1", "o1", "user.email")
	if len(repeat) != 1 || repeat[0].Count != 2 {
		t.Fatalf("repeated read after restore = %+v, want count 2", repeat)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot error = %v, want ErrBadSnapshot", err)
	}
	if got := restored.Entries("s1", "o1"); len(got) != 2 {
		t.Fatalf("entries after bad restore = %d, want 2", len(got))
	}
}

func TestRepeatedPathWithinRequestCountsOnce(t *testing.T) {
	a := newMaskingAudit()
	installBaseRules(t, a)
	entries := submitRead(t, a, "r1", "s1", "o1", "user.email", "user.email", "user.name")
	if len(entries) != 1 || entries[0].Count != 1 {
		t.Fatalf("entries = %+v, want one entry with count 1", entries)
	}
	if got := a.Entries("s1", "o1"); len(got) != 1 || got[0].Count != 1 {
		t.Fatalf("stored entries = %+v, want one entry with count 1", got)
	}
	entries = submitRead(t, a, "r2", "s1", "o1", "payment.card", "payment.card")
	if len(entries) != 1 || entries[0].Count != 1 || entries[0].Path != "payment" {
		t.Fatalf("prefix read entries = %+v, want payment count 1", entries)
	}
}

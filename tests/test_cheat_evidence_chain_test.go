package task

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	impl "gsb/batch57-go-game-dev-16"
)

func newChain() *impl.CheatEvidenceChain {
	return impl.NewCheatEvidenceChain(impl.EvidenceConfig{MaxEntries: 12, MaxInputDigestLen: 32})
}

func appendEvidence(t *testing.T, c *impl.CheatEvidenceChain, frame uint64, input string) impl.EvidenceEntry {
	t.Helper()
	entry, err := c.AppendEvidence(frame, input)
	if err != nil {
		t.Fatalf("AppendEvidence(%d, %q) failed: %v", frame, input, err)
	}
	return entry
}

func TestConfigAndFirstAppend(t *testing.T) {
	c := newChain()
	if got := c.Config(); got.MaxEntries != 12 || got.MaxInputDigestLen != 32 {
		t.Fatalf("Config() = %+v, want MaxEntries 12 MaxInputDigestLen 32", got)
	}
	if got := c.State(); got != impl.ChainCollecting {
		t.Fatalf("State() = %q, want collecting", got)
	}
	entry := appendEvidence(t, c, 10, "frame-input-a")
	if entry.Index != 1 || entry.EntryID == "" {
		t.Fatalf("first entry = %+v, want index 1 with identity", entry)
	}
	if entry.Frame != 10 || entry.InputDigest != "frame-input-a" {
		t.Fatalf("first entry binding = %+v, want frame 10 input frame-input-a", entry)
	}
	if entry.PrevDigest != impl.EvidenceRootDigest {
		t.Fatalf("first entry prev digest = %q, want root digest", entry.PrevDigest)
	}
	if len(entry.ChainDigest) != 64 {
		t.Fatalf("first entry chain digest = %q, want 64 hex characters", entry.ChainDigest)
	}
	if got, ok := c.DigestOf(entry.EntryID); !ok || got != entry.ChainDigest {
		t.Fatalf("DigestOf(first) = %q, %v; want %q", got, ok, entry.ChainDigest)
	}
}

func TestAppendValidation(t *testing.T) {
	c := newChain()
	if _, err := c.AppendEvidence(0, "input-a"); !errors.Is(err, impl.ErrInvalidEvidence) {
		t.Fatalf("frame zero error = %v, want ErrInvalidEvidence", err)
	}
	if _, err := c.AppendEvidence(1, ""); !errors.Is(err, impl.ErrInvalidEvidence) {
		t.Fatalf("blank input digest error = %v, want ErrInvalidEvidence", err)
	}
	if _, err := c.AppendEvidence(1, strings.Repeat("a", 33)); !errors.Is(err, impl.ErrInvalidEvidence) {
		t.Fatalf("oversized input digest error = %v, want ErrInvalidEvidence", err)
	}
	first := appendEvidence(t, c, 1, "input-a")
	if first.Index != 1 {
		t.Fatalf("first entry index = %d, want 1", first.Index)
	}
	second, err := c.AppendEvidence(1, "input-b")
	if err != nil {
		t.Fatalf("AppendEvidence on the same frame failed: %v", err)
	}
	if second.Frame != 1 {
		t.Fatalf("same frame entry = %+v, want frame 1", second)
	}
}

func TestFrameOrderRejected(t *testing.T) {
	c := newChain()
	appendEvidence(t, c, 5, "input-a")
	if _, err := c.AppendEvidence(4, "input-b"); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("backwards frame error = %v, want ErrFrameOrder", err)
	}
	if got := len(c.Entries()); got != 1 {
		t.Fatalf("entry count = %d, want 1 after rejected append", got)
	}
}

func TestDigestLinksPreviousEntry(t *testing.T) {
	c := newChain()
	first := appendEvidence(t, c, 1, "input-a")
	second := appendEvidence(t, c, 2, "input-b")
	third := appendEvidence(t, c, 3, "input-c")
	if first.PrevDigest != impl.EvidenceRootDigest {
		t.Fatalf("first prev digest = %q, want root digest", first.PrevDigest)
	}
	if second.PrevDigest != first.ChainDigest || third.PrevDigest != second.ChainDigest {
		t.Fatalf("prev links = %q/%q, want %q/%q", second.PrevDigest, third.PrevDigest, first.ChainDigest, second.ChainDigest)
	}
	if first.ChainDigest == second.ChainDigest || second.ChainDigest == third.ChainDigest {
		t.Fatalf("neighbouring entries share a chain digest")
	}
	prev, err := c.LinkPrev(second.EntryID)
	if err != nil {
		t.Fatalf("LinkPrev(second) failed: %v", err)
	}
	if prev != first.ChainDigest {
		t.Fatalf("LinkPrev(second) = %q, want %q", prev, first.ChainDigest)
	}
	alternative, err := c.ComputeDigest(second.PrevDigest, second.Frame, "input-z")
	if err != nil {
		t.Fatalf("ComputeDigest failed: %v", err)
	}
	if alternative == second.ChainDigest {
		t.Fatalf("different input digest produced the same chain digest")
	}
}

func TestComputeDigestDeterministic(t *testing.T) {
	c := newChain()
	first, err := c.ComputeDigest(impl.EvidenceRootDigest, 7, "input-a")
	if err != nil {
		t.Fatalf("first ComputeDigest failed: %v", err)
	}
	second, err := c.ComputeDigest(impl.EvidenceRootDigest, 7, "input-a")
	if err != nil {
		t.Fatalf("second ComputeDigest failed: %v", err)
	}
	if first != second {
		t.Fatalf("ComputeDigest is not deterministic: %q vs %q", first, second)
	}
	if len(first) != 64 {
		t.Fatalf("ComputeDigest = %q, want 64 hex characters", first)
	}
	other, err := c.ComputeDigest(impl.EvidenceRootDigest, 8, "input-a")
	if err != nil {
		t.Fatalf("frame variant ComputeDigest failed: %v", err)
	}
	if other == first {
		t.Fatalf("different frame produced the same chain digest")
	}
	if _, err := c.ComputeDigest("short", 1, "input-a"); !errors.Is(err, impl.ErrInvalidEvidence) {
		t.Fatalf("short prev digest error = %v, want ErrInvalidEvidence", err)
	}
}

func TestSealBlocksAppend(t *testing.T) {
	c := newChain()
	appendEvidence(t, c, 1, "input-a")
	state, err := c.Seal()
	if err != nil {
		t.Fatalf("Seal failed: %v", err)
	}
	if state != impl.ChainSealed {
		t.Fatalf("Seal() = %q, want sealed", state)
	}
	if got := c.State(); got != impl.ChainSealed {
		t.Fatalf("State() = %q, want sealed", got)
	}
	if _, err := c.AppendEvidence(2, "input-b"); !errors.Is(err, impl.ErrSealed) {
		t.Fatalf("append after seal error = %v, want ErrSealed", err)
	}
	if got := len(c.Entries()); got != 1 {
		t.Fatalf("entry count = %d, want 1 after rejected append", got)
	}
}

func TestSealTwiceRejected(t *testing.T) {
	c := newChain()
	appendEvidence(t, c, 1, "input-a")
	if _, err := c.Seal(); err != nil {
		t.Fatalf("first Seal failed: %v", err)
	}
	if _, err := c.Seal(); !errors.Is(err, impl.ErrSealed) {
		t.Fatalf("second Seal error = %v, want ErrSealed", err)
	}
}

func TestVerifyChainClean(t *testing.T) {
	c := newChain()
	for frame := uint64(1); frame <= 4; frame++ {
		appendEvidence(t, c, frame, fmt.Sprintf("input-%d", frame))
	}
	verification := c.VerifyChain()
	if !verification.OK || verification.BrokenIndex != 0 || verification.BrokenReason != "" {
		t.Fatalf("verification = %+v, want clean chain", verification)
	}
	if verification.Checked != 4 {
		t.Fatalf("Checked = %d, want 4", verification.Checked)
	}
	if len(verification.Gaps) != 0 {
		t.Fatalf("Gaps = %v, want none", verification.Gaps)
	}
}

func TestVerifyChainDetectsRelinkedTamper(t *testing.T) {
	c := newChain()
	for frame := uint64(1); frame <= 4; frame++ {
		appendEvidence(t, c, frame, fmt.Sprintf("input-%d", frame))
	}
	if _, err := c.Seal(); err != nil {
		t.Fatalf("Seal failed: %v", err)
	}
	snap := c.Snapshot()
	tampered := snap
	tampered.Entries = append([]impl.EvidenceEntry(nil), snap.Entries...)
	tampered.Entries[1].InputDigest = "tampered-input"
	rehashed, err := c.ComputeDigest(tampered.Entries[1].PrevDigest, tampered.Entries[1].Frame, "tampered-input")
	if err != nil {
		t.Fatalf("ComputeDigest for tampered entry failed: %v", err)
	}
	tampered.Entries[1].ChainDigest = rehashed

	restored := newChain()
	if err := restored.Restore(tampered); err != nil {
		t.Fatalf("Restore of tampered snapshot failed: %v", err)
	}
	verification := restored.VerifyChain()
	if verification.OK {
		t.Fatalf("verification = %+v, want a broken link", verification)
	}
	if verification.BrokenIndex != 3 {
		t.Fatalf("BrokenIndex = %d, want 3 (the entry binding the rewritten one)", verification.BrokenIndex)
	}
	if verification.BrokenReason != impl.ReasonPrevLinkMismatch {
		t.Fatalf("BrokenReason = %q, want %q", verification.BrokenReason, impl.ReasonPrevLinkMismatch)
	}
	if verification.Actual != snap.Entries[2].PrevDigest {
		t.Fatalf("Actual = %q, want the recorded predecessor %q", verification.Actual, snap.Entries[2].PrevDigest)
	}
	if verification.Expected == verification.Actual {
		t.Fatalf("Expected and Actual both %q, want the rewritten digest", verification.Expected)
	}
}

func TestVerifyChainDetectsContentTamper(t *testing.T) {
	c := newChain()
	for frame := uint64(1); frame <= 3; frame++ {
		appendEvidence(t, c, frame, fmt.Sprintf("input-%d", frame))
	}
	snap := c.Snapshot()
	tampered := snap
	tampered.Entries = append([]impl.EvidenceEntry(nil), snap.Entries...)
	tampered.Entries[1].InputDigest = "tampered-input"

	restored := newChain()
	if err := restored.Restore(tampered); err != nil {
		t.Fatalf("Restore of tampered snapshot failed: %v", err)
	}
	verification := restored.VerifyChain()
	if verification.OK {
		t.Fatalf("verification = %+v, want a broken digest", verification)
	}
	if verification.BrokenIndex != 2 {
		t.Fatalf("BrokenIndex = %d, want 2", verification.BrokenIndex)
	}
	if verification.BrokenReason != impl.ReasonChainDigestMismatch {
		t.Fatalf("BrokenReason = %q, want %q", verification.BrokenReason, impl.ReasonChainDigestMismatch)
	}
}

func TestAppealKeepsOriginalEntries(t *testing.T) {
	c := newChain()
	first := appendEvidence(t, c, 1, "input-a")
	second := appendEvidence(t, c, 2, "input-b")
	if _, err := c.Seal(); err != nil {
		t.Fatalf("Seal failed: %v", err)
	}
	appeal, err := c.Appeal(second.EntryID, "note-a")
	if err != nil {
		t.Fatalf("Appeal failed: %v", err)
	}
	if appeal.EntryID != second.EntryID || appeal.Branch != "appeal" || appeal.AppealID == "" {
		t.Fatalf("appeal record = %+v, want bound appeal branch", appeal)
	}
	if got := c.State(); got != impl.ChainAppealed {
		t.Fatalf("State() = %q, want appealed", got)
	}
	entries := c.Entries()
	if len(entries) != 2 {
		t.Fatalf("entry count = %d, want 2", len(entries))
	}
	if entries[0].ChainDigest != first.ChainDigest || entries[1].ChainDigest != second.ChainDigest {
		t.Fatalf("entries changed after appeal: %+v", entries)
	}
	appeals := c.Appeals()
	if len(appeals) != 1 || appeals[0].AppealID != appeal.AppealID {
		t.Fatalf("Appeals() = %+v, want the appended appeal", appeals)
	}
	if verification := c.VerifyChain(); !verification.OK {
		t.Fatalf("verification after appeal = %+v, want clean", verification)
	}
}

func TestAppealRequiresSealedChain(t *testing.T) {
	c := newChain()
	entry := appendEvidence(t, c, 1, "input-a")
	if _, err := c.Appeal(entry.EntryID, "note-a"); !errors.Is(err, impl.ErrNotSealed) {
		t.Fatalf("appeal before seal error = %v, want ErrNotSealed", err)
	}
	if _, err := c.Seal(); err != nil {
		t.Fatalf("Seal failed: %v", err)
	}
	if _, err := c.Appeal("ev-missing", "note-a"); !errors.Is(err, impl.ErrEntryNotFound) {
		t.Fatalf("appeal of unknown entry error = %v, want ErrEntryNotFound", err)
	}
	if _, err := c.Appeal(entry.EntryID, ""); !errors.Is(err, impl.ErrInvalidEvidence) {
		t.Fatalf("appeal with blank note error = %v, want ErrInvalidEvidence", err)
	}
}

func TestEntryLookupAndOrder(t *testing.T) {
	c := newChain()
	first := appendEvidence(t, c, 1, "input-a")
	second := appendEvidence(t, c, 3, "input-b")
	third := appendEvidence(t, c, 4, "input-c")
	entries := c.Entries()
	if len(entries) != 3 {
		t.Fatalf("Entries() length = %d, want 3", len(entries))
	}
	if entries[0].EntryID != first.EntryID || entries[1].EntryID != second.EntryID || entries[2].EntryID != third.EntryID {
		t.Fatalf("Entries() order = %v, want append order", []string{entries[0].EntryID, entries[1].EntryID, entries[2].EntryID})
	}
	got, ok := c.EntryOf(second.EntryID)
	if !ok {
		t.Fatalf("EntryOf(%q) missing", second.EntryID)
	}
	if got.Frame != 3 || got.ChainDigest != second.ChainDigest {
		t.Fatalf("EntryOf(second) = %+v, want frame 3 digest %q", got, second.ChainDigest)
	}
	if record, ok := c.EntryOf("ev-missing"); ok {
		t.Fatalf("EntryOf(ev-missing) = %+v, want absent", record)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	c := newChain()
	first := appendEvidence(t, c, 1, "input-a")
	appendEvidence(t, c, 2, "input-b")
	if _, err := c.Seal(); err != nil {
		t.Fatalf("Seal failed: %v", err)
	}
	if _, err := c.Appeal(first.EntryID, "note-a"); err != nil {
		t.Fatalf("Appeal failed: %v", err)
	}
	snap := c.Snapshot()
	restored := newChain()
	if err := restored.Restore(snap); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.State(); got != impl.ChainAppealed {
		t.Fatalf("restored State() = %q, want appealed", got)
	}
	if got := len(restored.Entries()); got != 2 {
		t.Fatalf("restored entries = %d, want 2", got)
	}
	if got := len(restored.Appeals()); got != 1 {
		t.Fatalf("restored appeals = %d, want 1", got)
	}
	if verification := restored.VerifyChain(); !verification.OK {
		t.Fatalf("restored verification = %+v, want clean", verification)
	}
	if _, err := restored.AppendEvidence(3, "input-c"); !errors.Is(err, impl.ErrSealed) {
		t.Fatalf("append after restored seal error = %v, want ErrSealed", err)
	}
}

func TestRestoreRejectsBadSnapshot(t *testing.T) {
	c := newChain()
	appendEvidence(t, c, 1, "input-a")
	snap := c.Snapshot()

	badFormat := snap
	badFormat.Format = "other-format"
	if err := c.Restore(badFormat); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("foreign format error = %v, want ErrBadSnapshot", err)
	}
	badState := snap
	badState.State = "bogus"
	if err := c.Restore(badState); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("unknown state error = %v, want ErrBadSnapshot", err)
	}
	badIndex := snap
	badIndex.NextIndex = 5
	if err := c.Restore(badIndex); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("inconsistent next index error = %v, want ErrBadSnapshot", err)
	}
	if got := len(c.Entries()); got != 1 {
		t.Fatalf("entry count after rejected restores = %d, want 1", got)
	}
	if got := c.State(); got != impl.ChainCollecting {
		t.Fatalf("State() after rejected restores = %q, want collecting", got)
	}
}

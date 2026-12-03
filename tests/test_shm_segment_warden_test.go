package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-sys-17"
)

func newWarden() *impl.ShmSegmentWarden {
	return impl.NewShmSegmentWarden(impl.SegmentConfig{
		MaxSegments:         6,
		MaxAttachPerSegment: 4,
		MaxNameLength:       16,
		MaxGeneration:       1000,
	})
}

func createSegment(t *testing.T, w *impl.ShmSegmentWarden, namespace, name string) impl.Segment {
	t.Helper()
	seg, err := w.Create(namespace, name, "owner-a", 0o600)
	if err != nil {
		t.Fatalf("Create(%q, %q) failed: %v", namespace, name, err)
	}
	return seg
}

func attachPeer(t *testing.T, w *impl.ShmSegmentWarden, namespace, name, peer string) impl.Attachment {
	t.Helper()
	att, err := w.Attach(namespace, name, peer)
	if err != nil {
		t.Fatalf("Attach(%q, %q, %q) failed: %v", namespace, name, peer, err)
	}
	return att
}

func detachAttachment(t *testing.T, w *impl.ShmSegmentWarden, attachmentID string) impl.Detachment {
	t.Helper()
	det, err := w.Detach(attachmentID)
	if err != nil {
		t.Fatalf("Detach(%q) failed: %v", attachmentID, err)
	}
	return det
}

func requireSegment(t *testing.T, w *impl.ShmSegmentWarden, namespace, name string) impl.Segment {
	t.Helper()
	seg, ok := w.SegmentOf(namespace, name)
	if !ok {
		t.Fatalf("SegmentOf(%q, %q) not found", namespace, name)
	}
	return seg
}

func TestCreateValidation(t *testing.T) {
	w := newWarden()
	if _, err := w.Create("  ", "seg", "owner-a", 0o600); !errors.Is(err, impl.ErrInvalidNamespace) {
		t.Fatalf("blank namespace error = %v, want ErrInvalidNamespace", err)
	}
	if _, err := w.Create("ns", "  ", "owner-a", 0o600); !errors.Is(err, impl.ErrInvalidName) {
		t.Fatalf("blank name error = %v, want ErrInvalidName", err)
	}
	if _, err := w.Create("ns", "seg", "  ", 0o600); !errors.Is(err, impl.ErrInvalidOwner) {
		t.Fatalf("blank owner error = %v, want ErrInvalidOwner", err)
	}
	if _, err := w.Create("ns", "abcdefghijklmnopq", "owner-a", 0o600); !errors.Is(err, impl.ErrNameTooLong) {
		t.Fatalf("long name error = %v, want ErrNameTooLong", err)
	}
	if _, err := w.Create("ns", "seg", "owner-a", 0o1000); !errors.Is(err, impl.ErrModeRange) {
		t.Fatalf("oversized mode error = %v, want ErrModeRange", err)
	}
	if _, err := w.Create("ns", "seg", "owner-a", -1); !errors.Is(err, impl.ErrModeRange) {
		t.Fatalf("negative mode error = %v, want ErrModeRange", err)
	}
	createSegment(t, w, "ns", "seg")
	if _, err := w.Create("ns", "seg", "owner-b", 0o600); !errors.Is(err, impl.ErrSegmentExists) {
		t.Fatalf("duplicate name error = %v, want ErrSegmentExists", err)
	}
	limited := impl.NewShmSegmentWarden(impl.SegmentConfig{
		MaxSegments: 1, MaxAttachPerSegment: 2, MaxNameLength: 16, MaxGeneration: 1000,
	})
	createSegment(t, limited, "ns", "one")
	if _, err := limited.Create("ns", "two", "owner-a", 0o600); !errors.Is(err, impl.ErrSegmentLimit) {
		t.Fatalf("segment over limit error = %v, want ErrSegmentLimit", err)
	}
}

func TestCreateGenerationOne(t *testing.T) {
	w := newWarden()
	seg := createSegment(t, w, "ns", "seg")
	if seg.Namespace != "ns" || seg.Name != "seg" || seg.Owner != "owner-a" || seg.Mode != 0o600 {
		t.Fatalf("created segment = %+v, want registered identity and mode", seg)
	}
	if seg.Generation != 1 || seg.State != impl.SegmentLive || seg.AttachCount != 0 {
		t.Fatalf("created segment = %+v, want generation 1 live with no attachments", seg)
	}
	if seg.ID == "" || seg.CreatedSeq == 0 {
		t.Fatalf("created segment = %+v, want identifier and creation sequence", seg)
	}
	if got, ok := w.GenerationOf("ns", "seg"); !ok || got != 1 {
		t.Fatalf("GenerationOf = %d, %v; want 1, true", got, ok)
	}
	if byID, ok := w.SegmentByID(seg.ID); !ok || byID.State != impl.SegmentLive {
		t.Fatalf("SegmentByID = %+v, %v; want live segment", byID, ok)
	}
	if _, ok := w.SegmentOf("ns", "missing"); ok {
		t.Fatalf("SegmentOf(unknown) reported found")
	}
}

func TestAttachAndCount(t *testing.T) {
	w := newWarden()
	seg := createSegment(t, w, "ns", "seg")
	first := attachPeer(t, w, "ns", "seg", "peer-a")
	second := attachPeer(t, w, "ns", "seg", "peer-b")
	if first.ID == second.ID || first.ID == "" {
		t.Fatalf("attachment ids = %q, %q; want distinct identifiers", first.ID, second.ID)
	}
	if first.SegmentID != seg.ID || second.SegmentID != seg.ID || first.Generation != 1 {
		t.Fatalf("attachments = %+v, %+v; want bound to segment generation 1", first, second)
	}
	if !first.Active || !second.Active {
		t.Fatalf("attachments = %+v, %+v; want active", first, second)
	}
	if got, ok := w.AttachCount(seg.ID); !ok || got != 2 {
		t.Fatalf("AttachCount = %d, %v; want 2, true", got, ok)
	}
	list := w.ListAttachments(seg.ID)
	if len(list) != 2 || list[0].Peer != "peer-a" || list[1].Peer != "peer-b" {
		t.Fatalf("ListAttachments = %+v, want two peers in order", list)
	}
}

func TestAttachValidation(t *testing.T) {
	w := newWarden()
	if _, err := w.Attach("ns", "missing", "peer-a"); !errors.Is(err, impl.ErrSegmentNotFound) {
		t.Fatalf("unknown name error = %v, want ErrSegmentNotFound", err)
	}
	createSegment(t, w, "ns", "seg")
	if _, err := w.Attach("ns", "seg", "  "); !errors.Is(err, impl.ErrInvalidPeer) {
		t.Fatalf("blank peer error = %v, want ErrInvalidPeer", err)
	}
	limited := impl.NewShmSegmentWarden(impl.SegmentConfig{
		MaxSegments: 4, MaxAttachPerSegment: 1, MaxNameLength: 16, MaxGeneration: 1000,
	})
	seg := createSegment(t, limited, "ns", "seg")
	attachPeer(t, limited, "ns", "seg", "peer-a")
	if _, err := limited.Attach("ns", "seg", "peer-b"); !errors.Is(err, impl.ErrAttachmentLimit) {
		t.Fatalf("attachment over limit error = %v, want ErrAttachmentLimit", err)
	}
	if got, _ := limited.AttachCount(seg.ID); got != 1 {
		t.Fatalf("attach count at limit = %d, want 1", got)
	}
	if _, err := limited.AttachGeneration("ns", "seg", 9, "peer-a"); !errors.Is(err, impl.ErrSegmentNotFound) {
		t.Fatalf("unknown generation error = %v, want ErrSegmentNotFound", err)
	}
}

func TestAttachRejectedAfterUnlink(t *testing.T) {
	w := newWarden()
	createSegment(t, w, "ns", "seg")
	attachPeer(t, w, "ns", "seg", "peer-a")
	seg, err := w.Unlink("ns", "seg")
	if err != nil {
		t.Fatalf("Unlink failed: %v", err)
	}
	if seg.State != impl.SegmentUnlinked || seg.UnlinkedSeq == 0 {
		t.Fatalf("unlinked segment = %+v, want tombstone", seg)
	}
	if _, err := w.Attach("ns", "seg", "peer-b"); !errors.Is(err, impl.ErrSegmentUnlinked) {
		t.Fatalf("attach after unlink error = %v, want ErrSegmentUnlinked", err)
	}
	if _, err := w.AttachGeneration("ns", "seg", 1, "peer-b"); !errors.Is(err, impl.ErrSegmentUnlinked) {
		t.Fatalf("generation attach after unlink error = %v, want ErrSegmentUnlinked", err)
	}
	if got, _ := w.AttachCount(seg.ID); got != 1 {
		t.Fatalf("attach count after rejected attach = %d, want 1", got)
	}
	if !w.ListAttachments(seg.ID)[0].Active {
		t.Fatalf("existing attachment lost after rejected attach")
	}
}

func TestDetachDecrements(t *testing.T) {
	w := newWarden()
	seg := createSegment(t, w, "ns", "seg")
	first := attachPeer(t, w, "ns", "seg", "peer-a")
	attachPeer(t, w, "ns", "seg", "peer-b")
	det := detachAttachment(t, w, first.ID)
	if det.Remaining != 1 || det.Destroyed {
		t.Fatalf("detachment = %+v, want one remaining and live body", det)
	}
	if got, _ := w.AttachCount(seg.ID); got != 1 {
		t.Fatalf("attach count after detach = %d, want 1", got)
	}
	if _, err := w.Detach(first.ID); !errors.Is(err, impl.ErrAttachmentReleased) {
		t.Fatalf("second detach error = %v, want ErrAttachmentReleased", err)
	}
	if _, err := w.Detach("att-missing"); !errors.Is(err, impl.ErrAttachmentNotFound) {
		t.Fatalf("unknown detach error = %v, want ErrAttachmentNotFound", err)
	}
}

func TestUnlinkKeepsBodyUntilLastDetach(t *testing.T) {
	w := newWarden()
	seg := createSegment(t, w, "ns", "seg")
	first := attachPeer(t, w, "ns", "seg", "peer-a")
	second := attachPeer(t, w, "ns", "seg", "peer-b")
	unlinked, err := w.Unlink("ns", "seg")
	if err != nil {
		t.Fatalf("Unlink failed: %v", err)
	}
	if unlinked.State != impl.SegmentUnlinked || unlinked.AttachCount != 2 {
		t.Fatalf("unlinked segment = %+v, want two attachments kept", unlinked)
	}
	if det := detachAttachment(t, w, first.ID); det.Destroyed {
		t.Fatalf("detachment before last peer destroyed the body")
	}
	if body, ok := w.SegmentByID(seg.ID); !ok || body.State != impl.SegmentUnlinked {
		t.Fatalf("segment body = %+v, %v; want still unlinked", body, ok)
	}
	det := detachAttachment(t, w, second.ID)
	if !det.Destroyed || det.Remaining != 0 {
		t.Fatalf("last detachment = %+v, want body destroyed", det)
	}
	body, ok := w.SegmentByID(seg.ID)
	if !ok || body.State != impl.SegmentDestroyed || body.DestroyedSeq == 0 {
		t.Fatalf("destroyed body = %+v, %v; want destroyed state", body, ok)
	}
	if got, _ := w.AttachCount(seg.ID); got != 0 {
		t.Fatalf("attach count after destroy = %d, want 0", got)
	}
}

func TestUnlinkIdempotent(t *testing.T) {
	w := newWarden()
	createSegment(t, w, "ns", "seg")
	attachPeer(t, w, "ns", "seg", "peer-a")
	first, err := w.Unlink("ns", "seg")
	if err != nil {
		t.Fatalf("first Unlink failed: %v", err)
	}
	second, err := w.Unlink("ns", "seg")
	if err != nil {
		t.Fatalf("second Unlink failed: %v", err)
	}
	if second.State != impl.SegmentUnlinked || second.UnlinkedSeq != first.UnlinkedSeq {
		t.Fatalf("second unlink = %+v, want same tombstone as %+v", second, first)
	}
	unlinkedEvents := 0
	for _, event := range w.AuditEvents() {
		if event.Kind == impl.AuditUnlinked {
			unlinkedEvents++
		}
	}
	if unlinkedEvents != 1 {
		t.Fatalf("unlink audit events = %d, want exactly 1", unlinkedEvents)
	}
}

func TestUnlinkWithoutAttachmentsDestroys(t *testing.T) {
	w := newWarden()
	seg := createSegment(t, w, "ns", "seg")
	unlinked, err := w.Unlink("ns", "seg")
	if err != nil {
		t.Fatalf("Unlink failed: %v", err)
	}
	if unlinked.State != impl.SegmentDestroyed || unlinked.DestroyedSeq == 0 {
		t.Fatalf("unlinked segment = %+v, want immediate destruction", unlinked)
	}
	kinds := make([]string, 0, len(w.AuditEvents()))
	for _, event := range w.AuditEvents() {
		kinds = append(kinds, event.Kind)
	}
	want := []string{impl.AuditCreated, impl.AuditUnlinked, impl.AuditDestroyed}
	if fmt.Sprint(kinds) != fmt.Sprint(want) {
		t.Fatalf("audit kinds = %v, want %v", kinds, want)
	}
	if body, ok := w.SegmentByID(seg.ID); !ok || body.State != impl.SegmentDestroyed {
		t.Fatalf("body = %+v, %v; want destroyed", body, ok)
	}
}

func TestCreateAfterUnlinkNewGeneration(t *testing.T) {
	w := newWarden()
	old := createSegment(t, w, "ns", "seg")
	attachPeer(t, w, "ns", "seg", "peer-a")
	if _, err := w.Unlink("ns", "seg"); err != nil {
		t.Fatalf("Unlink failed: %v", err)
	}
	fresh := createSegment(t, w, "ns", "seg")
	if fresh.Generation != 2 || fresh.State != impl.SegmentLive || fresh.ID == old.ID {
		t.Fatalf("recreated segment = %+v, want generation 2 live with new id", fresh)
	}
	if got, ok := w.GenerationOf("ns", "seg"); !ok || got != 2 {
		t.Fatalf("GenerationOf = %d, %v; want 2, true", got, ok)
	}
	attachPeer(t, w, "ns", "seg", "peer-b")
	if got, _ := w.AttachCount(fresh.ID); got != 1 {
		t.Fatalf("new generation attach count = %d, want 1", got)
	}
	if got, _ := w.AttachCount(old.ID); got != 1 {
		t.Fatalf("old generation attach count = %d, want 1", got)
	}
}

func TestAttachGenerationStaleRejected(t *testing.T) {
	w := newWarden()
	old := createSegment(t, w, "ns", "seg")
	attachPeer(t, w, "ns", "seg", "peer-a")
	if _, err := w.Unlink("ns", "seg"); err != nil {
		t.Fatalf("Unlink failed: %v", err)
	}
	createSegment(t, w, "ns", "seg")
	if _, err := w.AttachGeneration("ns", "seg", old.Generation, "peer-b"); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("stale generation attach error = %v, want ErrStaleGeneration", err)
	}
	att, err := w.AttachGeneration("ns", "seg", 2, "peer-b")
	if err != nil {
		t.Fatalf("current generation attach failed: %v", err)
	}
	if att.Generation != 2 {
		t.Fatalf("attachment generation = %d, want 2", att.Generation)
	}
	if _, err := w.Unlink("ns", "seg"); err != nil {
		t.Fatalf("second Unlink failed: %v", err)
	}
	if det := detachAttachment(t, w, att.ID); !det.Destroyed {
		t.Fatalf("detachment = %+v, want generation 2 destroyed", det)
	}
	if _, err := w.AttachGeneration("ns", "seg", 2, "peer-c"); !errors.Is(err, impl.ErrSegmentDestroyed) {
		t.Fatalf("destroyed generation attach error = %v, want ErrSegmentDestroyed", err)
	}
}

func TestOldGenerationDestroyedIndependent(t *testing.T) {
	w := newWarden()
	old := createSegment(t, w, "ns", "seg")
	oldAtt := attachPeer(t, w, "ns", "seg", "peer-a")
	if _, err := w.Unlink("ns", "seg"); err != nil {
		t.Fatalf("Unlink failed: %v", err)
	}
	fresh := createSegment(t, w, "ns", "seg")
	attachPeer(t, w, "ns", "seg", "peer-b")
	det := detachAttachment(t, w, oldAtt.ID)
	if !det.Destroyed {
		t.Fatalf("detachment = %+v, want old generation destroyed", det)
	}
	if body, ok := w.SegmentByID(old.ID); !ok || body.State != impl.SegmentDestroyed {
		t.Fatalf("old body = %+v, %v; want destroyed", body, ok)
	}
	current := requireSegment(t, w, "ns", "seg")
	if current.ID != fresh.ID || current.State != impl.SegmentLive {
		t.Fatalf("current segment = %+v, want live generation 2", current)
	}
	if got, _ := w.AttachCount(fresh.ID); got != 1 {
		t.Fatalf("current attach count = %d, want 1", got)
	}
}

func TestConcurrentDetachSingleWinner(t *testing.T) {
	w := newWarden()
	createSegment(t, w, "ns", "seg")
	att := attachPeer(t, w, "ns", "seg", "peer-a")
	const workers = 12
	var wg sync.WaitGroup
	var mu sync.Mutex
	success := 0
	released := 0
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := w.Detach(att.ID)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				success++
			case errors.Is(err, impl.ErrAttachmentReleased):
				released++
			}
		}()
	}
	wg.Wait()
	if success != 1 || released != workers-1 {
		t.Fatalf("detach results = %d success, %d released; want 1 and %d", success, released, workers-1)
	}
	seg := requireSegment(t, w, "ns", "seg")
	if seg.AttachCount != 0 || seg.State != impl.SegmentLive {
		t.Fatalf("segment after concurrent detach = %+v, want live with no attachments", seg)
	}
}

func TestSnapshotRestoreSegments(t *testing.T) {
	w := newWarden()
	old := createSegment(t, w, "ns", "seg")
	attachPeer(t, w, "ns", "seg", "peer-a")
	if _, err := w.Unlink("ns", "seg"); err != nil {
		t.Fatalf("Unlink failed: %v", err)
	}
	fresh := createSegment(t, w, "ns", "seg")
	attachPeer(t, w, "ns", "seg", "peer-b")
	eventsBefore := len(w.AuditEvents())
	data, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newWarden()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got, ok := restored.GenerationOf("ns", "seg"); !ok || got != 2 {
		t.Fatalf("restored generation = %d, %v; want 2, true", got, ok)
	}
	if body, ok := restored.SegmentByID(old.ID); !ok || body.State != impl.SegmentUnlinked || body.AttachCount != 1 {
		t.Fatalf("restored old body = %+v, %v; want unlinked with one attachment", body, ok)
	}
	if got, _ := restored.AttachCount(fresh.ID); got != 1 {
		t.Fatalf("restored current attach count = %d, want 1", got)
	}
	if len(restored.AuditEvents()) != eventsBefore {
		t.Fatalf("restored audit events = %d, want %d", len(restored.AuditEvents()), eventsBefore)
	}
	att := attachPeer(t, restored, "ns", "seg", "peer-c")
	if att.Generation != 2 {
		t.Fatalf("restored attach generation = %d, want 2", att.Generation)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot error = %v, want ErrBadSnapshot", err)
	}
	if got, _ := restored.AttachCount(fresh.ID); got != 2 {
		t.Fatalf("attach count after bad restore = %d, want 2", got)
	}
}

func TestAuditSequence(t *testing.T) {
	w := newWarden()
	seg := createSegment(t, w, "ns", "seg")
	att := attachPeer(t, w, "ns", "seg", "peer-a")
	if _, err := w.Unlink("ns", "seg"); err != nil {
		t.Fatalf("Unlink failed: %v", err)
	}
	detachAttachment(t, w, att.ID)
	events := w.AuditEvents()
	kinds := make([]string, 0, len(events))
	for i, event := range events {
		if i > 0 && event.Seq <= events[i-1].Seq {
			t.Fatalf("audit sequence not increasing at %d: %+v", i, event)
		}
		if event.SegmentID != seg.ID {
			t.Fatalf("audit event segment = %q, want %q", event.SegmentID, seg.ID)
		}
		kinds = append(kinds, event.Kind)
	}
	want := []string{impl.AuditCreated, impl.AuditAttached, impl.AuditUnlinked, impl.AuditDetached, impl.AuditDestroyed}
	if fmt.Sprint(kinds) != fmt.Sprint(want) {
		t.Fatalf("audit kinds = %v, want %v", kinds, want)
	}
}

package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-sys-11"
)

func newGate() *impl.SocketPeerCredentialGate {
	return impl.NewSocketPeerCredentialGate(impl.GateConfig{MaxPaths: 4, MaxPeers: 8})
}

func reservePath(t *testing.T, g *impl.SocketPeerCredentialGate, path, ownerUID, token string) impl.PathBinding {
	t.Helper()
	binding, err := g.ReservePath(path, ownerUID, token, 0o600)
	if err != nil {
		t.Fatalf("ReservePath(%q, %q, %q) failed: %v", path, ownerUID, token, err)
	}
	return binding
}

func reserveReady(t *testing.T, g *impl.SocketPeerCredentialGate, path, ownerUID, token string) impl.PathBinding {
	t.Helper()
	reservePath(t, g, path, ownerUID, token)
	binding, err := g.MarkReady(path, 1)
	if err != nil {
		t.Fatalf("MarkReady(%q, 1) failed: %v", path, err)
	}
	return binding
}

func addPeer(t *testing.T, g *impl.SocketPeerCredentialGate, peerID, uid string, startGeneration uint64) impl.Peer {
	t.Helper()
	peer, err := g.RegisterPeer(peerID, uid, startGeneration)
	if err != nil {
		t.Fatalf("RegisterPeer(%q, %q, %d) failed: %v", peerID, uid, startGeneration, err)
	}
	return peer
}

func admit(t *testing.T, g *impl.SocketPeerCredentialGate, requestID, path string, generation uint64, cred impl.PeerCredential) impl.Admission {
	t.Helper()
	admission, err := g.Admit(requestID, path, generation, cred)
	if err != nil {
		t.Fatalf("Admit(%q, %q, %d, %+v) failed: %v", requestID, path, generation, cred, err)
	}
	return admission
}

func requirePath(t *testing.T, g *impl.SocketPeerCredentialGate, path string) impl.PathBinding {
	t.Helper()
	binding, ok := g.PathStateOf(path)
	if !ok {
		t.Fatalf("PathStateOf(%q) not found", path)
	}
	return binding
}

func TestReservePathValidation(t *testing.T) {
	g := newGate()
	if _, err := g.ReservePath("  ", "uid-1", "inode-1", 0o600); !errors.Is(err, impl.ErrInvalidPath) {
		t.Fatalf("blank path error = %v, want ErrInvalidPath", err)
	}
	if _, err := g.ReservePath("/run/app.sock", "  ", "inode-1", 0o600); !errors.Is(err, impl.ErrInvalidOwner) {
		t.Fatalf("blank owner error = %v, want ErrInvalidOwner", err)
	}
	if _, err := g.ReservePath("/run/app.sock", "uid-1", "  ", 0o600); !errors.Is(err, impl.ErrInvalidToken) {
		t.Fatalf("blank token error = %v, want ErrInvalidToken", err)
	}
	if _, err := g.ReservePath("/run/app.sock", "uid-1", "inode-1", 0o666); !errors.Is(err, impl.ErrInvalidMode) {
		t.Fatalf("broad mode error = %v, want ErrInvalidMode", err)
	}
	if _, err := g.ReservePath("/run/app.sock", "uid-1", "inode-1", 0o640); !errors.Is(err, impl.ErrInvalidMode) {
		t.Fatalf("group read mode error = %v, want ErrInvalidMode", err)
	}
	binding := reservePath(t, g, "/run/app.sock", "uid-1", "inode-1")
	if binding.State != impl.PathReserved || binding.Mode != 0o600 || binding.Generation != 0 {
		t.Fatalf("reserved binding = %+v, want reserved 0600 generation 0", binding)
	}
	if _, err := g.ReservePath("/run/app.sock", "uid-1", "inode-1", 0o600); !errors.Is(err, impl.ErrPathExists) {
		t.Fatalf("duplicate path error = %v, want ErrPathExists", err)
	}
	limited := impl.NewSocketPeerCredentialGate(impl.GateConfig{MaxPaths: 1, MaxPeers: 2})
	reservePath(t, limited, "/run/one.sock", "uid-1", "inode-1")
	if _, err := limited.ReservePath("/run/two.sock", "uid-1", "inode-2", 0o600); !errors.Is(err, impl.ErrPathLimit) {
		t.Fatalf("path over limit error = %v, want ErrPathLimit", err)
	}
}

func TestConcurrentReservePathSingleWinner(t *testing.T) {
	g := newGate()
	const workers = 16
	var wg sync.WaitGroup
	successes := make(chan impl.PathBinding, workers)
	conflicts := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			binding, err := g.ReservePath("/run/app.sock", "uid-1", "inode-1", 0o600)
			if err != nil {
				conflicts <- err
				return
			}
			successes <- binding
		}()
	}
	wg.Wait()
	close(successes)
	close(conflicts)
	got := 0
	for binding := range successes {
		got++
		if binding.State != impl.PathReserved {
			t.Fatalf("successful reservation = %+v, want reserved", binding)
		}
	}
	if got != 1 {
		t.Fatalf("successful reservations = %d, want 1", got)
	}
	for err := range conflicts {
		if !errors.Is(err, impl.ErrPathExists) {
			t.Fatalf("concurrent conflict error = %v, want ErrPathExists", err)
		}
	}
	if binding := requirePath(t, g, "/run/app.sock"); binding.State != impl.PathReserved {
		t.Fatalf("stored path = %+v, want reserved", binding)
	}
}

func TestMarkReadyRequiresReservation(t *testing.T) {
	g := newGate()
	if _, err := g.MarkReady("/run/missing.sock", 1); !errors.Is(err, impl.ErrPathNotFound) {
		t.Fatalf("unknown path error = %v, want ErrPathNotFound", err)
	}
	reservePath(t, g, "/run/app.sock", "uid-1", "inode-1")
	if _, err := g.MarkReady("/run/app.sock", 0); !errors.Is(err, impl.ErrGeneration) {
		t.Fatalf("zero generation error = %v, want ErrGeneration", err)
	}
	ready, err := g.MarkReady("/run/app.sock", 1)
	if err != nil {
		t.Fatalf("MarkReady failed: %v", err)
	}
	if ready.State != impl.PathReady || ready.Generation != 1 {
		t.Fatalf("ready binding = %+v, want ready generation 1", ready)
	}
	if _, err := g.MarkReady("/run/app.sock", 2); !errors.Is(err, impl.ErrPathState) {
		t.Fatalf("second MarkReady error = %v, want ErrPathState", err)
	}
}

func TestRotateGenerationMonotonic(t *testing.T) {
	g := newGate()
	reservePath(t, g, "/run/app.sock", "uid-1", "inode-1")
	if _, err := g.RotateGeneration("/run/app.sock", 1); !errors.Is(err, impl.ErrPathState) {
		t.Fatalf("rotate reserved error = %v, want ErrPathState", err)
	}
	if _, err := g.MarkReady("/run/app.sock", 1); err != nil {
		t.Fatalf("MarkReady failed: %v", err)
	}
	if _, err := g.RotateGeneration("/run/app.sock", 1); !errors.Is(err, impl.ErrGeneration) {
		t.Fatalf("equal generation error = %v, want ErrGeneration", err)
	}
	if _, err := g.RotateGeneration("/run/app.sock", 0); !errors.Is(err, impl.ErrGeneration) {
		t.Fatalf("zero generation error = %v, want ErrGeneration", err)
	}
	rotated, err := g.RotateGeneration("/run/app.sock", 2)
	if err != nil {
		t.Fatalf("RotateGeneration failed: %v", err)
	}
	if rotated.Generation != 2 || rotated.State != impl.PathReady {
		t.Fatalf("rotated binding = %+v, want ready generation 2", rotated)
	}
	if _, err := g.RotateGeneration("/run/missing.sock", 3); !errors.Is(err, impl.ErrPathNotFound) {
		t.Fatalf("rotate unknown error = %v, want ErrPathNotFound", err)
	}
}

func TestRegisterPeerValidation(t *testing.T) {
	g := newGate()
	if _, err := g.RegisterPeer("  ", "uid-1", 7); !errors.Is(err, impl.ErrInvalidPeer) {
		t.Fatalf("blank peer error = %v, want ErrInvalidPeer", err)
	}
	if _, err := g.RegisterPeer("peer-1", "  ", 7); !errors.Is(err, impl.ErrInvalidPeer) {
		t.Fatalf("blank uid error = %v, want ErrInvalidPeer", err)
	}
	if _, err := g.RegisterPeer("peer-1", "uid-1", 0); !errors.Is(err, impl.ErrInvalidPeer) {
		t.Fatalf("zero start generation error = %v, want ErrInvalidPeer", err)
	}
	peer := addPeer(t, g, "peer-1", "uid-1", 7)
	if peer.UID != "uid-1" || peer.StartGeneration != 7 {
		t.Fatalf("registered peer = %+v, want uid-1 generation 7", peer)
	}
	if _, err := g.RegisterPeer("peer-1", "uid-1", 7); !errors.Is(err, impl.ErrPeerExists) {
		t.Fatalf("duplicate peer error = %v, want ErrPeerExists", err)
	}
	limited := impl.NewSocketPeerCredentialGate(impl.GateConfig{MaxPaths: 2, MaxPeers: 1})
	addPeer(t, limited, "peer-1", "uid-1", 7)
	if _, err := limited.RegisterPeer("peer-2", "uid-2", 7); !errors.Is(err, impl.ErrPeerLimit) {
		t.Fatalf("peer over limit error = %v, want ErrPeerLimit", err)
	}
}

func TestAdmitSuccess(t *testing.T) {
	g := newGate()
	reserveReady(t, g, "/run/app.sock", "uid-1", "inode-1")
	addPeer(t, g, "peer-1", "uid-1", 7)
	cred := impl.PeerCredential{PeerID: "peer-1", UID: "uid-1", StartGeneration: 7}
	admission := admit(t, g, "req-1", "/run/app.sock", 1, cred)
	if admission.State != impl.AdmissionAdmitted || admission.Generation != 1 || admission.Path != "/run/app.sock" {
		t.Fatalf("admission = %+v, want admitted generation 1", admission)
	}
	stored, ok := g.AdmissionOf("req-1")
	if !ok || stored.State != impl.AdmissionAdmitted || stored.PeerID != "peer-1" {
		t.Fatalf("AdmissionOf(req-1) = %+v, %v", stored, ok)
	}
	if admissions := g.Admissions(); len(admissions) != 1 {
		t.Fatalf("admissions = %+v, want one", admissions)
	}
	if events := g.AuditEvents(); len(events) != 0 {
		t.Fatalf("audit events = %+v, want none", events)
	}
}

func TestAdmitUnknownPeerRejected(t *testing.T) {
	g := newGate()
	reserveReady(t, g, "/run/app.sock", "uid-1", "inode-1")
	cred := impl.PeerCredential{PeerID: "peer-ghost", UID: "uid-1", StartGeneration: 7}
	if _, err := g.Admit("req-1", "/run/app.sock", 1, cred); !errors.Is(err, impl.ErrPeerUnknown) {
		t.Fatalf("unknown peer error = %v, want ErrPeerUnknown", err)
	}
	events := g.AuditEvents()
	if len(events) != 1 || events[0].Code != impl.AuditPeerUnknown || events[0].RequestID != "req-1" {
		t.Fatalf("audit events = %+v, want one peer_unknown", events)
	}
	if admissions := g.Admissions(); len(admissions) != 0 {
		t.Fatalf("admissions = %+v, want none", admissions)
	}
}

func TestAdmitUidMismatchRejected(t *testing.T) {
	g := newGate()
	reserveReady(t, g, "/run/app.sock", "uid-1", "inode-1")
	addPeer(t, g, "peer-1", "uid-1", 7)
	cred := impl.PeerCredential{PeerID: "peer-1", UID: "uid-2", StartGeneration: 7}
	if _, err := g.Admit("req-1", "/run/app.sock", 1, cred); !errors.Is(err, impl.ErrPeerMismatch) {
		t.Fatalf("uid mismatch error = %v, want ErrPeerMismatch", err)
	}
	events := g.AuditEvents()
	if len(events) != 1 || events[0].Code != impl.AuditPeerMismatch {
		t.Fatalf("audit events = %+v, want one peer_mismatch", events)
	}
}

func TestAdmitGenerationRules(t *testing.T) {
	g := newGate()
	reserveReady(t, g, "/run/app.sock", "uid-1", "inode-1")
	addPeer(t, g, "peer-1", "uid-1", 7)
	cred := impl.PeerCredential{PeerID: "peer-1", UID: "uid-1", StartGeneration: 7}
	admit(t, g, "req-old", "/run/app.sock", 1, cred)
	if _, err := g.RotateGeneration("/run/app.sock", 2); err != nil {
		t.Fatalf("RotateGeneration failed: %v", err)
	}
	completed, err := g.CompleteAdmission("req-old")
	if err != nil {
		t.Fatalf("CompleteAdmission after rotate failed: %v", err)
	}
	if completed.State != impl.AdmissionCompleted {
		t.Fatalf("old admission = %+v, want completed", completed)
	}
	if _, err := g.Admit("req-old-gen", "/run/app.sock", 1, cred); !errors.Is(err, impl.ErrGenerationClosed) {
		t.Fatalf("old generation error = %v, want ErrGenerationClosed", err)
	}
	if _, err := g.Admit("req-future", "/run/app.sock", 3, cred); !errors.Is(err, impl.ErrGeneration) {
		t.Fatalf("future generation error = %v, want ErrGeneration", err)
	}
	admission := admit(t, g, "req-new", "/run/app.sock", 2, cred)
	if admission.Generation != 2 || admission.State != impl.AdmissionAdmitted {
		t.Fatalf("new generation admission = %+v, want admitted generation 2", admission)
	}
	events := g.AuditEvents()
	if len(events) != 2 || events[0].Code != impl.AuditGenerationClosed || events[1].Code != impl.AuditGenerationUnknown {
		t.Fatalf("audit events = %+v, want closed then unknown", events)
	}
}

func TestAdmitRequiresReadyPath(t *testing.T) {
	g := newGate()
	reservePath(t, g, "/run/app.sock", "uid-1", "inode-1")
	addPeer(t, g, "peer-1", "uid-1", 7)
	cred := impl.PeerCredential{PeerID: "peer-1", UID: "uid-1", StartGeneration: 7}
	if _, err := g.Admit("req-1", "/run/app.sock", 1, cred); !errors.Is(err, impl.ErrPathNotReady) {
		t.Fatalf("reserved path error = %v, want ErrPathNotReady", err)
	}
	if _, err := g.MarkReady("/run/app.sock", 1); err != nil {
		t.Fatalf("MarkReady failed: %v", err)
	}
	if _, err := g.ObservePath("/run/app.sock", "uid-2", "inode-1", 0o600); err != nil {
		t.Fatalf("ObservePath failed: %v", err)
	}
	if _, err := g.Admit("req-2", "/run/app.sock", 1, cred); !errors.Is(err, impl.ErrPathReplaced) {
		t.Fatalf("replaced path error = %v, want ErrPathReplaced", err)
	}
	events := g.AuditEvents()
	if len(events) != 2 || events[0].Code != impl.AuditPathNotReady || events[1].Code != impl.AuditPathReplaced {
		t.Fatalf("audit events = %+v, want not_ready then replaced", events)
	}
}

func TestObserveOwnerChangeRejectsAdmission(t *testing.T) {
	g := newGate()
	reserveReady(t, g, "/run/app.sock", "uid-1", "inode-1")
	addPeer(t, g, "peer-1", "uid-1", 7)
	observed, err := g.ObservePath("/run/app.sock", "uid-2", "inode-1", 0o600)
	if err != nil {
		t.Fatalf("ObservePath failed: %v", err)
	}
	if observed.State != impl.PathReplaced || observed.Reason != "owner_changed" {
		t.Fatalf("observed path = %+v, want replaced owner_changed", observed)
	}
	if binding := requirePath(t, g, "/run/app.sock"); binding.State != impl.PathReplaced {
		t.Fatalf("stored path = %+v, want replaced", binding)
	}
	cred := impl.PeerCredential{PeerID: "peer-1", UID: "uid-1", StartGeneration: 7}
	if _, err := g.Admit("req-1", "/run/app.sock", 1, cred); !errors.Is(err, impl.ErrPathReplaced) {
		t.Fatalf("admission after owner change error = %v, want ErrPathReplaced", err)
	}
	again, err := g.ObservePath("/run/app.sock", "uid-2", "inode-1", 0o600)
	if err != nil || again.State != impl.PathReplaced {
		t.Fatalf("second observation = %+v, %v; want replaced", again, err)
	}
}

func TestObserveModeChangeRejectsAdmission(t *testing.T) {
	g := newGate()
	reserveReady(t, g, "/run/app.sock", "uid-1", "inode-1")
	addPeer(t, g, "peer-1", "uid-1", 7)
	observed, err := g.ObservePath("/run/app.sock", "uid-1", "inode-1", 0o666)
	if err != nil {
		t.Fatalf("ObservePath failed: %v", err)
	}
	if observed.State != impl.PathReplaced || observed.Reason != "mode_changed" {
		t.Fatalf("observed path = %+v, want replaced mode_changed", observed)
	}
	cred := impl.PeerCredential{PeerID: "peer-1", UID: "uid-1", StartGeneration: 7}
	if _, err := g.Admit("req-1", "/run/app.sock", 1, cred); !errors.Is(err, impl.ErrPathReplaced) {
		t.Fatalf("admission after mode change error = %v, want ErrPathReplaced", err)
	}
}

func TestAdmitIdempotentByRequestID(t *testing.T) {
	g := newGate()
	reserveReady(t, g, "/run/app.sock", "uid-1", "inode-1")
	addPeer(t, g, "peer-1", "uid-1", 7)
	cred := impl.PeerCredential{PeerID: "peer-1", UID: "uid-1", StartGeneration: 7}
	const workers = 12
	var wg sync.WaitGroup
	results := make(chan impl.Admission, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			admission, err := g.Admit("req-1", "/run/app.sock", 1, cred)
			results <- admission
			errs <- err
		}()
	}
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent admit failed: %v", err)
		}
	}
	for admission := range results {
		if admission.ID != "req-1" || admission.State != impl.AdmissionAdmitted || admission.Generation != 1 {
			t.Fatalf("admission result = %+v, want admitted req-1", admission)
		}
	}
	if admissions := g.Admissions(); len(admissions) != 1 {
		t.Fatalf("admissions = %+v, want one", admissions)
	}
}

func TestCompleteAdmissionIdempotent(t *testing.T) {
	g := newGate()
	if _, err := g.CompleteAdmission("req-missing"); !errors.Is(err, impl.ErrAdmissionNotFound) {
		t.Fatalf("unknown completion error = %v, want ErrAdmissionNotFound", err)
	}
	reserveReady(t, g, "/run/app.sock", "uid-1", "inode-1")
	addPeer(t, g, "peer-1", "uid-1", 7)
	cred := impl.PeerCredential{PeerID: "peer-1", UID: "uid-1", StartGeneration: 7}
	admit(t, g, "req-1", "/run/app.sock", 1, cred)
	first, err := g.CompleteAdmission("req-1")
	if err != nil {
		t.Fatalf("CompleteAdmission failed: %v", err)
	}
	if first.State != impl.AdmissionCompleted {
		t.Fatalf("completed admission = %+v, want completed", first)
	}
	second, err := g.CompleteAdmission("req-1")
	if err != nil || second.State != impl.AdmissionCompleted {
		t.Fatalf("second completion = %+v, %v; want completed", second, err)
	}
	stored, ok := g.AdmissionOf("req-1")
	if !ok || stored.State != impl.AdmissionCompleted {
		t.Fatalf("AdmissionOf(req-1) = %+v, %v; want completed", stored, ok)
	}
}

func TestSnapshotRestoreAndBadPayload(t *testing.T) {
	g := newGate()
	reserveReady(t, g, "/run/app.sock", "uid-1", "inode-1")
	addPeer(t, g, "peer-1", "uid-1", 7)
	cred := impl.PeerCredential{PeerID: "peer-1", UID: "uid-1", StartGeneration: 7}
	admit(t, g, "req-1", "/run/app.sock", 1, cred)
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newGate()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if binding := requirePath(t, restored, "/run/app.sock"); binding.State != impl.PathReady || binding.Generation != 1 {
		t.Fatalf("restored path = %+v, want ready generation 1", binding)
	}
	if admission, ok := restored.AdmissionOf("req-1"); !ok || admission.State != impl.AdmissionAdmitted {
		t.Fatalf("restored admission = %+v, %v; want admitted", admission, ok)
	}
	if _, err := restored.RotateGeneration("/run/app.sock", 2); err != nil {
		t.Fatalf("rotate after restore failed: %v", err)
	}
	next := admit(t, restored, "req-2", "/run/app.sock", 2, cred)
	if next.Generation != 2 || next.State != impl.AdmissionAdmitted {
		t.Fatalf("admission after restore = %+v, want admitted generation 2", next)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad restore error = %v, want ErrBadSnapshot", err)
	}
	if binding := requirePath(t, restored, "/run/app.sock"); binding.Generation != 2 {
		t.Fatalf("path after bad restore = %+v, want generation 2", binding)
	}
	if _, ok := restored.AdmissionOf("req-2"); !ok {
		t.Fatalf("admission lost after bad restore")
	}
}

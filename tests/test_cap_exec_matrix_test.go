package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-sys-03"
)

func capDeclaration() impl.CapDeclaration {
	return impl.CapDeclaration{
		Inheritable: []string{"cap_net_raw", "cap_net_bind_service", "cap_chown"},
		Permitted:   []string{"cap_net_raw", "cap_net_bind_service", "cap_chown", "cap_dac_read_search"},
		Effective:   []string{"cap_net_raw", "cap_net_bind_service", "cap_chown", "cap_dac_read_search"},
		Ambient:     []string{"cap_net_raw", "cap_net_bind_service"},
	}
}

func capInitial() impl.CapSnapshot {
	return impl.CapSnapshot{
		Inheritable: []string{"cap_net_raw", "cap_net_bind_service"},
		Permitted:   []string{"cap_net_raw", "cap_net_bind_service", "cap_chown"},
		Effective:   []string{"cap_net_raw"},
		Ambient:     []string{"cap_net_bind_service"},
	}
}

func newCapMatrix(t *testing.T) *impl.CapExecMatrix {
	t.Helper()
	m, err := impl.NewCapExecMatrix(capDeclaration(), capInitial())
	if err != nil {
		t.Fatalf("NewCapExecMatrix failed: %v", err)
	}
	return m
}

func capItems(items []string) map[string]bool {
	set := make(map[string]bool, len(items))
	for _, item := range items {
		set[item] = true
	}
	return set
}

func requireCapSets(t *testing.T, got, want impl.CapSnapshot) {
	t.Helper()
	pairs := []struct {
		name string
		got  []string
		want []string
	}{
		{impl.SetInheritable, got.Inheritable, want.Inheritable},
		{impl.SetPermitted, got.Permitted, want.Permitted},
		{impl.SetEffective, got.Effective, want.Effective},
		{impl.SetAmbient, got.Ambient, want.Ambient},
	}
	for _, pair := range pairs {
		gotSet := capItems(pair.got)
		wantSet := capItems(pair.want)
		if len(gotSet) != len(wantSet) {
			t.Fatalf("%s set = %v, want %v", pair.name, pair.got, pair.want)
		}
		for name := range wantSet {
			if !gotSet[name] {
				t.Fatalf("%s set = %v, missing %q", pair.name, pair.got, name)
			}
		}
	}
}

func TestNewValidatesDeclarationAndInitialState(t *testing.T) {
	badInitial := capInitial()
	badInitial.Ambient = []string{"cap_net_admin"}
	if _, err := impl.NewCapExecMatrix(capDeclaration(), badInitial); !errors.Is(err, impl.ErrInvalidState) {
		t.Fatalf("ambient not permitted error = %v, want ErrInvalidState", err)
	}
	badDecl := capDeclaration()
	badDecl.Ambient = []string{"cap_net_admin"}
	if _, err := impl.NewCapExecMatrix(badDecl, capInitial()); !errors.Is(err, impl.ErrInvalidState) {
		t.Fatalf("ambient ceiling error = %v, want ErrInvalidState", err)
	}
	m := newCapMatrix(t)
	if got := m.Declaration(); len(got.Permitted) != 4 {
		t.Fatalf("declaration permitted = %v, want four entries", got.Permitted)
	}
	requireCapSets(t, m.Current(), capInitial())
}

func TestRegisterFileAndReadCaps(t *testing.T) {
	m := newCapMatrix(t)
	if err := m.RegisterFile(" ", nil); !errors.Is(err, impl.ErrInvalidFile) {
		t.Fatalf("blank file id error = %v, want ErrInvalidFile", err)
	}
	if err := m.RegisterFile("app", []impl.FileCap{{Name: " "}}); !errors.Is(err, impl.ErrInvalidFile) {
		t.Fatalf("blank capability name error = %v, want ErrInvalidFile", err)
	}
	if err := m.RegisterFile("app", []impl.FileCap{{Name: "cap_net_raw", Permitted: true}}); err != nil {
		t.Fatalf("RegisterFile failed: %v", err)
	}
	caps, ok := m.FileCaps("app")
	if !ok || len(caps) != 1 || caps[0].Name != "cap_net_raw" || !caps[0].Permitted {
		t.Fatalf("FileCaps(app) = %+v, %v; want one permitted cap_net_raw", caps, ok)
	}
	if err := m.RegisterFile("app", nil); !errors.Is(err, impl.ErrFileExists) {
		t.Fatalf("duplicate file error = %v, want ErrFileExists", err)
	}
	if _, ok := m.FileCaps("missing"); ok {
		t.Fatalf("FileCaps(missing) ok = true, want false")
	}
}

func TestExecuteDropOnlyCommit(t *testing.T) {
	m := newCapMatrix(t)
	out, err := m.Execute(impl.ExecRequest{
		ID:              "r1",
		DropInheritable: []string{"cap_net_raw"},
		DropAmbient:     []string{"cap_net_bind_service"},
	})
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}
	if !out.Accepted || out.RequestID != "r1" {
		t.Fatalf("outcome = %+v, want accepted r1", out)
	}
	want := capInitial()
	want.Inheritable = []string{"cap_net_bind_service"}
	want.Effective = nil
	want.Ambient = nil
	requireCapSets(t, m.Current(), want)
	requireCapSets(t, out.Before, capInitial())
	requireCapSets(t, out.After, want)
	if len(out.Deltas) != 4 {
		t.Fatalf("deltas = %d, want one per set", len(out.Deltas))
	}
	bySet := make(map[string]impl.CapDelta, len(out.Deltas))
	for _, delta := range out.Deltas {
		bySet[delta.Set] = delta
	}
	removed := capItems(bySet[impl.SetInheritable].Removed)
	if !removed["cap_net_raw"] {
		t.Fatalf("inheritable delta = %+v, want cap_net_raw removed", bySet[impl.SetInheritable])
	}
	if m.Stats().Accepted != 1 {
		t.Fatalf("accepted = %d, want 1", m.Stats().Accepted)
	}
}

func TestAmbientRaiseRequiresPermittedAndInheritable(t *testing.T) {
	m := newCapMatrix(t)
	if _, err := m.Execute(impl.ExecRequest{ID: "r2", RaiseAmbient: []string{"cap_chown"}}); !errors.Is(err, impl.ErrAmbientNotEligible) {
		t.Fatalf("ineligible ambient error = %v, want ErrAmbientNotEligible", err)
	}
	requireCapSets(t, m.Current(), capInitial())
	if m.Stats().Rejected != 1 || m.Stats().Rollbacks != 1 {
		t.Fatalf("stats = %+v, want one rejected and rolled back", m.Stats())
	}
}

func TestAmbientRaiseAccepted(t *testing.T) {
	m := newCapMatrix(t)
	out, err := m.Execute(impl.ExecRequest{ID: "r3", RaiseAmbient: []string{"cap_net_raw"}})
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}
	if !out.Accepted {
		t.Fatalf("outcome = %+v, want accepted", out)
	}
	want := capInitial()
	want.Effective = nil
	want.Ambient = []string{"cap_net_bind_service", "cap_net_raw"}
	requireCapSets(t, m.Current(), want)
}

func TestFileCapOverrunRejected(t *testing.T) {
	m := newCapMatrix(t)
	if err := m.RegisterFile("risky", []impl.FileCap{{Name: "cap_sys_admin", Permitted: true}}); err != nil {
		t.Fatalf("RegisterFile failed: %v", err)
	}
	out, err := m.Execute(impl.ExecRequest{ID: "r4", FileID: "risky"})
	if !errors.Is(err, impl.ErrOverrun) {
		t.Fatalf("overrun error = %v, want ErrOverrun", err)
	}
	if out.Accepted {
		t.Fatalf("outcome = %+v, want rejected", out)
	}
	requireCapSets(t, m.Current(), capInitial())
}

func TestDropUnknownRollsBackAllSets(t *testing.T) {
	m := newCapMatrix(t)
	if _, err := m.Execute(impl.ExecRequest{ID: "r5", DropInheritable: []string{"cap_net_admin"}}); !errors.Is(err, impl.ErrDropUnknown) {
		t.Fatalf("unknown drop error = %v, want ErrDropUnknown", err)
	}
	requireCapSets(t, m.Current(), capInitial())
	if m.Stats().Rollbacks != 1 {
		t.Fatalf("rollbacks = %d, want 1", m.Stats().Rollbacks)
	}
}

func TestEffectiveResetAndKeepEffective(t *testing.T) {
	m := newCapMatrix(t)
	if err := m.RegisterFile("keep", []impl.FileCap{{Name: "cap_net_raw", Permitted: true, Inheritable: true}}); err != nil {
		t.Fatalf("RegisterFile failed: %v", err)
	}
	if out, err := m.Execute(impl.ExecRequest{ID: "r6", FileID: "keep"}); err != nil || !out.Accepted {
		t.Fatalf("Execute(r6) = %+v, %v; want accepted", out, err)
	}
	if got := m.Current().Effective; len(got) != 0 {
		t.Fatalf("effective after plain exec = %v, want empty", got)
	}
	if out, err := m.Execute(impl.ExecRequest{ID: "r7", FileID: "keep", KeepEffective: true}); err != nil || !out.Accepted {
		t.Fatalf("Execute(r7) = %+v, %v; want accepted", out, err)
	}
	cur := m.Current()
	permitted := capItems(cur.Permitted)
	effective := capItems(cur.Effective)
	if len(effective) != len(permitted) {
		t.Fatalf("effective = %v, want equal to permitted %v", cur.Effective, cur.Permitted)
	}
	for name := range permitted {
		if !effective[name] {
			t.Fatalf("effective = %v, missing permitted %q", cur.Effective, name)
		}
	}
}

func TestNarrowOnlyShrinks(t *testing.T) {
	m := newCapMatrix(t)
	if err := m.Narrow(impl.SetPermitted, []string{"cap_net_raw", "cap_net_bind_service"}); err != nil {
		t.Fatalf("Narrow failed: %v", err)
	}
	if got := m.Current().Permitted; len(got) != 2 {
		t.Fatalf("permitted after narrow = %v, want two entries", got)
	}
	if err := m.Narrow(impl.SetPermitted, []string{"cap_net_raw", "cap_net_bind_service", "cap_chown"}); !errors.Is(err, impl.ErrWiden) {
		t.Fatalf("widen error = %v, want ErrWiden", err)
	}
	if got := m.Current().Permitted; len(got) != 2 {
		t.Fatalf("permitted after rejected widen = %v, want unchanged", got)
	}
	if err := m.Narrow("bogus", nil); !errors.Is(err, impl.ErrInvalidSet) {
		t.Fatalf("unknown set error = %v, want ErrInvalidSet", err)
	}
}

func TestUpdateDeclarationDoesNotRewriteCurrent(t *testing.T) {
	m := newCapMatrix(t)
	tight := impl.CapDeclaration{
		Inheritable: []string{"cap_net_raw", "cap_net_bind_service"},
		Permitted:   []string{"cap_net_raw", "cap_net_bind_service"},
		Effective:   []string{"cap_net_raw", "cap_net_bind_service"},
		Ambient:     []string{"cap_net_raw", "cap_net_bind_service"},
	}
	if err := m.UpdateDeclaration(tight); !errors.Is(err, impl.ErrDeclaredViolation) {
		t.Fatalf("tight declaration error = %v, want ErrDeclaredViolation", err)
	}
	if got := m.Declaration(); len(got.Permitted) != 4 {
		t.Fatalf("declaration after rejected update = %v, want unchanged", got.Permitted)
	}
	wider := impl.CapDeclaration{
		Inheritable: []string{"cap_net_raw", "cap_net_bind_service", "cap_chown", "cap_net_admin"},
		Permitted:   []string{"cap_net_raw", "cap_net_bind_service", "cap_chown", "cap_dac_read_search", "cap_net_admin"},
		Effective:   []string{"cap_net_raw", "cap_net_bind_service", "cap_chown", "cap_dac_read_search", "cap_net_admin"},
		Ambient:     []string{"cap_net_raw", "cap_net_bind_service"},
	}
	if err := m.UpdateDeclaration(wider); err != nil {
		t.Fatalf("wider declaration failed: %v", err)
	}
	if !capItems(m.Declaration().Permitted)["cap_net_admin"] {
		t.Fatalf("declaration permitted = %v, want cap_net_admin", m.Declaration().Permitted)
	}
	requireCapSets(t, m.Current(), capInitial())
}

func TestConcurrentExecuteSerialized(t *testing.T) {
	m := newCapMatrix(t)
	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			out, err := m.Execute(impl.ExecRequest{ID: fmt.Sprintf("r-%d", index)})
			if err == nil && !out.Accepted {
				err = fmt.Errorf("request %d not accepted", index)
			}
			errs <- err
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent Execute failed: %v", err)
		}
	}
	want := capInitial()
	want.Effective = nil
	requireCapSets(t, m.Current(), want)
	if m.Stats().Accepted != workers {
		t.Fatalf("accepted = %d, want %d", m.Stats().Accepted, workers)
	}
}

func TestExecuteIdempotentByRequestID(t *testing.T) {
	m := newCapMatrix(t)
	req := impl.ExecRequest{ID: "drop-once", DropInheritable: []string{"cap_net_raw"}}
	first, err := m.Execute(req)
	if err != nil {
		t.Fatalf("first Execute failed: %v", err)
	}
	afterFirst := m.Current()
	second, err := m.Execute(req)
	if err != nil {
		t.Fatalf("second Execute failed: %v", err)
	}
	requireCapSets(t, second.After, afterFirst)
	requireCapSets(t, m.Current(), afterFirst)
	if m.Stats().Accepted != 1 {
		t.Fatalf("accepted = %d, want 1 because the request is idempotent", m.Stats().Accepted)
	}
	if first.RequestID != "drop-once" {
		t.Fatalf("first outcome request = %q, want drop-once", first.RequestID)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	m := newCapMatrix(t)
	if err := m.RegisterFile("app", []impl.FileCap{{Name: "cap_net_bind_service", Permitted: true, Inheritable: true}}); err != nil {
		t.Fatalf("RegisterFile failed: %v", err)
	}
	if err := m.Narrow(impl.SetPermitted, []string{"cap_net_raw", "cap_net_bind_service"}); err != nil {
		t.Fatalf("Narrow failed: %v", err)
	}
	req := impl.ExecRequest{ID: "keep", KeepEffective: true}
	if _, err := m.Execute(req); err != nil {
		t.Fatalf("Execute failed: %v", err)
	}
	blob, err := m.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if err := m.Narrow(impl.SetPermitted, nil); err != nil {
		t.Fatalf("second Narrow failed: %v", err)
	}
	if err := m.Restore(blob); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := m.Current().Permitted; len(got) != 2 {
		t.Fatalf("permitted after restore = %v, want two entries", got)
	}
	if caps, ok := m.FileCaps("app"); !ok || len(caps) != 1 {
		t.Fatalf("file record after restore = %+v, %v; want one record", caps, ok)
	}
	if err := m.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad restore error = %v, want ErrBadSnapshot", err)
	}
	if got := m.Current().Permitted; len(got) != 2 {
		t.Fatalf("permitted after bad restore = %v, want unchanged", got)
	}
	if out, err := m.Execute(req); err != nil || !out.Accepted {
		t.Fatalf("memoized request after restore = %+v, %v; want replay", out, err)
	}
	if m.Stats().Accepted != 1 {
		t.Fatalf("accepted = %d, want the committed request replayed once", m.Stats().Accepted)
	}
}

func TestStatsCountsAcceptedRejectedRollbacks(t *testing.T) {
	m := newCapMatrix(t)
	if _, err := m.Execute(impl.ExecRequest{ID: "ok"}); err != nil {
		t.Fatalf("no-op execute failed: %v", err)
	}
	if _, err := m.Execute(impl.ExecRequest{ID: "bad-drop", DropInheritable: []string{"cap_net_admin"}}); !errors.Is(err, impl.ErrDropUnknown) {
		t.Fatalf("bad drop error = %v, want ErrDropUnknown", err)
	}
	if err := m.RegisterFile("risky", []impl.FileCap{{Name: "cap_sys_admin", Permitted: true}}); err != nil {
		t.Fatalf("RegisterFile failed: %v", err)
	}
	if _, err := m.Execute(impl.ExecRequest{ID: "overrun", FileID: "risky"}); !errors.Is(err, impl.ErrOverrun) {
		t.Fatalf("overrun error = %v, want ErrOverrun", err)
	}
	stats := m.Stats()
	if stats.Accepted != 1 || stats.Rejected != 2 || stats.Rollbacks != 2 {
		t.Fatalf("stats = %+v, want 1 accepted, 2 rejected, 2 rollbacks", stats)
	}
}

func TestRejectedRequestRemainsSubmittable(t *testing.T) {
	m := newCapMatrix(t)
	if _, err := m.Execute(impl.ExecRequest{ID: "resubmit", DropInheritable: []string{"cap_net_admin"}}); !errors.Is(err, impl.ErrDropUnknown) {
		t.Fatalf("bad attempt error = %v, want ErrDropUnknown", err)
	}
	out, err := m.Execute(impl.ExecRequest{ID: "resubmit", DropInheritable: []string{"cap_net_raw"}})
	if err != nil || !out.Accepted {
		t.Fatalf("resubmit = %+v, %v; want accepted", out, err)
	}
	if capItems(m.Current().Inheritable)["cap_net_raw"] {
		t.Fatalf("inheritable = %v, want cap_net_raw dropped", m.Current().Inheritable)
	}
	stats := m.Stats()
	if stats.Accepted != 1 || stats.Rejected != 1 {
		t.Fatalf("stats = %+v, want 1 accepted and 1 rejected", stats)
	}
}

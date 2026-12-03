package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-sys-13"
)

func fullDefaults() impl.DefaultSpec {
	return impl.DefaultSpec{
		User:     7,
		Group:    7,
		Other:    7,
		HasUser:  true,
		HasGroup: true,
		HasOther: true,
	}
}

func mustRegisterParent(t *testing.T, d *impl.CreationModeDeriver, spec impl.ParentSpec) impl.Parent {
	t.Helper()
	parent, err := d.RegisterParent(spec)
	if err != nil {
		t.Fatalf("RegisterParent(%q) failed: %v", spec.ID, err)
	}
	return parent
}

func mustDerive(t *testing.T, d *impl.CreationModeDeriver, req impl.CreateRequest) impl.DerivedMode {
	t.Helper()
	derived, err := d.Derive(req)
	if err != nil {
		t.Fatalf("Derive(%q) failed: %v", req.Name, err)
	}
	return derived
}

func fileRequest(parentID, name string, mode impl.Mode) impl.CreateRequest {
	return impl.CreateRequest{
		ParentID:  parentID,
		Name:      name,
		Kind:      impl.KindFile,
		Owner:     "owner-a",
		Group:     "g-request",
		Requested: mode,
	}
}

func TestRegisterParentValidation(t *testing.T) {
	d := impl.NewCreationModeDeriver()
	if _, err := d.RegisterParent(impl.ParentSpec{ID: " ", Group: "g"}); !errors.Is(err, impl.ErrInvalidParent) {
		t.Fatalf("blank id error = %v, want ErrInvalidParent", err)
	}
	if _, err := d.RegisterParent(impl.ParentSpec{ID: "p", Group: ""}); !errors.Is(err, impl.ErrInvalidParent) {
		t.Fatalf("blank group error = %v, want ErrInvalidParent", err)
	}
	bad := fullDefaults()
	bad.Group = 8
	if _, err := d.RegisterParent(impl.ParentSpec{ID: "p", Group: "g", Defaults: bad}); !errors.Is(err, impl.ErrInvalidMode) {
		t.Fatalf("invalid default error = %v, want ErrInvalidMode", err)
	}
	parent := mustRegisterParent(t, d, impl.ParentSpec{ID: "p", Group: "g", Defaults: fullDefaults()})
	if parent.Generation != 1 || parent.ID != "p" {
		t.Fatalf("registered parent = %+v, want generation 1", parent)
	}
	if _, err := d.RegisterParent(impl.ParentSpec{ID: "p", Group: "g2", Defaults: fullDefaults()}); !errors.Is(err, impl.ErrParentExists) {
		t.Fatalf("duplicate parent error = %v, want ErrParentExists", err)
	}
}

func TestRegisterParentAndLookup(t *testing.T) {
	d := impl.NewCreationModeDeriver()
	spec := impl.ParentSpec{
		ID:       "p-1",
		Group:    "g-team",
		Defaults: fullDefaults(),
		Special:  impl.SpecialBits{SetGID: true},
	}
	parent := mustRegisterParent(t, d, spec)
	got, ok := d.LookupParent("p-1")
	if !ok || got != parent {
		t.Fatalf("LookupParent(p-1) = %+v, %v; want %+v", got, ok, parent)
	}
	if _, ok := d.LookupParent("missing"); ok {
		t.Fatalf("LookupParent(missing) = found, want missing")
	}
}

func TestUmaskOnlyNarrows(t *testing.T) {
	d := impl.NewCreationModeDeriver()
	if err := d.SetUmask(impl.Mode{User: 0, Group: 2, Other: 7}); err != nil {
		t.Fatalf("SetUmask failed: %v", err)
	}
	if got := d.Umask(); got != (impl.Mode{User: 0, Group: 2, Other: 7}) {
		t.Fatalf("Umask() = %+v, want 027", got)
	}
	mustRegisterParent(t, d, impl.ParentSpec{ID: "p", Group: "g", Defaults: fullDefaults()})
	derived := mustDerive(t, d, fileRequest("p", "report.bin", impl.Mode{User: 7, Group: 7, Other: 7}))
	want := impl.Mode{User: 7, Group: 5, Other: 0}
	if derived.Mode != want {
		t.Fatalf("derived mode = %+v, want %+v", derived.Mode, want)
	}
}

func TestMissingDefaultClassYieldsZero(t *testing.T) {
	d := impl.NewCreationModeDeriver()
	defaults := impl.DefaultSpec{User: 6, Group: 4, HasUser: true, HasGroup: true}
	mustRegisterParent(t, d, impl.ParentSpec{ID: "p", Group: "g", Defaults: defaults})
	derived := mustDerive(t, d, fileRequest("p", "notes.txt", impl.Mode{User: 6, Group: 6, Other: 6}))
	if derived.Mode.User != 6 || derived.Mode.Group != 4 || derived.Mode.Other != 0 {
		t.Fatalf("derived mode = %+v, want 0640 with undeclared other class denied", derived.Mode)
	}
}

func TestDeriveIntersectsRequestWithDefaults(t *testing.T) {
	d := impl.NewCreationModeDeriver()
	defaults := impl.DefaultSpec{User: 6, Group: 6, Other: 4, HasUser: true, HasGroup: true, HasOther: true}
	mustRegisterParent(t, d, impl.ParentSpec{ID: "p", Group: "g", Defaults: defaults})
	derived := mustDerive(t, d, fileRequest("p", "mixed.txt", impl.Mode{User: 6, Group: 4, Other: 0}))
	if derived.Mode != (impl.Mode{User: 6, Group: 4, Other: 0}) {
		t.Fatalf("derived mode = %+v, want requested 0640", derived.Mode)
	}
	if derived.Mode.User > 6 || derived.Mode.Group > 6 || derived.Mode.Other > 4 {
		t.Fatalf("derived mode exceeded defaults: %+v", derived.Mode)
	}
}

func TestInvalidModesAndKindsRejected(t *testing.T) {
	d := impl.NewCreationModeDeriver()
	if err := d.SetUmask(impl.Mode{User: 8}); !errors.Is(err, impl.ErrInvalidMode) {
		t.Fatalf("umask 8 error = %v, want ErrInvalidMode", err)
	}
	mustRegisterParent(t, d, impl.ParentSpec{ID: "p", Group: "g", Defaults: fullDefaults()})
	if _, err := d.Derive(fileRequest("p", "bad", impl.Mode{User: 8})); !errors.Is(err, impl.ErrInvalidMode) {
		t.Fatalf("requested 8 error = %v, want ErrInvalidMode", err)
	}
	badKind := fileRequest("p", "sock", impl.Mode{User: 6})
	badKind.Kind = "socket"
	if _, err := d.Derive(badKind); !errors.Is(err, impl.ErrInvalidKind) {
		t.Fatalf("bad kind error = %v, want ErrInvalidKind", err)
	}
	blankName := fileRequest("p", "", impl.Mode{User: 6})
	if _, err := d.Derive(blankName); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank name error = %v, want ErrInvalidRequest", err)
	}
	if _, err := d.Derive(fileRequest("missing", "x", impl.Mode{User: 6})); !errors.Is(err, impl.ErrParentNotFound) {
		t.Fatalf("unknown parent error = %v, want ErrParentNotFound", err)
	}
}

func TestReadOnlyParentRejectsCreation(t *testing.T) {
	d := impl.NewCreationModeDeriver()
	mustRegisterParent(t, d, impl.ParentSpec{ID: "p", Group: "g", Defaults: fullDefaults(), ReadOnly: true})
	_, err := d.Derive(fileRequest("p", "blocked.txt", impl.Mode{User: 6, Group: 4}))
	if !errors.Is(err, impl.ErrParentReadOnly) {
		t.Fatalf("read only error = %v, want ErrParentReadOnly", err)
	}
	records := d.Records()
	if len(records) != 1 || !records[0].Denied || records[0].Reason != impl.ReasonParentReadOnly {
		t.Fatalf("records = %+v, want one denied read-only record", records)
	}
}

func TestSetgidParentPassesGroupToFile(t *testing.T) {
	d := impl.NewCreationModeDeriver()
	mustRegisterParent(t, d, impl.ParentSpec{
		ID:       "p",
		Group:    "g-parent",
		Defaults: fullDefaults(),
		Special:  impl.SpecialBits{SetGID: true},
	})
	derived := mustDerive(t, d, fileRequest("p", "child.txt", impl.Mode{User: 6, Group: 4}))
	if derived.Group != "g-parent" {
		t.Fatalf("file group = %q, want inherited g-parent", derived.Group)
	}
	if derived.Special.SetGID || derived.Special.Sticky {
		t.Fatalf("file special bits = %+v, want none", derived.Special)
	}
}

func TestNonSetgidParentKeepsRequestedGroup(t *testing.T) {
	d := impl.NewCreationModeDeriver()
	mustRegisterParent(t, d, impl.ParentSpec{ID: "p", Group: "g-parent", Defaults: fullDefaults()})
	derived := mustDerive(t, d, fileRequest("p", "child.txt", impl.Mode{User: 6, Group: 4}))
	if derived.Group != "g-request" {
		t.Fatalf("file group = %q, want requested g-request", derived.Group)
	}
}

func TestDirectoryInheritsSetgidButNotSticky(t *testing.T) {
	d := impl.NewCreationModeDeriver()
	mustRegisterParent(t, d, impl.ParentSpec{
		ID:       "p-sg",
		Group:    "g-sg",
		Defaults: fullDefaults(),
		Special:  impl.SpecialBits{SetGID: true},
	})
	mustRegisterParent(t, d, impl.ParentSpec{
		ID:       "p-st",
		Group:    "g-st",
		Defaults: fullDefaults(),
		Special:  impl.SpecialBits{Sticky: true},
	})
	sgDir := fileRequest("p-sg", "sub", impl.Mode{User: 7, Group: 5, Other: 5})
	sgDir.Kind = impl.KindDir
	derived := mustDerive(t, d, sgDir)
	if !derived.Special.SetGID || derived.Special.Sticky {
		t.Fatalf("setgid parent dir special = %+v, want setgid only", derived.Special)
	}
	stDir := fileRequest("p-st", "sub", impl.Mode{User: 7, Group: 5, Other: 5})
	stDir.Kind = impl.KindDir
	derived = mustDerive(t, d, stDir)
	if derived.Special.SetGID || derived.Special.Sticky {
		t.Fatalf("sticky parent dir special = %+v, want none", derived.Special)
	}
}

func TestSpecialBitsOf(t *testing.T) {
	d := impl.NewCreationModeDeriver()
	mustRegisterParent(t, d, impl.ParentSpec{
		ID:       "p",
		Group:    "g",
		Defaults: fullDefaults(),
		Special:  impl.SpecialBits{SetGID: true, Sticky: true},
	})
	bits, err := d.SpecialBitsOf("p")
	if err != nil {
		t.Fatalf("SpecialBitsOf(p) failed: %v", err)
	}
	if !bits.SetGID || !bits.Sticky {
		t.Fatalf("special bits = %+v, want setgid and sticky", bits)
	}
	if _, err := d.SpecialBitsOf("missing"); !errors.Is(err, impl.ErrParentNotFound) {
		t.Fatalf("unknown parent error = %v, want ErrParentNotFound", err)
	}
}

func TestRotateDefaultsOnlyAffectsLaterCreations(t *testing.T) {
	d := impl.NewCreationModeDeriver()
	mustRegisterParent(t, d, impl.ParentSpec{ID: "p", Group: "g", Defaults: fullDefaults()})
	before := mustDerive(t, d, fileRequest("p", "early.txt", impl.Mode{User: 7, Group: 7, Other: 7}))
	parent, err := d.RotateDefaults("p", impl.DefaultSpec{
		User: 7, Group: 0, Other: 0, HasUser: true, HasGroup: true, HasOther: true,
	})
	if err != nil {
		t.Fatalf("RotateDefaults failed: %v", err)
	}
	if parent.Generation != 2 {
		t.Fatalf("parent generation = %d, want 2", parent.Generation)
	}
	after := mustDerive(t, d, fileRequest("p", "late.txt", impl.Mode{User: 7, Group: 7, Other: 7}))
	if after.Mode != (impl.Mode{User: 7, Group: 0, Other: 0}) || after.ParentGeneration != 2 {
		t.Fatalf("late derivation = %+v, want 0700 at generation 2", after)
	}
	old, ok := d.LookupRecord(before.Seq)
	if !ok || old.Derived != (impl.Mode{User: 7, Group: 7, Other: 7}) || old.ParentGeneration != 1 {
		t.Fatalf("old record changed: %+v, %v", old, ok)
	}
}

func TestDeriveWithKeyIsIdempotent(t *testing.T) {
	d := impl.NewCreationModeDeriver()
	mustRegisterParent(t, d, impl.ParentSpec{ID: "p", Group: "g", Defaults: fullDefaults()})
	req := fileRequest("p", "keyed.txt", impl.Mode{User: 6, Group: 4, Other: 4})
	first, err := d.DeriveWithKey("req-1", req)
	if err != nil {
		t.Fatalf("DeriveWithKey failed: %v", err)
	}
	second, err := d.DeriveWithKey("req-1", req)
	if err != nil {
		t.Fatalf("repeated DeriveWithKey failed: %v", err)
	}
	if second.Seq != first.Seq || second.Mode != first.Mode {
		t.Fatalf("repeated derivation = %+v, want original %+v", second, first)
	}
	if got := len(d.Records()); got != 1 {
		t.Fatalf("records = %d, want 1", got)
	}
	conflict := fileRequest("p", "keyed.txt", impl.Mode{User: 6, Group: 0, Other: 0})
	if _, err := d.DeriveWithKey("req-1", conflict); !errors.Is(err, impl.ErrKeyConflict) {
		t.Fatalf("key conflict error = %v, want ErrKeyConflict", err)
	}
	if _, err := d.DeriveWithKey("", req); !errors.Is(err, impl.ErrInvalidKey) {
		t.Fatalf("blank key error = %v, want ErrInvalidKey", err)
	}
}

func TestSnapshotRestorePreservesParentsAndRecords(t *testing.T) {
	d := impl.NewCreationModeDeriver()
	mustRegisterParent(t, d, impl.ParentSpec{ID: "p", Group: "g", Defaults: fullDefaults()})
	if err := d.SetUmask(impl.Mode{Other: 2}); err != nil {
		t.Fatalf("SetUmask failed: %v", err)
	}
	first, err := d.DeriveWithKey("k-1", fileRequest("p", "snap.txt", impl.Mode{User: 6, Group: 4, Other: 6}))
	if err != nil {
		t.Fatalf("DeriveWithKey failed: %v", err)
	}
	data, err := d.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewCreationModeDeriver()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.Umask(); got != (impl.Mode{Other: 2}) {
		t.Fatalf("restored umask = %+v, want 002", got)
	}
	parent, ok := restored.LookupParent("p")
	if !ok || parent.Generation != 1 {
		t.Fatalf("restored parent = %+v, %v", parent, ok)
	}
	record, ok := restored.LookupRecord(first.Seq)
	if !ok || record.Derived != first.Mode || record.Key != "k-1" {
		t.Fatalf("restored record = %+v, %v; want %+v", record, ok, first)
	}
	replay, err := restored.DeriveWithKey("k-1", fileRequest("p", "snap.txt", impl.Mode{User: 6, Group: 4, Other: 6}))
	if err != nil || replay.Seq != first.Seq {
		t.Fatalf("replayed derivation = %+v, %v; want seq %d", replay, err, first.Seq)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := restored.LookupParent("p"); !ok {
		t.Fatalf("state lost after bad restore")
	}
}

func TestConcurrentDeriveAndRotateStayConsistent(t *testing.T) {
	d := impl.NewCreationModeDeriver()
	mustRegisterParent(t, d, impl.ParentSpec{ID: "p", Group: "g", Defaults: fullDefaults()})
	narrow := impl.DefaultSpec{User: 7, Group: 0, Other: 0, HasUser: true, HasGroup: true, HasOther: true}
	const derives = 60
	var wg sync.WaitGroup
	for i := 0; i < derives; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			req := fileRequest("p", fmt.Sprintf("c-%02d", n), impl.Mode{User: 7, Group: 7, Other: 7})
			if _, err := d.Derive(req); err != nil {
				t.Errorf("concurrent Derive failed: %v", err)
			}
		}(i)
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 30; i++ {
			defaults := fullDefaults()
			if i%2 == 0 {
				defaults = narrow
			}
			if _, err := d.RotateDefaults("p", defaults); err != nil {
				t.Errorf("concurrent RotateDefaults failed: %v", err)
			}
		}
	}()
	wg.Wait()
	records := d.Records()
	if len(records) != derives {
		t.Fatalf("records = %d, want %d", len(records), derives)
	}
	for _, rec := range records {
		want := impl.Mode{User: 7, Group: 7, Other: 7}
		if rec.ParentGeneration%2 == 0 {
			want = impl.Mode{User: 7, Group: 0, Other: 0}
		}
		if rec.Derived != want {
			t.Fatalf("record %d generation %d derived %+v, want %+v", rec.Seq, rec.ParentGeneration, rec.Derived, want)
		}
	}
}

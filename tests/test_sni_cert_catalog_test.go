package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-net-12"
)

func newCertCatalog() *impl.SniCertCatalog {
	return impl.NewSniCertCatalog(impl.CatalogConfig{MaxEntries: 8, MaxRetained: 2})
}

func mustRegisterCert(t *testing.T, c *impl.SniCertCatalog, entryID, tenant, serverName string) impl.CertEntry {
	t.Helper()
	entry, err := c.Register(entryID, tenant, serverName)
	if err != nil {
		t.Fatalf("Register(%q, %q, %q) failed: %v", entryID, tenant, serverName, err)
	}
	return entry
}

func mustReadyCert(t *testing.T, c *impl.SniCertCatalog, entryID string) impl.CertEntry {
	t.Helper()
	entry, err := c.MarkReady(entryID)
	if err != nil {
		t.Fatalf("MarkReady(%q) failed: %v", entryID, err)
	}
	return entry
}

func mustEnableCert(t *testing.T, c *impl.SniCertCatalog, entryID string) impl.CertEntry {
	t.Helper()
	entry, err := c.Enable(entryID)
	if err != nil {
		t.Fatalf("Enable(%q) failed: %v", entryID, err)
	}
	return entry
}

func readyEnabledCert(t *testing.T, c *impl.SniCertCatalog, entryID, tenant, serverName string) impl.CertEntry {
	t.Helper()
	mustRegisterCert(t, c, entryID, tenant, serverName)
	mustReadyCert(t, c, entryID)
	return mustEnableCert(t, c, entryID)
}

func mustMatchCert(t *testing.T, c *impl.SniCertCatalog, tenant, serverName string) impl.MatchResult {
	t.Helper()
	match, err := c.Match(tenant, serverName)
	if err != nil {
		t.Fatalf("Match(%q, %q) failed: %v", tenant, serverName, err)
	}
	return match
}

func TestRegisterValidation(t *testing.T) {
	c := newCertCatalog()
	if _, err := c.Register("  ", "t1", "a.example.com"); !errors.Is(err, impl.ErrInvalidEntryID) {
		t.Fatalf("blank entry id error = %v, want ErrInvalidEntryID", err)
	}
	if _, err := c.Register("e1", "  ", "a.example.com"); !errors.Is(err, impl.ErrInvalidTenant) {
		t.Fatalf("blank tenant error = %v, want ErrInvalidTenant", err)
	}
	if _, err := c.Register("e1", "t1", "  "); !errors.Is(err, impl.ErrInvalidServerName) {
		t.Fatalf("blank server name error = %v, want ErrInvalidServerName", err)
	}
	if _, err := c.Register("e1", "t1", "*"); !errors.Is(err, impl.ErrInvalidServerName) {
		t.Fatalf("bare wildcard error = %v, want ErrInvalidServerName", err)
	}
	entry := mustRegisterCert(t, c, "e1", "t1", "a.example.com")
	if entry.State != impl.CertStaged || entry.Tenant != "t1" || entry.Pattern != "a.example.com" {
		t.Fatalf("registered entry = %+v, want staged a.example.com in t1", entry)
	}
	if _, err := c.Register("e1", "t1", "b.example.com"); !errors.Is(err, impl.ErrEntryExists) {
		t.Fatalf("duplicate entry id error = %v, want ErrEntryExists", err)
	}
	if _, err := c.Register("e2", "t1", "a.example.com"); !errors.Is(err, impl.ErrDuplicatePattern) {
		t.Fatalf("duplicate pattern error = %v, want ErrDuplicatePattern", err)
	}
	capped := impl.NewSniCertCatalog(impl.CatalogConfig{MaxEntries: 1, MaxRetained: 2})
	mustRegisterCert(t, capped, "only", "t1", "a.example.com")
	if _, err := capped.Register("extra", "t1", "b.example.com"); !errors.Is(err, impl.ErrEntryLimit) {
		t.Fatalf("entry over limit error = %v, want ErrEntryLimit", err)
	}
}

func TestRegisterSamePatternDifferentTenant(t *testing.T) {
	c := newCertCatalog()
	first := mustRegisterCert(t, c, "e1", "t1", "api.example.com")
	second := mustRegisterCert(t, c, "e2", "t2", "api.example.com")
	if first.Tenant != "t1" || second.Tenant != "t2" {
		t.Fatalf("entries = %+v %+v, want one per tenant", first, second)
	}
	entries := c.Entries("t1")
	if len(entries) != 1 || entries[0].EntryID != "e1" {
		t.Fatalf("Entries(t1) = %+v, want only e1", entries)
	}
}

func TestReadyAndEnableOrder(t *testing.T) {
	c := newCertCatalog()
	mustRegisterCert(t, c, "e1", "t1", "a.example.com")
	if _, err := c.Enable("e1"); !errors.Is(err, impl.ErrNotReady) {
		t.Fatalf("enable staged error = %v, want ErrNotReady", err)
	}
	ready := mustReadyCert(t, c, "e1")
	if ready.State != impl.CertReady {
		t.Fatalf("ready entry = %+v, want ready", ready)
	}
	again := mustReadyCert(t, c, "e1")
	if again.State != impl.CertReady {
		t.Fatalf("second MarkReady = %+v, want ready", again)
	}
	enabled := mustEnableCert(t, c, "e1")
	if enabled.State != impl.CertEnabled {
		t.Fatalf("enabled entry = %+v, want enabled", enabled)
	}
	repeat := mustEnableCert(t, c, "e1")
	if repeat.State != impl.CertEnabled {
		t.Fatalf("second Enable = %+v, want enabled", repeat)
	}
	if _, err := c.MarkReady("e1"); !errors.Is(err, impl.ErrEntryState) {
		t.Fatalf("MarkReady enabled error = %v, want ErrEntryState", err)
	}
}

func TestExactBeatsWildcard(t *testing.T) {
	c := newCertCatalog()
	readyEnabledCert(t, c, "e-wild", "t1", "*.example.com")
	readyEnabledCert(t, c, "e-exact", "t1", "api.example.com")
	match := mustMatchCert(t, c, "t1", "api.example.com")
	if match.EntryID != "e-exact" || match.Kind != impl.MatchExact {
		t.Fatalf("match = %+v, want exact entry e-exact", match)
	}
}

func TestWildcardLongestSuffix(t *testing.T) {
	c := newCertCatalog()
	readyEnabledCert(t, c, "e-wide", "t1", "*.example.com")
	readyEnabledCert(t, c, "e-deep", "t1", "*.api.example.com")
	deep := mustMatchCert(t, c, "t1", "x.api.example.com")
	if deep.EntryID != "e-deep" || deep.Kind != impl.MatchWildcard {
		t.Fatalf("deep match = %+v, want wildcard e-deep", deep)
	}
	wide := mustMatchCert(t, c, "t1", "y.example.com")
	if wide.EntryID != "e-wide" || wide.Kind != impl.MatchWildcard {
		t.Fatalf("wide match = %+v, want wildcard e-wide", wide)
	}
}

func TestStagedEntrySkipped(t *testing.T) {
	c := newCertCatalog()
	mustRegisterCert(t, c, "e-exact", "t1", "api.example.com")
	readyEnabledCert(t, c, "e-wild", "t1", "*.example.com")
	match := mustMatchCert(t, c, "t1", "api.example.com")
	if match.EntryID != "e-wild" || match.Kind != impl.MatchWildcard {
		t.Fatalf("match with staged exact = %+v, want wildcard fallback", match)
	}
}

func TestSupersededSkippedAndRetainedLimit(t *testing.T) {
	c := newCertCatalog()
	readyEnabledCert(t, c, "e-a", "t1", "a.example.com")
	readyEnabledCert(t, c, "e-b", "t1", "b.example.com")
	readyEnabledCert(t, c, "e-c", "t1", "c.example.com")
	readyEnabledCert(t, c, "e-wild", "t1", "*.example.com")
	if match := mustMatchCert(t, c, "t1", "a.example.com"); match.EntryID != "e-a" {
		t.Fatalf("match before supersede = %+v, want e-a", match)
	}
	superseded, err := c.Supersede("e-a", 100)
	if err != nil {
		t.Fatalf("Supersede(e-a) failed: %v", err)
	}
	if superseded.State != impl.CertSuperseded || superseded.RetainUntil != 100 {
		t.Fatalf("superseded entry = %+v, want superseded until 100", superseded)
	}
	if match := mustMatchCert(t, c, "t1", "a.example.com"); match.EntryID != "e-wild" {
		t.Fatalf("match after supersede = %+v, want wildcard e-wild", match)
	}
	if _, err := c.Supersede("e-b", 100); err != nil {
		t.Fatalf("Supersede(e-b) failed: %v", err)
	}
	if _, err := c.Supersede("e-c", 100); !errors.Is(err, impl.ErrRetainedLimit) {
		t.Fatalf("retained over limit error = %v, want ErrRetainedLimit", err)
	}
	found := false
	for _, entry := range c.Entries("t1") {
		if entry.EntryID == "e-a" {
			found = true
			if entry.State != impl.CertSuperseded || entry.RetainUntil != 100 {
				t.Fatalf("retained entry = %+v, want superseded until 100", entry)
			}
		}
	}
	if !found {
		t.Fatalf("retained entry e-a missing from Entries(t1)")
	}
}

func TestDefaultFallback(t *testing.T) {
	c := newCertCatalog()
	readyEnabledCert(t, c, "e-default", "t1", "a.example.com")
	mustRegisterCert(t, c, "e-staged", "t1", "b.example.com")
	if err := c.SetDefault("t1", "e-staged"); !errors.Is(err, impl.ErrEntryState) {
		t.Fatalf("default on staged entry error = %v, want ErrEntryState", err)
	}
	if err := c.SetDefault("t1", "e-default"); err != nil {
		t.Fatalf("SetDefault(t1, e-default) failed: %v", err)
	}
	match := mustMatchCert(t, c, "t1", "unmatched.example.net")
	if match.EntryID != "e-default" || match.Kind != impl.MatchDefault {
		t.Fatalf("default match = %+v, want e-default as default", match)
	}
}

func TestNoCertificateWithoutDefault(t *testing.T) {
	c := newCertCatalog()
	readyEnabledCert(t, c, "e1", "t1", "a.example.com")
	if _, err := c.Match("t1", "b.example.com"); !errors.Is(err, impl.ErrNoCertificate) {
		t.Fatalf("no match error = %v, want ErrNoCertificate", err)
	}
}

func TestTenantIsolation(t *testing.T) {
	c := newCertCatalog()
	readyEnabledCert(t, c, "e-t1", "t1", "api.example.com")
	readyEnabledCert(t, c, "e-t2", "t2", "api.example.com")
	first := mustMatchCert(t, c, "t1", "api.example.com")
	second := mustMatchCert(t, c, "t2", "api.example.com")
	if first.EntryID != "e-t1" || second.EntryID != "e-t2" {
		t.Fatalf("tenant matches = %+v %+v, want e-t1 then e-t2", first, second)
	}
	if _, err := c.Match("t9", "api.example.com"); !errors.Is(err, impl.ErrNoCertificate) {
		t.Fatalf("unknown tenant error = %v, want ErrNoCertificate", err)
	}
}

func TestRemoveEntryStopsMatch(t *testing.T) {
	c := newCertCatalog()
	readyEnabledCert(t, c, "e1", "t1", "a.example.com")
	removed, err := c.Remove("e1")
	if err != nil {
		t.Fatalf("Remove(e1) failed: %v", err)
	}
	if removed.State != impl.CertRemoved {
		t.Fatalf("removed entry = %+v, want removed", removed)
	}
	if _, err := c.Match("t1", "a.example.com"); !errors.Is(err, impl.ErrNoCertificate) {
		t.Fatalf("match after remove error = %v, want ErrNoCertificate", err)
	}
	again, err := c.Remove("e1")
	if err != nil {
		t.Fatalf("second Remove(e1) failed: %v", err)
	}
	if again.State != impl.CertRemoved {
		t.Fatalf("second remove = %+v, want removed", again)
	}
}

func TestSweepRetained(t *testing.T) {
	c := newCertCatalog()
	readyEnabledCert(t, c, "e1", "t1", "a.example.com")
	if _, err := c.Supersede("e1", 100); err != nil {
		t.Fatalf("Supersede(e1) failed: %v", err)
	}
	if swept := c.SweepRetained(99); len(swept) != 0 {
		t.Fatalf("SweepRetained(99) = %+v, want none", swept)
	}
	swept := c.SweepRetained(100)
	if len(swept) != 1 || swept[0].EntryID != "e1" || swept[0].State != impl.CertRemoved {
		t.Fatalf("SweepRetained(100) = %+v, want e1 removed", swept)
	}
	if again := c.SweepRetained(100); len(again) != 0 {
		t.Fatalf("second SweepRetained(100) = %+v, want none", again)
	}
}

func TestAcquirePinsCatalog(t *testing.T) {
	c := newCertCatalog()
	readyEnabledCert(t, c, "e-exact", "t1", "api.example.com")
	readyEnabledCert(t, c, "e-wild", "t1", "*.example.com")
	pinned, err := c.Acquire("t1", "api.example.com")
	if err != nil {
		t.Fatalf("Acquire(t1, api.example.com) failed: %v", err)
	}
	if pinned.EntryID != "e-exact" || pinned.Kind != impl.MatchExact {
		t.Fatalf("pinned match = %+v, want exact e-exact", pinned)
	}
	if _, err := c.Supersede("e-exact", 100); err != nil {
		t.Fatalf("Supersede(e-exact) failed: %v", err)
	}
	if match := mustMatchCert(t, c, "t1", "api.example.com"); match.EntryID != "e-wild" {
		t.Fatalf("match after supersede = %+v, want wildcard e-wild", match)
	}
	next, err := c.Acquire("t1", "api.example.com")
	if err != nil {
		t.Fatalf("second Acquire failed: %v", err)
	}
	if next.EntryID != "e-wild" || next.Kind != impl.MatchWildcard {
		t.Fatalf("second pinned match = %+v, want wildcard e-wild", next)
	}
	if next.CatalogGeneration <= pinned.CatalogGeneration {
		t.Fatalf("catalog generation did not advance: %d then %d", pinned.CatalogGeneration, next.CatalogGeneration)
	}
	if pinned.EntryID != "e-exact" || pinned.Kind != impl.MatchExact {
		t.Fatalf("old pin changed = %+v, want exact e-exact", pinned)
	}
}

func TestConcurrentAcquireDeterministic(t *testing.T) {
	c := newCertCatalog()
	readyEnabledCert(t, c, "e-exact", "t1", "api.example.com")
	readyEnabledCert(t, c, "e-wild", "t1", "*.example.com")
	const workers = 16
	var wg sync.WaitGroup
	results := make([]impl.PinnedMatch, workers)
	errs := make([]error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			results[index], errs[index] = c.Acquire("t1", "api.example.com")
		}(i)
	}
	wg.Wait()
	for i := 0; i < workers; i++ {
		if errs[i] != nil {
			t.Fatalf("concurrent Acquire failed: %v", errs[i])
		}
		if results[i].EntryID != "e-exact" || results[i].Kind != impl.MatchExact {
			t.Fatalf("concurrent result %d = %+v, want exact e-exact", i, results[i])
		}
	}
}

func TestSnapshotRestoreKeepsCatalog(t *testing.T) {
	cfg := impl.CatalogConfig{MaxEntries: 8, MaxRetained: 2}
	c := impl.NewSniCertCatalog(cfg)
	readyEnabledCert(t, c, "e-exact", "t1", "api.example.com")
	readyEnabledCert(t, c, "e-wild", "t1", "*.example.com")
	if err := c.SetDefault("t1", "e-exact"); err != nil {
		t.Fatalf("SetDefault(t1, e-exact) failed: %v", err)
	}
	data, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewSniCertCatalog(cfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	exact := mustMatchCert(t, restored, "t1", "api.example.com")
	if exact.EntryID != "e-exact" || exact.Kind != impl.MatchExact {
		t.Fatalf("restored exact match = %+v, want e-exact", exact)
	}
	fallback := mustMatchCert(t, restored, "t1", "unmatched.example.net")
	if fallback.EntryID != "e-exact" || fallback.Kind != impl.MatchDefault {
		t.Fatalf("restored default match = %+v, want default e-exact", fallback)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot error = %v, want ErrBadSnapshot", err)
	}
	if exact := mustMatchCert(t, restored, "t1", "api.example.com"); exact.EntryID != "e-exact" {
		t.Fatalf("match after bad restore = %+v, want e-exact", exact)
	}
}

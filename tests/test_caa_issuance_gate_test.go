package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-net-16"
)

func newGate() *impl.CaaIssuanceGate {
	return impl.NewCaaIssuanceGate(impl.CaaGateConfig{
		MaxRecordsPerZone: 6,
		MaxDepth:          8,
		MaxVersions:       4,
	})
}

func caaRecord(tag, value string) impl.CaaRecord {
	return impl.CaaRecord{Tag: tag, Value: value}
}

func publish(t *testing.T, g *impl.CaaIssuanceGate, zone string, records ...impl.CaaRecord) impl.RecordVersion {
	t.Helper()
	version, err := g.PublishRecords(zone, records)
	if err != nil {
		t.Fatalf("PublishRecords(%q) failed: %v", zone, err)
	}
	return version
}

func evaluate(t *testing.T, g *impl.CaaIssuanceGate, domain, issuer string, wildcard bool) impl.IssuanceVerdict {
	t.Helper()
	verdict, err := g.Evaluate(domain, issuer, wildcard)
	if err != nil {
		t.Fatalf("Evaluate(%q, %q, %v) failed: %v", domain, issuer, wildcard, err)
	}
	return verdict
}

func TestConfigAndDomainNormalization(t *testing.T) {
	g := newGate()
	if got := g.Config(); got.MaxRecordsPerZone != 6 || got.MaxDepth != 8 || got.MaxVersions != 4 {
		t.Fatalf("Config() = %+v, want 6/8/4", got)
	}
	verdict := evaluate(t, g, "WWW.Example.COM.", "CA-A.Example.NET", false)
	if verdict.Domain != "www.example.com" {
		t.Fatalf("verdict domain = %q, want www.example.com", verdict.Domain)
	}
	if verdict.Issuer != "ca-a.example.net" {
		t.Fatalf("verdict issuer = %q, want ca-a.example.net", verdict.Issuer)
	}
	if verdict.Authorized || verdict.Reason != impl.ReasonNoRecord {
		t.Fatalf("empty gate verdict = %+v, want no_record", verdict)
	}
	if verdict.Level != -1 || verdict.TerminatedAt != "" || verdict.Version != 0 {
		t.Fatalf("empty gate verdict = %+v, want level -1 without termination", verdict)
	}
	if _, err := g.Evaluate("", "ca-a.example.net", false); !errors.Is(err, impl.ErrInvalidDomain) {
		t.Fatalf("blank domain error = %v, want ErrInvalidDomain", err)
	}
	if _, err := g.Evaluate("bad..example.com", "ca-a.example.net", false); !errors.Is(err, impl.ErrInvalidDomain) {
		t.Fatalf("empty label error = %v, want ErrInvalidDomain", err)
	}
	if _, err := g.Evaluate("*.example.com", "ca-a.example.net", true); !errors.Is(err, impl.ErrInvalidDomain) {
		t.Fatalf("literal wildcard label error = %v, want ErrInvalidDomain", err)
	}
	if _, err := g.Evaluate("example.com", "  ", false); !errors.Is(err, impl.ErrInvalidIssuer) {
		t.Fatalf("blank issuer error = %v, want ErrInvalidIssuer", err)
	}
}

func TestParseRecordTags(t *testing.T) {
	g := newGate()
	issue, err := g.ParseRecord("issue ca-a.example.net; account=1234")
	if err != nil {
		t.Fatalf("ParseRecord(issue) failed: %v", err)
	}
	if issue.Tag != impl.TagIssue || issue.Value != "ca-a.example.net" || issue.IssuerDomain != "ca-a.example.net" {
		t.Fatalf("parsed issue record = %+v", issue)
	}
	if len(issue.Parameters) != 1 || issue.Parameters[0] != "account=1234" {
		t.Fatalf("parsed parameters = %v, want [account=1234]", issue.Parameters)
	}
	deny, err := g.ParseRecord("issuewild ;")
	if err != nil {
		t.Fatalf("ParseRecord(deny) failed: %v", err)
	}
	if deny.Tag != impl.TagIssueWild || deny.IssuerDomain != "" {
		t.Fatalf("parsed deny record = %+v, want issuewild without issuer", deny)
	}
	iodef, err := g.ParseRecord("iodef mailto:sec@example.com")
	if err != nil {
		t.Fatalf("ParseRecord(iodef) failed: %v", err)
	}
	if iodef.Tag != impl.TagIodef || iodef.Value != "mailto:sec@example.com" {
		t.Fatalf("parsed iodef record = %+v", iodef)
	}
	unknown, err := g.ParseRecord("weird-tag some-value")
	if err != nil {
		t.Fatalf("ParseRecord(weird-tag) failed: %v", err)
	}
	if unknown.Tag != "weird-tag" || unknown.Value != "some-value" {
		t.Fatalf("parsed unknown record = %+v", unknown)
	}
	if _, err := g.ParseRecord("   "); !errors.Is(err, impl.ErrInvalidRecord) {
		t.Fatalf("blank record error = %v, want ErrInvalidRecord", err)
	}
}

func TestNoRecordsDenies(t *testing.T) {
	g := newGate()
	verdict := evaluate(t, g, "a.example.com", "ca-a.example.net", false)
	if verdict.Authorized {
		t.Fatalf("verdict = %+v, want denial", verdict)
	}
	if verdict.Reason != impl.ReasonNoRecord || verdict.Level != -1 || verdict.TerminatedAt != "" {
		t.Fatalf("verdict = %+v, want no_record without termination level", verdict)
	}
	if len(verdict.CheckedZones) != 3 {
		t.Fatalf("checked zones = %v, want three walked levels", verdict.CheckedZones)
	}
}

func TestSelfRecordsAuthorize(t *testing.T) {
	g := newGate()
	version := publish(t, g, "example.com", caaRecord(impl.TagIssue, "ca-a.example.net"))
	if version.Version != 1 || version.Zone != "example.com" || version.Count != 1 {
		t.Fatalf("publish receipt = %+v, want version 1 with one record", version)
	}
	if got := g.Version(); got != 1 {
		t.Fatalf("Version() = %d, want 1", got)
	}
	verdict := evaluate(t, g, "example.com", "ca-a.example.net", false)
	if !verdict.Authorized || verdict.Reason != impl.ReasonAuthorized {
		t.Fatalf("verdict = %+v, want authorized", verdict)
	}
	if verdict.TerminatedAt != "example.com" || verdict.Level != 0 || verdict.MatchedTag != impl.TagIssue {
		t.Fatalf("verdict = %+v, want termination at example.com level 0 with issue", verdict)
	}
	if verdict.Version != 1 {
		t.Fatalf("verdict version = %d, want 1", verdict.Version)
	}
	if len(verdict.CheckedZones) != 1 || verdict.CheckedZones[0] != "example.com" {
		t.Fatalf("checked zones = %v, want [example.com]", verdict.CheckedZones)
	}
}

func TestParentZoneAuthorizesChild(t *testing.T) {
	g := newGate()
	publish(t, g, "example.com", caaRecord(impl.TagIssue, "ca-a.example.net"))
	verdict := evaluate(t, g, "a.b.example.com", "ca-a.example.net", false)
	if !verdict.Authorized {
		t.Fatalf("verdict = %+v, want authorized by the parent zone", verdict)
	}
	if verdict.TerminatedAt != "example.com" || verdict.Level != 2 {
		t.Fatalf("verdict = %+v, want termination at example.com level 2", verdict)
	}
	want := []string{"a.b.example.com", "b.example.com", "example.com"}
	if len(verdict.CheckedZones) != len(want) {
		t.Fatalf("checked zones = %v, want %v", verdict.CheckedZones, want)
	}
	for i := range want {
		if verdict.CheckedZones[i] != want[i] {
			t.Fatalf("checked zones = %v, want %v", verdict.CheckedZones, want)
		}
	}
}

func TestFirstGroupTerminates(t *testing.T) {
	g := newGate()
	publish(t, g, "example.com", caaRecord(impl.TagIssue, "ca-a.example.net"))
	publish(t, g, "child.example.com", caaRecord(impl.TagIssue, "ca-b.example.net"))
	verdict := evaluate(t, g, "child.example.com", "ca-a.example.net", false)
	if verdict.Authorized {
		t.Fatalf("verdict = %+v, want denial at the child zone", verdict)
	}
	if verdict.Reason != impl.ReasonIssuerNotListed || verdict.TerminatedAt != "child.example.com" || verdict.Level != 0 {
		t.Fatalf("verdict = %+v, want issuer_not_listed at child zone level 0", verdict)
	}
	parentVerdict := evaluate(t, g, "child.example.com", "ca-b.example.net", false)
	if !parentVerdict.Authorized || parentVerdict.TerminatedAt != "child.example.com" {
		t.Fatalf("child issuer verdict = %+v, want authorized at child zone", parentVerdict)
	}
}

func TestDenyAllRecord(t *testing.T) {
	g := newGate()
	publish(t, g, "example.com", caaRecord(impl.TagIssue, ";"))
	verdict := evaluate(t, g, "a.example.com", "ca-a.example.net", false)
	if verdict.Authorized || verdict.Reason != impl.ReasonDenyRecord {
		t.Fatalf("verdict = %+v, want deny_record", verdict)
	}
	if verdict.TerminatedAt != "example.com" || verdict.Level != 1 {
		t.Fatalf("verdict = %+v, want termination at example.com level 1", verdict)
	}
}

func TestWildcardSeparateMatching(t *testing.T) {
	g := newGate()
	publish(t, g, "example.com", caaRecord(impl.TagIssueWild, "ca-a.example.net"))
	wildcardVerdict := evaluate(t, g, "example.com", "ca-a.example.net", true)
	if !wildcardVerdict.Authorized || wildcardVerdict.MatchedTag != impl.TagIssueWild {
		t.Fatalf("wildcard verdict = %+v, want authorized by issuewild", wildcardVerdict)
	}
	ordinaryVerdict := evaluate(t, g, "example.com", "ca-a.example.net", false)
	if ordinaryVerdict.Authorized {
		t.Fatalf("ordinary verdict = %+v, want denial when only issuewild exists", ordinaryVerdict)
	}
	if ordinaryVerdict.Reason != impl.ReasonNoRecord {
		t.Fatalf("ordinary verdict reason = %q, want no_record", ordinaryVerdict.Reason)
	}
}

func TestIodefOnlyContinuesUp(t *testing.T) {
	g := newGate()
	publish(t, g, "child.example.com", caaRecord(impl.TagIodef, "mailto:sec@example.com"))
	publish(t, g, "example.com", caaRecord(impl.TagIssue, "ca-a.example.net"))
	verdict := evaluate(t, g, "child.example.com", "ca-a.example.net", false)
	if !verdict.Authorized {
		t.Fatalf("verdict = %+v, want authorized by the parent zone", verdict)
	}
	if verdict.TerminatedAt != "example.com" || verdict.Level != 1 {
		t.Fatalf("verdict = %+v, want termination at example.com level 1", verdict)
	}
}

func TestZoneReplacementAndClearing(t *testing.T) {
	g := newGate()
	publish(t, g, "example.com", caaRecord(impl.TagIssue, "ca-a.example.net"))
	replacement := publish(t, g, "example.com", caaRecord(impl.TagIssue, "ca-b.example.net"))
	if replacement.Version != 2 {
		t.Fatalf("replacement version = %d, want 2", replacement.Version)
	}
	if old := evaluate(t, g, "example.com", "ca-a.example.net", false); old.Authorized {
		t.Fatalf("old issuer verdict = %+v, want denial after replacement", old)
	}
	if current := evaluate(t, g, "example.com", "ca-b.example.net", false); !current.Authorized {
		t.Fatalf("new issuer verdict = %+v, want authorized", current)
	}
	cleared, err := g.ClearZone("example.com")
	if err != nil {
		t.Fatalf("ClearZone failed: %v", err)
	}
	if cleared.Version != 3 || cleared.Count != 0 {
		t.Fatalf("clear receipt = %+v, want version 3 with zero records", cleared)
	}
	if _, ok := g.RecordsFor("example.com"); ok {
		t.Fatalf("RecordsFor(example.com) still returns a record set")
	}
	if got := len(g.Zones()); got != 0 {
		t.Fatalf("Zones() = %d, want 0", got)
	}
	if after := evaluate(t, g, "example.com", "ca-b.example.net", false); after.Authorized {
		t.Fatalf("verdict after clear = %+v, want no_record", after)
	}
}

func TestRecordsPerZoneLimit(t *testing.T) {
	g := impl.NewCaaIssuanceGate(impl.CaaGateConfig{MaxRecordsPerZone: 2, MaxDepth: 8, MaxVersions: 4})
	publish(t, g, "example.com",
		caaRecord(impl.TagIssue, "ca-a.example.net"),
		caaRecord(impl.TagIssue, "ca-b.example.net"),
	)
	if _, err := g.PublishRecords("example.com", []impl.CaaRecord{
		caaRecord(impl.TagIssue, "ca-a.example.net"),
		caaRecord(impl.TagIssue, "ca-b.example.net"),
		caaRecord(impl.TagIssue, "ca-c.example.net"),
	}); !errors.Is(err, impl.ErrRecordLimit) {
		t.Fatalf("over limit publish error = %v, want ErrRecordLimit", err)
	}
	records, ok := g.RecordsFor("example.com")
	if !ok || len(records) != 2 {
		t.Fatalf("RecordsFor(example.com) = %v, %v; want two records", records, ok)
	}
	if got := g.Version(); got != 1 {
		t.Fatalf("Version() = %d, want 1 after rejected publish", got)
	}
}

func TestDepthLimit(t *testing.T) {
	g := impl.NewCaaIssuanceGate(impl.CaaGateConfig{MaxRecordsPerZone: 6, MaxDepth: 3, MaxVersions: 4})
	if _, err := g.Evaluate("a.b.c.example.com", "ca-a.example.net", false); !errors.Is(err, impl.ErrDepthExceeded) {
		t.Fatalf("deep domain error = %v, want ErrDepthExceeded", err)
	}
	verdict := evaluate(t, g, "b.example.com", "ca-a.example.net", false)
	if verdict.Authorized || verdict.Reason != impl.ReasonNoRecord {
		t.Fatalf("shallow verdict = %+v, want no_record", verdict)
	}
}

func TestVersionPinningAndPruning(t *testing.T) {
	g := newGate()
	publish(t, g, "example.com", caaRecord(impl.TagIssue, "ca-a.example.net"))
	publish(t, g, "example.com", caaRecord(impl.TagIssue, "ca-b.example.net"))
	if current := evaluate(t, g, "example.com", "ca-a.example.net", false); current.Authorized {
		t.Fatalf("current verdict = %+v, want denial under the new record set", current)
	}
	pinned, err := g.EvaluateAt("example.com", "ca-a.example.net", false, 1)
	if err != nil {
		t.Fatalf("EvaluateAt(version 1) failed: %v", err)
	}
	if !pinned.Authorized || pinned.Version != 1 {
		t.Fatalf("pinned verdict = %+v, want authorized under version 1", pinned)
	}
	if _, err := g.EvaluateAt("example.com", "ca-a.example.net", false, 99); !errors.Is(err, impl.ErrVersionUnknown) {
		t.Fatalf("unknown version error = %v, want ErrVersionUnknown", err)
	}
	publish(t, g, "example.com", caaRecord(impl.TagIssue, "ca-c.example.net"))
	publish(t, g, "example.com", caaRecord(impl.TagIssue, "ca-d.example.net"))
	publish(t, g, "example.com", caaRecord(impl.TagIssue, "ca-e.example.net"))
	if _, err := g.EvaluateAt("example.com", "ca-a.example.net", false, 1); !errors.Is(err, impl.ErrVersionUnknown) {
		t.Fatalf("pruned version error = %v, want ErrVersionUnknown", err)
	}
	if _, err := g.EvaluateAt("example.com", "ca-b.example.net", false, 2); err != nil {
		t.Fatalf("retained version 2 failed: %v", err)
	}
}

func TestConcurrentPublishAtomic(t *testing.T) {
	g := newGate()
	const workers = 8
	versions := make([]uint64, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			receipt, err := g.PublishRecords(fmt.Sprintf("z%d.example.com", i), []impl.CaaRecord{
				caaRecord(impl.TagIssue, "ca-a.example.net"),
			})
			versions[i] = receipt.Version
			errs[i] = err
		}(i)
	}
	wg.Wait()
	seen := make(map[uint64]bool, workers)
	for i := 0; i < workers; i++ {
		if errs[i] != nil {
			t.Fatalf("worker %d error = %v", i, errs[i])
		}
		if versions[i] == 0 || versions[i] > workers {
			t.Fatalf("worker %d version = %d, want within 1..%d", i, versions[i], workers)
		}
		if seen[versions[i]] {
			t.Fatalf("worker %d reused version %d", i, versions[i])
		}
		seen[versions[i]] = true
	}
	if got := g.Version(); got != workers {
		t.Fatalf("Version() = %d, want %d", got, workers)
	}
	if got := len(g.Zones()); got != workers {
		t.Fatalf("Zones() = %d, want %d", got, workers)
	}
}

func TestSnapshotRestoreKeepsVersions(t *testing.T) {
	g := newGate()
	publish(t, g, "example.com", caaRecord(impl.TagIssue, "ca-a.example.net"))
	publish(t, g, "child.example.com", caaRecord(impl.TagIssueWild, "ca-b.example.net"))
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewCaaIssuanceGate(impl.CaaGateConfig{MaxRecordsPerZone: 1, MaxDepth: 2, MaxVersions: 1})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.Config(); got.MaxRecordsPerZone != 6 || got.MaxDepth != 8 || got.MaxVersions != 4 {
		t.Fatalf("restored Config() = %+v, want snapshot limits 6/8/4", got)
	}
	if got := restored.Version(); got != 2 {
		t.Fatalf("restored Version() = %d, want 2", got)
	}
	wildcardVerdict, err := restored.Evaluate("child.example.com", "ca-b.example.net", true)
	if err != nil {
		t.Fatalf("evaluation after restore failed: %v", err)
	}
	if !wildcardVerdict.Authorized || wildcardVerdict.Version != 2 {
		t.Fatalf("restored wildcard verdict = %+v, want authorized at version 2", wildcardVerdict)
	}
	pinned, err := restored.EvaluateAt("example.com", "ca-a.example.net", false, 1)
	if err != nil {
		t.Fatalf("pinned evaluation after restore failed: %v", err)
	}
	if !pinned.Authorized {
		t.Fatalf("pinned verdict = %+v, want authorized under restored version 1", pinned)
	}
	if err := restored.Restore([]byte("junk")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("broken snapshot error = %v, want ErrBadSnapshot", err)
	}
	if got := restored.Version(); got != 2 {
		t.Fatalf("Version() after rejected restore = %d, want 2", got)
	}
}

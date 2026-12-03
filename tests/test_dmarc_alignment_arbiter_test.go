package task

import (
	"errors"
	"reflect"
	"testing"

	impl "gsb/batch57-go-safety-net-17"
)

func newArbiter() *impl.DmarcAlignmentArbiter {
	return impl.NewDmarcAlignmentArbiter(impl.AlignmentConfig{
		MaxMessages:   8,
		MaxSignatures: 4,
		MaxPolicies:   8,
		MaxOrgDomains: 8,
	})
}

func beginMessage(t *testing.T, a *impl.DmarcAlignmentArbiter, messageID, fromDomain string) impl.MessageIdentity {
	t.Helper()
	msg, err := a.BeginMessage(messageID, fromDomain)
	if err != nil {
		t.Fatalf("BeginMessage(%q, %q) failed: %v", messageID, fromDomain, err)
	}
	return msg
}

func addSignature(t *testing.T, a *impl.DmarcAlignmentArbiter, messageID, signingDomain string) impl.SignatureRecord {
	t.Helper()
	sig, err := a.AddSignature(messageID, signingDomain)
	if err != nil {
		t.Fatalf("AddSignature(%q, %q) failed: %v", messageID, signingDomain, err)
	}
	return sig
}

func setPolicy(t *testing.T, a *impl.DmarcAlignmentArbiter, domain string, policy impl.PolicyRecord) impl.PolicyRecord {
	t.Helper()
	stored, err := a.SetPolicy(domain, policy)
	if err != nil {
		t.Fatalf("SetPolicy(%q) failed: %v", domain, err)
	}
	return stored
}

func registerOrg(t *testing.T, a *impl.DmarcAlignmentArbiter, orgDomain, domain string) {
	t.Helper()
	if err := a.RegisterOrgDomain(orgDomain, domain); err != nil {
		t.Fatalf("RegisterOrgDomain(%q, %q) failed: %v", orgDomain, domain, err)
	}
}

func evaluate(t *testing.T, a *impl.DmarcAlignmentArbiter, messageID string) impl.Verdict {
	t.Helper()
	verdict, err := a.Evaluate(messageID)
	if err != nil {
		t.Fatalf("Evaluate(%q) failed: %v", messageID, err)
	}
	return verdict
}

func TestBeginMessageValidation(t *testing.T) {
	a := newArbiter()
	if _, err := a.BeginMessage("  ", "a.example.com"); !errors.Is(err, impl.ErrInvalidMessage) {
		t.Fatalf("blank message error = %v, want ErrInvalidMessage", err)
	}
	if _, err := a.BeginMessage("m-1", "   "); !errors.Is(err, impl.ErrInvalidDomain) {
		t.Fatalf("blank from domain error = %v, want ErrInvalidDomain", err)
	}
	msg := beginMessage(t, a, "m-1", "A.Example.COM")
	if msg.FromDomain != "a.example.com" || msg.ID != "m-1" {
		t.Fatalf("message = %+v, want normalized from domain", msg)
	}
	if _, err := a.BeginMessage("m-1", "b.example.com"); !errors.Is(err, impl.ErrMessageExists) {
		t.Fatalf("duplicate message error = %v, want ErrMessageExists", err)
	}
	if _, err := a.Evaluate("m-missing"); !errors.Is(err, impl.ErrMessageNotFound) {
		t.Fatalf("unknown evaluate error = %v, want ErrMessageNotFound", err)
	}
	limited := impl.NewDmarcAlignmentArbiter(impl.AlignmentConfig{
		MaxMessages: 1, MaxSignatures: 4, MaxPolicies: 4, MaxOrgDomains: 4,
	})
	beginMessage(t, limited, "m-1", "a.example.com")
	if _, err := limited.BeginMessage("m-2", "b.example.com"); !errors.Is(err, impl.ErrMessageLimit) {
		t.Fatalf("message over limit error = %v, want ErrMessageLimit", err)
	}
}

func TestRegisterOrgDomain(t *testing.T) {
	a := newArbiter()
	if err := a.RegisterOrgDomain("  ", "a.example.com"); !errors.Is(err, impl.ErrInvalidDomain) {
		t.Fatalf("blank org error = %v, want ErrInvalidDomain", err)
	}
	if err := a.RegisterOrgDomain("example.com", " "); !errors.Is(err, impl.ErrInvalidDomain) {
		t.Fatalf("blank domain error = %v, want ErrInvalidDomain", err)
	}
	if err := a.RegisterOrgDomain("example.com", "example.com"); !errors.Is(err, impl.ErrInvalidOrgDomain) {
		t.Fatalf("self mapping error = %v, want ErrInvalidOrgDomain", err)
	}
	registerOrg(t, a, "Example.COM", "A.Example.COM")
	got, ok := a.OrgDomainOf("a.example.com")
	if !ok || got != "example.com" {
		t.Fatalf("OrgDomainOf = %q, %v; want example.com, true", got, ok)
	}
	if _, ok := a.OrgDomainOf("example.com"); ok {
		t.Fatalf("OrgDomainOf(org domain) reported found")
	}
	limited := impl.NewDmarcAlignmentArbiter(impl.AlignmentConfig{
		MaxMessages: 4, MaxSignatures: 4, MaxPolicies: 4, MaxOrgDomains: 1,
	})
	registerOrg(t, limited, "example.com", "a.example.com")
	if err := limited.RegisterOrgDomain("example.com", "b.example.com"); !errors.Is(err, impl.ErrOrgLimit) {
		t.Fatalf("org over limit error = %v, want ErrOrgLimit", err)
	}
}

func TestSetPolicyValidation(t *testing.T) {
	a := newArbiter()
	if _, err := a.SetPolicy("a.example.com", impl.PolicyRecord{Disposition: "drop", Alignment: impl.AlignmentStrict}); !errors.Is(err, impl.ErrInvalidPolicy) {
		t.Fatalf("bad disposition error = %v, want ErrInvalidPolicy", err)
	}
	if _, err := a.SetPolicy("a.example.com", impl.PolicyRecord{Disposition: impl.DispositionReject, Alignment: "loose"}); !errors.Is(err, impl.ErrInvalidPolicy) {
		t.Fatalf("bad alignment error = %v, want ErrInvalidPolicy", err)
	}
	if _, err := a.SetPolicy("a.example.com", impl.PolicyRecord{Disposition: impl.DispositionReject, Alignment: impl.AlignmentStrict, SamplePercent: 101}); !errors.Is(err, impl.ErrInvalidPolicy) {
		t.Fatalf("bad sample error = %v, want ErrInvalidPolicy", err)
	}
	stored := setPolicy(t, a, "A.Example.COM", impl.PolicyRecord{
		Disposition: impl.DispositionReject, Alignment: impl.AlignmentStrict, SamplePercent: 100,
	})
	if stored.Domain != "a.example.com" {
		t.Fatalf("stored policy domain = %q, want normalized", stored.Domain)
	}
	if got, ok := a.PolicyOf("a.example.com"); !ok || got.Disposition != impl.DispositionReject {
		t.Fatalf("PolicyOf = %+v, %v; want reject policy", got, ok)
	}
	limited := impl.NewDmarcAlignmentArbiter(impl.AlignmentConfig{
		MaxMessages: 4, MaxSignatures: 4, MaxPolicies: 1, MaxOrgDomains: 4,
	})
	setPolicy(t, limited, "a.example.com", impl.PolicyRecord{Disposition: impl.DispositionNone, Alignment: impl.AlignmentRelaxed})
	if _, err := limited.SetPolicy("b.example.com", impl.PolicyRecord{Disposition: impl.DispositionNone, Alignment: impl.AlignmentRelaxed}); !errors.Is(err, impl.ErrPolicyLimit) {
		t.Fatalf("policy over limit error = %v, want ErrPolicyLimit", err)
	}
}

func TestAddSignatureValidation(t *testing.T) {
	a := newArbiter()
	if _, err := a.AddSignature("m-1", "  "); !errors.Is(err, impl.ErrInvalidSignature) {
		t.Fatalf("blank signature error = %v, want ErrInvalidSignature", err)
	}
	if _, err := a.AddSignature("m-1", "a.example.com"); !errors.Is(err, impl.ErrMessageNotFound) {
		t.Fatalf("unknown message signature error = %v, want ErrMessageNotFound", err)
	}
	beginMessage(t, a, "m-1", "a.example.com")
	first := addSignature(t, a, "m-1", "A.Example.COM")
	second := addSignature(t, a, "m-1", "b.example.com")
	if first.Index != 0 || first.SigningDomain != "a.example.com" || !first.Participating {
		t.Fatalf("first signature = %+v, want index 0 participating", first)
	}
	if second.Index != 1 || second.SigningDomain != "b.example.com" || !second.Participating {
		t.Fatalf("second signature = %+v, want index 1 participating", second)
	}
	msg, ok := a.MessageOf("m-1")
	if !ok || len(msg.Signatures) != 2 {
		t.Fatalf("MessageOf = %+v, %v; want two signatures", msg, ok)
	}
}

func TestSignatureCapRecordsWithoutParticipation(t *testing.T) {
	a := impl.NewDmarcAlignmentArbiter(impl.AlignmentConfig{
		MaxMessages: 4, MaxSignatures: 2, MaxPolicies: 4, MaxOrgDomains: 4,
	})
	beginMessage(t, a, "m-1", "a.example.com")
	addSignature(t, a, "m-1", "a.example.com")
	addSignature(t, a, "m-1", "b.example.com")
	third := addSignature(t, a, "m-1", "a.example.com")
	if third.Participating {
		t.Fatalf("third signature = %+v, want not participating", third)
	}
	verdict := evaluate(t, a, "m-1")
	if len(verdict.Signatures) != 3 {
		t.Fatalf("signature verdicts = %d, want 3", len(verdict.Signatures))
	}
	if verdict.Signatures[2].Participating || verdict.Signatures[2].Reason != impl.AlignReasonSkipped {
		t.Fatalf("third verdict = %+v, want not compared", verdict.Signatures[2])
	}
}

func TestStrictExactMatchAligned(t *testing.T) {
	a := newArbiter()
	setPolicy(t, a, "a.example.com", impl.PolicyRecord{
		Disposition: impl.DispositionReject, Alignment: impl.AlignmentStrict, SamplePercent: 100,
	})
	beginMessage(t, a, "m-1", "a.example.com")
	addSignature(t, a, "m-1", "a.example.com")
	verdict := evaluate(t, a, "m-1")
	if !verdict.Aligned || verdict.AlignedDomain != "a.example.com" {
		t.Fatalf("verdict = %+v, want aligned on a.example.com", verdict)
	}
	if verdict.Disposition != impl.DispositionNone || verdict.Alignment != impl.AlignmentStrict {
		t.Fatalf("verdict = %+v, want none disposition under strict mode", verdict)
	}
	if verdict.PolicySource != impl.PolicySourceExact || verdict.AppliedPolicyDomain != "a.example.com" {
		t.Fatalf("verdict source = %q %q, want exact a.example.com", verdict.PolicySource, verdict.AppliedPolicyDomain)
	}
}

func TestStrictSubdomainMismatchRejected(t *testing.T) {
	a := newArbiter()
	registerOrg(t, a, "example.com", "a.example.com")
	registerOrg(t, a, "example.com", "b.example.com")
	setPolicy(t, a, "a.example.com", impl.PolicyRecord{
		Disposition: impl.DispositionReject, Alignment: impl.AlignmentStrict, SamplePercent: 100,
	})
	beginMessage(t, a, "m-1", "a.example.com")
	addSignature(t, a, "m-1", "b.example.com")
	verdict := evaluate(t, a, "m-1")
	if verdict.Aligned {
		t.Fatalf("verdict = %+v, want strict mismatch", verdict)
	}
	if verdict.Disposition != impl.DispositionReject {
		t.Fatalf("disposition = %q, want reject", verdict.Disposition)
	}
	if verdict.Signatures[0].Reason != impl.AlignReasonMismatch {
		t.Fatalf("signature verdict = %+v, want mismatch reason", verdict.Signatures[0])
	}
}

func TestRelaxedSameOrgAligned(t *testing.T) {
	a := newArbiter()
	registerOrg(t, a, "example.com", "a.example.com")
	registerOrg(t, a, "example.com", "b.example.com")
	setPolicy(t, a, "a.example.com", impl.PolicyRecord{
		Disposition: impl.DispositionQuarantine, Alignment: impl.AlignmentRelaxed, SamplePercent: 100,
	})
	beginMessage(t, a, "m-1", "a.example.com")
	addSignature(t, a, "m-1", "b.example.com")
	verdict := evaluate(t, a, "m-1")
	if !verdict.Aligned || verdict.AlignedDomain != "b.example.com" {
		t.Fatalf("verdict = %+v, want relaxed alignment", verdict)
	}
	if verdict.Disposition != impl.DispositionNone {
		t.Fatalf("disposition = %q, want none after alignment", verdict.Disposition)
	}
	if verdict.Signatures[0].Reason != impl.AlignReasonRelaxed {
		t.Fatalf("signature verdict = %+v, want relaxed reason", verdict.Signatures[0])
	}
}

func TestRelaxedDifferentOrgRejected(t *testing.T) {
	a := newArbiter()
	setPolicy(t, a, "a.example.com", impl.PolicyRecord{
		Disposition: impl.DispositionReject, Alignment: impl.AlignmentRelaxed, SamplePercent: 100,
	})
	beginMessage(t, a, "m-1", "a.example.com")
	addSignature(t, a, "m-1", "other.org")
	verdict := evaluate(t, a, "m-1")
	if verdict.Aligned {
		t.Fatalf("verdict = %+v, want different org rejected", verdict)
	}
	if verdict.Disposition != impl.DispositionReject {
		t.Fatalf("disposition = %q, want reject", verdict.Disposition)
	}
}

func TestPolicyParentFallback(t *testing.T) {
	a := newArbiter()
	registerOrg(t, a, "example.com", "a.example.com")
	setPolicy(t, a, "example.com", impl.PolicyRecord{
		Disposition: impl.DispositionQuarantine, Alignment: impl.AlignmentRelaxed, SamplePercent: 100,
	})
	beginMessage(t, a, "m-1", "a.example.com")
	addSignature(t, a, "m-1", "other.org")
	verdict := evaluate(t, a, "m-1")
	if verdict.PolicySource != impl.PolicySourceParent {
		t.Fatalf("policy source = %q, want parent", verdict.PolicySource)
	}
	if verdict.AppliedPolicyDomain != "example.com" {
		t.Fatalf("applied policy domain = %q, want example.com", verdict.AppliedPolicyDomain)
	}
	if verdict.Disposition != impl.DispositionQuarantine {
		t.Fatalf("disposition = %q, want quarantine", verdict.Disposition)
	}
}

func TestExactPolicyOverridesParent(t *testing.T) {
	a := newArbiter()
	registerOrg(t, a, "example.com", "a.example.com")
	setPolicy(t, a, "example.com", impl.PolicyRecord{
		Disposition: impl.DispositionReject, Alignment: impl.AlignmentRelaxed, SamplePercent: 100,
	})
	setPolicy(t, a, "a.example.com", impl.PolicyRecord{
		Disposition: impl.DispositionQuarantine, Alignment: impl.AlignmentRelaxed, SamplePercent: 100,
	})
	beginMessage(t, a, "m-1", "a.example.com")
	addSignature(t, a, "m-1", "other.org")
	verdict := evaluate(t, a, "m-1")
	if verdict.PolicySource != impl.PolicySourceExact || verdict.AppliedPolicyDomain != "a.example.com" {
		t.Fatalf("policy source = %q %q, want exact a.example.com", verdict.PolicySource, verdict.AppliedPolicyDomain)
	}
	if verdict.Disposition != impl.DispositionQuarantine {
		t.Fatalf("disposition = %q, want quarantine", verdict.Disposition)
	}
}

func TestNoPolicyMeansNoneDisposition(t *testing.T) {
	a := newArbiter()
	beginMessage(t, a, "m-1", "a.example.com")
	addSignature(t, a, "m-1", "a.example.com")
	verdict := evaluate(t, a, "m-1")
	if !verdict.Aligned {
		t.Fatalf("verdict = %+v, want aligned", verdict)
	}
	if verdict.PolicySource != impl.PolicySourceNone || verdict.AppliedPolicyDomain != "" {
		t.Fatalf("policy source = %q %q, want none", verdict.PolicySource, verdict.AppliedPolicyDomain)
	}
	if verdict.Disposition != impl.DispositionNone {
		t.Fatalf("disposition = %q, want none", verdict.Disposition)
	}
}

func TestVerdictOrderAndRepeatable(t *testing.T) {
	a := newArbiter()
	registerOrg(t, a, "example.com", "a.example.com")
	registerOrg(t, a, "example.com", "b.example.com")
	registerOrg(t, a, "example.com", "c.example.com")
	setPolicy(t, a, "a.example.com", impl.PolicyRecord{
		Disposition: impl.DispositionReject, Alignment: impl.AlignmentRelaxed, SamplePercent: 100,
	})
	beginMessage(t, a, "m-1", "a.example.com")
	addSignature(t, a, "m-1", "b.example.com")
	addSignature(t, a, "m-1", "c.example.com")
	first := evaluate(t, a, "m-1")
	if len(first.Signatures) != 2 {
		t.Fatalf("signature verdicts = %d, want 2", len(first.Signatures))
	}
	if first.Signatures[0].SigningDomain != "b.example.com" || first.Signatures[1].SigningDomain != "c.example.com" {
		t.Fatalf("verdict order = %+v, want registration order", first.Signatures)
	}
	if first.AlignedDomain != "b.example.com" {
		t.Fatalf("aligned domain = %q, want first aligned signature", first.AlignedDomain)
	}
	second := evaluate(t, a, "m-1")
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("repeated verdict differs: %+v vs %+v", first, second)
	}
}

func TestDomainsNormalized(t *testing.T) {
	a := newArbiter()
	setPolicy(t, a, "a.example.com", impl.PolicyRecord{
		Disposition: impl.DispositionReject, Alignment: impl.AlignmentStrict, SamplePercent: 100,
	})
	beginMessage(t, a, "m-1", "A.Example.COM")
	sig := addSignature(t, a, "m-1", "A.EXAMPLE.COM")
	if sig.SigningDomain != "a.example.com" {
		t.Fatalf("signature domain = %q, want normalized", sig.SigningDomain)
	}
	verdict := evaluate(t, a, "m-1")
	if !verdict.Aligned || verdict.FromDomain != "a.example.com" {
		t.Fatalf("verdict = %+v, want normalized aligned message", verdict)
	}
}

func TestSnapshotRestoreVerdict(t *testing.T) {
	a := newArbiter()
	setPolicy(t, a, "a.example.com", impl.PolicyRecord{
		Disposition: impl.DispositionReject, Alignment: impl.AlignmentStrict, SamplePercent: 100,
	})
	beginMessage(t, a, "m-1", "a.example.com")
	addSignature(t, a, "m-1", "a.example.com")
	before := evaluate(t, a, "m-1")
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newArbiter()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	after, ok := restored.VerdictOf("m-1")
	if !ok {
		t.Fatalf("VerdictOf(m-1) missing after restore")
	}
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("restored verdict = %+v, want %+v", after, before)
	}
	setPolicy(t, a, "b.example.com", impl.PolicyRecord{
		Disposition: impl.DispositionReject, Alignment: impl.AlignmentStrict, SamplePercent: 100,
	})
	if _, ok := restored.PolicyOf("b.example.com"); ok {
		t.Fatalf("restored arbiter saw policy added after snapshot")
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot error = %v, want ErrBadSnapshot", err)
	}
	if got, ok := restored.VerdictOf("m-1"); !ok || !reflect.DeepEqual(got, before) {
		t.Fatalf("verdict after bad restore = %+v, %v; want unchanged", got, ok)
	}
}

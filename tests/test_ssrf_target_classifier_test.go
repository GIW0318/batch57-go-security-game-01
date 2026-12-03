package task

import (
	"errors"
	"testing"

	impl "gsb/batch57-go-safety-net-05"
)

func newClassifier() *impl.SsrfTargetClassifier {
	return impl.NewSsrfTargetClassifier(impl.ClassifierConfig{MaxHops: 3})
}

func classify(t *testing.T, c *impl.SsrfTargetClassifier, rawURL string) impl.TargetSnapshot {
	t.Helper()
	target, err := c.Classify(rawURL)
	if err != nil {
		t.Fatalf("Classify(%q) failed: %v", rawURL, err)
	}
	return target
}

func TestClassifyPublicURL(t *testing.T) {
	c := newClassifier()
	target := classify(t, c, "https://Example.com/a/b?x=1")
	if target.Scheme != "https" || target.Host != "example.com" || target.Port != 443 {
		t.Fatalf("target = %+v, want https example.com:443", target)
	}
	if target.Authority != "example.com:443" || target.Class != impl.ClassPublic || target.Family != "name" {
		t.Fatalf("target = %+v, want public name with normalized authority", target)
	}
	if target := classify(t, c, "http://example.com"); target.Port != 80 || target.Authority != "example.com:80" {
		t.Fatalf("default port target = %+v, want port 80", target)
	}
	for _, raw := range []string{"ftp://example.com", "http://", "", "http://example.com:99999"} {
		if _, err := c.Classify(raw); !errors.Is(err, impl.ErrInvalidTarget) {
			t.Fatalf("Classify(%q) error = %v, want ErrInvalidTarget", raw, err)
		}
	}
}

func TestClassifyPrivateRanges(t *testing.T) {
	c := newClassifier()
	cases := map[string]string{
		"http://10.1.2.3/":         impl.ClassPrivate,
		"http://172.16.0.9/":       impl.ClassPrivate,
		"http://192.168.1.1/":      impl.ClassPrivate,
		"http://127.0.0.1/":        impl.ClassPrivate,
		"http://169.254.1.1/":      impl.ClassLinkLocal,
		"http://169.254.169.254/x": impl.ClassMetadata,
		"http://8.8.8.8/":          impl.ClassPublic,
		"http://localhost:8080/":   impl.ClassPrivate,
	}
	for raw, want := range cases {
		if got := classify(t, c, raw); got.Class != want {
			t.Fatalf("Classify(%q).Class = %q, want %q", raw, got.Class, want)
		}
	}
	target := classify(t, c, "http://localhost:8080/")
	if target.Family != "name" || target.Authority != "localhost:8080" {
		t.Fatalf("localhost target = %+v, want name localhost:8080", target)
	}
}

func TestClassifyDecimalIPv4(t *testing.T) {
	c := newClassifier()
	target := classify(t, c, "http://2130706433/")
	if target.Host != "127.0.0.1" || target.Class != impl.ClassPrivate {
		t.Fatalf("decimal target = %+v, want normalized 127.0.0.1 private", target)
	}
	if target.Family != "ipv4" || target.Authority != "127.0.0.1:80" {
		t.Fatalf("decimal target = %+v, want ipv4 authority 127.0.0.1:80", target)
	}
	target = classify(t, c, "http://3232235777/")
	if target.Host != "192.168.1.1" || target.Class != impl.ClassPrivate {
		t.Fatalf("second decimal target = %+v, want 192.168.1.1 private", target)
	}
}

func TestClassifyIPv6Targets(t *testing.T) {
	c := newClassifier()
	target := classify(t, c, "https://[::1]/")
	if target.Family != "ipv6" || target.Class != impl.ClassPrivate || target.Authority != "[::1]:443" {
		t.Fatalf("loopback target = %+v, want private ipv6 with bracketed authority", target)
	}
	if got := classify(t, c, "http://[fe80::1]/"); got.Class != impl.ClassLinkLocal {
		t.Fatalf("link local class = %q, want %q", got.Class, impl.ClassLinkLocal)
	}
	if got := classify(t, c, "http://[fd00:ec2::254]/"); got.Class != impl.ClassMetadata {
		t.Fatalf("metadata class = %q, want %q", got.Class, impl.ClassMetadata)
	}
}

func TestRegisterRequestRecordsFirstHop(t *testing.T) {
	c := newClassifier()
	decision, err := c.RegisterRequest("req-1", "https://api.example.com/v1", true)
	if err != nil {
		t.Fatalf("RegisterRequest failed: %v", err)
	}
	if decision.Hop != 0 || !decision.Allowed || decision.Credential != impl.CredentialSent || decision.Reason != "" {
		t.Fatalf("first decision = %+v, want allowed hop 0 with credentials sent", decision)
	}
	if decision.Target.Authority != "api.example.com:443" || decision.Target.Class != impl.ClassPublic {
		t.Fatalf("first target = %+v, want public api.example.com:443", decision.Target)
	}
	state, ok := c.RequestStateOf("req-1")
	if !ok {
		t.Fatalf("RequestStateOf(req-1) not found")
	}
	if state.State != impl.RequestOpen || state.Hops != 1 || state.PolicyVersion != 0 || !state.WithCredential {
		t.Fatalf("request state = %+v, want open with one hop and policy 0", state)
	}
	if target, ok := c.Target("req-1"); !ok || target.Authority != "api.example.com:443" {
		t.Fatalf("Target(req-1) = %+v, %v; want first target", target, ok)
	}
}

func TestRegisterValidationAndBlockedTarget(t *testing.T) {
	c := newClassifier()
	if _, err := c.RegisterRequest(" ", "https://api.example.com/", true); !errors.Is(err, impl.ErrInvalidTarget) {
		t.Fatalf("blank request id error = %v, want ErrInvalidTarget", err)
	}
	if _, err := c.RegisterRequest("req-1", " ", true); !errors.Is(err, impl.ErrInvalidTarget) {
		t.Fatalf("blank target error = %v, want ErrInvalidTarget", err)
	}
	if _, err := c.RegisterRequest("req-1", "https://api.example.com/", true); err != nil {
		t.Fatalf("RegisterRequest(req-1) failed: %v", err)
	}
	if _, err := c.RegisterRequest("req-1", "https://other.example.com/", true); !errors.Is(err, impl.ErrRequestExists) {
		t.Fatalf("duplicate request error = %v, want ErrRequestExists", err)
	}
	decision, err := c.RegisterRequest("req-2", "http://10.0.0.5/admin", true)
	if !errors.Is(err, impl.ErrTargetBlocked) {
		t.Fatalf("private target error = %v, want ErrTargetBlocked", err)
	}
	if decision.Allowed || decision.Reason != impl.ReasonClassPrivate || decision.Credential != impl.CredentialBlocked {
		t.Fatalf("private decision = %+v, want denied with class_private", decision)
	}
	state, ok := c.RequestStateOf("req-2")
	if !ok || state.State != impl.RequestClosed {
		t.Fatalf("blocked request state = %+v, %v; want closed", state, ok)
	}
}

func TestRequestWithoutCredentialNeverCarries(t *testing.T) {
	c := newClassifier()
	decision, err := c.RegisterRequest("req-1", "https://api.example.com/", false)
	if err != nil {
		t.Fatalf("RegisterRequest failed: %v", err)
	}
	if decision.Credential != impl.CredentialNone {
		t.Fatalf("first hop credential = %q, want none", decision.Credential)
	}
	decision, err = c.Redirect("req-1", "https://api.example.com/next")
	if err != nil {
		t.Fatalf("Redirect failed: %v", err)
	}
	if decision.Credential != impl.CredentialNone || !decision.Allowed {
		t.Fatalf("second hop decision = %+v, want allowed without credentials", decision)
	}
}

func TestRedirectSameAuthorityKeepsSnapshot(t *testing.T) {
	c := newClassifier()
	first, err := c.RegisterRequest("req-1", "http://a.example/one", true)
	if err != nil {
		t.Fatalf("RegisterRequest failed: %v", err)
	}
	second, err := c.Redirect("req-1", "http://A.EXAMPLE/two")
	if err != nil {
		t.Fatalf("Redirect failed: %v", err)
	}
	if second.Hop != 1 || !second.Allowed || second.Credential != impl.CredentialStripped {
		t.Fatalf("second decision = %+v, want allowed hop 1 with credentials stripped", second)
	}
	if second.Target != first.Target {
		t.Fatalf("second target = %+v, want reused snapshot %+v", second.Target, first.Target)
	}
	hops := c.Hops("req-1")
	if len(hops) != 2 || hops[0].Hop != 0 || hops[1].Hop != 1 {
		t.Fatalf("hops = %+v, want hop 0 then hop 1", hops)
	}
}

func TestRedirectToPrivateDenied(t *testing.T) {
	c := newClassifier()
	if _, err := c.RegisterRequest("req-1", "https://api.example.com/", true); err != nil {
		t.Fatalf("RegisterRequest failed: %v", err)
	}
	decision, err := c.Redirect("req-1", "http://10.0.0.5/internal")
	if !errors.Is(err, impl.ErrTargetBlocked) {
		t.Fatalf("private redirect error = %v, want ErrTargetBlocked", err)
	}
	if decision.Allowed || decision.Reason != impl.ReasonClassPrivate || decision.Credential != impl.CredentialBlocked {
		t.Fatalf("private redirect decision = %+v, want denied with class_private", decision)
	}
	if decision.Hop != 1 || decision.Target.Class != impl.ClassPrivate {
		t.Fatalf("private redirect = %+v, want hop 1 to private target", decision)
	}
	if state, _ := c.RequestStateOf("req-1"); state.State != impl.RequestClosed {
		t.Fatalf("request state = %q, want closed", state.State)
	}
}

func TestRedirectToLinkLocalAndMetadataDenied(t *testing.T) {
	c := newClassifier()
	if _, err := c.RegisterRequest("req-1", "https://api.example.com/", true); err != nil {
		t.Fatalf("RegisterRequest failed: %v", err)
	}
	linkLocal, err := c.Redirect("req-1", "http://169.254.10.10/")
	if !errors.Is(err, impl.ErrTargetBlocked) || linkLocal.Reason != impl.ReasonClassLinkLocal {
		t.Fatalf("link local redirect = %+v, %v; want class_link_local denial", linkLocal, err)
	}
	other := newClassifier()
	if _, err := other.RegisterRequest("req-2", "https://api.example.com/", true); err != nil {
		t.Fatalf("RegisterRequest failed: %v", err)
	}
	metadata, err := other.Redirect("req-2", "http://169.254.169.254/latest/meta-data")
	if !errors.Is(err, impl.ErrTargetBlocked) || metadata.Reason != impl.ReasonClassMetadata {
		t.Fatalf("metadata redirect = %+v, %v; want class_metadata denial", metadata, err)
	}
	if metadata.Target.Class != impl.ClassMetadata {
		t.Fatalf("metadata target class = %q, want %q", metadata.Target.Class, impl.ClassMetadata)
	}
}

func TestHopLimitClosesRequest(t *testing.T) {
	c := impl.NewSsrfTargetClassifier(impl.ClassifierConfig{MaxHops: 2})
	if _, err := c.RegisterRequest("req-1", "https://api.example.com/0", true); err != nil {
		t.Fatalf("RegisterRequest failed: %v", err)
	}
	if _, err := c.Redirect("req-1", "https://api.example.com/1"); err != nil {
		t.Fatalf("first redirect failed: %v", err)
	}
	if _, err := c.Redirect("req-1", "https://api.example.com/2"); err != nil {
		t.Fatalf("second redirect failed: %v", err)
	}
	decision, err := c.Redirect("req-1", "https://api.example.com/3")
	if !errors.Is(err, impl.ErrHopLimit) {
		t.Fatalf("third redirect error = %v, want ErrHopLimit", err)
	}
	if decision.Allowed || decision.Reason != impl.ReasonHopLimit || decision.Hop != 3 {
		t.Fatalf("hop limit decision = %+v, want denied hop 3 with hop_limit", decision)
	}
	if _, err := c.Redirect("req-1", "https://api.example.com/4"); !errors.Is(err, impl.ErrRequestClosed) {
		t.Fatalf("redirect after hop limit error = %v, want ErrRequestClosed", err)
	}
}

func TestClosedRequestRejectsRedirect(t *testing.T) {
	c := newClassifier()
	if _, err := c.RegisterRequest("req-1", "https://api.example.com/", true); err != nil {
		t.Fatalf("RegisterRequest failed: %v", err)
	}
	if _, err := c.Redirect("req-1", "http://192.168.0.10/"); !errors.Is(err, impl.ErrTargetBlocked) {
		t.Fatalf("private redirect error = %v, want ErrTargetBlocked", err)
	}
	if _, err := c.Redirect("req-1", "https://api.example.com/again"); !errors.Is(err, impl.ErrRequestClosed) {
		t.Fatalf("redirect after denial error = %v, want ErrRequestClosed", err)
	}
	hops := c.Hops("req-1")
	if len(hops) != 2 || hops[1].Allowed {
		t.Fatalf("hops = %+v, want two hops with last denied", hops)
	}
}

func TestHopsChainAndLastDecision(t *testing.T) {
	c := newClassifier()
	if _, err := c.RegisterRequest("req-1", "https://one.example/start", true); err != nil {
		t.Fatalf("RegisterRequest failed: %v", err)
	}
	if _, err := c.Redirect("req-1", "https://two.example/next"); err != nil {
		t.Fatalf("first redirect failed: %v", err)
	}
	last, err := c.Redirect("req-1", "https://three.example/end")
	if err != nil {
		t.Fatalf("second redirect failed: %v", err)
	}
	hops := c.Hops("req-1")
	if len(hops) != 3 {
		t.Fatalf("hops = %d, want 3", len(hops))
	}
	for i, hop := range hops {
		if hop.Hop != i || hop.RequestID != "req-1" {
			t.Fatalf("hop %d = %+v, want ordered decision for req-1", i, hop)
		}
	}
	if stored, ok := c.LastDecision("req-1"); !ok || stored.Hop != last.Hop {
		t.Fatalf("LastDecision before check = %+v, %v; want last hop", stored, ok)
	}
	stored, ok := c.LastDecision("req-1")
	if !ok || stored.Hop != last.Hop || stored.Target.Authority != "three.example:443" {
		t.Fatalf("LastDecision = %+v, %v; want last hop", stored, ok)
	}
	if got := c.Hops("req-missing"); got != nil {
		t.Fatalf("Hops(unknown) = %+v, want nil", got)
	}
}

func TestPolicyVersionOnlyAffectsNewRequests(t *testing.T) {
	c := newClassifier()
	if got := c.PolicyVersion(); got != 0 {
		t.Fatalf("initial policy version = %d, want 0", got)
	}
	if _, err := c.RegisterRequest("req-1", "https://api.example.com/", true); err != nil {
		t.Fatalf("RegisterRequest failed: %v", err)
	}
	c.SetPolicyVersion(3)
	if got := c.PolicyVersion(); got != 3 {
		t.Fatalf("policy version = %d, want 3", got)
	}
	if _, err := c.RegisterRequest("req-2", "https://api.example.com/", true); err != nil {
		t.Fatalf("second RegisterRequest failed: %v", err)
	}
	first, ok := c.RequestStateOf("req-1")
	if !ok || first.PolicyVersion != 0 {
		t.Fatalf("old request state = %+v, %v; want policy 0", first, ok)
	}
	second, ok := c.RequestStateOf("req-2")
	if !ok || second.PolicyVersion != 3 {
		t.Fatalf("new request state = %+v, %v; want policy 3", second, ok)
	}
	if got := c.Config(); got.MaxHops != 3 {
		t.Fatalf("Config() = %+v, want MaxHops 3", got)
	}
}

func TestSnapshotRestorePreservesRequests(t *testing.T) {
	c := newClassifier()
	if _, err := c.RegisterRequest("req-1", "https://api.example.com/start", true); err != nil {
		t.Fatalf("RegisterRequest failed: %v", err)
	}
	if _, err := c.Redirect("req-1", "https://two.example/next"); err != nil {
		t.Fatalf("Redirect failed: %v", err)
	}
	if _, err := c.RegisterRequest("req-2", "http://10.0.0.5/", false); !errors.Is(err, impl.ErrTargetBlocked) {
		t.Fatalf("blocked register error = %v, want ErrTargetBlocked", err)
	}
	data, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newClassifier()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	state, ok := restored.RequestStateOf("req-1")
	if !ok || state.State != impl.RequestOpen || state.Hops != 2 {
		t.Fatalf("restored request = %+v, %v; want open with two hops", state, ok)
	}
	hops := restored.Hops("req-1")
	if len(hops) != 2 || hops[1].Target.Authority != "two.example:443" {
		t.Fatalf("restored hops = %+v, want frozen second hop", hops)
	}
	if next, err := restored.Redirect("req-1", "https://three.example/end"); err != nil || next.Hop != 2 {
		t.Fatalf("redirect after restore = %+v, %v; want hop 2", next, err)
	}
	if closed, ok := restored.RequestStateOf("req-2"); !ok || closed.State != impl.RequestClosed {
		t.Fatalf("restored blocked request = %+v, %v; want closed", closed, ok)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := restored.RequestStateOf("req-1"); !ok {
		t.Fatalf("request lost after bad restore, want kept")
	}
}

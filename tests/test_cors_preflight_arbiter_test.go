package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-net-15"
)

const appOrigin = "https://app.example"

func newArbiter() *impl.CorsPreflightArbiter {
	return impl.NewCorsPreflightArbiter(impl.ArbiterConfig{
		MaxOrigins:          8,
		MaxMethodsPerOrigin: 5,
		MaxHeadersPerOrigin: 6,
		MaxCacheEntries:     4,
		MaxAgeCap:           60,
	})
}

func registerOrigin(t *testing.T, a *impl.CorsPreflightArbiter, origin string, wildcard bool) {
	t.Helper()
	if err := a.RegisterOrigin(origin, wildcard); err != nil {
		t.Fatalf("RegisterOrigin(%q, %v) failed: %v", origin, wildcard, err)
	}
}

func allowMethods(t *testing.T, a *impl.CorsPreflightArbiter, origin string, methods ...string) {
	t.Helper()
	if err := a.AllowMethods(origin, methods); err != nil {
		t.Fatalf("AllowMethods(%q) failed: %v", origin, err)
	}
}

func allowHeaders(t *testing.T, a *impl.CorsPreflightArbiter, origin string, names ...string) {
	t.Helper()
	if err := a.AllowHeaders(origin, names); err != nil {
		t.Fatalf("AllowHeaders(%q) failed: %v", origin, err)
	}
}

func setupAppOrigin(t *testing.T, a *impl.CorsPreflightArbiter) {
	t.Helper()
	registerOrigin(t, a, appOrigin, false)
	if err := a.DeclareMaxAge(appOrigin, 30); err != nil {
		t.Fatalf("DeclareMaxAge failed: %v", err)
	}
	allowMethods(t, a, appOrigin, "GET", "POST")
	allowHeaders(t, a, appOrigin, "x-token", "x-trace")
}

func evaluate(t *testing.T, a *impl.CorsPreflightArbiter, req impl.PreflightRequest) impl.PreflightDecision {
	t.Helper()
	decision, err := a.Evaluate(req)
	if err != nil {
		t.Fatalf("Evaluate(%+v) failed: %v", req, err)
	}
	return decision
}

func requirePolicy(t *testing.T, a *impl.CorsPreflightArbiter, origin string) impl.OriginRule {
	t.Helper()
	rule, ok := a.OriginPolicy(origin)
	if !ok {
		t.Fatalf("OriginPolicy(%q) not found", origin)
	}
	return rule
}

func TestRegisterOriginValidation(t *testing.T) {
	a := newArbiter()
	if err := a.RegisterOrigin("  ", false); !errors.Is(err, impl.ErrInvalidOrigin) {
		t.Fatalf("blank origin error = %v, want ErrInvalidOrigin", err)
	}
	if err := a.RegisterOrigin("*", false); !errors.Is(err, impl.ErrInvalidOrigin) {
		t.Fatalf("exact wildcard origin error = %v, want ErrInvalidOrigin", err)
	}
	if err := a.RegisterOrigin("https://x.example", true); !errors.Is(err, impl.ErrInvalidOrigin) {
		t.Fatalf("named wildcard origin error = %v, want ErrInvalidOrigin", err)
	}
	registerOrigin(t, a, appOrigin, false)
	if err := a.RegisterOrigin(appOrigin, false); !errors.Is(err, impl.ErrOriginExists) {
		t.Fatalf("duplicate origin error = %v, want ErrOriginExists", err)
	}
	registerOrigin(t, a, "*", true)
	if err := a.RegisterOrigin("*", true); !errors.Is(err, impl.ErrOriginExists) {
		t.Fatalf("duplicate wildcard error = %v, want ErrOriginExists", err)
	}
	rule := requirePolicy(t, a, appOrigin)
	if rule.Wildcard || rule.MaxAge != 0 || len(rule.Methods) != 0 {
		t.Fatalf("new exact rule = %+v, want non-wildcard with empty policy", rule)
	}
	if wildcard := requirePolicy(t, a, "*"); !wildcard.Wildcard {
		t.Fatalf("wildcard rule = %+v, want wildcard", wildcard)
	}
	if _, ok := a.OriginPolicy("https://missing.example"); ok {
		t.Fatalf("unknown origin policy reported present")
	}

	capped := impl.NewCorsPreflightArbiter(impl.ArbiterConfig{
		MaxOrigins: 1, MaxMethodsPerOrigin: 2, MaxHeadersPerOrigin: 2,
		MaxCacheEntries: 2, MaxAgeCap: 60,
	})
	registerOrigin(t, capped, appOrigin, false)
	if err := capped.RegisterOrigin("https://second.example", false); !errors.Is(err, impl.ErrOriginLimit) {
		t.Fatalf("origin over limit error = %v, want ErrOriginLimit", err)
	}
}

func TestMaxAgeDeclaration(t *testing.T) {
	a := newArbiter()
	if err := a.DeclareMaxAge("https://missing.example", 30); !errors.Is(err, impl.ErrOriginNotFound) {
		t.Fatalf("unknown origin max age error = %v, want ErrOriginNotFound", err)
	}
	registerOrigin(t, a, appOrigin, false)
	if err := a.DeclareMaxAge(appOrigin, 0); !errors.Is(err, impl.ErrMaxAgeRange) {
		t.Fatalf("zero max age error = %v, want ErrMaxAgeRange", err)
	}
	if err := a.DeclareMaxAge(appOrigin, -3); !errors.Is(err, impl.ErrMaxAgeRange) {
		t.Fatalf("negative max age error = %v, want ErrMaxAgeRange", err)
	}
	if err := a.DeclareMaxAge(appOrigin, 30); err != nil {
		t.Fatalf("DeclareMaxAge failed: %v", err)
	}
	if got := requirePolicy(t, a, appOrigin).MaxAge; got != 30 {
		t.Fatalf("declared max age = %d, want 30", got)
	}
	if err := a.DeclareMaxAge(appOrigin, 45); err != nil {
		t.Fatalf("second DeclareMaxAge failed: %v", err)
	}
	if got := requirePolicy(t, a, appOrigin).MaxAge; got != 45 {
		t.Fatalf("updated max age = %d, want 45", got)
	}
}

func TestMethodAllowList(t *testing.T) {
	a := newArbiter()
	if err := a.AllowMethods("https://missing.example", []string{"GET"}); !errors.Is(err, impl.ErrOriginNotFound) {
		t.Fatalf("unknown origin methods error = %v, want ErrOriginNotFound", err)
	}
	registerOrigin(t, a, appOrigin, false)
	if err := a.AllowMethods(appOrigin, []string{"get", " "}); !errors.Is(err, impl.ErrInvalidMethod) {
		t.Fatalf("blank method error = %v, want ErrInvalidMethod", err)
	}
	if err := a.AllowMethods(appOrigin, []string{"get", " GET ", "post"}); err != nil {
		t.Fatalf("AllowMethods failed: %v", err)
	}
	rule := requirePolicy(t, a, appOrigin)
	if len(rule.Methods) != 2 || rule.Methods[0] != "GET" || rule.Methods[1] != "POST" {
		t.Fatalf("methods = %v, want [GET POST]", rule.Methods)
	}
	if err := a.AllowMethods(appOrigin, []string{"PUT", "PATCH", "DELETE", "HEAD", "OPTIONS", "TRACE"}); !errors.Is(err, impl.ErrMethodBudget) {
		t.Fatalf("method over budget error = %v, want ErrMethodBudget", err)
	}
	if got := requirePolicy(t, a, appOrigin).Methods; len(got) != 2 {
		t.Fatalf("methods after budget error = %v, want unchanged", got)
	}
}

func TestHeaderAllowList(t *testing.T) {
	a := newArbiter()
	if err := a.AllowHeaders("https://missing.example", []string{"x-token"}); !errors.Is(err, impl.ErrOriginNotFound) {
		t.Fatalf("unknown origin headers error = %v, want ErrOriginNotFound", err)
	}
	registerOrigin(t, a, appOrigin, false)
	if err := a.AllowHeaders(appOrigin, []string{"x-token", ""}); !errors.Is(err, impl.ErrInvalidHeader) {
		t.Fatalf("blank header error = %v, want ErrInvalidHeader", err)
	}
	if err := a.AllowHeaders(appOrigin, []string{"x-token", " X-Token ", "x-trace"}); err != nil {
		t.Fatalf("AllowHeaders failed: %v", err)
	}
	rule := requirePolicy(t, a, appOrigin)
	if len(rule.HeaderNames) != 2 || rule.HeaderNames[0] != "x-token" || rule.HeaderNames[1] != "x-trace" {
		t.Fatalf("headers = %v, want [x-token x-trace]", rule.HeaderNames)
	}
	if err := a.AllowHeaders(appOrigin, []string{"a", "b", "c", "d", "e", "f", "g"}); !errors.Is(err, impl.ErrHeaderBudget) {
		t.Fatalf("header over budget error = %v, want ErrHeaderBudget", err)
	}
	if got := requirePolicy(t, a, appOrigin).HeaderNames; len(got) != 2 {
		t.Fatalf("headers after budget error = %v, want unchanged", got)
	}
}

func TestAllowExactOrigin(t *testing.T) {
	a := newArbiter()
	setupAppOrigin(t, a)

	decision := evaluate(t, a, impl.PreflightRequest{
		Origin:      appOrigin,
		Method:      "get",
		HeaderNames: []string{"X-Token"},
	})
	if decision.Verdict != impl.VerdictAllow || decision.ReasonCode != impl.ReasonOK {
		t.Fatalf("decision = %+v, want allow ok", decision)
	}
	if decision.MatchedRule != "origin:"+appOrigin {
		t.Fatalf("matched rule = %q, want origin:%s", decision.MatchedRule, appOrigin)
	}
	if decision.MaxAge != 30 {
		t.Fatalf("decision max age = %d, want 30", decision.MaxAge)
	}
	if decision.Cached {
		t.Fatalf("first decision marked cached")
	}
	if len(decision.EffectiveHeaders) != 1 || decision.EffectiveHeaders[0] != "x-token" {
		t.Fatalf("effective headers = %v, want [x-token]", decision.EffectiveHeaders)
	}
	if len(decision.DisallowedHeaders) != 0 {
		t.Fatalf("disallowed headers = %v, want none", decision.DisallowedHeaders)
	}
	if decision.CacheKey == "" {
		t.Fatalf("decision cache key is empty")
	}
	if got := a.CacheEntries(); got != 1 {
		t.Fatalf("cache entries = %d, want 1", got)
	}
}

func TestCacheHitSecondEvaluate(t *testing.T) {
	a := newArbiter()
	setupAppOrigin(t, a)
	req := impl.PreflightRequest{Origin: appOrigin, Method: "GET"}
	first := evaluate(t, a, req)
	second := evaluate(t, a, req)
	if first.Cached {
		t.Fatalf("first evaluation marked cached")
	}
	if !second.Cached {
		t.Fatalf("second evaluation = %+v, want cached", second)
	}
	if second.Verdict != impl.VerdictAllow || second.MaxAge != 30 {
		t.Fatalf("cached decision = %+v, want allow with max age 30", second)
	}
	if got := a.CacheEntries(); got != 1 {
		t.Fatalf("cache entries = %d, want 1", got)
	}
}

func TestCacheKeyComposition(t *testing.T) {
	a := newArbiter()
	setupAppOrigin(t, a)
	if err := a.SetCredentialAllowed(appOrigin, true); err != nil {
		t.Fatalf("SetCredentialAllowed failed: %v", err)
	}

	first := evaluate(t, a, impl.PreflightRequest{Origin: appOrigin, Method: "GET", HeaderNames: []string{"x-token"}})
	second := evaluate(t, a, impl.PreflightRequest{Origin: appOrigin, Method: "GET", HeaderNames: []string{"x-token", "x-trace"}})
	third := evaluate(t, a, impl.PreflightRequest{Origin: appOrigin, Method: "GET", HeaderNames: []string{"x-token"}, CredentialMode: true})

	if first.Cached || second.Cached || third.Cached {
		t.Fatalf("distinct requests reused a cache entry: %+v %+v %+v", first, second, third)
	}
	if third.Verdict != impl.VerdictAllow {
		t.Fatalf("credentialed decision = %+v, want allow", third)
	}
	if got := a.CacheEntries(); got != 3 {
		t.Fatalf("cache entries = %d, want 3", got)
	}
	if _, ok := a.Lookup(impl.PreflightRequest{Origin: appOrigin, Method: "GET", HeaderNames: []string{"x-token"}}); !ok {
		t.Fatalf("lookup without credentials missed")
	}
	if _, ok := a.Lookup(impl.PreflightRequest{Origin: appOrigin, Method: "GET", HeaderNames: []string{"x-token", "x-trace"}}); !ok {
		t.Fatalf("lookup with two headers missed")
	}
	if _, ok := a.Lookup(impl.PreflightRequest{Origin: appOrigin, Method: "GET", HeaderNames: []string{"x-token"}, CredentialMode: true}); !ok {
		t.Fatalf("lookup with credentials missed")
	}
}

func TestWildcardWithCredentialsDenied(t *testing.T) {
	a := newArbiter()
	registerOrigin(t, a, "*", true)
	if err := a.DeclareMaxAge("*", 20); err != nil {
		t.Fatalf("DeclareMaxAge wildcard failed: %v", err)
	}
	allowMethods(t, a, "*", "GET")
	allowHeaders(t, a, "*", "x-token")

	denied := evaluate(t, a, impl.PreflightRequest{Origin: "https://other.example", Method: "GET", CredentialMode: true})
	if denied.Verdict != impl.VerdictDeny || denied.ReasonCode != impl.ReasonWildcardCredentials {
		t.Fatalf("wildcard credentialed decision = %+v, want wildcard_with_credentials denial", denied)
	}
	if denied.MatchedRule != "origin:*" {
		t.Fatalf("wildcard matched rule = %q, want origin:*", denied.MatchedRule)
	}
	if got := a.CacheEntries(); got != 0 {
		t.Fatalf("cache entries after denial = %d, want 0", got)
	}

	allowed := evaluate(t, a, impl.PreflightRequest{Origin: "https://other.example", Method: "GET"})
	if allowed.Verdict != impl.VerdictAllow || allowed.MaxAge != 20 {
		t.Fatalf("wildcard anonymous decision = %+v, want allow with max age 20", allowed)
	}
	if got := a.CacheEntries(); got != 1 {
		t.Fatalf("cache entries after allow = %d, want 1", got)
	}
}

func TestCredentialsStrippedVerdict(t *testing.T) {
	a := newArbiter()
	setupAppOrigin(t, a)
	req := impl.PreflightRequest{Origin: appOrigin, Method: "GET", CredentialMode: true}

	decision := evaluate(t, a, req)
	if decision.Verdict != impl.VerdictAllowWithoutCredentials || decision.ReasonCode != impl.ReasonCredentialsStripped {
		t.Fatalf("credentialed decision = %+v, want allow_without_credentials", decision)
	}
	if cached := evaluate(t, a, req); !cached.Cached || cached.Verdict != impl.VerdictAllowWithoutCredentials {
		t.Fatalf("second credentialed decision = %+v, want cached allow_without_credentials", cached)
	}
	if err := a.SetCredentialAllowed(appOrigin, true); err != nil {
		t.Fatalf("SetCredentialAllowed failed: %v", err)
	}
	if got := a.CacheEntries(); got != 0 {
		t.Fatalf("cache entries after policy change = %d, want 0", got)
	}
	upgraded := evaluate(t, a, req)
	if upgraded.Verdict != impl.VerdictAllow {
		t.Fatalf("decision after credential policy change = %+v, want allow", upgraded)
	}
}

func TestMethodNotAllowedDenied(t *testing.T) {
	a := newArbiter()
	setupAppOrigin(t, a)

	decision := evaluate(t, a, impl.PreflightRequest{Origin: appOrigin, Method: "patch"})
	if decision.Verdict != impl.VerdictDeny || decision.ReasonCode != impl.ReasonMethodNotAllowed {
		t.Fatalf("disallowed method decision = %+v, want method_not_allowed denial", decision)
	}
	if got := a.CacheEntries(); got != 0 {
		t.Fatalf("cache entries after method denial = %d, want 0", got)
	}
	if _, ok := a.Lookup(impl.PreflightRequest{Origin: appOrigin, Method: "patch"}); ok {
		t.Fatalf("denied method found in cache")
	}
}

func TestHeaderNotAllowedDenied(t *testing.T) {
	a := newArbiter()
	setupAppOrigin(t, a)

	decision := evaluate(t, a, impl.PreflightRequest{
		Origin:      appOrigin,
		Method:      "GET",
		HeaderNames: []string{"x-token", "X-Evil", "x-bad"},
	})
	if decision.Verdict != impl.VerdictDeny || decision.ReasonCode != impl.ReasonHeaderNotAllowed {
		t.Fatalf("disallowed header decision = %+v, want header_not_allowed denial", decision)
	}
	if len(decision.DisallowedHeaders) != 2 || decision.DisallowedHeaders[0] != "x-bad" || decision.DisallowedHeaders[1] != "x-evil" {
		t.Fatalf("disallowed headers = %v, want [x-bad x-evil]", decision.DisallowedHeaders)
	}
	if got := a.CacheEntries(); got != 0 {
		t.Fatalf("cache entries after header denial = %d, want 0", got)
	}
}

func TestCacheExpiryAndPurge(t *testing.T) {
	a := newArbiter()
	setupAppOrigin(t, a)
	req := impl.PreflightRequest{Origin: appOrigin, Method: "GET"}
	evaluate(t, a, req)

	a.Advance(29)
	if decision := evaluate(t, a, req); !decision.Cached {
		t.Fatalf("decision before expiry = %+v, want cached", decision)
	}
	a.Advance(2)
	if got := a.PurgeExpired(); got != 1 {
		t.Fatalf("PurgeExpired = %d, want 1", got)
	}
	if got := a.CacheEntries(); got != 0 {
		t.Fatalf("cache entries after purge = %d, want 0", got)
	}
	if _, ok := a.Lookup(req); ok {
		t.Fatalf("expired decision found in cache")
	}
}

func TestLRUEviction(t *testing.T) {
	a := impl.NewCorsPreflightArbiter(impl.ArbiterConfig{
		MaxOrigins: 4, MaxMethodsPerOrigin: 4, MaxHeadersPerOrigin: 4,
		MaxCacheEntries: 2, MaxAgeCap: 60,
	})
	registerOrigin(t, a, appOrigin, false)
	if err := a.DeclareMaxAge(appOrigin, 30); err != nil {
		t.Fatalf("DeclareMaxAge failed: %v", err)
	}
	allowMethods(t, a, appOrigin, "GET", "POST", "PUT")

	evaluate(t, a, impl.PreflightRequest{Origin: appOrigin, Method: "GET"})
	a.Advance(1)
	evaluate(t, a, impl.PreflightRequest{Origin: appOrigin, Method: "POST"})
	a.Advance(1)
	if _, ok := a.Lookup(impl.PreflightRequest{Origin: appOrigin, Method: "GET"}); !ok {
		t.Fatalf("GET lookup missed before eviction")
	}
	a.Advance(1)
	evaluate(t, a, impl.PreflightRequest{Origin: appOrigin, Method: "PUT"})

	if got := a.CacheEntries(); got != 2 {
		t.Fatalf("cache entries = %d, want 2", got)
	}
	if _, ok := a.Lookup(impl.PreflightRequest{Origin: appOrigin, Method: "POST"}); ok {
		t.Fatalf("least recently used POST survived eviction")
	}
	if _, ok := a.Lookup(impl.PreflightRequest{Origin: appOrigin, Method: "GET"}); !ok {
		t.Fatalf("recently used GET was evicted")
	}
	if _, ok := a.Lookup(impl.PreflightRequest{Origin: appOrigin, Method: "PUT"}); !ok {
		t.Fatalf("new PUT was evicted")
	}
}

func TestConcurrentEvaluateBoundedCache(t *testing.T) {
	a := impl.NewCorsPreflightArbiter(impl.ArbiterConfig{
		MaxOrigins: 4, MaxMethodsPerOrigin: 30, MaxHeadersPerOrigin: 4,
		MaxCacheEntries: 5, MaxAgeCap: 60,
	})
	registerOrigin(t, a, appOrigin, false)
	if err := a.DeclareMaxAge(appOrigin, 30); err != nil {
		t.Fatalf("DeclareMaxAge failed: %v", err)
	}
	methods := make([]string, 20)
	for i := range methods {
		methods[i] = "M" + string(rune('A'+i))
	}
	allowMethods(t, a, appOrigin, methods...)

	var wg sync.WaitGroup
	errs := make(chan error, len(methods))
	verdicts := make(chan string, len(methods))
	for _, method := range methods {
		wg.Add(1)
		go func(m string) {
			defer wg.Done()
			decision, err := a.Evaluate(impl.PreflightRequest{Origin: appOrigin, Method: m})
			errs <- err
			verdicts <- decision.Verdict
		}(method)
	}
	wg.Wait()
	close(errs)
	close(verdicts)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent Evaluate failed: %v", err)
		}
	}
	for verdict := range verdicts {
		if verdict != impl.VerdictAllow {
			t.Fatalf("concurrent verdict = %q, want allow", verdict)
		}
	}
	if got := a.CacheEntries(); got != 5 {
		t.Fatalf("cache entries = %d, want 5", got)
	}
}

func TestSnapshotRestore(t *testing.T) {
	a := newArbiter()
	setupAppOrigin(t, a)
	req := impl.PreflightRequest{Origin: appOrigin, Method: "GET", HeaderNames: []string{"x-token"}}
	evaluate(t, a, req)
	a.Advance(5)

	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newArbiter()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.CacheEntries(); got != 1 {
		t.Fatalf("restored cache entries = %d, want 1", got)
	}
	decision, ok := restored.Lookup(req)
	if !ok || !decision.Cached || decision.Verdict != impl.VerdictAllow {
		t.Fatalf("restored lookup = %+v, %v; want cached allow", decision, ok)
	}
	if got := requirePolicy(t, restored, appOrigin).MaxAge; got != 30 {
		t.Fatalf("restored origin max age = %d, want 30", got)
	}
	denied := evaluate(t, restored, impl.PreflightRequest{Origin: "https://unknown.example", Method: "GET"})
	if denied.Verdict != impl.VerdictDeny || denied.ReasonCode != impl.ReasonOriginNotRegistered {
		t.Fatalf("unknown origin decision = %+v, want origin_not_registered", denied)
	}

	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad restore error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := restored.Lookup(req); !ok {
		t.Fatalf("cache lost after bad restore")
	}
}

package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch57-go-safety-auth-30"
)

var registryNow = time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)

func newRegistry(t *testing.T) *impl.ClientRegistrationRegistry {
	t.Helper()
	r := impl.NewClientRegistrationRegistry(impl.RegistryConfig{
		MaxClientsPerTenant: 3,
		MaxRedirectURIs:     3,
		MaxGenerations:      3,
	})
	r.SetNow(registryNow)
	return r
}

func validMetadata() impl.ClientMetadata {
	return impl.ClientMetadata{
		ClientName:   "billing-sync",
		RedirectURIs: []string{"https://app.example.com/callback"},
		GrantTypes:   []string{impl.GrantAuthorizationCode, impl.GrantClientCredentials},
		AuthMethods:  []string{impl.AuthSecretBasic},
	}
}

func registerClient(t *testing.T, r *impl.ClientRegistrationRegistry, tenantID, clientID string) impl.ClientRegistration {
	t.Helper()
	rec, err := r.Register(tenantID, clientID, validMetadata())
	if err != nil {
		t.Fatalf("Register(%q, %q) failed: %v", tenantID, clientID, err)
	}
	return rec
}

func activateClient(t *testing.T, r *impl.ClientRegistrationRegistry, clientID string) impl.Activation {
	t.Helper()
	act, err := r.Activate(clientID)
	if err != nil {
		t.Fatalf("Activate(%q) failed: %v", clientID, err)
	}
	return act
}

func disableClient(t *testing.T, r *impl.ClientRegistrationRegistry, clientID string) impl.ClientRegistration {
	t.Helper()
	rec, err := r.Disable(clientID)
	if err != nil {
		t.Fatalf("Disable(%q) failed: %v", clientID, err)
	}
	return rec
}

func statusOf(t *testing.T, r *impl.ClientRegistrationRegistry, clientID string) impl.ClientRegistration {
	t.Helper()
	rec, ok := r.StatusOf(clientID)
	if !ok {
		t.Fatalf("StatusOf(%q) not found", clientID)
	}
	return rec
}

func hasProblem(report impl.MetadataReport, code string) bool {
	for _, problem := range report.Problems {
		if problem == code {
			return true
		}
	}
	return false
}

func TestRegisterValidatesIdentifiers(t *testing.T) {
	r := newRegistry(t)
	if _, err := r.Register("  ", "client-1", validMetadata()); !errors.Is(err, impl.ErrInvalidTenant) {
		t.Fatalf("blank tenant error = %v, want ErrInvalidTenant", err)
	}
	if _, err := r.Register("tenant-1", " ", validMetadata()); !errors.Is(err, impl.ErrInvalidClient) {
		t.Fatalf("blank client error = %v, want ErrInvalidClient", err)
	}
	bad := validMetadata()
	bad.ClientName = "  "
	if _, err := r.Register("tenant-1", "client-1", bad); !errors.Is(err, impl.ErrInvalidMetadata) {
		t.Fatalf("bad metadata error = %v, want ErrInvalidMetadata", err)
	}
	rec := registerClient(t, r, "tenant-1", "client-1")
	if rec.ClientID != "client-1" || rec.TenantID != "tenant-1" {
		t.Fatalf("registered record = %+v, want tenant and client identifiers kept", rec)
	}
}

func TestCheckMetadataReportsProblems(t *testing.T) {
	r := newRegistry(t)
	blankName := validMetadata()
	blankName.ClientName = ""
	if report := r.CheckMetadata(blankName); report.Valid || !hasProblem(report, impl.ProblemNameRequired) {
		t.Fatalf("blank name report = %+v, want client_name_required", report)
	}
	noRedirect := validMetadata()
	noRedirect.RedirectURIs = nil
	if report := r.CheckMetadata(noRedirect); report.Valid || !hasProblem(report, impl.ProblemRedirectRequired) {
		t.Fatalf("no redirect report = %+v, want redirect_uri_required", report)
	}
	insecure := validMetadata()
	insecure.RedirectURIs = []string{"http://app.example.com/callback"}
	if report := r.CheckMetadata(insecure); report.Valid || !hasProblem(report, impl.ProblemRedirectInsecure) {
		t.Fatalf("insecure redirect report = %+v, want redirect_uri_insecure", report)
	}
	tooMany := validMetadata()
	tooMany.RedirectURIs = []string{"https://a.example.com/cb", "https://b.example.com/cb", "https://c.example.com/cb", "https://d.example.com/cb"}
	if report := r.CheckMetadata(tooMany); report.Valid || !hasProblem(report, impl.ProblemRedirectLimit) {
		t.Fatalf("redirect limit report = %+v, want redirect_uri_limit", report)
	}
	badGrant := validMetadata()
	badGrant.GrantTypes = []string{"password"}
	if report := r.CheckMetadata(badGrant); report.Valid || !hasProblem(report, impl.ProblemGrantUnknown) {
		t.Fatalf("bad grant report = %+v, want grant_type_unknown", report)
	}
	badAuth := validMetadata()
	badAuth.AuthMethods = []string{"mtls"}
	if report := r.CheckMetadata(badAuth); report.Valid || !hasProblem(report, impl.ProblemAuthUnknown) {
		t.Fatalf("bad auth report = %+v, want auth_method_unknown", report)
	}
	valid := r.CheckMetadata(validMetadata())
	if !valid.Valid || len(valid.Problems) != 0 {
		t.Fatalf("valid report = %+v, want valid without problems", valid)
	}
}

func TestRegisterCreatesPendingRecord(t *testing.T) {
	r := newRegistry(t)
	rec := registerClient(t, r, "tenant-1", "client-1")
	if rec.State != impl.ClientPending || rec.Generation != 0 {
		t.Fatalf("new record = %+v, want pending generation 0", rec)
	}
	if rec.SecretDigest != "" {
		t.Fatalf("new record digest = %q, want empty before activation", rec.SecretDigest)
	}
	if !rec.CreatedAt.Equal(registryNow) {
		t.Fatalf("created at = %v, want %v", rec.CreatedAt, registryNow)
	}
	stored := statusOf(t, r, "client-1")
	if stored.State != impl.ClientPending || stored.TenantID != "tenant-1" {
		t.Fatalf("stored record = %+v, want pending in tenant-1", stored)
	}
	clients := r.TenantClients("tenant-1")
	if len(clients) != 1 || clients[0].ClientID != "client-1" {
		t.Fatalf("tenant clients = %+v, want one client", clients)
	}
	if got := r.TenantClients("tenant-other"); len(got) != 0 {
		t.Fatalf("other tenant clients = %+v, want none", got)
	}
}

func TestActivateIssuesSecretOnce(t *testing.T) {
	r := newRegistry(t)
	registerClient(t, r, "tenant-1", "client-1")
	act := activateClient(t, r, "client-1")
	if act.Secret == "" || act.SecretDigest == "" {
		t.Fatalf("activation = %+v, want secret and digest", act)
	}
	if act.Secret == act.SecretDigest {
		t.Fatalf("activation secret equals its digest")
	}
	if act.Generation != 1 || !act.IssuedAt.Equal(registryNow) {
		t.Fatalf("activation = %+v, want generation 1 at logical clock", act)
	}
	stored := statusOf(t, r, "client-1")
	if stored.State != impl.ClientActive || stored.Generation != 1 {
		t.Fatalf("activated record = %+v, want active generation 1", stored)
	}
	if _, err := r.Activate("client-1"); !errors.Is(err, impl.ErrClientState) {
		t.Fatalf("second activation error = %v, want ErrClientState", err)
	}
}

func TestActivateRejectsNonPending(t *testing.T) {
	r := newRegistry(t)
	if _, err := r.Activate("missing"); !errors.Is(err, impl.ErrClientNotFound) {
		t.Fatalf("activate missing error = %v, want ErrClientNotFound", err)
	}
	registerClient(t, r, "tenant-1", "client-1")
	activateClient(t, r, "client-1")
	disableClient(t, r, "client-1")
	if _, err := r.Activate("client-1"); !errors.Is(err, impl.ErrClientState) {
		t.Fatalf("activate disabled error = %v, want ErrClientState", err)
	}
}

func TestAuthenticateActiveClient(t *testing.T) {
	r := newRegistry(t)
	registerClient(t, r, "tenant-1", "client-1")
	act := activateClient(t, r, "client-1")
	session, err := r.Authenticate("client-1", act.Secret)
	if err != nil {
		t.Fatalf("Authenticate failed: %v", err)
	}
	if session.ClientID != "client-1" || session.TenantID != "tenant-1" || session.Generation != 1 {
		t.Fatalf("session = %+v, want active generation 1", session)
	}
	if _, err := r.Authenticate("client-1", "wrong-secret"); !errors.Is(err, impl.ErrSecretMismatch) {
		t.Fatalf("wrong secret error = %v, want ErrSecretMismatch", err)
	}
}

func TestAuthenticatePendingRejected(t *testing.T) {
	r := newRegistry(t)
	registerClient(t, r, "tenant-1", "client-1")
	if _, err := r.Authenticate("client-1", "anything"); !errors.Is(err, impl.ErrClientPending) {
		t.Fatalf("pending authentication error = %v, want ErrClientPending", err)
	}
	if _, err := r.Authenticate("missing", "anything"); !errors.Is(err, impl.ErrClientNotFound) {
		t.Fatalf("missing authentication error = %v, want ErrClientNotFound", err)
	}
}

func TestDisableMarksRecordDisabled(t *testing.T) {
	r := newRegistry(t)
	registerClient(t, r, "tenant-1", "client-1")
	activateClient(t, r, "client-1")
	rec := disableClient(t, r, "client-1")
	if rec.State != impl.ClientDisabled || !rec.DisabledAt.Equal(registryNow) {
		t.Fatalf("disabled record = %+v, want disabled at logical clock", rec)
	}
	again := disableClient(t, r, "client-1")
	if again.State != impl.ClientDisabled || !again.DisabledAt.Equal(rec.DisabledAt) {
		t.Fatalf("second disable = %+v, want same disabled record", again)
	}
	if stored := statusOf(t, r, "client-1"); stored.State != impl.ClientDisabled {
		t.Fatalf("stored record = %+v, want disabled", stored)
	}
}

func TestReinstateRotatesGeneration(t *testing.T) {
	r := newRegistry(t)
	registerClient(t, r, "tenant-1", "client-1")
	first := activateClient(t, r, "client-1")
	disableClient(t, r, "client-1")
	second, err := r.Reinstate("client-1")
	if err != nil {
		t.Fatalf("Reinstate failed: %v", err)
	}
	if second.Generation != 2 || second.Secret == "" || second.Secret == first.Secret {
		t.Fatalf("reinstated activation = %+v, want generation 2 with a new secret", second)
	}
	stored := statusOf(t, r, "client-1")
	if stored.State != impl.ClientActive || stored.Generation != 2 || stored.ReinstateCount != 1 {
		t.Fatalf("reinstated record = %+v, want active generation 2", stored)
	}
	if _, err := r.Authenticate("client-1", first.Secret); !errors.Is(err, impl.ErrSecretMismatch) {
		t.Fatalf("old secret error = %v, want ErrSecretMismatch", err)
	}
	session, err := r.Authenticate("client-1", second.Secret)
	if err != nil {
		t.Fatalf("new secret authentication failed: %v", err)
	}
	if session.Generation != 2 {
		t.Fatalf("new secret generation = %d, want 2", session.Generation)
	}
}

func TestRegisterAfterDisableIsSealed(t *testing.T) {
	r := newRegistry(t)
	registerClient(t, r, "tenant-1", "client-1")
	activateClient(t, r, "client-1")
	disableClient(t, r, "client-1")
	if _, err := r.Register("tenant-1", "client-1", validMetadata()); !errors.Is(err, impl.ErrClientSealed) {
		t.Fatalf("re-register disabled client error = %v, want ErrClientSealed", err)
	}
	if got := len(r.TenantClients("tenant-1")); got != 1 {
		t.Fatalf("tenant clients after rejected re-register = %d, want 1", got)
	}
}

func TestSealIsTerminal(t *testing.T) {
	r := newRegistry(t)
	registerClient(t, r, "tenant-1", "client-1")
	activateClient(t, r, "client-1")
	disableClient(t, r, "client-1")
	sealed, err := r.Seal("client-1")
	if err != nil {
		t.Fatalf("Seal failed: %v", err)
	}
	if sealed.State != impl.ClientSealed || !sealed.SealedAt.Equal(registryNow) {
		t.Fatalf("sealed record = %+v, want sealed at logical clock", sealed)
	}
	if _, err := r.Reinstate("client-1"); !errors.Is(err, impl.ErrClientSealed) {
		t.Fatalf("reinstate sealed error = %v, want ErrClientSealed", err)
	}
	if _, err := r.Register("tenant-1", "client-1", validMetadata()); !errors.Is(err, impl.ErrClientSealed) {
		t.Fatalf("register sealed error = %v, want ErrClientSealed", err)
	}
	again, err := r.Seal("client-1")
	if err != nil {
		t.Fatalf("second Seal failed: %v", err)
	}
	if again.State != impl.ClientSealed || !again.SealedAt.Equal(sealed.SealedAt) {
		t.Fatalf("second seal = %+v, want same sealed record", again)
	}
}

func TestTenantClientLimit(t *testing.T) {
	r := newRegistry(t)
	registerClient(t, r, "tenant-1", "client-1")
	registerClient(t, r, "tenant-1", "client-2")
	registerClient(t, r, "tenant-1", "client-3")
	if _, err := r.Register("tenant-1", "client-4", validMetadata()); !errors.Is(err, impl.ErrTenantLimit) {
		t.Fatalf("tenant over limit error = %v, want ErrTenantLimit", err)
	}
	activateClient(t, r, "client-3")
	disableClient(t, r, "client-3")
	if _, err := r.Register("tenant-1", "client-4", validMetadata()); !errors.Is(err, impl.ErrTenantLimit) {
		t.Fatalf("tenant over limit after disable error = %v, want ErrTenantLimit", err)
	}
	if got := len(r.TenantClients("tenant-1")); got != 3 {
		t.Fatalf("tenant clients = %d, want 3 retained", got)
	}
	registerClient(t, r, "tenant-2", "client-4")
}

func TestGenerationLimit(t *testing.T) {
	r := impl.NewClientRegistrationRegistry(impl.RegistryConfig{
		MaxClientsPerTenant: 4,
		MaxRedirectURIs:     3,
		MaxGenerations:      2,
	})
	r.SetNow(registryNow)
	registerClient(t, r, "tenant-1", "client-1")
	activateClient(t, r, "client-1")
	disableClient(t, r, "client-1")
	if _, err := r.Reinstate("client-1"); err != nil {
		t.Fatalf("first Reinstate failed: %v", err)
	}
	disableClient(t, r, "client-1")
	if _, err := r.Reinstate("client-1"); !errors.Is(err, impl.ErrGenerationLimit) {
		t.Fatalf("generation over limit error = %v, want ErrGenerationLimit", err)
	}
	stored := statusOf(t, r, "client-1")
	if stored.State != impl.ClientDisabled || stored.Generation != 2 {
		t.Fatalf("record after generation limit = %+v, want disabled at generation 2", stored)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	r := impl.NewClientRegistrationRegistry(impl.RegistryConfig{
		MaxClientsPerTenant: 8,
		MaxRedirectURIs:     3,
		MaxGenerations:      3,
	})
	r.SetNow(registryNow)
	registerClient(t, r, "tenant-1", "client-pending")
	registerClient(t, r, "tenant-1", "client-active")
	active := activateClient(t, r, "client-active")
	registerClient(t, r, "tenant-1", "client-disabled")
	activateClient(t, r, "client-disabled")
	disableClient(t, r, "client-disabled")

	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewClientRegistrationRegistry(impl.RegistryConfig{
		MaxClientsPerTenant: 8,
		MaxRedirectURIs:     3,
		MaxGenerations:      3,
	})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := statusOf(t, restored, "client-pending"); got.State != impl.ClientPending {
		t.Fatalf("restored pending = %+v, want pending", got)
	}
	if got := statusOf(t, restored, "client-active"); got.State != impl.ClientActive || got.Generation != 1 {
		t.Fatalf("restored active = %+v, want active generation 1", got)
	}
	if got := statusOf(t, restored, "client-disabled"); got.State != impl.ClientDisabled {
		t.Fatalf("restored disabled = %+v, want disabled", got)
	}
	session, err := restored.Authenticate("client-active", active.Secret)
	if err != nil {
		t.Fatalf("authentication after restore failed: %v", err)
	}
	if session.Generation != 1 {
		t.Fatalf("restored session generation = %d, want 1", session.Generation)
	}
	if _, err := restored.Register("tenant-1", "client-disabled", validMetadata()); !errors.Is(err, impl.ErrClientSealed) {
		t.Fatalf("re-register restored disabled error = %v, want ErrClientSealed", err)
	}
	if _, err := restored.Activate("client-pending"); err != nil {
		t.Fatalf("activate restored pending failed: %v", err)
	}
	if got := len(restored.TenantClients("tenant-1")); got != 3 {
		t.Fatalf("restored tenant clients = %d, want 3", got)
	}
}

func TestRestoreRejectsBadPayload(t *testing.T) {
	r := newRegistry(t)
	registerClient(t, r, "tenant-1", "client-1")
	if err := r.Restore([]byte("{broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("broken snapshot error = %v, want ErrBadSnapshot", err)
	}
	if err := r.Restore([]byte(`{"version":99}`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("wrong version error = %v, want ErrBadSnapshot", err)
	}
	stored := statusOf(t, r, "client-1")
	if stored.State != impl.ClientPending || stored.TenantID != "tenant-1" {
		t.Fatalf("record after bad restore = %+v, want unchanged pending", stored)
	}
}

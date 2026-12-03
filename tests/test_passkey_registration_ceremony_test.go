package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-auth-05"
)

func newCeremonyModule() *impl.PasskeyRegistrationCeremony {
	return impl.NewPasskeyRegistrationCeremony(impl.CeremonyConfig{
		MaxPendingPerUser:       4,
		MaxCredentialsPerTenant: 8,
		CeremonyTTL:             5,
	})
}

func beginCeremony(t *testing.T, c *impl.PasskeyRegistrationCeremony, user, tenant, context string) impl.Ceremony {
	t.Helper()
	ceremony, err := c.BeginRegistration(user, tenant, context)
	if err != nil {
		t.Fatalf("BeginRegistration(%q, %q, %q) failed: %v", user, tenant, context, err)
	}
	return ceremony
}

func registerCredential(t *testing.T, c *impl.PasskeyRegistrationCeremony, ceremonyID, credentialID, handle string) impl.Credential {
	t.Helper()
	credential, err := c.SubmitRegistration(ceremonyID, credentialID, handle)
	if err != nil {
		t.Fatalf("SubmitRegistration(%q, %q, %q) failed: %v", ceremonyID, credentialID, handle, err)
	}
	return credential
}

func TestBeginRegistrationBindsChallenge(t *testing.T) {
	c := newCeremonyModule()
	ceremony := beginCeremony(t, c, "user-a", "tenant-1", "browser-1")
	if ceremony.State != impl.CeremonyPending {
		t.Fatalf("new ceremony state = %q, want pending", ceremony.State)
	}
	if ceremony.UserID != "user-a" || ceremony.TenantID != "tenant-1" || ceremony.BrowserContext != "browser-1" {
		t.Fatalf("new ceremony binding = %+v, want user, tenant and browser context", ceremony)
	}
	if ceremony.IssuedTick != 0 || ceremony.ExpiresTick != 5 {
		t.Fatalf("ceremony ticks = %d..%d, want 0..5", ceremony.IssuedTick, ceremony.ExpiresTick)
	}
	if ceremony.CredentialID != "" {
		t.Fatalf("new ceremony credential = %q, want empty", ceremony.CredentialID)
	}
	c.SetTick(2)
	second := beginCeremony(t, c, "user-a", "tenant-1", "browser-2")
	if second.IssuedTick != 2 || second.ExpiresTick != 7 {
		t.Fatalf("second ceremony ticks = %d..%d, want 2..7", second.IssuedTick, second.ExpiresTick)
	}
	if second.ID == ceremony.ID {
		t.Fatalf("ceremony ids equal = %q, want distinct", second.ID)
	}
	if got, ok := c.CeremonyStateOf(ceremony.ID); !ok || got.State != impl.CeremonyPending {
		t.Fatalf("CeremonyStateOf(%q) = %+v, %v; want pending", ceremony.ID, got, ok)
	}
	if _, ok := c.CeremonyStateOf("cer-missing"); ok {
		t.Fatalf("CeremonyStateOf(unknown) found, want false")
	}
}

func TestSubmitRegistrationWritesCredential(t *testing.T) {
	c := newCeremonyModule()
	ceremony := beginCeremony(t, c, "user-a", "tenant-1", "browser-1")
	credential := registerCredential(t, c, ceremony.ID, "cred-1", "handle-1")
	if credential.UserID != "user-a" || credential.TenantID != "tenant-1" {
		t.Fatalf("credential binding = %+v, want user-a in tenant-1", credential)
	}
	if credential.UserHandle != "handle-1" || credential.CeremonyID != ceremony.ID || credential.RegisteredTick != 0 {
		t.Fatalf("credential record = %+v, want handle, ceremony and tick", credential)
	}
	if got, ok := c.LookupCredential("cred-1"); !ok || got.CredentialID != "cred-1" {
		t.Fatalf("LookupCredential(cred-1) = %+v, %v; want credential", got, ok)
	}
	if got, ok := c.LookupHandle("handle-1"); !ok || got.CredentialID != "cred-1" {
		t.Fatalf("LookupHandle(handle-1) = %+v, %v; want credential", got, ok)
	}
	if got, ok := c.CeremonyStateOf(ceremony.ID); !ok || got.State != impl.CeremonyRegistered || got.CredentialID != "cred-1" {
		t.Fatalf("registered ceremony = %+v, %v; want registered with credential", got, ok)
	}
	if list := c.UserCredentials("user-a"); len(list) != 1 || list[0].CredentialID != "cred-1" {
		t.Fatalf("UserCredentials(user-a) = %+v, want one credential", list)
	}
	other := beginCeremony(t, c, "user-b", "tenant-1", "browser-1")
	exclusions, err := c.Exclusions(other.ID)
	if err != nil {
		t.Fatalf("Exclusions failed: %v", err)
	}
	if len(exclusions) != 1 || exclusions[0] != "cred-1" {
		t.Fatalf("exclusions = %v, want [cred-1]", exclusions)
	}
}

func TestSubmitValidation(t *testing.T) {
	c := newCeremonyModule()
	if _, err := c.SubmitRegistration(" ", "cred-1", "handle-1"); !errors.Is(err, impl.ErrInvalidCeremony) {
		t.Fatalf("blank ceremony error = %v, want ErrInvalidCeremony", err)
	}
	if _, err := c.SubmitRegistration("cer-1", " ", "handle-1"); !errors.Is(err, impl.ErrInvalidCredential) {
		t.Fatalf("blank credential error = %v, want ErrInvalidCredential", err)
	}
	if _, err := c.SubmitRegistration("cer-1", "cred-1", " "); !errors.Is(err, impl.ErrInvalidCredential) {
		t.Fatalf("blank handle error = %v, want ErrInvalidCredential", err)
	}
	if _, err := c.SubmitRegistration("cer-missing", "cred-1", "handle-1"); !errors.Is(err, impl.ErrCeremonyNotFound) {
		t.Fatalf("unknown ceremony error = %v, want ErrCeremonyNotFound", err)
	}
	ceremony := beginCeremony(t, c, "user-a", "tenant-1", "browser-1")
	credential := registerCredential(t, c, ceremony.ID, "cred-1", "handle-1")
	if credential.CredentialID != "cred-1" {
		t.Fatalf("registered credential = %+v, want cred-1", credential)
	}
}

func TestSubmitExpiredCeremony(t *testing.T) {
	c := newCeremonyModule()
	ceremony := beginCeremony(t, c, "user-a", "tenant-1", "browser-1")
	c.SetTick(5)
	if _, err := c.SubmitRegistration(ceremony.ID, "cred-1", "handle-1"); !errors.Is(err, impl.ErrCeremonyExpired) {
		t.Fatalf("submit at expiry error = %v, want ErrCeremonyExpired", err)
	}
	if got, ok := c.CeremonyStateOf(ceremony.ID); !ok || got.State != impl.CeremonyExpired {
		t.Fatalf("ceremony after expiry = %+v, %v; want expired", got, ok)
	}
	if _, ok := c.LookupCredential("cred-1"); ok {
		t.Fatalf("LookupCredential(cred-1) found after expiry, want false")
	}
	if list := c.UserCredentials("user-a"); len(list) != 0 {
		t.Fatalf("UserCredentials(user-a) = %+v, want none", list)
	}
}

func TestChallengeSingleUse(t *testing.T) {
	c := newCeremonyModule()
	ceremony := beginCeremony(t, c, "user-a", "tenant-1", "browser-1")
	registerCredential(t, c, ceremony.ID, "cred-1", "handle-1")
	if _, err := c.SubmitRegistration(ceremony.ID, "cred-2", "handle-2"); !errors.Is(err, impl.ErrChallengeUsed) {
		t.Fatalf("second submit error = %v, want ErrChallengeUsed", err)
	}
	if _, ok := c.LookupCredential("cred-2"); ok {
		t.Fatalf("LookupCredential(cred-2) found, want false")
	}
	if list := c.UserCredentials("user-a"); len(list) != 1 || list[0].CredentialID != "cred-1" {
		t.Fatalf("UserCredentials(user-a) = %+v, want only cred-1", list)
	}
}

func TestCredentialIDReuseRejected(t *testing.T) {
	c := newCeremonyModule()
	first := beginCeremony(t, c, "user-a", "tenant-1", "browser-1")
	registerCredential(t, c, first.ID, "cred-1", "handle-1")
	second := beginCeremony(t, c, "user-a", "tenant-1", "browser-2")
	if _, err := c.SubmitRegistration(second.ID, "cred-1", "handle-2"); !errors.Is(err, impl.ErrCredentialExists) {
		t.Fatalf("credential reuse error = %v, want ErrCredentialExists", err)
	}
	if _, ok := c.LookupHandle("handle-2"); ok {
		t.Fatalf("LookupHandle(handle-2) found, want false")
	}
	if list := c.UserCredentials("user-a"); len(list) != 1 {
		t.Fatalf("UserCredentials(user-a) = %+v, want one credential", list)
	}
}

func TestHandleConflictDoesNotConsumeChallenge(t *testing.T) {
	c := newCeremonyModule()
	ownerCeremony := beginCeremony(t, c, "user-b", "tenant-1", "browser-1")
	registerCredential(t, c, ownerCeremony.ID, "cred-b", "handle-shared")
	mine := beginCeremony(t, c, "user-a", "tenant-1", "browser-1")
	if _, err := c.SubmitRegistration(mine.ID, "cred-a", "handle-shared"); !errors.Is(err, impl.ErrHandleConflict) {
		t.Fatalf("handle conflict error = %v, want ErrHandleConflict", err)
	}
	if got, ok := c.CeremonyStateOf(mine.ID); !ok || got.State != impl.CeremonyPending {
		t.Fatalf("ceremony after handle conflict = %+v, %v; want pending", got, ok)
	}
	if list := c.UserCredentials("user-a"); len(list) != 0 {
		t.Fatalf("UserCredentials(user-a) = %+v, want none", list)
	}
	credential := registerCredential(t, c, mine.ID, "cred-a", "handle-own")
	if credential.UserHandle != "handle-own" {
		t.Fatalf("credential handle = %q, want handle-own", credential.UserHandle)
	}
}

func TestCancelCeremonyTerminal(t *testing.T) {
	c := newCeremonyModule()
	pending := beginCeremony(t, c, "user-a", "tenant-1", "browser-1")
	cancelled, err := c.CancelCeremony(pending.ID)
	if err != nil {
		t.Fatalf("CancelCeremony failed: %v", err)
	}
	if cancelled.State != impl.CeremonyCancelled {
		t.Fatalf("cancelled ceremony = %+v, want cancelled", cancelled)
	}
	again, err := c.CancelCeremony(pending.ID)
	if err != nil {
		t.Fatalf("second CancelCeremony failed: %v", err)
	}
	if again.State != impl.CeremonyCancelled || again.ID != pending.ID {
		t.Fatalf("second cancel = %+v, want same cancelled ceremony", again)
	}
	if _, err := c.CancelCeremony("cer-missing"); !errors.Is(err, impl.ErrCeremonyNotFound) {
		t.Fatalf("cancel unknown error = %v, want ErrCeremonyNotFound", err)
	}
	registered := beginCeremony(t, c, "user-a", "tenant-1", "browser-2")
	registerCredential(t, c, registered.ID, "cred-1", "handle-1")
	if _, err := c.CancelCeremony(registered.ID); !errors.Is(err, impl.ErrCeremonyState) {
		t.Fatalf("cancel registered error = %v, want ErrCeremonyState", err)
	}
}

func TestSweepExpiredCeremonies(t *testing.T) {
	c := newCeremonyModule()
	first := beginCeremony(t, c, "user-a", "tenant-1", "browser-1")
	second := beginCeremony(t, c, "user-b", "tenant-2", "browser-1")
	if got := c.SweepExpired(); got != 0 {
		t.Fatalf("sweep before expiry = %d, want 0", got)
	}
	c.SetTick(5)
	if got := c.SweepExpired(); got != 2 {
		t.Fatalf("sweep at expiry = %d, want 2", got)
	}
	if got := c.SweepExpired(); got != 0 {
		t.Fatalf("second sweep = %d, want 0", got)
	}
	for _, id := range []string{first.ID, second.ID} {
		if got, ok := c.CeremonyStateOf(id); !ok || got.State != impl.CeremonyExpired {
			t.Fatalf("ceremony %q = %+v, %v; want expired", id, got, ok)
		}
	}
}

func TestPendingLimitPerUser(t *testing.T) {
	c := impl.NewPasskeyRegistrationCeremony(impl.CeremonyConfig{
		MaxPendingPerUser:       2,
		MaxCredentialsPerTenant: 8,
		CeremonyTTL:             5,
	})
	first := beginCeremony(t, c, "user-a", "tenant-1", "browser-1")
	beginCeremony(t, c, "user-a", "tenant-1", "browser-2")
	if _, err := c.BeginRegistration("user-a", "tenant-1", "browser-3"); !errors.Is(err, impl.ErrPendingLimit) {
		t.Fatalf("pending limit error = %v, want ErrPendingLimit", err)
	}
	if _, err := c.BeginRegistration("user-b", "tenant-1", "browser-1"); err != nil {
		t.Fatalf("other user begin failed: %v", err)
	}
	if _, err := c.CancelCeremony(first.ID); err != nil {
		t.Fatalf("CancelCeremony failed: %v", err)
	}
	if _, err := c.BeginRegistration("user-a", "tenant-1", "browser-4"); err != nil {
		t.Fatalf("begin after cancel failed: %v", err)
	}
}

func TestTenantCredentialLimit(t *testing.T) {
	c := impl.NewPasskeyRegistrationCeremony(impl.CeremonyConfig{
		MaxPendingPerUser:       4,
		MaxCredentialsPerTenant: 1,
		CeremonyTTL:             5,
	})
	ceremony := beginCeremony(t, c, "user-a", "tenant-1", "browser-1")
	registerCredential(t, c, ceremony.ID, "cred-1", "handle-1")
	if _, err := c.BeginRegistration("user-b", "tenant-1", "browser-1"); !errors.Is(err, impl.ErrTenantLimit) {
		t.Fatalf("tenant limit error = %v, want ErrTenantLimit", err)
	}
	if _, err := c.BeginRegistration("user-b", "tenant-2", "browser-1"); err != nil {
		t.Fatalf("begin in other tenant failed: %v", err)
	}
	if got, ok := c.LookupCredential("cred-1"); !ok || got.TenantID != "tenant-1" {
		t.Fatalf("existing credential = %+v, %v; want kept", got, ok)
	}
}

func TestUserCredentialsSorted(t *testing.T) {
	c := newCeremonyModule()
	first := beginCeremony(t, c, "user-a", "tenant-1", "browser-1")
	registerCredential(t, c, first.ID, "cred-b", "handle-b")
	second := beginCeremony(t, c, "user-a", "tenant-1", "browser-2")
	registerCredential(t, c, second.ID, "cred-a", "handle-a")
	third := beginCeremony(t, c, "user-b", "tenant-1", "browser-1")
	registerCredential(t, c, third.ID, "cred-c", "handle-c")
	list := c.UserCredentials("user-a")
	if len(list) != 2 || list[0].CredentialID != "cred-a" || list[1].CredentialID != "cred-b" {
		t.Fatalf("UserCredentials(user-a) = %+v, want cred-a then cred-b", list)
	}
	if other := c.UserCredentials("user-b"); len(other) != 1 || other[0].CredentialID != "cred-c" {
		t.Fatalf("UserCredentials(user-b) = %+v, want cred-c", other)
	}
	if _, ok := c.LookupCredential("cred-missing"); ok {
		t.Fatalf("LookupCredential(unknown) found, want false")
	}
	if _, ok := c.LookupHandle("handle-missing"); ok {
		t.Fatalf("LookupHandle(unknown) found, want false")
	}
}

func TestConcurrentSubmitSingleWinner(t *testing.T) {
	c := newCeremonyModule()
	ceremony := beginCeremony(t, c, "user-a", "tenant-1", "browser-1")
	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			suffix := string(rune('a' + idx))
			_, err := c.SubmitRegistration(ceremony.ID, "cred-"+suffix, "handle-"+suffix)
			errs <- err
		}(i)
	}
	wg.Wait()
	close(errs)
	success := 0
	used := 0
	for err := range errs {
		switch {
		case err == nil:
			success++
		case errors.Is(err, impl.ErrChallengeUsed):
			used++
		default:
			t.Fatalf("concurrent submit error = %v, want nil or ErrChallengeUsed", err)
		}
	}
	if success != 1 || used != workers-1 {
		t.Fatalf("submit outcomes = %d success, %d used; want 1 and %d", success, used, workers-1)
	}
	if list := c.UserCredentials("user-a"); len(list) != 1 {
		t.Fatalf("UserCredentials(user-a) = %+v, want exactly one credential", list)
	}
}

func TestSnapshotRestoreKeepsIndex(t *testing.T) {
	c := newCeremonyModule()
	registered := beginCeremony(t, c, "user-a", "tenant-1", "browser-1")
	registerCredential(t, c, registered.ID, "cred-1", "handle-1")
	pending := beginCeremony(t, c, "user-b", "tenant-2", "browser-2")
	cancelled := beginCeremony(t, c, "user-c", "tenant-1", "browser-3")
	if _, err := c.CancelCeremony(cancelled.ID); err != nil {
		t.Fatalf("CancelCeremony failed: %v", err)
	}
	c.SetTick(3)
	data, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newCeremonyModule()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got, ok := restored.LookupHandle("handle-1"); !ok || got.CredentialID != "cred-1" {
		t.Fatalf("restored handle lookup = %+v, %v; want cred-1", got, ok)
	}
	if got, ok := restored.CeremonyStateOf(pending.ID); !ok || got.State != impl.CeremonyPending {
		t.Fatalf("restored pending ceremony = %+v, %v; want pending", got, ok)
	}
	if got, ok := restored.CeremonyStateOf(cancelled.ID); !ok || got.State != impl.CeremonyCancelled {
		t.Fatalf("restored cancelled ceremony = %+v, %v; want cancelled", got, ok)
	}
	if _, err := restored.SubmitRegistration(registered.ID, "cred-2", "handle-2"); !errors.Is(err, impl.ErrChallengeUsed) {
		t.Fatalf("restored used challenge error = %v, want ErrChallengeUsed", err)
	}
	fresh := beginCeremony(t, restored, "user-d", "tenant-1", "browser-1")
	if fresh.ID == registered.ID || fresh.ID == pending.ID {
		t.Fatalf("fresh ceremony id = %q, want new id after restore", fresh.ID)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := restored.LookupCredential("cred-1"); !ok {
		t.Fatalf("credential lost after bad restore, want kept")
	}
}

func TestBeginValidationAndConfig(t *testing.T) {
	c := impl.NewPasskeyRegistrationCeremony(impl.CeremonyConfig{
		MaxPendingPerUser:       2,
		MaxCredentialsPerTenant: 3,
		CeremonyTTL:             4,
	})
	if got := c.Config(); got.MaxPendingPerUser != 2 || got.MaxCredentialsPerTenant != 3 || got.CeremonyTTL != 4 {
		t.Fatalf("Config() = %+v, want the built limits", got)
	}
	if _, err := c.BeginRegistration(" ", "tenant-1", "browser-1"); !errors.Is(err, impl.ErrInvalidCeremony) {
		t.Fatalf("blank user error = %v, want ErrInvalidCeremony", err)
	}
	if _, err := c.BeginRegistration("user-a", " ", "browser-1"); !errors.Is(err, impl.ErrInvalidCeremony) {
		t.Fatalf("blank tenant error = %v, want ErrInvalidCeremony", err)
	}
	if _, err := c.BeginRegistration("user-a", "tenant-1", " "); !errors.Is(err, impl.ErrInvalidCeremony) {
		t.Fatalf("blank browser context error = %v, want ErrInvalidCeremony", err)
	}
	c.SetTick(7)
	if got := c.Tick(); got != 7 {
		t.Fatalf("Tick() = %d, want 7", got)
	}
	ceremony := beginCeremony(t, c, "user-a", "tenant-1", "browser-1")
	if ceremony.IssuedTick != 7 || ceremony.ExpiresTick != 11 {
		t.Fatalf("ceremony ticks = %d..%d, want 7..11", ceremony.IssuedTick, ceremony.ExpiresTick)
	}
	if _, err := c.Exclusions("cer-missing"); !errors.Is(err, impl.ErrCeremonyNotFound) {
		t.Fatalf("exclusions of unknown ceremony error = %v, want ErrCeremonyNotFound", err)
	}
}

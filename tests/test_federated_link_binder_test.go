package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch57-go-safety-auth-11"
)

var authNow = time.Date(2026, 11, 3, 9, 0, 0, 0, time.UTC)

func newBinder() *impl.FederatedLinkBinder {
	b := impl.NewFederatedLinkBinder(impl.BinderConfig{
		MaxLinksPerAccount:    4,
		MaxPendingPerIdentity: 2,
		PendingTTL:            10 * time.Minute,
	})
	b.SetNow(authNow)
	return b
}

func addMethod(t *testing.T, b *impl.FederatedLinkBinder, accountID, methodID string) impl.AuthMethod {
	t.Helper()
	method, err := b.RegisterAuthMethod(accountID, methodID, "password")
	if err != nil {
		t.Fatalf("RegisterAuthMethod(%q, %q) failed: %v", accountID, methodID, err)
	}
	return method
}

func beginLink(t *testing.T, b *impl.FederatedLinkBinder, accountID, externalKey, sessionID string) impl.FederatedLink {
	t.Helper()
	link, err := b.BeginLink(accountID, externalKey, sessionID)
	if err != nil {
		t.Fatalf("BeginLink(%q, %q, %q) failed: %v", accountID, externalKey, sessionID, err)
	}
	return link
}

func confirmLink(t *testing.T, b *impl.FederatedLinkBinder, linkID, sessionID string) impl.FederatedLink {
	t.Helper()
	link, err := b.ConfirmLink(linkID, sessionID)
	if err != nil {
		t.Fatalf("ConfirmLink(%q, %q) failed: %v", linkID, sessionID, err)
	}
	return link
}

func TestBinderConfigDefaults(t *testing.T) {
	b := impl.NewFederatedLinkBinder(impl.BinderConfig{})
	cfg := b.Config()
	if cfg.MaxLinksPerAccount != impl.DefaultMaxLinksPerAccount {
		t.Fatalf("default MaxLinksPerAccount = %d, want %d", cfg.MaxLinksPerAccount, impl.DefaultMaxLinksPerAccount)
	}
	if cfg.MaxPendingPerIdentity != impl.DefaultMaxPendingPerIdentity {
		t.Fatalf("default MaxPendingPerIdentity = %d, want %d", cfg.MaxPendingPerIdentity, impl.DefaultMaxPendingPerIdentity)
	}
	if cfg.PendingTTL != impl.DefaultPendingTTL {
		t.Fatalf("default PendingTTL = %v, want %v", cfg.PendingTTL, impl.DefaultPendingTTL)
	}
}

func TestRegisterAndRevokeAuthMethod(t *testing.T) {
	b := newBinder()
	if _, err := b.RegisterAuthMethod("  ", "m1", "password"); !errors.Is(err, impl.ErrInvalidAccount) {
		t.Fatalf("blank account error = %v, want ErrInvalidAccount", err)
	}
	if _, err := b.RegisterAuthMethod("acct", "  ", "password"); !errors.Is(err, impl.ErrInvalidMethod) {
		t.Fatalf("blank method error = %v, want ErrInvalidMethod", err)
	}
	first := addMethod(t, b, "acct", "m1")
	second := addMethod(t, b, "acct", "m2")
	if !first.Available || first.AccountID != "acct" || !first.RegisteredAt.Equal(authNow) {
		t.Fatalf("registered method = %+v, want available at %v", first, authNow)
	}
	if !second.Available || second.MethodID != "m2" {
		t.Fatalf("second method = %+v, want available m2", second)
	}
	if _, err := b.RegisterAuthMethod("acct", "m1", "password"); !errors.Is(err, impl.ErrMethodExists) {
		t.Fatalf("duplicate method error = %v, want ErrMethodExists", err)
	}
	methods := b.RemainingAuthMethods("acct")
	if len(methods) != 2 || methods[0].MethodID != "m1" || methods[1].MethodID != "m2" {
		t.Fatalf("remaining methods = %+v, want m1 m2", methods)
	}
	revoked, err := b.RevokeAuthMethod("acct", "m1")
	if err != nil {
		t.Fatalf("RevokeAuthMethod failed: %v", err)
	}
	if revoked.Available {
		t.Fatalf("revoked method = %+v, want unavailable", revoked)
	}
	if _, err := b.RevokeAuthMethod("acct", "m1"); err != nil {
		t.Fatalf("second RevokeAuthMethod failed: %v", err)
	}
	methods = b.RemainingAuthMethods("acct")
	if len(methods) != 1 || methods[0].MethodID != "m2" {
		t.Fatalf("remaining methods after revoke = %+v, want m2", methods)
	}
}

func TestBeginLinkValidationAndPendingState(t *testing.T) {
	b := newBinder()
	if _, err := b.BeginLink("missing", "ext", "s1"); !errors.Is(err, impl.ErrAccountNotFound) {
		t.Fatalf("unknown account error = %v, want ErrAccountNotFound", err)
	}
	addMethod(t, b, "acct", "m1")
	if _, err := b.BeginLink("acct", "  ", "s1"); !errors.Is(err, impl.ErrInvalidLink) {
		t.Fatalf("blank external key error = %v, want ErrInvalidLink", err)
	}
	if _, err := b.BeginLink("acct", "ext", "  "); !errors.Is(err, impl.ErrInvalidLink) {
		t.Fatalf("blank session error = %v, want ErrInvalidLink", err)
	}
	link := beginLink(t, b, "acct", "ext", "s1")
	if link.State != impl.LinkPending || link.AccountID != "acct" || link.ExternalKey != "ext" || link.SessionID != "s1" {
		t.Fatalf("pending link = %+v, want pending acct/ext/s1", link)
	}
	if !link.CreatedAt.Equal(authNow) || !link.ExpiresAt.Equal(authNow.Add(10*time.Minute)) {
		t.Fatalf("pending link times = %+v, want created %v and expiry %v", link, authNow, authNow.Add(10*time.Minute))
	}
	if _, ok := b.LinkOfExternal("ext"); ok {
		t.Fatalf("LinkOfExternal(ext) found a pending link, want pending links excluded")
	}
	links := b.LinksOfAccount("acct")
	if len(links) != 1 || links[0].ID != link.ID || links[0].State != impl.LinkPending {
		t.Fatalf("account links = %+v, want one pending link", links)
	}
}

func TestConfirmLinkActivatesOnce(t *testing.T) {
	b := newBinder()
	addMethod(t, b, "acct", "m1")
	link := beginLink(t, b, "acct", "ext", "s1")
	active := confirmLink(t, b, link.ID, "s1")
	if active.State != impl.LinkActive || !active.ConfirmedAt.Equal(authNow) {
		t.Fatalf("confirmed link = %+v, want active at %v", active, authNow)
	}
	b.SetNow(authNow.Add(time.Minute))
	again := confirmLink(t, b, link.ID, "s1")
	if again.ID != link.ID || again.State != impl.LinkActive || !again.ConfirmedAt.Equal(authNow) {
		t.Fatalf("second confirm = %+v, want same active link with first time", again)
	}
	owned, ok := b.LinkOfExternal("ext")
	if !ok || owned.ID != link.ID || owned.AccountID != "acct" || owned.State != impl.LinkActive {
		t.Fatalf("LinkOfExternal(ext) = %+v, %v; want active link", owned, ok)
	}
}

func TestConfirmRequiresInitiatingSession(t *testing.T) {
	b := newBinder()
	addMethod(t, b, "acct", "m1")
	link := beginLink(t, b, "acct", "ext", "s1")
	if _, err := b.ConfirmLink(link.ID, "s2"); !errors.Is(err, impl.ErrLinkSession) {
		t.Fatalf("foreign session error = %v, want ErrLinkSession", err)
	}
	links := b.LinksOfAccount("acct")
	if len(links) != 1 || links[0].State != impl.LinkPending {
		t.Fatalf("links after rejected confirm = %+v, want one pending", links)
	}
	active := confirmLink(t, b, link.ID, "s1")
	if active.State != impl.LinkActive {
		t.Fatalf("confirm after rejection = %+v, want active", active)
	}
}

func TestCancelPendingLinkIdempotent(t *testing.T) {
	b := newBinder()
	addMethod(t, b, "acct", "m1")
	link := beginLink(t, b, "acct", "ext", "s1")
	canceled, err := b.CancelLink(link.ID)
	if err != nil {
		t.Fatalf("CancelLink failed: %v", err)
	}
	if canceled.State != impl.LinkCanceled {
		t.Fatalf("canceled link = %+v, want canceled", canceled)
	}
	if _, err := b.ConfirmLink(link.ID, "s1"); !errors.Is(err, impl.ErrLinkState) {
		t.Fatalf("confirm after cancel error = %v, want ErrLinkState", err)
	}
	again, err := b.CancelLink(link.ID)
	if err != nil || again.State != impl.LinkCanceled || again.ID != link.ID {
		t.Fatalf("second cancel = %+v, %v; want same canceled record", again, err)
	}
	if _, ok := b.LinkOfExternal("ext"); ok {
		t.Fatalf("LinkOfExternal(ext) found a canceled link")
	}
}

func TestUnbindKeepsOtherAuthMethod(t *testing.T) {
	b := newBinder()
	addMethod(t, b, "acct", "m1")
	addMethod(t, b, "acct", "m2")
	link := beginLink(t, b, "acct", "ext", "s1")
	confirmLink(t, b, link.ID, "s1")
	b.SetNow(authNow.Add(2 * time.Minute))
	unbound, err := b.UnbindLink(link.ID)
	if err != nil {
		t.Fatalf("UnbindLink failed: %v", err)
	}
	if unbound.State != impl.LinkUnbound || !unbound.UnboundAt.Equal(authNow.Add(2*time.Minute)) {
		t.Fatalf("unbound link = %+v, want unbound at %v", unbound, authNow.Add(2*time.Minute))
	}
	if _, ok := b.LinkOfExternal("ext"); ok {
		t.Fatalf("LinkOfExternal(ext) found an unbound link")
	}
	if methods := b.RemainingAuthMethods("acct"); len(methods) != 2 {
		t.Fatalf("remaining methods after unbind = %+v, want two", methods)
	}
	b.SetNow(authNow.Add(9 * time.Minute))
	again, err := b.UnbindLink(link.ID)
	if err != nil {
		t.Fatalf("second UnbindLink failed: %v", err)
	}
	if again.State != impl.LinkUnbound || !again.UnboundAt.Equal(authNow.Add(2*time.Minute)) {
		t.Fatalf("second unbind = %+v, want first unbound time", again)
	}
}

func TestUnbindStateRules(t *testing.T) {
	b := newBinder()
	addMethod(t, b, "acct", "m1")
	link := beginLink(t, b, "acct", "ext", "s1")
	if _, err := b.UnbindLink(link.ID); !errors.Is(err, impl.ErrLinkState) {
		t.Fatalf("unbind pending error = %v, want ErrLinkState", err)
	}
	if _, err := b.UnbindLink("fl-missing"); !errors.Is(err, impl.ErrLinkNotFound) {
		t.Fatalf("unbind unknown error = %v, want ErrLinkNotFound", err)
	}
	confirmLink(t, b, link.ID, "s1")
	if _, err := b.UnbindLink(link.ID); err != nil {
		t.Fatalf("unbind active failed: %v", err)
	}
}

func TestAccountQueriesSorted(t *testing.T) {
	b := newBinder()
	addMethod(t, b, "acct", "m1")
	first := beginLink(t, b, "acct", "ext-a", "s1")
	second := beginLink(t, b, "acct", "ext-b", "s2")
	third := beginLink(t, b, "acct", "ext-c", "s3")
	links := b.LinksOfAccount("acct")
	want := []string{first.ID, second.ID, third.ID}
	if len(links) != len(want) {
		t.Fatalf("account links = %d, want %d", len(links), len(want))
	}
	for i, id := range want {
		if links[i].ID != id {
			t.Fatalf("account link order = %v, want %v", []string{links[0].ID, links[1].ID, links[2].ID}, want)
		}
	}
	for _, key := range []string{"ext-a", "ext-b", "ext-c"} {
		if _, ok := b.LinkOfExternal(key); ok {
			t.Fatalf("LinkOfExternal(%q) found pending link", key)
		}
	}
	confirmLink(t, b, second.ID, "s2")
	owned, ok := b.LinkOfExternal("ext-b")
	if !ok || owned.ID != second.ID {
		t.Fatalf("LinkOfExternal(ext-b) = %+v, %v; want second link", owned, ok)
	}
}

func TestLinkLimitPerAccount(t *testing.T) {
	b := impl.NewFederatedLinkBinder(impl.BinderConfig{
		MaxLinksPerAccount:    2,
		MaxPendingPerIdentity: 2,
		PendingTTL:            10 * time.Minute,
	})
	b.SetNow(authNow)
	addMethod(t, b, "acct", "m1")
	first := beginLink(t, b, "acct", "ext-a", "s1")
	beginLink(t, b, "acct", "ext-b", "s2")
	if _, err := b.BeginLink("acct", "ext-c", "s3"); !errors.Is(err, impl.ErrLinkLimit) {
		t.Fatalf("third link error = %v, want ErrLinkLimit", err)
	}
	if _, err := b.CancelLink(first.ID); err != nil {
		t.Fatalf("cancel first link failed: %v", err)
	}
	if _, err := b.BeginLink("acct", "ext-c", "s3"); err != nil {
		t.Fatalf("link after cancel failed: %v", err)
	}
}

func TestPendingLimitPerIdentity(t *testing.T) {
	b := impl.NewFederatedLinkBinder(impl.BinderConfig{
		MaxLinksPerAccount:    4,
		MaxPendingPerIdentity: 2,
		PendingTTL:            10 * time.Minute,
	})
	b.SetNow(authNow)
	for _, account := range []string{"acct-a", "acct-b", "acct-c"} {
		addMethod(t, b, account, "m1")
	}
	beginLink(t, b, "acct-a", "shared", "s1")
	beginLink(t, b, "acct-b", "shared", "s2")
	if _, err := b.BeginLink("acct-c", "shared", "s3"); !errors.Is(err, impl.ErrPendingLimit) {
		t.Fatalf("third pending error = %v, want ErrPendingLimit", err)
	}
	if _, err := b.BeginLink("acct-c", "other", "s3"); err != nil {
		t.Fatalf("pending on distinct identity failed: %v", err)
	}
}

func TestConcurrentConfirmReturnsSingleRecord(t *testing.T) {
	b := newBinder()
	addMethod(t, b, "acct", "m1")
	link := beginLink(t, b, "acct", "ext", "s1")
	const workers = 16
	var wg sync.WaitGroup
	results := make(chan impl.FederatedLink, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			confirmed, err := b.ConfirmLink(link.ID, "s1")
			results <- confirmed
			errs <- err
		}()
	}
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent confirm failed: %v", err)
		}
	}
	for got := range results {
		if got.ID != link.ID || got.State != impl.LinkActive || !got.ConfirmedAt.Equal(authNow) {
			t.Fatalf("concurrent result = %+v, want active link with first time", got)
		}
	}
	links := b.LinksOfAccount("acct")
	if len(links) != 1 || links[0].State != impl.LinkActive {
		t.Fatalf("stored links after concurrent confirm = %+v, want one active", links)
	}
}

func TestSnapshotRestoreKeepsLinksAndMethods(t *testing.T) {
	b := newBinder()
	addMethod(t, b, "acct", "m1")
	addMethod(t, b, "acct", "m2")
	active := beginLink(t, b, "acct", "ext-active", "s1")
	confirmLink(t, b, active.ID, "s1")
	pending := beginLink(t, b, "acct", "ext-pending", "s2")
	data, err := b.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newBinder()
	restored.SetNow(authNow)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	owned, ok := restored.LinkOfExternal("ext-active")
	if !ok || owned.ID != active.ID || !owned.ConfirmedAt.Equal(authNow) {
		t.Fatalf("restored active link = %+v, %v", owned, ok)
	}
	if methods := restored.RemainingAuthMethods("acct"); len(methods) != 2 {
		t.Fatalf("restored methods = %+v, want two", methods)
	}
	if links := restored.LinksOfAccount("acct"); len(links) != 2 {
		t.Fatalf("restored links = %d, want 2", len(links))
	}
	resumed := confirmLink(t, restored, pending.ID, "s2")
	if resumed.State != impl.LinkActive {
		t.Fatalf("restored pending confirm = %+v, want active", resumed)
	}
}

func TestRestoreRejectsBadPayload(t *testing.T) {
	b := newBinder()
	addMethod(t, b, "acct", "m1")
	link := beginLink(t, b, "acct", "ext", "s1")
	confirmLink(t, b, link.ID, "s1")
	if err := b.Restore([]byte("not a snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot error = %v, want ErrBadSnapshot", err)
	}
	owned, ok := b.LinkOfExternal("ext")
	if !ok || owned.ID != link.ID || owned.State != impl.LinkActive {
		t.Fatalf("state after bad restore = %+v, %v; want unchanged active link", owned, ok)
	}
}

func TestUnbindFreesExternalIdentity(t *testing.T) {
	b := newBinder()
	addMethod(t, b, "acct-a", "m1")
	addMethod(t, b, "acct-b", "m1")
	first := beginLink(t, b, "acct-a", "shared", "s1")
	confirmLink(t, b, first.ID, "s1")
	if _, err := b.UnbindLink(first.ID); err != nil {
		t.Fatalf("UnbindLink failed: %v", err)
	}
	second := beginLink(t, b, "acct-b", "shared", "s2")
	confirmed := confirmLink(t, b, second.ID, "s2")
	if confirmed.State != impl.LinkActive || confirmed.AccountID != "acct-b" {
		t.Fatalf("second account link = %+v, want active for acct-b", confirmed)
	}
	owned, ok := b.LinkOfExternal("shared")
	if !ok || owned.ID != second.ID {
		t.Fatalf("LinkOfExternal(shared) = %+v, %v; want acct-b link", owned, ok)
	}
}

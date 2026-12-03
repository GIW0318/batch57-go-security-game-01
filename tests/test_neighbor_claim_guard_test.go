package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"

	impl "gsb/batch57-go-safety-net-10"
)

var guardNow = time.Date(2026, 8, 3, 10, 0, 0, 0, time.UTC)

func newGuard() *impl.NeighborClaimGuard {
	g := impl.NewNeighborClaimGuard(impl.GuardConfig{
		MaxClaims:        8,
		ProtectionWindow: 10 * time.Minute,
	})
	g.SetNow(guardNow)
	return g
}

func mustSubmit(t *testing.T, g *impl.NeighborClaimGuard, claimID, address, linkID string, seq int, proxied bool) impl.Claim {
	t.Helper()
	claim, err := g.SubmitClaim(claimID, address, linkID, seq, proxied)
	if err != nil {
		t.Fatalf("SubmitClaim(%q, %q, %q, %d, %v) failed: %v", claimID, address, linkID, seq, proxied, err)
	}
	return claim
}

func mustConfirm(t *testing.T, g *impl.NeighborClaimGuard, claimID string) impl.Claim {
	t.Helper()
	claim, err := g.ConfirmClaim(claimID)
	if err != nil {
		t.Fatalf("ConfirmClaim(%q) failed: %v", claimID, err)
	}
	return claim
}

func mustRevoke(t *testing.T, g *impl.NeighborClaimGuard, claimID string) impl.Claim {
	t.Helper()
	claim, err := g.RevokeClaim(claimID)
	if err != nil {
		t.Fatalf("RevokeClaim(%q) failed: %v", claimID, err)
	}
	return claim
}

func mustAddress(t *testing.T, g *impl.NeighborClaimGuard, address string) impl.AddressState {
	t.Helper()
	state, ok := g.AddressStateOf(address)
	if !ok {
		t.Fatalf("AddressStateOf(%q) not found", address)
	}
	return state
}

func mustBinding(t *testing.T, g *impl.NeighborClaimGuard, address string) impl.Binding {
	t.Helper()
	binding, ok := g.BindingOf(address)
	if !ok {
		t.Fatalf("BindingOf(%q) not found", address)
	}
	return binding
}

func mustRelease(t *testing.T, g *impl.NeighborClaimGuard, address string) impl.AddressState {
	t.Helper()
	state, err := g.ReleaseAddress(address)
	if err != nil {
		t.Fatalf("ReleaseAddress(%q) failed: %v", address, err)
	}
	return state
}

func setupConflict(t *testing.T, g *impl.NeighborClaimGuard, address string) {
	t.Helper()
	mustSubmit(t, g, "c-1", address, "link-a", 1, false)
	mustConfirm(t, g, "c-1")
	mustSubmit(t, g, "c-2", address, "link-b", 2, false)
}

func TestSubmitClaimValidation(t *testing.T) {
	g := newGuard()
	cfg := g.Config()
	if cfg.MaxClaims != 8 || cfg.ProtectionWindow != 10*time.Minute {
		t.Fatalf("Config = %+v, want 8 claims and 10 minute window", cfg)
	}
	if _, err := g.SubmitClaim("", "10.0.0.1", "link-a", 1, false); !errors.Is(err, impl.ErrInvalidClaim) {
		t.Fatalf("blank claim id error = %v, want ErrInvalidClaim", err)
	}
	if _, err := g.SubmitClaim("c-1", "  ", "link-a", 1, false); !errors.Is(err, impl.ErrInvalidClaim) {
		t.Fatalf("blank address error = %v, want ErrInvalidClaim", err)
	}
	if _, err := g.SubmitClaim("c-1", "10.0.0.1", "", 1, false); !errors.Is(err, impl.ErrInvalidClaim) {
		t.Fatalf("blank link error = %v, want ErrInvalidClaim", err)
	}
	if _, err := g.SubmitClaim("c-1", "10.0.0.1", "link-a", 0, false); !errors.Is(err, impl.ErrInvalidClaim) {
		t.Fatalf("zero sequence error = %v, want ErrInvalidClaim", err)
	}
	claim, err := g.SubmitClaim("c-1", "10.0.0.1", "link-a", 1, true)
	if err != nil {
		t.Fatalf("SubmitClaim failed: %v", err)
	}
	if claim.State != impl.ClaimSubmitted || claim.Seq != 1 || !claim.Proxied || !claim.SubmittedAt.Equal(guardNow) {
		t.Fatalf("submitted claim = %+v, want submitted seq 1 proxied at %v", claim, guardNow)
	}
	if _, err := g.SubmitClaim("c-1", "10.0.0.2", "link-a", 1, true); !errors.Is(err, impl.ErrClaimExists) {
		t.Fatalf("duplicate id error = %v, want ErrClaimExists", err)
	}
	if _, err := g.SubmitClaim("c-2", "10.0.0.1", "link-b", 1, false); !errors.Is(err, impl.ErrStaleClaim) {
		t.Fatalf("duplicate sequence error = %v, want ErrStaleClaim", err)
	}

	limited := impl.NewNeighborClaimGuard(impl.GuardConfig{MaxClaims: 1, ProtectionWindow: time.Minute})
	limited.SetNow(guardNow)
	mustSubmit(t, limited, "only", "10.0.0.9", "link-z", 1, false)
	if _, err := limited.SubmitClaim("second", "10.0.0.10", "link-y", 1, false); !errors.Is(err, impl.ErrClaimLimit) {
		t.Fatalf("claim over limit error = %v, want ErrClaimLimit", err)
	}
}

func TestResubmitIdenticalClaimIsIdempotent(t *testing.T) {
	g := newGuard()
	first := mustSubmit(t, g, "c-1", "10.0.0.1", "link-a", 7, false)
	g.SetNow(guardNow.Add(2 * time.Minute))
	second, err := g.SubmitClaim("c-1", "10.0.0.1", "link-a", 7, false)
	if err != nil {
		t.Fatalf("re-submit same claim failed: %v", err)
	}
	if second.State != impl.ClaimSubmitted || second.Seq != first.Seq {
		t.Fatalf("re-submitted claim = %+v, want original seq %d", second, first.Seq)
	}
	if !second.SubmittedAt.Equal(first.SubmittedAt) {
		t.Fatalf("re-submitted at = %v, want %v", second.SubmittedAt, first.SubmittedAt)
	}
}

func TestConfirmClaimsFreeAddress(t *testing.T) {
	g := newGuard()
	mustSubmit(t, g, "c-1", "10.0.0.1", "link-a", 1, true)
	claim := mustConfirm(t, g, "c-1")
	if claim.State != impl.ClaimConfirmed || !claim.ConfirmedAt.Equal(guardNow) {
		t.Fatalf("confirmed claim = %+v, want confirmed at %v", claim, guardNow)
	}
	state := mustAddress(t, g, "10.0.0.1")
	if state.State != impl.AddressClaimed || state.EffectiveLinkID != "link-a" {
		t.Fatalf("address = %+v, want claimed by link-a", state)
	}
	if !state.Forwarding || !state.Answering || !state.Proxied {
		t.Fatalf("address flags = %+v, want forwarding, answering and proxied", state)
	}
	binding := mustBinding(t, g, "10.0.0.1")
	if binding.ClaimID != "c-1" || binding.LinkID != "link-a" || binding.State != impl.BindingEffective {
		t.Fatalf("binding = %+v, want effective c-1 on link-a", binding)
	}
	if !binding.Since.Equal(guardNow) || !binding.Proxied {
		t.Fatalf("binding stamp/proxy = %+v, want %v and proxied", binding, guardNow)
	}
}

func TestConfirmTwiceKeepsFirstStamp(t *testing.T) {
	g := newGuard()
	mustSubmit(t, g, "c-1", "10.0.0.1", "link-a", 1, false)
	first := mustConfirm(t, g, "c-1")
	g.SetNow(guardNow.Add(3 * time.Minute))
	second := mustConfirm(t, g, "c-1")
	if second.State != impl.ClaimConfirmed {
		t.Fatalf("second confirm state = %q, want confirmed", second.State)
	}
	if !second.ConfirmedAt.Equal(first.ConfirmedAt) {
		t.Fatalf("second confirm time = %v, want %v", second.ConfirmedAt, first.ConfirmedAt)
	}
	if state := mustAddress(t, g, "10.0.0.1"); state.State != impl.AddressClaimed || !state.Forwarding {
		t.Fatalf("address after second confirm = %+v, want claimed and forwarding", state)
	}
}

func TestSecondClaimBecomesConflicted(t *testing.T) {
	g := newGuard()
	setupConflict(t, g, "10.0.0.1")
	challenger, err := g.ConfirmClaim("c-2")
	if !errors.Is(err, impl.ErrAddressConflict) {
		t.Fatalf("challenger confirm error = %v, want ErrAddressConflict", err)
	}
	if challenger.State != impl.ClaimConflicted {
		t.Fatalf("challenger claim = %+v, want conflicted", challenger)
	}
	state := mustAddress(t, g, "10.0.0.1")
	if state.State != impl.AddressProtected {
		t.Fatalf("address state = %q, want protected", state.State)
	}
	if state.Forwarding || !state.Answering {
		t.Fatalf("address flags = %+v, want answering only", state)
	}
	if state.EffectiveLinkID != "" {
		t.Fatalf("effective link during protection = %q, want empty", state.EffectiveLinkID)
	}
	if !state.ProtectionUntil.Equal(guardNow.Add(10 * time.Minute)) {
		t.Fatalf("protection until = %v, want %v", state.ProtectionUntil, guardNow.Add(10*time.Minute))
	}
	if !reflect.DeepEqual(state.ConflictLinks, []string{"link-b"}) {
		t.Fatalf("conflict links = %v, want [link-b]", state.ConflictLinks)
	}
	if binding := mustBinding(t, g, "10.0.0.1"); binding.State != impl.BindingLapsed {
		t.Fatalf("binding after conflict = %+v, want lapsed", binding)
	}
}

func TestConfirmWhileProtectedRejected(t *testing.T) {
	g := newGuard()
	setupConflict(t, g, "10.0.0.1")
	if _, err := g.ConfirmClaim("c-2"); !errors.Is(err, impl.ErrAddressConflict) {
		t.Fatalf("first challenger error = %v, want ErrAddressConflict", err)
	}
	mustSubmit(t, g, "c-3", "10.0.0.1", "link-c", 3, false)
	claim, err := g.ConfirmClaim("c-3")
	if !errors.Is(err, impl.ErrAddressProtected) {
		t.Fatalf("confirm inside protection error = %v, want ErrAddressProtected", err)
	}
	if claim.State != impl.ClaimSubmitted {
		t.Fatalf("claim inside protection = %+v, want submitted", claim)
	}
	if state := mustAddress(t, g, "10.0.0.1"); state.State != impl.AddressProtected || state.Forwarding {
		t.Fatalf("address inside protection = %+v, want protected without forwarding", state)
	}
}

func TestEarlierPendingClaimBlocksConfirm(t *testing.T) {
	g := newGuard()
	mustSubmit(t, g, "c-1", "10.0.0.1", "link-a", 1, false)
	mustSubmit(t, g, "c-2", "10.0.0.1", "link-b", 2, false)
	if _, err := g.ConfirmClaim("c-2"); !errors.Is(err, impl.ErrClaimOrder) {
		t.Fatalf("confirm with earlier pending claim error = %v, want ErrClaimOrder", err)
	}
	if state := mustAddress(t, g, "10.0.0.1"); state.State != impl.AddressFree || state.Forwarding {
		t.Fatalf("address before ordered confirm = %+v, want free", state)
	}
	mustConfirm(t, g, "c-1")
	if _, err := g.ConfirmClaim("c-2"); !errors.Is(err, impl.ErrAddressConflict) {
		t.Fatalf("later confirm after binding error = %v, want ErrAddressConflict", err)
	}
}

func TestReportConflictRequiresBinding(t *testing.T) {
	g := newGuard()
	if _, err := g.ReportConflict("10.9.9.9", "link-x"); !errors.Is(err, impl.ErrAddressNotFound) {
		t.Fatalf("unknown address report error = %v, want ErrAddressNotFound", err)
	}
	mustSubmit(t, g, "c-1", "10.0.0.1", "link-a", 1, false)
	if _, err := g.ReportConflict("10.0.0.1", "link-x"); !errors.Is(err, impl.ErrAddressIdle) {
		t.Fatalf("idle address report error = %v, want ErrAddressIdle", err)
	}
	mustConfirm(t, g, "c-1")
	if _, err := g.ReportConflict("10.0.0.1", "  "); !errors.Is(err, impl.ErrInvalidConflict) {
		t.Fatalf("blank challenger error = %v, want ErrInvalidConflict", err)
	}
	if _, err := g.ReportConflict("10.0.0.1", "link-a"); !errors.Is(err, impl.ErrInvalidConflict) {
		t.Fatalf("same link report error = %v, want ErrInvalidConflict", err)
	}
}

func TestReportConflictProtectsBinding(t *testing.T) {
	g := newGuard()
	mustSubmit(t, g, "c-1", "10.0.0.1", "link-a", 1, false)
	mustConfirm(t, g, "c-1")
	record, err := g.ReportConflict("10.0.0.1", "link-b")
	if err != nil {
		t.Fatalf("ReportConflict failed: %v", err)
	}
	if record.ClaimID != "c-1" || record.IncumbentLinkID != "link-a" || record.ChallengerLinkID != "link-b" {
		t.Fatalf("conflict record = %+v, want c-1 link-a vs link-b", record)
	}
	if !record.DetectedAt.Equal(guardNow) || !record.ProtectionUntil.Equal(guardNow.Add(10*time.Minute)) {
		t.Fatalf("conflict stamps = %+v, want detection at %v", record, guardNow)
	}
	state := mustAddress(t, g, "10.0.0.1")
	if state.State != impl.AddressProtected || state.Forwarding || !state.Answering {
		t.Fatalf("address after report = %+v, want protected answering only", state)
	}
	if !reflect.DeepEqual(state.ConflictLinks, []string{"link-b"}) {
		t.Fatalf("conflict links = %v, want [link-b]", state.ConflictLinks)
	}
	if binding := mustBinding(t, g, "10.0.0.1"); binding.State != impl.BindingLapsed {
		t.Fatalf("binding after report = %+v, want lapsed", binding)
	}
}

func TestRevokeConfirmedClaimReleasesAddress(t *testing.T) {
	g := newGuard()
	mustSubmit(t, g, "c-1", "10.0.0.1", "link-a", 1, false)
	mustConfirm(t, g, "c-1")
	g.SetNow(guardNow.Add(time.Minute))
	revoked := mustRevoke(t, g, "c-1")
	if revoked.State != impl.ClaimRevoked || !revoked.RevokedAt.Equal(guardNow.Add(time.Minute)) {
		t.Fatalf("revoked claim = %+v, want revoked at %v", revoked, guardNow.Add(time.Minute))
	}
	state := mustAddress(t, g, "10.0.0.1")
	if state.State != impl.AddressReleased || state.Forwarding || state.EffectiveLinkID != "" {
		t.Fatalf("address after revoke = %+v, want released", state)
	}
	if binding := mustBinding(t, g, "10.0.0.1"); binding.State != impl.BindingLapsed {
		t.Fatalf("binding after revoke = %+v, want lapsed", binding)
	}
}

func TestRevokeIsIdempotent(t *testing.T) {
	g := newGuard()
	mustSubmit(t, g, "c-1", "10.0.0.1", "link-a", 1, false)
	first := mustRevoke(t, g, "c-1")
	g.SetNow(guardNow.Add(5 * time.Minute))
	second := mustRevoke(t, g, "c-1")
	if second.State != impl.ClaimRevoked {
		t.Fatalf("second revoke state = %q, want revoked", second.State)
	}
	if !second.RevokedAt.Equal(first.RevokedAt) {
		t.Fatalf("second revoke time = %v, want %v", second.RevokedAt, first.RevokedAt)
	}
	if _, err := g.RevokeClaim("c-missing"); !errors.Is(err, impl.ErrClaimNotFound) {
		t.Fatalf("revoke unknown claim error = %v, want ErrClaimNotFound", err)
	}
}

func TestReleaseAddressRules(t *testing.T) {
	g := newGuard()
	if _, err := g.ReleaseAddress("10.9.9.9"); !errors.Is(err, impl.ErrAddressNotFound) {
		t.Fatalf("release unknown address error = %v, want ErrAddressNotFound", err)
	}
	mustSubmit(t, g, "c-1", "10.0.0.1", "link-a", 1, false)
	mustConfirm(t, g, "c-1")
	state := mustRelease(t, g, "10.0.0.1")
	if state.State != impl.AddressReleased || state.Forwarding {
		t.Fatalf("released address = %+v, want released", state)
	}
	again := mustRelease(t, g, "10.0.0.1")
	if again.State != impl.AddressReleased {
		t.Fatalf("second release state = %q, want released", again.State)
	}
	if binding := mustBinding(t, g, "10.0.0.1"); binding.State != impl.BindingLapsed {
		t.Fatalf("binding after release = %+v, want lapsed", binding)
	}

	setupConflict(t, g, "10.0.0.2")
	if _, err := g.ConfirmClaim("c-2"); !errors.Is(err, impl.ErrAddressConflict) {
		t.Fatalf("conflict setup error = %v, want ErrAddressConflict", err)
	}
	if _, err := g.ReleaseAddress("10.0.0.2"); !errors.Is(err, impl.ErrAddressProtected) {
		t.Fatalf("release inside protection error = %v, want ErrAddressProtected", err)
	}
}

func TestConflictsRecordedInOrder(t *testing.T) {
	g := newGuard()
	mustSubmit(t, g, "c-1", "10.0.0.1", "link-a", 1, false)
	mustConfirm(t, g, "c-1")
	if _, err := g.ReportConflict("10.0.0.1", "link-b"); err != nil {
		t.Fatalf("first ReportConflict failed: %v", err)
	}
	g.SetNow(guardNow.Add(time.Minute))
	mustSubmit(t, g, "c-2", "10.0.0.2", "link-c", 1, false)
	mustConfirm(t, g, "c-2")
	if _, err := g.ReportConflict("10.0.0.2", "link-d"); err != nil {
		t.Fatalf("second ReportConflict failed: %v", err)
	}
	records := g.Conflicts()
	if len(records) != 2 {
		t.Fatalf("conflict records = %d, want 2", len(records))
	}
	if records[0].Address != "10.0.0.2" && records[0].Address != "10.0.0.1" {
		t.Fatalf("unexpected first conflict address %q", records[0].Address)
	}
	if records[0].Address != "10.0.0.1" || records[1].Address != "10.0.0.2" {
		t.Fatalf("conflict order = %q, %q; want 10.0.0.1 then 10.0.0.2", records[0].Address, records[1].Address)
	}
	if records[0].ChallengerLinkID != "link-b" || records[1].ChallengerLinkID != "link-d" {
		t.Fatalf("conflict challengers = %+v, want link-b then link-d", records)
	}
}

func TestSnapshotRestoreKeepsProtection(t *testing.T) {
	g := newGuard()
	setupConflict(t, g, "10.0.0.1")
	if _, err := g.ConfirmClaim("c-2"); !errors.Is(err, impl.ErrAddressConflict) {
		t.Fatalf("conflict setup error = %v, want ErrAddressConflict", err)
	}
	mustSubmit(t, g, "c-3", "10.0.0.1", "link-c", 3, false)
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewNeighborClaimGuard(impl.GuardConfig{MaxClaims: 8, ProtectionWindow: 10 * time.Minute})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	state := mustAddress(t, restored, "10.0.0.1")
	if state.State != impl.AddressProtected || state.Forwarding || !state.Answering {
		t.Fatalf("restored address = %+v, want protected answering only", state)
	}
	if !state.ProtectionUntil.Equal(guardNow.Add(10 * time.Minute)) {
		t.Fatalf("restored protection until = %v, want %v", state.ProtectionUntil, guardNow.Add(10*time.Minute))
	}
	claim, err := restored.ConfirmClaim("c-3")
	if !errors.Is(err, impl.ErrAddressProtected) || claim.State != impl.ClaimSubmitted {
		t.Fatalf("restored pending claim = %+v, %v; want submitted and protected", claim, err)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot error = %v, want ErrBadSnapshot", err)
	}
	if state := mustAddress(t, restored, "10.0.0.1"); state.State != impl.AddressProtected {
		t.Fatalf("state after bad restore = %+v, want protected", state)
	}
}

func TestConcurrentConfirmSameClaim(t *testing.T) {
	g := newGuard()
	mustSubmit(t, g, "c-1", "10.0.0.1", "link-a", 1, false)
	const workers = 16
	var wg sync.WaitGroup
	results := make(chan impl.Claim, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			claim, err := g.ConfirmClaim("c-1")
			results <- claim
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
	for claim := range results {
		if claim.State != impl.ClaimConfirmed || !claim.ConfirmedAt.Equal(guardNow) {
			t.Fatalf("concurrent claim = %+v, want confirmed at %v", claim, guardNow)
		}
	}
	if binding := mustBinding(t, g, "10.0.0.1"); binding.State != impl.BindingEffective || binding.ClaimID != "c-1" {
		t.Fatalf("binding after concurrent confirm = %+v, want effective c-1", binding)
	}
	if state := mustAddress(t, g, "10.0.0.1"); state.State != impl.AddressClaimed || !state.Forwarding {
		t.Fatalf("address after concurrent confirm = %+v, want claimed forwarding", state)
	}
}

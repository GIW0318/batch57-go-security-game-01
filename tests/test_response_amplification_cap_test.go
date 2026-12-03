package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-net-18"
)

func newCapModule(t *testing.T) *impl.ResponseAmplificationCap {
	t.Helper()
	m, err := impl.NewResponseAmplificationCap(impl.AmplificationConfig{
		MaxPeers:         8,
		MaxRatio:         4,
		DefaultRatio:     2,
		Ratios:           map[string]int{"dns": 3, "http": 2, "error": 4},
		TrimUnit:         100,
		CredentialWindow: 10,
	})
	if err != nil {
		t.Fatalf("NewResponseAmplificationCap() error = %v", err)
	}
	m.SetNow(100)
	return m
}

func registerPeer(t *testing.T, m *impl.ResponseAmplificationCap, peerID, address string) impl.PeerState {
	t.Helper()
	peer, err := m.RegisterPeer(peerID, address)
	if err != nil {
		t.Fatalf("RegisterPeer(%q, %q) error = %v", peerID, address, err)
	}
	return peer
}

func issueCredential(t *testing.T, m *impl.ResponseAmplificationCap, credentialID, peerID string) impl.ValidationCredential {
	t.Helper()
	cred, err := m.IssueCredential(credentialID, peerID)
	if err != nil {
		t.Fatalf("IssueCredential(%q, %q) error = %v", credentialID, peerID, err)
	}
	return cred
}

func verifyPeer(t *testing.T, m *impl.ResponseAmplificationCap, peerID, address string) {
	t.Helper()
	registerPeer(t, m, peerID, address)
	cred := issueCredential(t, m, "cred-"+peerID, peerID)
	if _, err := m.RedeemCredential(cred.ID, address); err != nil {
		t.Fatalf("RedeemCredential(%q, %q) error = %v", cred.ID, address, err)
	}
}

func TestNewValidatesAmplificationConfig(t *testing.T) {
	_, err := impl.NewResponseAmplificationCap(impl.AmplificationConfig{
		MaxPeers:         4,
		MaxRatio:         3,
		DefaultRatio:     2,
		Ratios:           map[string]int{"dns": 5},
		TrimUnit:         100,
		CredentialWindow: 10,
	})
	if !errors.Is(err, impl.ErrRatioCeiling) {
		t.Fatalf("ratio above ceiling error = %v, want ErrRatioCeiling", err)
	}
	_, err = impl.NewResponseAmplificationCap(impl.AmplificationConfig{
		MaxRatio:         3,
		DefaultRatio:     2,
		Ratios:           map[string]int{"dns": 3},
		TrimUnit:         100,
		CredentialWindow: 10,
	})
	if !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("missing peer limit error = %v, want ErrInvalidConfig", err)
	}
	m := newCapModule(t)
	cfg := m.Config()
	if cfg.MaxRatio != 4 || cfg.TrimUnit != 100 || cfg.CredentialWindow != 10 || cfg.Ratios["dns"] != 3 {
		t.Fatalf("Config() = %+v, want declared limits", cfg)
	}
}

func TestRegisterPeerValidationAndLimit(t *testing.T) {
	m := newCapModule(t)
	if _, err := m.RegisterPeer("  ", "10.0.0.1"); !errors.Is(err, impl.ErrInvalidPeer) {
		t.Fatalf("blank peer error = %v, want ErrInvalidPeer", err)
	}
	if _, err := m.RegisterPeer("peer-a", " "); !errors.Is(err, impl.ErrInvalidPeer) {
		t.Fatalf("blank address error = %v, want ErrInvalidPeer", err)
	}
	peer := registerPeer(t, m, "peer-a", "10.0.0.1")
	if peer.State != impl.PeerUnverified || peer.Address != "10.0.0.1" || peer.Revision != 0 {
		t.Fatalf("new peer = %+v, want unverified at 10.0.0.1 revision 0", peer)
	}
	if _, err := m.RegisterPeer("peer-a", "10.0.0.1"); !errors.Is(err, impl.ErrPeerExists) {
		t.Fatalf("duplicate peer error = %v, want ErrPeerExists", err)
	}
	if got, ok := m.PeerStateOf("peer-a"); !ok || got.State != impl.PeerUnverified {
		t.Fatalf("PeerStateOf(peer-a) = %+v, %v; want unverified", got, ok)
	}
	limited, err := impl.NewResponseAmplificationCap(impl.AmplificationConfig{
		MaxPeers:         1,
		MaxRatio:         4,
		DefaultRatio:     2,
		Ratios:           map[string]int{"dns": 3},
		TrimUnit:         100,
		CredentialWindow: 10,
	})
	if err != nil {
		t.Fatalf("limited NewResponseAmplificationCap() error = %v", err)
	}
	limited.SetNow(100)
	registerPeer(t, limited, "only", "10.0.0.2")
	if _, err := limited.RegisterPeer("second", "10.0.0.3"); !errors.Is(err, impl.ErrPeerLimit) {
		t.Fatalf("peer over limit error = %v, want ErrPeerLimit", err)
	}
}

func TestIssueCredentialBindsAddressAndWindow(t *testing.T) {
	m := newCapModule(t)
	registerPeer(t, m, "peer-a", "10.0.0.1")
	cred := issueCredential(t, m, "cred-1", "peer-a")
	if cred.Address != "10.0.0.1" || cred.IssuedAt != 100 || cred.ExpiresAt != 110 || cred.State != impl.CredentialValid {
		t.Fatalf("credential = %+v, want 10.0.0.1 issue 100 expire 110 valid", cred)
	}
	if got, ok := m.PeerStateOf("peer-a"); !ok || got.State != impl.PeerCredentialIssued {
		t.Fatalf("peer after issue = %+v, %v; want credential_issued", got, ok)
	}
	if _, err := m.IssueCredential("cred-1", "peer-a"); !errors.Is(err, impl.ErrCredentialExists) {
		t.Fatalf("duplicate credential error = %v, want ErrCredentialExists", err)
	}
	if _, err := m.IssueCredential("cred-2", "peer-missing"); !errors.Is(err, impl.ErrPeerNotFound) {
		t.Fatalf("unknown peer error = %v, want ErrPeerNotFound", err)
	}
	if _, err := m.IssueCredential(" ", "peer-a"); !errors.Is(err, impl.ErrInvalidCredential) {
		t.Fatalf("blank credential error = %v, want ErrInvalidCredential", err)
	}
	if got, ok := m.CredentialOf("cred-1"); !ok || got.State != impl.CredentialValid {
		t.Fatalf("CredentialOf(cred-1) = %+v, %v; want valid", got, ok)
	}
}

func TestRedeemCredentialVerifiesPeer(t *testing.T) {
	m := newCapModule(t)
	registerPeer(t, m, "peer-a", "10.0.0.1")
	issueCredential(t, m, "cred-1", "peer-a")
	peer, err := m.RedeemCredential("cred-1", "10.0.0.1")
	if err != nil {
		t.Fatalf("RedeemCredential() error = %v", err)
	}
	if peer.State != impl.PeerVerified {
		t.Fatalf("peer after redeem = %+v, want verified", peer)
	}
	if got, ok := m.CredentialOf("cred-1"); !ok || got.State != impl.CredentialRedeemed {
		t.Fatalf("credential after redeem = %+v, %v; want redeemed", got, ok)
	}
	again, err := m.RedeemCredential("cred-1", "10.0.0.1")
	if err != nil {
		t.Fatalf("second RedeemCredential() error = %v", err)
	}
	if again.State != impl.PeerVerified {
		t.Fatalf("peer after second redeem = %+v, want verified", again)
	}
}

func TestRedeemCredentialRejectsWrongAddress(t *testing.T) {
	m := newCapModule(t)
	registerPeer(t, m, "peer-a", "10.0.0.1")
	issueCredential(t, m, "cred-1", "peer-a")
	if _, err := m.RedeemCredential("cred-1", "10.0.0.9"); !errors.Is(err, impl.ErrAddressMismatch) {
		t.Fatalf("wrong address error = %v, want ErrAddressMismatch", err)
	}
	if got, ok := m.PeerStateOf("peer-a"); !ok || got.State != impl.PeerCredentialIssued {
		t.Fatalf("peer after mismatch = %+v, %v; want credential_issued", got, ok)
	}
	if got, ok := m.CredentialOf("cred-1"); !ok || got.State != impl.CredentialValid {
		t.Fatalf("credential after mismatch = %+v, %v; want still valid", got, ok)
	}
	if _, err := m.RedeemCredential("cred-1", "10.0.0.1"); err != nil {
		t.Fatalf("RedeemCredential() with bound address error = %v", err)
	}
	if got, ok := m.PeerStateOf("peer-a"); !ok || got.State != impl.PeerVerified {
		t.Fatalf("peer after correct address = %+v, %v; want verified", got, ok)
	}
}

func TestRedeemCredentialRejectsExpired(t *testing.T) {
	m := newCapModule(t)
	registerPeer(t, m, "peer-a", "10.0.0.1")
	issueCredential(t, m, "cred-1", "peer-a")
	m.SetNow(110)
	if _, err := m.RedeemCredential("cred-1", "10.0.0.1"); !errors.Is(err, impl.ErrCredentialExpired) {
		t.Fatalf("expired redeem error = %v, want ErrCredentialExpired", err)
	}
	if got, ok := m.CredentialOf("cred-1"); !ok || got.State != impl.CredentialExpired {
		t.Fatalf("expired credential = %+v, %v; want expired", got, ok)
	}
	if got, ok := m.PeerStateOf("peer-a"); !ok || got.State != impl.PeerCredentialIssued {
		t.Fatalf("peer after expired redeem = %+v, %v; want credential_issued", got, ok)
	}
	m.SetNow(120)
	if _, err := m.RedeemCredential("cred-1", "10.0.0.1"); !errors.Is(err, impl.ErrCredentialExpired) {
		t.Fatalf("late expired redeem error = %v, want ErrCredentialExpired", err)
	}
}

func TestPromoteTrustedRequiresVerified(t *testing.T) {
	m := newCapModule(t)
	registerPeer(t, m, "peer-a", "10.0.0.1")
	if _, err := m.PromoteTrusted("peer-a"); !errors.Is(err, impl.ErrPeerNotVerified) {
		t.Fatalf("unverified promote error = %v, want ErrPeerNotVerified", err)
	}
	issueCredential(t, m, "cred-1", "peer-a")
	if _, err := m.PromoteTrusted("peer-a"); !errors.Is(err, impl.ErrPeerNotVerified) {
		t.Fatalf("issued promote error = %v, want ErrPeerNotVerified", err)
	}
	if _, err := m.RedeemCredential("cred-1", "10.0.0.1"); err != nil {
		t.Fatalf("RedeemCredential() error = %v", err)
	}
	peer, err := m.PromoteTrusted("peer-a")
	if err != nil {
		t.Fatalf("verified promote error = %v", err)
	}
	if peer.State != impl.PeerTrusted {
		t.Fatalf("promoted peer = %+v, want trusted", peer)
	}
	again, err := m.PromoteTrusted("peer-a")
	if err != nil {
		t.Fatalf("repeat promote error = %v", err)
	}
	if again.State != impl.PeerTrusted {
		t.Fatalf("repeat promote = %+v, want trusted", again)
	}
}

func TestUnverifiedResponseTrimmedToRatio(t *testing.T) {
	m := newCapModule(t)
	registerPeer(t, m, "peer-a", "10.0.0.1")
	decision, err := m.AdmitResponse("peer-a", "dns", 1000, 5000, "digest-x")
	if err != nil {
		t.Fatalf("AdmitResponse() error = %v", err)
	}
	if decision.AllowedBytes != 3000 || decision.TrimmedBytes != 2000 || !decision.Trimmed {
		t.Fatalf("trimmed decision = %+v, want allowed 3000 trimmed 2000", decision)
	}
	if decision.Verified || decision.Reason != impl.DecisionReasonTrimmed {
		t.Fatalf("trimmed decision = %+v, want unverified with trimmed reason", decision)
	}
	if decision.OfferedBytes != 5000 || decision.RequestBytes != 1000 {
		t.Fatalf("trimmed decision sizes = %+v, want request 1000 offered 5000", decision)
	}
	plain, err := m.AdmitResponse("peer-a", "dns", 1000, 2500, "digest-y")
	if err != nil {
		t.Fatalf("AdmitResponse() within cap error = %v", err)
	}
	if plain.AllowedBytes != 2500 || plain.TrimmedBytes != 0 || plain.Trimmed {
		t.Fatalf("within cap decision = %+v, want full 2500 without trim", plain)
	}
	if plain.Reason != impl.DecisionReasonWithinCap {
		t.Fatalf("within cap reason = %q, want %q", plain.Reason, impl.DecisionReasonWithinCap)
	}
}

func TestTrimRoundsDownToWholeUnit(t *testing.T) {
	m, err := impl.NewResponseAmplificationCap(impl.AmplificationConfig{
		MaxPeers:         4,
		MaxRatio:         4,
		DefaultRatio:     2,
		Ratios:           map[string]int{"dns": 3, "ping": 1},
		TrimUnit:         512,
		CredentialWindow: 10,
	})
	if err != nil {
		t.Fatalf("NewResponseAmplificationCap() error = %v", err)
	}
	m.SetNow(100)
	registerPeer(t, m, "peer-a", "10.0.0.1")
	decision, err := m.AdmitResponse("peer-a", "dns", 1000, 5000, "d1")
	if err != nil {
		t.Fatalf("AdmitResponse(dns) error = %v", err)
	}
	if decision.AllowedBytes != 2560 || decision.TrimmedBytes != 2440 {
		t.Fatalf("rounded decision = %+v, want allowed 2560 trimmed 2440", decision)
	}
	tiny, err := m.AdmitResponse("peer-a", "ping", 10, 600, "d2")
	if err != nil {
		t.Fatalf("AdmitResponse(ping) error = %v", err)
	}
	if tiny.AllowedBytes != 0 || tiny.TrimmedBytes != 600 || !tiny.Trimmed {
		t.Fatalf("below unit decision = %+v, want allowed 0 trimmed 600", tiny)
	}
}

func TestVerifiedPeerResponseNotCapped(t *testing.T) {
	m := newCapModule(t)
	verifyPeer(t, m, "peer-a", "10.0.0.1")
	decision, err := m.AdmitResponse("peer-a", "dns", 10, 900000, "big")
	if err != nil {
		t.Fatalf("AdmitResponse() error = %v", err)
	}
	if decision.AllowedBytes != 900000 || decision.Trimmed || decision.TrimmedBytes != 0 {
		t.Fatalf("verified decision = %+v, want full 900000", decision)
	}
	if !decision.Verified || decision.Reason != impl.DecisionReasonVerified {
		t.Fatalf("verified decision = %+v, want verified reason", decision)
	}
	if got := m.TrimRecords(); len(got) != 0 {
		t.Fatalf("trim records = %d, want none", len(got))
	}
	verifyPeer(t, m, "peer-b", "10.0.0.2")
	if _, err := m.PromoteTrusted("peer-b"); err != nil {
		t.Fatalf("PromoteTrusted(peer-b) error = %v", err)
	}
	trusted, err := m.AdmitResponse("peer-b", "dns", 10, 800000, "big-2")
	if err != nil {
		t.Fatalf("AdmitResponse(trusted) error = %v", err)
	}
	if trusted.AllowedBytes != 800000 || trusted.Trimmed {
		t.Fatalf("trusted decision = %+v, want full 800000", trusted)
	}
}

func TestAdmitResponseValidation(t *testing.T) {
	m := newCapModule(t)
	if _, err := m.AdmitResponse("peer-missing", "dns", 100, 100, "d"); !errors.Is(err, impl.ErrPeerNotFound) {
		t.Fatalf("unknown peer error = %v, want ErrPeerNotFound", err)
	}
	registerPeer(t, m, "peer-a", "10.0.0.1")
	if _, err := m.AdmitResponse("peer-a", "dns", 0, 100, "d"); !errors.Is(err, impl.ErrInvalidSize) {
		t.Fatalf("zero request error = %v, want ErrInvalidSize", err)
	}
	if _, err := m.AdmitResponse("peer-a", "dns", -5, 100, "d"); !errors.Is(err, impl.ErrInvalidSize) {
		t.Fatalf("negative request error = %v, want ErrInvalidSize", err)
	}
	if _, err := m.AdmitResponse("peer-a", "dns", 10, -1, "d"); !errors.Is(err, impl.ErrInvalidSize) {
		t.Fatalf("negative offered error = %v, want ErrInvalidSize", err)
	}
	if _, err := m.AdmitResponse("peer-a", "smtp", 10, 100, "d"); !errors.Is(err, impl.ErrUnknownKind) {
		t.Fatalf("unknown kind error = %v, want ErrUnknownKind", err)
	}
}

func TestTrimRecordsFollowAdmissionOrder(t *testing.T) {
	m := newCapModule(t)
	registerPeer(t, m, "peer-a", "10.0.0.1")
	registerPeer(t, m, "peer-b", "10.0.0.2")
	if _, err := m.AdmitResponse("peer-a", "dns", 1000, 5000, "a1"); err != nil {
		t.Fatalf("first admission error = %v", err)
	}
	if _, err := m.AdmitResponse("peer-a", "dns", 1000, 4000, "a2"); err != nil {
		t.Fatalf("second admission error = %v", err)
	}
	if _, err := m.AdmitResponse("peer-b", "http", 1000, 3000, "b1"); err != nil {
		t.Fatalf("third admission error = %v", err)
	}
	records := m.TrimRecords()
	if len(records) != 3 {
		t.Fatalf("trim records = %d, want 3", len(records))
	}
	if records[0].PeerID != "peer-a" || records[1].PeerID != "peer-a" || records[2].PeerID != "peer-b" {
		t.Fatalf("trim record order = %v, want peer-a, peer-a, peer-b", []string{records[0].PeerID, records[1].PeerID, records[2].PeerID})
	}
	if records[0].Sequence >= records[1].Sequence || records[1].Sequence >= records[2].Sequence {
		t.Fatalf("trim record sequences = %d %d %d, want increasing", records[0].Sequence, records[1].Sequence, records[2].Sequence)
	}
	for i, record := range records {
		if record.TrimmedBytes != record.OfferedBytes-record.AllowedBytes {
			t.Fatalf("record %d trimmed = %d, want offered %d minus allowed %d", i, record.TrimmedBytes, record.OfferedBytes, record.AllowedBytes)
		}
	}
	if _, err := m.AdmitResponse("peer-b", "http", 1000, 1900, "b2"); err != nil {
		t.Fatalf("within cap admission error = %v", err)
	}
	if len(m.TrimRecords()) != 3 {
		t.Fatalf("trim records after within cap = %d, want 3", len(m.TrimRecords()))
	}
}

func TestConcurrentAdmissionsKeepTrimLogWhole(t *testing.T) {
	m := newCapModule(t)
	registerPeer(t, m, "peer-a", "10.0.0.1")
	const workers = 32
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := m.AdmitResponse("peer-a", "dns", 1000, 5000, "same")
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent AdmitResponse error = %v", err)
		}
	}
	records := m.TrimRecords()
	if len(records) != workers {
		t.Fatalf("trim records = %d, want %d", len(records), workers)
	}
	for i, record := range records {
		if record.AllowedBytes != 3000 || record.TrimmedBytes != 2000 {
			t.Fatalf("record %d = %+v, want allowed 3000 trimmed 2000", i, record)
		}
	}
}

func TestSnapshotRestoreKeepsVerification(t *testing.T) {
	m := newCapModule(t)
	verifyPeer(t, m, "peer-a", "10.0.0.1")
	registerPeer(t, m, "peer-b", "10.0.0.2")
	issueCredential(t, m, "cred-b", "peer-b")
	if _, err := m.AdmitResponse("peer-b", "dns", 1000, 5000, "trim-b"); err != nil {
		t.Fatalf("AdmitResponse(peer-b) error = %v", err)
	}
	data, err := m.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() error = %v", err)
	}
	restored := newCapModule(t)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore() error = %v", err)
	}
	if got, ok := restored.PeerStateOf("peer-a"); !ok || got.State != impl.PeerVerified {
		t.Fatalf("restored peer-a = %+v, %v; want verified", got, ok)
	}
	if got, ok := restored.PeerStateOf("peer-b"); !ok || got.State != impl.PeerCredentialIssued {
		t.Fatalf("restored peer-b = %+v, %v; want credential_issued", got, ok)
	}
	if _, err := restored.PromoteTrusted("peer-b"); !errors.Is(err, impl.ErrPeerNotVerified) {
		t.Fatalf("restored promote error = %v, want ErrPeerNotVerified", err)
	}
	if got := restored.TrimRecords(); len(got) != 1 {
		t.Fatalf("restored trim records = %d, want 1", len(got))
	}
	full, err := restored.AdmitResponse("peer-a", "dns", 10, 900000, "big")
	if err != nil {
		t.Fatalf("restored verified admission error = %v", err)
	}
	if full.AllowedBytes != 900000 || full.Trimmed {
		t.Fatalf("restored verified decision = %+v, want full", full)
	}
	trimmed, err := restored.AdmitResponse("peer-b", "dns", 1000, 5000, "trim-b-2")
	if err != nil {
		t.Fatalf("restored unverified admission error = %v", err)
	}
	if !trimmed.Trimmed || trimmed.AllowedBytes != 3000 {
		t.Fatalf("restored unverified decision = %+v, want trimmed to 3000", trimmed)
	}
}

func TestRestoreRejectsMalformedPayload(t *testing.T) {
	m := newCapModule(t)
	registerPeer(t, m, "peer-a", "10.0.0.1")
	if err := m.Restore([]byte("not-json")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("broken payload error = %v, want ErrBadSnapshot", err)
	}
	if err := m.Restore([]byte("{}")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("empty object error = %v, want ErrBadSnapshot", err)
	}
	if err := m.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil payload error = %v, want ErrBadSnapshot", err)
	}
	if got, ok := m.PeerStateOf("peer-a"); !ok || got.State != impl.PeerUnverified {
		t.Fatalf("peer after bad restore = %+v, %v; want unverified", got, ok)
	}
}

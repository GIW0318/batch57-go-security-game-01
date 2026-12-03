package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch57-go-safety-net-07"
)

var earlyNow = time.Date(2026, 8, 3, 9, 0, 0, 0, time.UTC)

func newAdmission() *impl.EarlyDataAdmission {
	module := impl.NewEarlyDataAdmission(impl.AdmissionConfig{
		MaxEarlyBytes:  4096,
		MaxLifetime:    time.Hour,
		MaxCredentials: 6,
		MaxConnections: 6,
	})
	module.SetNow(earlyNow)
	return module
}

func issueCredential(t *testing.T, module *impl.EarlyDataAdmission, credentialID, digest string) impl.Credential {
	t.Helper()
	credential, err := module.IssueCredential(credentialID, "subject-"+credentialID, digest, time.Hour)
	if err != nil {
		t.Fatalf("IssueCredential(%q) failed: %v", credentialID, err)
	}
	return credential
}

func openConnection(t *testing.T, module *impl.EarlyDataAdmission, connectionID string) impl.Connection {
	t.Helper()
	connection, err := module.OpenConnection(connectionID)
	if err != nil {
		t.Fatalf("OpenConnection(%q) failed: %v", connectionID, err)
	}
	return connection
}

func requireCredential(t *testing.T, module *impl.EarlyDataAdmission, credentialID string) impl.Credential {
	t.Helper()
	credential, ok := module.CredentialOf(credentialID)
	if !ok {
		t.Fatalf("CredentialOf(%q) not found", credentialID)
	}
	return credential
}

func requireConnection(t *testing.T, module *impl.EarlyDataAdmission, connectionID string) impl.Connection {
	t.Helper()
	connection, ok := module.ConnectionOf(connectionID)
	if !ok {
		t.Fatalf("ConnectionOf(%q) not found", connectionID)
	}
	return connection
}

func TestIssueCredentialValidation(t *testing.T) {
	module := newAdmission()
	cfg := module.Config()
	if cfg.MaxEarlyBytes != 4096 || cfg.MaxLifetime != time.Hour || cfg.MaxCredentials != 6 || cfg.MaxConnections != 6 {
		t.Fatalf("Config() = %+v, want the constructed limits", cfg)
	}
	if _, err := module.IssueCredential("  ", "subject", "digest", time.Hour); !errors.Is(err, impl.ErrInvalidCredential) {
		t.Fatalf("blank credential error = %v, want ErrInvalidCredential", err)
	}
	if _, err := module.IssueCredential("c1", " ", "digest", time.Hour); !errors.Is(err, impl.ErrInvalidCredential) {
		t.Fatalf("blank subject error = %v, want ErrInvalidCredential", err)
	}
	if _, err := module.IssueCredential("c1", "subject", " ", time.Hour); !errors.Is(err, impl.ErrInvalidCredential) {
		t.Fatalf("blank digest error = %v, want ErrInvalidCredential", err)
	}
	if _, err := module.IssueCredential("c1", "subject", "digest", 0); !errors.Is(err, impl.ErrInvalidLifetime) {
		t.Fatalf("zero lifetime error = %v, want ErrInvalidLifetime", err)
	}
	if _, err := module.IssueCredential("c1", "subject", "digest", 2*time.Hour); !errors.Is(err, impl.ErrInvalidLifetime) {
		t.Fatalf("oversized lifetime error = %v, want ErrInvalidLifetime", err)
	}
	credential := issueCredential(t, module, "c1", "digest-a")
	if credential.State != impl.CredentialIssued || !credential.ExpiresAt.Equal(earlyNow.Add(time.Hour)) {
		t.Fatalf("issued credential = %+v, want issued for one hour", credential)
	}
	if _, err := module.IssueCredential("c1", "subject", "digest-a", time.Hour); !errors.Is(err, impl.ErrCredentialExists) {
		t.Fatalf("duplicate credential error = %v, want ErrCredentialExists", err)
	}
	limited := impl.NewEarlyDataAdmission(impl.AdmissionConfig{
		MaxEarlyBytes: 4096, MaxLifetime: time.Hour, MaxCredentials: 1, MaxConnections: 1,
	})
	limited.SetNow(earlyNow)
	issueCredential(t, limited, "a", "digest-a")
	if _, err := limited.IssueCredential("b", "subject", "digest-b", time.Hour); !errors.Is(err, impl.ErrCredentialLimit) {
		t.Fatalf("credential over limit error = %v, want ErrCredentialLimit", err)
	}
}

func TestOpenConnectionValidation(t *testing.T) {
	module := newAdmission()
	if _, err := module.OpenConnection("  "); !errors.Is(err, impl.ErrInvalidConnection) {
		t.Fatalf("blank connection error = %v, want ErrInvalidConnection", err)
	}
	connection := openConnection(t, module, "k1")
	if connection.State != impl.ConnectionHandshake {
		t.Fatalf("new connection = %+v, want handshaking", connection)
	}
	if _, err := module.OpenConnection("k1"); !errors.Is(err, impl.ErrConnectionExists) {
		t.Fatalf("duplicate connection error = %v, want ErrConnectionExists", err)
	}
	limited := impl.NewEarlyDataAdmission(impl.AdmissionConfig{
		MaxEarlyBytes: 4096, MaxLifetime: time.Hour, MaxCredentials: 1, MaxConnections: 1,
	})
	limited.SetNow(earlyNow)
	openConnection(t, limited, "a")
	if _, err := limited.OpenConnection("b"); !errors.Is(err, impl.ErrConnectionLimit) {
		t.Fatalf("connection over limit error = %v, want ErrConnectionLimit", err)
	}
}

func TestPresentAccepted(t *testing.T) {
	module := newAdmission()
	issueCredential(t, module, "c1", "digest-a")
	openConnection(t, module, "k1")
	admission, err := module.Present("k1", "c1", "digest-a", 1024)
	if err != nil {
		t.Fatalf("Present failed: %v", err)
	}
	if !admission.Accepted || admission.State != impl.AdmissionAccepted || admission.Bytes != 1024 || admission.CredentialID != "c1" {
		t.Fatalf("admission = %+v, want accepted with 1024 bytes", admission)
	}
	if credential := requireCredential(t, module, "c1"); credential.State != impl.CredentialConsumed {
		t.Fatalf("credential after presentation = %q, want consumed", credential.State)
	}
	connection := requireConnection(t, module, "k1")
	if connection.Admission != impl.AdmissionAccepted || connection.Bytes != 1024 {
		t.Fatalf("connection after presentation = %+v, want an accepted admission", connection)
	}
}

func TestPresentParamMismatch(t *testing.T) {
	module := newAdmission()
	issueCredential(t, module, "c1", "digest-a")
	openConnection(t, module, "k1")
	if _, err := module.Present("k1", "c1", "digest-b", 128); !errors.Is(err, impl.ErrUnauthorized) {
		t.Fatalf("mismatched parameter error = %v, want ErrUnauthorized", err)
	}
	if credential := requireCredential(t, module, "c1"); credential.State != impl.CredentialIssued {
		t.Fatalf("credential after mismatch = %q, want issued", credential.State)
	}
	if _, ok := module.AdmissionOf("k1"); ok {
		t.Fatalf("mismatched presentation must not be recorded")
	}
	admission, err := module.Present("k1", "c1", "digest-a", 128)
	if err != nil || !admission.Accepted {
		t.Fatalf("valid presentation after mismatch = %+v, %v; want accepted", admission, err)
	}
}

func TestPresentReplayOnSecondConnection(t *testing.T) {
	module := newAdmission()
	issueCredential(t, module, "c1", "digest-a")
	openConnection(t, module, "k1")
	if _, err := module.Present("k1", "c1", "digest-a", 64); err != nil {
		t.Fatalf("first Present failed: %v", err)
	}
	openConnection(t, module, "k2")
	if _, err := module.Present("k2", "c1", "digest-a", 64); !errors.Is(err, impl.ErrCredentialConsumed) {
		t.Fatalf("replayed credential error = %v, want ErrCredentialConsumed", err)
	}
	if connection := requireConnection(t, module, "k2"); connection.Admission != "" {
		t.Fatalf("replay connection = %+v, want no admission", connection)
	}
}

func TestPresentExpiredCredential(t *testing.T) {
	module := newAdmission()
	issueCredential(t, module, "c1", "digest-a")
	openConnection(t, module, "k1")
	module.SetNow(earlyNow.Add(time.Hour))
	if _, err := module.Present("k1", "c1", "digest-a", 32); !errors.Is(err, impl.ErrCredentialExpired) {
		t.Fatalf("expired credential error = %v, want ErrCredentialExpired", err)
	}
	if credential := requireCredential(t, module, "c1"); credential.State != impl.CredentialIssued {
		t.Fatalf("expired credential state = %q, want issued", credential.State)
	}
}

func TestPresentRetiredCredential(t *testing.T) {
	module := newAdmission()
	issueCredential(t, module, "c1", "digest-a")
	openConnection(t, module, "k1")
	retired, err := module.RetireCredential("c1")
	if err != nil {
		t.Fatalf("RetireCredential failed: %v", err)
	}
	if retired.State != impl.CredentialRetired {
		t.Fatalf("retired credential = %+v, want retired", retired)
	}
	if _, err := module.Present("k1", "c1", "digest-a", 32); !errors.Is(err, impl.ErrCredentialRetired) {
		t.Fatalf("retired credential presentation error = %v, want ErrCredentialRetired", err)
	}
}

func TestPresentOverLimitDiscardsWholeBatch(t *testing.T) {
	module := newAdmission()
	issueCredential(t, module, "c1", "digest-a")
	openConnection(t, module, "k1")
	admission, err := module.Present("k1", "c1", "digest-a", 5000)
	if !errors.Is(err, impl.ErrEarlyDataLimit) {
		t.Fatalf("over limit error = %v, want ErrEarlyDataLimit", err)
	}
	if admission.Accepted || admission.State != impl.AdmissionDiscarded || admission.Reason != impl.ReasonOverLimit || admission.Bytes != 0 {
		t.Fatalf("over limit admission = %+v, want a discarded batch", admission)
	}
	if credential := requireCredential(t, module, "c1"); credential.State != impl.CredentialConsumed {
		t.Fatalf("credential after over limit = %q, want consumed", credential.State)
	}
	connection, err := module.CompleteHandshake("k1")
	if err != nil {
		t.Fatalf("CompleteHandshake failed: %v", err)
	}
	if connection.State != impl.ConnectionEstablished || connection.Bytes != 0 || connection.Admission != impl.AdmissionDiscarded {
		t.Fatalf("connection after over limit = %+v, want established without committed bytes", connection)
	}
}

func TestCompleteHandshakeCommits(t *testing.T) {
	module := newAdmission()
	issueCredential(t, module, "c1", "digest-a")
	openConnection(t, module, "k1")
	if _, err := module.Present("k1", "c1", "digest-a", 512); err != nil {
		t.Fatalf("Present failed: %v", err)
	}
	connection, err := module.CompleteHandshake("k1")
	if err != nil {
		t.Fatalf("CompleteHandshake failed: %v", err)
	}
	if connection.State != impl.ConnectionEstablished || connection.Admission != impl.AdmissionCommitted || connection.Bytes != 512 {
		t.Fatalf("completed connection = %+v, want established with 512 committed bytes", connection)
	}
	if admission, ok := module.AdmissionOf("k1"); !ok || admission.State != impl.AdmissionCommitted || admission.Bytes != 512 {
		t.Fatalf("AdmissionOf(k1) = %+v, %v; want committed", admission, ok)
	}
	if _, err := module.CompleteHandshake("k1"); !errors.Is(err, impl.ErrConnectionState) {
		t.Fatalf("repeated completion error = %v, want ErrConnectionState", err)
	}
}

func TestFailHandshakeDiscards(t *testing.T) {
	module := newAdmission()
	issueCredential(t, module, "c1", "digest-a")
	openConnection(t, module, "k1")
	if _, err := module.Present("k1", "c1", "digest-a", 256); err != nil {
		t.Fatalf("Present failed: %v", err)
	}
	connection, err := module.FailHandshake("k1")
	if err != nil {
		t.Fatalf("FailHandshake failed: %v", err)
	}
	if connection.State != impl.ConnectionClosed || connection.Admission != impl.AdmissionDiscarded {
		t.Fatalf("failed connection = %+v, want closed with a discarded batch", connection)
	}
	if _, err := module.FailHandshake("k1"); !errors.Is(err, impl.ErrConnectionState) {
		t.Fatalf("repeated failure error = %v, want ErrConnectionState", err)
	}
	if _, err := module.CompleteHandshake("k1"); !errors.Is(err, impl.ErrConnectionState) {
		t.Fatalf("completion after failure error = %v, want ErrConnectionState", err)
	}
}

func TestPresentUnknownsAndInvalidData(t *testing.T) {
	module := newAdmission()
	issueCredential(t, module, "c1", "digest-a")
	openConnection(t, module, "k1")
	if _, err := module.Present("missing", "c1", "digest-a", 10); !errors.Is(err, impl.ErrConnectionNotFound) {
		t.Fatalf("unknown connection error = %v, want ErrConnectionNotFound", err)
	}
	if _, err := module.Present("k1", "missing", "digest-a", 10); !errors.Is(err, impl.ErrCredentialNotFound) {
		t.Fatalf("unknown credential error = %v, want ErrCredentialNotFound", err)
	}
	if _, err := module.Present("k1", "c1", "digest-a", 0); !errors.Is(err, impl.ErrInvalidData) {
		t.Fatalf("zero byte count error = %v, want ErrInvalidData", err)
	}
	if _, err := module.CompleteHandshake("k1"); err != nil {
		t.Fatalf("completion without early data failed: %v", err)
	}
	if _, err := module.Present("k1", "c1", "digest-a", 10); !errors.Is(err, impl.ErrConnectionState) {
		t.Fatalf("presentation on established connection error = %v, want ErrConnectionState", err)
	}
}

func TestConcurrentDistinctCredentials(t *testing.T) {
	module := newAdmission()
	issueCredential(t, module, "c1", "digest-a")
	issueCredential(t, module, "c2", "digest-b")
	openConnection(t, module, "k1")
	openConnection(t, module, "k2")
	const workers = 2
	credentials := []string{"c1", "c2"}
	connections := []string{"k1", "k2"}
	var group sync.WaitGroup
	failures := make(chan error, workers)
	for i := 0; i < workers; i++ {
		connectionID := connections[i]
		credentialID := credentials[i]
		digest := "digest-a"
		if i == 1 {
			digest = "digest-b"
		}
		group.Add(1)
		go func() {
			defer group.Done()
			if _, err := module.Present(connectionID, credentialID, digest, 100); err != nil {
				failures <- err
			}
		}()
	}
	group.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("concurrent presentation failed: %v", err)
	}
	for _, credentialID := range credentials {
		if credential := requireCredential(t, module, credentialID); credential.State != impl.CredentialConsumed {
			t.Fatalf("credential %q state = %q, want consumed", credentialID, credential.State)
		}
	}
}

func TestCompleteHandshakeWithoutEarlyData(t *testing.T) {
	module := newAdmission()
	openConnection(t, module, "k1")
	connection, err := module.CompleteHandshake("k1")
	if err != nil {
		t.Fatalf("CompleteHandshake failed: %v", err)
	}
	if connection.State != impl.ConnectionEstablished || connection.Admission != "" {
		t.Fatalf("connection = %+v, want established without an admission", connection)
	}
	if _, ok := module.AdmissionOf("k1"); ok {
		t.Fatalf("AdmissionOf(k1) must be absent")
	}
	if _, err := module.FailHandshake("k1"); !errors.Is(err, impl.ErrConnectionState) {
		t.Fatalf("failure after completion error = %v, want ErrConnectionState", err)
	}
}

func TestSnapshotRestoreKeepsAdmissions(t *testing.T) {
	module := newAdmission()
	issueCredential(t, module, "c1", "digest-a")
	issueCredential(t, module, "c2", "digest-b")
	openConnection(t, module, "k1")
	if _, err := module.Present("k1", "c1", "digest-a", 100); err != nil {
		t.Fatalf("Present failed: %v", err)
	}
	if _, err := module.CompleteHandshake("k1"); err != nil {
		t.Fatalf("CompleteHandshake failed: %v", err)
	}
	data, err := module.Snapshot()
	if err != nil || len(data) == 0 {
		t.Fatalf("Snapshot() = %d bytes, %v; want data", len(data), err)
	}
	restored := newAdmission()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore() failed: %v", err)
	}
	connection := requireConnection(t, restored, "k1")
	if connection.State != impl.ConnectionEstablished || connection.Admission != impl.AdmissionCommitted || connection.Bytes != 100 {
		t.Fatalf("restored connection = %+v, want established with 100 committed bytes", connection)
	}
	openConnection(t, restored, "k2")
	if _, err := restored.Present("k2", "c2", "digest-b", 200); err != nil {
		t.Fatalf("presentation of an unused credential after restore failed: %v", err)
	}
	if err := restored.Restore([]byte("broken-payload")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("corrupt restore error = %v, want ErrBadSnapshot", err)
	}
	if connection := requireConnection(t, restored, "k1"); connection.State != impl.ConnectionEstablished {
		t.Fatalf("state after corrupt restore = %+v, want established", connection)
	}
	if credential := requireCredential(t, restored, "c2"); credential.State != impl.CredentialConsumed {
		t.Fatalf("credential c2 after corrupt restore = %q, want consumed", credential.State)
	}
}

func TestRetireCredentialIsIdempotent(t *testing.T) {
	module := newAdmission()
	issueCredential(t, module, "c1", "digest-a")
	if _, err := module.RetireCredential("c1"); err != nil {
		t.Fatalf("first retirement failed: %v", err)
	}
	retired, err := module.RetireCredential("c1")
	if err != nil || retired.State != impl.CredentialRetired {
		t.Fatalf("second retirement = %+v, %v; want retired", retired, err)
	}
	issueCredential(t, module, "c2", "digest-b")
	openConnection(t, module, "k1")
	if _, err := module.Present("k1", "c2", "digest-b", 16); err != nil {
		t.Fatalf("Present failed: %v", err)
	}
	if _, err := module.RetireCredential("c2"); err != nil {
		t.Fatalf("retirement of consumed credential failed: %v", err)
	}
	openConnection(t, module, "k2")
	if _, err := module.Present("k2", "c2", "digest-b", 16); !errors.Is(err, impl.ErrCredentialRetired) {
		t.Fatalf("presentation of retired credential error = %v, want ErrCredentialRetired", err)
	}
	if _, err := module.RetireCredential("missing"); !errors.Is(err, impl.ErrCredentialNotFound) {
		t.Fatalf("unknown retirement error = %v, want ErrCredentialNotFound", err)
	}
}

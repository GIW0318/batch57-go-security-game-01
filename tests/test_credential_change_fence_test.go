package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-auth-19"
)

func newFenceWith(t *testing.T, cfg impl.FenceConfig) *impl.CredentialChangeFence {
	t.Helper()
	f, err := impl.NewCredentialChangeFence(cfg)
	if err != nil {
		t.Fatalf("NewCredentialChangeFence() error = %v", err)
	}
	f.SetNow(100)
	return f
}

func newFence(t *testing.T) *impl.CredentialChangeFence {
	t.Helper()
	return newFenceWith(t, impl.FenceConfig{MaxAccounts: 4, MaxSessionsPerAccount: 4, MaxWrites: 16})
}

func addAccount(t *testing.T, f *impl.CredentialChangeFence, accountID string) impl.AccountState {
	t.Helper()
	account, err := f.RegisterAccount(accountID)
	if err != nil {
		t.Fatalf("RegisterAccount(%q) error = %v", accountID, err)
	}
	return account
}

func addSession(t *testing.T, f *impl.CredentialChangeFence, sessionID, accountID string) impl.SessionRecord {
	t.Helper()
	session, err := f.RegisterSession(sessionID, accountID)
	if err != nil {
		t.Fatalf("RegisterSession(%q, %q) error = %v", sessionID, accountID, err)
	}
	return session
}

func changeCredential(t *testing.T, f *impl.CredentialChangeFence, accountID, changeID string) impl.ChangeResult {
	t.Helper()
	result, err := f.ChangeCredential(accountID, changeID)
	if err != nil {
		t.Fatalf("ChangeCredential(%q, %q) error = %v", accountID, changeID, err)
	}
	return result
}

func beginWrite(t *testing.T, f *impl.CredentialChangeFence, writeID, sessionID string) impl.WriteRecord {
	t.Helper()
	write, err := f.BeginWrite(writeID, sessionID)
	if err != nil {
		t.Fatalf("BeginWrite(%q, %q) error = %v", writeID, sessionID, err)
	}
	return write
}

func commitWrite(t *testing.T, f *impl.CredentialChangeFence, writeID string) impl.WriteRecord {
	t.Helper()
	write, err := f.CommitWrite(writeID)
	if err != nil {
		t.Fatalf("CommitWrite(%q) error = %v", writeID, err)
	}
	return write
}

func TestRegisterAccountAndSessionValidation(t *testing.T) {
	f := newFence(t)
	if _, err := f.RegisterAccount("  "); !errors.Is(err, impl.ErrInvalidAccount) {
		t.Fatalf("blank account error = %v, want ErrInvalidAccount", err)
	}
	account := addAccount(t, f, "acct-a")
	if account.Epoch != 1 || account.ChangeCount != 0 {
		t.Fatalf("new account = %+v, want epoch 1 without changes", account)
	}
	if _, err := f.RegisterAccount("acct-a"); !errors.Is(err, impl.ErrAccountExists) {
		t.Fatalf("duplicate account error = %v, want ErrAccountExists", err)
	}
	if got, ok := f.AccountStateOf("acct-a"); !ok || got.Epoch != 1 {
		t.Fatalf("AccountStateOf(acct-a) = %+v, %v; want epoch 1", got, ok)
	}
	if _, err := f.RegisterSession("sess-1", "acct-missing"); !errors.Is(err, impl.ErrAccountNotFound) {
		t.Fatalf("unknown account error = %v, want ErrAccountNotFound", err)
	}
	if _, err := f.RegisterSession(" ", "acct-a"); !errors.Is(err, impl.ErrInvalidSession) {
		t.Fatalf("blank session error = %v, want ErrInvalidSession", err)
	}
	session := addSession(t, f, "sess-1", "acct-a")
	if session.State != impl.SessionWritable || session.Epoch != 1 || session.AccountID != "acct-a" {
		t.Fatalf("new session = %+v, want writable at epoch 1", session)
	}
	if _, err := f.RegisterSession("sess-1", "acct-a"); !errors.Is(err, impl.ErrSessionExists) {
		t.Fatalf("duplicate session error = %v, want ErrSessionExists", err)
	}
	if got, ok := f.SessionStateOf("sess-1"); !ok || got.State != impl.SessionWritable {
		t.Fatalf("SessionStateOf(sess-1) = %+v, %v; want writable", got, ok)
	}
}

func TestChangeCredentialAdvancesEpoch(t *testing.T) {
	f := newFence(t)
	addAccount(t, f, "acct-a")
	addSession(t, f, "sess-1", "acct-a")
	addSession(t, f, "sess-2", "acct-a")
	result := changeCredential(t, f, "acct-a", "chg-1")
	if result.PreviousEpoch != 1 || result.Epoch != 2 || result.SessionsQuieted != 2 || result.AppliedAt != 100 {
		t.Fatalf("change result = %+v, want epoch 1 -> 2 with 2 quieted at 100", result)
	}
	account, ok := f.AccountStateOf("acct-a")
	if !ok || account.Epoch != 2 || account.ChangeCount != 1 || account.LastChangeID != "chg-1" {
		t.Fatalf("account after change = %+v, %v; want epoch 2", account, ok)
	}
	for _, id := range []string{"sess-1", "sess-2"} {
		session, ok := f.SessionStateOf(id)
		if !ok || session.State != impl.SessionReadOnly || session.Epoch != 1 {
			t.Fatalf("session %q after change = %+v, %v; want read_only at epoch 1", id, session, ok)
		}
	}
	fresh := addSession(t, f, "sess-3", "acct-a")
	if fresh.Epoch != 2 || fresh.State != impl.SessionWritable {
		t.Fatalf("session after change = %+v, want writable at epoch 2", fresh)
	}
}

func TestOldSessionReadAllowedWriteRejected(t *testing.T) {
	f := newFence(t)
	addAccount(t, f, "acct-a")
	addSession(t, f, "sess-1", "acct-a")
	changeCredential(t, f, "acct-a", "chg-1")
	read, err := f.CheckAccess("sess-1", false)
	if err != nil {
		t.Fatalf("CheckAccess(read) error = %v", err)
	}
	if !read.Allowed || !read.ReadOnly || read.Code != impl.AccessCodeReadOnly {
		t.Fatalf("read decision = %+v, want allowed read_only", read)
	}
	write, err := f.CheckAccess("sess-1", true)
	if err != nil {
		t.Fatalf("CheckAccess(write) error = %v", err)
	}
	if write.Allowed || !write.ReadOnly || write.Code != impl.AccessCodeEpochStale {
		t.Fatalf("write decision = %+v, want denied epoch_stale", write)
	}
	if _, err := f.BeginWrite("w-1", "sess-1"); !errors.Is(err, impl.ErrEpochStale) {
		t.Fatalf("BeginWrite on old session error = %v, want ErrEpochStale", err)
	}
	session, ok := f.SessionStateOf("sess-1")
	if !ok || session.State != impl.SessionReadOnly {
		t.Fatalf("session after attempted write = %+v, %v; want read_only", session, ok)
	}
}

func TestChangeCredentialIsIdempotent(t *testing.T) {
	f := newFence(t)
	addAccount(t, f, "acct-a")
	addSession(t, f, "sess-1", "acct-a")
	first := changeCredential(t, f, "acct-a", "chg-1")
	f.SetNow(200)
	second := changeCredential(t, f, "acct-a", "chg-1")
	if second != first {
		t.Fatalf("second change = %+v, want first result %+v", second, first)
	}
	account, ok := f.AccountStateOf("acct-a")
	if !ok || account.Epoch != 2 || account.ChangeCount != 1 {
		t.Fatalf("account after repeat = %+v, %v; want epoch 2 with one change", account, ok)
	}
	fresh := addSession(t, f, "sess-2", "acct-a")
	if fresh.Epoch != 2 || fresh.State != impl.SessionWritable {
		t.Fatalf("new session after repeat = %+v, want writable at epoch 2", fresh)
	}
	decision, err := f.CheckAccess("sess-2", true)
	if err != nil {
		t.Fatalf("CheckAccess(sess-2) error = %v", err)
	}
	if !decision.Allowed || decision.Code != impl.AccessCodeOK {
		t.Fatalf("new session write decision = %+v, want allowed", decision)
	}
}

func TestChangeCredentialValidation(t *testing.T) {
	f := newFence(t)
	addAccount(t, f, "acct-a")
	addAccount(t, f, "acct-b")
	if _, err := f.ChangeCredential("acct-a", " "); !errors.Is(err, impl.ErrInvalidChange) {
		t.Fatalf("blank change error = %v, want ErrInvalidChange", err)
	}
	if _, err := f.ChangeCredential("acct-missing", "chg-x"); !errors.Is(err, impl.ErrAccountNotFound) {
		t.Fatalf("unknown account error = %v, want ErrAccountNotFound", err)
	}
	changeCredential(t, f, "acct-a", "chg-1")
	if _, err := f.ChangeCredential("acct-b", "chg-1"); !errors.Is(err, impl.ErrChangeConflict) {
		t.Fatalf("reused change id error = %v, want ErrChangeConflict", err)
	}
	account, ok := f.AccountStateOf("acct-b")
	if !ok || account.Epoch != 1 {
		t.Fatalf("acct-b after conflict = %+v, %v; want untouched epoch 1", account, ok)
	}
}

func TestWriteOnCurrentEpochSession(t *testing.T) {
	f := newFence(t)
	addAccount(t, f, "acct-a")
	changeCredential(t, f, "acct-a", "chg-1")
	addSession(t, f, "sess-2", "acct-a")
	write := beginWrite(t, f, "w-1", "sess-2")
	if write.State != impl.WriteAccepted || write.Epoch != 2 || write.ReceivedAt != 100 {
		t.Fatalf("accepted write = %+v, want accepted at epoch 2", write)
	}
	committed := commitWrite(t, f, "w-1")
	if committed.State != impl.WriteCommitted || committed.Epoch != 2 || committed.CommittedAt != 100 {
		t.Fatalf("committed write = %+v, want committed at epoch 2", committed)
	}
	if got, ok := f.WriteStateOf("w-1"); !ok || got.State != impl.WriteCommitted {
		t.Fatalf("WriteStateOf(w-1) = %+v, %v; want committed", got, ok)
	}
}

func TestBeginWriteValidation(t *testing.T) {
	f := newFence(t)
	addAccount(t, f, "acct-a")
	addSession(t, f, "sess-1", "acct-a")
	if _, err := f.BeginWrite("w-1", "sess-missing"); !errors.Is(err, impl.ErrSessionNotFound) {
		t.Fatalf("unknown session error = %v, want ErrSessionNotFound", err)
	}
	if _, err := f.BeginWrite(" ", "sess-1"); !errors.Is(err, impl.ErrInvalidWrite) {
		t.Fatalf("blank write error = %v, want ErrInvalidWrite", err)
	}
	beginWrite(t, f, "w-1", "sess-1")
	if _, err := f.BeginWrite("w-1", "sess-1"); !errors.Is(err, impl.ErrWriteExists) {
		t.Fatalf("duplicate write error = %v, want ErrWriteExists", err)
	}
	changeCredential(t, f, "acct-a", "chg-1")
	if _, err := f.BeginWrite("w-2", "sess-1"); !errors.Is(err, impl.ErrEpochStale) {
		t.Fatalf("write after change error = %v, want ErrEpochStale", err)
	}
}

func TestCommitWriteIdempotentAndStateRules(t *testing.T) {
	f := newFence(t)
	addAccount(t, f, "acct-a")
	addSession(t, f, "sess-1", "acct-a")
	beginWrite(t, f, "w-1", "sess-1")
	first := commitWrite(t, f, "w-1")
	if first.CommittedAt != 100 {
		t.Fatalf("first commit at = %d, want 100", first.CommittedAt)
	}
	f.SetNow(150)
	second := commitWrite(t, f, "w-1")
	if second.CommittedAt != 100 || second.State != impl.WriteCommitted {
		t.Fatalf("second commit = %+v, want same committed record", second)
	}
	beginWrite(t, f, "w-2", "sess-1")
	if _, err := f.RejectWrite("w-2", "policy"); err != nil {
		t.Fatalf("RejectWrite(w-2) error = %v", err)
	}
	if _, err := f.CommitWrite("w-2"); !errors.Is(err, impl.ErrWriteState) {
		t.Fatalf("commit rejected write error = %v, want ErrWriteState", err)
	}
	if _, err := f.CommitWrite("w-missing"); !errors.Is(err, impl.ErrWriteNotFound) {
		t.Fatalf("commit unknown write error = %v, want ErrWriteNotFound", err)
	}
	if _, err := f.RejectWrite("w-missing", "policy"); !errors.Is(err, impl.ErrWriteNotFound) {
		t.Fatalf("reject unknown write error = %v, want ErrWriteNotFound", err)
	}
}

func TestRejectWriteKeepsAcceptedState(t *testing.T) {
	f := newFence(t)
	addAccount(t, f, "acct-a")
	addSession(t, f, "sess-1", "acct-a")
	beginWrite(t, f, "w-1", "sess-1")
	rejected, err := f.RejectWrite("w-1", "invalid payload")
	if err != nil {
		t.Fatalf("RejectWrite(w-1) error = %v", err)
	}
	if rejected.State != impl.WriteRejected || rejected.RejectReason != "invalid payload" || rejected.Epoch != 1 || rejected.CommittedAt != 0 {
		t.Fatalf("rejected write = %+v, want rejected at epoch 1 without commit stamp", rejected)
	}
	again, err := f.RejectWrite("w-1", "other reason")
	if err != nil {
		t.Fatalf("second RejectWrite(w-1) error = %v", err)
	}
	if again.RejectReason != "invalid payload" || again.State != impl.WriteRejected {
		t.Fatalf("second reject = %+v, want the first rejection record", again)
	}
}

func TestRevokeSessionBlocksAccess(t *testing.T) {
	f := newFence(t)
	addAccount(t, f, "acct-a")
	addSession(t, f, "sess-1", "acct-a")
	revoked, err := f.RevokeSession("sess-1")
	if err != nil {
		t.Fatalf("RevokeSession(sess-1) error = %v", err)
	}
	if revoked.State != impl.SessionRevoked {
		t.Fatalf("revoked session = %+v, want revoked", revoked)
	}
	if _, err := f.CheckAccess("sess-1", false); !errors.Is(err, impl.ErrSessionRevoked) {
		t.Fatalf("read after revoke error = %v, want ErrSessionRevoked", err)
	}
	if _, err := f.CheckAccess("sess-1", true); !errors.Is(err, impl.ErrSessionRevoked) {
		t.Fatalf("write after revoke error = %v, want ErrSessionRevoked", err)
	}
	if _, err := f.BeginWrite("w-1", "sess-1"); !errors.Is(err, impl.ErrSessionRevoked) {
		t.Fatalf("BeginWrite after revoke error = %v, want ErrSessionRevoked", err)
	}
	again, err := f.RevokeSession("sess-1")
	if err != nil {
		t.Fatalf("second RevokeSession(sess-1) error = %v", err)
	}
	if again.State != impl.SessionRevoked {
		t.Fatalf("second revoke = %+v, want revoked", again)
	}
}

func TestCheckAccessDecisionFields(t *testing.T) {
	f := newFence(t)
	addAccount(t, f, "acct-a")
	addSession(t, f, "sess-1", "acct-a")
	read, err := f.CheckAccess("sess-1", false)
	if err != nil {
		t.Fatalf("fresh read error = %v", err)
	}
	if !read.Allowed || read.ReadOnly || read.Code != impl.AccessCodeOK {
		t.Fatalf("fresh read = %+v, want allowed ok", read)
	}
	if read.SessionEpoch != 1 || read.AccountEpoch != 1 || read.AccountID != "acct-a" {
		t.Fatalf("fresh read epochs = %+v, want 1 and 1", read)
	}
	write, err := f.CheckAccess("sess-1", true)
	if err != nil {
		t.Fatalf("fresh write error = %v", err)
	}
	if !write.Allowed || write.Code != impl.AccessCodeOK {
		t.Fatalf("fresh write = %+v, want allowed ok", write)
	}
	changeCredential(t, f, "acct-a", "chg-1")
	staleRead, err := f.CheckAccess("sess-1", false)
	if err != nil {
		t.Fatalf("stale read error = %v", err)
	}
	if !staleRead.Allowed || !staleRead.ReadOnly || staleRead.SessionEpoch != 1 || staleRead.AccountEpoch != 2 {
		t.Fatalf("stale read = %+v, want allowed read_only at epochs 1/2", staleRead)
	}
	staleWrite, err := f.CheckAccess("sess-1", true)
	if err != nil {
		t.Fatalf("stale write error = %v", err)
	}
	if staleWrite.Allowed || staleWrite.Code != impl.AccessCodeEpochStale {
		t.Fatalf("stale write = %+v, want denied epoch_stale", staleWrite)
	}
}

func TestFenceLimits(t *testing.T) {
	accountLimited := newFenceWith(t, impl.FenceConfig{MaxAccounts: 1, MaxSessionsPerAccount: 4, MaxWrites: 4})
	addAccount(t, accountLimited, "acct-a")
	if _, err := accountLimited.RegisterAccount("acct-b"); !errors.Is(err, impl.ErrAccountLimit) {
		t.Fatalf("account over limit error = %v, want ErrAccountLimit", err)
	}
	sessionLimited := newFenceWith(t, impl.FenceConfig{MaxAccounts: 2, MaxSessionsPerAccount: 1, MaxWrites: 4})
	addAccount(t, sessionLimited, "acct-a")
	addSession(t, sessionLimited, "sess-1", "acct-a")
	if _, err := sessionLimited.RegisterSession("sess-2", "acct-a"); !errors.Is(err, impl.ErrSessionLimit) {
		t.Fatalf("session over limit error = %v, want ErrSessionLimit", err)
	}
	writeLimited := newFenceWith(t, impl.FenceConfig{MaxAccounts: 2, MaxSessionsPerAccount: 2, MaxWrites: 1})
	addAccount(t, writeLimited, "acct-a")
	addSession(t, writeLimited, "sess-1", "acct-a")
	beginWrite(t, writeLimited, "w-1", "sess-1")
	if _, err := writeLimited.BeginWrite("w-2", "sess-1"); !errors.Is(err, impl.ErrWriteLimit) {
		t.Fatalf("write over limit error = %v, want ErrWriteLimit", err)
	}
}

func TestConcurrentChangeIsSingleStep(t *testing.T) {
	f := newFence(t)
	addAccount(t, f, "acct-a")
	addSession(t, f, "sess-1", "acct-a")
	addSession(t, f, "sess-2", "acct-a")
	const workers = 16
	var wg sync.WaitGroup
	results := make(chan impl.ChangeResult, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			result, err := f.ChangeCredential("acct-a", "chg-1")
			results <- result
			errs <- err
		}()
	}
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent ChangeCredential error = %v", err)
		}
	}
	for result := range results {
		if result.Epoch != 2 || result.PreviousEpoch != 1 || result.SessionsQuieted != 2 {
			t.Fatalf("concurrent change result = %+v, want epoch 1 -> 2 quieting 2", result)
		}
	}
	account, ok := f.AccountStateOf("acct-a")
	if !ok || account.Epoch != 2 || account.ChangeCount != 1 {
		t.Fatalf("account after concurrent changes = %+v, %v; want epoch 2 with one change", account, ok)
	}
	for _, id := range []string{"sess-1", "sess-2"} {
		session, ok := f.SessionStateOf(id)
		if !ok || session.State != impl.SessionReadOnly {
			t.Fatalf("session %q after concurrent changes = %+v, %v; want read_only", id, session, ok)
		}
	}
	fresh := addSession(t, f, "sess-3", "acct-a")
	if fresh.Epoch != 2 {
		t.Fatalf("fresh session epoch = %d, want 2", fresh.Epoch)
	}
}

func TestConcurrentBeginWriteAfterChangeAllStale(t *testing.T) {
	f := newFence(t)
	addAccount(t, f, "acct-a")
	addSession(t, f, "sess-1", "acct-a")
	changeCredential(t, f, "acct-a", "chg-1")
	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			_, err := f.BeginWrite("w-"+string(rune('a'+index)), "sess-1")
			errs <- err
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if !errors.Is(err, impl.ErrEpochStale) {
			t.Fatalf("concurrent BeginWrite error = %v, want ErrEpochStale", err)
		}
	}
	session, ok := f.SessionStateOf("sess-1")
	if !ok || session.State != impl.SessionReadOnly {
		t.Fatalf("session after concurrent writes = %+v, %v; want read_only", session, ok)
	}
	if _, ok := f.WriteStateOf("w-a"); ok {
		t.Fatalf("WriteStateOf(w-a) found, want no write recorded")
	}
}

func TestSnapshotRestoreKeepsEpochsAndWrites(t *testing.T) {
	f := newFence(t)
	addAccount(t, f, "acct-a")
	addSession(t, f, "sess-1", "acct-a")
	beginWrite(t, f, "w-1", "sess-1")
	commitWrite(t, f, "w-1")
	changeCredential(t, f, "acct-a", "chg-1")
	addSession(t, f, "sess-2", "acct-a")
	data, err := f.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() error = %v", err)
	}
	restored := newFence(t)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore() error = %v", err)
	}
	account, ok := restored.AccountStateOf("acct-a")
	if !ok || account.Epoch != 2 {
		t.Fatalf("restored account = %+v, %v; want epoch 2", account, ok)
	}
	old, ok := restored.SessionStateOf("sess-1")
	if !ok || old.State != impl.SessionReadOnly || old.Epoch != 1 {
		t.Fatalf("restored sess-1 = %+v, %v; want read_only at epoch 1", old, ok)
	}
	fresh, ok := restored.SessionStateOf("sess-2")
	if !ok || fresh.State != impl.SessionWritable || fresh.Epoch != 2 {
		t.Fatalf("restored sess-2 = %+v, %v; want writable at epoch 2", fresh, ok)
	}
	write, ok := restored.WriteStateOf("w-1")
	if !ok || write.State != impl.WriteCommitted || write.Epoch != 1 || write.CommittedAt != 100 {
		t.Fatalf("restored write = %+v, %v; want committed at epoch 1", write, ok)
	}
	if _, err := restored.BeginWrite("w-old", "sess-1"); !errors.Is(err, impl.ErrEpochStale) {
		t.Fatalf("restored old session write error = %v, want ErrEpochStale", err)
	}
	if _, err := restored.BeginWrite("w-2", "sess-2"); err != nil {
		t.Fatalf("restored fresh session write error = %v", err)
	}
	if err := restored.Restore([]byte("not-json")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad payload error = %v, want ErrBadSnapshot", err)
	}
	if got, ok := restored.WriteStateOf("w-2"); !ok || got.State != impl.WriteAccepted {
		t.Fatalf("write after bad restore = %+v, %v; want accepted", got, ok)
	}
}

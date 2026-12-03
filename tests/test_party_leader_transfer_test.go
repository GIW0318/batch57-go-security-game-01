package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-dev-26"
)

func newPartyModule() *impl.PartyLeaderTransfer {
	return impl.NewPartyLeaderTransfer(impl.TransferConfig{
		MaxPlayers:       6,
		MaxCandidates:    3,
		OfferWindowTicks: 10,
	})
}

func createParty(t *testing.T, m *impl.PartyLeaderTransfer, partyID, leaderID string) impl.PartyState {
	t.Helper()
	party, err := m.CreateParty(partyID, leaderID)
	if err != nil {
		t.Fatalf("CreateParty(%q, %q) failed: %v", partyID, leaderID, err)
	}
	return party
}

func invitePlayer(t *testing.T, m *impl.PartyLeaderTransfer, partyID, playerID string, atTick int64) impl.PartyState {
	t.Helper()
	party, err := m.InvitePlayer(partyID, playerID, atTick)
	if err != nil {
		t.Fatalf("InvitePlayer(%q, %q) failed: %v", partyID, playerID, err)
	}
	return party
}

func proposeTransfer(t *testing.T, m *impl.PartyLeaderTransfer, partyID string, candidates []string, atTick int64) impl.TransferRecord {
	t.Helper()
	record, err := m.ProposeTransfer(partyID, candidates, atTick)
	if err != nil {
		t.Fatalf("ProposeTransfer(%q) failed: %v", partyID, err)
	}
	return record
}

func offerNext(t *testing.T, m *impl.PartyLeaderTransfer, partyID string, atTick int64) impl.TransferRecord {
	t.Helper()
	record, err := m.OfferNext(partyID, atTick)
	if err != nil {
		t.Fatalf("OfferNext(%q) failed: %v", partyID, err)
	}
	return record
}

func requireTransfer(t *testing.T, m *impl.PartyLeaderTransfer, partyID string) impl.TransferRecord {
	t.Helper()
	record, ok := m.TransferStateOf(partyID)
	if !ok {
		t.Fatalf("TransferStateOf(%q) not found", partyID)
	}
	return record
}

func requireParty(t *testing.T, m *impl.PartyLeaderTransfer, partyID string) impl.PartyState {
	t.Helper()
	party, ok := m.PartyStateOf(partyID)
	if !ok {
		t.Fatalf("PartyStateOf(%q) not found", partyID)
	}
	return party
}

func seedParty(t *testing.T, m *impl.PartyLeaderTransfer, players ...string) {
	t.Helper()
	createParty(t, m, "p-1", "lead")
	for _, player := range players {
		invitePlayer(t, m, "p-1", player, 900)
	}
}

func TestCreatePartyValidation(t *testing.T) {
	m := newPartyModule()
	cfg := m.Config()
	if cfg.MaxPlayers != 6 || cfg.MaxCandidates != 3 || cfg.OfferWindowTicks != 10 {
		t.Fatalf("config = %+v, want the constructor values", cfg)
	}
	if _, err := m.CreateParty("  ", "lead"); !errors.Is(err, impl.ErrInvalidParty) {
		t.Fatalf("blank party error = %v, want ErrInvalidParty", err)
	}
	if _, err := m.CreateParty("p-1", ""); !errors.Is(err, impl.ErrInvalidParty) {
		t.Fatalf("blank leader error = %v, want ErrInvalidParty", err)
	}
	party := createParty(t, m, "p-1", "lead")
	if party.PartyID != "p-1" || party.LeaderID != "lead" || party.InviteFrozen {
		t.Fatalf("new party = %+v, want p-1 led by lead without freeze", party)
	}
	if len(party.Members) != 1 || party.Members[0] != "lead" {
		t.Fatalf("new party members = %v, want [lead]", party.Members)
	}
	if _, err := m.CreateParty("p-1", "other"); !errors.Is(err, impl.ErrPartyExists) {
		t.Fatalf("duplicate party error = %v, want ErrPartyExists", err)
	}
	if _, ok := m.PartyStateOf("p-missing"); ok {
		t.Fatalf("PartyStateOf for unknown party reported found")
	}
}

func TestInviteValidationAndLimit(t *testing.T) {
	m := newPartyModule()
	if _, err := m.InvitePlayer("p-missing", "a", 900); !errors.Is(err, impl.ErrPartyNotFound) {
		t.Fatalf("invite to unknown party error = %v, want ErrPartyNotFound", err)
	}
	createParty(t, m, "p-1", "lead")
	if _, err := m.InvitePlayer("p-1", "  ", 900); !errors.Is(err, impl.ErrInvalidParty) {
		t.Fatalf("blank invite error = %v, want ErrInvalidParty", err)
	}
	party := invitePlayer(t, m, "p-1", "a", 900)
	if len(party.Members) != 2 || party.Members[1] != "a" {
		t.Fatalf("members after first invite = %v, want [lead a]", party.Members)
	}
	if _, err := m.InvitePlayer("p-1", "a", 901); !errors.Is(err, impl.ErrMemberExists) {
		t.Fatalf("duplicate member error = %v, want ErrMemberExists", err)
	}
	for _, player := range []string{"b", "c", "d", "e"} {
		invitePlayer(t, m, "p-1", player, 900)
	}
	if _, err := m.InvitePlayer("p-1", "f", 902); !errors.Is(err, impl.ErrPartyFull) {
		t.Fatalf("party over member limit error = %v, want ErrPartyFull", err)
	}
	if got := requireParty(t, m, "p-1"); len(got.Members) != 6 {
		t.Fatalf("party members = %d, want 6", len(got.Members))
	}
}

func TestProposeTransferValidationAndPending(t *testing.T) {
	m := newPartyModule()
	if _, err := m.ProposeTransfer("p-missing", []string{"a"}, 1000); !errors.Is(err, impl.ErrPartyNotFound) {
		t.Fatalf("propose on unknown party error = %v, want ErrPartyNotFound", err)
	}
	seedParty(t, m, "a", "b", "c", "d")
	if _, err := m.ProposeTransfer("p-1", nil, 1000); !errors.Is(err, impl.ErrInvalidParty) {
		t.Fatalf("empty candidates error = %v, want ErrInvalidParty", err)
	}
	if _, err := m.ProposeTransfer("p-1", []string{"lead"}, 1000); !errors.Is(err, impl.ErrInvalidParty) {
		t.Fatalf("leader candidate error = %v, want ErrInvalidParty", err)
	}
	if _, err := m.ProposeTransfer("p-1", []string{"a", "ghost"}, 1000); !errors.Is(err, impl.ErrInvalidParty) {
		t.Fatalf("unknown candidate error = %v, want ErrInvalidParty", err)
	}
	if _, err := m.ProposeTransfer("p-1", []string{"a", "a"}, 1000); !errors.Is(err, impl.ErrInvalidParty) {
		t.Fatalf("duplicate candidate error = %v, want ErrInvalidParty", err)
	}
	if _, err := m.ProposeTransfer("p-1", []string{"a", "b", "c", "d"}, 1000); !errors.Is(err, impl.ErrCandidateLimit) {
		t.Fatalf("too many candidates error = %v, want ErrCandidateLimit", err)
	}
	record := proposeTransfer(t, m, "p-1", []string{"a", "b"}, 1000)
	if record.State != impl.TransferOffering || record.OriginalLeaderID != "lead" {
		t.Fatalf("proposed transfer = %+v, want offering from lead", record)
	}
	if len(record.Candidates) != 2 || record.Candidates[0] != "a" || record.Candidates[1] != "b" {
		t.Fatalf("candidates = %v, want [a b]", record.Candidates)
	}
	if record.CurrentCandidate != "" {
		t.Fatalf("current candidate = %q, want empty until OfferNext", record.CurrentCandidate)
	}
	if party := requireParty(t, m, "p-1"); !party.InviteFrozen {
		t.Fatalf("party after proposal = %+v, want invites frozen", party)
	}
	if _, err := m.ProposeTransfer("p-1", []string{"c"}, 1001); !errors.Is(err, impl.ErrTransferPending) {
		t.Fatalf("second proposal error = %v, want ErrTransferPending", err)
	}
	if got := requireTransfer(t, m, "p-1"); got.CurrentCandidate != "" || len(got.Candidates) != 2 {
		t.Fatalf("transfer after rejected proposal = %+v, want original record", got)
	}
}

func TestOfferNextStartsFirstCandidate(t *testing.T) {
	m := newPartyModule()
	seedParty(t, m, "a", "b")
	if _, err := m.OfferNext("p-1", 1000); !errors.Is(err, impl.ErrNoTransfer) {
		t.Fatalf("offer without proposal error = %v, want ErrNoTransfer", err)
	}
	proposeTransfer(t, m, "p-1", []string{"a", "b"}, 1000)
	record := offerNext(t, m, "p-1", 1000)
	if record.CurrentCandidate != "a" || record.OfferStartTick != 1000 || record.OfferDeadlineTick != 1010 {
		t.Fatalf("first offer = %+v, want a offered in [1000,1010)", record)
	}
	if record.State != impl.TransferOffering {
		t.Fatalf("state after first offer = %q, want offering", record.State)
	}
	if _, err := m.OfferNext("p-1", 1005); !errors.Is(err, impl.ErrOfferPending) {
		t.Fatalf("offer while live error = %v, want ErrOfferPending", err)
	}
	if got := requireTransfer(t, m, "p-1"); got.CurrentCandidate != "a" || got.OfferDeadlineTick != 1010 {
		t.Fatalf("transfer after rejected offer = %+v, want a still offered", got)
	}
}

func TestAcceptOfferTransfersLeadership(t *testing.T) {
	m := newPartyModule()
	seedParty(t, m, "a", "b")
	proposeTransfer(t, m, "p-1", []string{"a", "b"}, 1000)
	offerNext(t, m, "p-1", 1000)
	record, err := m.AcceptOffer("p-1", "a", 1005)
	if err != nil {
		t.Fatalf("AcceptOffer failed: %v", err)
	}
	if record.State != impl.TransferTransferred || record.NewLeaderID != "a" || record.ResultCode != impl.TransferResultAccepted {
		t.Fatalf("accepted transfer = %+v, want transferred to a", record)
	}
	party := requireParty(t, m, "p-1")
	if party.LeaderID != "a" || party.InviteFrozen {
		t.Fatalf("party after transfer = %+v, want leader a and invites released", party)
	}
	if _, err := m.AcceptOffer("p-1", "a", 1006); !errors.Is(err, impl.ErrNoTransfer) {
		t.Fatalf("accept after transfer error = %v, want ErrNoTransfer", err)
	}
}

func TestDeclineAdvancesOneCandidateAtATime(t *testing.T) {
	m := newPartyModule()
	seedParty(t, m, "a", "b")
	proposeTransfer(t, m, "p-1", []string{"a", "b"}, 1000)
	offerNext(t, m, "p-1", 1000)
	record, err := m.DeclineOffer("p-1", "a", 1001)
	if err != nil {
		t.Fatalf("DeclineOffer failed: %v", err)
	}
	if record.CurrentCandidate != "" || record.State != impl.TransferOffering {
		t.Fatalf("record after decline = %+v, want offering with no active offer", record)
	}
	record = offerNext(t, m, "p-1", 1001)
	if record.CurrentCandidate != "b" || record.OfferStartTick != 1001 || record.OfferDeadlineTick != 1011 {
		t.Fatalf("second offer = %+v, want b offered in [1001,1011)", record)
	}
	record, err = m.AcceptOffer("p-1", "b", 1002)
	if err != nil {
		t.Fatalf("AcceptOffer by second candidate failed: %v", err)
	}
	if record.NewLeaderID != "b" {
		t.Fatalf("new leader = %q, want b", record.NewLeaderID)
	}
}

func TestAllDeclineKeepsOriginalLeader(t *testing.T) {
	m := newPartyModule()
	seedParty(t, m, "a", "b")
	proposeTransfer(t, m, "p-1", []string{"a", "b"}, 1000)
	offerNext(t, m, "p-1", 1000)
	if _, err := m.DeclineOffer("p-1", "a", 1001); err != nil {
		t.Fatalf("first decline failed: %v", err)
	}
	offerNext(t, m, "p-1", 1001)
	record, err := m.DeclineOffer("p-1", "b", 1002)
	if err != nil {
		t.Fatalf("second decline failed: %v", err)
	}
	if record.State != impl.TransferAborted || record.ResultCode != impl.TransferResultAllDeclined {
		t.Fatalf("record after all declines = %+v, want aborted all_declined", record)
	}
	if record.NewLeaderID != "" || record.CurrentCandidate != "" {
		t.Fatalf("aborted record = %+v, want no new leader and no active candidate", record)
	}
	party := requireParty(t, m, "p-1")
	if party.LeaderID != "lead" || party.InviteFrozen {
		t.Fatalf("party after all declines = %+v, want original leader and no freeze", party)
	}
	if _, err := m.OfferNext("p-1", 1003); !errors.Is(err, impl.ErrNoTransfer) {
		t.Fatalf("OfferNext after abort error = %v, want ErrNoTransfer", err)
	}
}

func TestWrongPlayerCannotAnswerOffer(t *testing.T) {
	m := newPartyModule()
	seedParty(t, m, "a", "b")
	proposeTransfer(t, m, "p-1", []string{"a", "b"}, 1000)
	offerNext(t, m, "p-1", 1000)
	if _, err := m.AcceptOffer("p-1", "b", 1001); !errors.Is(err, impl.ErrNotCurrentCandidate) {
		t.Fatalf("accept by wrong player error = %v, want ErrNotCurrentCandidate", err)
	}
	if _, err := m.DeclineOffer("p-1", "lead", 1001); !errors.Is(err, impl.ErrNotCurrentCandidate) {
		t.Fatalf("decline by leader error = %v, want ErrNotCurrentCandidate", err)
	}
	record := requireTransfer(t, m, "p-1")
	if record.CurrentCandidate != "a" || record.State != impl.TransferOffering {
		t.Fatalf("transfer after wrong answer = %+v, want a still offered", record)
	}
	if _, err := m.AcceptOffer("p-missing", "a", 1001); !errors.Is(err, impl.ErrPartyNotFound) {
		t.Fatalf("accept on unknown party error = %v, want ErrPartyNotFound", err)
	}
}

func TestOfferExpiryBoundary(t *testing.T) {
	m := newPartyModule()
	seedParty(t, m, "a", "b")
	proposeTransfer(t, m, "p-1", []string{"a", "b"}, 1000)
	offerNext(t, m, "p-1", 1000)
	if _, err := m.AcceptOffer("p-1", "a", 1010); !errors.Is(err, impl.ErrOfferExpired) {
		t.Fatalf("accept at deadline error = %v, want ErrOfferExpired", err)
	}
	if record := requireTransfer(t, m, "p-1"); record.State != impl.TransferOffering || record.CurrentCandidate != "a" {
		t.Fatalf("transfer at deadline = %+v, want unchanged offering", record)
	}
	record := offerNext(t, m, "p-1", 1010)
	if record.CurrentCandidate != "b" || record.OfferDeadlineTick != 1020 {
		t.Fatalf("offer after expiry = %+v, want b offered until 1020", record)
	}
}

func TestInviteFrozenWhileMemberMayLeave(t *testing.T) {
	m := newPartyModule()
	seedParty(t, m, "a", "b", "c")
	proposeTransfer(t, m, "p-1", []string{"a", "b"}, 1000)
	if _, err := m.InvitePlayer("p-1", "d", 1000); !errors.Is(err, impl.ErrInviteFrozen) {
		t.Fatalf("invite during transfer error = %v, want ErrInviteFrozen", err)
	}
	party, err := m.LeaveParty("p-1", "c")
	if err != nil {
		t.Fatalf("LeaveParty during transfer failed: %v", err)
	}
	if len(party.Members) != 3 || party.Members[0] != "lead" || party.Members[2] != "b" {
		t.Fatalf("members after leaving = %v, want [lead a b]", party.Members)
	}
	record := requireTransfer(t, m, "p-1")
	if record.State != impl.TransferOffering || !party.InviteFrozen {
		t.Fatalf("transfer after non-candidate leave = %+v, party = %+v", record, party)
	}
}

func TestAbortTransferIsIdempotent(t *testing.T) {
	m := newPartyModule()
	seedParty(t, m, "a", "b")
	proposeTransfer(t, m, "p-1", []string{"a", "b"}, 1000)
	record, err := m.AbortTransfer("p-1", 1002)
	if err != nil {
		t.Fatalf("AbortTransfer failed: %v", err)
	}
	if record.State != impl.TransferAborted || record.ResultCode != impl.TransferResultAborted {
		t.Fatalf("aborted record = %+v, want aborted", record)
	}
	if party := requireParty(t, m, "p-1"); party.InviteFrozen {
		t.Fatalf("party after abort = %+v, want invites released", party)
	}
	again, err := m.AbortTransfer("p-1", 1003)
	if err != nil {
		t.Fatalf("second AbortTransfer failed: %v", err)
	}
	if again.State != impl.TransferAborted || again.ResultCode != record.ResultCode {
		t.Fatalf("second abort = %+v, want same aborted record", again)
	}
	proposeTransfer(t, m, "p-1", []string{"a"}, 1004)
	offerNext(t, m, "p-1", 1004)
	if _, err := m.AcceptOffer("p-1", "a", 1005); err != nil {
		t.Fatalf("AcceptOffer after new proposal failed: %v", err)
	}
	if _, err := m.AbortTransfer("p-1", 1006); !errors.Is(err, impl.ErrNoTransfer) {
		t.Fatalf("abort after transfer error = %v, want ErrNoTransfer", err)
	}
}

func TestLeaveAndOfflineValidation(t *testing.T) {
	m := newPartyModule()
	seedParty(t, m, "a", "b")
	if _, err := m.LeaveParty("p-1", "lead"); !errors.Is(err, impl.ErrLeaderCannotLeave) {
		t.Fatalf("leader leave error = %v, want ErrLeaderCannotLeave", err)
	}
	if _, err := m.LeaveParty("p-1", "ghost"); !errors.Is(err, impl.ErrMemberNotFound) {
		t.Fatalf("unknown member leave error = %v, want ErrMemberNotFound", err)
	}
	if _, err := m.MarkOffline("p-1", "ghost", 1000); !errors.Is(err, impl.ErrMemberNotFound) {
		t.Fatalf("offline unknown member error = %v, want ErrMemberNotFound", err)
	}
	first, err := m.MarkOffline("p-1", "a", 1000)
	if err != nil {
		t.Fatalf("MarkOffline failed: %v", err)
	}
	if len(first.Offline) != 1 || first.Offline[0] != "a" {
		t.Fatalf("offline list = %v, want [a]", first.Offline)
	}
	second, err := m.MarkOffline("p-1", "a", 1001)
	if err != nil || len(second.Offline) != 1 {
		t.Fatalf("second MarkOffline = %+v, %v; want one offline entry", second, err)
	}
	leader, err := m.MarkOffline("p-1", "lead", 1002)
	if err != nil {
		t.Fatalf("MarkOffline leader failed: %v", err)
	}
	if leader.LeaderID != "lead" {
		t.Fatalf("leader after offline = %q, want lead", leader.LeaderID)
	}
}

func TestSnapshotRestoreKeepsTransfer(t *testing.T) {
	m := newPartyModule()
	seedParty(t, m, "a", "b")
	proposeTransfer(t, m, "p-1", []string{"a", "b"}, 1000)
	offerNext(t, m, "p-1", 1000)
	data, err := m.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newPartyModule()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	record, ok := restored.TransferStateOf("p-1")
	if !ok || record.State != impl.TransferOffering || record.CurrentCandidate != "a" ||
		record.OfferStartTick != 1000 || record.OfferDeadlineTick != 1010 {
		t.Fatalf("restored transfer = %+v, %v", record, ok)
	}
	party := requireParty(t, restored, "p-1")
	if !party.InviteFrozen || party.LeaderID != "lead" || len(party.Members) != 3 {
		t.Fatalf("restored party = %+v, want frozen roster of 3", party)
	}
	if _, err := restored.InvitePlayer("p-1", "c", 1001); !errors.Is(err, impl.ErrInviteFrozen) {
		t.Fatalf("invite after restore error = %v, want ErrInviteFrozen", err)
	}
	if _, err := restored.AcceptOffer("p-1", "a", 1005); err != nil {
		t.Fatalf("accept after restore failed: %v", err)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot error = %v, want ErrBadSnapshot", err)
	}
	if got, ok := restored.TransferStateOf("p-1"); !ok || got.State != impl.TransferTransferred {
		t.Fatalf("transfer after bad restore = %+v, %v; want transferred", got, ok)
	}
}

func TestConcurrentAcceptHasSingleWinner(t *testing.T) {
	m := newPartyModule()
	seedParty(t, m, "a", "b")
	proposeTransfer(t, m, "p-1", []string{"a", "b"}, 1000)
	offerNext(t, m, "p-1", 1000)
	const workers = 12
	var wg sync.WaitGroup
	results := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := m.AcceptOffer("p-1", "a", 1005)
			results <- err
		}()
	}
	wg.Wait()
	close(results)
	wins, lost := 0, 0
	for err := range results {
		switch {
		case err == nil:
			wins++
		case errors.Is(err, impl.ErrNoTransfer):
			lost++
		default:
			t.Fatalf("concurrent accept error = %v, want nil or ErrNoTransfer", err)
		}
	}
	if wins != 1 || lost != workers-1 {
		t.Fatalf("wins=%d lost=%d, want 1 and %d", wins, lost, workers-1)
	}
	if party := requireParty(t, m, "p-1"); party.LeaderID != "a" {
		t.Fatalf("leader after concurrent accept = %q, want a", party.LeaderID)
	}
	record := requireTransfer(t, m, "p-1")
	if record.State != impl.TransferTransferred || record.NewLeaderID != "a" {
		t.Fatalf("transfer after concurrent accept = %+v", record)
	}
}

func TestExpiredLastCandidateAbortsToOriginalLeader(t *testing.T) {
	m := newPartyModule()
	seedParty(t, m, "a")
	proposeTransfer(t, m, "p-1", []string{"a"}, 1000)
	offerNext(t, m, "p-1", 1000)
	record := offerNext(t, m, "p-1", 1010)
	if record.State != impl.TransferAborted || record.ResultCode != impl.TransferResultAllDeclined {
		t.Fatalf("transfer after last candidate expired = %+v, want aborted all_declined", record)
	}
	if record.NewLeaderID != "" {
		t.Fatalf("new leader after expiry abort = %q, want empty", record.NewLeaderID)
	}
	if party := requireParty(t, m, "p-1"); party.LeaderID != "lead" || party.InviteFrozen {
		t.Fatalf("party after expiry abort = %+v, want original leader and no freeze", party)
	}
}

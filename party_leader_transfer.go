package task

import "errors"

var errNotImplemented = errors.New("not implemented")

var (
	ErrInvalidParty        = errors.New("invalid party")
	ErrPartyExists         = errors.New("party already exists")
	ErrPartyNotFound       = errors.New("party not found")
	ErrPartyFull           = errors.New("party member limit reached")
	ErrMemberExists        = errors.New("player already in party")
	ErrMemberNotFound      = errors.New("player not in party")
	ErrCandidateLimit      = errors.New("candidate limit reached")
	ErrTransferPending     = errors.New("transfer already in progress")
	ErrNoTransfer          = errors.New("no running transfer")
	ErrNotCurrentCandidate = errors.New("player is not the current candidate")
	ErrOfferPending        = errors.New("current offer is still open")
	ErrOfferExpired        = errors.New("current offer window has ended")
	ErrInviteFrozen        = errors.New("invites are frozen during transfer")
	ErrLeaderCannotLeave   = errors.New("leader cannot leave before transferring")
	ErrBadSnapshot         = errors.New("malformed party snapshot")
)

// Transfer states.
const (
	TransferOffering    = "offering"
	TransferTransferred = "transferred"
	TransferAborted     = "aborted"
)

// Transfer result codes.
const (
	TransferResultAccepted    = "accepted"
	TransferResultAllDeclined = "all_declined"
	TransferResultAborted     = "aborted"
)

// TransferConfig carries the fixed limits of the module.
type TransferConfig struct {
	MaxPlayers       int
	MaxCandidates    int
	OfferWindowTicks int64
}

// PartyState is the roster and leader of one party.
type PartyState struct {
	PartyID      string
	LeaderID     string
	Members      []string
	Offline      []string
	InviteFrozen bool
}

// TransferRecord tracks one leader transfer attempt.
type TransferRecord struct {
	PartyID           string
	State             string
	OriginalLeaderID  string
	NewLeaderID       string
	Candidates        []string
	CurrentCandidate  string
	OfferStartTick    int64
	OfferDeadlineTick int64
	ResultCode        string
}

// PartyLeaderTransfer owns parties, rosters and leader transfer records.
type PartyLeaderTransfer struct {
	cfg TransferConfig
}

// NewPartyLeaderTransfer builds an empty module with the given limits.
func NewPartyLeaderTransfer(cfg TransferConfig) *PartyLeaderTransfer {
	return &PartyLeaderTransfer{cfg: cfg}
}

// Config returns the limits the module was built with.
func (m *PartyLeaderTransfer) Config() TransferConfig {
	return m.cfg
}

// CreateParty creates one party led by the given player.
func (m *PartyLeaderTransfer) CreateParty(partyID, leaderID string) (PartyState, error) {
	return PartyState{}, errNotImplemented
}

// InvitePlayer adds one player to a party unless invites are frozen.
func (m *PartyLeaderTransfer) InvitePlayer(partyID, playerID string, atTick int64) (PartyState, error) {
	return PartyState{}, errNotImplemented
}

// LeaveParty removes one non-leader player from a party.
func (m *PartyLeaderTransfer) LeaveParty(partyID, playerID string) (PartyState, error) {
	return PartyState{}, errNotImplemented
}

// MarkOffline records that one player disconnected at the given tick.
func (m *PartyLeaderTransfer) MarkOffline(partyID, playerID string, atTick int64) (PartyState, error) {
	return PartyState{}, errNotImplemented
}

// ProposeTransfer opens a transfer with an ordered candidate list.
func (m *PartyLeaderTransfer) ProposeTransfer(partyID string, candidates []string, atTick int64) (TransferRecord, error) {
	return TransferRecord{}, errNotImplemented
}

// OfferNext offers the next candidate in order.
func (m *PartyLeaderTransfer) OfferNext(partyID string, atTick int64) (TransferRecord, error) {
	return TransferRecord{}, errNotImplemented
}

// AcceptOffer completes the transfer to the current candidate.
func (m *PartyLeaderTransfer) AcceptOffer(partyID, playerID string, atTick int64) (TransferRecord, error) {
	return TransferRecord{}, errNotImplemented
}

// DeclineOffer records the current candidate's refusal.
func (m *PartyLeaderTransfer) DeclineOffer(partyID, playerID string, atTick int64) (TransferRecord, error) {
	return TransferRecord{}, errNotImplemented
}

// AbortTransfer stops a running transfer and keeps the original leader.
func (m *PartyLeaderTransfer) AbortTransfer(partyID string, atTick int64) (TransferRecord, error) {
	return TransferRecord{}, errNotImplemented
}

// TransferStateOf returns the latest transfer record of one party.
func (m *PartyLeaderTransfer) TransferStateOf(partyID string) (TransferRecord, bool) {
	return TransferRecord{}, false
}

// PartyStateOf returns the roster of one party.
func (m *PartyLeaderTransfer) PartyStateOf(partyID string) (PartyState, bool) {
	return PartyState{}, false
}

// Snapshot exports parties, rosters, offline marks and transfer records.
func (m *PartyLeaderTransfer) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot atomically.
func (m *PartyLeaderTransfer) Restore(data []byte) error {
	return errNotImplemented
}

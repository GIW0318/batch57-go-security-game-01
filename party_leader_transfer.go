package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
)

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

const (
	TransferOffering    = "offering"
	TransferTransferred = "transferred"
	TransferAborted     = "aborted"
)

const (
	TransferResultAccepted    = "accepted"
	TransferResultAllDeclined = "all_declined"
	TransferResultAborted     = "aborted"
)

const snapshotVersion = 1

type TransferConfig struct {
	MaxPlayers       int
	MaxCandidates    int
	OfferWindowTicks int64
}

type PartyState struct {
	PartyID      string
	LeaderID     string
	Members      []string
	Offline      []string
	InviteFrozen bool
}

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

type PartyLeaderTransfer struct {
	mu        sync.Mutex
	cfg       TransferConfig
	parties   map[string]*partyState
	transfers map[string]*transferRuntime
}

type partyState struct {
	PartyID      string
	LeaderID     string
	Members      []string
	Offline      []string
	InviteFrozen bool
}

type transferRuntime struct {
	record        TransferRecord
	nextIndex     int
	explicitAbort bool
}

type snapshotFile struct {
	Version   int                `json:"version"`
	Parties   []snapshotParty    `json:"parties"`
	Transfers []snapshotTransfer `json:"transfers"`
}

type snapshotParty struct {
	PartyID      string   `json:"party_id"`
	LeaderID     string   `json:"leader_id"`
	Members      []string `json:"members"`
	Offline      []string `json:"offline"`
	InviteFrozen bool     `json:"invite_frozen"`
}

type snapshotTransfer struct {
	PartyID       string         `json:"party_id"`
	Record        TransferRecord `json:"record"`
	NextIndex     int            `json:"next_index"`
	ExplicitAbort bool           `json:"explicit_abort"`
}

func NewPartyLeaderTransfer(cfg TransferConfig) *PartyLeaderTransfer {
	return &PartyLeaderTransfer{
		cfg:       cfg,
		parties:   make(map[string]*partyState),
		transfers: make(map[string]*transferRuntime),
	}
}

func (m *PartyLeaderTransfer) Config() TransferConfig {
	return m.cfg
}

func blankIdentifier(value string) bool {
	return strings.TrimSpace(value) == ""
}

func copyStringSlice(values []string) []string {
	return append([]string(nil), values...)
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func indexOfString(values []string, target string) int {
	for index, value := range values {
		if value == target {
			return index
		}
	}
	return -1
}

func (party *partyState) toState() PartyState {
	members := copyStringSlice(party.Members)
	if members == nil {
		members = []string{}
	}
	offline := copyStringSlice(party.Offline)
	if offline == nil {
		offline = []string{}
	}
	return PartyState{
		PartyID:      party.PartyID,
		LeaderID:     party.LeaderID,
		Members:      members,
		Offline:      offline,
		InviteFrozen: party.InviteFrozen,
	}
}

func cloneTransferRecord(record TransferRecord) TransferRecord {
	record.Candidates = copyStringSlice(record.Candidates)
	return record
}

func (m *PartyLeaderTransfer) activeTransfer(partyID string) (*transferRuntime, bool) {
	runtime := m.transfers[partyID]
	if runtime == nil || runtime.record.State != TransferOffering {
		return nil, false
	}
	return runtime, true
}

func finishAbortedLocked(runtime *transferRuntime, party *partyState, resultCode string) TransferRecord {
	record := &runtime.record
	record.State = TransferAborted
	record.ResultCode = resultCode
	record.NewLeaderID = ""
	record.CurrentCandidate = ""
	record.OfferStartTick = 0
	record.OfferDeadlineTick = 0
	runtime.nextIndex = len(record.Candidates)
	runtime.explicitAbort = false
	party.LeaderID = record.OriginalLeaderID
	party.InviteFrozen = false
	return cloneTransferRecord(*record)
}

func completeAcceptedLocked(runtime *transferRuntime, party *partyState) TransferRecord {
	record := &runtime.record
	accepted := record.CurrentCandidate
	record.State = TransferTransferred
	record.ResultCode = TransferResultAccepted
	record.NewLeaderID = accepted
	record.CurrentCandidate = ""
	record.OfferStartTick = 0
	record.OfferDeadlineTick = 0
	runtime.nextIndex = len(record.Candidates)
	runtime.explicitAbort = false
	party.LeaderID = accepted
	party.InviteFrozen = false
	return cloneTransferRecord(*record)
}

func (m *PartyLeaderTransfer) CreateParty(partyID, leaderID string) (PartyState, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if blankIdentifier(partyID) || blankIdentifier(leaderID) {
		return PartyState{}, ErrInvalidParty
	}
	if _, exists := m.parties[partyID]; exists {
		return PartyState{}, ErrPartyExists
	}

	party := &partyState{
		PartyID:      partyID,
		LeaderID:     leaderID,
		Members:      []string{leaderID},
		Offline:      []string{},
		InviteFrozen: false,
	}
	m.parties[partyID] = party
	return party.toState(), nil
}

func (m *PartyLeaderTransfer) InvitePlayer(partyID, playerID string, atTick int64) (PartyState, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if blankIdentifier(partyID) || blankIdentifier(playerID) {
		return PartyState{}, ErrInvalidParty
	}
	party, exists := m.parties[partyID]
	if !exists {
		return PartyState{}, ErrPartyNotFound
	}
	if _, active := m.activeTransfer(partyID); active || party.InviteFrozen {
		return PartyState{}, ErrInviteFrozen
	}
	if containsString(party.Members, playerID) {
		return PartyState{}, ErrMemberExists
	}
	if len(party.Members) >= m.cfg.MaxPlayers {
		return PartyState{}, ErrPartyFull
	}

	party.Members = append(party.Members, playerID)
	return party.toState(), nil
}

func (m *PartyLeaderTransfer) LeaveParty(partyID, playerID string) (PartyState, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if blankIdentifier(partyID) || blankIdentifier(playerID) {
		return PartyState{}, ErrInvalidParty
	}
	party, exists := m.parties[partyID]
	if !exists {
		return PartyState{}, ErrPartyNotFound
	}
	if playerID == party.LeaderID {
		return PartyState{}, ErrLeaderCannotLeave
	}
	memberIndex := indexOfString(party.Members, playerID)
	if memberIndex < 0 {
		return PartyState{}, ErrMemberNotFound
	}

	party.Members = append(party.Members[:memberIndex], party.Members[memberIndex+1:]...)
	offlineIndex := indexOfString(party.Offline, playerID)
	if offlineIndex >= 0 {
		party.Offline = append(party.Offline[:offlineIndex], party.Offline[offlineIndex+1:]...)
	}

	if runtime, active := m.activeTransfer(partyID); active && runtime.record.CurrentCandidate == playerID {
		record := &runtime.record
		record.CurrentCandidate = ""
		record.OfferStartTick = 0
		record.OfferDeadlineTick = 0

		candidateIndex := indexOfString(record.Candidates, playerID)
		if candidateIndex >= 0 {
			record.Candidates = append(record.Candidates[:candidateIndex], record.Candidates[candidateIndex+1:]...)
			if candidateIndex < runtime.nextIndex {
				runtime.nextIndex--
			}
		}
		if len(record.Candidates) == 0 {
			finishAbortedLocked(runtime, party, TransferResultAborted)
		}
	}

	return party.toState(), nil
}

func (m *PartyLeaderTransfer) MarkOffline(partyID, playerID string, atTick int64) (PartyState, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if blankIdentifier(partyID) || blankIdentifier(playerID) {
		return PartyState{}, ErrInvalidParty
	}
	party, exists := m.parties[partyID]
	if !exists {
		return PartyState{}, ErrPartyNotFound
	}
	if !containsString(party.Members, playerID) {
		return PartyState{}, ErrMemberNotFound
	}
	if !containsString(party.Offline, playerID) {
		party.Offline = append(party.Offline, playerID)
	}

	if playerID == party.LeaderID {
		if runtime, active := m.activeTransfer(partyID); active {
			finishAbortedLocked(runtime, party, TransferResultAborted)
		}
	}

	return party.toState(), nil
}

func (m *PartyLeaderTransfer) ProposeTransfer(partyID string, candidates []string, atTick int64) (TransferRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if blankIdentifier(partyID) {
		return TransferRecord{}, ErrInvalidParty
	}
	party, exists := m.parties[partyID]
	if !exists {
		return TransferRecord{}, ErrPartyNotFound
	}
	if runtime := m.transfers[partyID]; runtime != nil && runtime.record.State == TransferOffering {
		return TransferRecord{}, ErrTransferPending
	}
	if len(candidates) == 0 {
		return TransferRecord{}, ErrInvalidParty
	}

	seen := make(map[string]struct{}, len(candidates))
	for _, candidate := range candidates {
		if blankIdentifier(candidate) {
			return TransferRecord{}, ErrInvalidParty
		}
		if _, duplicate := seen[candidate]; duplicate {
			return TransferRecord{}, ErrInvalidParty
		}
		seen[candidate] = struct{}{}
		if candidate == party.LeaderID || !containsString(party.Members, candidate) {
			return TransferRecord{}, ErrInvalidParty
		}
	}
	if len(candidates) > m.cfg.MaxCandidates {
		return TransferRecord{}, ErrCandidateLimit
	}

	runtime := &transferRuntime{
		record: TransferRecord{
			PartyID:          partyID,
			State:            TransferOffering,
			OriginalLeaderID: party.LeaderID,
			Candidates:       copyStringSlice(candidates),
		},
	}
	m.transfers[partyID] = runtime
	party.InviteFrozen = true
	return cloneTransferRecord(runtime.record), nil
}

func (m *PartyLeaderTransfer) OfferNext(partyID string, atTick int64) (TransferRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	runtime, exists := m.transfers[partyID]
	if !exists || runtime.record.State != TransferOffering {
		return TransferRecord{}, ErrNoTransfer
	}
	party := m.parties[partyID]
	if party == nil {
		return TransferRecord{}, ErrNoTransfer
	}

	record := &runtime.record
	if record.CurrentCandidate != "" {
		if atTick < record.OfferDeadlineTick {
			return TransferRecord{}, ErrOfferPending
		}
		record.CurrentCandidate = ""
		record.OfferStartTick = 0
		record.OfferDeadlineTick = 0
	}

	for runtime.nextIndex < len(record.Candidates) {
		candidate := record.Candidates[runtime.nextIndex]
		if !containsString(party.Members, candidate) {
			record.Candidates = append(record.Candidates[:runtime.nextIndex], record.Candidates[runtime.nextIndex+1:]...)
			continue
		}

		record.CurrentCandidate = candidate
		record.OfferStartTick = atTick
		record.OfferDeadlineTick = atTick + m.cfg.OfferWindowTicks
		runtime.nextIndex++
		party.InviteFrozen = true
		return cloneTransferRecord(*record), nil
	}

	return finishAbortedLocked(runtime, party, TransferResultAllDeclined), nil
}

func (m *PartyLeaderTransfer) AcceptOffer(partyID, playerID string, atTick int64) (TransferRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if blankIdentifier(partyID) {
		return TransferRecord{}, ErrInvalidParty
	}
	party, exists := m.parties[partyID]
	if !exists {
		return TransferRecord{}, ErrPartyNotFound
	}
	runtime, exists := m.transfers[partyID]
	if !exists || runtime.record.State != TransferOffering {
		return TransferRecord{}, ErrNoTransfer
	}

	record := &runtime.record
	if record.CurrentCandidate == "" || playerID != record.CurrentCandidate {
		return TransferRecord{}, ErrNotCurrentCandidate
	}
	if atTick >= record.OfferDeadlineTick {
		return TransferRecord{}, ErrOfferExpired
	}

	return completeAcceptedLocked(runtime, party), nil
}

func (m *PartyLeaderTransfer) DeclineOffer(partyID, playerID string, atTick int64) (TransferRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if blankIdentifier(partyID) {
		return TransferRecord{}, ErrInvalidParty
	}
	party, exists := m.parties[partyID]
	if !exists {
		return TransferRecord{}, ErrPartyNotFound
	}
	runtime, exists := m.transfers[partyID]
	if !exists || runtime.record.State != TransferOffering {
		return TransferRecord{}, ErrNoTransfer
	}

	record := &runtime.record
	if record.CurrentCandidate == "" || playerID != record.CurrentCandidate {
		return TransferRecord{}, ErrNotCurrentCandidate
	}
	if atTick >= record.OfferDeadlineTick {
		return TransferRecord{}, ErrOfferExpired
	}

	record.CurrentCandidate = ""
	record.OfferStartTick = 0
	record.OfferDeadlineTick = 0
	if runtime.nextIndex >= len(record.Candidates) {
		return finishAbortedLocked(runtime, party, TransferResultAllDeclined), nil
	}
	return cloneTransferRecord(*record), nil
}

func (m *PartyLeaderTransfer) AbortTransfer(partyID string, atTick int64) (TransferRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	runtime, exists := m.transfers[partyID]
	if !exists {
		return TransferRecord{}, ErrNoTransfer
	}
	record := &runtime.record
	if record.State == TransferAborted && runtime.explicitAbort {
		return cloneTransferRecord(*record), nil
	}
	if record.State != TransferOffering {
		return TransferRecord{}, ErrNoTransfer
	}

	party := m.parties[partyID]
	if party == nil {
		return TransferRecord{}, ErrPartyNotFound
	}
	result := finishAbortedLocked(runtime, party, TransferResultAborted)
	runtime.explicitAbort = true
	return result, nil
}

func (m *PartyLeaderTransfer) TransferStateOf(partyID string) (TransferRecord, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()

	runtime, exists := m.transfers[partyID]
	if !exists {
		return TransferRecord{}, false
	}
	return cloneTransferRecord(runtime.record), true
}

func (m *PartyLeaderTransfer) PartyStateOf(partyID string) (PartyState, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()

	party, exists := m.parties[partyID]
	if !exists {
		return PartyState{}, false
	}
	return party.toState(), true
}

func (m *PartyLeaderTransfer) Snapshot() ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	snapshot := snapshotFile{Version: snapshotVersion}
	partyIDs := make([]string, 0, len(m.parties))
	for partyID := range m.parties {
		partyIDs = append(partyIDs, partyID)
	}
	sort.Strings(partyIDs)
	for _, partyID := range partyIDs {
		party := m.parties[partyID]
		snapshot.Parties = append(snapshot.Parties, snapshotParty{
			PartyID:      party.PartyID,
			LeaderID:     party.LeaderID,
			Members:      copyStringSlice(party.Members),
			Offline:      copyStringSlice(party.Offline),
			InviteFrozen: party.InviteFrozen,
		})
	}

	transferIDs := make([]string, 0, len(m.transfers))
	for partyID := range m.transfers {
		transferIDs = append(transferIDs, partyID)
	}
	sort.Strings(transferIDs)
	for _, partyID := range transferIDs {
		runtime := m.transfers[partyID]
		snapshot.Transfers = append(snapshot.Transfers, snapshotTransfer{
			PartyID:       runtime.record.PartyID,
			Record:        cloneTransferRecord(runtime.record),
			NextIndex:     runtime.nextIndex,
			ExplicitAbort: runtime.explicitAbort,
		})
	}

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, err
	}
	return data, nil
}

func (m *PartyLeaderTransfer) Restore(data []byte) error {
	var snapshot snapshotFile
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}

	parties, transfers, err := buildSnapshotState(&snapshot)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	m.parties = parties
	m.transfers = transfers
	return nil
}

func buildSnapshotState(snapshot *snapshotFile) (map[string]*partyState, map[string]*transferRuntime, error) {
	if snapshot.Version != snapshotVersion {
		return nil, nil, errors.New("unsupported snapshot version")
	}

	parties := make(map[string]*partyState, len(snapshot.Parties))
	for _, dto := range snapshot.Parties {
		if blankIdentifier(dto.PartyID) || blankIdentifier(dto.LeaderID) {
			return nil, nil, errors.New("party has blank identity")
		}
		if _, exists := parties[dto.PartyID]; exists {
			return nil, nil, errors.New("duplicate party in snapshot")
		}
		if len(dto.Members) == 0 {
			return nil, nil, errors.New("party has no members")
		}

		members := copyStringSlice(dto.Members)
		memberSet := make(map[string]struct{}, len(members))
		for _, member := range members {
			if blankIdentifier(member) {
				return nil, nil, errors.New("blank party member")
			}
			if _, duplicate := memberSet[member]; duplicate {
				return nil, nil, errors.New("duplicate party member")
			}
			memberSet[member] = struct{}{}
		}
		if _, leaderExists := memberSet[dto.LeaderID]; !leaderExists {
			return nil, nil, errors.New("party leader is not a member")
		}

		offline := copyStringSlice(dto.Offline)
		offlineSet := make(map[string]struct{}, len(offline))
		for _, member := range offline {
			if blankIdentifier(member) {
				return nil, nil, errors.New("blank offline member")
			}
			if _, duplicate := offlineSet[member]; duplicate {
				return nil, nil, errors.New("duplicate offline mark")
			}
			if _, isMember := memberSet[member]; !isMember {
				return nil, nil, errors.New("offline member is not in party")
			}
			offlineSet[member] = struct{}{}
		}

		parties[dto.PartyID] = &partyState{
			PartyID:      dto.PartyID,
			LeaderID:     dto.LeaderID,
			Members:      members,
			Offline:      offline,
			InviteFrozen: dto.InviteFrozen,
		}
	}

	transfers := make(map[string]*transferRuntime, len(snapshot.Transfers))
	for _, dto := range snapshot.Transfers {
		record := cloneTransferRecord(dto.Record)
		if blankIdentifier(dto.PartyID) || dto.PartyID != record.PartyID {
			return nil, nil, errors.New("transfer has mismatched party identity")
		}
		party, exists := parties[dto.PartyID]
		if !exists {
			return nil, nil, errors.New("transfer references missing party")
		}
		if _, duplicate := transfers[dto.PartyID]; duplicate {
			return nil, nil, errors.New("multiple transfers for one party")
		}
		if record.State != TransferOffering && record.State != TransferTransferred && record.State != TransferAborted {
			return nil, nil, errors.New("unknown transfer state")
		}
		if blankIdentifier(record.OriginalLeaderID) {
			return nil, nil, errors.New("transfer has no original leader")
		}
		if dto.NextIndex < 0 || dto.NextIndex > len(record.Candidates) {
			return nil, nil, errors.New("invalid transfer cursor")
		}

		switch record.State {
		case TransferOffering:
			if record.ResultCode != "" || record.NewLeaderID != "" {
				return nil, nil, errors.New("offering transfer has terminal result")
			}
			if party.LeaderID != record.OriginalLeaderID || !party.InviteFrozen {
				return nil, nil, errors.New("offering transfer has inconsistent party")
			}
			if record.CurrentCandidate != "" {
				currentIndex := indexOfString(record.Candidates, record.CurrentCandidate)
				if currentIndex < 0 || !containsString(party.Members, record.CurrentCandidate) {
					return nil, nil, errors.New("current candidate is invalid")
				}
				if dto.NextIndex != currentIndex+1 {
					return nil, nil, errors.New("invalid current offer cursor")
				}
				if record.OfferDeadlineTick < record.OfferStartTick {
					return nil, nil, errors.New("invalid offer window")
				}
			} else if record.OfferStartTick != 0 || record.OfferDeadlineTick != 0 {
				return nil, nil, errors.New("offer ticks without current candidate")
			}

		case TransferTransferred:
			if record.ResultCode != TransferResultAccepted || record.NewLeaderID == "" {
				return nil, nil, errors.New("transferred transfer has invalid result")
			}
			if party.LeaderID != record.NewLeaderID || party.InviteFrozen {
				return nil, nil, errors.New("transferred transfer has inconsistent party")
			}
			if record.CurrentCandidate != "" || record.OfferStartTick != 0 || record.OfferDeadlineTick != 0 {
				return nil, nil, errors.New("completed transfer retains active offer")
			}
			if dto.NextIndex != len(record.Candidates) || dto.ExplicitAbort {
				return nil, nil, errors.New("invalid completed transfer cursor")
			}

		case TransferAborted:
			if record.ResultCode != TransferResultAllDeclined && record.ResultCode != TransferResultAborted {
				return nil, nil, errors.New("aborted transfer has invalid result")
			}
			if record.NewLeaderID != "" || party.LeaderID != record.OriginalLeaderID || party.InviteFrozen {
				return nil, nil, errors.New("aborted transfer has inconsistent party")
			}
			if record.CurrentCandidate != "" || record.OfferStartTick != 0 || record.OfferDeadlineTick != 0 {
				return nil, nil, errors.New("aborted transfer retains active offer")
			}
			if dto.NextIndex != len(record.Candidates) {
				return nil, nil, errors.New("invalid aborted transfer cursor")
			}
			if record.ResultCode == TransferResultAllDeclined && dto.ExplicitAbort {
				return nil, nil, errors.New("all-declined transfer marked explicit abort")
			}
		}

		transfers[dto.PartyID] = &transferRuntime{
			record:        record,
			nextIndex:     dto.NextIndex,
			explicitAbort: dto.ExplicitAbort,
		}
	}

	for _, party := range parties {
		hasActiveTransfer := false
		if runtime, exists := transfers[party.PartyID]; exists && runtime.record.State == TransferOffering {
			hasActiveTransfer = true
		}
		if party.InviteFrozen != hasActiveTransfer {
			return nil, nil, errors.New("party freeze state is inconsistent")
		}
	}

	return parties, transfers, nil
}

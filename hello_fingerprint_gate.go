package task

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
)

var (
	ErrInvalidAction     = errors.New("invalid fingerprint action")
	ErrInvalidEntry      = errors.New("invalid directory entry")
	ErrEntryExists       = errors.New("fingerprint entry already registered")
	ErrEntryLimit        = errors.New("fingerprint entry limit reached")
	ErrEmptyRevision     = errors.New("revision has no entries")
	ErrRevisionLimit     = errors.New("revision limit reached")
	ErrNoActiveRevision  = errors.New("no active fingerprint revision")
	ErrInvalidConnection = errors.New("invalid connection identifier")
	ErrConnectionExists  = errors.New("connection identifier already used")
	ErrUnknownConnection = errors.New("connection not found")
	ErrConnectionClosed  = errors.New("connection already closed")
	ErrInvalidHello      = errors.New("invalid client hello fields")
	ErrBadSnapshot       = errors.New("malformed fingerprint snapshot")
)

// Verdict actions.
const (
	ActionAllow     = "allow"
	ActionChallenge = "challenge"
	ActionReject    = "reject"
)

// Revision states.
const (
	RevisionDraft   = "draft"
	RevisionActive  = "active"
	RevisionRetired = "retired"
)

// Connection states.
const (
	ConnectionOpenState   = "open"
	ConnectionClosedState = "closed"
)

const (
	snapshotMagic   = "HFGATE01"
	snapshotVersion = uint32(1)
)

// GateConfig carries the hard limits of the directory.
type GateConfig struct {
	MaxEntries   int
	MaxRevisions int
}

// HelloField is one ordered-independent field of a client hello.
type HelloField struct {
	Name  string
	Value string
}

// DirectoryEntry is one fingerprint rule of a revision.
type DirectoryEntry struct {
	Name        string
	Fingerprint string
	Action      string
	RevisionID  string
}

// Revision is one draft, active or retired directory revision.
type Revision struct {
	ID         string
	Number     int
	State      string
	EntryCount int
	Digest     string
	PrevID     string
}

// ConnectionVerdict is the single adjudication pinned to one connection.
type ConnectionVerdict struct {
	ConnectionID   string
	Fingerprint    string
	Action         string
	MatchedEntry   string
	RevisionID     string
	RevisionNumber int
	State          string
	RequestCount   int
}

// gateRevision is the mutable internal representation of one directory
// revision.
type gateRevision struct {
	id      string
	number  int
	state   string
	prevID  string
	digest  string
	entries []DirectoryEntry
}

// snapshotPayload is the JSON body enclosed by the snapshot binary header.
type snapshotPayload struct {
	Version       int                 `json:"version"`
	DefaultAction string              `json:"default_action"`
	Revisions     []snapshotRevision  `json:"revisions"`
	Connections   []ConnectionVerdict `json:"connections"`
}

type snapshotRevision struct {
	ID      string           `json:"id"`
	Number  int              `json:"number"`
	State   string           `json:"state"`
	PrevID  string           `json:"prev_id"`
	Digest  string           `json:"digest"`
	Entries []DirectoryEntry `json:"entries"`
}

// HelloFingerprintGate adjudicates client hellos against a pinned directory
// revision.
type HelloFingerprintGate struct {
	cfg           GateConfig
	mu            sync.Mutex
	defaultAction string
	revisions     []*gateRevision
	connections   map[string]*ConnectionVerdict
}

// NewHelloFingerprintGate builds an empty gate with a first draft revision.
func NewHelloFingerprintGate(cfg GateConfig) *HelloFingerprintGate {
	firstDraft := &gateRevision{
		id:     revisionID(1),
		number: 1,
		state:  RevisionDraft,
		digest: revisionDigest(nil),
	}
	return &HelloFingerprintGate{
		cfg:           cfg,
		defaultAction: ActionAllow,
		revisions:     []*gateRevision{firstDraft},
		connections:   make(map[string]*ConnectionVerdict),
	}
}

// Config returns the limits the gate was built with.
func (g *HelloFingerprintGate) Config() GateConfig {
	return g.cfg
}

func revisionID(number int) string {
	return fmt.Sprintf("rev-%d", number)
}

func validAction(action string) bool {
	return action == ActionAllow || action == ActionChallenge || action == ActionReject
}

// computeFingerprint derives the order-independent fingerprint of a hello.
// Field names are lower-cased and trimmed, fields are sorted by name and the
// canonical encoding is digested with SHA-256.
func computeFingerprint(fields []HelloField) (string, error) {
	if len(fields) == 0 {
		return "", ErrInvalidHello
	}

	type normalizedField struct {
		name  string
		value string
	}
	normalized := make([]normalizedField, 0, len(fields))
	seenNames := make(map[string]struct{}, len(fields))
	for _, field := range fields {
		name := strings.ToLower(strings.TrimSpace(field.Name))
		if name == "" {
			return "", ErrInvalidHello
		}
		if _, duplicate := seenNames[name]; duplicate {
			return "", ErrInvalidHello
		}
		seenNames[name] = struct{}{}
		normalized = append(normalized, normalizedField{name: name, value: field.Value})
	}

	sort.Slice(normalized, func(i, j int) bool {
		return normalized[i].name < normalized[j].name
	})

	var canonical strings.Builder
	for _, field := range normalized {
		canonical.WriteString(field.name)
		canonical.WriteByte(0x1f)
		canonical.WriteString(field.value)
		canonical.WriteByte(0x1e)
	}
	sum := sha256.Sum256([]byte(canonical.String()))
	return hex.EncodeToString(sum[:]), nil
}

// ComputeFingerprint derives the stable fingerprint of one hello.
func (g *HelloFingerprintGate) ComputeFingerprint(fields []HelloField) (string, error) {
	return computeFingerprint(fields)
}

// revisionDigest computes the stable digest of a revision from its entry
// names, fingerprints and actions after sorting them canonically.
func revisionDigest(entries []DirectoryEntry) string {
	ordered := make([]DirectoryEntry, len(entries))
	copy(ordered, entries)
	sort.SliceStable(ordered, func(i, j int) bool {
		if ordered[i].Name != ordered[j].Name {
			return ordered[i].Name < ordered[j].Name
		}
		if ordered[i].Fingerprint != ordered[j].Fingerprint {
			return ordered[i].Fingerprint < ordered[j].Fingerprint
		}
		return ordered[i].Action < ordered[j].Action
	})

	var canonical strings.Builder
	for _, entry := range ordered {
		canonical.WriteString(entry.Name)
		canonical.WriteByte(0x1f)
		canonical.WriteString(entry.Fingerprint)
		canonical.WriteByte(0x1f)
		canonical.WriteString(entry.Action)
		canonical.WriteByte(0x1e)
	}
	sum := sha256.Sum256([]byte(canonical.String()))
	return hex.EncodeToString(sum[:])
}

func revisionView(revision *gateRevision) Revision {
	return Revision{
		ID:         revision.id,
		Number:     revision.number,
		State:      revision.state,
		EntryCount: len(revision.entries),
		Digest:     revision.digest,
		PrevID:     revision.prevID,
	}
}

func (g *HelloFingerprintGate) currentDraftLocked() *gateRevision {
	if len(g.revisions) == 0 {
		return nil
	}
	last := g.revisions[len(g.revisions)-1]
	if last.state != RevisionDraft {
		return nil
	}
	return last
}

func (g *HelloFingerprintGate) activeRevisionLocked() *gateRevision {
	for _, revision := range g.revisions {
		if revision.state == RevisionActive {
			return revision
		}
	}
	return nil
}

func (g *HelloFingerprintGate) findRevisionLocked(revisionID string) *gateRevision {
	for _, revision := range g.revisions {
		if revision.id == revisionID {
			return revision
		}
	}
	return nil
}

// RegisterEntry adds one rule to the current draft revision.
func (g *HelloFingerprintGate) RegisterEntry(name string, fields []HelloField, action string) (DirectoryEntry, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if strings.TrimSpace(name) == "" {
		return DirectoryEntry{}, ErrInvalidEntry
	}
	if !validAction(action) {
		return DirectoryEntry{}, ErrInvalidAction
	}
	fingerprint, err := computeFingerprint(fields)
	if err != nil {
		return DirectoryEntry{}, err
	}

	draft := g.currentDraftLocked()
	if draft == nil {
		return DirectoryEntry{}, ErrEmptyRevision
	}
	for _, entry := range draft.entries {
		if entry.Fingerprint == fingerprint {
			return DirectoryEntry{}, ErrEntryExists
		}
	}
	if len(draft.entries) >= g.cfg.MaxEntries {
		return DirectoryEntry{}, ErrEntryLimit
	}

	entry := DirectoryEntry{
		Name:        name,
		Fingerprint: fingerprint,
		Action:      action,
		RevisionID:  draft.id,
	}
	draft.entries = append(draft.entries, entry)
	draft.digest = revisionDigest(draft.entries)
	return entry, nil
}

// PublishRevision promotes the draft to active and opens the next draft,
// copying the promoted entries and re-attributing them to the new revision.
func (g *HelloFingerprintGate) PublishRevision() (Revision, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	draft := g.currentDraftLocked()
	if draft == nil || len(draft.entries) == 0 {
		return Revision{}, ErrEmptyRevision
	}
	if len(g.revisions) >= g.cfg.MaxRevisions {
		return Revision{}, ErrRevisionLimit
	}

	for _, revision := range g.revisions {
		if revision.state == RevisionActive {
			revision.state = RevisionRetired
		}
	}
	draft.state = RevisionActive
	published := revisionView(draft)

	nextNumber := draft.number + 1
	nextID := revisionID(nextNumber)
	copiedEntries := make([]DirectoryEntry, len(draft.entries))
	for index, entry := range draft.entries {
		entry.RevisionID = nextID
		copiedEntries[index] = entry
	}
	nextDraft := &gateRevision{
		id:      nextID,
		number:  nextNumber,
		state:   RevisionDraft,
		prevID:  draft.id,
		digest:  revisionDigest(copiedEntries),
		entries: copiedEntries,
	}
	g.revisions = append(g.revisions, nextDraft)
	return published, nil
}

// SetDefaultAction sets the action applied to fingerprints outside the directory.
func (g *HelloFingerprintGate) SetDefaultAction(action string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !validAction(action) {
		return ErrInvalidAction
	}
	g.defaultAction = action
	return nil
}

// DefaultAction returns the action applied to fingerprints outside the directory.
func (g *HelloFingerprintGate) DefaultAction() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.defaultAction
}

// OpenConnection adjudicates one hello once and pins the revision for it.
func (g *HelloFingerprintGate) OpenConnection(connID string, fields []HelloField) (ConnectionVerdict, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if strings.TrimSpace(connID) == "" {
		return ConnectionVerdict{}, ErrInvalidConnection
	}
	if _, used := g.connections[connID]; used {
		return ConnectionVerdict{}, ErrConnectionExists
	}
	fingerprint, err := computeFingerprint(fields)
	if err != nil {
		return ConnectionVerdict{}, err
	}
	active := g.activeRevisionLocked()
	if active == nil {
		return ConnectionVerdict{}, ErrNoActiveRevision
	}

	action := g.defaultAction
	matchedEntry := ""
	for _, entry := range active.entries {
		if entry.Fingerprint == fingerprint {
			action = entry.Action
			matchedEntry = entry.Name
			break
		}
	}

	verdict := ConnectionVerdict{
		ConnectionID:   connID,
		Fingerprint:    fingerprint,
		Action:         action,
		MatchedEntry:   matchedEntry,
		RevisionID:     active.id,
		RevisionNumber: active.number,
		State:          ConnectionOpenState,
		RequestCount:   1,
	}
	g.connections[connID] = &verdict
	return verdict, nil
}

// EvaluateRequest returns the pinned verdict without re-adjudicating. The
// supplied hello fields are ignored: only the request counter advances.
func (g *HelloFingerprintGate) EvaluateRequest(connID string, _ []HelloField) (ConnectionVerdict, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	verdict, found := g.connections[connID]
	if !found {
		return ConnectionVerdict{}, ErrUnknownConnection
	}
	if verdict.State == ConnectionClosedState {
		return *verdict, ErrConnectionClosed
	}
	verdict.RequestCount++
	return *verdict, nil
}

// CloseConnection closes one connection and keeps its final verdict.
// Repeated calls return the same verdict.
func (g *HelloFingerprintGate) CloseConnection(connID string) (ConnectionVerdict, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	verdict, found := g.connections[connID]
	if !found {
		return ConnectionVerdict{}, ErrUnknownConnection
	}
	verdict.State = ConnectionClosedState
	return *verdict, nil
}

// VerdictOf returns the pinned verdict of one connection.
func (g *HelloFingerprintGate) VerdictOf(connID string) (ConnectionVerdict, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	verdict, found := g.connections[connID]
	if !found {
		return ConnectionVerdict{}, false
	}
	return *verdict, true
}

// EntriesOf lists a defensive copy of the rules of one revision.
func (g *HelloFingerprintGate) EntriesOf(revisionID string) []DirectoryEntry {
	g.mu.Lock()
	defer g.mu.Unlock()

	revision := g.findRevisionLocked(revisionID)
	if revision == nil {
		return []DirectoryEntry{}
	}
	entries := make([]DirectoryEntry, len(revision.entries))
	copy(entries, revision.entries)
	return entries
}

// Revisions lists all revisions in creation order.
func (g *HelloFingerprintGate) Revisions() []Revision {
	g.mu.Lock()
	defer g.mu.Unlock()

	revisions := make([]Revision, 0, len(g.revisions))
	for _, revision := range g.revisions {
		revisions = append(revisions, revisionView(revision))
	}
	return revisions
}

// ActiveRevision returns the currently effective revision.
func (g *HelloFingerprintGate) ActiveRevision() (Revision, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	revision := g.activeRevisionLocked()
	if revision == nil {
		return Revision{}, false
	}
	return revisionView(revision), true
}

// Snapshot exports revisions, rules, pinned verdicts, the default action and
// request counters as a versioned binary envelope around deterministic JSON.
func (g *HelloFingerprintGate) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	payload := snapshotPayload{
		Version:       int(snapshotVersion),
		DefaultAction: g.defaultAction,
		Revisions:     make([]snapshotRevision, 0, len(g.revisions)),
		Connections:   make([]ConnectionVerdict, 0, len(g.connections)),
	}
	for _, revision := range g.revisions {
		entries := make([]DirectoryEntry, len(revision.entries))
		copy(entries, revision.entries)
		payload.Revisions = append(payload.Revisions, snapshotRevision{
			ID:      revision.id,
			Number:  revision.number,
			State:   revision.state,
			PrevID:  revision.prevID,
			Digest:  revision.digest,
			Entries: entries,
		})
	}
	connIDs := make([]string, 0, len(g.connections))
	for connID := range g.connections {
		connIDs = append(connIDs, connID)
	}
	sort.Strings(connIDs)
	for _, connID := range connIDs {
		payload.Connections = append(payload.Connections, *g.connections[connID])
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("encode fingerprint snapshot: %w", err)
	}
	snapshot := make([]byte, 0, len(snapshotMagic)+4+len(body))
	snapshot = append(snapshot, snapshotMagic...)
	var versionBytes [4]byte
	binary.BigEndian.PutUint32(versionBytes[:], snapshotVersion)
	snapshot = append(snapshot, versionBytes[:]...)
	snapshot = append(snapshot, body...)
	return snapshot, nil
}

func decodeSnapshot(data []byte) (*snapshotPayload, error) {
	headerLength := len(snapshotMagic) + 4
	if len(data) < headerLength {
		return nil, errors.New("snapshot too short")
	}
	if string(data[:len(snapshotMagic)]) != snapshotMagic {
		return nil, errors.New("snapshot magic mismatch")
	}
	version := binary.BigEndian.Uint32(data[len(snapshotMagic):headerLength])
	if version != snapshotVersion {
		return nil, errors.New("snapshot version mismatch")
	}
	var payload snapshotPayload
	if err := json.Unmarshal(data[headerLength:], &payload); err != nil {
		return nil, err
	}
	if payload.Version != int(snapshotVersion) {
		return nil, errors.New("snapshot payload version mismatch")
	}
	return &payload, nil
}

// validateSnapshot checks the full structural and cross-reference integrity of
// a decoded snapshot without touching the live gate.
func validateSnapshot(payload *snapshotPayload) error {
	if !validAction(payload.DefaultAction) {
		return errors.New("snapshot default action invalid")
	}
	if len(payload.Revisions) == 0 {
		return errors.New("snapshot has no revisions")
	}

	revisionIndex := make(map[string]int, len(payload.Revisions))
	activeCount := 0
	for index, revision := range payload.Revisions {
		if revision.Number != index+1 || revision.ID != revisionID(revision.Number) {
			return errors.New("snapshot revision sequence is not continuous")
		}
		if revision.State != RevisionDraft && revision.State != RevisionActive && revision.State != RevisionRetired {
			return errors.New("snapshot revision state invalid")
		}
		if revision.State == RevisionActive {
			activeCount++
		}
		if revision.State == RevisionDraft && index != len(payload.Revisions)-1 {
			return errors.New("snapshot draft is not at the end")
		}
		expectedPrevID := ""
		if index > 0 {
			expectedPrevID = payload.Revisions[index-1].ID
		}
		if revision.PrevID != expectedPrevID {
			return errors.New("snapshot revision predecessor chain broken")
		}
		if _, exists := revisionIndex[revision.ID]; exists {
			return errors.New("snapshot duplicate revision id")
		}
		revisionIndex[revision.ID] = index

		seenFingerprints := make(map[string]struct{}, len(revision.Entries))
		for _, entry := range revision.Entries {
			if entry.RevisionID != revision.ID {
				return errors.New("snapshot entry ownership mismatch")
			}
			if strings.TrimSpace(entry.Name) == "" || entry.Fingerprint == "" || !validAction(entry.Action) {
				return errors.New("snapshot entry fields invalid")
			}
			if _, duplicate := seenFingerprints[entry.Fingerprint]; duplicate {
				return errors.New("snapshot duplicate entry fingerprint")
			}
			seenFingerprints[entry.Fingerprint] = struct{}{}
		}
		if revisionDigest(revision.Entries) != revision.Digest {
			return errors.New("snapshot revision digest mismatch")
		}
	}
	if activeCount > 1 {
		return errors.New("snapshot has more than one active revision")
	}
	if payload.Revisions[len(payload.Revisions)-1].State != RevisionDraft {
		return errors.New("snapshot does not end with a draft")
	}

	seenConnections := make(map[string]struct{}, len(payload.Connections))
	for _, verdict := range payload.Connections {
		if strings.TrimSpace(verdict.ConnectionID) == "" {
			return errors.New("snapshot connection id invalid")
		}
		if _, duplicate := seenConnections[verdict.ConnectionID]; duplicate {
			return errors.New("snapshot duplicate connection id")
		}
		seenConnections[verdict.ConnectionID] = struct{}{}

		index, pinned := revisionIndex[verdict.RevisionID]
		if !pinned {
			return errors.New("snapshot connection pins a missing revision")
		}
		if verdict.RevisionNumber != payload.Revisions[index].Number {
			return errors.New("snapshot connection pinned revision number mismatch")
		}
		if verdict.State != ConnectionOpenState && verdict.State != ConnectionClosedState {
			return errors.New("snapshot connection state invalid")
		}
		if !validAction(verdict.Action) {
			return errors.New("snapshot connection action invalid")
		}
		if verdict.RequestCount < 1 {
			return errors.New("snapshot connection request counter invalid")
		}
	}
	return nil
}

// Restore validates a snapshot and atomically replaces the gate state. Any
// validation failure returns ErrBadSnapshot and leaves the current state
// untouched.
func (g *HelloFingerprintGate) Restore(data []byte) error {
	payload, err := decodeSnapshot(data)
	if err != nil {
		return ErrBadSnapshot
	}
	if err := validateSnapshot(payload); err != nil {
		return ErrBadSnapshot
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	g.defaultAction = payload.DefaultAction
	g.revisions = make([]*gateRevision, 0, len(payload.Revisions))
	for _, revision := range payload.Revisions {
		entries := make([]DirectoryEntry, len(revision.Entries))
		copy(entries, revision.Entries)
		g.revisions = append(g.revisions, &gateRevision{
			id:      revision.ID,
			number:  revision.Number,
			state:   revision.State,
			prevID:  revision.PrevID,
			digest:  revision.Digest,
			entries: entries,
		})
	}
	g.connections = make(map[string]*ConnectionVerdict, len(payload.Connections))
	for _, verdict := range payload.Connections {
		connectionVerdict := verdict
		g.connections[connectionVerdict.ConnectionID] = &connectionVerdict
	}
	return nil
}

package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

var (
	ErrInvalidPath       = errors.New("invalid socket path")
	ErrInvalidOwner      = errors.New("invalid path owner")
	ErrInvalidToken      = errors.New("invalid path token")
	ErrInvalidMode       = errors.New("invalid socket mode")
	ErrPathExists        = errors.New("socket path already reserved")
	ErrPathNotFound      = errors.New("socket path not found")
	ErrPathState         = errors.New("socket path state conflict")
	ErrPathNotReady      = errors.New("socket path not ready")
	ErrPathReplaced      = errors.New("socket path replaced")
	ErrPathLimit         = errors.New("socket path limit reached")
	ErrGeneration        = errors.New("invalid listener generation")
	ErrGenerationClosed  = errors.New("listener generation closed")
	ErrInvalidPeer       = errors.New("invalid peer record")
	ErrPeerExists        = errors.New("peer already registered")
	ErrPeerLimit         = errors.New("peer limit reached")
	ErrPeerUnknown       = errors.New("peer not registered")
	ErrPeerMismatch      = errors.New("peer credential mismatch")
	ErrPeerGeneration    = errors.New("peer start generation mismatch")
	ErrInvalidRequest    = errors.New("invalid admission request")
	ErrAdmissionExists   = errors.New("request identifier already used")
	ErrAdmissionNotFound = errors.New("admission not found")
	ErrBadSnapshot       = errors.New("malformed gate snapshot")
)

// Socket path states.
const (
	PathReserved = "reserved"
	PathReady    = "ready"
	PathReplaced = "replaced"
)

// Admission states.
const (
	AdmissionAdmitted  = "admitted"
	AdmissionCompleted = "completed"
)

// Path replacement reasons recorded on PathBinding.Reason.
const (
	ReasonOwnerChanged  = "owner_changed"
	ReasonTokenReplaced = "path_replaced"
	ReasonModeChanged   = "mode_changed"
)

// Audit rejection codes.
const (
	AuditPathNotFound      = "path_not_found"
	AuditPathNotReady      = "path_not_ready"
	AuditPathReplaced      = "path_replaced"
	AuditGenerationClosed  = "generation_closed"
	AuditGenerationUnknown = "generation_unknown"
	AuditPeerUnknown       = "peer_unknown"
	AuditPeerMismatch      = "peer_mismatch"
	AuditPeerGeneration    = "peer_generation"
)

// GateConfig carries the hard limits of the gate.
type GateConfig struct {
	MaxPaths int
	MaxPeers int
}

// PathBinding is one local socket path and its ownership record.
type PathBinding struct {
	Path       string
	OwnerUID   string
	Token      string
	Mode       uint32
	Generation uint64
	State      string
	Reason     string
}

// Peer is one registered peer process identity.
type Peer struct {
	ID              string
	UID             string
	StartGeneration uint64
}

// PeerCredential is the credential presented by one peer at admission.
type PeerCredential struct {
	PeerID          string
	UID             string
	StartGeneration uint64
}

// Admission is one accepted connection request.
type Admission struct {
	ID         string
	Path       string
	PeerID     string
	Generation uint64
	State      string
}

// AuditEvent is one rejected admission with its reason code.
type AuditEvent struct {
	Seq        int
	RequestID  string
	Path       string
	PeerID     string
	Code       string
	Generation uint64
}

const (
	snapshotMagic   = "gsb/batch57-go-safety-sys-11/socket_peer_credential_gate"
	snapshotVersion = 1
)

// gateSnapshot is the serializable full state of the gate.
type gateSnapshot struct {
	Magic      string        `json:"magic"`
	Version    int           `json:"version"`
	Config     GateConfig    `json:"config"`
	Paths      []PathBinding `json:"paths"`
	Peers      []Peer        `json:"peers"`
	Admissions []Admission   `json:"admissions"`
	Audit      []AuditEvent  `json:"audit"`
	AuditSeq   int           `json:"audit_seq"`
}

// SocketPeerCredentialGate owns socket paths, peers and admissions.
//
// Every state transition and admission decision runs under the same mutex so
// that path occupation, readiness, generation rotation and request
// idempotency are atomic with respect to concurrent callers.
type SocketPeerCredentialGate struct {
	cfg        GateConfig
	mu         sync.Mutex
	paths      map[string]PathBinding
	peers      map[string]Peer
	admissions map[string]Admission
	audit      []AuditEvent
	auditSeq   int
}

// NewSocketPeerCredentialGate builds an empty gate with the given limits.
func NewSocketPeerCredentialGate(cfg GateConfig) *SocketPeerCredentialGate {
	return &SocketPeerCredentialGate{
		cfg:        cfg,
		paths:      make(map[string]PathBinding),
		peers:      make(map[string]Peer),
		admissions: make(map[string]Admission),
	}
}

// Config returns the limits the gate was built with.
func (g *SocketPeerCredentialGate) Config() GateConfig {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg
}

// ReservePath creates the exclusive placeholder of one socket path.
func (g *SocketPeerCredentialGate) ReservePath(path, ownerUID, token string, mode uint32) (PathBinding, error) {
	path = strings.TrimSpace(path)
	ownerUID = strings.TrimSpace(ownerUID)
	token = strings.TrimSpace(token)
	if path == "" {
		return PathBinding{}, ErrInvalidPath
	}
	if ownerUID == "" {
		return PathBinding{}, ErrInvalidOwner
	}
	if token == "" {
		return PathBinding{}, ErrInvalidToken
	}
	if mode != 0o600 {
		return PathBinding{}, ErrInvalidMode
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	if _, exists := g.paths[path]; exists {
		return PathBinding{}, ErrPathExists
	}
	if len(g.paths) >= g.cfg.MaxPaths {
		return PathBinding{}, ErrPathLimit
	}

	binding := PathBinding{
		Path:     path,
		OwnerUID: ownerUID,
		Token:    token,
		Mode:     mode,
		State:    PathReserved,
	}
	g.paths[path] = binding
	return binding, nil
}

// MarkReady moves one reserved path into the ready state and records the
// listener generation that is serving it.
func (g *SocketPeerCredentialGate) MarkReady(path string, generation uint64) (PathBinding, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	binding, ok := g.paths[strings.TrimSpace(path)]
	if !ok {
		return PathBinding{}, ErrPathNotFound
	}
	if binding.State != PathReserved {
		return PathBinding{}, ErrPathState
	}
	if generation == 0 {
		return PathBinding{}, ErrGeneration
	}

	binding.State = PathReady
	binding.Generation = generation
	g.paths[binding.Path] = binding
	return binding, nil
}

// RotateGeneration advances the listener generation of one ready path. The
// new generation must be strictly greater than the current one.
func (g *SocketPeerCredentialGate) RotateGeneration(path string, generation uint64) (PathBinding, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	binding, ok := g.paths[strings.TrimSpace(path)]
	if !ok {
		return PathBinding{}, ErrPathNotFound
	}
	if binding.State != PathReady {
		return PathBinding{}, ErrPathState
	}
	if generation <= binding.Generation {
		return PathBinding{}, ErrGeneration
	}

	binding.Generation = generation
	g.paths[binding.Path] = binding
	return binding, nil
}

// ObservePath reconciles one path against freshly observed metadata. A mismatch
// in owner, path marker (token) or mode permanently moves the binding into the
// replaced state; replaced bindings never return to ready.
func (g *SocketPeerCredentialGate) ObservePath(path, ownerUID, token string, mode uint32) (PathBinding, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	binding, ok := g.paths[strings.TrimSpace(path)]
	if !ok {
		return PathBinding{}, ErrPathNotFound
	}
	if binding.State == PathReplaced {
		return binding, nil
	}

	observedOwner := strings.TrimSpace(ownerUID)
	observedToken := strings.TrimSpace(token)
	switch {
	case observedOwner != binding.OwnerUID:
		binding.State = PathReplaced
		binding.Reason = ReasonOwnerChanged
	case observedToken != binding.Token:
		binding.State = PathReplaced
		binding.Reason = ReasonTokenReplaced
	case mode != binding.Mode:
		binding.State = PathReplaced
		binding.Reason = ReasonModeChanged
	}

	g.paths[binding.Path] = binding
	return binding, nil
}

// RegisterPeer records one peer identity and its start generation. Peer IDs are
// the unique identity key; the user identifier and start generation are
// mandatory and are checked again at admission.
func (g *SocketPeerCredentialGate) RegisterPeer(peerID, uid string, startGeneration uint64) (Peer, error) {
	peerID = strings.TrimSpace(peerID)
	uid = strings.TrimSpace(uid)
	if peerID == "" || uid == "" || startGeneration == 0 {
		return Peer{}, ErrInvalidPeer
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	if _, exists := g.peers[peerID]; exists {
		return Peer{}, ErrPeerExists
	}
	if len(g.peers) >= g.cfg.MaxPeers {
		return Peer{}, ErrPeerLimit
	}

	peer := Peer{ID: peerID, UID: uid, StartGeneration: startGeneration}
	g.peers[peerID] = peer
	return peer, nil
}

// Admit checks one connection request against the request idempotency record,
// the path state and listener generation, and finally the registered peer
// identity, user identifier and start generation. Every rejection appends one
// audit event with the next sequence number.
func (g *SocketPeerCredentialGate) Admit(requestID, path string, listenerGeneration uint64, cred PeerCredential) (Admission, error) {
	requestID = strings.TrimSpace(requestID)
	path = strings.TrimSpace(path)
	if requestID == "" {
		return Admission{}, ErrInvalidRequest
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	// Stage 1: request identifier idempotency. A repeated submission for the
	// same path returns the first admission; reuse on another path conflicts.
	if existing, ok := g.admissions[requestID]; ok {
		if existing.Path == path {
			return existing, nil
		}
		return Admission{}, ErrAdmissionExists
	}

	// Stage 2: path state and listener generation.
	binding, pathOK := g.paths[path]
	peerID := strings.TrimSpace(cred.PeerID)
	if !pathOK {
		g.recordAuditLocked(requestID, path, peerID, AuditPathNotFound, listenerGeneration)
		return Admission{}, ErrPathNotFound
	}
	if binding.State == PathReplaced {
		g.recordAuditLocked(requestID, path, peerID, AuditPathReplaced, listenerGeneration)
		return Admission{}, ErrPathReplaced
	}
	if binding.State != PathReady {
		g.recordAuditLocked(requestID, path, peerID, AuditPathNotReady, listenerGeneration)
		return Admission{}, ErrPathNotReady
	}
	if listenerGeneration < binding.Generation {
		g.recordAuditLocked(requestID, path, peerID, AuditGenerationClosed, listenerGeneration)
		return Admission{}, ErrGenerationClosed
	}
	if listenerGeneration > binding.Generation {
		g.recordAuditLocked(requestID, path, peerID, AuditGenerationUnknown, listenerGeneration)
		return Admission{}, ErrGeneration
	}

	// Stage 3: peer identity, user identifier and start generation.
	peer, peerOK := g.peers[peerID]
	if !peerOK {
		g.recordAuditLocked(requestID, path, peerID, AuditPeerUnknown, listenerGeneration)
		return Admission{}, ErrPeerUnknown
	}
	if strings.TrimSpace(cred.UID) != peer.UID {
		g.recordAuditLocked(requestID, path, peerID, AuditPeerMismatch, listenerGeneration)
		return Admission{}, ErrPeerMismatch
	}
	if cred.StartGeneration != peer.StartGeneration {
		g.recordAuditLocked(requestID, path, peerID, AuditPeerGeneration, listenerGeneration)
		return Admission{}, ErrPeerGeneration
	}

	admission := Admission{
		ID:         requestID,
		Path:       path,
		PeerID:     peerID,
		Generation: listenerGeneration,
		State:      AdmissionAdmitted,
	}
	g.admissions[requestID] = admission
	return admission, nil
}

// CompleteAdmission marks one admitted request as completed. It is idempotent
// and never blocked by later path replacement or generation rotation.
func (g *SocketPeerCredentialGate) CompleteAdmission(requestID string) (Admission, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	admission, ok := g.admissions[strings.TrimSpace(requestID)]
	if !ok {
		return Admission{}, ErrAdmissionNotFound
	}
	admission.State = AdmissionCompleted
	g.admissions[admission.ID] = admission
	return admission, nil
}

// Admissions lists every accepted request sorted stably by request identifier.
func (g *SocketPeerCredentialGate) Admissions() []Admission {
	g.mu.Lock()
	defer g.mu.Unlock()

	out := make([]Admission, 0, len(g.admissions))
	for _, admission := range g.admissions {
		out = append(out, admission)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// AuditEvents lists rejection events in sequence order.
func (g *SocketPeerCredentialGate) AuditEvents() []AuditEvent {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]AuditEvent(nil), g.audit...)
}

// PathStateOf returns one path record.
func (g *SocketPeerCredentialGate) PathStateOf(path string) (PathBinding, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	binding, ok := g.paths[strings.TrimSpace(path)]
	return binding, ok
}

// AdmissionOf returns one admission record.
func (g *SocketPeerCredentialGate) AdmissionOf(requestID string) (Admission, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	admission, ok := g.admissions[strings.TrimSpace(requestID)]
	return admission, ok
}

// Snapshot exports paths, peers, admissions and the audit sequence as JSON.
func (g *SocketPeerCredentialGate) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	snap := gateSnapshot{
		Magic:      snapshotMagic,
		Version:    snapshotVersion,
		Config:     g.cfg,
		AuditSeq:   g.auditSeq,
		Audit:      append([]AuditEvent(nil), g.audit...),
		Paths:      make([]PathBinding, 0, len(g.paths)),
		Peers:      make([]Peer, 0, len(g.peers)),
		Admissions: make([]Admission, 0, len(g.admissions)),
	}
	for _, binding := range g.paths {
		snap.Paths = append(snap.Paths, binding)
	}
	sort.Slice(snap.Paths, func(i, j int) bool { return snap.Paths[i].Path < snap.Paths[j].Path })
	for _, peer := range g.peers {
		snap.Peers = append(snap.Peers, peer)
	}
	sort.Slice(snap.Peers, func(i, j int) bool { return snap.Peers[i].ID < snap.Peers[j].ID })
	for _, admission := range g.admissions {
		snap.Admissions = append(snap.Admissions, admission)
	}
	sort.Slice(snap.Admissions, func(i, j int) bool { return snap.Admissions[i].ID < snap.Admissions[j].ID })

	return json.Marshal(snap)
}

// Restore loads a snapshot. The payload is fully decoded and validated before
// any live state is touched, so a malformed snapshot returns ErrBadSnapshot and
// leaves the current gate unchanged. State transitions serialized by a
// snapshot (including replaced paths and monotonic generations) are restored
// verbatim.
func (g *SocketPeerCredentialGate) Restore(data []byte) error {
	var snap gateSnapshot
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Magic != snapshotMagic || snap.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	paths := make(map[string]PathBinding, len(snap.Paths))
	for _, binding := range snap.Paths {
		if strings.TrimSpace(binding.Path) == "" ||
			strings.TrimSpace(binding.OwnerUID) == "" ||
			strings.TrimSpace(binding.Token) == "" ||
			binding.Mode != 0o600 {
			return ErrBadSnapshot
		}
		switch binding.State {
		case PathReserved, PathReady, PathReplaced:
		default:
			return ErrBadSnapshot
		}
		if binding.State == PathReady && binding.Generation == 0 {
			return ErrBadSnapshot
		}
		key := strings.TrimSpace(binding.Path)
		if _, exists := paths[key]; exists {
			return ErrBadSnapshot
		}
		binding.Path = key
		binding.OwnerUID = strings.TrimSpace(binding.OwnerUID)
		binding.Token = strings.TrimSpace(binding.Token)
		paths[key] = binding
	}

	peers := make(map[string]Peer, len(snap.Peers))
	for _, peer := range snap.Peers {
		if strings.TrimSpace(peer.ID) == "" ||
			strings.TrimSpace(peer.UID) == "" ||
			peer.StartGeneration == 0 {
			return ErrBadSnapshot
		}
		key := strings.TrimSpace(peer.ID)
		if _, exists := peers[key]; exists {
			return ErrBadSnapshot
		}
		peer.ID = key
		peer.UID = strings.TrimSpace(peer.UID)
		peers[key] = peer
	}

	admissions := make(map[string]Admission, len(snap.Admissions))
	for _, admission := range snap.Admissions {
		if strings.TrimSpace(admission.ID) == "" || strings.TrimSpace(admission.Path) == "" {
			return ErrBadSnapshot
		}
		if admission.State != AdmissionAdmitted && admission.State != AdmissionCompleted {
			return ErrBadSnapshot
		}
		pathKey := strings.TrimSpace(admission.Path)
		peerKey := strings.TrimSpace(admission.PeerID)
		if _, ok := paths[pathKey]; !ok {
			return ErrBadSnapshot
		}
		if _, ok := peers[peerKey]; !ok {
			return ErrBadSnapshot
		}
		key := strings.TrimSpace(admission.ID)
		if _, exists := admissions[key]; exists {
			return ErrBadSnapshot
		}
		admission.ID = key
		admission.Path = pathKey
		admission.PeerID = peerKey
		admissions[key] = admission
	}

	for index, event := range snap.Audit {
		if event.Seq != index+1 {
			return ErrBadSnapshot
		}
		if strings.TrimSpace(event.RequestID) == "" || strings.TrimSpace(event.Path) == "" {
			return ErrBadSnapshot
		}
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.cfg = snap.Config
	g.paths = paths
	g.peers = peers
	g.admissions = admissions
	g.audit = append([]AuditEvent(nil), snap.Audit...)
	g.auditSeq = snap.AuditSeq
	if g.auditSeq < len(g.audit) {
		g.auditSeq = len(g.audit)
	}
	return nil
}

// recordAuditLocked appends one rejection event with the next sequence number.
// Callers must hold g.mu.
func (g *SocketPeerCredentialGate) recordAuditLocked(requestID, path, peerID, code string, generation uint64) {
	g.auditSeq++
	g.audit = append(g.audit, AuditEvent{
		Seq:        g.auditSeq,
		RequestID:  requestID,
		Path:       path,
		PeerID:     peerID,
		Code:       code,
		Generation: generation,
	})
}

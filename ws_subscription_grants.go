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
	ErrInvalidConnection  = errors.New("invalid connection")
	ErrConnectionExists   = errors.New("connection already registered")
	ErrConnectionMiss     = errors.New("connection not found")
	ErrConnectionLimit    = errors.New("connection limit reached")
	ErrConnectionState    = errors.New("connection state conflict")
	ErrConnectionDraining = errors.New("connection is draining")
	ErrConnectionClosed   = errors.New("connection is closed")
	ErrInvalidGrant       = errors.New("invalid subscription grant")
	ErrGrantExists        = errors.New("subscription grant already exists")
	ErrGrantMiss          = errors.New("subscription grant not found")
	ErrGrantRevoked       = errors.New("subscription grant revoked")
	ErrSubscriptionLimit  = errors.New("per-connection subscription limit reached")
	ErrRevisionStale      = errors.New("authorization revision is stale")
	ErrScopeDenied        = errors.New("topic pattern outside granted scopes")
	ErrNotGranted         = errors.New("no subscription grant for topic")
	ErrSeqReplay          = errors.New("delivery sequence not increasing")
	ErrBadSnapshot        = errors.New("malformed subscription snapshot")
)

// Connection states.
const (
	ConnectionEstablished = "established"
	ConnectionDraining    = "draining"
	ConnectionClosed      = "closed"
)

// Grant states.
const (
	GrantGranted = "granted"
	GrantRevoked = "revoked"
)

// Revocation reasons.
const (
	ReasonScopeNarrowed = "scope_narrowed"
	ReasonManual        = "manual_revocation"
	ReasonRevisionStale = "revision_stale"
)

const (
	defaultMaxConnections                = 100
	defaultMaxSubscriptionsPerConnection = 32
	snapshotFormatVersion                = 1
)

// GrantConfig carries the hard limits of the module.
type GrantConfig struct {
	MaxConnections                int
	MaxSubscriptionsPerConnection int
}

// Connection is one long-lived connection and its pinned authorization revision.
type Connection struct {
	ConnectionID    string
	SubjectID       string
	State           string
	Revision        int64
	LastDeliverySeq int64
}

// Grant is one granted topic pattern bound to an authorization revision.
type Grant struct {
	GrantID       string
	ConnectionID  string
	TopicPattern  string
	Revision      int64
	State         string
	LastSeq       int64
	RevokedReason string
}

// RevisionResult reports the effect of a scope change on grants.
type RevisionResult struct {
	SubjectID           string
	OldRevision         int64
	NewRevision         int64
	AffectedConnections []string
	RevokedGrants       []string
	RetainedGrants      []string
}

// DeliveryReceipt records one accepted delivery sequence number.
type DeliveryReceipt struct {
	DeliveryID   string
	GrantID      string
	ConnectionID string
	Topic        string
	Seq          int64
	Revision     int64
}

type subjectState struct {
	scopes   []string
	revision int64
}

type snapshotSubject struct {
	SubjectID string   `json:"subject_id"`
	Scopes    []string `json:"scopes"`
	Revision  int64    `json:"revision"`
}

type snapshotPayload struct {
	Version     int               `json:"version"`
	Subjects    []snapshotSubject `json:"subjects"`
	Connections []Connection      `json:"connections"`
	Grants      []Grant           `json:"grants"`
}

// WsSubscriptionGrants owns connections, topic grants and scope revisions.
type WsSubscriptionGrants struct {
	cfg              GrantConfig
	mu               sync.Mutex
	subjects         map[string]*subjectState
	connections      map[string]*Connection
	grants           map[string]*Grant
	topicIndex       map[string]map[string]string
	connectionGrants map[string][]string
}

// NewWsSubscriptionGrants builds an empty module with the given limits.
func NewWsSubscriptionGrants(cfg GrantConfig) *WsSubscriptionGrants {
	if cfg.MaxConnections <= 0 {
		cfg.MaxConnections = defaultMaxConnections
	}
	if cfg.MaxSubscriptionsPerConnection <= 0 {
		cfg.MaxSubscriptionsPerConnection = defaultMaxSubscriptionsPerConnection
	}
	w := &WsSubscriptionGrants{cfg: cfg}
	w.ensureLocked()
	return w
}

// Config returns the normalized limits.
func (w *WsSubscriptionGrants) Config() GrantConfig {
	return w.cfg
}

func (w *WsSubscriptionGrants) ensureLocked() {
	if w.cfg.MaxConnections <= 0 {
		w.cfg.MaxConnections = defaultMaxConnections
	}
	if w.cfg.MaxSubscriptionsPerConnection <= 0 {
		w.cfg.MaxSubscriptionsPerConnection = defaultMaxSubscriptionsPerConnection
	}
	if w.subjects == nil {
		w.subjects = make(map[string]*subjectState)
	}
	if w.connections == nil {
		w.connections = make(map[string]*Connection)
	}
	if w.grants == nil {
		w.grants = make(map[string]*Grant)
	}
	if w.topicIndex == nil {
		w.topicIndex = make(map[string]map[string]string)
	}
	if w.connectionGrants == nil {
		w.connectionGrants = make(map[string][]string)
	}
}

// parseTopicPattern validates a dot-segmented pattern. "*" matches exactly one
// segment and "#" is only legal as the final segment, where it matches at
// least one segment.
func parseTopicPattern(pattern string) ([]string, error) {
	if pattern == "" {
		return nil, ErrInvalidGrant
	}
	segments := strings.Split(pattern, ".")
	for index, segment := range segments {
		if segment == "" {
			return nil, ErrInvalidGrant
		}
		if segment == "#" && index != len(segments)-1 {
			return nil, ErrInvalidGrant
		}
	}
	return segments, nil
}

func segmentMatches(patternSegment, topicSegment string) bool {
	return patternSegment == "*" || patternSegment == topicSegment
}

// patternMatches reports whether the concrete topic is covered by the pattern.
func patternMatches(pattern, topic string) bool {
	patternSegments, err := parseTopicPattern(pattern)
	if err != nil || topic == "" {
		return false
	}
	topicSegments := strings.Split(topic, ".")
	for _, segment := range topicSegments {
		if segment == "" {
			return false
		}
	}
	last := len(patternSegments) - 1
	if patternSegments[last] == "#" {
		prefix := patternSegments[:last]
		if len(topicSegments) < len(patternSegments) {
			return false
		}
		for index, patternSegment := range prefix {
			if !segmentMatches(patternSegment, topicSegments[index]) {
				return false
			}
		}
		return true
	}
	if len(topicSegments) != len(patternSegments) {
		return false
	}
	for index, patternSegment := range patternSegments {
		if !segmentMatches(patternSegment, topicSegments[index]) {
			return false
		}
	}
	return true
}

// scopeCoversPattern reports whether at least one current scope covers the
// requested topic pattern, using the same segment matching rules.
func scopeCoversPattern(scopes []string, topicPattern string) bool {
	for _, scope := range scopes {
		if patternMatches(scope, topicPattern) {
			return true
		}
	}
	return false
}

func normalizeScopes(scopes []string) ([]string, error) {
	normalized := make([]string, 0, len(scopes))
	seen := make(map[string]struct{}, len(scopes))
	for _, scope := range scopes {
		if _, err := parseTopicPattern(scope); err != nil {
			return nil, err
		}
		if _, duplicate := seen[scope]; duplicate {
			continue
		}
		seen[scope] = struct{}{}
		normalized = append(normalized, scope)
	}
	sort.Strings(normalized)
	return normalized, nil
}

func grantSpecificity(grant *Grant) (wildcardSegments, segmentCount int) {
	segments := strings.Split(grant.TopicPattern, ".")
	for _, segment := range segments {
		if segment == "*" || segment == "#" {
			wildcardSegments++
		}
	}
	return wildcardSegments, len(segments)
}

// grantMoreSpecific orders two matching grants for delivery selection:
// fewer wildcard segments first, then more segments, then grant id lexical.
func grantMoreSpecific(candidate, current *Grant) bool {
	candidateWildcards, candidateSegments := grantSpecificity(candidate)
	currentWildcards, currentSegments := grantSpecificity(current)
	if candidateWildcards != currentWildcards {
		return candidateWildcards < currentWildcards
	}
	if candidateSegments != currentSegments {
		return candidateSegments > currentSegments
	}
	return candidate.GrantID < current.GrantID
}

func sortedIDSet(ids map[string]struct{}) []string {
	result := make([]string, 0, len(ids))
	for id := range ids {
		result = append(result, id)
	}
	sort.Strings(result)
	return result
}

func subjectRevisionLocked(subject *subjectState) int64 {
	if subject == nil {
		return 0
	}
	return subject.revision
}

// RegisterConnection pins the current authorization revision on a new connection.
func (w *WsSubscriptionGrants) RegisterConnection(connectionID, subjectID string, revision int64) (Connection, error) {
	if strings.TrimSpace(connectionID) == "" || strings.TrimSpace(subjectID) == "" {
		return Connection{}, ErrInvalidConnection
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	w.ensureLocked()

	if _, exists := w.connections[connectionID]; exists {
		return Connection{}, ErrConnectionExists
	}
	if revision != subjectRevisionLocked(w.subjects[subjectID]) {
		return Connection{}, ErrRevisionStale
	}
	if len(w.connections) >= w.cfg.MaxConnections {
		return Connection{}, ErrConnectionLimit
	}

	connection := &Connection{
		ConnectionID: connectionID,
		SubjectID:    subjectID,
		State:        ConnectionEstablished,
		Revision:     revision,
	}
	w.connections[connectionID] = connection
	w.topicIndex[connectionID] = make(map[string]string)
	return *connection, nil
}

// SetScopes replaces the subject scopes wholesale and advances its revision.
// Every existing granted subscription is recomputed against the new scopes.
func (w *WsSubscriptionGrants) SetScopes(subjectID string, scopes []string) (RevisionResult, error) {
	normalized, err := normalizeScopes(scopes)
	if err != nil {
		return RevisionResult{}, err
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	w.ensureLocked()

	subject := w.subjects[subjectID]
	oldRevision := subjectRevisionLocked(subject)
	newRevision := oldRevision + 1
	if subject == nil {
		subject = &subjectState{}
		w.subjects[subjectID] = subject
	}
	subject.scopes = normalized
	subject.revision = newRevision

	result := RevisionResult{
		SubjectID:   subjectID,
		OldRevision: oldRevision,
		NewRevision: newRevision,
	}
	affectedConnections := make(map[string]struct{})

	for connectionID, connection := range w.connections {
		if connection.SubjectID != subjectID {
			continue
		}
		for _, grantID := range w.connectionGrants[connectionID] {
			grant := w.grants[grantID]
			if grant == nil || grant.State != GrantGranted {
				continue
			}
			affectedConnections[connectionID] = struct{}{}
			if scopeCoversPattern(normalized, grant.TopicPattern) {
				grant.Revision = newRevision
				result.RetainedGrants = append(result.RetainedGrants, grantID)
			} else {
				grant.State = GrantRevoked
				grant.RevokedReason = ReasonScopeNarrowed
				result.RevokedGrants = append(result.RevokedGrants, grantID)
			}
		}
	}

	result.AffectedConnections = sortedIDSet(affectedConnections)
	sort.Strings(result.RevokedGrants)
	sort.Strings(result.RetainedGrants)
	return result, nil
}

// Scopes returns the current scopes and revision of one subject.
func (w *WsSubscriptionGrants) Scopes(subjectID string) ([]string, int64, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.ensureLocked()

	subject, ok := w.subjects[subjectID]
	if !ok {
		return nil, 0, false
	}
	return append([]string(nil), subject.scopes...), subject.revision, true
}

// RequestSubscription asks for one topic pattern on an established connection.
func (w *WsSubscriptionGrants) RequestSubscription(connectionID, grantID, topicPattern string, revision int64) (Grant, error) {
	if _, err := parseTopicPattern(topicPattern); err != nil {
		return Grant{}, err
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	w.ensureLocked()

	connection, ok := w.connections[connectionID]
	if !ok {
		return Grant{}, ErrConnectionMiss
	}
	switch connection.State {
	case ConnectionDraining:
		return Grant{}, ErrConnectionDraining
	case ConnectionClosed:
		return Grant{}, ErrConnectionClosed
	case ConnectionEstablished:
	default:
		return Grant{}, ErrConnectionState
	}

	// One connection + one topic pattern maps to a single grant. A repeated
	// application replays the original record; a revoked tombstone is rejected.
	if topicByPattern := w.topicIndex[connectionID]; topicByPattern != nil {
		if existingID, exists := topicByPattern[topicPattern]; exists {
			existing := w.grants[existingID]
			if existing == nil {
				delete(topicByPattern, topicPattern)
			} else if existing.State == GrantRevoked {
				return Grant{}, ErrGrantRevoked
			} else {
				return *existing, nil
			}
		}
	}

	// New grants must carry a revision matching both the connection pin and
	// the subject's current authorization revision.
	subjectRevision := subjectRevisionLocked(w.subjects[connection.SubjectID])
	if revision != connection.Revision || revision != subjectRevision {
		return Grant{}, ErrRevisionStale
	}

	if _, exists := w.grants[grantID]; exists {
		return Grant{}, ErrGrantExists
	}

	activeGrants := 0
	for _, existingID := range w.connectionGrants[connectionID] {
		if grant := w.grants[existingID]; grant != nil && grant.State == GrantGranted {
			activeGrants++
		}
	}
	if activeGrants >= w.cfg.MaxSubscriptionsPerConnection {
		return Grant{}, ErrSubscriptionLimit
	}

	var scopes []string
	if subject := w.subjects[connection.SubjectID]; subject != nil {
		scopes = subject.scopes
	}
	if !scopeCoversPattern(scopes, topicPattern) {
		return Grant{}, ErrScopeDenied
	}

	grant := &Grant{
		GrantID:      grantID,
		ConnectionID: connectionID,
		TopicPattern: topicPattern,
		Revision:     revision,
		State:        GrantGranted,
	}
	w.grants[grantID] = grant
	w.topicIndex[connectionID][topicPattern] = grantID
	w.connectionGrants[connectionID] = append(w.connectionGrants[connectionID], grantID)
	return *grant, nil
}

// GrantState returns one subscription grant record.
func (w *WsSubscriptionGrants) GrantState(grantID string) (Grant, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.ensureLocked()

	grant, ok := w.grants[grantID]
	if !ok {
		return Grant{}, false
	}
	return *grant, true
}

// GrantsForConnection lists all grants of one connection ordered by grant id.
func (w *WsSubscriptionGrants) GrantsForConnection(connectionID string) []Grant {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.ensureLocked()

	ids := append([]string(nil), w.connectionGrants[connectionID]...)
	sort.Strings(ids)
	grants := make([]Grant, 0, len(ids))
	for _, grantID := range ids {
		if grant := w.grants[grantID]; grant != nil {
			grants = append(grants, *grant)
		}
	}
	return grants
}

// Deliver re-checks the connection's grants for the topic and records the seq.
func (w *WsSubscriptionGrants) Deliver(connectionID, topic string, seq int64) (DeliveryReceipt, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.ensureLocked()

	connection, ok := w.connections[connectionID]
	if !ok {
		return DeliveryReceipt{}, ErrConnectionMiss
	}
	if connection.State == ConnectionClosed {
		return DeliveryReceipt{}, ErrConnectionClosed
	}

	var selected *Grant
	revokedMatch := false
	for _, grantID := range w.connectionGrants[connectionID] {
		grant := w.grants[grantID]
		if grant == nil || !patternMatches(grant.TopicPattern, topic) {
			continue
		}
		switch grant.State {
		case GrantRevoked:
			revokedMatch = true
		case GrantGranted:
			if selected == nil || grantMoreSpecific(grant, selected) {
				selected = grant
			}
		}
	}

	if selected == nil {
		if revokedMatch {
			return DeliveryReceipt{}, ErrGrantRevoked
		}
		return DeliveryReceipt{}, ErrNotGranted
	}

	if seq <= selected.LastSeq {
		return DeliveryReceipt{}, ErrSeqReplay
	}

	selected.LastSeq = seq
	connection.LastDeliverySeq = seq

	return DeliveryReceipt{
		DeliveryID:   fmt.Sprintf("delivery-%s-%d", selected.GrantID, seq),
		GrantID:      selected.GrantID,
		ConnectionID: connectionID,
		Topic:        topic,
		Seq:          seq,
		Revision:     selected.Revision,
	}, nil
}

// RevokeGrant withdraws one grant; repeating the call returns the same record.
func (w *WsSubscriptionGrants) RevokeGrant(grantID, reason string) (Grant, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.ensureLocked()

	grant, ok := w.grants[grantID]
	if !ok {
		return Grant{}, ErrGrantMiss
	}
	if grant.State == GrantRevoked {
		return *grant, nil
	}
	if reason == "" {
		reason = ReasonManual
	}
	grant.State = GrantRevoked
	grant.RevokedReason = reason
	return *grant, nil
}

// CloseConnection moves an established connection into draining.
func (w *WsSubscriptionGrants) CloseConnection(connectionID string) (Connection, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.ensureLocked()

	connection, ok := w.connections[connectionID]
	if !ok {
		return Connection{}, ErrConnectionMiss
	}
	if connection.State == ConnectionClosed {
		return *connection, ErrConnectionClosed
	}
	connection.State = ConnectionDraining
	return *connection, nil
}

// FinalizeConnection moves a draining connection into closed.
func (w *WsSubscriptionGrants) FinalizeConnection(connectionID string) (Connection, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.ensureLocked()

	connection, ok := w.connections[connectionID]
	if !ok {
		return Connection{}, ErrConnectionMiss
	}
	if connection.State != ConnectionDraining {
		return *connection, ErrConnectionState
	}
	connection.State = ConnectionClosed
	return *connection, nil
}

// ConnectionState returns one connection record.
func (w *WsSubscriptionGrants) ConnectionState(connectionID string) (Connection, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.ensureLocked()

	connection, ok := w.connections[connectionID]
	if !ok {
		return Connection{}, false
	}
	return *connection, true
}

// Snapshot exports connections, grants, subject scopes and revisions and seqs.
func (w *WsSubscriptionGrants) Snapshot() ([]byte, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.ensureLocked()

	payload := snapshotPayload{Version: snapshotFormatVersion}

	subjectIDs := make([]string, 0, len(w.subjects))
	for subjectID := range w.subjects {
		subjectIDs = append(subjectIDs, subjectID)
	}
	sort.Strings(subjectIDs)
	for _, subjectID := range subjectIDs {
		subject := w.subjects[subjectID]
		payload.Subjects = append(payload.Subjects, snapshotSubject{
			SubjectID: subjectID,
			Scopes:    append([]string(nil), subject.scopes...),
			Revision:  subject.revision,
		})
	}

	connectionIDs := make([]string, 0, len(w.connections))
	for connectionID := range w.connections {
		connectionIDs = append(connectionIDs, connectionID)
	}
	sort.Strings(connectionIDs)
	for _, connectionID := range connectionIDs {
		payload.Connections = append(payload.Connections, *w.connections[connectionID])
	}

	grantIDs := make([]string, 0, len(w.grants))
	for grantID := range w.grants {
		grantIDs = append(grantIDs, grantID)
	}
	sort.Strings(grantIDs)
	for _, grantID := range grantIDs {
		payload.Grants = append(payload.Grants, *w.grants[grantID])
	}

	data, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore loads a snapshot. A malformed payload leaves the current state
// untouched; grants whose revision does not match the restored subject
// revision are downgraded to revoked with reason revision_stale.
func (w *WsSubscriptionGrants) Restore(data []byte) error {
	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}
	if payload.Version != snapshotFormatVersion {
		return ErrBadSnapshot
	}

	subjects := make(map[string]*subjectState, len(payload.Subjects))
	for _, entry := range payload.Subjects {
		if _, duplicate := subjects[entry.SubjectID]; duplicate {
			return ErrBadSnapshot
		}
		subjects[entry.SubjectID] = &subjectState{
			scopes:   append([]string(nil), entry.Scopes...),
			revision: entry.Revision,
		}
	}

	connections := make(map[string]*Connection, len(payload.Connections))
	for _, entry := range payload.Connections {
		if entry.ConnectionID == "" {
			return ErrBadSnapshot
		}
		if _, duplicate := connections[entry.ConnectionID]; duplicate {
			return ErrBadSnapshot
		}
		switch entry.State {
		case ConnectionEstablished, ConnectionDraining, ConnectionClosed:
		default:
			return ErrBadSnapshot
		}
		connection := entry
		connections[entry.ConnectionID] = &connection
	}

	grants := make(map[string]*Grant, len(payload.Grants))
	topicIndex := make(map[string]map[string]string)
	connectionGrants := make(map[string][]string)
	for _, entry := range payload.Grants {
		if entry.GrantID == "" {
			return ErrBadSnapshot
		}
		if _, duplicate := grants[entry.GrantID]; duplicate {
			return ErrBadSnapshot
		}
		connection, ok := connections[entry.ConnectionID]
		if !ok {
			return ErrBadSnapshot
		}
		currentRevision := subjectRevisionLocked(subjects[connection.SubjectID])

		grant := entry
		if grant.State == GrantGranted && grant.Revision != currentRevision {
			grant.State = GrantRevoked
			grant.RevokedReason = ReasonRevisionStale
		}
		grants[grant.GrantID] = &grant

		if topicIndex[grant.ConnectionID] == nil {
			topicIndex[grant.ConnectionID] = make(map[string]string)
		}
		topicIndex[grant.ConnectionID][grant.TopicPattern] = grant.GrantID
		connectionGrants[grant.ConnectionID] = append(connectionGrants[grant.ConnectionID], grant.GrantID)
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	w.subjects = subjects
	w.connections = connections
	w.grants = grants
	w.topicIndex = topicIndex
	w.connectionGrants = connectionGrants
	return nil
}

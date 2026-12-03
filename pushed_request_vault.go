package task

import (
	"crypto/rand"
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
	ErrInvalidConfig     = errors.New("invalid vault config")
	ErrInvalidCaller     = errors.New("invalid caller")
	ErrInvalidRequest    = errors.New("invalid request")
	ErrRequestTooLarge   = errors.New("request exceeds byte limit")
	ErrCallerLimit       = errors.New("caller unconsumed reference limit reached")
	ErrReferenceNotFound = errors.New("request reference not found")
	ErrRefNotOwned       = errors.New("request reference not owned by caller")
	ErrRefConsumed       = errors.New("request reference already consumed")
	ErrRefRevoked        = errors.New("request reference revoked")
	ErrRefExpired        = errors.New("request reference expired")
	ErrRefState          = errors.New("request reference state conflict")
	ErrDigestMismatch    = errors.New("request digest mismatch")
	ErrBadSnapshot       = errors.New("malformed vault snapshot")
)

// Reference states.
const (
	RefRetrievable = "retrievable"
	RefConsumed    = "consumed"
	RefRevoked     = "revoked"
	RefExpired     = "expired"
)

// VaultConfig carries the hard budgets of the vault.
type VaultConfig struct {
	MaxUnconsumedPerCaller int
	MaxRequestBytes        int
	MaxSnapshotBytes       int
	RefTTLTicks            int64
}

// PushedRequest is the frozen authorization request behind a reference.
type PushedRequest struct {
	RequestID   string
	CallerID    string
	Digest      string
	ParamsCount int
	Bytes       int
}

// RequestReference is the unguessable handle handed to the caller.
type RequestReference struct {
	ID            string
	RequestID     string
	CallerID      string
	Digest        string
	State         string
	IssuedAtTick  int64
	ExpiresAtTick int64
}

// FrozenRequest is the immutable request object returned on retrieval.
type FrozenRequest struct {
	RequestID    string
	ReferenceID  string
	CallerID     string
	Digest       string
	Params       map[string]string
	FrozenAtTick int64
}

// VaultStats is a read-only counter view of the vault.
type VaultStats struct {
	Tick       int64
	Requests   int
	References int
	Unconsumed int
}

// snapshotFormatVersion is the schema version embedded in Snapshot payloads.
const snapshotFormatVersion = 1

type pushedRequestRecord struct {
	header   PushedRequest
	params   map[string]string
	frozenAt int64
}

type referenceRecord struct {
	ref RequestReference
}

// PushedRequestVault freezes pushed authorization requests behind single-use
// unguessable references with per-caller budgets.
type PushedRequestVault struct {
	mu         sync.Mutex
	cfg        VaultConfig
	tick       int64
	requests   map[string]*pushedRequestRecord
	references map[string]*referenceRecord
}

// NewPushedRequestVault builds an empty vault with the given budgets.
func NewPushedRequestVault(cfg VaultConfig) *PushedRequestVault {
	return &PushedRequestVault{
		cfg:        cfg,
		requests:   make(map[string]*pushedRequestRecord),
		references: make(map[string]*referenceRecord),
	}
}

// Config returns the budgets the vault was built with.
func (v *PushedRequestVault) Config() VaultConfig {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.cfg
}

// AdvanceTick moves the logical tick by one and reports the new value.
func (v *PushedRequestVault) AdvanceTick() int64 {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.tick++
	return v.tick
}

// Tick returns the current logical tick.
func (v *PushedRequestVault) Tick() int64 {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.tick
}

// PushRequest freezes one request and returns a retrievable reference.
func (v *PushedRequestVault) PushRequest(callerID string, params map[string]string) (RequestReference, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	if strings.TrimSpace(callerID) == "" {
		return RequestReference{}, ErrInvalidCaller
	}
	if len(params) == 0 {
		return RequestReference{}, ErrInvalidRequest
	}
	for key := range params {
		if strings.TrimSpace(key) == "" {
			return RequestReference{}, ErrInvalidRequest
		}
	}

	size := requestByteSize(params)
	if size > v.cfg.MaxRequestBytes {
		return RequestReference{}, ErrRequestTooLarge
	}
	if v.liveUnconsumedLocked(callerID) >= v.cfg.MaxUnconsumedPerCaller {
		return RequestReference{}, ErrCallerLimit
	}

	requestID, err := newRandomID("req_")
	if err != nil {
		return RequestReference{}, err
	}
	referenceID, err := newRandomID("ref_")
	if err != nil {
		return RequestReference{}, err
	}

	frozenParams := cloneStringMap(params)
	digest := digestParams(frozenParams)
	issuedAt := v.tick
	expiresAt := issuedAt + v.cfg.RefTTLTicks

	request := &pushedRequestRecord{
		header: PushedRequest{
			RequestID:   requestID,
			CallerID:    callerID,
			Digest:      digest,
			ParamsCount: len(frozenParams),
			Bytes:       size,
		},
		params:   frozenParams,
		frozenAt: issuedAt,
	}
	reference := RequestReference{
		ID:            referenceID,
		RequestID:     requestID,
		CallerID:      callerID,
		Digest:        digest,
		State:         RefRetrievable,
		IssuedAtTick:  issuedAt,
		ExpiresAtTick: expiresAt,
	}

	v.requests[requestID] = request
	v.references[referenceID] = &referenceRecord{ref: reference}
	return reference, nil
}

// Retrieve returns the frozen request once and marks the reference consumed.
func (v *PushedRequestVault) Retrieve(referenceID, callerID, presentedDigest string) (FrozenRequest, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	record, ok := v.references[referenceID]
	if !ok {
		return FrozenRequest{}, ErrReferenceNotFound
	}
	if record.ref.CallerID != callerID {
		return FrozenRequest{}, ErrRefNotOwned
	}

	// A retrievable reference that has reached its expiry tick is dead.
	if record.ref.State == RefRetrievable && v.tick >= record.ref.ExpiresAtTick {
		record.ref.State = RefExpired
		return FrozenRequest{}, ErrRefExpired
	}

	switch record.ref.State {
	case RefConsumed:
		return FrozenRequest{}, ErrRefConsumed
	case RefRevoked:
		return FrozenRequest{}, ErrRefRevoked
	case RefExpired:
		return FrozenRequest{}, ErrRefExpired
	case RefRetrievable:
		// Live reference: the presented digest must match the frozen digest.
	default:
		return FrozenRequest{}, ErrRefState
	}

	// A digest mismatch is only a failed attempt; the reference stays live.
	if presentedDigest != record.ref.Digest {
		return FrozenRequest{}, ErrDigestMismatch
	}

	request, ok := v.requests[record.ref.RequestID]
	if !ok {
		return FrozenRequest{}, ErrReferenceNotFound
	}

	// Consumption and the returned copy are committed in this same critical section.
	record.ref.State = RefConsumed
	return FrozenRequest{
		RequestID:    request.header.RequestID,
		ReferenceID:  record.ref.ID,
		CallerID:     request.header.CallerID,
		Digest:       request.header.Digest,
		Params:       cloneStringMap(request.params),
		FrozenAtTick: request.frozenAt,
	}, nil
}

// RevokeReference retires one unconsumed reference.
func (v *PushedRequestVault) RevokeReference(referenceID, callerID string) (RequestReference, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	record, ok := v.references[referenceID]
	if !ok {
		return RequestReference{}, ErrReferenceNotFound
	}
	if record.ref.CallerID != callerID {
		return RequestReference{}, ErrRefNotOwned
	}
	if record.ref.State != RefRetrievable {
		return RequestReference{}, ErrRefState
	}

	record.ref.State = RefRevoked
	return record.ref, nil
}

// ReissueReference issues a fresh reference and revokes the old one.
func (v *PushedRequestVault) ReissueReference(referenceID, callerID string) (RequestReference, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	old, ok := v.references[referenceID]
	if !ok {
		return RequestReference{}, ErrReferenceNotFound
	}
	if old.ref.CallerID != callerID {
		return RequestReference{}, ErrRefNotOwned
	}

	if old.ref.State == RefRetrievable && v.tick >= old.ref.ExpiresAtTick {
		old.ref.State = RefExpired
		return RequestReference{}, ErrRefExpired
	}
	if old.ref.State != RefRetrievable {
		if old.ref.State == RefExpired {
			return RequestReference{}, ErrRefExpired
		}
		return RequestReference{}, ErrRefState
	}

	request, ok := v.requests[old.ref.RequestID]
	if !ok {
		return RequestReference{}, ErrReferenceNotFound
	}

	newID, err := newRandomID("ref_")
	if err != nil {
		return RequestReference{}, err
	}

	issuedAt := v.tick
	fresh := RequestReference{
		ID:            newID,
		RequestID:     request.header.RequestID,
		CallerID:      old.ref.CallerID,
		Digest:        old.ref.Digest,
		State:         RefRetrievable,
		IssuedAtTick:  issuedAt,
		ExpiresAtTick: issuedAt + v.cfg.RefTTLTicks,
	}

	old.ref.State = RefRevoked
	v.references[newID] = &referenceRecord{ref: fresh}
	return fresh, nil
}

// UnconsumedCount counts the live references of one caller.
func (v *PushedRequestVault) UnconsumedCount(callerID string) int {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.liveUnconsumedLocked(callerID)
}

// SweepExpired marks every expired retrievable reference and reports their ids.
func (v *PushedRequestVault) SweepExpired() []string {
	v.mu.Lock()
	defer v.mu.Unlock()

	swept := make([]string, 0)
	for id, record := range v.references {
		if record.ref.State == RefRetrievable && v.tick >= record.ref.ExpiresAtTick {
			record.ref.State = RefExpired
			swept = append(swept, id)
		}
	}
	sort.Strings(swept)
	return swept
}

// ReferenceOf returns one reference record.
func (v *PushedRequestVault) ReferenceOf(referenceID string) (RequestReference, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	record, ok := v.references[referenceID]
	if !ok {
		return RequestReference{}, false
	}
	return record.ref, true
}

// FrozenRequestOf returns the frozen request behind one reference.
func (v *PushedRequestVault) FrozenRequestOf(referenceID string) (FrozenRequest, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()

	record, ok := v.references[referenceID]
	if !ok {
		return FrozenRequest{}, false
	}
	request, ok := v.requests[record.ref.RequestID]
	if !ok {
		return FrozenRequest{}, false
	}
	return FrozenRequest{
		RequestID:    request.header.RequestID,
		ReferenceID:  record.ref.ID,
		CallerID:     request.header.CallerID,
		Digest:       request.header.Digest,
		Params:       cloneStringMap(request.params),
		FrozenAtTick: request.frozenAt,
	}, true
}

// RequestOf returns the request record behind one request id.
func (v *PushedRequestVault) RequestOf(requestID string) (PushedRequest, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	request, ok := v.requests[requestID]
	if !ok {
		return PushedRequest{}, false
	}
	return request.header, true
}

// Stats returns the current counters.
func (v *PushedRequestVault) Stats() VaultStats {
	v.mu.Lock()
	defer v.mu.Unlock()

	unconsumed := 0
	for _, record := range v.references {
		if record.ref.State == RefRetrievable && v.tick < record.ref.ExpiresAtTick {
			unconsumed++
		}
	}
	return VaultStats{
		Tick:       v.tick,
		Requests:   len(v.requests),
		References: len(v.references),
		Unconsumed: unconsumed,
	}
}

// Snapshot exports tick, requests, frozen params and references.
func (v *PushedRequestVault) Snapshot() ([]byte, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	snapshot := snapshotPayload{
		Version:    snapshotFormatVersion,
		Tick:       v.tick,
		Config:     v.cfg,
		Requests:   make([]snapshotRequest, 0, len(v.requests)),
		References: make([]snapshotReference, 0, len(v.references)),
	}

	for _, request := range v.requests {
		snapshot.Requests = append(snapshot.Requests, snapshotRequest{
			RequestID:    request.header.RequestID,
			CallerID:     request.header.CallerID,
			Digest:       request.header.Digest,
			ParamsCount:  request.header.ParamsCount,
			Bytes:        request.header.Bytes,
			FrozenAtTick: request.frozenAt,
			Params:       cloneStringMap(request.params),
		})
	}
	for _, record := range v.references {
		snapshot.References = append(snapshot.References, snapshotReference{
			ID:            record.ref.ID,
			RequestID:     record.ref.RequestID,
			CallerID:      record.ref.CallerID,
			Digest:        record.ref.Digest,
			State:         record.ref.State,
			IssuedAtTick:  record.ref.IssuedAtTick,
			ExpiresAtTick: record.ref.ExpiresAtTick,
		})
	}

	sort.Slice(snapshot.Requests, func(i, j int) bool {
		return snapshot.Requests[i].RequestID < snapshot.Requests[j].RequestID
	})
	sort.Slice(snapshot.References, func(i, j int) bool {
		return snapshot.References[i].ID < snapshot.References[j].ID
	})

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, fmt.Errorf("encode pushed request vault snapshot: %w", err)
	}
	return data, nil
}

// Restore loads a snapshot atomically.
func (v *PushedRequestVault) Restore(data []byte) error {
	v.mu.Lock()
	defer v.mu.Unlock()

	if v.cfg.MaxSnapshotBytes > 0 && len(data) > v.cfg.MaxSnapshotBytes {
		return ErrBadSnapshot
	}

	var snapshot snapshotPayload
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Version != snapshotFormatVersion || snapshot.Tick < 0 {
		return ErrBadSnapshot
	}

	requests := make(map[string]*pushedRequestRecord, len(snapshot.Requests))
	for index := range snapshot.Requests {
		entry := snapshot.Requests[index]
		if entry.RequestID == "" || entry.CallerID == "" || entry.Digest == "" || entry.Params == nil {
			return ErrBadSnapshot
		}
		if entry.ParamsCount != len(entry.Params) || entry.Bytes != requestByteSize(entry.Params) {
			return ErrBadSnapshot
		}
		if digestParams(entry.Params) != entry.Digest {
			return ErrBadSnapshot
		}
		if _, exists := requests[entry.RequestID]; exists {
			return ErrBadSnapshot
		}
		requests[entry.RequestID] = &pushedRequestRecord{
			header: PushedRequest{
				RequestID:   entry.RequestID,
				CallerID:    entry.CallerID,
				Digest:      entry.Digest,
				ParamsCount: entry.ParamsCount,
				Bytes:       entry.Bytes,
			},
			params:   cloneStringMap(entry.Params),
			frozenAt: entry.FrozenAtTick,
		}
	}

	references := make(map[string]*referenceRecord, len(snapshot.References))
	for index := range snapshot.References {
		entry := snapshot.References[index]
		if entry.ID == "" || entry.RequestID == "" || entry.CallerID == "" || entry.Digest == "" {
			return ErrBadSnapshot
		}
		request, exists := requests[entry.RequestID]
		if !exists {
			return ErrBadSnapshot
		}
		if request.header.CallerID != entry.CallerID || request.header.Digest != entry.Digest {
			return ErrBadSnapshot
		}
		switch entry.State {
		case RefRetrievable, RefConsumed, RefRevoked, RefExpired:
		default:
			return ErrBadSnapshot
		}
		if entry.IssuedAtTick < 0 || entry.ExpiresAtTick < entry.IssuedAtTick {
			return ErrBadSnapshot
		}
		if _, exists := references[entry.ID]; exists {
			return ErrBadSnapshot
		}
		references[entry.ID] = &referenceRecord{ref: RequestReference{
			ID:            entry.ID,
			RequestID:     entry.RequestID,
			CallerID:      entry.CallerID,
			Digest:        entry.Digest,
			State:         entry.State,
			IssuedAtTick:  entry.IssuedAtTick,
			ExpiresAtTick: entry.ExpiresAtTick,
		}}
	}

	// Every field validated: commit the restored state with one map swap.
	v.tick = snapshot.Tick
	v.requests = requests
	v.references = references
	return nil
}

// liveUnconsumedLocked counts references that are still retrievable and have
// not reached their expiry tick. Callers must hold v.mu.
func (v *PushedRequestVault) liveUnconsumedLocked(callerID string) int {
	count := 0
	for _, record := range v.references {
		reference := record.ref
		if reference.CallerID == callerID &&
			reference.State == RefRetrievable &&
			v.tick < reference.ExpiresAtTick {
			count++
		}
	}
	return count
}

// requestByteSize sums the byte lengths of every key and value.
func requestByteSize(params map[string]string) int {
	total := 0
	for key, value := range params {
		total += len(key) + len(value)
	}
	return total
}

// digestParams builds a stable digest over the frozen parameter set. Keys are
// sorted and every field is length-prefixed, so map iteration order and
// embedded separators cannot influence the digest.
func digestParams(params map[string]string) string {
	keys := make([]string, 0, len(params))
	for key := range params {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	hasher := sha256.New()
	var lengthBuffer [8]byte
	writeField := func(field string) {
		binary.BigEndian.PutUint64(lengthBuffer[:], uint64(len(field)))
		_, _ = hasher.Write(lengthBuffer[:])
		_, _ = hasher.Write([]byte(field))
	}
	for _, key := range keys {
		writeField(key)
		writeField(params[key])
	}
	return "sha256:" + hex.EncodeToString(hasher.Sum(nil))
}

func cloneStringMap(source map[string]string) map[string]string {
	cloned := make(map[string]string, len(source))
	for key, value := range source {
		cloned[key] = value
	}
	return cloned
}

func newRandomID(prefix string) (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("generate random %s identifier: %w", prefix, err)
	}
	return prefix + hex.EncodeToString(raw[:]), nil
}

type snapshotPayload struct {
	Version    int                 `json:"version"`
	Tick       int64               `json:"tick"`
	Config     VaultConfig         `json:"config"`
	Requests   []snapshotRequest   `json:"requests"`
	References []snapshotReference `json:"references"`
}

type snapshotRequest struct {
	RequestID    string            `json:"request_id"`
	CallerID     string            `json:"caller_id"`
	Digest       string            `json:"digest"`
	ParamsCount  int               `json:"params_count"`
	Bytes        int               `json:"bytes"`
	FrozenAtTick int64             `json:"frozen_at_tick"`
	Params       map[string]string `json:"params"`
}

type snapshotReference struct {
	ID            string `json:"id"`
	RequestID     string `json:"request_id"`
	CallerID      string `json:"caller_id"`
	Digest        string `json:"digest"`
	State         string `json:"state"`
	IssuedAtTick  int64  `json:"issued_at_tick"`
	ExpiresAtTick int64  `json:"expires_at_tick"`
}

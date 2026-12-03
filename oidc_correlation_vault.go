package task

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported by the correlation vault.
var (
	ErrInvalidRequest  = errors.New("invalid authorize request")
	ErrStateExists     = errors.New("state already registered")
	ErrStateNotFound   = errors.New("state not found")
	ErrStateConsumed   = errors.New("state already consumed")
	ErrStateExpired    = errors.New("state expired")
	ErrStateRevoked    = errors.New("state revoked")
	ErrNonceMismatch   = errors.New("nonce mismatch")
	ErrBindingMismatch = errors.New("binding mismatch")
	ErrBrowserLimit    = errors.New("browser pending limit reached")
	ErrClientLimit     = errors.New("client pending limit reached")
	ErrBadSnapshot     = errors.New("malformed correlation snapshot")
)

// Record status values.
const (
	RecordPending  = "pending"
	RecordConsumed = "consumed"
	RecordExpired  = "expired"
	RecordRevoked  = "revoked"
)

type VaultConfig struct {
	MaxPendingPerBrowser int
	MaxPendingPerClient  int
	RecordTTL            time.Duration
}

type BeginRequest struct {
	OriginSession string
	BrowserID     string
	ClientID      string
	State         string
	Nonce         string
	RedirectURI   string
}

type CorrelationGrant struct {
	State         string
	Nonce         string
	OriginSession string
	BrowserID     string
	ClientID      string
	RedirectURI   string
	IssuedAt      time.Time
	ExpiresAt     time.Time
}

type CorrelationRecord struct {
	State          string    `json:"state"`
	StateDigest    string    `json:"stateDigest"`
	NonceDigest    string    `json:"nonceDigest"`
	OriginSession  string    `json:"originSession"`
	BrowserID      string    `json:"browserId"`
	ClientID       string    `json:"clientId"`
	RedirectURI    string    `json:"redirectUri"`
	Status         string    `json:"status"`
	IssuedAt       time.Time `json:"issuedAt"`
	ExpiresAt      time.Time `json:"expiresAt"`
	ConsumedAt     time.Time `json:"consumedAt"`
	RevokedAt      time.Time `json:"revokedAt"`
	SessionGrantID string    `json:"sessionGrantId"`
}

type CallbackProof struct {
	BrowserID   string
	ClientID    string
	State       string
	Nonce       string
	RedirectURI string
}

type SessionGrant struct {
	SessionID     string
	ClientID      string
	BrowserID     string
	State         string
	EstablishedAt time.Time
}

type OidcCorrelationVault struct {
	cfg         VaultConfig
	now         time.Time
	mu          sync.Mutex
	order       []string
	records     map[string]*CorrelationRecord
	nextSession int
}

func NewOidcCorrelationVault(cfg VaultConfig) *OidcCorrelationVault {
	return &OidcCorrelationVault{cfg: cfg, records: map[string]*CorrelationRecord{}}
}

func (v *OidcCorrelationVault) Config() VaultConfig { return v.cfg }

func (v *OidcCorrelationVault) SetNow(now time.Time) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.now = now
}

func digestValue(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

func normalizeRedirect(uri string) string {
	return strings.TrimRight(strings.ToLower(strings.TrimSpace(uri)), "/")
}

func (v *OidcCorrelationVault) pendingByBrowserLocked(browserID string) int {
	n := 0
	for _, rec := range v.records {
		if rec.Status == RecordPending && rec.BrowserID == browserID {
			n++
		}
	}
	return n
}

func (v *OidcCorrelationVault) pendingByClientLocked(clientID string) int {
	n := 0
	for _, rec := range v.records {
		if rec.Status == RecordPending && rec.ClientID == clientID {
			n++
		}
	}
	return n
}

func (v *OidcCorrelationVault) Begin(req BeginRequest) (CorrelationGrant, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if strings.TrimSpace(req.OriginSession) == "" || strings.TrimSpace(req.BrowserID) == "" ||
		strings.TrimSpace(req.ClientID) == "" || strings.TrimSpace(req.State) == "" ||
		strings.TrimSpace(req.Nonce) == "" || strings.TrimSpace(req.RedirectURI) == "" {
		return CorrelationGrant{}, ErrInvalidRequest
	}
	if _, exists := v.records[req.State]; exists {
		return CorrelationGrant{}, ErrStateExists
	}
	if v.cfg.MaxPendingPerBrowser > 0 && v.pendingByBrowserLocked(req.BrowserID) >= v.cfg.MaxPendingPerBrowser {
		return CorrelationGrant{}, ErrBrowserLimit
	}
	if v.cfg.MaxPendingPerClient > 0 && v.pendingByClientLocked(req.ClientID) >= v.cfg.MaxPendingPerClient {
		return CorrelationGrant{}, ErrClientLimit
	}
	rec := &CorrelationRecord{
		State:         req.State,
		StateDigest:   digestValue(req.State),
		NonceDigest:   digestValue(req.Nonce),
		OriginSession: req.OriginSession,
		BrowserID:     req.BrowserID,
		ClientID:      req.ClientID,
		RedirectURI:   req.RedirectURI,
		Status:        RecordPending,
		IssuedAt:      v.now,
		ExpiresAt:     v.now.Add(v.cfg.RecordTTL),
	}
	v.records[req.State] = rec
	v.order = append(v.order, req.State)
	return CorrelationGrant{
		State:         rec.State,
		Nonce:         req.Nonce,
		OriginSession: rec.OriginSession,
		BrowserID:     rec.BrowserID,
		ClientID:      rec.ClientID,
		RedirectURI:   rec.RedirectURI,
		IssuedAt:      rec.IssuedAt,
		ExpiresAt:     rec.ExpiresAt,
	}, nil
}

func (v *OidcCorrelationVault) Lookup(state string) (CorrelationRecord, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	rec, ok := v.records[state]
	if !ok {
		return CorrelationRecord{}, false
	}
	return *rec, true
}

func (v *OidcCorrelationVault) Complete(proof CallbackProof) (SessionGrant, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	rec, ok := v.records[proof.State]
	if !ok {
		return SessionGrant{}, ErrStateNotFound
	}
	switch rec.Status {
	case RecordConsumed:
		return SessionGrant{}, ErrStateConsumed
	case RecordRevoked:
		return SessionGrant{}, ErrStateRevoked
	case RecordExpired:
		return SessionGrant{}, ErrStateExpired
	}
	if !v.now.Before(rec.ExpiresAt) {
		rec.Status = RecordExpired
		rec.NonceDigest = ""
		return SessionGrant{}, ErrStateExpired
	}
	if digestValue(proof.Nonce) != rec.NonceDigest {
		return SessionGrant{}, ErrNonceMismatch
	}
	if proof.BrowserID != rec.BrowserID || proof.ClientID != rec.ClientID ||
		normalizeRedirect(proof.RedirectURI) != normalizeRedirect(rec.RedirectURI) {
		return SessionGrant{}, ErrBindingMismatch
	}
	v.nextSession++
	sessionID := fmt.Sprintf("session-%d", v.nextSession)
	rec.Status = RecordConsumed
	rec.ConsumedAt = v.now
	rec.SessionGrantID = sessionID
	rec.NonceDigest = ""
	return SessionGrant{
		SessionID:     sessionID,
		ClientID:      rec.ClientID,
		BrowserID:     rec.BrowserID,
		State:         rec.State,
		EstablishedAt: v.now,
	}, nil
}

func (v *OidcCorrelationVault) RevokeBySession(originSession string) int {
	v.mu.Lock()
	defer v.mu.Unlock()
	n := 0
	for _, rec := range v.records {
		if rec.Status == RecordPending && rec.OriginSession == originSession {
			rec.Status = RecordRevoked
			rec.RevokedAt = v.now
			rec.NonceDigest = ""
			n++
		}
	}
	return n
}

func (v *OidcCorrelationVault) SweepExpired() int {
	v.mu.Lock()
	defer v.mu.Unlock()
	n := 0
	for _, rec := range v.records {
		if rec.Status == RecordPending && !v.now.Before(rec.ExpiresAt) {
			rec.Status = RecordExpired
			rec.NonceDigest = ""
			n++
		}
	}
	return n
}

func (v *OidcCorrelationVault) PendingCount(browserID string) int {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.pendingByBrowserLocked(browserID)
}

func (v *OidcCorrelationVault) PendingForClient(clientID string) int {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.pendingByClientLocked(clientID)
}

func (v *OidcCorrelationVault) RecordCount() int {
	v.mu.Lock()
	defer v.mu.Unlock()
	return len(v.records)
}

type vaultSnapshot struct {
	Version     int                 `json:"version"`
	Records     []CorrelationRecord `json:"records"`
	NextSession int                 `json:"nextSession"`
}

func (v *OidcCorrelationVault) Snapshot() ([]byte, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	snap := vaultSnapshot{Version: 1, NextSession: v.nextSession}
	for _, state := range v.order {
		if rec, ok := v.records[state]; ok {
			snap.Records = append(snap.Records, *rec)
		}
	}
	return json.Marshal(snap)
}

func (v *OidcCorrelationVault) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var snap vaultSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Version != 1 {
		return ErrBadSnapshot
	}
	records := make(map[string]*CorrelationRecord, len(snap.Records))
	order := make([]string, 0, len(snap.Records))
	for i := range snap.Records {
		rec := snap.Records[i]
		if rec.State == "" || rec.StateDigest == "" {
			return ErrBadSnapshot
		}
		switch rec.Status {
		case RecordPending, RecordConsumed, RecordExpired, RecordRevoked:
		default:
			return ErrBadSnapshot
		}
		if _, dup := records[rec.State]; dup {
			return ErrBadSnapshot
		}
		copied := rec
		records[rec.State] = &copied
		order = append(order, rec.State)
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	v.records = records
	v.order = order
	v.nextSession = snap.NextSession
	return nil
}

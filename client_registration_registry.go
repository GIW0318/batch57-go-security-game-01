package task

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
	ErrInvalidTenant   = errors.New("invalid tenant")
	ErrInvalidClient   = errors.New("invalid client identifier")
	ErrClientExists    = errors.New("client already registered")
	ErrClientSealed    = errors.New("client identifier sealed")
	ErrClientNotFound  = errors.New("client not found")
	ErrInvalidMetadata = errors.New("invalid client metadata")
	ErrTenantLimit     = errors.New("tenant client limit reached")
	ErrGenerationLimit = errors.New("secret generation limit reached")
	ErrClientPending   = errors.New("client not activated")
	ErrClientDisabled  = errors.New("client disabled")
	ErrClientState     = errors.New("client state conflict")
	ErrSecretMismatch  = errors.New("client secret mismatch")
	ErrBadSnapshot     = errors.New("malformed registration snapshot")
)

// Client registration states.
const (
	ClientPending  = "pending"
	ClientActive   = "active"
	ClientDisabled = "disabled"
	ClientSealed   = "sealed"
)

// Allowed grant types.
const (
	GrantAuthorizationCode = "authorization_code"
	GrantClientCredentials = "client_credentials"
)

// Allowed authentication methods.
const (
	AuthSecretBasic   = "client_secret_basic"
	AuthSecretPost    = "client_secret_post"
	AuthPrivateKeyJWT = "private_key_jwt"
)

// Metadata problem codes.
const (
	ProblemNameRequired      = "client_name_required"
	ProblemRedirectRequired  = "redirect_uri_required"
	ProblemRedirectInvalid   = "redirect_uri_invalid"
	ProblemRedirectInsecure  = "redirect_uri_insecure"
	ProblemRedirectLimit     = "redirect_uri_limit"
	ProblemRedirectDuplicate = "duplicate_redirect_uri"
	ProblemGrantRequired     = "grant_type_required"
	ProblemGrantUnknown      = "grant_type_unknown"
	ProblemGrantDuplicate    = "duplicate_grant_type"
	ProblemAuthRequired      = "auth_method_required"
	ProblemAuthUnknown       = "auth_method_unknown"
	ProblemAuthDuplicate     = "duplicate_auth_method"
)

const (
	snapshotVersion  = 1
	secretPrefix     = "cs_"
	secretByteLength = 32
	digestDomain     = "gsb/batch57-go-safety-auth-30|client-secret|v1|"
)

// RegistryConfig carries the hard limits of the registry.
type RegistryConfig struct {
	MaxClientsPerTenant int
	MaxRedirectURIs     int
	MaxGenerations      int
}

// ClientMetadata is the caller-supplied description of one client.
type ClientMetadata struct {
	ClientName   string
	RedirectURIs []string
	GrantTypes   []string
	AuthMethods  []string
}

// ClientRegistration is one caller record. SecretDigest is the only secret
// material retained after activation.
type ClientRegistration struct {
	ClientID       string
	TenantID       string
	State          string
	Generation     int
	SecretDigest   string
	ReinstateCount int
	Metadata       ClientMetadata
	CreatedAt      time.Time
	ActivatedAt    time.Time
	DisabledAt     time.Time
	SealedAt       time.Time
}

// MetadataReport lists the problems found in one metadata set.
type MetadataReport struct {
	Valid    bool
	Problems []string
}

// Activation is the one-time answer that carries the plaintext secret.
type Activation struct {
	ClientID     string
	TenantID     string
	Generation   int
	Secret       string
	SecretDigest string
	IssuedAt     time.Time
}

// ClientSession is the grant returned to an authenticated caller.
type ClientSession struct {
	ClientID   string
	TenantID   string
	Generation int
	IssuedAt   time.Time
}

// ClientRegistrationRegistry owns caller records, their metadata and their
// secret generations.
type ClientRegistrationRegistry struct {
	cfg     RegistryConfig
	mu      sync.Mutex
	now     time.Time
	clients map[string]*ClientRegistration
}

// snapshotEnvelope is the versioned on-disk/bytes representation of the
// registry. It carries the logical clock so a restored registry keeps the
// same time base.
type snapshotEnvelope struct {
	Version int              `json:"version"`
	Clock   time.Time        `json:"clock"`
	Clients []snapshotClient `json:"clients"`
}

type snapshotClient struct {
	ClientID       string         `json:"client_id"`
	TenantID       string         `json:"tenant_id"`
	State          string         `json:"state"`
	Generation     int            `json:"generation"`
	SecretDigest   string         `json:"secret_digest"`
	ReinstateCount int            `json:"reinstate_count"`
	Metadata       ClientMetadata `json:"metadata"`
	CreatedAt      time.Time      `json:"created_at"`
	ActivatedAt    time.Time      `json:"activated_at"`
	DisabledAt     time.Time      `json:"disabled_at"`
	SealedAt       time.Time      `json:"sealed_at"`
}

// NewClientRegistrationRegistry builds an empty registry with the given limits.
func NewClientRegistrationRegistry(cfg RegistryConfig) *ClientRegistrationRegistry {
	return &ClientRegistrationRegistry{
		cfg:     cfg,
		now:     time.Now().UTC(),
		clients: make(map[string]*ClientRegistration),
	}
}

// Config returns the limits the registry was built with.
func (r *ClientRegistrationRegistry) Config() RegistryConfig {
	return r.cfg
}

// SetNow moves the logical clock used for record timestamps.
func (r *ClientRegistrationRegistry) SetNow(now time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.now = now
}

// CheckMetadata validates one candidate metadata set and lists the problems.
func (r *ClientRegistrationRegistry) CheckMetadata(meta ClientMetadata) MetadataReport {
	problems := make([]string, 0)
	addProblem := func(code string) {
		for _, existing := range problems {
			if existing == code {
				return
			}
		}
		problems = append(problems, code)
	}

	if strings.TrimSpace(meta.ClientName) == "" {
		addProblem(ProblemNameRequired)
	}

	if len(meta.RedirectURIs) == 0 {
		addProblem(ProblemRedirectRequired)
	} else {
		seenRedirects := make(map[string]struct{}, len(meta.RedirectURIs))
		duplicateRedirect := false
		for _, redirectURI := range meta.RedirectURIs {
			if _, seen := seenRedirects[redirectURI]; seen {
				duplicateRedirect = true
			}
			seenRedirects[redirectURI] = struct{}{}
			if code := validateRedirectURI(redirectURI); code != "" {
				addProblem(code)
			}
		}
		if len(meta.RedirectURIs) > r.cfg.MaxRedirectURIs {
			addProblem(ProblemRedirectLimit)
		}
		if duplicateRedirect {
			addProblem(ProblemRedirectDuplicate)
		}
	}

	checkCodeList(meta.GrantTypes,
		[]string{GrantAuthorizationCode, GrantClientCredentials},
		ProblemGrantRequired, ProblemGrantUnknown, ProblemGrantDuplicate, addProblem)
	checkCodeList(meta.AuthMethods,
		[]string{AuthSecretBasic, AuthSecretPost, AuthPrivateKeyJWT},
		ProblemAuthRequired, ProblemAuthUnknown, ProblemAuthDuplicate, addProblem)

	return MetadataReport{Valid: len(problems) == 0, Problems: problems}
}

// Register creates one caller record in the pending state.
func (r *ClientRegistrationRegistry) Register(tenantID, clientID string, meta ClientMetadata) (ClientRegistration, error) {
	if strings.TrimSpace(tenantID) == "" {
		return ClientRegistration{}, ErrInvalidTenant
	}
	if strings.TrimSpace(clientID) == "" {
		return ClientRegistration{}, ErrInvalidClient
	}
	if report := r.CheckMetadata(meta); !report.Valid {
		return ClientRegistration{}, ErrInvalidMetadata
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	if existing, ok := r.clients[clientID]; ok {
		if existing.State == ClientDisabled || existing.State == ClientSealed {
			return ClientRegistration{}, ErrClientSealed
		}
		return ClientRegistration{}, ErrClientExists
	}

	tenantCount := 0
	for _, record := range r.clients {
		if record.TenantID == tenantID {
			tenantCount++
		}
	}
	if tenantCount >= r.cfg.MaxClientsPerTenant {
		return ClientRegistration{}, ErrTenantLimit
	}

	record := &ClientRegistration{
		ClientID:   clientID,
		TenantID:   tenantID,
		State:      ClientPending,
		Generation: 0,
		Metadata:   cloneMetadata(meta),
		CreatedAt:  r.currentTimeLocked(),
	}
	r.clients[clientID] = record
	return cloneRecord(record), nil
}

// Activate validates the pending metadata, issues a secret once and activates
// the caller.
func (r *ClientRegistrationRegistry) Activate(clientID string) (Activation, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	record, ok := r.clients[clientID]
	if !ok {
		return Activation{}, ErrClientNotFound
	}
	if record.State != ClientPending {
		return Activation{}, ErrClientState
	}
	if report := r.CheckMetadata(record.Metadata); !report.Valid {
		return Activation{}, ErrInvalidMetadata
	}

	secret, digest, generation, err := r.rotateSecretLocked(record)
	if err != nil {
		return Activation{}, err
	}

	now := r.currentTimeLocked()
	record.State = ClientActive
	record.ActivatedAt = now
	return Activation{
		ClientID:     record.ClientID,
		TenantID:     record.TenantID,
		Generation:   generation,
		Secret:       secret,
		SecretDigest: digest,
		IssuedAt:     now,
	}, nil
}

// Authenticate checks one caller secret against the stored digest.
func (r *ClientRegistrationRegistry) Authenticate(clientID, secret string) (ClientSession, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	record, ok := r.clients[clientID]
	if !ok {
		return ClientSession{}, ErrClientNotFound
	}

	switch record.State {
	case ClientPending:
		return ClientSession{}, ErrClientPending
	case ClientDisabled:
		return ClientSession{}, ErrClientDisabled
	case ClientSealed:
		return ClientSession{}, ErrClientSealed
	case ClientActive:
		providedDigest := digestClientSecret(secret)
		if subtle.ConstantTimeCompare([]byte(providedDigest), []byte(record.SecretDigest)) != 1 {
			return ClientSession{}, ErrSecretMismatch
		}
		return ClientSession{
			ClientID:   record.ClientID,
			TenantID:   record.TenantID,
			Generation: record.Generation,
			IssuedAt:   r.currentTimeLocked(),
		}, nil
	default:
		return ClientSession{}, ErrClientState
	}
}

// Disable blocks authentication and marks the identifier retired against
// registration. Already-disabled records are returned unchanged.
func (r *ClientRegistrationRegistry) Disable(clientID string) (ClientRegistration, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	record, ok := r.clients[clientID]
	if !ok {
		return ClientRegistration{}, ErrClientNotFound
	}

	switch record.State {
	case ClientDisabled:
		return cloneRecord(record), nil
	case ClientActive, ClientPending:
		record.State = ClientDisabled
		record.DisabledAt = r.currentTimeLocked()
		return cloneRecord(record), nil
	case ClientSealed:
		return ClientRegistration{}, ErrClientSealed
	default:
		return ClientRegistration{}, ErrClientState
	}
}

// Reinstate re-enables a disabled caller with a new secret generation.
func (r *ClientRegistrationRegistry) Reinstate(clientID string) (Activation, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	record, ok := r.clients[clientID]
	if !ok {
		return Activation{}, ErrClientNotFound
	}
	if record.State == ClientSealed {
		return Activation{}, ErrClientSealed
	}
	if record.State != ClientDisabled {
		return Activation{}, ErrClientState
	}

	secret, digest, generation, err := r.rotateSecretLocked(record)
	if err != nil {
		return Activation{}, err
	}

	record.ReinstateCount++
	record.State = ClientActive
	record.ActivatedAt = r.currentTimeLocked()
	return Activation{
		ClientID:     record.ClientID,
		TenantID:     record.TenantID,
		Generation:   generation,
		Secret:       secret,
		SecretDigest: digest,
		IssuedAt:     record.ActivatedAt,
	}, nil
}

// Seal retires one caller record permanently. Active records must be disabled
// first; repeated sealing returns the same record.
func (r *ClientRegistrationRegistry) Seal(clientID string) (ClientRegistration, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	record, ok := r.clients[clientID]
	if !ok {
		return ClientRegistration{}, ErrClientNotFound
	}

	switch record.State {
	case ClientSealed:
		return cloneRecord(record), nil
	case ClientDisabled, ClientPending:
		record.State = ClientSealed
		record.SealedAt = r.currentTimeLocked()
		return cloneRecord(record), nil
	case ClientActive:
		return ClientRegistration{}, ErrClientState
	default:
		return ClientRegistration{}, ErrClientState
	}
}

// StatusOf returns one caller record without plaintext secret material.
func (r *ClientRegistrationRegistry) StatusOf(clientID string) (ClientRegistration, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	record, ok := r.clients[clientID]
	if !ok {
		return ClientRegistration{}, false
	}
	return cloneRecord(record), true
}

// TenantClients lists one tenant's callers sorted by identifier, including
// disabled and sealed records retained for audit.
func (r *ClientRegistrationRegistry) TenantClients(tenantID string) []ClientRegistration {
	r.mu.Lock()
	defer r.mu.Unlock()

	clients := make([]ClientRegistration, 0)
	for _, record := range r.clients {
		if record.TenantID == tenantID {
			clients = append(clients, cloneRecord(record))
		}
	}
	sort.Slice(clients, func(i, j int) bool {
		return clients[i].ClientID < clients[j].ClientID
	})
	return clients
}

// Snapshot exports records, states, generations and secret digests together
// with the logical clock.
func (r *ClientRegistrationRegistry) Snapshot() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	ids := make([]string, 0, len(r.clients))
	for clientID := range r.clients {
		ids = append(ids, clientID)
	}
	sort.Strings(ids)

	envelope := snapshotEnvelope{
		Version: snapshotVersion,
		Clock:   r.currentTimeLocked(),
		Clients: make([]snapshotClient, 0, len(ids)),
	}
	for _, clientID := range ids {
		envelope.Clients = append(envelope.Clients, newSnapshotClient(r.clients[clientID]))
	}
	return json.Marshal(envelope)
}

// Restore loads a snapshot atomically. Any malformed payload leaves the
// current registry contents untouched.
func (r *ClientRegistrationRegistry) Restore(data []byte) error {
	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return ErrBadSnapshot
	}
	if envelope.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	restored := make(map[string]*ClientRegistration, len(envelope.Clients))
	for index := range envelope.Clients {
		record, err := envelope.Clients[index].toRecord()
		if err != nil {
			return ErrBadSnapshot
		}
		if _, duplicate := restored[record.ClientID]; duplicate {
			return ErrBadSnapshot
		}
		restored[record.ClientID] = record
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.clients = restored
	if !envelope.Clock.IsZero() {
		r.now = envelope.Clock
	}
	return nil
}

func (r *ClientRegistrationRegistry) currentTimeLocked() time.Time {
	if r.now.IsZero() {
		return time.Now().UTC()
	}
	return r.now
}

// rotateSecretLocked advances the record to the next generation, enforces the
// generation cap and replaces the stored digest. On cap failure or entropy
// failure the record is left exactly as it was.
func (r *ClientRegistrationRegistry) rotateSecretLocked(record *ClientRegistration) (secret string, digest string, generation int, err error) {
	nextGeneration := record.Generation + 1
	if nextGeneration > r.cfg.MaxGenerations {
		return "", "", 0, ErrGenerationLimit
	}
	secret, digest, err = newClientSecret()
	if err != nil {
		return "", "", 0, err
	}
	record.Generation = nextGeneration
	record.SecretDigest = digest
	return secret, digest, nextGeneration, nil
}

func newClientSecret() (string, string, error) {
	raw := make([]byte, secretByteLength)
	if _, err := rand.Read(raw); err != nil {
		return "", "", err
	}
	secret := secretPrefix + hex.EncodeToString(raw)
	return secret, digestClientSecret(secret), nil
}

func digestClientSecret(secret string) string {
	sum := sha256.Sum256([]byte(digestDomain + secret))
	return "sha256:" + hex.EncodeToString(sum[:])
}

// validateRedirectURI returns the problem code for one redirect URI, or an
// empty string when the URI satisfies the https/loopback-http rules.
func validateRedirectURI(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil || !parsed.IsAbs() || parsed.Hostname() == "" {
		return ProblemRedirectInvalid
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "https" && scheme != "http" {
		return ProblemRedirectInvalid
	}
	if scheme == "http" {
		host := strings.ToLower(parsed.Hostname())
		if host != "127.0.0.1" && host != "localhost" && host != "::1" {
			return ProblemRedirectInsecure
		}
	}
	return ""
}

// checkCodeList validates an enumerated code list: missing list, unknown
// values and duplicates each report their own problem code.
func checkCodeList(values, allowed []string, requiredCode, unknownCode, duplicateCode string, addProblem func(string)) {
	if len(values) == 0 {
		addProblem(requiredCode)
		return
	}
	seen := make(map[string]struct{}, len(values))
	duplicate := false
	for _, value := range values {
		if _, exists := seen[value]; exists {
			duplicate = true
		}
		seen[value] = struct{}{}
		if !containsString(allowed, value) {
			addProblem(unknownCode)
		}
	}
	if duplicate {
		addProblem(duplicateCode)
	}
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func cloneMetadata(meta ClientMetadata) ClientMetadata {
	cloned := meta
	cloned.RedirectURIs = append([]string(nil), meta.RedirectURIs...)
	cloned.GrantTypes = append([]string(nil), meta.GrantTypes...)
	cloned.AuthMethods = append([]string(nil), meta.AuthMethods...)
	return cloned
}

func cloneRecord(record *ClientRegistration) ClientRegistration {
	cloned := *record
	cloned.Metadata = cloneMetadata(record.Metadata)
	return cloned
}

func newSnapshotClient(record *ClientRegistration) snapshotClient {
	return snapshotClient{
		ClientID:       record.ClientID,
		TenantID:       record.TenantID,
		State:          record.State,
		Generation:     record.Generation,
		SecretDigest:   record.SecretDigest,
		ReinstateCount: record.ReinstateCount,
		Metadata:       cloneMetadata(record.Metadata),
		CreatedAt:      record.CreatedAt,
		ActivatedAt:    record.ActivatedAt,
		DisabledAt:     record.DisabledAt,
		SealedAt:       record.SealedAt,
	}
}

func (item snapshotClient) toRecord() (*ClientRegistration, error) {
	if strings.TrimSpace(item.ClientID) == "" || strings.TrimSpace(item.TenantID) == "" {
		return nil, ErrBadSnapshot
	}
	switch item.State {
	case ClientPending, ClientActive, ClientDisabled, ClientSealed:
	default:
		return nil, ErrBadSnapshot
	}
	if item.Generation < 0 || item.ReinstateCount < 0 {
		return nil, ErrBadSnapshot
	}
	return &ClientRegistration{
		ClientID:       item.ClientID,
		TenantID:       item.TenantID,
		State:          item.State,
		Generation:     item.Generation,
		SecretDigest:   item.SecretDigest,
		ReinstateCount: item.ReinstateCount,
		Metadata:       cloneMetadata(item.Metadata),
		CreatedAt:      item.CreatedAt,
		ActivatedAt:    item.ActivatedAt,
		DisabledAt:     item.DisabledAt,
		SealedAt:       item.SealedAt,
	}, nil
}

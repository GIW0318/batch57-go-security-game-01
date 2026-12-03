package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
)

// Error codes returned by the passkey registration ceremony module.
var (
	ErrInvalidCeremony   = errors.New("invalid registration ceremony")
	ErrInvalidCredential = errors.New("invalid credential")
	ErrCeremonyNotFound  = errors.New("registration ceremony not found")
	ErrCeremonyExpired   = errors.New("registration ceremony expired")
	ErrCeremonyState     = errors.New("registration ceremony state conflict")
	ErrCredentialExists  = errors.New("credential already registered")
	ErrChallengeUsed     = errors.New("registration challenge already used")
	ErrHandleConflict    = errors.New("user handle conflict")
	ErrPendingLimit      = errors.New("pending ceremony limit reached")
	ErrTenantLimit       = errors.New("tenant credential limit reached")
	ErrBadSnapshot       = errors.New("malformed ceremony snapshot")
)

// Ceremony states.
const (
	CeremonyPending    = "pending"
	CeremonyRegistered = "registered"
	CeremonyCancelled  = "cancelled"
	CeremonyExpired    = "expired"
)

const snapshotVersion = 1

// CeremonyConfig carries the hard limits of the module.
type CeremonyConfig struct {
	MaxPendingPerUser       int
	MaxCredentialsPerTenant int
	CeremonyTTL             int
}

// Ceremony is one registration ceremony from challenge issue to credential write.
type Ceremony struct {
	ID             string
	UserID         string
	TenantID       string
	BrowserContext string
	IssuedTick     int
	ExpiresTick    int
	State          string
	CredentialID   string
}

// Credential is one registered passkey credential.
type Credential struct {
	CredentialID   string
	UserID         string
	TenantID       string
	UserHandle     string
	CeremonyID     string
	RegisteredTick int
}

// PasskeyRegistrationCeremony owns ceremonies, the credential index and handles.
type PasskeyRegistrationCeremony struct {
	cfg CeremonyConfig
	mu  sync.Mutex

	tick                 int
	nextCeremonySequence int
	ceremonies           map[string]Ceremony
	credentials          map[string]Credential
	handles              map[string]string
}

type ceremonySnapshot struct {
	Version              int                   `json:"version"`
	Tick                 int                   `json:"tick"`
	NextCeremonySequence int                   `json:"next_ceremony_sequence"`
	Ceremonies           map[string]Ceremony   `json:"ceremonies"`
	Credentials          map[string]Credential `json:"credentials"`
	Handles              map[string]string     `json:"handles"`
}

// NewPasskeyRegistrationCeremony builds an empty module with the given limits.
func NewPasskeyRegistrationCeremony(cfg CeremonyConfig) *PasskeyRegistrationCeremony {
	return &PasskeyRegistrationCeremony{
		cfg:         cfg,
		ceremonies:  make(map[string]Ceremony),
		credentials: make(map[string]Credential),
		handles:     make(map[string]string),
	}
}

// Config returns the limits the module was built with.
func (c *PasskeyRegistrationCeremony) Config() CeremonyConfig {
	return c.cfg
}

// SetTick moves the module clock used for expiry checks.
func (c *PasskeyRegistrationCeremony) SetTick(tick int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.tick = tick
}

// Tick returns the current module tick.
func (c *PasskeyRegistrationCeremony) Tick() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.tick
}

// BeginRegistration issues one challenge bound to user, tenant and browser context.
func (c *PasskeyRegistrationCeremony) BeginRegistration(userID, tenantID, browserContext string) (Ceremony, error) {
	if isBlank(userID) || isBlank(tenantID) || isBlank(browserContext) {
		return Ceremony{}, ErrInvalidCeremony
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if c.activePendingForUserLocked(userID) >= c.cfg.MaxPendingPerUser {
		return Ceremony{}, ErrPendingLimit
	}
	if c.credentialsForTenantLocked(tenantID) >= c.cfg.MaxCredentialsPerTenant {
		return Ceremony{}, ErrTenantLimit
	}

	ceremony := Ceremony{
		ID:             c.newCeremonyIDLocked(),
		UserID:         userID,
		TenantID:       tenantID,
		BrowserContext: browserContext,
		IssuedTick:     c.tick,
		ExpiresTick:    c.tick + c.cfg.CeremonyTTL,
		State:          CeremonyPending,
	}
	c.ceremonies[ceremony.ID] = ceremony
	return ceremony, nil
}

// SubmitRegistration applies one registration result to a ceremony.
func (c *PasskeyRegistrationCeremony) SubmitRegistration(ceremonyID, credentialID, userHandle string) (Credential, error) {
	if isBlank(ceremonyID) {
		return Credential{}, ErrInvalidCeremony
	}
	if isBlank(credentialID) || isBlank(userHandle) {
		return Credential{}, ErrInvalidCredential
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	ceremony, ok := c.ceremonies[ceremonyID]
	if !ok {
		return Credential{}, ErrCeremonyNotFound
	}

	switch ceremony.State {
	case CeremonyCancelled:
		return Credential{}, ErrCeremonyState
	case CeremonyExpired:
		return Credential{}, ErrCeremonyExpired
	case CeremonyRegistered:
		if credentialID == ceremony.CredentialID {
			if credential, found := c.credentials[credentialID]; found {
				return credential, nil
			}
		}
		return Credential{}, ErrChallengeUsed
	case CeremonyPending:
		if c.tick >= ceremony.ExpiresTick {
			ceremony.State = CeremonyExpired
			c.ceremonies[ceremonyID] = ceremony
			return Credential{}, ErrCeremonyExpired
		}
	default:
		return Credential{}, ErrCeremonyState
	}

	if _, exists := c.credentials[credentialID]; exists {
		return Credential{}, ErrCredentialExists
	}
	if _, exists := c.handles[userHandle]; exists {
		return Credential{}, ErrHandleConflict
	}
	if c.credentialsForTenantLocked(ceremony.TenantID) >= c.cfg.MaxCredentialsPerTenant {
		return Credential{}, ErrTenantLimit
	}

	credential := Credential{
		CredentialID:   credentialID,
		UserID:         ceremony.UserID,
		TenantID:       ceremony.TenantID,
		UserHandle:     userHandle,
		CeremonyID:     ceremonyID,
		RegisteredTick: c.tick,
	}

	c.credentials[credentialID] = credential
	c.handles[userHandle] = credentialID
	ceremony.State = CeremonyRegistered
	ceremony.CredentialID = credentialID
	c.ceremonies[ceremonyID] = ceremony

	return credential, nil
}

// CancelCeremony retires one pending ceremony.
func (c *PasskeyRegistrationCeremony) CancelCeremony(ceremonyID string) (Ceremony, error) {
	if isBlank(ceremonyID) {
		return Ceremony{}, ErrInvalidCeremony
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	ceremony, ok := c.ceremonies[ceremonyID]
	if !ok {
		return Ceremony{}, ErrCeremonyNotFound
	}

	switch ceremony.State {
	case CeremonyCancelled:
		return ceremony, nil
	case CeremonyPending:
		if c.tick >= ceremony.ExpiresTick {
			ceremony.State = CeremonyExpired
			c.ceremonies[ceremonyID] = ceremony
			return Ceremony{}, ErrCeremonyExpired
		}
		ceremony.State = CeremonyCancelled
		c.ceremonies[ceremonyID] = ceremony
		return ceremony, nil
	default:
		return Ceremony{}, ErrCeremonyState
	}
}

// SweepExpired moves every lapsed pending ceremony to the expired state.
func (c *PasskeyRegistrationCeremony) SweepExpired() int {
	c.mu.Lock()
	defer c.mu.Unlock()

	swept := 0
	for id, ceremony := range c.ceremonies {
		if ceremony.State != CeremonyPending || c.tick < ceremony.ExpiresTick {
			continue
		}
		ceremony.State = CeremonyExpired
		c.ceremonies[id] = ceremony
		swept++
	}
	return swept
}

// LookupHandle finds the credential that owns one user handle.
func (c *PasskeyRegistrationCeremony) LookupHandle(userHandle string) (Credential, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	credentialID, ok := c.handles[userHandle]
	if !ok {
		return Credential{}, false
	}
	credential, ok := c.credentials[credentialID]
	return credential, ok
}

// LookupCredential finds one credential by identifier.
func (c *PasskeyRegistrationCeremony) LookupCredential(credentialID string) (Credential, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	credential, ok := c.credentials[credentialID]
	return credential, ok
}

// UserCredentials lists the credentials of one user sorted by credential id.
func (c *PasskeyRegistrationCeremony) UserCredentials(userID string) []Credential {
	c.mu.Lock()
	defer c.mu.Unlock()

	credentials := make([]Credential, 0)
	for _, credential := range c.credentials {
		if credential.UserID == userID {
			credentials = append(credentials, credential)
		}
	}
	sort.Slice(credentials, func(i, j int) bool {
		return credentials[i].CredentialID < credentials[j].CredentialID
	})
	return credentials
}

// CeremonyStateOf returns one ceremony record.
func (c *PasskeyRegistrationCeremony) CeremonyStateOf(ceremonyID string) (Ceremony, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	ceremony, ok := c.ceremonies[ceremonyID]
	return ceremony, ok
}

// Exclusions lists every credential id that a new registration must not reuse.
func (c *PasskeyRegistrationCeremony) Exclusions(ceremonyID string) ([]string, error) {
	if isBlank(ceremonyID) {
		return nil, ErrInvalidCeremony
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if _, ok := c.ceremonies[ceremonyID]; !ok {
		return nil, ErrCeremonyNotFound
	}

	exclusions := make([]string, 0, len(c.credentials))
	for credentialID := range c.credentials {
		exclusions = append(exclusions, credentialID)
	}
	sort.Strings(exclusions)
	return exclusions, nil
}

// Snapshot exports ceremonies, the credential index and handle ownership.
func (c *PasskeyRegistrationCeremony) Snapshot() ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	snapshot := ceremonySnapshot{
		Version:              snapshotVersion,
		Tick:                 c.tick,
		NextCeremonySequence: c.nextCeremonySequence,
		Ceremonies:           copyCeremonies(c.ceremonies),
		Credentials:          copyCredentials(c.credentials),
		Handles:              copyHandles(c.handles),
	}
	return json.Marshal(snapshot)
}

// Restore loads a snapshot atomically.
func (c *PasskeyRegistrationCeremony) Restore(data []byte) error {
	var snapshot ceremonySnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if err := validateSnapshot(snapshot); err != nil {
		return ErrBadSnapshot
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	c.tick = snapshot.Tick
	c.nextCeremonySequence = snapshot.NextCeremonySequence
	c.ceremonies = snapshot.Ceremonies
	c.credentials = snapshot.Credentials
	c.handles = snapshot.Handles
	return nil
}

func (c *PasskeyRegistrationCeremony) newCeremonyIDLocked() string {
	for {
		c.nextCeremonySequence++
		id := fmt.Sprintf("cer-%d", c.nextCeremonySequence)
		if _, exists := c.ceremonies[id]; !exists {
			return id
		}
	}
}

func (c *PasskeyRegistrationCeremony) activePendingForUserLocked(userID string) int {
	pending := 0
	for _, ceremony := range c.ceremonies {
		if ceremony.UserID == userID &&
			ceremony.State == CeremonyPending &&
			c.tick < ceremony.ExpiresTick {
			pending++
		}
	}
	return pending
}

func (c *PasskeyRegistrationCeremony) credentialsForTenantLocked(tenantID string) int {
	count := 0
	for _, credential := range c.credentials {
		if credential.TenantID == tenantID {
			count++
		}
	}
	return count
}

func isBlank(value string) bool {
	return strings.TrimSpace(value) == ""
}

func copyCeremonies(source map[string]Ceremony) map[string]Ceremony {
	result := make(map[string]Ceremony, len(source))
	for id, ceremony := range source {
		result[id] = ceremony
	}
	return result
}

func copyCredentials(source map[string]Credential) map[string]Credential {
	result := make(map[string]Credential, len(source))
	for id, credential := range source {
		result[id] = credential
	}
	return result
}

func copyHandles(source map[string]string) map[string]string {
	result := make(map[string]string, len(source))
	for handle, credentialID := range source {
		result[handle] = credentialID
	}
	return result
}

func validateSnapshot(snapshot ceremonySnapshot) error {
	if snapshot.Version != snapshotVersion ||
		snapshot.NextCeremonySequence < 0 ||
		snapshot.Ceremonies == nil ||
		snapshot.Credentials == nil ||
		snapshot.Handles == nil {
		return ErrBadSnapshot
	}

	for id, ceremony := range snapshot.Ceremonies {
		if isBlank(id) || ceremony.ID != id ||
			isBlank(ceremony.UserID) ||
			isBlank(ceremony.TenantID) ||
			isBlank(ceremony.BrowserContext) {
			return ErrBadSnapshot
		}
		switch ceremony.State {
		case CeremonyPending, CeremonyCancelled, CeremonyExpired:
			if ceremony.CredentialID != "" {
				return ErrBadSnapshot
			}
		case CeremonyRegistered:
			if isBlank(ceremony.CredentialID) {
				return ErrBadSnapshot
			}
		default:
			return ErrBadSnapshot
		}
	}

	for id, credential := range snapshot.Credentials {
		if isBlank(id) || credential.CredentialID != id ||
			isBlank(credential.UserID) ||
			isBlank(credential.TenantID) ||
			isBlank(credential.UserHandle) ||
			isBlank(credential.CeremonyID) {
			return ErrBadSnapshot
		}
		ceremony, ok := snapshot.Ceremonies[credential.CeremonyID]
		if !ok ||
			ceremony.State != CeremonyRegistered ||
			ceremony.CredentialID != credential.CredentialID ||
			ceremony.UserID != credential.UserID ||
			ceremony.TenantID != credential.TenantID {
			return ErrBadSnapshot
		}
		if owner, ok := snapshot.Handles[credential.UserHandle]; !ok || owner != credential.CredentialID {
			return ErrBadSnapshot
		}
	}

	for handle, credentialID := range snapshot.Handles {
		if isBlank(handle) || isBlank(credentialID) {
			return ErrBadSnapshot
		}
		credential, ok := snapshot.Credentials[credentialID]
		if !ok || credential.UserHandle != handle {
			return ErrBadSnapshot
		}
	}

	for _, ceremony := range snapshot.Ceremonies {
		if ceremony.State != CeremonyRegistered {
			continue
		}
		credential, ok := snapshot.Credentials[ceremony.CredentialID]
		if !ok ||
			credential.UserID != ceremony.UserID ||
			credential.TenantID != ceremony.TenantID ||
			credential.CeremonyID != ceremony.ID {
			return ErrBadSnapshot
		}
	}

	return nil
}

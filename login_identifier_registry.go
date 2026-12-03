package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

var (
	ErrInvalidAccount       = errors.New("invalid account")
	ErrInvalidIdentifier    = errors.New("invalid identifier")
	ErrAccountHasIdentifier = errors.New("account already has an identifier")
	ErrIdentifierTaken      = errors.New("identifier already in use")
	ErrIdentifierReserved   = errors.New("identifier reserved as alias")
	ErrCooldown             = errors.New("identifier still in cooldown")
	ErrIdentifierNotFound   = errors.New("identifier not found")
	ErrNoActiveIdentifier   = errors.New("account has no active identifier")
	ErrSameIdentifier       = errors.New("identifier unchanged")
	ErrAliasLimit           = errors.New("alias chain limit reached")
	ErrIdentifierLimit      = errors.New("identifier limit reached")
	ErrBadSnapshot          = errors.New("malformed snapshot")
)

// Identifier states.
const (
	IdentActive  = "active"
	IdentAlias   = "alias"
	IdentCooling = "cooling"
)

// LoginConfig carries the hard limits of the registry.
type LoginConfig struct {
	MaxIdentifiers       int
	MaxAliasesPerAccount int
	CooldownTicks        int64
	MaxRetentionTicks    int64
}

// IdentifierRecord is one identifier and the account holding it.
type IdentifierRecord struct {
	Identifier    string
	AccountID     string
	State         string
	SinceTick     int64
	CooldownUntil int64
}

// ResolvedIdentifier is the outcome of a login identifier resolution.
type ResolvedIdentifier struct {
	Identifier string
	AccountID  string
	State      string
	ReadOnly   bool
}

// AliasEntry is one read-only alias of an account.
type AliasEntry struct {
	Identifier string
	SinceTick  int64
}

// RenameResult reports the identifier rotation of one account.
type RenameResult struct {
	OldIdentifier string
	NewIdentifier string
	Aliases       []AliasEntry
}

// CooldownRelease is one swept cooldown record.
type CooldownRelease struct {
	Identifier    string
	FormerAccount string
	Tick          int64
}

// LoginIdentifierRegistry owns identifiers, aliases and release cooldowns.
type LoginIdentifierRegistry struct {
	cfg     LoginConfig
	mu      sync.Mutex
	records map[string]IdentifierRecord
	active  map[string]string
	aliases map[string][]AliasEntry
}

// NewLoginIdentifierRegistry builds an empty registry with the given limits.
func NewLoginIdentifierRegistry(cfg LoginConfig) *LoginIdentifierRegistry {
	return &LoginIdentifierRegistry{
		cfg:     cfg,
		records: make(map[string]IdentifierRecord),
		active:  make(map[string]string),
		aliases: make(map[string][]AliasEntry),
	}
}

// Config returns the limits the registry was built with.
func (r *LoginIdentifierRegistry) Config() LoginConfig {
	return r.cfg
}

// normalizeIdentifier applies the single normalization policy shared by
// claiming, renaming, resolving and alias registration: trim surrounding
// whitespace, lowercase, fold runs of hyphens/underscores into one hyphen,
// then trim leading/trailing hyphens. An empty result is invalid.
func normalizeIdentifier(identifier string) string {
	trimmed := strings.TrimSpace(identifier)
	if trimmed == "" {
		return ""
	}
	var builder strings.Builder
	builder.Grow(len(trimmed))
	pendingSeparator := false
	for _, char := range trimmed {
		switch {
		case char == '-' || char == '_':
			pendingSeparator = true
		default:
			if pendingSeparator {
				builder.WriteByte('-')
				pendingSeparator = false
			}
			if char >= 'A' && char <= 'Z' {
				char += 'a' - 'A'
			}
			builder.WriteRune(char)
		}
	}
	return strings.Trim(builder.String(), "-")
}

// Claim binds one normalized login identifier to an account.
func (r *LoginIdentifierRegistry) Claim(accountID, identifier string, tick int64) (IdentifierRecord, error) {
	accountID = strings.TrimSpace(accountID)
	if accountID == "" {
		return IdentifierRecord{}, ErrInvalidAccount
	}
	key := normalizeIdentifier(identifier)
	if key == "" {
		return IdentifierRecord{}, ErrInvalidIdentifier
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	if _, ok := r.active[accountID]; ok {
		return IdentifierRecord{}, ErrAccountHasIdentifier
	}
	if existing, ok := r.records[key]; ok {
		switch existing.State {
		case IdentActive:
			return IdentifierRecord{}, ErrIdentifierTaken
		case IdentAlias:
			return IdentifierRecord{}, ErrIdentifierReserved
		case IdentCooling:
			if tick < existing.CooldownUntil {
				return IdentifierRecord{}, ErrCooldown
			}
		}
	} else if r.cfg.MaxIdentifiers > 0 && len(r.records) >= r.cfg.MaxIdentifiers {
		return IdentifierRecord{}, ErrIdentifierLimit
	}

	record := IdentifierRecord{
		Identifier: key,
		AccountID:  accountID,
		State:      IdentActive,
		SinceTick:  tick,
	}
	r.records[key] = record
	r.active[accountID] = key
	return record, nil
}

// Rename rotates the active identifier of one account and keeps the old one as an alias.
func (r *LoginIdentifierRegistry) Rename(accountID, identifier string, tick int64) (RenameResult, error) {
	accountID = strings.TrimSpace(accountID)
	if accountID == "" {
		return RenameResult{}, ErrInvalidAccount
	}
	key := normalizeIdentifier(identifier)
	if key == "" {
		return RenameResult{}, ErrInvalidIdentifier
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	oldKey, ok := r.active[accountID]
	if !ok {
		return RenameResult{}, ErrNoActiveIdentifier
	}
	if key == oldKey {
		return RenameResult{}, ErrSameIdentifier
	}
	if r.cfg.MaxAliasesPerAccount > 0 && len(r.aliases[accountID]) >= r.cfg.MaxAliasesPerAccount {
		return RenameResult{}, ErrAliasLimit
	}
	if existing, ok := r.records[key]; ok {
		switch existing.State {
		case IdentActive:
			return RenameResult{}, ErrIdentifierTaken
		case IdentAlias:
			return RenameResult{}, ErrIdentifierReserved
		case IdentCooling:
			if tick < existing.CooldownUntil {
				return RenameResult{}, ErrCooldown
			}
		}
	} else if r.cfg.MaxIdentifiers > 0 && len(r.records) >= r.cfg.MaxIdentifiers {
		return RenameResult{}, ErrIdentifierLimit
	}

	oldRecord := r.records[oldKey]
	oldRecord.State = IdentAlias
	oldRecord.CooldownUntil = 0
	r.records[oldKey] = oldRecord
	r.aliases[accountID] = append(r.aliases[accountID], AliasEntry{
		Identifier: oldKey,
		SinceTick:  tick,
	})
	sort.Slice(r.aliases[accountID], func(i, j int) bool {
		return r.aliases[accountID][i].Identifier < r.aliases[accountID][j].Identifier
	})

	r.records[key] = IdentifierRecord{
		Identifier: key,
		AccountID:  accountID,
		State:      IdentActive,
		SinceTick:  tick,
	}
	r.active[accountID] = key

	return RenameResult{
		OldIdentifier: oldKey,
		NewIdentifier: key,
		Aliases:       append([]AliasEntry(nil), r.aliases[accountID]...),
	}, nil
}

// Release moves the active identifier of one account into cooldown.
func (r *LoginIdentifierRegistry) Release(accountID string, tick int64) (IdentifierRecord, error) {
	accountID = strings.TrimSpace(accountID)
	if accountID == "" {
		return IdentifierRecord{}, ErrInvalidAccount
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	key, ok := r.active[accountID]
	if !ok {
		return IdentifierRecord{}, ErrNoActiveIdentifier
	}

	cooldown := r.cfg.CooldownTicks
	if r.cfg.MaxRetentionTicks > 0 && cooldown > r.cfg.MaxRetentionTicks {
		cooldown = r.cfg.MaxRetentionTicks
	}
	if cooldown < 0 {
		cooldown = 0
	}

	record := r.records[key]
	record.State = IdentCooling
	record.CooldownUntil = tick + cooldown
	r.records[key] = record
	delete(r.active, accountID)
	return record, nil
}

// Resolve maps a login identifier to the account that may log in with it.
func (r *LoginIdentifierRegistry) Resolve(identifier string, tick int64) (ResolvedIdentifier, error) {
	key := normalizeIdentifier(identifier)
	if key == "" {
		return ResolvedIdentifier{}, ErrInvalidIdentifier
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	record, ok := r.records[key]
	if !ok {
		return ResolvedIdentifier{}, ErrIdentifierNotFound
	}
	if record.State == IdentCooling {
		if tick >= record.CooldownUntil {
			return ResolvedIdentifier{}, ErrIdentifierNotFound
		}
		return ResolvedIdentifier{
			Identifier: key,
			AccountID:  record.AccountID,
			State:      IdentCooling,
			ReadOnly:   true,
		}, nil
	}
	return ResolvedIdentifier{
		Identifier: key,
		AccountID:  record.AccountID,
		State:      record.State,
		ReadOnly:   record.State == IdentAlias,
	}, nil
}

// Aliases lists the read-only aliases of one account.
func (r *LoginIdentifierRegistry) Aliases(accountID string) []AliasEntry {
	r.mu.Lock()
	defer r.mu.Unlock()

	entries := r.aliases[strings.TrimSpace(accountID)]
	return append([]AliasEntry{}, entries...)
}

// ActiveOf returns the active identifier record of one account.
func (r *LoginIdentifierRegistry) ActiveOf(accountID string) (IdentifierRecord, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	key, ok := r.active[strings.TrimSpace(accountID)]
	if !ok {
		return IdentifierRecord{}, false
	}
	return r.records[key], true
}

// SweepCooldowns drops the cooldown records that have expired.
func (r *LoginIdentifierRegistry) SweepCooldowns(tick int64) []CooldownRelease {
	r.mu.Lock()
	defer r.mu.Unlock()

	released := make([]CooldownRelease, 0)
	for key, record := range r.records {
		if record.State == IdentCooling && tick >= record.CooldownUntil {
			released = append(released, CooldownRelease{
				Identifier:    key,
				FormerAccount: record.AccountID,
				Tick:          tick,
			})
		}
	}
	sort.Slice(released, func(i, j int) bool {
		return released[i].Identifier < released[j].Identifier
	})
	for _, item := range released {
		delete(r.records, item.Identifier)
	}
	return released
}

type snapshotFormat struct {
	Records []IdentifierRecord      `json:"records"`
	Active  map[string]string       `json:"active"`
	Aliases map[string][]AliasEntry `json:"aliases"`
}

// Snapshot exports identifiers, aliases and cooldowns.
func (r *LoginIdentifierRegistry) Snapshot() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	records := make([]IdentifierRecord, 0, len(r.records))
	for _, record := range r.records {
		records = append(records, record)
	}
	sort.Slice(records, func(i, j int) bool {
		return records[i].Identifier < records[j].Identifier
	})

	aliases := make(map[string][]AliasEntry, len(r.aliases))
	for accountID, entries := range r.aliases {
		aliases[accountID] = append([]AliasEntry{}, entries...)
	}

	return json.Marshal(snapshotFormat{
		Records: records,
		Active:  cloneActive(r.active),
		Aliases: aliases,
	})
}

// Restore loads a snapshot atomically.
func (r *LoginIdentifierRegistry) Restore(data []byte) error {
	var snapshot snapshotFormat
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}

	records := make(map[string]IdentifierRecord, len(snapshot.Records))
	for _, record := range snapshot.Records {
		if normalizeIdentifier(record.Identifier) != record.Identifier ||
			strings.TrimSpace(record.AccountID) != record.AccountID || record.AccountID == "" {
			return ErrBadSnapshot
		}
		switch record.State {
		case IdentActive, IdentAlias, IdentCooling:
		default:
			return ErrBadSnapshot
		}
		if _, exists := records[record.Identifier]; exists {
			return ErrBadSnapshot
		}
		records[record.Identifier] = record
	}

	active := make(map[string]string, len(snapshot.Active))
	for accountID, key := range snapshot.Active {
		if strings.TrimSpace(accountID) != accountID || accountID == "" ||
			normalizeIdentifier(key) != key {
			return ErrBadSnapshot
		}
		record, ok := records[key]
		if !ok || record.State != IdentActive || record.AccountID != accountID {
			return ErrBadSnapshot
		}
		if _, exists := active[accountID]; exists {
			return ErrBadSnapshot
		}
		active[accountID] = key
	}

	aliases := make(map[string][]AliasEntry, len(snapshot.Aliases))
	for accountID, entries := range snapshot.Aliases {
		if strings.TrimSpace(accountID) != accountID || accountID == "" {
			return ErrBadSnapshot
		}
		chain := make([]AliasEntry, 0, len(entries))
		seen := make(map[string]bool, len(entries))
		for _, entry := range entries {
			if normalizeIdentifier(entry.Identifier) != entry.Identifier || seen[entry.Identifier] {
				return ErrBadSnapshot
			}
			record, ok := records[entry.Identifier]
			if !ok || record.State != IdentAlias || record.AccountID != accountID {
				return ErrBadSnapshot
			}
			seen[entry.Identifier] = true
			chain = append(chain, entry)
		}
		sort.Slice(chain, func(i, j int) bool {
			return chain[i].Identifier < chain[j].Identifier
		})
		aliases[accountID] = chain
	}

	for key, record := range records {
		switch record.State {
		case IdentActive:
			if owner, ok := active[record.AccountID]; !ok || owner != key {
				return ErrBadSnapshot
			}
		case IdentAlias:
			if !aliasOwned(aliases, record.AccountID, key) {
				return ErrBadSnapshot
			}
		case IdentCooling:
			if record.CooldownUntil <= 0 {
				return ErrBadSnapshot
			}
		}
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.records = records
	r.active = active
	r.aliases = aliases
	return nil
}

func cloneActive(source map[string]string) map[string]string {
	cloned := make(map[string]string, len(source))
	for accountID, key := range source {
		cloned[accountID] = key
	}
	return cloned
}

func aliasOwned(chains map[string][]AliasEntry, accountID, key string) bool {
	for _, entry := range chains[accountID] {
		if entry.Identifier == key {
			return true
		}
	}
	return false
}

package task

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"sort"
	"strings"
	"sync"
	"time"
)

// Set states.
const (
	SetActive  = "active"
	SetRetired = "retired"
)

// RedeemOutcome describes an accepted redemption.
const RedeemAccepted = "accepted"

// Error values reported by RecoveryCodeSet.
var (
	ErrInvalidUser     = errors.New("invalid user")
	ErrSetActive       = errors.New("an active set already exists")
	ErrNoActiveSet     = errors.New("no active set")
	ErrInvalidCode     = errors.New("invalid recovery code")
	ErrCodeUnknown     = errors.New("recovery code unknown")
	ErrCodeUsed        = errors.New("recovery code already used")
	ErrSetRetired      = errors.New("recovery code set retired")
	ErrSetLimit        = errors.New("code set limit reached")
	ErrRegenerateLimit = errors.New("regeneration limit reached")
	ErrBadSnapshot     = errors.New("malformed snapshot")
)

var errInvalidConfig = errors.New("invalid recovery configuration")

const (
	codeAlphabet    = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"
	snapshotVersion = 1
)

// RecoveryConfig carries the hard limits of the code set store.
type RecoveryConfig struct {
	CodesPerSet      int
	CodeChars        int
	MaxRegenerations int
	MaxSetsPerUser   int
}

// SetSummary describes one issued recovery code set without plaintext codes.
type SetSummary struct {
	UserID     string
	SetID      string
	Generation int
	Active     bool
	Total      int
	Remaining  int
	CreatedAt  time.Time
	RetiredAt  time.Time
}

// IssuedSet is the one-time result of generating a set.
type IssuedSet struct {
	SetSummary
	Codes []string
}

// RedeemResult describes one accepted redemption.
type RedeemResult struct {
	UserID     string
	SetID      string
	Generation int
	Outcome    string
	Remaining  int
	At         time.Time
}

type recoverySet struct {
	userID     string
	setID      string
	generation int
	active     bool
	total      int
	remaining  int
	createdAt  time.Time
	retiredAt  time.Time
	digests    []string
	used       map[string]time.Time
}

func (s *recoverySet) summary() SetSummary {
	return SetSummary{
		UserID:     s.userID,
		SetID:      s.setID,
		Generation: s.generation,
		Active:     s.active,
		Total:      s.total,
		Remaining:  s.remaining,
		CreatedAt:  s.createdAt,
		RetiredAt:  s.retiredAt,
	}
}

type userRecoveryState struct {
	sets          []*recoverySet
	active        *recoverySet
	regenerations int
}

// RecoveryCodeSet owns immutable recovery code sets and their redemptions.
type RecoveryCodeSet struct {
	cfg   RecoveryConfig
	now   time.Time
	mu    sync.Mutex
	users map[string]*userRecoveryState
}

// NewRecoveryCodeSet builds an empty store with the given limits.
func NewRecoveryCodeSet(cfg RecoveryConfig) *RecoveryCodeSet {
	return &RecoveryCodeSet{
		cfg:   cfg,
		now:   time.Now().UTC(),
		users: make(map[string]*userRecoveryState),
	}
}

// Config returns the limits the store was built with.
func (r *RecoveryCodeSet) Config() RecoveryConfig {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cfg
}

// SetNow moves the clock used for issuance and retirement stamps.
func (r *RecoveryCodeSet) SetNow(now time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.now = now
}

// GenerateSet issues the first recovery code set of one user.
func (r *RecoveryCodeSet) GenerateSet(userID string) (IssuedSet, error) {
	if strings.TrimSpace(userID) == "" {
		return IssuedSet{}, ErrInvalidUser
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	state := r.users[userID]
	if state != nil && state.active != nil {
		return IssuedSet{}, ErrSetActive
	}
	if r.cfg.MaxSetsPerUser <= 0 || (state != nil && len(state.sets) >= r.cfg.MaxSetsPerUser) {
		return IssuedSet{}, ErrSetLimit
	}

	issued, set, err := r.buildSet(userID, state)
	if err != nil {
		return IssuedSet{}, err
	}
	if state == nil {
		state = &userRecoveryState{}
		r.users[userID] = state
	}
	state.sets = append(state.sets, set)
	state.active = set
	return issued, nil
}

// CurrentSet returns the active set summary of one user.
func (r *RecoveryCodeSet) CurrentSet(userID string) (SetSummary, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	state := r.users[userID]
	if state == nil || state.active == nil {
		return SetSummary{}, false
	}
	return state.active.summary(), true
}

// Redeem consumes one recovery code.
func (r *RecoveryCodeSet) Redeem(userID, code string) (RedeemResult, error) {
	code = strings.TrimSpace(code)
	if code == "" {
		return RedeemResult{}, ErrInvalidCode
	}
	digest := digestCode(code)

	r.mu.Lock()
	defer r.mu.Unlock()

	state := r.users[userID]
	if state == nil {
		return RedeemResult{}, ErrCodeUnknown
	}

	for _, set := range state.sets {
		if _, used := set.used[digest]; used {
			return RedeemResult{}, ErrCodeUsed
		}
		if !containsDigest(set.digests, digest) {
			continue
		}
		if !set.active {
			return RedeemResult{}, ErrSetRetired
		}

		at := r.currentTime()
		set.used[digest] = at
		set.remaining--
		return RedeemResult{
			UserID:     set.userID,
			SetID:      set.setID,
			Generation: set.generation,
			Outcome:    RedeemAccepted,
			Remaining:  set.remaining,
			At:         at,
		}, nil
	}

	return RedeemResult{}, ErrCodeUnknown
}

// Remaining counts unused codes in the active set.
func (r *RecoveryCodeSet) Remaining(userID string) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	state := r.users[userID]
	if state == nil || state.active == nil {
		return 0, ErrNoActiveSet
	}
	return state.active.remaining, nil
}

// Retire retires the active set of one user.
func (r *RecoveryCodeSet) Retire(userID string) (SetSummary, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	state := r.users[userID]
	if state == nil || state.active == nil {
		return SetSummary{}, ErrNoActiveSet
	}

	state.active.active = false
	state.active.retiredAt = r.currentTime()
	summary := state.active.summary()
	state.active = nil
	return summary, nil
}

// Regenerate issues a new set and retires the previous one.
func (r *RecoveryCodeSet) Regenerate(userID string) (IssuedSet, error) {
	if strings.TrimSpace(userID) == "" {
		return IssuedSet{}, ErrInvalidUser
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	state := r.users[userID]
	if state == nil || state.active == nil {
		return IssuedSet{}, ErrNoActiveSet
	}
	if state.regenerations >= r.cfg.MaxRegenerations {
		return IssuedSet{}, ErrRegenerateLimit
	}
	if len(state.sets) >= r.cfg.MaxSetsPerUser {
		return IssuedSet{}, ErrSetLimit
	}

	old := state.active
	issued, next, err := r.buildSet(userID, state)
	if err != nil {
		return IssuedSet{}, err
	}

	at := issued.CreatedAt
	old.active = false
	old.retiredAt = at
	state.sets = append(state.sets, next)
	state.active = next
	state.regenerations++
	return issued, nil
}

// History lists every set of one user, newest generation first.
func (r *RecoveryCodeSet) History(userID string) []SetSummary {
	r.mu.Lock()
	defer r.mu.Unlock()

	state := r.users[userID]
	if state == nil || len(state.sets) == 0 {
		return nil
	}

	history := make([]SetSummary, len(state.sets))
	for i, set := range state.sets {
		history[i] = set.summary()
	}
	sort.Slice(history, func(i, j int) bool {
		return history[i].Generation > history[j].Generation
	})
	return history
}

type snapshotEnvelope struct {
	Version  int             `json:"version"`
	Checksum string          `json:"checksum"`
	Payload  json.RawMessage `json:"payload"`
}

type snapshotPayload struct {
	Users []snapshotUser `json:"users"`
}

type snapshotUser struct {
	UserID        string        `json:"user_id"`
	Regenerations int           `json:"regenerations"`
	Sets          []snapshotSet `json:"sets"`
}

type snapshotSet struct {
	UserID     string               `json:"user_id"`
	SetID      string               `json:"set_id"`
	Generation int                  `json:"generation"`
	Active     bool                 `json:"active"`
	Total      int                  `json:"total"`
	Remaining  int                  `json:"remaining"`
	CreatedAt  time.Time            `json:"created_at"`
	RetiredAt  time.Time            `json:"retired_at"`
	Digests    []string             `json:"digests"`
	Used       map[string]time.Time `json:"used"`
}

// Snapshot exports sets, code digests and used records.
func (r *RecoveryCodeSet) Snapshot() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	userIDs := make([]string, 0, len(r.users))
	for userID := range r.users {
		userIDs = append(userIDs, userID)
	}
	sort.Strings(userIDs)

	payload := snapshotPayload{Users: make([]snapshotUser, 0, len(userIDs))}
	for _, userID := range userIDs {
		state := r.users[userID]
		userSnapshot := snapshotUser{
			UserID:        userID,
			Regenerations: state.regenerations,
			Sets:          make([]snapshotSet, 0, len(state.sets)),
		}
		for _, set := range state.sets {
			used := make(map[string]time.Time, len(set.used))
			for digest, at := range set.used {
				used[digest] = at
			}
			userSnapshot.Sets = append(userSnapshot.Sets, snapshotSet{
				UserID:     set.userID,
				SetID:      set.setID,
				Generation: set.generation,
				Active:     set.active,
				Total:      set.total,
				Remaining:  set.remaining,
				CreatedAt:  set.createdAt,
				RetiredAt:  set.retiredAt,
				Digests:    append([]string(nil), set.digests...),
				Used:       used,
			})
		}
		payload.Users = append(payload.Users, userSnapshot)
	}

	payloadBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(payloadBytes)
	envelope := snapshotEnvelope{
		Version:  snapshotVersion,
		Checksum: hex.EncodeToString(sum[:]),
		Payload:  payloadBytes,
	}
	return json.Marshal(envelope)
}

// Restore replaces the store content from a snapshot.
func (r *RecoveryCodeSet) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return ErrBadSnapshot
	}
	if envelope.Version != snapshotVersion || len(envelope.Payload) == 0 {
		return ErrBadSnapshot
	}

	sum := sha256.Sum256(envelope.Payload)
	checksum, err := hex.DecodeString(envelope.Checksum)
	if err != nil || subtle.ConstantTimeCompare(sum[:], checksum) != 1 {
		return ErrBadSnapshot
	}

	var payload snapshotPayload
	if err := json.Unmarshal(envelope.Payload, &payload); err != nil {
		return ErrBadSnapshot
	}
	users, err := buildSnapshotState(payload)
	if err != nil {
		return ErrBadSnapshot
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.users = users
	return nil
}

func (r *RecoveryCodeSet) buildSet(userID string, state *userRecoveryState) (IssuedSet, *recoverySet, error) {
	if r.cfg.CodesPerSet <= 0 || r.cfg.CodeChars <= 0 {
		return IssuedSet{}, nil, errInvalidConfig
	}

	avoid := make(map[string]struct{})
	nextGeneration := 1
	if state != nil {
		for _, set := range state.sets {
			if set.generation >= nextGeneration {
				nextGeneration = set.generation + 1
			}
			for _, digest := range set.digests {
				avoid[digest] = struct{}{}
			}
		}
	}

	setID, err := r.generateSetID()
	if err != nil {
		return IssuedSet{}, nil, err
	}

	codes := make([]string, 0, r.cfg.CodesPerSet)
	digests := make([]string, 0, r.cfg.CodesPerSet)
	for len(codes) < r.cfg.CodesPerSet {
		code, digest, err := generateCode(r.cfg.CodeChars, avoid)
		if err != nil {
			return IssuedSet{}, nil, err
		}
		codes = append(codes, code)
		digests = append(digests, digest)
	}

	at := r.currentTime()
	set := &recoverySet{
		userID:     userID,
		setID:      setID,
		generation: nextGeneration,
		active:     true,
		total:      r.cfg.CodesPerSet,
		remaining:  r.cfg.CodesPerSet,
		createdAt:  at,
		digests:    digests,
		used:       make(map[string]time.Time),
	}
	return IssuedSet{SetSummary: set.summary(), Codes: codes}, set, nil
}

func (r *RecoveryCodeSet) generateSetID() (string, error) {
	for {
		raw := make([]byte, 16)
		if _, err := rand.Read(raw); err != nil {
			return "", fmt.Errorf("generate set id: %w", err)
		}
		setID := hex.EncodeToString(raw)
		if !r.setIDInUse(setID) {
			return setID, nil
		}
	}
}

func (r *RecoveryCodeSet) setIDInUse(setID string) bool {
	for _, state := range r.users {
		for _, set := range state.sets {
			if set.setID == setID {
				return true
			}
		}
	}
	return false
}

func (r *RecoveryCodeSet) currentTime() time.Time {
	return r.now
}

func generateCode(chars int, avoid map[string]struct{}) (string, string, error) {
	limit := big.NewInt(int64(len(codeAlphabet)))
	for {
		var builder strings.Builder
		builder.Grow(chars)
		for i := 0; i < chars; i++ {
			index, err := rand.Int(rand.Reader, limit)
			if err != nil {
				return "", "", fmt.Errorf("generate recovery code: %w", err)
			}
			builder.WriteByte(codeAlphabet[index.Int64()])
		}
		code := builder.String()
		digest := digestCode(code)
		if _, exists := avoid[digest]; exists {
			continue
		}
		avoid[digest] = struct{}{}
		return code, digest, nil
	}
}

func digestCode(code string) string {
	sum := sha256.Sum256([]byte(code))
	return hex.EncodeToString(sum[:])
}

func containsDigest(digests []string, digest string) bool {
	for _, candidate := range digests {
		if candidate == digest {
			return true
		}
	}
	return false
}

func buildSnapshotState(payload snapshotPayload) (map[string]*userRecoveryState, error) {
	users := make(map[string]*userRecoveryState, len(payload.Users))
	setIDs := make(map[string]struct{})

	for _, userSnapshot := range payload.Users {
		if strings.TrimSpace(userSnapshot.UserID) == "" {
			return nil, errors.New("empty user")
		}
		if _, exists := users[userSnapshot.UserID]; exists {
			return nil, errors.New("duplicate user")
		}
		if userSnapshot.Regenerations < 0 {
			return nil, errors.New("negative regeneration count")
		}

		state := &userRecoveryState{regenerations: userSnapshot.Regenerations}
		generations := make(map[int]struct{})
		maxGeneration := 0
		userDigests := make(map[string]struct{})
		for _, setSnapshot := range userSnapshot.Sets {
			if setSnapshot.UserID != userSnapshot.UserID || strings.TrimSpace(setSnapshot.SetID) == "" {
				return nil, errors.New("invalid set owner or id")
			}
			if _, exists := setIDs[setSnapshot.SetID]; exists {
				return nil, errors.New("duplicate set id")
			}
			setIDs[setSnapshot.SetID] = struct{}{}

			if setSnapshot.Generation < 1 {
				return nil, errors.New("invalid generation")
			}
			if _, exists := generations[setSnapshot.Generation]; exists {
				return nil, errors.New("duplicate generation")
			}
			generations[setSnapshot.Generation] = struct{}{}
			if setSnapshot.Generation > maxGeneration {
				maxGeneration = setSnapshot.Generation
			}

			if setSnapshot.Total < 0 || len(setSnapshot.Digests) != setSnapshot.Total {
				return nil, errors.New("invalid code count")
			}
			if setSnapshot.Remaining < 0 || setSnapshot.Remaining > setSnapshot.Total {
				return nil, errors.New("invalid remaining count")
			}

			digests := make(map[string]struct{}, len(setSnapshot.Digests))
			for _, digest := range setSnapshot.Digests {
				if !validDigest(digest) {
					return nil, errors.New("invalid digest")
				}
				if _, exists := digests[digest]; exists {
					return nil, errors.New("duplicate digest in set")
				}
				if _, exists := userDigests[digest]; exists {
					return nil, errors.New("duplicate digest for user")
				}
				digests[digest] = struct{}{}
				userDigests[digest] = struct{}{}
			}

			used := make(map[string]time.Time, len(setSnapshot.Used))
			for digest, at := range setSnapshot.Used {
				if _, exists := digests[digest]; !exists {
					return nil, errors.New("used digest not in set")
				}
				used[digest] = at
			}
			if setSnapshot.Remaining != setSnapshot.Total-len(used) {
				return nil, errors.New("remaining count mismatch")
			}

			set := &recoverySet{
				userID:     setSnapshot.UserID,
				setID:      setSnapshot.SetID,
				generation: setSnapshot.Generation,
				active:     setSnapshot.Active,
				total:      setSnapshot.Total,
				remaining:  setSnapshot.Remaining,
				createdAt:  setSnapshot.CreatedAt,
				retiredAt:  setSnapshot.RetiredAt,
				digests:    append([]string(nil), setSnapshot.Digests...),
				used:       used,
			}
			state.sets = append(state.sets, set)
			if set.active {
				if state.active != nil {
					return nil, errors.New("more than one active set")
				}
				state.active = set
			}
		}

		if len(state.sets) == 0 {
			return nil, errors.New("user without sets")
		}
		if state.regenerations > len(state.sets)-1 {
			return nil, errors.New("regeneration count exceeds sets")
		}
		if state.active != nil && state.active.generation != maxGeneration {
			return nil, errors.New("active set is not the newest generation")
		}
		sort.Slice(state.sets, func(i, j int) bool {
			return state.sets[i].generation < state.sets[j].generation
		})
		users[userSnapshot.UserID] = state
	}

	return users, nil
}

func validDigest(digest string) bool {
	if len(digest) != sha256.Size*2 {
		return false
	}
	_, err := hex.DecodeString(digest)
	return err == nil
}

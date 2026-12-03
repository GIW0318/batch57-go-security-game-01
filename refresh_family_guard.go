package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// Guard error codes.
var (
	ErrInvalidSubject  = errors.New("invalid subject")
	ErrInvalidToken    = errors.New("invalid refresh token")
	ErrTokenExists     = errors.New("refresh token already issued")
	ErrFamilyLimit     = errors.New("active family limit reached for subject")
	ErrFamilyNotFound  = errors.New("refresh family not found")
	ErrTokenUnknown    = errors.New("refresh token unknown")
	ErrFamilyRevoked   = errors.New("refresh family revoked")
	ErrGenerationLimit = errors.New("generation limit reached for family")
	ErrTokenConsumed   = errors.New("refresh token already consumed")
	ErrInvalidReason   = errors.New("invalid revocation reason")
	ErrBadSnapshot     = errors.New("malformed refresh family snapshot")
)

// Family states.
const (
	FamilyActive  = "active"
	FamilyRevoked = "revoked"
)

// Generation states.
const (
	GenerationCurrent  = "current"
	GenerationConsumed = "consumed"
)

// Revocation reasons.
const (
	ReasonReusedGeneration = "reused_generation"
)

// GuardConfig carries the generation and active family budgets.
type GuardConfig struct {
	MaxGenerationsPerFamily     int `json:"max_generations_per_family"`
	MaxActiveFamiliesPerSubject int `json:"max_active_families_per_subject"`
}

// Family is one refresh token family rooted at one subject.
type Family struct {
	ID                string `json:"id"`
	SubjectID         string `json:"subject_id"`
	State             string `json:"state"`
	CurrentGeneration int    `json:"current_generation"`
	RevokeReason      string `json:"revoke_reason"`
	RevokeSeq         int    `json:"revoke_seq"`
	CreatedSeq        int    `json:"created_seq"`
}

// Generation is one refresh token in a family chain.
type Generation struct {
	FamilyID    string `json:"family_id"`
	Number      int    `json:"number"`
	Token       string `json:"token"`
	State       string `json:"state"`
	ConsumedSeq int    `json:"consumed_seq"`
	Usable      bool   `json:"usable"`
}

// RefreshResult reports one successful rotation.
type RefreshResult struct {
	Family        Family `json:"family"`
	Token         string `json:"token"`
	Generation    int    `json:"generation"`
	PreviousToken string `json:"previous_token"`
}

type tokenLocation struct {
	familyID   string
	generation int
}

type familyRecord struct {
	family          Family
	lastActivitySeq int
	generations     []Generation
}

// RefreshFamilyGuard owns refresh families, their generation chains and tokens.
type RefreshFamilyGuard struct {
	cfg GuardConfig
	mu  sync.Mutex

	seq              int
	nextFamilyNumber int
	families         map[string]*familyRecord
	tokens           map[string]tokenLocation
	retiredTokens    map[string]struct{}
}

// NewRefreshFamilyGuard builds an empty guard with the given limits.
func NewRefreshFamilyGuard(cfg GuardConfig) *RefreshFamilyGuard {
	return &RefreshFamilyGuard{
		cfg:              cfg,
		nextFamilyNumber: 1,
		families:         make(map[string]*familyRecord),
		tokens:           make(map[string]tokenLocation),
		retiredTokens:    make(map[string]struct{}),
	}
}

// Config returns the limits the guard was built with.
func (g *RefreshFamilyGuard) Config() GuardConfig {
	return g.cfg
}

// StartFamily creates one active family with its first current generation.
func (g *RefreshFamilyGuard) StartFamily(subjectID, token string) (Family, error) {
	if strings.TrimSpace(subjectID) == "" {
		return Family{}, ErrInvalidSubject
	}
	if strings.TrimSpace(token) == "" {
		return Family{}, ErrInvalidToken
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureStateLocked()

	if g.tokenKnownLocked(token) {
		return Family{}, ErrTokenExists
	}
	if g.activeFamiliesLocked(subjectID) >= g.cfg.MaxActiveFamiliesPerSubject {
		return Family{}, ErrFamilyLimit
	}

	g.seq++
	now := g.seq
	familyID := fmt.Sprintf("fam-%d", g.nextFamilyNumber)
	g.nextFamilyNumber++

	record := &familyRecord{
		family: Family{
			ID:                familyID,
			SubjectID:         subjectID,
			State:             FamilyActive,
			CurrentGeneration: 1,
			CreatedSeq:        now,
		},
		lastActivitySeq: now,
		generations: []Generation{{
			FamilyID: familyID,
			Number:   1,
			Token:    token,
			State:    GenerationCurrent,
			Usable:   true,
		}},
	}
	g.families[familyID] = record
	g.tokens[token] = tokenLocation{familyID: familyID, generation: 1}
	return record.family, nil
}

// Refresh rotates the current generation and returns the next token.
func (g *RefreshFamilyGuard) Refresh(token string) (RefreshResult, error) {
	if strings.TrimSpace(token) == "" {
		return RefreshResult{}, ErrInvalidToken
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureStateLocked()

	location, ok := g.tokens[token]
	if !ok {
		return RefreshResult{}, ErrTokenUnknown
	}
	record, ok := g.families[location.familyID]
	if !ok || location.generation < 1 || location.generation > len(record.generations) {
		return RefreshResult{}, ErrTokenUnknown
	}
	if record.family.State == FamilyRevoked {
		return RefreshResult{}, ErrFamilyRevoked
	}

	generation := &record.generations[location.generation-1]
	if generation.State != GenerationCurrent || generation.Number != record.family.CurrentGeneration {
		g.revokeLocked(record, ReasonReusedGeneration)
		return RefreshResult{}, ErrTokenConsumed
	}
	if record.family.CurrentGeneration >= g.cfg.MaxGenerationsPerFamily {
		return RefreshResult{}, ErrGenerationLimit
	}

	g.seq++
	now := g.seq
	previousToken := generation.Token
	generation.State = GenerationConsumed
	generation.ConsumedSeq = now
	generation.Usable = false

	nextNumber := record.family.CurrentGeneration + 1
	nextToken := g.nextTokenLocked(record, nextNumber)
	record.family.CurrentGeneration = nextNumber
	record.lastActivitySeq = now
	record.generations = append(record.generations, Generation{
		FamilyID: record.family.ID,
		Number:   nextNumber,
		Token:    nextToken,
		State:    GenerationCurrent,
		Usable:   true,
	})
	g.tokens[nextToken] = tokenLocation{familyID: record.family.ID, generation: nextNumber}

	return RefreshResult{
		Family:        record.family,
		Token:         nextToken,
		Generation:    nextNumber,
		PreviousToken: previousToken,
	}, nil
}

// RevokeFamily revokes one whole family and all of its generations.
func (g *RefreshFamilyGuard) RevokeFamily(familyID, reason string) (Family, error) {
	if strings.TrimSpace(reason) == "" {
		return Family{}, ErrInvalidReason
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureStateLocked()

	record, ok := g.families[familyID]
	if !ok {
		return Family{}, ErrFamilyNotFound
	}
	return g.revokeLocked(record, reason), nil
}

// FamilyStatus returns one family record.
func (g *RefreshFamilyGuard) FamilyStatus(familyID string) (Family, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	record, ok := g.families[familyID]
	if !ok {
		return Family{}, false
	}
	return record.family, true
}

// Chain lists the generations of one family in number order.
func (g *RefreshFamilyGuard) Chain(familyID string) ([]Generation, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureStateLocked()

	record, ok := g.families[familyID]
	if !ok {
		return nil, ErrFamilyNotFound
	}
	chain := make([]Generation, len(record.generations))
	for index, generation := range record.generations {
		generation.Usable = g.usableLocked(record, &generation)
		chain[index] = generation
	}
	sort.Slice(chain, func(i, j int) bool { return chain[i].Number < chain[j].Number })
	return chain, nil
}

// ActiveFamilies counts the active families of one subject.
func (g *RefreshFamilyGuard) ActiveFamilies(subjectID string) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.activeFamiliesLocked(subjectID)
}

// MarkUsed consumes the current token without issuing a successor.
func (g *RefreshFamilyGuard) MarkUsed(token string) (Generation, error) {
	if strings.TrimSpace(token) == "" {
		return Generation{}, ErrInvalidToken
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureStateLocked()

	location, ok := g.tokens[token]
	if !ok {
		return Generation{}, ErrTokenUnknown
	}
	record, ok := g.families[location.familyID]
	if !ok || location.generation < 1 || location.generation > len(record.generations) {
		return Generation{}, ErrTokenUnknown
	}
	if record.family.State == FamilyRevoked {
		return Generation{}, ErrFamilyRevoked
	}

	generation := &record.generations[location.generation-1]
	if generation.State != GenerationCurrent || generation.Number != record.family.CurrentGeneration {
		g.revokeLocked(record, ReasonReusedGeneration)
		return Generation{}, ErrTokenConsumed
	}

	g.seq++
	now := g.seq
	generation.State = GenerationConsumed
	generation.ConsumedSeq = now
	generation.Usable = false
	record.lastActivitySeq = now
	return *generation, nil
}

// TokenStatus returns one generation record resolved by its token.
func (g *RefreshFamilyGuard) TokenStatus(token string) (Generation, bool) {
	if strings.TrimSpace(token) == "" {
		return Generation{}, false
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureStateLocked()

	location, ok := g.tokens[token]
	if !ok {
		return Generation{}, false
	}
	record, ok := g.families[location.familyID]
	if !ok || location.generation < 1 || location.generation > len(record.generations) {
		return Generation{}, false
	}
	generation := record.generations[location.generation-1]
	generation.Usable = g.usableLocked(record, &generation)
	return generation, true
}

// SweepExpired drops families idle for at least idleSeqs logical steps.
func (g *RefreshFamilyGuard) SweepExpired(idleSeqs int) int {
	if idleSeqs <= 0 {
		return 0
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureStateLocked()

	removed := 0
	for familyID, record := range g.families {
		if g.seq-record.lastActivitySeq < idleSeqs {
			continue
		}
		for _, generation := range record.generations {
			delete(g.tokens, generation.Token)
			g.retiredTokens[generation.Token] = struct{}{}
		}
		delete(g.families, familyID)
		removed++
	}
	return removed
}

// Snapshot exports families, generation chains, tokens and the logical sequence.
func (g *RefreshFamilyGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureStateLocked()

	snapshot := guardSnapshot{
		Version:          snapshotVersion,
		Seq:              g.seq,
		NextFamilyNumber: g.nextFamilyNumber,
		Families:         make([]familySnapshot, 0, len(g.families)),
		RetiredTokens:    make([]string, 0, len(g.retiredTokens)),
	}
	for _, record := range g.families {
		generations := make([]Generation, len(record.generations))
		for index := range record.generations {
			generation := record.generations[index]
			generation.Usable = g.usableLocked(record, &generation)
			generations[index] = generation
		}
		snapshot.Families = append(snapshot.Families, familySnapshot{
			ID:                record.family.ID,
			SubjectID:         record.family.SubjectID,
			State:             record.family.State,
			CurrentGeneration: record.family.CurrentGeneration,
			RevokeReason:      record.family.RevokeReason,
			RevokeSeq:         record.family.RevokeSeq,
			CreatedSeq:        record.family.CreatedSeq,
			LastActivitySeq:   record.lastActivitySeq,
			Generations:       generations,
		})
	}
	sort.Slice(snapshot.Families, func(i, j int) bool {
		if snapshot.Families[i].CreatedSeq != snapshot.Families[j].CreatedSeq {
			return snapshot.Families[i].CreatedSeq < snapshot.Families[j].CreatedSeq
		}
		return snapshot.Families[i].ID < snapshot.Families[j].ID
	})
	for token := range g.retiredTokens {
		snapshot.RetiredTokens = append(snapshot.RetiredTokens, token)
	}
	sort.Strings(snapshot.RetiredTokens)
	return json.Marshal(snapshot)
}

// Restore replaces the whole guard state from a snapshot atomically.
func (g *RefreshFamilyGuard) Restore(data []byte) error {
	var snapshot guardSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	families, tokens, retiredTokens, err := g.buildSnapshotState(snapshot)
	if err != nil {
		return ErrBadSnapshot
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.seq = snapshot.Seq
	g.nextFamilyNumber = snapshot.NextFamilyNumber
	g.families = families
	g.tokens = tokens
	g.retiredTokens = retiredTokens
	return nil
}

const snapshotVersion = 1

type guardSnapshot struct {
	Version          int              `json:"version"`
	Seq              int              `json:"seq"`
	NextFamilyNumber int              `json:"next_family_number"`
	Families         []familySnapshot `json:"families"`
	RetiredTokens    []string         `json:"retired_tokens,omitempty"`
}

type familySnapshot struct {
	ID                string       `json:"id"`
	SubjectID         string       `json:"subject_id"`
	State             string       `json:"state"`
	CurrentGeneration int          `json:"current_generation"`
	RevokeReason      string       `json:"revoke_reason"`
	RevokeSeq         int          `json:"revoke_seq"`
	CreatedSeq        int          `json:"created_seq"`
	LastActivitySeq   int          `json:"last_activity_seq"`
	Generations       []Generation `json:"generations"`
}

func (g *RefreshFamilyGuard) buildSnapshotState(snapshot guardSnapshot) (map[string]*familyRecord, map[string]tokenLocation, map[string]struct{}, error) {
	if snapshot.Version != snapshotVersion {
		return nil, nil, nil, ErrBadSnapshot
	}
	if snapshot.Seq < 0 || snapshot.NextFamilyNumber < 1 {
		return nil, nil, nil, ErrBadSnapshot
	}

	families := make(map[string]*familyRecord, len(snapshot.Families))
	tokens := make(map[string]tokenLocation)
	retiredTokens := make(map[string]struct{}, len(snapshot.RetiredTokens))
	seenTokens := make(map[string]struct{}, len(snapshot.RetiredTokens))
	seenCreatedSeqs := make(map[int]struct{}, len(snapshot.Families))

	for _, token := range snapshot.RetiredTokens {
		if strings.TrimSpace(token) == "" {
			return nil, nil, nil, ErrBadSnapshot
		}
		if _, exists := seenTokens[token]; exists {
			return nil, nil, nil, ErrBadSnapshot
		}
		retiredTokens[token] = struct{}{}
		seenTokens[token] = struct{}{}
	}

	maxFamilyNumber := 0
	for _, stored := range snapshot.Families {
		if strings.TrimSpace(stored.ID) == "" || strings.TrimSpace(stored.SubjectID) == "" {
			return nil, nil, nil, ErrBadSnapshot
		}
		if _, exists := families[stored.ID]; exists {
			return nil, nil, nil, ErrBadSnapshot
		}
		if stored.State != FamilyActive && stored.State != FamilyRevoked {
			return nil, nil, nil, ErrBadSnapshot
		}
		if stored.CreatedSeq <= 0 || stored.CreatedSeq > snapshot.Seq {
			return nil, nil, nil, ErrBadSnapshot
		}
		if _, exists := seenCreatedSeqs[stored.CreatedSeq]; exists {
			return nil, nil, nil, ErrBadSnapshot
		}
		seenCreatedSeqs[stored.CreatedSeq] = struct{}{}
		if stored.LastActivitySeq <= 0 || stored.LastActivitySeq > snapshot.Seq {
			return nil, nil, nil, ErrBadSnapshot
		}
		if len(stored.Generations) == 0 || stored.CurrentGeneration != len(stored.Generations) {
			return nil, nil, nil, ErrBadSnapshot
		}
		if stored.State == FamilyRevoked {
			if stored.RevokeSeq <= 0 || stored.RevokeSeq > snapshot.Seq || strings.TrimSpace(stored.RevokeReason) == "" {
				return nil, nil, nil, ErrBadSnapshot
			}
		} else if stored.RevokeSeq != 0 || stored.RevokeReason != "" {
			return nil, nil, nil, ErrBadSnapshot
		}

		record := &familyRecord{
			family: Family{
				ID:                stored.ID,
				SubjectID:         stored.SubjectID,
				State:             stored.State,
				CurrentGeneration: stored.CurrentGeneration,
				RevokeReason:      stored.RevokeReason,
				RevokeSeq:         stored.RevokeSeq,
				CreatedSeq:        stored.CreatedSeq,
			},
			lastActivitySeq: stored.LastActivitySeq,
			generations:     make([]Generation, len(stored.Generations)),
		}
		for index, generation := range stored.Generations {
			number := index + 1
			if generation.FamilyID != stored.ID || generation.Number != number || strings.TrimSpace(generation.Token) == "" {
				return nil, nil, nil, ErrBadSnapshot
			}
			switch generation.State {
			case GenerationConsumed:
				if generation.ConsumedSeq <= 0 || generation.ConsumedSeq > snapshot.Seq {
					return nil, nil, nil, ErrBadSnapshot
				}
			case GenerationCurrent:
				if generation.ConsumedSeq != 0 {
					return nil, nil, nil, ErrBadSnapshot
				}
			default:
				return nil, nil, nil, ErrBadSnapshot
			}
			if index < len(stored.Generations)-1 && generation.State != GenerationConsumed {
				return nil, nil, nil, ErrBadSnapshot
			}
			if _, exists := seenTokens[generation.Token]; exists {
				return nil, nil, nil, ErrBadSnapshot
			}
			seenTokens[generation.Token] = struct{}{}
			tokens[generation.Token] = tokenLocation{familyID: stored.ID, generation: number}
			record.generations[index] = generation
			record.generations[index].Usable = g.usableLocked(record, &record.generations[index])
		}
		families[stored.ID] = record

		if quantity, err := parseFamilyNumber(stored.ID); err == nil && quantity > maxFamilyNumber {
			maxFamilyNumber = quantity
		}
	}
	if maxFamilyNumber >= snapshot.NextFamilyNumber {
		return nil, nil, nil, ErrBadSnapshot
	}
	return families, tokens, retiredTokens, nil
}

func parseFamilyNumber(familyID string) (int, error) {
	if !strings.HasPrefix(familyID, "fam-") {
		return 0, errors.New("not a generated family id")
	}
	return strconv.Atoi(strings.TrimPrefix(familyID, "fam-"))
}

func (g *RefreshFamilyGuard) ensureStateLocked() {
	if g.families == nil {
		g.families = make(map[string]*familyRecord)
	}
	if g.tokens == nil {
		g.tokens = make(map[string]tokenLocation)
	}
	if g.retiredTokens == nil {
		g.retiredTokens = make(map[string]struct{})
	}
	if g.nextFamilyNumber < 1 {
		g.nextFamilyNumber = 1
	}
}

func (g *RefreshFamilyGuard) tokenKnownLocked(token string) bool {
	if _, ok := g.tokens[token]; ok {
		return true
	}
	_, ok := g.retiredTokens[token]
	return ok
}

func (g *RefreshFamilyGuard) nextTokenLocked(record *familyRecord, generation int) string {
	base := fmt.Sprintf("%s-refresh-%d", record.family.ID, generation)
	candidate := base
	for suffix := 1; g.tokenKnownLocked(candidate); suffix++ {
		candidate = fmt.Sprintf("%s-%d", base, suffix)
	}
	return candidate
}

func (g *RefreshFamilyGuard) usableLocked(record *familyRecord, generation *Generation) bool {
	return record.family.State == FamilyActive &&
		generation.Number == record.family.CurrentGeneration &&
		generation.State == GenerationCurrent
}

func (g *RefreshFamilyGuard) activeFamiliesLocked(subjectID string) int {
	count := 0
	for _, record := range g.families {
		if record.family.SubjectID == subjectID && record.family.State == FamilyActive {
			count++
		}
	}
	return count
}

func (g *RefreshFamilyGuard) revokeLocked(record *familyRecord, reason string) Family {
	if record.family.State == FamilyRevoked {
		return record.family
	}

	g.seq++
	now := g.seq
	record.family.State = FamilyRevoked
	record.family.RevokeReason = reason
	record.family.RevokeSeq = now
	record.lastActivitySeq = now
	for index := range record.generations {
		record.generations[index].Usable = false
	}
	return record.family
}

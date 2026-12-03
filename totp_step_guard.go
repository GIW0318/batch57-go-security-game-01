package task

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	ErrInvalidFactor  = errors.New("invalid otp factor")
	ErrFactorExists   = errors.New("otp factor already registered")
	ErrFactorNotFound = errors.New("otp factor not found")
	ErrFactorLimit    = errors.New("otp factor limit reached")
	ErrFactorLocked   = errors.New("otp factor locked")
	ErrFactorRetired  = errors.New("otp factor retired")
	ErrFactorState    = errors.New("otp factor state conflict")
	ErrInvalidCode    = errors.New("invalid one time code")
	ErrCodeMismatch   = errors.New("one time code mismatch")
	ErrStepUsed       = errors.New("otp step already used")
	ErrStepDrift      = errors.New("otp step outside window")
	ErrInvalidStep    = errors.New("invalid otp step")
	ErrBadSnapshot    = errors.New("malformed otp snapshot")
)

// Factor states.
const (
	FactorActive  = "active"
	FactorLocked  = "locked"
	FactorRetired = "retired"
)

// Submit result reasons.
const (
	ReasonAccepted     = "accepted"
	ReasonStepUsed     = "step_used"
	ReasonCodeMismatch = "code_mismatch"
	ReasonDrift        = "drift"
	ReasonLocked       = "locked"
	ReasonRetired      = "retired"
)

const snapshotVersion = 1

const codeModulus = 1_000_000

// TotpConfig carries the step length and the hard limits of the guard.
type TotpConfig struct {
	StepSeconds  int
	WindowBefore int
	WindowAfter  int
	MaxDrift     int
	ProbeSpan    int
	MaxFactors   int
}

// OtpFactor is one dynamic code factor and its step watermark.
type OtpFactor struct {
	ID          string
	SubjectID   string
	State       string
	Watermark   int64
	DriftStreak int
	Accepts     int
	LastStep    int64
}

// OtpResult reports the outcome of one submission.
type OtpResult struct {
	FactorID  string
	Accepted  bool
	Step      int64
	Watermark int64
	Reason    string
}

// StepWatermark is the accepted step watermark of one factor.
type StepWatermark struct {
	FactorID string
	Step     int64
	Accepts  int
}

type factorRecord struct {
	ID          string `json:"id"`
	SubjectID   string `json:"subjectId"`
	State       string `json:"state"`
	Watermark   int64  `json:"watermark"`
	DriftStreak int    `json:"driftStreak"`
	Accepts     int    `json:"accepts"`
	LastStep    int64  `json:"lastStep"`
}

type snapshotEnvelope struct {
	Version int             `json:"version"`
	Factors []*factorRecord `json:"factors"`
}

// TotpStepGuard owns dynamic code factors and their step watermarks.
type TotpStepGuard struct {
	mu      sync.Mutex
	cfg     TotpConfig
	factors map[string]*factorRecord
}

// NewTotpStepGuard builds an empty guard with the given limits.
func NewTotpStepGuard(cfg TotpConfig) *TotpStepGuard {
	if cfg.StepSeconds <= 0 {
		cfg.StepSeconds = 30
	}
	if cfg.WindowBefore < 0 {
		cfg.WindowBefore = 0
	}
	if cfg.WindowAfter < 0 {
		cfg.WindowAfter = 0
	}
	if cfg.ProbeSpan < 0 {
		cfg.ProbeSpan = 0
	}
	if cfg.MaxDrift <= 0 {
		cfg.MaxDrift = 3
	}
	return &TotpStepGuard{cfg: cfg, factors: make(map[string]*factorRecord)}
}

// Config returns the effective step length and limits of the guard.
func (g *TotpStepGuard) Config() TotpConfig {
	return g.cfg
}

// RegisterFactor adds one active dynamic code factor.
func (g *TotpStepGuard) RegisterFactor(factorID, subjectID string) (OtpFactor, error) {
	id := strings.TrimSpace(factorID)
	subject := strings.TrimSpace(subjectID)
	if id == "" || subject == "" {
		return OtpFactor{}, ErrInvalidFactor
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	if _, exists := g.factors[id]; exists {
		return OtpFactor{}, ErrFactorExists
	}
	if g.cfg.MaxFactors > 0 && len(g.factors) >= g.cfg.MaxFactors {
		return OtpFactor{}, ErrFactorLimit
	}

	record := &factorRecord{
		ID:        id,
		SubjectID: subject,
		State:     FactorActive,
		Watermark: -1,
	}
	g.factors[id] = record
	return toOtpFactor(record), nil
}

// ProvisionCode derives the code of one factor at one step for enrollment.
func (g *TotpStepGuard) ProvisionCode(factorID string, step int64) (string, error) {
	id := strings.TrimSpace(factorID)
	if id == "" {
		return "", ErrInvalidFactor
	}
	if step < 0 {
		return "", ErrInvalidStep
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	if _, ok := g.factors[id]; !ok {
		return "", ErrFactorNotFound
	}
	return deriveCode(id, step), nil
}

// Submit verifies one code at the given instant and advances the watermark.
func (g *TotpStepGuard) Submit(factorID, code string, at time.Time) (OtpResult, error) {
	id := strings.TrimSpace(factorID)
	if id == "" {
		return OtpResult{}, ErrInvalidFactor
	}
	submitted := strings.TrimSpace(code)
	serverStep := stepOf(at, g.cfg.StepSeconds)

	g.mu.Lock()
	defer g.mu.Unlock()

	record, ok := g.factors[id]
	if !ok {
		return OtpResult{FactorID: id, Step: serverStep}, ErrFactorNotFound
	}

	switch record.State {
	case FactorRetired:
		return submissionResult(record, false, serverStep, ReasonRetired), ErrFactorRetired
	case FactorLocked:
		return submissionResult(record, false, serverStep, ReasonLocked), ErrFactorLocked
	}

	if submitted == "" {
		return submissionResult(record, false, serverStep, ReasonCodeMismatch), ErrInvalidCode
	}

	matchStep, found := g.findMatch(record, submitted, serverStep)
	if !found {
		return submissionResult(record, false, serverStep, ReasonCodeMismatch), ErrCodeMismatch
	}
	record.LastStep = matchStep

	withinWindow := matchStep >= serverStep-int64(g.cfg.WindowBefore) &&
		matchStep <= serverStep+int64(g.cfg.WindowAfter)
	if withinWindow {
		if matchStep > record.Watermark {
			record.Watermark = matchStep
			record.Accepts++
			record.DriftStreak = 0
			return submissionResult(record, true, matchStep, ReasonAccepted), nil
		}
		return submissionResult(record, false, matchStep, ReasonStepUsed), ErrStepUsed
	}

	record.DriftStreak++
	if record.DriftStreak >= g.cfg.MaxDrift {
		record.State = FactorLocked
	}
	return submissionResult(record, false, matchStep, ReasonDrift), ErrStepDrift
}

// Watermark returns the accepted step watermark of one factor.
func (g *TotpStepGuard) Watermark(factorID string) (StepWatermark, bool) {
	id := strings.TrimSpace(factorID)

	g.mu.Lock()
	defer g.mu.Unlock()

	record, ok := g.factors[id]
	if !ok {
		return StepWatermark{}, false
	}
	return StepWatermark{FactorID: record.ID, Step: record.Watermark, Accepts: record.Accepts}, true
}

// LockFactor locks one factor so later submissions are rejected.
func (g *TotpStepGuard) LockFactor(factorID string) (OtpFactor, error) {
	id := strings.TrimSpace(factorID)
	if id == "" {
		return OtpFactor{}, ErrInvalidFactor
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	record, ok := g.factors[id]
	if !ok {
		return OtpFactor{}, ErrFactorNotFound
	}
	if record.State == FactorRetired {
		return OtpFactor{}, ErrFactorRetired
	}
	record.State = FactorLocked
	return toOtpFactor(record), nil
}

// UnlockFactor returns one locked factor to the active state.
func (g *TotpStepGuard) UnlockFactor(factorID string) (OtpFactor, error) {
	id := strings.TrimSpace(factorID)
	if id == "" {
		return OtpFactor{}, ErrInvalidFactor
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	record, ok := g.factors[id]
	if !ok {
		return OtpFactor{}, ErrFactorNotFound
	}
	if record.State == FactorRetired {
		return OtpFactor{}, ErrFactorRetired
	}
	record.State = FactorActive
	return toOtpFactor(record), nil
}

// RetireFactor retires one factor permanently.
func (g *TotpStepGuard) RetireFactor(factorID string) (OtpFactor, error) {
	id := strings.TrimSpace(factorID)
	if id == "" {
		return OtpFactor{}, ErrInvalidFactor
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	record, ok := g.factors[id]
	if !ok {
		return OtpFactor{}, ErrFactorNotFound
	}
	if record.State != FactorRetired {
		record.State = FactorRetired
	}
	return toOtpFactor(record), nil
}

// FactorsOf lists the factors of one subject ordered by factor id.
func (g *TotpStepGuard) FactorsOf(subjectID string) []OtpFactor {
	subject := strings.TrimSpace(subjectID)

	g.mu.Lock()
	defer g.mu.Unlock()

	factors := make([]OtpFactor, 0)
	for _, record := range g.factors {
		if record.SubjectID == subject {
			factors = append(factors, toOtpFactor(record))
		}
	}
	sort.Slice(factors, func(i, j int) bool {
		return factors[i].ID < factors[j].ID
	})
	return factors
}

// FactorStateOf returns one factor record.
func (g *TotpStepGuard) FactorStateOf(factorID string) (OtpFactor, bool) {
	id := strings.TrimSpace(factorID)

	g.mu.Lock()
	defer g.mu.Unlock()

	record, ok := g.factors[id]
	if !ok {
		return OtpFactor{}, false
	}
	return toOtpFactor(record), true
}

// Snapshot exports every factor and its watermark.
func (g *TotpStepGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	ids := make([]string, 0, len(g.factors))
	for id := range g.factors {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	envelope := snapshotEnvelope{Version: snapshotVersion, Factors: make([]*factorRecord, 0, len(ids))}
	for _, id := range ids {
		copyRecord := *g.factors[id]
		envelope.Factors = append(envelope.Factors, &copyRecord)
	}

	data, err := json.Marshal(envelope)
	if err != nil {
		return nil, ErrBadSnapshot
	}
	return data, nil
}

// Restore loads a snapshot atomically.
func (g *TotpStepGuard) Restore(data []byte) error {
	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return ErrBadSnapshot
	}
	if envelope.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	restored := make(map[string]*factorRecord, len(envelope.Factors))
	for _, record := range envelope.Factors {
		if record == nil {
			return ErrBadSnapshot
		}
		id := strings.TrimSpace(record.ID)
		subject := strings.TrimSpace(record.SubjectID)
		if id == "" || subject == "" {
			return ErrBadSnapshot
		}
		switch record.State {
		case FactorActive, FactorLocked, FactorRetired:
		default:
			return ErrBadSnapshot
		}
		if record.Watermark < -1 || record.Accepts < 0 || record.DriftStreak < 0 || record.LastStep < -1 {
			return ErrBadSnapshot
		}
		if _, duplicate := restored[id]; duplicate {
			return ErrBadSnapshot
		}
		copyRecord := *record
		copyRecord.ID = id
		copyRecord.SubjectID = subject
		restored[id] = &copyRecord
	}

	g.mu.Lock()
	g.factors = restored
	g.mu.Unlock()
	return nil
}

// findMatch searches the symmetric probe range around serverStep for the code.
// It returns the closest matching step; equal distances resolve to the smaller
// step. The caller must hold g.mu.
func (g *TotpStepGuard) findMatch(record *factorRecord, code string, serverStep int64) (int64, bool) {
	span := int64(g.cfg.ProbeSpan)
	low := serverStep - span
	high := serverStep + span

	bestStep := int64(0)
	bestDistance := int64(0)
	found := false

	for step := low; step <= high; step++ {
		if deriveCode(record.ID, step) != code {
			continue
		}
		distance := step - serverStep
		if distance < 0 {
			distance = -distance
		}
		if !found || distance < bestDistance || (distance == bestDistance && step < bestStep) {
			found = true
			bestStep = step
			bestDistance = distance
		}
	}
	return bestStep, found
}

func submissionResult(record *factorRecord, accepted bool, step int64, reason string) OtpResult {
	return OtpResult{
		FactorID:  record.ID,
		Accepted:  accepted,
		Step:      step,
		Watermark: record.Watermark,
		Reason:    reason,
	}
}

func toOtpFactor(record *factorRecord) OtpFactor {
	return OtpFactor{
		ID:          record.ID,
		SubjectID:   record.SubjectID,
		State:       record.State,
		Watermark:   record.Watermark,
		DriftStreak: record.DriftStreak,
		Accepts:     record.Accepts,
		LastStep:    record.LastStep,
	}
}

// stepOf maps an instant to its fixed-length step index using only the
// supplied time; the host clock is never consulted.
func stepOf(at time.Time, stepSeconds int) int64 {
	seconds := int64(stepSeconds)
	if seconds <= 0 {
		seconds = 30
	}
	return at.Unix() / seconds
}

// deriveCode produces a stable six-digit decimal code for one factor and step.
func deriveCode(factorID string, step int64) string {
	seed := factorID + ":totp-step-guard:" + strconv.FormatInt(step, 10)
	sum := sha256.Sum256([]byte(seed))
	value := binary.BigEndian.Uint64(sum[:8]) % codeModulus
	return fmt.Sprintf("%06d", value)
}

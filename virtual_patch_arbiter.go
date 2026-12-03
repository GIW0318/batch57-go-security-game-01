package task

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"sync"
)

var (
	ErrInvalidAdvisory   = errors.New("invalid advisory")
	ErrAdvisoryExists    = errors.New("advisory already exists")
	ErrAdvisoryNotFound  = errors.New("advisory not found")
	ErrAdvisoryLimit     = errors.New("advisory limit reached")
	ErrAdvisoryWithdrawn = errors.New("advisory withdrawn")
	ErrInvalidVersion    = errors.New("invalid version")
	ErrVersionRange      = errors.New("invalid version range")
	ErrInvalidRule       = errors.New("invalid rule")
	ErrRuleExists        = errors.New("rule already exists")
	ErrRuleNotFound      = errors.New("rule not found")
	ErrRuleLimit         = errors.New("rule limit reached")
	ErrRuleState         = errors.New("rule state conflict")
	ErrInvalidAsset      = errors.New("invalid asset")
	ErrAssetNotFound     = errors.New("asset not found")
	ErrAssetLimit        = errors.New("asset limit reached")
	ErrInvalidProof      = errors.New("invalid fix proof")
	ErrProofExists       = errors.New("fix proof already exists")
	ErrProofLimit        = errors.New("fix proof limit reached")
	ErrInvalidRequest    = errors.New("invalid request")
	ErrRetireReason      = errors.New("retire reason required")
	ErrBadSnapshot       = errors.New("malformed patch snapshot")
)

// Rule states.
const (
	RuleCandidate = "candidate"
	RuleActive    = "active"
	RuleRetired   = "retired"
)

// Verdict codes.
const (
	CodeBlocked      = "blocked"
	CodeProofPresent = "proof_present"
	CodeNotAffected  = "not_affected"
)

// Audit events.
const (
	AuditFixProof          = "fix_proof"
	AuditManualRetire      = "manual_retire"
	AuditAdvisoryWithdrawn = "advisory_withdrawn"
)

const snapshotFormatVersion = 1

// PatchConfig carries the hard limits of the arbiter.
type PatchConfig struct {
	MaxAdvisories int
	MaxRules      int
	MaxAssets     int
	MaxProofs     int
	MaxAudit      int
}

// Advisory is one published affected range with its generation.
type Advisory struct {
	ID              string
	MinVersion      string
	MaxVersion      string
	Generation      int
	Withdrawn       bool
	WithdrawnReason string
}

// Rule is one virtual patch rule and its retirement bookkeeping.
type Rule struct {
	ID                 string
	AdvisoryID         string
	MinVersion         string
	MaxVersion         string
	Generation         int
	AdvisoryGeneration int
	State              string
	RetiredReason      string
	RetiredDigest      string
}

// AssetState is one protected asset with its version and artifact digest.
type AssetState struct {
	ID      string
	Version string
	Digest  string
}

// Proof is one fix proof bound to an asset and an artifact digest.
type Proof struct {
	ID      string
	AssetID string
	Digest  string
}

// Verdict is the outcome of one request evaluation.
type Verdict struct {
	RequestID          string
	AssetID            string
	Blocked            bool
	RuleID             string
	RuleGeneration     int
	AdvisoryGeneration int
	Code               string
}

// AuditRecord is one append-only retirement record.
type AuditRecord struct {
	Seq    int
	RuleID string
	Event  string
	Digest string
	Reason string
}

// snapshotEnvelope is the serializable form of the arbiter state.
type snapshotEnvelope struct {
	FormatVersion int           `json:"format_version"`
	Advisories    []Advisory    `json:"advisories"`
	Rules         []Rule        `json:"rules"`
	Assets        []AssetState  `json:"assets"`
	Proofs        []Proof       `json:"proofs"`
	Audit         []AuditRecord `json:"audit"`
	AuditSeq      int           `json:"audit_seq"`
	RuleOrder     []string      `json:"rule_order"`
}

// VirtualPatchArbiter owns advisories, rules, assets, fix proofs and the
// request verdicts derived from them. All state is guarded by mu so that
// proof submission and request evaluation are serialized on one critical
// section.
type VirtualPatchArbiter struct {
	cfg        PatchConfig
	mu         sync.Mutex
	advisories map[string]*Advisory
	rules      map[string]*Rule
	assets     map[string]*AssetState
	proofs     map[string]*Proof
	audit      []AuditRecord
	auditSeq   int
	ruleOrder  []string
}

// NewVirtualPatchArbiter builds an empty arbiter with the given limits.
func NewVirtualPatchArbiter(cfg PatchConfig) *VirtualPatchArbiter {
	return &VirtualPatchArbiter{
		cfg:        cfg,
		advisories: make(map[string]*Advisory),
		rules:      make(map[string]*Rule),
		assets:     make(map[string]*AssetState),
		proofs:     make(map[string]*Proof),
	}
}

// Config returns the limits the arbiter was built with.
func (a *VirtualPatchArbiter) Config() PatchConfig {
	return a.cfg
}

// parseVersion splits a version into dot-separated numeric segments. A segment
// must be non-empty and consist only of decimal digits.
func parseVersion(version string) ([]int, error) {
	if version == "" {
		return nil, ErrInvalidVersion
	}
	segments := strings.Split(version, ".")
	numbers := make([]int, len(segments))
	for index, segment := range segments {
		if segment == "" {
			return nil, ErrInvalidVersion
		}
		for _, r := range segment {
			if r < 48 || r > 57 {
				return nil, ErrInvalidVersion
			}
		}
		value, err := strconv.Atoi(segment)
		if err != nil {
			return nil, ErrInvalidVersion
		}
		numbers[index] = value
	}
	return numbers, nil
}

// compareVersions compares two dotted versions segment by segment. Missing
// trailing segments are treated as zero, so 1.2 is smaller than 1.10.
func compareVersions(left, right string) (int, error) {
	leftParts, err := parseVersion(left)
	if err != nil {
		return 0, err
	}
	rightParts, err := parseVersion(right)
	if err != nil {
		return 0, err
	}
	length := len(leftParts)
	if len(rightParts) > length {
		length = len(rightParts)
	}
	for index := 0; index < length; index++ {
		leftValue, rightValue := 0, 0
		if index < len(leftParts) {
			leftValue = leftParts[index]
		}
		if index < len(rightParts) {
			rightValue = rightParts[index]
		}
		if leftValue < rightValue {
			return -1, nil
		}
		if leftValue > rightValue {
			return 1, nil
		}
	}
	return 0, nil
}

// validateVersionRange rejects unparsable bounds and inverted ranges.
func validateVersionRange(minVersion, maxVersion string) error {
	comparison, err := compareVersions(minVersion, maxVersion)
	if err != nil {
		return err
	}
	if comparison > 0 {
		return ErrVersionRange
	}
	return nil
}

// versionInRange reports whether version lies within the inclusive range.
func versionInRange(version, minVersion, maxVersion string) (bool, error) {
	aboveMin, err := compareVersions(version, minVersion)
	if err != nil {
		return false, err
	}
	belowMax, err := compareVersions(version, maxVersion)
	if err != nil {
		return false, err
	}
	return aboveMin >= 0 && belowMax <= 0, nil
}

func blankText(value string) bool {
	return strings.TrimSpace(value) == ""
}

// appendAuditLocked appends one retirement record with a monotonically
// increasing sequence number and evicts the oldest records past MaxAudit.
// The caller must hold mu.
func (a *VirtualPatchArbiter) appendAuditLocked(ruleID, event, reason, digest string) {
	a.auditSeq++
	record := AuditRecord{
		Seq:    a.auditSeq,
		RuleID: ruleID,
		Event:  event,
		Digest: digest,
		Reason: reason,
	}
	a.audit = append(a.audit, record)
	if a.cfg.MaxAudit <= 0 {
		a.audit = nil
		return
	}
	if len(a.audit) > a.cfg.MaxAudit {
		kept := make([]AuditRecord, a.cfg.MaxAudit)
		copy(kept, a.audit[len(a.audit)-a.cfg.MaxAudit:])
		a.audit = kept
	}
}

// retireRuleLocked moves a non-retired rule into the terminal retired state
// and writes exactly one audit record. An already retired rule is untouched,
// which guarantees a single retirement audit per rule. The caller must hold mu.
func (a *VirtualPatchArbiter) retireRuleLocked(rule *Rule, event, reason, digest string) {
	if rule.State == RuleRetired {
		return
	}
	rule.State = RuleRetired
	rule.RetiredReason = reason
	rule.RetiredDigest = digest
	a.appendAuditLocked(rule.ID, event, reason, digest)
}

// hasMatchingProofLocked reports whether a proof for the asset carries the
// exact current artifact digest. The caller must hold mu.
func (a *VirtualPatchArbiter) hasMatchingProofLocked(assetID, digest string) bool {
	for _, proof := range a.proofs {
		if proof.AssetID == assetID && proof.Digest == digest {
			return true
		}
	}
	return false
}

// ruleInVerdictSetLocked reports whether a rule may be named by an evaluation.
// Active rules always participate; a fix-proof-retired rule participates only
// while its retained proof digest still equals the asset current digest, so
// the proof_present outcome can name the rule that the proof retired. The
// caller must hold mu.
func (a *VirtualPatchArbiter) ruleInVerdictSetLocked(rule *Rule, asset *AssetState) bool {
	switch rule.State {
	case RuleActive:
		return true
	case RuleRetired:
		return rule.RetiredReason == AuditFixProof && rule.RetiredDigest == asset.Digest
	default:
		return false
	}
}

// RegisterAdvisory adds one affected version range.
func (a *VirtualPatchArbiter) RegisterAdvisory(advisoryID, minVersion, maxVersion string) (Advisory, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if advisoryID == "" {
		return Advisory{}, ErrInvalidAdvisory
	}
	if _, exists := a.advisories[advisoryID]; exists {
		return Advisory{}, ErrAdvisoryExists
	}
	if err := validateVersionRange(minVersion, maxVersion); err != nil {
		return Advisory{}, err
	}
	if a.cfg.MaxAdvisories > 0 && len(a.advisories) >= a.cfg.MaxAdvisories {
		return Advisory{}, ErrAdvisoryLimit
	}

	advisory := Advisory{
		ID:         advisoryID,
		MinVersion: minVersion,
		MaxVersion: maxVersion,
		Generation: 1,
	}
	a.advisories[advisoryID] = &advisory
	return advisory, nil
}

// AdvanceAdvisory moves one advisory to its next generation. It never touches
// registered rules, whose generations stay pinned at registration/recertify.
func (a *VirtualPatchArbiter) AdvanceAdvisory(advisoryID string) (Advisory, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	advisory, ok := a.advisories[advisoryID]
	if !ok {
		return Advisory{}, ErrAdvisoryNotFound
	}
	advisory.Generation++
	return *advisory, nil
}

// NarrowAdvisory shrinks only the advisory display range. The new range must be
// legal and fully contained in the current range. Rules keep their own ranges
// and are not re-evaluated.
func (a *VirtualPatchArbiter) NarrowAdvisory(advisoryID, minVersion, maxVersion string) (Advisory, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	advisory, ok := a.advisories[advisoryID]
	if !ok {
		return Advisory{}, ErrAdvisoryNotFound
	}
	if err := validateVersionRange(minVersion, maxVersion); err != nil {
		return Advisory{}, err
	}
	newMinCompared, err := compareVersions(minVersion, advisory.MinVersion)
	if err != nil {
		return Advisory{}, ErrInvalidVersion
	}
	newMaxCompared, err := compareVersions(maxVersion, advisory.MaxVersion)
	if err != nil {
		return Advisory{}, ErrInvalidVersion
	}
	if newMinCompared < 0 || newMaxCompared > 0 {
		return Advisory{}, ErrVersionRange
	}

	advisory.MinVersion = minVersion
	advisory.MaxVersion = maxVersion
	return *advisory, nil
}

// WithdrawAdvisory marks the advisory withdrawn and retires every non-retired
// rule belonging to it with reason advisory_withdrawn. Repeat withdrawal is
// idempotent and adds no audit records.
func (a *VirtualPatchArbiter) WithdrawAdvisory(advisoryID, reason string) (Advisory, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if blankText(reason) {
		return Advisory{}, ErrRetireReason
	}
	advisory, ok := a.advisories[advisoryID]
	if !ok {
		return Advisory{}, ErrAdvisoryNotFound
	}
	if advisory.Withdrawn {
		return *advisory, nil
	}

	advisory.Withdrawn = true
	advisory.WithdrawnReason = reason
	for _, ruleID := range a.ruleOrder {
		rule := a.rules[ruleID]
		if rule.AdvisoryID == advisoryID {
			a.retireRuleLocked(rule, AuditAdvisoryWithdrawn, AuditAdvisoryWithdrawn, "")
		}
	}
	return *advisory, nil
}

// RegisterRule adds one candidate virtual patch rule pinned to the advisory
// generation current at registration.
func (a *VirtualPatchArbiter) RegisterRule(ruleID, advisoryID, minVersion, maxVersion string) (Rule, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if ruleID == "" {
		return Rule{}, ErrInvalidRule
	}
	if _, exists := a.rules[ruleID]; exists {
		return Rule{}, ErrRuleExists
	}
	advisory, ok := a.advisories[advisoryID]
	if !ok {
		return Rule{}, ErrAdvisoryNotFound
	}
	if advisory.Withdrawn {
		return Rule{}, ErrAdvisoryWithdrawn
	}
	if err := validateVersionRange(minVersion, maxVersion); err != nil {
		return Rule{}, err
	}
	if a.cfg.MaxRules > 0 && len(a.rules) >= a.cfg.MaxRules {
		return Rule{}, ErrRuleLimit
	}

	rule := Rule{
		ID:                 ruleID,
		AdvisoryID:         advisoryID,
		MinVersion:         minVersion,
		MaxVersion:         maxVersion,
		Generation:         1,
		AdvisoryGeneration: advisory.Generation,
		State:              RuleCandidate,
	}
	a.rules[ruleID] = &rule
	a.ruleOrder = append(a.ruleOrder, ruleID)
	return rule, nil
}

// ActivateRule moves one candidate rule into effect. Repeated activation of an
// active rule returns the same record; a retired rule can never be activated.
func (a *VirtualPatchArbiter) ActivateRule(ruleID string) (Rule, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	rule, ok := a.rules[ruleID]
	if !ok {
		return Rule{}, ErrRuleNotFound
	}
	if rule.State == RuleRetired {
		return Rule{}, ErrRuleState
	}
	rule.State = RuleActive
	return *rule, nil
}

// RetireRule retires one rule with a non-empty reason and keeps its audit
// record. Repeated retirement returns the first retirement record unchanged.
func (a *VirtualPatchArbiter) RetireRule(ruleID, reason string) (Rule, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if blankText(reason) {
		return Rule{}, ErrRetireReason
	}
	rule, ok := a.rules[ruleID]
	if !ok {
		return Rule{}, ErrRuleNotFound
	}
	if rule.State == RuleRetired {
		return *rule, nil
	}

	a.retireRuleLocked(rule, AuditManualRetire, reason, "")
	return *rule, nil
}

// RecertifyRule bumps one active rule generation and re-pins it to the current
// advisory generation. Evaluated verdicts are value snapshots and keep their
// original generations.
func (a *VirtualPatchArbiter) RecertifyRule(ruleID string) (Rule, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	rule, ok := a.rules[ruleID]
	if !ok {
		return Rule{}, ErrRuleNotFound
	}
	if rule.State != RuleActive {
		return Rule{}, ErrRuleState
	}

	rule.Generation++
	if advisory, ok := a.advisories[rule.AdvisoryID]; ok {
		rule.AdvisoryGeneration = advisory.Generation
	}
	return *rule, nil
}

// UpdateAsset records the current version and digest of one asset. Existing
// assets are updated in place without changing any rule state.
func (a *VirtualPatchArbiter) UpdateAsset(assetID, version, digest string) (AssetState, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if assetID == "" {
		return AssetState{}, ErrInvalidAsset
	}
	if _, err := parseVersion(version); err != nil {
		return AssetState{}, ErrInvalidVersion
	}
	if digest == "" {
		return AssetState{}, ErrInvalidAsset
	}

	if asset, exists := a.assets[assetID]; exists {
		asset.Version = version
		asset.Digest = digest
		return *asset, nil
	}
	if a.cfg.MaxAssets > 0 && len(a.assets) >= a.cfg.MaxAssets {
		return AssetState{}, ErrAssetLimit
	}

	asset := AssetState{ID: assetID, Version: version, Digest: digest}
	a.assets[assetID] = &asset
	return asset, nil
}

// SubmitFixProof records a fix proof. When the proof digest equals the asset
// current digest, every non-retired rule whose range covers the asset version
// is retired once with reason fix_proof and the proof digest retained. A digest
// mismatch stores the proof but triggers no retirement.
func (a *VirtualPatchArbiter) SubmitFixProof(proofID, assetID, digest string) (Proof, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if proofID == "" {
		return Proof{}, ErrInvalidProof
	}
	if _, exists := a.proofs[proofID]; exists {
		return Proof{}, ErrProofExists
	}
	asset, ok := a.assets[assetID]
	if !ok {
		return Proof{}, ErrAssetNotFound
	}
	if digest == "" {
		return Proof{}, ErrInvalidProof
	}
	if a.cfg.MaxProofs > 0 && len(a.proofs) >= a.cfg.MaxProofs {
		return Proof{}, ErrProofLimit
	}

	proof := Proof{ID: proofID, AssetID: assetID, Digest: digest}
	a.proofs[proofID] = &proof

	if asset.Digest != digest {
		return proof, nil
	}

	for _, ruleID := range a.ruleOrder {
		rule := a.rules[ruleID]
		if rule.State == RuleRetired {
			continue
		}
		covers, err := versionInRange(asset.Version, rule.MinVersion, rule.MaxVersion)
		if err != nil || !covers {
			continue
		}
		a.retireRuleLocked(rule, AuditFixProof, AuditFixProof, digest)
	}
	return proof, nil
}

// Evaluate returns the verdict for one request against one asset. Matching
// rules are selected by highest rule generation and then smallest rule ID.
// A range hit without a same-digest proof blocks; a hit backed by a matching
// proof reports proof_present; no hit reports not_affected.
func (a *VirtualPatchArbiter) Evaluate(requestID, assetID string) (Verdict, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if requestID == "" {
		return Verdict{}, ErrInvalidRequest
	}
	if assetID == "" {
		return Verdict{}, ErrInvalidAsset
	}
	asset, ok := a.assets[assetID]
	if !ok {
		return Verdict{}, ErrAssetNotFound
	}

	var winner *Rule
	for _, ruleID := range a.ruleOrder {
		rule := a.rules[ruleID]
		if !a.ruleInVerdictSetLocked(rule, asset) {
			continue
		}
		covers, err := versionInRange(asset.Version, rule.MinVersion, rule.MaxVersion)
		if err != nil || !covers {
			continue
		}
		if winner == nil ||
			rule.Generation > winner.Generation ||
			(rule.Generation == winner.Generation && rule.ID < winner.ID) {
			winner = rule
		}
	}

	verdict := Verdict{RequestID: requestID, AssetID: assetID}
	if winner == nil {
		verdict.Code = CodeNotAffected
		return verdict, nil
	}

	proofPresent := false
	if winner.State == RuleRetired {
		proofPresent = winner.RetiredReason == AuditFixProof && winner.RetiredDigest == asset.Digest
	} else {
		proofPresent = a.hasMatchingProofLocked(asset.ID, asset.Digest)
	}

	verdict.RuleID = winner.ID
	verdict.RuleGeneration = winner.Generation
	verdict.AdvisoryGeneration = winner.AdvisoryGeneration
	if proofPresent {
		verdict.Code = CodeProofPresent
		verdict.Blocked = false
	} else {
		verdict.Code = CodeBlocked
		verdict.Blocked = true
	}
	return verdict, nil
}

// RuleStateOf returns one rule record and whether it exists.
func (a *VirtualPatchArbiter) RuleStateOf(ruleID string) (Rule, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	rule, ok := a.rules[ruleID]
	if !ok {
		return Rule{}, false
	}
	return *rule, true
}

// AdvisoryStateOf returns one advisory record and whether it exists.
func (a *VirtualPatchArbiter) AdvisoryStateOf(advisoryID string) (Advisory, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	advisory, ok := a.advisories[advisoryID]
	if !ok {
		return Advisory{}, false
	}
	return *advisory, true
}

// ActiveRules lists the rules still in active state, in registration order.
func (a *VirtualPatchArbiter) ActiveRules() []Rule {
	a.mu.Lock()
	defer a.mu.Unlock()

	active := make([]Rule, 0)
	for _, ruleID := range a.ruleOrder {
		rule := a.rules[ruleID]
		if rule.State == RuleActive {
			active = append(active, *rule)
		}
	}
	return active
}

// AuditRecords lists every retained retirement record in sequence order.
func (a *VirtualPatchArbiter) AuditRecords() []AuditRecord {
	a.mu.Lock()
	defer a.mu.Unlock()

	records := make([]AuditRecord, len(a.audit))
	copy(records, a.audit)
	return records
}

// AuditForRule lists the retained retirement records of one rule.
func (a *VirtualPatchArbiter) AuditForRule(ruleID string) []AuditRecord {
	a.mu.Lock()
	defer a.mu.Unlock()

	records := make([]AuditRecord, 0)
	for _, record := range a.audit {
		if record.RuleID == ruleID {
			records = append(records, record)
		}
	}
	return records
}

// Snapshot exports the full arbiter state as JSON.
func (a *VirtualPatchArbiter) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	envelope := snapshotEnvelope{
		FormatVersion: snapshotFormatVersion,
		Advisories:    make([]Advisory, 0, len(a.advisories)),
		Rules:         make([]Rule, 0, len(a.rules)),
		Assets:        make([]AssetState, 0, len(a.assets)),
		Proofs:        make([]Proof, 0, len(a.proofs)),
		Audit:         append([]AuditRecord(nil), a.audit...),
		AuditSeq:      a.auditSeq,
		RuleOrder:     append([]string(nil), a.ruleOrder...),
	}
	for _, ruleID := range a.ruleOrder {
		envelope.Rules = append(envelope.Rules, *a.rules[ruleID])
	}
	for _, advisory := range a.advisories {
		envelope.Advisories = append(envelope.Advisories, *advisory)
	}
	for _, asset := range a.assets {
		envelope.Assets = append(envelope.Assets, *asset)
	}
	for _, proof := range a.proofs {
		envelope.Proofs = append(envelope.Proofs, *proof)
	}
	return json.Marshal(envelope)
}

// Restore loads a snapshot atomically. Any malformed or unsupported payload
// returns ErrBadSnapshot and leaves the current state untouched.
func (a *VirtualPatchArbiter) Restore(data []byte) error {
	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return ErrBadSnapshot
	}
	if envelope.FormatVersion != snapshotFormatVersion {
		return ErrBadSnapshot
	}

	advisories := make(map[string]*Advisory, len(envelope.Advisories))
	for index := range envelope.Advisories {
		advisory := envelope.Advisories[index]
		if advisory.ID == "" {
			return ErrBadSnapshot
		}
		if _, exists := advisories[advisory.ID]; exists {
			return ErrBadSnapshot
		}
		advisoryCopy := advisory
		advisories[advisory.ID] = &advisoryCopy
	}

	rules := make(map[string]*Rule, len(envelope.Rules))
	ruleOrder := make([]string, 0, len(envelope.Rules))
	for index := range envelope.Rules {
		rule := envelope.Rules[index]
		if rule.ID == "" {
			return ErrBadSnapshot
		}
		if _, exists := rules[rule.ID]; exists {
			return ErrBadSnapshot
		}
		ruleCopy := rule
		rules[rule.ID] = &ruleCopy
		ruleOrder = append(ruleOrder, rule.ID)
	}

	assets := make(map[string]*AssetState, len(envelope.Assets))
	for index := range envelope.Assets {
		asset := envelope.Assets[index]
		if asset.ID == "" {
			return ErrBadSnapshot
		}
		if _, exists := assets[asset.ID]; exists {
			return ErrBadSnapshot
		}
		assetCopy := asset
		assets[asset.ID] = &assetCopy
	}

	proofs := make(map[string]*Proof, len(envelope.Proofs))
	for index := range envelope.Proofs {
		proof := envelope.Proofs[index]
		if proof.ID == "" {
			return ErrBadSnapshot
		}
		if _, exists := proofs[proof.ID]; exists {
			return ErrBadSnapshot
		}
		proofCopy := proof
		proofs[proof.ID] = &proofCopy
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	a.advisories = advisories
	a.rules = rules
	a.assets = assets
	a.proofs = proofs
	a.audit = append([]AuditRecord(nil), envelope.Audit...)
	a.auditSeq = envelope.AuditSeq
	a.ruleOrder = ruleOrder
	return nil
}

package task

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
)

var (
	ErrInvalidAdvisory   = errors.New("invalid advisory")
	ErrAdvisoryExists    = errors.New("advisory already exists")
	ErrAdvisoryLimit     = errors.New("advisory limit reached")
	ErrAdvisoryNotFound  = errors.New("advisory not found")
	ErrInvalidAsset      = errors.New("invalid asset")
	ErrAssetExists       = errors.New("asset already exists")
	ErrAssetLimit        = errors.New("asset limit reached")
	ErrAssetNotFound     = errors.New("asset not found")
	ErrInvalidVersion    = errors.New("invalid version")
	ErrInvalidExclusion  = errors.New("invalid exclusion")
	ErrExclusionExists   = errors.New("exclusion already exists")
	ErrExclusionLimit    = errors.New("exclusion limit reached")
	ErrExclusionNotFound = errors.New("exclusion not found")
	ErrInvalidEvidence   = errors.New("invalid evidence")
	ErrInvalidPolicy     = errors.New("invalid policy version")
	ErrBadSnapshot       = errors.New("malformed applicability snapshot")
)

// Verdict status labels.
const (
	StatusAffected    = "affected"
	StatusNotAffected = "not_affected"
)

// Exclusion kinds, checked in this order.
const (
	ExclusionRuntime      = "runtime"
	ExclusionArch         = "arch"
	ExclusionBuildVariant = "build_variant"
)

// Verdict reasons.
const (
	ReasonComponentMismatch = "component_mismatch"
	ReasonVersionOutOfRange = "version_out_of_range"
	ReasonVersionInRange    = "version_in_range"
	ReasonExcluded          = "excluded"
	ReasonExclusionMismatch = "exclusion_mismatch"
	ReasonMissingEvidence   = "exclusion_missing_evidence"
)

// Pending reasons.
const (
	ReasonAssetChanged    = "asset_changed"
	ReasonEvidenceChanged = "evidence_changed"
	ReasonPolicyChanged   = "policy_changed"
)

// FilterConfig carries the hard limits of the filter.
type FilterConfig struct {
	MaxAdvisories            int
	MaxAssets                int
	MaxExclusionsPerAdvisory int
}

// Advisory is one vulnerability advisory and its affected version range.
type Advisory struct {
	ID         string
	Component  string
	MinVersion string
	MaxVersion string
	Revision   int
}

// Asset is one deployed artifact and its build configuration.
type Asset struct {
	ID           string
	Component    string
	Version      string
	Runtime      string
	Arch         string
	BuildVariant string
	Revision     int
}

// Exclusion is one candidate non-affected configuration value with its
// evidence binding.
type Exclusion struct {
	AdvisoryID      string
	ExclusionID     string
	Kind            string
	Value           string
	EvidenceID      string
	EvidenceVersion int
	Bound           bool
}

// Verdict is one applicability conclusion.
type Verdict struct {
	AssetID          string
	AdvisoryID       string
	Status           string
	Reason           string
	BlockedBy        string
	EvidenceDigest   string
	PolicyVersion    int
	AssetRevision    int
	AdvisoryRevision int
	Revision         int
	Superseded       bool
}

// PendingItem is one conclusion that no longer matches the current inputs.
type PendingItem struct {
	AssetID    string
	AdvisoryID string
	Reason     string
}

type verdictKey struct {
	assetID    string
	advisoryID string
}

// AdvisoryApplicabilityFilter decides whether one advisory applies to one
// asset after evidence-bound runtime, architecture and build-variant exclusions.
type AdvisoryApplicabilityFilter struct {
	mu            sync.Mutex
	cfg           FilterConfig
	advisories    map[string]Advisory
	assets        map[string]Asset
	exclusions    map[string]map[string]Exclusion
	policyVersion int
	histories     map[verdictKey][]Verdict
}

var exclusionKindOrder = []string{
	ExclusionRuntime,
	ExclusionArch,
	ExclusionBuildVariant,
}

// NewAdvisoryApplicabilityFilter builds an empty filter with the given limits.
func NewAdvisoryApplicabilityFilter(cfg FilterConfig) *AdvisoryApplicabilityFilter {
	return &AdvisoryApplicabilityFilter{
		cfg:           cfg,
		advisories:    make(map[string]Advisory),
		assets:        make(map[string]Asset),
		exclusions:    make(map[string]map[string]Exclusion),
		policyVersion: 1,
		histories:     make(map[verdictKey][]Verdict),
	}
}

// Config returns the limits the filter was built with.
func (f *AdvisoryApplicabilityFilter) Config() FilterConfig {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.cfg
}

// RegisterAdvisory adds one advisory with an inclusive affected version range.
func (f *AdvisoryApplicabilityFilter) RegisterAdvisory(advisoryID, component, minVersion, maxVersion string) (Advisory, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	id := strings.TrimSpace(advisoryID)
	comp := strings.TrimSpace(component)
	minText := strings.TrimSpace(minVersion)
	maxText := strings.TrimSpace(maxVersion)
	if id == "" || comp == "" {
		return Advisory{}, ErrInvalidAdvisory
	}
	minParts, err := parseVersion(minText)
	if err != nil {
		return Advisory{}, ErrInvalidVersion
	}
	maxParts, err := parseVersion(maxText)
	if err != nil {
		return Advisory{}, ErrInvalidVersion
	}
	if compareVersions(minParts, maxParts) > 0 {
		return Advisory{}, ErrInvalidVersion
	}
	if _, exists := f.advisories[id]; exists {
		return Advisory{}, ErrAdvisoryExists
	}
	if f.cfg.MaxAdvisories <= 0 || len(f.advisories) >= f.cfg.MaxAdvisories {
		return Advisory{}, ErrAdvisoryLimit
	}

	advisory := Advisory{
		ID:         id,
		Component:  comp,
		MinVersion: minText,
		MaxVersion: maxText,
		Revision:   1,
	}
	f.advisories[id] = advisory
	return advisory, nil
}

// RegisterAsset adds one deployed asset and its build configuration.
func (f *AdvisoryApplicabilityFilter) RegisterAsset(assetID, component, version, runtime, arch, buildVariant string) (Asset, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	id := strings.TrimSpace(assetID)
	comp := strings.TrimSpace(component)
	versionText := strings.TrimSpace(version)
	runtimeText := strings.TrimSpace(runtime)
	archText := strings.TrimSpace(arch)
	variantText := strings.TrimSpace(buildVariant)
	if id == "" || comp == "" || runtimeText == "" || archText == "" {
		return Asset{}, ErrInvalidAsset
	}
	if _, err := parseVersion(versionText); err != nil {
		return Asset{}, ErrInvalidVersion
	}
	if _, exists := f.assets[id]; exists {
		return Asset{}, ErrAssetExists
	}
	if f.cfg.MaxAssets <= 0 || len(f.assets) >= f.cfg.MaxAssets {
		return Asset{}, ErrAssetLimit
	}

	asset := Asset{
		ID:           id,
		Component:    comp,
		Version:      versionText,
		Runtime:      runtimeText,
		Arch:         archText,
		BuildVariant: variantText,
		Revision:     1,
	}
	f.assets[id] = asset
	return asset, nil
}

// UpdateAsset rewrites the version and build configuration of an asset.
func (f *AdvisoryApplicabilityFilter) UpdateAsset(assetID, version, runtime, arch, buildVariant string) (Asset, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	id := strings.TrimSpace(assetID)
	asset, exists := f.assets[id]
	if !exists {
		return Asset{}, ErrAssetNotFound
	}

	versionText := strings.TrimSpace(version)
	runtimeText := strings.TrimSpace(runtime)
	archText := strings.TrimSpace(arch)
	variantText := strings.TrimSpace(buildVariant)
	if runtimeText == "" || archText == "" {
		return Asset{}, ErrInvalidAsset
	}
	if _, err := parseVersion(versionText); err != nil {
		return Asset{}, ErrInvalidVersion
	}

	asset.Version = versionText
	asset.Runtime = runtimeText
	asset.Arch = archText
	asset.BuildVariant = variantText
	asset.Revision++
	f.assets[id] = asset
	return asset, nil
}

// AddExclusion adds one candidate exclusion value of the given kind.
func (f *AdvisoryApplicabilityFilter) AddExclusion(advisoryID, exclusionID, kind, value string) (Exclusion, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	advisoryKey := strings.TrimSpace(advisoryID)
	advisory, exists := f.advisories[advisoryKey]
	if !exists {
		return Exclusion{}, ErrAdvisoryNotFound
	}

	id := strings.TrimSpace(exclusionID)
	kind = normalizeKind(kind)
	value = normalizeValue(value)
	if id == "" || !validKind(kind) || value == "" {
		return Exclusion{}, ErrInvalidExclusion
	}

	records := f.exclusions[advisory.ID]
	if records == nil {
		records = make(map[string]Exclusion)
		f.exclusions[advisory.ID] = records
	}
	if _, exists := records[id]; exists {
		return Exclusion{}, ErrExclusionExists
	}
	for _, record := range records {
		if record.Kind == kind && record.Value == value {
			return Exclusion{}, ErrExclusionExists
		}
	}
	if f.cfg.MaxExclusionsPerAdvisory <= 0 || len(records) >= f.cfg.MaxExclusionsPerAdvisory {
		return Exclusion{}, ErrExclusionLimit
	}

	record := Exclusion{
		AdvisoryID:  advisory.ID,
		ExclusionID: id,
		Kind:        kind,
		Value:       value,
	}
	records[id] = record
	return record, nil
}

// BindEvidence attaches an evidence source and version to one exclusion.
func (f *AdvisoryApplicabilityFilter) BindEvidence(advisoryID, exclusionID, evidenceID string, version int) (Exclusion, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	advisoryKey := strings.TrimSpace(advisoryID)
	advisory, exists := f.advisories[advisoryKey]
	if !exists {
		return Exclusion{}, ErrAdvisoryNotFound
	}

	exclusionKey := strings.TrimSpace(exclusionID)
	records := f.exclusions[advisory.ID]
	record, exists := records[exclusionKey]
	if !exists {
		return Exclusion{}, ErrExclusionNotFound
	}

	evidence := strings.TrimSpace(evidenceID)
	if evidence == "" || version < 1 {
		return Exclusion{}, ErrInvalidEvidence
	}

	wasBound := record.Bound
	record.EvidenceID = evidence
	record.EvidenceVersion = version
	record.Bound = true
	records[exclusionKey] = record

	// Rebinding evidence always advances the advisory generation. A first
	// binding also advances it once a verdict exists, because the conclusion
	// was reached without that evidence.
	if wasBound || f.hasVerdictsForAdvisory(advisory.ID) {
		advisory.Revision++
		f.advisories[advisory.ID] = advisory
	}
	return record, nil
}

// SetPolicyVersion records the decision policy version used by later verdicts.
func (f *AdvisoryApplicabilityFilter) SetPolicyVersion(version int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if version < 1 {
		return ErrInvalidPolicy
	}
	f.policyVersion = version
	return nil
}

// Evaluate decides whether the advisory applies to the asset.
func (f *AdvisoryApplicabilityFilter) Evaluate(assetID, advisoryID string) (Verdict, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	assetKey := strings.TrimSpace(assetID)
	asset, exists := f.assets[assetKey]
	if !exists {
		return Verdict{}, ErrAssetNotFound
	}
	advisoryKey := strings.TrimSpace(advisoryID)
	advisory, exists := f.advisories[advisoryKey]
	if !exists {
		return Verdict{}, ErrAdvisoryNotFound
	}

	status, reason, blockedBy, err := f.decide(asset, advisory)
	if err != nil {
		return Verdict{}, err
	}
	candidate := Verdict{
		AssetID:          asset.ID,
		AdvisoryID:       advisory.ID,
		Status:           status,
		Reason:           reason,
		BlockedBy:        blockedBy,
		EvidenceDigest:   f.evidenceDigest(advisory.ID, f.policyVersion),
		PolicyVersion:    f.policyVersion,
		AssetRevision:    asset.Revision,
		AdvisoryRevision: advisory.Revision,
	}

	key := verdictKey{assetID: asset.ID, advisoryID: advisory.ID}
	if current, ok := f.currentVerdict(key); ok && sameDecision(current, candidate) {
		return current, nil
	}

	history := f.histories[key]
	revision := 1
	if len(history) > 0 {
		revision = history[len(history)-1].Revision + 1
	}
	for i := range history {
		if !history[i].Superseded {
			history[i].Superseded = true
		}
	}
	candidate.Revision = revision
	history = append(history, candidate)
	f.histories[key] = history
	return candidate, nil
}

// VerdictOf returns the current verdict of one asset and advisory pair.
func (f *AdvisoryApplicabilityFilter) VerdictOf(assetID, advisoryID string) (Verdict, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := verdictKey{
		assetID:    strings.TrimSpace(assetID),
		advisoryID: strings.TrimSpace(advisoryID),
	}
	return f.currentVerdict(key)
}

// History returns every verdict of one pair in revision order.
func (f *AdvisoryApplicabilityFilter) History(assetID, advisoryID string) []Verdict {
	f.mu.Lock()
	defer f.mu.Unlock()

	key := verdictKey{
		assetID:    strings.TrimSpace(assetID),
		advisoryID: strings.TrimSpace(advisoryID),
	}
	history := f.histories[key]
	out := make([]Verdict, len(history))
	copy(out, history)
	sort.Slice(out, func(i, j int) bool { return out[i].Revision < out[j].Revision })
	return out
}

// Pending lists conclusions invalidated by asset, evidence or policy changes.
func (f *AdvisoryApplicabilityFilter) Pending() []PendingItem {
	f.mu.Lock()
	defer f.mu.Unlock()

	out := make([]PendingItem, 0)
	for key, history := range f.histories {
		current, ok := currentFromHistory(history)
		if !ok {
			continue
		}
		asset, assetOK := f.assets[key.assetID]
		advisory, advisoryOK := f.advisories[key.advisoryID]
		if !assetOK || !advisoryOK {
			continue
		}

		reason := ""
		switch {
		case current.AssetRevision != asset.Revision:
			reason = ReasonAssetChanged
		case current.AdvisoryRevision != advisory.Revision:
			reason = ReasonEvidenceChanged
		case current.PolicyVersion != f.policyVersion:
			reason = ReasonPolicyChanged
		}
		if reason != "" {
			out = append(out, PendingItem{
				AssetID:    key.assetID,
				AdvisoryID: key.advisoryID,
				Reason:     reason,
			})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].AssetID != out[j].AssetID {
			return out[i].AssetID < out[j].AssetID
		}
		return out[i].AdvisoryID < out[j].AdvisoryID
	})
	return out
}

// AssetOf returns one asset record.
func (f *AdvisoryApplicabilityFilter) AssetOf(assetID string) (Asset, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	asset, ok := f.assets[strings.TrimSpace(assetID)]
	return asset, ok
}

// AdvisoryOf returns one advisory record.
func (f *AdvisoryApplicabilityFilter) AdvisoryOf(advisoryID string) (Advisory, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	advisory, ok := f.advisories[strings.TrimSpace(advisoryID)]
	return advisory, ok
}

// Exclusions lists the exclusions of one advisory in kind and value order.
func (f *AdvisoryApplicabilityFilter) Exclusions(advisoryID string) []Exclusion {
	f.mu.Lock()
	defer f.mu.Unlock()

	records := f.exclusions[strings.TrimSpace(advisoryID)]
	out := make([]Exclusion, 0, len(records))
	for _, record := range records {
		out = append(out, record)
	}
	sort.Slice(out, func(i, j int) bool {
		ri, rj := kindRank(out[i].Kind), kindRank(out[j].Kind)
		if ri != rj {
			return ri < rj
		}
		if out[i].Value != out[j].Value {
			return out[i].Value < out[j].Value
		}
		return out[i].ExclusionID < out[j].ExclusionID
	})
	return out
}

// Snapshot exports advisories, assets, exclusions, evidence and verdicts.
func (f *AdvisoryApplicabilityFilter) Snapshot() ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	doc := snapshotDoc{
		Version:       snapshotVersion,
		Config:        f.cfg,
		PolicyVersion: f.policyVersion,
	}

	for _, advisory := range f.advisories {
		doc.Advisories = append(doc.Advisories, advisory)
	}
	sort.Slice(doc.Advisories, func(i, j int) bool { return doc.Advisories[i].ID < doc.Advisories[j].ID })

	for _, asset := range f.assets {
		doc.Assets = append(doc.Assets, asset)
	}
	sort.Slice(doc.Assets, func(i, j int) bool { return doc.Assets[i].ID < doc.Assets[j].ID })

	for _, records := range f.exclusions {
		for _, record := range records {
			doc.Exclusions = append(doc.Exclusions, record)
		}
	}
	sort.Slice(doc.Exclusions, func(i, j int) bool {
		if doc.Exclusions[i].AdvisoryID != doc.Exclusions[j].AdvisoryID {
			return doc.Exclusions[i].AdvisoryID < doc.Exclusions[j].AdvisoryID
		}
		ri, rj := kindRank(doc.Exclusions[i].Kind), kindRank(doc.Exclusions[j].Kind)
		if ri != rj {
			return ri < rj
		}
		if doc.Exclusions[i].Value != doc.Exclusions[j].Value {
			return doc.Exclusions[i].Value < doc.Exclusions[j].Value
		}
		return doc.Exclusions[i].ExclusionID < doc.Exclusions[j].ExclusionID
	})

	keys := make([]verdictKey, 0, len(f.histories))
	for key := range f.histories {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].assetID != keys[j].assetID {
			return keys[i].assetID < keys[j].assetID
		}
		return keys[i].advisoryID < keys[j].advisoryID
	})
	for _, key := range keys {
		history := make([]Verdict, len(f.histories[key]))
		copy(history, f.histories[key])
		sort.Slice(history, func(i, j int) bool { return history[i].Revision < history[j].Revision })
		doc.Histories = append(doc.Histories, snapshotHistory{
			AssetID:    key.assetID,
			AdvisoryID: key.advisoryID,
			Verdicts:   history,
		})
	}

	data, err := json.Marshal(doc)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore loads a snapshot atomically.
func (f *AdvisoryApplicabilityFilter) Restore(data []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var doc snapshotDoc
	if err := json.Unmarshal(data, &doc); err != nil {
		return ErrBadSnapshot
	}
	if err := validateSnapshot(doc); err != nil {
		return ErrBadSnapshot
	}

	f.cfg = doc.Config
	f.policyVersion = doc.PolicyVersion
	f.advisories = make(map[string]Advisory, len(doc.Advisories))
	for _, advisory := range doc.Advisories {
		f.advisories[advisory.ID] = advisory
	}
	f.assets = make(map[string]Asset, len(doc.Assets))
	for _, asset := range doc.Assets {
		f.assets[asset.ID] = asset
	}
	f.exclusions = make(map[string]map[string]Exclusion)
	for _, record := range doc.Exclusions {
		records := f.exclusions[record.AdvisoryID]
		if records == nil {
			records = make(map[string]Exclusion)
			f.exclusions[record.AdvisoryID] = records
		}
		records[record.ExclusionID] = record
	}
	f.histories = make(map[verdictKey][]Verdict, len(doc.Histories))
	for _, entry := range doc.Histories {
		history := make([]Verdict, len(entry.Verdicts))
		copy(history, entry.Verdicts)
		sort.Slice(history, func(i, j int) bool { return history[i].Revision < history[j].Revision })
		f.histories[verdictKey{assetID: entry.AssetID, advisoryID: entry.AdvisoryID}] = history
	}
	return nil
}

func (f *AdvisoryApplicabilityFilter) decide(asset Asset, advisory Advisory) (string, string, string, error) {
	if asset.Component != advisory.Component {
		return StatusNotAffected, ReasonComponentMismatch, "", nil
	}

	assetParts, err := parseVersion(asset.Version)
	if err != nil {
		return "", "", "", ErrInvalidVersion
	}
	minParts, err := parseVersion(advisory.MinVersion)
	if err != nil {
		return "", "", "", ErrInvalidVersion
	}
	maxParts, err := parseVersion(advisory.MaxVersion)
	if err != nil {
		return "", "", "", ErrInvalidVersion
	}
	if compareVersions(assetParts, minParts) < 0 || compareVersions(assetParts, maxParts) > 0 {
		return StatusNotAffected, ReasonVersionOutOfRange, "", nil
	}

	hadExclusion := false
	blockedBy := ""
	blockedReason := ""
	records := f.exclusions[advisory.ID]
	for _, kind := range exclusionKindOrder {
		registered := false
		matched := false
		evidenced := false
		assetValue := assetValueForKind(asset, kind)
		for _, record := range records {
			if record.Kind != kind {
				continue
			}
			registered = true
			if strings.EqualFold(assetValue, record.Value) {
				matched = true
				if record.Bound && record.EvidenceID != "" && record.EvidenceVersion >= 1 {
					evidenced = true
				}
			}
		}
		if !registered {
			continue
		}
		hadExclusion = true
		if !matched {
			blockedBy = kind
			blockedReason = ReasonExclusionMismatch
			break
		}
		if !evidenced {
			blockedBy = kind
			blockedReason = ReasonMissingEvidence
			break
		}
	}

	if blockedBy != "" {
		return StatusAffected, blockedReason, blockedBy, nil
	}
	if hadExclusion {
		return StatusNotAffected, ReasonExcluded, "", nil
	}
	return StatusAffected, ReasonVersionInRange, "", nil
}

func (f *AdvisoryApplicabilityFilter) evidenceDigest(advisoryID string, policyVersion int) string {
	bound := make([]Exclusion, 0)
	for _, record := range f.exclusions[advisoryID] {
		if record.Bound && record.EvidenceID != "" && record.EvidenceVersion >= 1 {
			bound = append(bound, record)
		}
	}
	sort.Slice(bound, func(i, j int) bool {
		ri, rj := kindRank(bound[i].Kind), kindRank(bound[j].Kind)
		if ri != rj {
			return ri < rj
		}
		if bound[i].Value != bound[j].Value {
			return bound[i].Value < bound[j].Value
		}
		return bound[i].ExclusionID < bound[j].ExclusionID
	})

	var b strings.Builder
	b.WriteString("policy=")
	b.WriteString(strconv.Itoa(policyVersion))
	b.WriteByte('\n')
	for _, record := range bound {
		fmt.Fprintf(&b, "%s\x00%s\x00%s\x00%s\x00%d\x00",
			record.Kind, record.Value, record.ExclusionID, record.EvidenceID, record.EvidenceVersion)
	}
	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:])
}

func (f *AdvisoryApplicabilityFilter) hasVerdictsForAdvisory(advisoryID string) bool {
	for key, history := range f.histories {
		if key.advisoryID == advisoryID && len(history) > 0 {
			return true
		}
	}
	return false
}

func (f *AdvisoryApplicabilityFilter) currentVerdict(key verdictKey) (Verdict, bool) {
	return currentFromHistory(f.histories[key])
}

func currentFromHistory(history []Verdict) (Verdict, bool) {
	for i := len(history) - 1; i >= 0; i-- {
		if !history[i].Superseded {
			return history[i], true
		}
	}
	return Verdict{}, false
}

func sameDecision(a, b Verdict) bool {
	return a.AssetID == b.AssetID &&
		a.AdvisoryID == b.AdvisoryID &&
		a.Status == b.Status &&
		a.Reason == b.Reason &&
		a.BlockedBy == b.BlockedBy &&
		a.EvidenceDigest == b.EvidenceDigest &&
		a.PolicyVersion == b.PolicyVersion &&
		a.AssetRevision == b.AssetRevision &&
		a.AdvisoryRevision == b.AdvisoryRevision
}

func parseVersion(value string) ([]string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil, ErrInvalidVersion
	}
	parts := strings.Split(value, ".")
	if len(parts) != 3 {
		return nil, ErrInvalidVersion
	}
	out := make([]string, len(parts))
	for i, part := range parts {
		if part == "" {
			return nil, ErrInvalidVersion
		}
		for _, r := range part {
			if r < '0' || r > '9' {
				return nil, ErrInvalidVersion
			}
		}
		normalized := strings.TrimLeft(part, "0")
		if normalized == "" {
			normalized = "0"
		}
		out[i] = normalized
	}
	return out, nil
}

func compareVersions(a, b []string) int {
	length := len(a)
	if len(b) > length {
		length = len(b)
	}
	for i := 0; i < length; i++ {
		left := "0"
		if i < len(a) {
			left = a[i]
		}
		right := "0"
		if i < len(b) {
			right = b[i]
		}
		if len(left) < len(right) {
			return -1
		}
		if len(left) > len(right) {
			return 1
		}
		if left < right {
			return -1
		}
		if left > right {
			return 1
		}
	}
	return 0
}

func normalizeKind(kind string) string {
	return kind
}

func normalizeValue(value string) string {
	return strings.ToLower(strings.TrimSpace(value))
}

func validKind(kind string) bool {
	return kindRank(kind) >= 0
}

func kindRank(kind string) int {
	switch kind {
	case ExclusionRuntime:
		return 0
	case ExclusionArch:
		return 1
	case ExclusionBuildVariant:
		return 2
	default:
		return -1
	}
}

func assetValueForKind(asset Asset, kind string) string {
	switch kind {
	case ExclusionRuntime:
		return asset.Runtime
	case ExclusionArch:
		return asset.Arch
	case ExclusionBuildVariant:
		return asset.BuildVariant
	default:
		return ""
	}
}

const snapshotVersion = 1

type snapshotDoc struct {
	Version       int               `json:"version"`
	Config        FilterConfig      `json:"config"`
	Advisories    []Advisory        `json:"advisories"`
	Assets        []Asset           `json:"assets"`
	Exclusions    []Exclusion       `json:"exclusions"`
	PolicyVersion int               `json:"policy_version"`
	Histories     []snapshotHistory `json:"histories"`
}

type snapshotHistory struct {
	AssetID    string    `json:"asset_id"`
	AdvisoryID string    `json:"advisory_id"`
	Verdicts   []Verdict `json:"verdicts"`
}

func validateSnapshot(doc snapshotDoc) error {
	if doc.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if doc.PolicyVersion < 1 {
		return ErrBadSnapshot
	}
	if doc.Config.MaxAdvisories < 0 || doc.Config.MaxAssets < 0 || doc.Config.MaxExclusionsPerAdvisory < 0 {
		return ErrBadSnapshot
	}
	if len(doc.Advisories) > doc.Config.MaxAdvisories || len(doc.Assets) > doc.Config.MaxAssets {
		return ErrBadSnapshot
	}

	advisories := make(map[string]Advisory, len(doc.Advisories))
	for _, advisory := range doc.Advisories {
		if advisory.ID == "" || strings.TrimSpace(advisory.ID) != advisory.ID ||
			advisory.Component == "" || advisory.Revision < 1 {
			return ErrBadSnapshot
		}
		if _, exists := advisories[advisory.ID]; exists {
			return ErrBadSnapshot
		}
		minParts, err := parseVersion(advisory.MinVersion)
		if err != nil {
			return ErrBadSnapshot
		}
		maxParts, err := parseVersion(advisory.MaxVersion)
		if err != nil || compareVersions(minParts, maxParts) > 0 {
			return ErrBadSnapshot
		}
		advisories[advisory.ID] = advisory
	}

	assets := make(map[string]Asset, len(doc.Assets))
	for _, asset := range doc.Assets {
		if asset.ID == "" || strings.TrimSpace(asset.ID) != asset.ID ||
			asset.Component == "" || asset.Runtime == "" || asset.Arch == "" || asset.Revision < 1 {
			return ErrBadSnapshot
		}
		if _, exists := assets[asset.ID]; exists {
			return ErrBadSnapshot
		}
		if _, err := parseVersion(asset.Version); err != nil {
			return ErrBadSnapshot
		}
		assets[asset.ID] = asset
	}

	exclusionCounts := make(map[string]int)
	exclusionIDs := make(map[string]map[string]bool)
	for _, record := range doc.Exclusions {
		if _, exists := advisories[record.AdvisoryID]; !exists {
			return ErrBadSnapshot
		}
		if record.ExclusionID == "" || strings.TrimSpace(record.ExclusionID) != record.ExclusionID ||
			!validKind(record.Kind) || record.Value == "" || normalizeValue(record.Value) != record.Value {
			return ErrBadSnapshot
		}
		if record.Bound {
			if strings.TrimSpace(record.EvidenceID) == "" || record.EvidenceID != strings.TrimSpace(record.EvidenceID) || record.EvidenceVersion < 1 {
				return ErrBadSnapshot
			}
		} else if record.EvidenceID != "" || record.EvidenceVersion != 0 {
			return ErrBadSnapshot
		}
		if exclusionIDs[record.AdvisoryID] == nil {
			exclusionIDs[record.AdvisoryID] = make(map[string]bool)
		}
		if exclusionIDs[record.AdvisoryID][record.ExclusionID] {
			return ErrBadSnapshot
		}
		exclusionIDs[record.AdvisoryID][record.ExclusionID] = true
		exclusionCounts[record.AdvisoryID]++
		if exclusionCounts[record.AdvisoryID] > doc.Config.MaxExclusionsPerAdvisory {
			return ErrBadSnapshot
		}
	}

	seenPairs := make(map[verdictKey]bool)
	for _, entry := range doc.Histories {
		key := verdictKey{assetID: entry.AssetID, advisoryID: entry.AdvisoryID}
		if seenPairs[key] {
			return ErrBadSnapshot
		}
		if _, exists := assets[key.assetID]; !exists {
			return ErrBadSnapshot
		}
		if _, exists := advisories[key.advisoryID]; !exists {
			return ErrBadSnapshot
		}
		if len(entry.Verdicts) == 0 {
			return ErrBadSnapshot
		}
		seenPairs[key] = true
		previousRevision := 0
		for i, verdict := range entry.Verdicts {
			if verdict.AssetID != key.assetID || verdict.AdvisoryID != key.advisoryID ||
				verdict.Revision <= previousRevision || verdict.Revision < 1 ||
				verdict.AssetRevision < 1 || verdict.AdvisoryRevision < 1 ||
				verdict.PolicyVersion < 1 || verdict.Status == "" {
				return ErrBadSnapshot
			}
			if i == len(entry.Verdicts)-1 {
				if verdict.Superseded {
					return ErrBadSnapshot
				}
			} else if !verdict.Superseded {
				return ErrBadSnapshot
			}
			previousRevision = verdict.Revision
		}
	}
	return nil
}

package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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

// AdvisoryApplicabilityFilter decides whether one advisory applies to one
// asset after evidence-bound runtime, architecture and build-variant exclusions.
type AdvisoryApplicabilityFilter struct {
	mu sync.Mutex
}

// NewAdvisoryApplicabilityFilter builds an empty filter with the given limits.
func NewAdvisoryApplicabilityFilter(cfg FilterConfig) *AdvisoryApplicabilityFilter {
	return &AdvisoryApplicabilityFilter{}
}

// Config returns the limits the filter was built with.
func (f *AdvisoryApplicabilityFilter) Config() FilterConfig {
	return FilterConfig{}
}

// RegisterAdvisory adds one advisory with an inclusive affected version range.
func (f *AdvisoryApplicabilityFilter) RegisterAdvisory(advisoryID, component, minVersion, maxVersion string) (Advisory, error) {
	return Advisory{}, errNotImplemented
}

// RegisterAsset adds one deployed asset and its build configuration.
func (f *AdvisoryApplicabilityFilter) RegisterAsset(assetID, component, version, runtime, arch, buildVariant string) (Asset, error) {
	return Asset{}, errNotImplemented
}

// UpdateAsset rewrites the version and build configuration of an asset.
func (f *AdvisoryApplicabilityFilter) UpdateAsset(assetID, version, runtime, arch, buildVariant string) (Asset, error) {
	return Asset{}, errNotImplemented
}

// AddExclusion adds one candidate exclusion value of the given kind.
func (f *AdvisoryApplicabilityFilter) AddExclusion(advisoryID, exclusionID, kind, value string) (Exclusion, error) {
	return Exclusion{}, errNotImplemented
}

// BindEvidence attaches an evidence source and version to one exclusion.
func (f *AdvisoryApplicabilityFilter) BindEvidence(advisoryID, exclusionID, evidenceID string, version int) (Exclusion, error) {
	return Exclusion{}, errNotImplemented
}

// SetPolicyVersion records the decision policy version used by later verdicts.
func (f *AdvisoryApplicabilityFilter) SetPolicyVersion(version int) error {
	return errNotImplemented
}

// Evaluate decides whether the advisory applies to the asset.
func (f *AdvisoryApplicabilityFilter) Evaluate(assetID, advisoryID string) (Verdict, error) {
	return Verdict{}, errNotImplemented
}

// VerdictOf returns the current verdict of one asset and advisory pair.
func (f *AdvisoryApplicabilityFilter) VerdictOf(assetID, advisoryID string) (Verdict, bool) {
	return Verdict{}, false
}

// History returns every verdict of one pair in revision order.
func (f *AdvisoryApplicabilityFilter) History(assetID, advisoryID string) []Verdict {
	return nil
}

// Pending lists conclusions invalidated by asset, evidence or policy changes.
func (f *AdvisoryApplicabilityFilter) Pending() []PendingItem {
	return nil
}

// AssetOf returns one asset record.
func (f *AdvisoryApplicabilityFilter) AssetOf(assetID string) (Asset, bool) {
	return Asset{}, false
}

// AdvisoryOf returns one advisory record.
func (f *AdvisoryApplicabilityFilter) AdvisoryOf(advisoryID string) (Advisory, bool) {
	return Advisory{}, false
}

// Exclusions lists the exclusions of one advisory in kind and value order.
func (f *AdvisoryApplicabilityFilter) Exclusions(advisoryID string) []Exclusion {
	return nil
}

// Snapshot exports advisories, assets, exclusions, evidence and verdicts.
func (f *AdvisoryApplicabilityFilter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot atomically.
func (f *AdvisoryApplicabilityFilter) Restore(data []byte) error {
	return errNotImplemented
}

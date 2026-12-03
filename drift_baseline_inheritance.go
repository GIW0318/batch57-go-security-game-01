package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

var (
	ErrInvalidLayer    = errors.New("invalid baseline layer")
	ErrInvalidScope    = errors.New("invalid baseline scope")
	ErrInvalidControl  = errors.New("invalid baseline control")
	ErrControlExists   = errors.New("baseline control already registered")
	ErrControlNotFound = errors.New("baseline control not found")
	ErrInvalidValue    = errors.New("value outside control ladder")
	ErrInvalidAsset    = errors.New("invalid asset")
	ErrAssetExists     = errors.New("asset already registered")
	ErrAssetNotFound   = errors.New("asset not found")
	ErrAssetLimit      = errors.New("asset limit reached")
	ErrControlLimit    = errors.New("control limit reached")
	ErrExceptionLimit  = errors.New("exception limit reached")
	ErrDriftNotFound   = errors.New("drift item not found")
	ErrExceptionFound  = errors.New("exception already exists for drift")
	ErrExceptionMiss   = errors.New("exception not found")
	ErrExceptionPast   = errors.New("exception expiry already passed")
	ErrTickOrder       = errors.New("logical tick moved backwards")
	ErrBadSnapshot     = errors.New("malformed drift snapshot")
)

// Baseline layers.
const (
	LayerOrg         = "org"
	LayerEnvironment = "environment"
	LayerAssetClass  = "asset_class"
)

// Drift item states.
const (
	DriftActive   = "active"
	DriftExcepted = "excepted"
)

// Exception states.
const (
	ExceptionActive      = "active"
	ExceptionExpired     = "expired"
	ExceptionRevoked     = "revoked"
	ExceptionInvalidated = "invalidated"
)

// DriftConfig carries the hard limits of the module.
type DriftConfig struct {
	MaxAssets     int
	MaxControls   int
	MaxExceptions int
}

// EffectiveBaseline is the composed baseline of one asset.
type EffectiveBaseline struct {
	AssetID       string
	EnvironmentID string
	ClassID       string
	ClassRevision int64
	Values        map[string]string
	Strictness    map[string]int
}

// DriftItem is one control whose observed value differs from the baseline.
type DriftItem struct {
	ID          string
	AssetID     string
	Control     string
	Baseline    string
	Observed    string
	Revision    int64
	State       string
	ExceptionID string
}

// DriftReport is the drift result bound to one baseline revision.
type DriftReport struct {
	AssetID       string
	ClassID       string
	ClassRevision int64
	Items         []DriftItem
	Evaluated     bool
	Stale         bool
}

// Exception waives one drift item until an absolute logical tick.
type Exception struct {
	ID        string
	DriftID   string
	AssetID   string
	Control   string
	ExpiresAt int64
	Revision  int64
	State     string
}

// RotationResult reports the effect of replacing one class baseline.
type RotationResult struct {
	ClassID               string
	OldRevision           int64
	NewRevision           int64
	AffectedAssets        []string
	InvalidatedExceptions []string
}

// DriftBaselineInheritance owns layered baselines, registered assets, drift
// reports and per-item exceptions.
type DriftBaselineInheritance struct {
	cfg DriftConfig
	mu  sync.Mutex
}

// NewDriftBaselineInheritance builds an empty module with the given limits.
func NewDriftBaselineInheritance(cfg DriftConfig) *DriftBaselineInheritance {
	return &DriftBaselineInheritance{cfg: cfg}
}

// Config returns the normalized limits.
func (d *DriftBaselineInheritance) Config() DriftConfig {
	return DriftConfig{}
}

// SetTick moves the logical clock forward.
func (d *DriftBaselineInheritance) SetTick(tick int64) error {
	return errNotImplemented
}

// RegisterControl declares one control key and its loose-to-strict ladder.
func (d *DriftBaselineInheritance) RegisterControl(key string, ladder []string) error {
	return errNotImplemented
}

// SetLayerValue writes one control value at one layer and scope.
func (d *DriftBaselineInheritance) SetLayerValue(layer, scope, key, value string) error {
	return errNotImplemented
}

// LayerValue reads one control value at one layer and scope.
func (d *DriftBaselineInheritance) LayerValue(layer, scope, key string) (string, bool) {
	return "", false
}

// RegisterAsset binds one asset to its environment and asset class.
func (d *DriftBaselineInheritance) RegisterAsset(assetID, environmentID, classID string) error {
	return errNotImplemented
}

// Compose derives the effective baseline of one asset.
func (d *DriftBaselineInheritance) Compose(assetID string) (EffectiveBaseline, error) {
	return EffectiveBaseline{}, errNotImplemented
}

// EvaluateDrift calculates drift items against the current baseline revision.
func (d *DriftBaselineInheritance) EvaluateDrift(assetID string, observed map[string]string) (DriftReport, error) {
	return DriftReport{}, errNotImplemented
}

// GrantException waives one drift item until the absolute logical tick.
func (d *DriftBaselineInheritance) GrantException(driftID string, expiresAt int64) (Exception, error) {
	return Exception{}, errNotImplemented
}

// RevokeException withdraws one exception; repeated revokes are idempotent.
func (d *DriftBaselineInheritance) RevokeException(exceptionID string) (Exception, error) {
	return Exception{}, errNotImplemented
}

// ExceptionStatus returns one exception after applying expiry at the current tick.
func (d *DriftBaselineInheritance) ExceptionStatus(exceptionID string) (Exception, bool) {
	return Exception{}, false
}

// RotateBaseline replaces one asset class baseline and invalidates old results.
func (d *DriftBaselineInheritance) RotateBaseline(classID string, values map[string]string) (RotationResult, error) {
	return RotationResult{}, errNotImplemented
}

// Report returns the latest drift report of one asset.
func (d *DriftBaselineInheritance) Report(assetID string) (DriftReport, bool) {
	return DriftReport{}, false
}

// Snapshot exports baselines, reports and exceptions.
func (d *DriftBaselineInheritance) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot atomically.
func (d *DriftBaselineInheritance) Restore(data []byte) error {
	return errNotImplemented
}

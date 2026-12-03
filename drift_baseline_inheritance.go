package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
)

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

const (
	defaultMaxAssets     = 100
	defaultMaxControls   = 64
	defaultMaxExceptions = 256
	snapshotVersion      = 1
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

type controlState struct {
	Key        string
	Ladder     []string
	Strictness map[string]int
}

type assetState struct {
	ID            string `json:"id"`
	EnvironmentID string `json:"environment_id"`
	ClassID       string `json:"class_id"`
}

type snapshotControl struct {
	Key    string   `json:"key"`
	Ladder []string `json:"ladder"`
}

type snapshotFile struct {
	Version        int                                     `json:"version"`
	Tick           int64                                   `json:"tick"`
	Config         DriftConfig                             `json:"config"`
	Controls       []snapshotControl                       `json:"controls"`
	LayerValues    map[string]map[string]map[string]string `json:"layer_values"`
	Assets         []assetState                            `json:"assets"`
	ClassRevisions map[string]int64                        `json:"class_revisions"`
	Reports        map[string]DriftReport                  `json:"reports"`
	Exceptions     map[string]Exception                    `json:"exceptions"`
	ExceptionSeq   int64                                   `json:"exception_seq"`
}

// DriftBaselineInheritance owns layered baselines, registered assets, drift
// reports and per-item exceptions.
type DriftBaselineInheritance struct {
	cfg            DriftConfig
	mu             sync.Mutex
	tick           int64
	exceptionSeq   int64
	controls       map[string]*controlState
	layerValues    map[string]map[string]map[string]string
	assets         map[string]assetState
	classRevisions map[string]int64
	reports        map[string]DriftReport
	exceptions     map[string]Exception
}

// NewDriftBaselineInheritance builds an empty module with the given limits.
func NewDriftBaselineInheritance(cfg DriftConfig) *DriftBaselineInheritance {
	return &DriftBaselineInheritance{
		cfg:            normalizeConfig(cfg),
		controls:       make(map[string]*controlState),
		layerValues:    make(map[string]map[string]map[string]string),
		assets:         make(map[string]assetState),
		classRevisions: make(map[string]int64),
		reports:        make(map[string]DriftReport),
		exceptions:     make(map[string]Exception),
	}
}

// Config returns the normalized limits.
func (d *DriftBaselineInheritance) Config() DriftConfig {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.cfg
}

// SetTick moves the logical clock forward.
func (d *DriftBaselineInheritance) SetTick(tick int64) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if tick < d.tick {
		return ErrTickOrder
	}
	d.tick = tick
	d.expireExceptionsLocked()
	return nil
}

// RegisterControl declares one control key and its loose-to-strict ladder.
func (d *DriftBaselineInheritance) RegisterControl(key string, ladder []string) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	if key == "" || !validLadder(ladder) {
		return ErrInvalidControl
	}
	if _, exists := d.controls[key]; exists {
		return ErrControlExists
	}
	if len(d.controls) >= d.cfg.MaxControls {
		return ErrControlLimit
	}

	d.controls[key] = newControlState(key, ladder)
	return nil
}

// SetLayerValue writes one control value at one layer and scope.
func (d *DriftBaselineInheritance) SetLayerValue(layer, scope, key, value string) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	canonicalScope, err := normalizeLayerScope(layer, scope)
	if err != nil {
		return err
	}
	control, exists := d.controls[key]
	if !exists {
		return ErrControlNotFound
	}
	if _, valid := control.Strictness[value]; !valid {
		return ErrInvalidValue
	}

	scopes := d.layerValues[layer]
	if scopes == nil {
		scopes = make(map[string]map[string]string)
		d.layerValues[layer] = scopes
	}
	values := scopes[canonicalScope]
	if values == nil {
		values = make(map[string]string)
		scopes[canonicalScope] = values
	}
	values[key] = value
	return nil
}

// LayerValue reads one control value at one layer and scope.
func (d *DriftBaselineInheritance) LayerValue(layer, scope, key string) (string, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()

	canonicalScope, err := normalizeLayerScope(layer, scope)
	if err != nil {
		return "", false
	}
	values := d.layerValues[layer][canonicalScope]
	value, ok := values[key]
	return value, ok
}

// RegisterAsset binds one asset to its environment and asset class.
func (d *DriftBaselineInheritance) RegisterAsset(assetID, environmentID, classID string) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	if assetID == "" || environmentID == "" || classID == "" {
		return ErrInvalidAsset
	}
	if _, exists := d.assets[assetID]; exists {
		return ErrAssetExists
	}
	if len(d.assets) >= d.cfg.MaxAssets {
		return ErrAssetLimit
	}

	d.assets[assetID] = assetState{
		ID:            assetID,
		EnvironmentID: environmentID,
		ClassID:       classID,
	}
	return nil
}

// Compose derives the effective baseline of one asset.
func (d *DriftBaselineInheritance) Compose(assetID string) (EffectiveBaseline, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.composeLocked(assetID)
}

// EvaluateDrift calculates drift items against the current baseline revision.
func (d *DriftBaselineInheritance) EvaluateDrift(assetID string, observed map[string]string) (DriftReport, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	d.expireExceptionsLocked()
	baseline, err := d.composeLocked(assetID)
	if err != nil {
		return DriftReport{}, err
	}

	controlKeys := make([]string, 0, len(baseline.Values))
	for control := range baseline.Values {
		controlKeys = append(controlKeys, control)
	}
	sort.Strings(controlKeys)

	items := make([]DriftItem, 0, len(controlKeys))
	for _, control := range controlKeys {
		baselineValue := baseline.Values[control]
		observedValue := observed[control]
		if observedValue == baselineValue {
			continue
		}

		item := DriftItem{
			ID:       driftIdentity(assetID, control),
			AssetID:  assetID,
			Control:  control,
			Baseline: baselineValue,
			Observed: observedValue,
			Revision: baseline.ClassRevision,
			State:    DriftActive,
		}
		if exception, effective := d.effectiveExceptionLocked(item.ID, baseline.ClassRevision); effective {
			item.State = DriftExcepted
			item.ExceptionID = exception.ID
		}
		items = append(items, item)
	}

	report := DriftReport{
		AssetID:       assetID,
		ClassID:       baseline.ClassID,
		ClassRevision: baseline.ClassRevision,
		Items:         items,
		Evaluated:     true,
		Stale:         false,
	}
	stored := cloneReport(report)
	d.reports[assetID] = stored
	return cloneReport(stored), nil
}

// GrantException waives one drift item until the absolute logical tick.
func (d *DriftBaselineInheritance) GrantException(driftID string, expiresAt int64) (Exception, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	d.expireExceptionsLocked()
	if expiresAt <= d.tick {
		return Exception{}, ErrExceptionPast
	}

	assetID, itemIndex, report, found := d.findDriftItemLocked(driftID)
	if !found || !report.Evaluated || report.Stale {
		return Exception{}, ErrDriftNotFound
	}
	item := report.Items[itemIndex]
	asset, assetExists := d.assets[assetID]
	if !assetExists || report.AssetID != assetID || report.ClassID != asset.ClassID {
		return Exception{}, ErrDriftNotFound
	}
	currentRevision := d.classRevisions[asset.ClassID]
	if report.ClassRevision != item.Revision || report.ClassRevision != currentRevision {
		return Exception{}, ErrDriftNotFound
	}

	if _, exists := d.effectiveExceptionLocked(driftID, report.ClassRevision); exists {
		return Exception{}, ErrExceptionFound
	}
	if len(d.exceptions) >= d.cfg.MaxExceptions {
		return Exception{}, ErrExceptionLimit
	}

	d.exceptionSeq++
	exception := Exception{
		ID:        fmt.Sprintf("exception-%d", d.exceptionSeq),
		DriftID:   driftID,
		AssetID:   assetID,
		Control:   item.Control,
		ExpiresAt: expiresAt,
		Revision:  report.ClassRevision,
		State:     ExceptionActive,
	}
	d.exceptions[exception.ID] = exception

	report = cloneReport(report)
	report.Items[itemIndex].State = DriftExcepted
	report.Items[itemIndex].ExceptionID = exception.ID
	d.reports[assetID] = report

	return exception, nil
}

// RevokeException withdraws one exception; repeated revokes are idempotent.
func (d *DriftBaselineInheritance) RevokeException(exceptionID string) (Exception, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	exception, exists := d.exceptions[exceptionID]
	if !exists {
		return Exception{}, ErrExceptionMiss
	}
	if exception.State == ExceptionRevoked {
		return exception, nil
	}

	exception.State = ExceptionRevoked
	d.exceptions[exceptionID] = exception

	if report, exists := d.reports[exception.AssetID]; exists {
		report = cloneReport(report)
		updated := false
		for index := range report.Items {
			item := &report.Items[index]
			if item.ID == exception.DriftID && item.ExceptionID == exceptionID {
				item.State = DriftActive
				item.ExceptionID = ""
				updated = true
			}
		}
		if updated {
			d.reports[exception.AssetID] = report
		}
	}

	return exception, nil
}

// ExceptionStatus returns one exception after applying expiry at the current tick.
func (d *DriftBaselineInheritance) ExceptionStatus(exceptionID string) (Exception, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()

	d.expireExceptionsLocked()
	exception, exists := d.exceptions[exceptionID]
	if !exists {
		return Exception{}, false
	}
	return exception, true
}

// RotateBaseline replaces one asset class baseline and invalidates old results.
func (d *DriftBaselineInheritance) RotateBaseline(classID string, values map[string]string) (RotationResult, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	if classID == "" {
		return RotationResult{}, ErrInvalidScope
	}
	replacement, err := validateRotationValues(d.controls, values)
	if err != nil {
		return RotationResult{}, err
	}

	d.expireExceptionsLocked()

	oldRevision := d.classRevisions[classID]
	newRevision := oldRevision + 1
	d.classRevisions[classID] = newRevision

	classScopes := d.layerValues[LayerAssetClass]
	if classScopes == nil {
		classScopes = make(map[string]map[string]string)
		d.layerValues[LayerAssetClass] = classScopes
	}
	classScopes[classID] = replacement

	affectedAssets := make([]string, 0)
	for assetID, asset := range d.assets {
		if asset.ClassID == classID {
			affectedAssets = append(affectedAssets, assetID)
		}
	}
	sort.Strings(affectedAssets)

	invalidatedExceptions := make([]string, 0)
	invalidatedByAsset := make(map[string][]string)
	for exceptionID, exception := range d.exceptions {
		if exception.State != ExceptionActive {
			continue
		}
		asset, exists := d.assets[exception.AssetID]
		if !exists || asset.ClassID != classID {
			continue
		}

		exception.State = ExceptionInvalidated
		d.exceptions[exceptionID] = exception
		invalidatedExceptions = append(invalidatedExceptions, exceptionID)
		invalidatedByAsset[exception.AssetID] = append(invalidatedByAsset[exception.AssetID], exceptionID)
	}
	sort.Strings(invalidatedExceptions)

	for _, assetID := range affectedAssets {
		report, exists := d.reports[assetID]
		if !exists {
			continue
		}
		report = cloneReport(report)
		report.Stale = true

		invalidatedIDs := make(map[string]struct{}, len(invalidatedByAsset[assetID]))
		for _, exceptionID := range invalidatedByAsset[assetID] {
			invalidatedIDs[exceptionID] = struct{}{}
		}
		for index := range report.Items {
			item := &report.Items[index]
			if _, invalidated := invalidatedIDs[item.ExceptionID]; invalidated {
				item.State = DriftActive
				item.ExceptionID = ""
			}
		}
		d.reports[assetID] = report
	}

	return RotationResult{
		ClassID:               classID,
		OldRevision:           oldRevision,
		NewRevision:           newRevision,
		AffectedAssets:        affectedAssets,
		InvalidatedExceptions: invalidatedExceptions,
	}, nil
}

// Report returns the latest drift report of one asset.
func (d *DriftBaselineInheritance) Report(assetID string) (DriftReport, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()

	report, exists := d.reports[assetID]
	if !exists {
		return DriftReport{}, false
	}
	return cloneReport(report), true
}

// Snapshot exports baselines, reports and exceptions.
func (d *DriftBaselineInheritance) Snapshot() ([]byte, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	d.expireExceptionsLocked()

	snapshot := snapshotFile{
		Version:        snapshotVersion,
		Tick:           d.tick,
		Config:         d.cfg,
		Controls:       make([]snapshotControl, 0, len(d.controls)),
		LayerValues:    cloneLayerValues(d.layerValues),
		Assets:         make([]assetState, 0, len(d.assets)),
		ClassRevisions: make(map[string]int64, len(d.classRevisions)),
		Reports:        make(map[string]DriftReport, len(d.reports)),
		Exceptions:     make(map[string]Exception, len(d.exceptions)),
		ExceptionSeq:   d.exceptionSeq,
	}

	controlKeys := make([]string, 0, len(d.controls))
	for key := range d.controls {
		controlKeys = append(controlKeys, key)
	}
	sort.Strings(controlKeys)
	for _, key := range controlKeys {
		control := d.controls[key]
		snapshot.Controls = append(snapshot.Controls, snapshotControl{
			Key:    control.Key,
			Ladder: append([]string(nil), control.Ladder...),
		})
	}

	assetIDs := make([]string, 0, len(d.assets))
	for assetID := range d.assets {
		assetIDs = append(assetIDs, assetID)
	}
	sort.Strings(assetIDs)
	for _, assetID := range assetIDs {
		snapshot.Assets = append(snapshot.Assets, d.assets[assetID])
	}

	for classID, revision := range d.classRevisions {
		snapshot.ClassRevisions[classID] = revision
	}
	for assetID, report := range d.reports {
		snapshot.Reports[assetID] = cloneReport(report)
	}
	for exceptionID, exception := range d.exceptions {
		snapshot.Exceptions[exceptionID] = exception
	}

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, fmt.Errorf("marshal drift snapshot: %w", err)
	}
	return data, nil
}

// Restore loads a snapshot atomically.
func (d *DriftBaselineInheritance) Restore(data []byte) error {
	var snapshot snapshotFile
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}

	restored, err := parseSnapshot(snapshot)
	if err != nil {
		return ErrBadSnapshot
	}

	d.mu.Lock()
	defer d.mu.Unlock()
	d.cfg = restored.cfg
	d.tick = restored.tick
	d.exceptionSeq = restored.exceptionSeq
	d.controls = restored.controls
	d.layerValues = restored.layerValues
	d.assets = restored.assets
	d.classRevisions = restored.classRevisions
	d.reports = restored.reports
	d.exceptions = restored.exceptions
	return nil
}

func normalizeConfig(cfg DriftConfig) DriftConfig {
	if cfg.MaxAssets <= 0 {
		cfg.MaxAssets = defaultMaxAssets
	}
	if cfg.MaxControls <= 0 {
		cfg.MaxControls = defaultMaxControls
	}
	if cfg.MaxExceptions <= 0 {
		cfg.MaxExceptions = defaultMaxExceptions
	}
	return cfg
}

func validLadder(ladder []string) bool {
	if len(ladder) < 2 {
		return false
	}
	seen := make(map[string]struct{}, len(ladder))
	for _, value := range ladder {
		if value == "" {
			return false
		}
		if _, duplicate := seen[value]; duplicate {
			return false
		}
		seen[value] = struct{}{}
	}
	return true
}

func newControlState(key string, ladder []string) *controlState {
	copiedLadder := append([]string(nil), ladder...)
	strictness := make(map[string]int, len(copiedLadder))
	for index, value := range copiedLadder {
		strictness[value] = index
	}
	return &controlState{
		Key:        key,
		Ladder:     copiedLadder,
		Strictness: strictness,
	}
}

func normalizeLayerScope(layer, scope string) (string, error) {
	switch layer {
	case LayerOrg:
		if scope == "" || scope == LayerOrg {
			return LayerOrg, nil
		}
		return "", ErrInvalidScope
	case LayerEnvironment, LayerAssetClass:
		if scope == "" {
			return "", ErrInvalidScope
		}
		return scope, nil
	default:
		return "", ErrInvalidLayer
	}
}

func driftIdentity(assetID, control string) string {
	return assetID + "|" + control
}

func cloneReport(report DriftReport) DriftReport {
	if report.Items == nil {
		report.Items = make([]DriftItem, 0)
	} else {
		report.Items = append([]DriftItem(nil), report.Items...)
	}
	return report
}

func cloneStringMap(values map[string]string) map[string]string {
	cloned := make(map[string]string, len(values))
	for key, value := range values {
		cloned[key] = value
	}
	return cloned
}

func cloneLayerValues(layerValues map[string]map[string]map[string]string) map[string]map[string]map[string]string {
	cloned := make(map[string]map[string]map[string]string, len(layerValues))
	for layer, scopes := range layerValues {
		clonedScopes := make(map[string]map[string]string, len(scopes))
		for scope, values := range scopes {
			clonedScopes[scope] = cloneStringMap(values)
		}
		cloned[layer] = clonedScopes
	}
	return cloned
}

func validateRotationValues(controls map[string]*controlState, values map[string]string) (map[string]string, error) {
	replacement := make(map[string]string, len(values))
	for key, value := range values {
		if key == "" {
			return nil, ErrInvalidControl
		}
		control, exists := controls[key]
		if !exists {
			return nil, ErrControlNotFound
		}
		if _, valid := control.Strictness[value]; !valid {
			return nil, ErrInvalidValue
		}
		replacement[key] = value
	}
	return replacement, nil
}

func (d *DriftBaselineInheritance) composeLocked(assetID string) (EffectiveBaseline, error) {
	asset, exists := d.assets[assetID]
	if !exists {
		return EffectiveBaseline{}, ErrAssetNotFound
	}

	values := make(map[string]string)
	strictness := make(map[string]int)
	locations := []struct {
		layer string
		scope string
	}{
		{LayerOrg, LayerOrg},
		{LayerEnvironment, asset.EnvironmentID},
		{LayerAssetClass, asset.ClassID},
	}

	for _, location := range locations {
		scopeValues := d.layerValues[location.layer][location.scope]
		for controlKey, value := range scopeValues {
			control, exists := d.controls[controlKey]
			if !exists {
				return EffectiveBaseline{}, ErrControlNotFound
			}
			index, valid := control.Strictness[value]
			if !valid {
				return EffectiveBaseline{}, ErrInvalidValue
			}
			currentIndex, present := strictness[controlKey]
			if !present || index > currentIndex {
				values[controlKey] = value
				strictness[controlKey] = index
			}
		}
	}

	return EffectiveBaseline{
		AssetID:       assetID,
		EnvironmentID: asset.EnvironmentID,
		ClassID:       asset.ClassID,
		ClassRevision: d.classRevisions[asset.ClassID],
		Values:        values,
		Strictness:    strictness,
	}, nil
}

func (d *DriftBaselineInheritance) expireExceptionsLocked() {
	for exceptionID, exception := range d.exceptions {
		if exception.State == ExceptionActive && exception.ExpiresAt <= d.tick {
			exception.State = ExceptionExpired
			d.exceptions[exceptionID] = exception
		}
	}
}

func (d *DriftBaselineInheritance) effectiveExceptionLocked(driftID string, revision int64) (Exception, bool) {
	for _, exception := range d.exceptions {
		if exception.DriftID != driftID || exception.State != ExceptionActive {
			continue
		}
		if exception.ExpiresAt <= d.tick || exception.Revision != revision {
			continue
		}
		return exception, true
	}
	return Exception{}, false
}

func (d *DriftBaselineInheritance) findDriftItemLocked(driftID string) (string, int, DriftReport, bool) {
	for assetID, report := range d.reports {
		for index := range report.Items {
			if report.Items[index].ID == driftID {
				return assetID, index, report, true
			}
		}
	}
	return "", 0, DriftReport{}, false
}

func parseSnapshot(snapshot snapshotFile) (*DriftBaselineInheritance, error) {
	if snapshot.Version != snapshotVersion {
		return nil, ErrBadSnapshot
	}

	restored := NewDriftBaselineInheritance(snapshot.Config)
	if snapshot.Tick < 0 || snapshot.ExceptionSeq < 0 {
		return nil, ErrBadSnapshot
	}
	restored.tick = snapshot.Tick
	restored.exceptionSeq = snapshot.ExceptionSeq

	if len(snapshot.Controls) > restored.cfg.MaxControls || len(snapshot.Assets) > restored.cfg.MaxAssets || len(snapshot.Exceptions) > restored.cfg.MaxExceptions {
		return nil, ErrBadSnapshot
	}

	controlKeys := make(map[string]struct{}, len(snapshot.Controls))
	for _, control := range snapshot.Controls {
		if control.Key == "" || !validLadder(control.Ladder) {
			return nil, ErrBadSnapshot
		}
		if _, duplicate := controlKeys[control.Key]; duplicate {
			return nil, ErrBadSnapshot
		}
		controlKeys[control.Key] = struct{}{}
		restored.controls[control.Key] = newControlState(control.Key, control.Ladder)
	}

	for layer, scopes := range snapshot.LayerValues {
		for scope, keyValues := range scopes {
			canonicalScope, err := normalizeLayerScope(layer, scope)
			if err != nil {
				return nil, ErrBadSnapshot
			}
			scopeMap := restored.layerValues[layer][canonicalScope]
			if scopeMap == nil {
				scopeMap = make(map[string]string)
				if restored.layerValues[layer] == nil {
					restored.layerValues[layer] = make(map[string]map[string]string)
				}
				restored.layerValues[layer][canonicalScope] = scopeMap
			}
			for key, value := range keyValues {
				control, exists := restored.controls[key]
				if !exists {
					return nil, ErrBadSnapshot
				}
				if _, valid := control.Strictness[value]; !valid {
					return nil, ErrBadSnapshot
				}
				scopeMap[key] = value
			}
		}
	}

	assetIDs := make(map[string]struct{}, len(snapshot.Assets))
	for _, asset := range snapshot.Assets {
		if asset.ID == "" || asset.EnvironmentID == "" || asset.ClassID == "" {
			return nil, ErrBadSnapshot
		}
		if _, duplicate := assetIDs[asset.ID]; duplicate {
			return nil, ErrBadSnapshot
		}
		assetIDs[asset.ID] = struct{}{}
		restored.assets[asset.ID] = asset
	}

	for classID, revision := range snapshot.ClassRevisions {
		if classID == "" || revision < 0 {
			return nil, ErrBadSnapshot
		}
		restored.classRevisions[classID] = revision
	}

	for assetID, report := range snapshot.Reports {
		if assetID == "" || report.AssetID != assetID || !report.Evaluated {
			return nil, ErrBadSnapshot
		}
		asset, exists := restored.assets[assetID]
		if !exists || report.ClassID != asset.ClassID || report.ClassRevision < 0 {
			return nil, ErrBadSnapshot
		}
		if currentRevision := restored.classRevisions[asset.ClassID]; report.ClassRevision > currentRevision {
			return nil, ErrBadSnapshot
		}
		if !report.Stale && report.ClassRevision != restored.classRevisions[asset.ClassID] {
			return nil, ErrBadSnapshot
		}

		seenControls := make(map[string]struct{}, len(report.Items))
		previousControl := ""
		for index, item := range report.Items {
			if item.AssetID != assetID || item.Control == "" || item.ID != driftIdentity(assetID, item.Control) {
				return nil, ErrBadSnapshot
			}
			if item.Revision != report.ClassRevision {
				return nil, ErrBadSnapshot
			}
			if item.State != DriftActive && item.State != DriftExcepted {
				return nil, ErrBadSnapshot
			}
			if item.State == DriftExcepted && item.ExceptionID == "" {
				return nil, ErrBadSnapshot
			}
			control, exists := restored.controls[item.Control]
			if !exists {
				return nil, ErrBadSnapshot
			}
			if _, valid := control.Strictness[item.Baseline]; !valid {
				return nil, ErrBadSnapshot
			}
			if _, duplicate := seenControls[item.Control]; duplicate {
				return nil, ErrBadSnapshot
			}
			if index > 0 && item.Control <= previousControl {
				return nil, ErrBadSnapshot
			}
			seenControls[item.Control] = struct{}{}
			previousControl = item.Control
		}
		restored.reports[assetID] = cloneReport(report)
	}

	activeDriftExceptions := make(map[string]string)
	for exceptionID, exception := range snapshot.Exceptions {
		if exceptionID == "" || exception.ID != exceptionID {
			return nil, ErrBadSnapshot
		}
		if exception.DriftID == "" || exception.AssetID == "" || exception.Control == "" {
			return nil, ErrBadSnapshot
		}
		asset, exists := restored.assets[exception.AssetID]
		if !exists || exception.DriftID != driftIdentity(exception.AssetID, exception.Control) {
			return nil, ErrBadSnapshot
		}
		_, exists = restored.controls[exception.Control]
		if !exists {
			return nil, ErrBadSnapshot
		}
		if exception.Revision < 0 || exception.Revision > restored.classRevisions[asset.ClassID] {
			return nil, ErrBadSnapshot
		}
		switch exception.State {
		case ExceptionActive:
			if exception.ExpiresAt <= restored.tick || exception.Revision != restored.classRevisions[asset.ClassID] {
				return nil, ErrBadSnapshot
			}
			if existing, duplicate := activeDriftExceptions[exception.DriftID]; duplicate && existing != exceptionID {
				return nil, ErrBadSnapshot
			}
			activeDriftExceptions[exception.DriftID] = exceptionID
		case ExceptionExpired, ExceptionRevoked, ExceptionInvalidated:
		default:
			return nil, ErrBadSnapshot
		}
		restored.exceptions[exceptionID] = exception
	}

	for _, report := range restored.reports {
		for _, item := range report.Items {
			if item.ExceptionID == "" {
				continue
			}
			exception, exists := restored.exceptions[item.ExceptionID]
			if !exists || exception.DriftID != item.ID {
				return nil, ErrBadSnapshot
			}
		}
	}

	return restored, nil
}

package task

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"sync"
)

var (
	ErrInvalidConfig   = errors.New("invalid cascade configuration")
	ErrRatioCoverage   = errors.New("split ratios do not cover the maximum distance")
	ErrCascadeBudget   = errors.New("cascade budget exceeded")
	ErrInvalidBudget   = errors.New("invalid cascade budget")
	ErrNoFrame         = errors.New("no frame has been begun")
	ErrFrameOrder      = errors.New("frame number out of order")
	ErrInvalidCascade  = errors.New("invalid cascade index")
	ErrInvalidReceiver = errors.New("invalid receiver identifier")
	ErrInvalidDepth    = errors.New("invalid view depth")
	ErrInvalidOrigin   = errors.New("invalid light origin")
	ErrBadSnapshot     = errors.New("malformed cascade snapshot")
)

const snapshotSchemaVersion = 1

// Vec2 is one light-space origin on the shadow plane.
type Vec2 struct {
	X float64
	Y float64
}

// CascadeConfig carries the split ratios, projection range and resolution.
type CascadeConfig struct {
	Ratios      []float64
	MaxDistance float64
	Resolution  int
	Budget      int
}

// CascadeRange is one depth interval and its texel size.
type CascadeRange struct {
	Index int
	Near  float64
	Far   float64
	Texel float64
}

// Selection is one receiver's cascade choice for a frame.
type Selection struct {
	ReceiverID string
	Cascade    int
	Depth      float64
	Stable     bool
	Attenuated bool
	Frame      uint64
}

// CascadeTable is the published cascade layout of one frame.
type CascadeTable struct {
	Frame         uint64
	ConfigVersion int
	Ranges        []CascadeRange
}

// SelectionExplanation reports how one receiver's cascade was chosen.
type SelectionExplanation struct {
	ReceiverID   string
	Depth        float64
	Cascade      int
	Boundary     float64
	HalfWidth    float64
	WithinBand   bool
	KeptPrevious bool
	Attenuated   bool
}

type selectionRecord struct {
	Selection   Selection            `json:"selection"`
	Explanation SelectionExplanation `json:"explanation"`
}

type snapshotData struct {
	Config             CascadeConfig              `json:"config"`
	Budget             int                        `json:"budget"`
	Version            int                        `json:"version"`
	HasFrame           bool                       `json:"hasFrame"`
	Frame              uint64                     `json:"frame"`
	FrozenConfig       CascadeConfig              `json:"frozenConfig"`
	FrozenVersion      int                        `json:"frozenVersion"`
	CurrentSelections  map[string]selectionRecord `json:"currentSelections"`
	PreviousSelections map[string]selectionRecord `json:"previousSelections"`
}

type snapshotEnvelope struct {
	Schema   int             `json:"schema"`
	Payload  json.RawMessage `json:"payload"`
	Checksum string          `json:"checksum"`
}

// ShadowCascadeSplitter owns cascade configuration and per-receiver choices.
type ShadowCascadeSplitter struct {
	mu sync.Mutex

	cfg     CascadeConfig
	version int

	frame     uint64
	hasFrame  bool
	frozenCfg CascadeConfig
	frozenVer int
	frozenRng []CascadeRange

	currentSelections  map[string]selectionRecord
	previousSelections map[string]selectionRecord
}

// NewShadowCascadeSplitter builds a splitter with the given configuration.
func NewShadowCascadeSplitter(cfg CascadeConfig) *ShadowCascadeSplitter {
	cfg = cloneConfig(cfg)
	if cfg.Budget <= 0 {
		cfg.Budget = len(cfg.Ratios)
		if cfg.Budget < 1 {
			cfg.Budget = 1
		}
	}
	return &ShadowCascadeSplitter{
		cfg:                cfg,
		version:            1,
		currentSelections:  make(map[string]selectionRecord),
		previousSelections: make(map[string]selectionRecord),
	}
}

// Config returns the active cascade configuration.
func (s *ShadowCascadeSplitter) Config() CascadeConfig {
	s.mu.Lock()
	defer s.mu.Unlock()
	return cloneConfig(s.cfg)
}

// Budget returns the maximum number of cascades.
func (s *ShadowCascadeSplitter) Budget() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg.Budget
}

// Configure replaces the active split configuration.
func (s *ShadowCascadeSplitter) Configure(ratios []float64, maxDistance float64, resolution int) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := validateConfigValues(ratios, maxDistance, resolution); err != nil {
		return err
	}
	if len(ratios) > s.cfg.Budget {
		return ErrCascadeBudget
	}

	s.cfg = CascadeConfig{
		Ratios:      append([]float64(nil), ratios...),
		MaxDistance: maxDistance,
		Resolution:  resolution,
		Budget:      s.cfg.Budget,
	}
	s.version++
	return nil
}

// SetBudget changes the maximum number of cascades.
func (s *ShadowCascadeSplitter) SetBudget(maxCascades int) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if maxCascades <= 0 {
		return ErrInvalidBudget
	}
	minimum := len(s.cfg.Ratios)
	if s.hasFrame && len(s.frozenCfg.Ratios) > minimum {
		minimum = len(s.frozenCfg.Ratios)
	}
	if maxCascades < minimum {
		return ErrCascadeBudget
	}

	s.cfg.Budget = maxCascades
	s.version++
	return nil
}

// BeginFrame freezes the active configuration for one frame.
func (s *ShadowCascadeSplitter) BeginFrame(frame uint64) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if frame == 0 {
		return ErrFrameOrder
	}
	if !s.hasFrame {
		if frame != 1 {
			return ErrFrameOrder
		}
	} else if frame <= s.frame {
		return ErrFrameOrder
	}

	if err := validateConfigValues(s.cfg.Ratios, s.cfg.MaxDistance, s.cfg.Resolution); err != nil {
		return err
	}
	if len(s.cfg.Ratios) > s.cfg.Budget {
		return ErrCascadeBudget
	}
	ranges, err := buildRanges(s.cfg)
	if err != nil {
		return err
	}

	s.frozenCfg = cloneConfig(s.cfg)
	s.frozenVer = s.version
	s.frozenRng = ranges
	s.previousSelections = s.currentSelections
	if s.previousSelections == nil {
		s.previousSelections = make(map[string]selectionRecord)
	}
	s.currentSelections = make(map[string]selectionRecord)
	s.frame = frame
	s.hasFrame = true
	return nil
}

// Split returns the frozen depth intervals of the current frame.
func (s *ShadowCascadeSplitter) Split() ([]CascadeRange, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !s.hasFrame {
		return nil, ErrNoFrame
	}
	return cloneRanges(s.frozenRng), nil
}

// TexelSize returns the texel size of one cascade.
func (s *ShadowCascadeSplitter) TexelSize(cascade int) (float64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !s.hasFrame {
		return 0, ErrNoFrame
	}
	if cascade < 0 || cascade >= len(s.frozenRng) {
		return 0, ErrInvalidCascade
	}
	return s.frozenRng[cascade].Texel, nil
}

// SnapOrigin snaps a light-space origin to the texel grid of one cascade.
func (s *ShadowCascadeSplitter) SnapOrigin(cascade int, origin Vec2) (Vec2, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !s.hasFrame {
		return Vec2{}, ErrNoFrame
	}
	if cascade < 0 || cascade >= len(s.frozenRng) {
		return Vec2{}, ErrInvalidCascade
	}
	if math.IsNaN(origin.X) || math.IsInf(origin.X, 0) ||
		math.IsNaN(origin.Y) || math.IsInf(origin.Y, 0) {
		return Vec2{}, ErrInvalidOrigin
	}

	texel := s.frozenRng[cascade].Texel
	snapped := Vec2{
		X: math.Round(origin.X/texel) * texel,
		Y: math.Round(origin.Y/texel) * texel,
	}
	if snapped.X == 0 {
		snapped.X = 0
	}
	if snapped.Y == 0 {
		snapped.Y = 0
	}
	return snapped, nil
}

// SelectCascade picks one cascade for a receiver at the given view depth.
func (s *ShadowCascadeSplitter) SelectCascade(receiverID string, depth float64) (Selection, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !s.hasFrame {
		return Selection{}, ErrNoFrame
	}
	if strings.TrimSpace(receiverID) == "" {
		return Selection{}, ErrInvalidReceiver
	}
	if depth < 0 || math.IsNaN(depth) || math.IsInf(depth, 0) {
		return Selection{}, ErrInvalidDepth
	}

	if record, ok := s.currentSelections[receiverID]; ok {
		return record.Selection, nil
	}

	selection, explanation := s.chooseLocked(receiverID, depth)
	s.currentSelections[receiverID] = selectionRecord{
		Selection:   selection,
		Explanation: explanation,
	}
	return selection, nil
}

// Publish returns the cascade table of the current frame.
func (s *ShadowCascadeSplitter) Publish() (CascadeTable, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !s.hasFrame {
		return CascadeTable{}, ErrNoFrame
	}
	return CascadeTable{
		Frame:         s.frame,
		ConfigVersion: s.frozenVer,
		Ranges:        cloneRanges(s.frozenRng),
	}, nil
}

// Explain reports the band rule behind one receiver's current choice.
func (s *ShadowCascadeSplitter) Explain(receiverID string) (SelectionExplanation, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	record, ok := s.currentSelections[receiverID]
	if !ok {
		return SelectionExplanation{}, false
	}
	return record.Explanation, true
}

// Snapshot exports configuration, frame state and previous selections.
func (s *ShadowCascadeSplitter) Snapshot() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	data := snapshotData{
		Config:             cloneConfig(s.cfg),
		Budget:             s.cfg.Budget,
		Version:            s.version,
		HasFrame:           s.hasFrame,
		Frame:              s.frame,
		FrozenConfig:       cloneConfig(s.frozenCfg),
		FrozenVersion:      s.frozenVer,
		CurrentSelections:  cloneSelectionMap(s.currentSelections),
		PreviousSelections: cloneSelectionMap(s.previousSelections),
	}
	payload, err := json.Marshal(data)
	if err != nil {
		return nil, ErrBadSnapshot
	}
	sum := sha256.Sum256(payload)
	envelope := snapshotEnvelope{
		Schema:   snapshotSchemaVersion,
		Payload:  payload,
		Checksum: hex.EncodeToString(sum[:]),
	}
	out, err := json.Marshal(envelope)
	if err != nil {
		return nil, ErrBadSnapshot
	}
	return out, nil
}

// Restore loads a snapshot atomically.
func (s *ShadowCascadeSplitter) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return ErrBadSnapshot
	}
	if envelope.Schema != snapshotSchemaVersion || len(envelope.Payload) == 0 {
		return ErrBadSnapshot
	}
	sum := sha256.Sum256(envelope.Payload)
	if !strings.EqualFold(envelope.Checksum, hex.EncodeToString(sum[:])) {
		return ErrBadSnapshot
	}

	var snap snapshotData
	if err := json.Unmarshal(envelope.Payload, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Version < 1 || snap.Budget <= 0 {
		return ErrBadSnapshot
	}
	if err := validateConfigValues(snap.Config.Ratios, snap.Config.MaxDistance, snap.Config.Resolution); err != nil {
		return ErrBadSnapshot
	}
	if len(snap.Config.Ratios) > snap.Budget {
		return ErrBadSnapshot
	}
	snap.Config.Budget = snap.Budget

	var frozenRanges []CascadeRange
	if snap.HasFrame {
		if snap.Frame == 0 || snap.FrozenVersion < 1 {
			return ErrBadSnapshot
		}
		if err := validateConfigValues(snap.FrozenConfig.Ratios, snap.FrozenConfig.MaxDistance, snap.FrozenConfig.Resolution); err != nil {
			return ErrBadSnapshot
		}
		if len(snap.FrozenConfig.Ratios) > snap.FrozenConfig.Budget {
			return ErrBadSnapshot
		}
		var err error
		frozenRanges, err = buildRanges(snap.FrozenConfig)
		if err != nil {
			return ErrBadSnapshot
		}
		if err := validateCurrentSelections(snap.CurrentSelections, snap.Frame, len(frozenRanges)); err != nil {
			return ErrBadSnapshot
		}
		if err := validatePreviousSelections(snap.PreviousSelections, snap.Frame); err != nil {
			return ErrBadSnapshot
		}
	} else {
		if snap.Frame != 0 || len(snap.CurrentSelections) != 0 || len(snap.PreviousSelections) != 0 {
			return ErrBadSnapshot
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.hasFrame {
		if !snap.HasFrame || snap.Frame < s.frame {
			return ErrBadSnapshot
		}
		if snap.Frame == s.frame {
			for id, record := range s.currentSelections {
				incoming, ok := snap.CurrentSelections[id]
				if !ok || incoming.Selection != record.Selection {
					return ErrBadSnapshot
				}
			}
			for id, record := range s.previousSelections {
				incoming, ok := snap.PreviousSelections[id]
				if !ok || incoming.Selection != record.Selection {
					return ErrBadSnapshot
				}
			}
		}
	}

	s.cfg = cloneConfig(snap.Config)
	s.version = snap.Version
	s.hasFrame = snap.HasFrame
	s.frame = snap.Frame
	s.frozenCfg = cloneConfig(snap.FrozenConfig)
	if s.hasFrame {
		s.frozenVer = snap.FrozenVersion
		s.frozenRng = cloneRanges(frozenRanges)
	} else {
		s.frozenCfg = CascadeConfig{}
		s.frozenVer = 0
		s.frozenRng = nil
	}
	s.currentSelections = cloneSelectionMap(snap.CurrentSelections)
	s.previousSelections = cloneSelectionMap(snap.PreviousSelections)
	return nil
}

func (s *ShadowCascadeSplitter) chooseLocked(receiverID string, depth float64) (Selection, SelectionExplanation) {
	ranges := s.frozenRng
	last := len(ranges) - 1

	if depth > s.frozenCfg.MaxDistance {
		selection := Selection{
			ReceiverID: receiverID,
			Cascade:    last,
			Depth:      depth,
			Attenuated: true,
			Frame:      s.frame,
		}
		explanation := SelectionExplanation{
			ReceiverID: receiverID,
			Depth:      depth,
			Cascade:    last,
			Boundary:   s.frozenCfg.MaxDistance,
			Attenuated: true,
		}
		return selection, explanation
	}

	raw := cascadeForDepth(depth, ranges)
	band := findBand(depth, ranges)

	selected := raw
	stable := false
	keptPrevious := false

	previous, hasPrevious := s.previousSelections[receiverID]
	if hasPrevious && (previous.Selection.Cascade < 0 || previous.Selection.Cascade >= len(ranges)) {
		hasPrevious = false
	}

	if band.inside {
		switch {
		case hasPrevious:
			selected = previous.Selection.Cascade
			stable = true
			keptPrevious = true
		case nearlyEqual(depth, band.boundary):
			selected = band.lower
		}
	}

	selection := Selection{
		ReceiverID: receiverID,
		Cascade:    selected,
		Depth:      depth,
		Stable:     stable,
		Frame:      s.frame,
	}
	explanation := SelectionExplanation{
		ReceiverID:   receiverID,
		Depth:        depth,
		Cascade:      selected,
		Boundary:     band.boundary,
		HalfWidth:    band.halfWidth,
		WithinBand:   band.inside,
		KeptPrevious: keptPrevious,
	}
	return selection, explanation
}

type bandResult struct {
	boundary  float64
	halfWidth float64
	lower     int
	inside    bool
	has       bool
}

func findBand(depth float64, ranges []CascadeRange) bandResult {
	if len(ranges) < 2 {
		return bandResult{}
	}

	var nearest bandResult
	nearestDistance := math.Inf(1)
	var inside bandResult
	insideDistance := math.Inf(1)

	for i := 0; i+1 < len(ranges); i++ {
		boundary := ranges[i].Far
		halfWidth := math.Max(ranges[i].Texel, ranges[i+1].Texel)
		distance := math.Abs(depth - boundary)
		candidate := bandResult{
			boundary:  boundary,
			halfWidth: halfWidth,
			lower:     i,
			has:       true,
		}

		if distance < nearestDistance {
			nearest = candidate
			nearestDistance = distance
		}
		if distance <= halfWidth && distance < insideDistance {
			inside = candidate
			inside.inside = true
			insideDistance = distance
		}
	}

	if inside.has {
		return inside
	}
	return nearest
}

func cascadeForDepth(depth float64, ranges []CascadeRange) int {
	for i := 0; i+1 < len(ranges); i++ {
		if depth < ranges[i].Far {
			return i
		}
	}
	return len(ranges) - 1
}

func nearlyEqual(a, b float64) bool {
	scale := math.Max(1, math.Max(math.Abs(a), math.Abs(b)))
	return math.Abs(a-b) <= 1e-12*scale
}

func validateConfigValues(ratios []float64, maxDistance float64, resolution int) error {
	if len(ratios) == 0 {
		return ErrInvalidConfig
	}
	for i, ratio := range ratios {
		if math.IsNaN(ratio) || math.IsInf(ratio, 0) || ratio <= 0 || ratio > 1 {
			return ErrInvalidConfig
		}
		if i > 0 && ratio <= ratios[i-1] {
			return ErrInvalidConfig
		}
	}
	if math.IsNaN(maxDistance) || math.IsInf(maxDistance, 0) || maxDistance <= 0 {
		return ErrInvalidConfig
	}
	if resolution <= 0 {
		return ErrInvalidConfig
	}
	if ratios[len(ratios)-1] != 1 {
		return ErrRatioCoverage
	}
	return nil
}

func buildRanges(cfg CascadeConfig) ([]CascadeRange, error) {
	if err := validateConfigValues(cfg.Ratios, cfg.MaxDistance, cfg.Resolution); err != nil {
		return nil, err
	}

	ranges := make([]CascadeRange, len(cfg.Ratios))
	near := 0.0
	for i, ratio := range cfg.Ratios {
		far := cfg.MaxDistance * ratio
		if i == len(cfg.Ratios)-1 {
			far = cfg.MaxDistance
		}
		span := far - near
		if math.IsNaN(span) || math.IsInf(span, 0) || span < 0 {
			return nil, ErrInvalidConfig
		}
		texel := span / float64(cfg.Resolution)
		if math.IsNaN(texel) || math.IsInf(texel, 0) || texel <= 0 {
			return nil, ErrInvalidConfig
		}
		ranges[i] = CascadeRange{
			Index: i,
			Near:  near,
			Far:   far,
			Texel: texel,
		}
		near = far
	}
	return ranges, nil
}

func cloneConfig(cfg CascadeConfig) CascadeConfig {
	if cfg.Ratios != nil {
		cfg.Ratios = append([]float64(nil), cfg.Ratios...)
	}
	return cfg
}

func cloneRanges(ranges []CascadeRange) []CascadeRange {
	if ranges == nil {
		return nil
	}
	return append([]CascadeRange(nil), ranges...)
}

func cloneSelectionMap(src map[string]selectionRecord) map[string]selectionRecord {
	dst := make(map[string]selectionRecord, len(src))
	for id, record := range src {
		dst[id] = record
	}
	return dst
}

func validateCurrentSelections(records map[string]selectionRecord, frame uint64, cascades int) error {
	for id, record := range records {
		if strings.TrimSpace(id) == "" || record.Selection.ReceiverID != id || record.Explanation.ReceiverID != id {
			return ErrBadSnapshot
		}
		if record.Selection.Frame != frame || record.Selection.Cascade < 0 || record.Selection.Cascade >= cascades {
			return ErrBadSnapshot
		}
		if !validDepth(record.Selection.Depth) || !validDepth(record.Explanation.Depth) {
			return ErrBadSnapshot
		}
	}
	return nil
}

func validatePreviousSelections(records map[string]selectionRecord, frame uint64) error {
	for id, record := range records {
		if strings.TrimSpace(id) == "" || record.Selection.ReceiverID != id || record.Explanation.ReceiverID != id {
			return ErrBadSnapshot
		}
		if record.Selection.Frame >= frame || record.Selection.Cascade < 0 {
			return ErrBadSnapshot
		}
		if !validDepth(record.Selection.Depth) || !validDepth(record.Explanation.Depth) {
			return ErrBadSnapshot
		}
	}
	return nil
}

func validDepth(depth float64) bool {
	return depth >= 0 && !math.IsNaN(depth) && !math.IsInf(depth, 0)
}

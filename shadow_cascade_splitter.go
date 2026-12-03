package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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

// ShadowCascadeSplitter owns cascade configuration and per-receiver choices.
type ShadowCascadeSplitter struct {
	cfg CascadeConfig
	mu  sync.Mutex
}

// NewShadowCascadeSplitter builds a splitter with the given configuration.
func NewShadowCascadeSplitter(cfg CascadeConfig) *ShadowCascadeSplitter {
	return &ShadowCascadeSplitter{cfg: cfg}
}

// Config returns the active cascade configuration.
func (s *ShadowCascadeSplitter) Config() CascadeConfig {
	return s.cfg
}

// Budget returns the maximum number of cascades.
func (s *ShadowCascadeSplitter) Budget() int {
	return 0
}

// Configure replaces the active split configuration.
func (s *ShadowCascadeSplitter) Configure(ratios []float64, maxDistance float64, resolution int) error {
	return errNotImplemented
}

// SetBudget changes the maximum number of cascades.
func (s *ShadowCascadeSplitter) SetBudget(maxCascades int) error {
	return errNotImplemented
}

// BeginFrame freezes the active configuration for one frame.
func (s *ShadowCascadeSplitter) BeginFrame(frame uint64) error {
	return errNotImplemented
}

// Split returns the frozen depth intervals of the current frame.
func (s *ShadowCascadeSplitter) Split() ([]CascadeRange, error) {
	return nil, errNotImplemented
}

// TexelSize returns the texel size of one cascade.
func (s *ShadowCascadeSplitter) TexelSize(cascade int) (float64, error) {
	return 0, errNotImplemented
}

// SnapOrigin snaps a light-space origin to the texel grid of one cascade.
func (s *ShadowCascadeSplitter) SnapOrigin(cascade int, origin Vec2) (Vec2, error) {
	return Vec2{}, errNotImplemented
}

// SelectCascade picks one cascade for a receiver at the given view depth.
func (s *ShadowCascadeSplitter) SelectCascade(receiverID string, depth float64) (Selection, error) {
	return Selection{}, errNotImplemented
}

// Publish returns the cascade table of the current frame.
func (s *ShadowCascadeSplitter) Publish() (CascadeTable, error) {
	return CascadeTable{}, errNotImplemented
}

// Explain reports the band rule behind one receiver's current choice.
func (s *ShadowCascadeSplitter) Explain(receiverID string) (SelectionExplanation, bool) {
	return SelectionExplanation{}, false
}

// Snapshot exports configuration, frame state and previous selections.
func (s *ShadowCascadeSplitter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot atomically.
func (s *ShadowCascadeSplitter) Restore(data []byte) error {
	return errNotImplemented
}

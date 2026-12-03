package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

var (
	ErrInvalidChart   = errors.New("invalid lightmap chart")
	ErrChartExists    = errors.New("lightmap chart already added")
	ErrChartNotFound  = errors.New("lightmap chart not found")
	ErrChartLimit     = errors.New("lightmap chart limit reached")
	ErrInvalidPadding = errors.New("chart padding out of range")
	ErrInvalidGroup   = errors.New("invalid chart group")
	ErrPageLimit      = errors.New("page limit out of range")
	ErrFrameOrder     = errors.New("frame order violation")
	ErrNoPendingPack  = errors.New("no atlas packed for frame")
	ErrBadSnapshot    = errors.New("malformed atlas snapshot")
)

// Validation issue codes.
const (
	IssueOverlap     = "overlap"
	IssuePadding     = "padding_intrusion"
	IssueOutOfBounds = "out_of_bounds"
	IssueSplitGroup  = "group_split"
)

// AtlasConfig carries the fixed page geometry and hard limits.
type AtlasConfig struct {
	PageWidth  int
	PageHeight int
	MaxPages   int
	MaxCharts  int
	MaxPadding int
}

// Chart is one lightmap chart to place into the atlas.
type Chart struct {
	ID      string
	Width   int
	Height  int
	Padding int
	Group   string
}

// Placement is one chart placed on one atlas page.
type Placement struct {
	ChartID string
	Page    int
	X       int
	Y       int
	Width   int
	Height  int
	Padding int
	Rotated bool
}

// AtlasPage is one page of the atlas, owned by a single group.
type AtlasPage struct {
	Index      int
	Group      string
	Placements []Placement
	UsedArea   int
}

// PackResult is one stable atlas for one frame.
type PackResult struct {
	Frame    uint64
	Pages    []AtlasPage
	Rejected []string
}

// ValidationIssue describes one geometry violation found in the atlas.
type ValidationIssue struct {
	ChartID string
	Page    int
	Code    string
	Detail  string
}

// LightmapAtlasPacker owns the chart set, the page geometry and the stable
// per-frame atlas result.
type LightmapAtlasPacker struct {
	cfg AtlasConfig
	mu  sync.Mutex
}

// NewLightmapAtlasPacker builds an empty packer with the given geometry.
func NewLightmapAtlasPacker(cfg AtlasConfig) *LightmapAtlasPacker {
	return &LightmapAtlasPacker{cfg: cfg}
}

// Config returns the geometry the packer was built with.
func (p *LightmapAtlasPacker) Config() AtlasConfig {
	return p.cfg
}

// AddChart adds one chart to the packer.
func (p *LightmapAtlasPacker) AddChart(chart Chart) error {
	return errNotImplemented
}

// RemoveChart removes one chart from the packer.
func (p *LightmapAtlasPacker) RemoveChart(chartID string) error {
	return errNotImplemented
}

// SetGroup changes the group of one chart.
func (p *LightmapAtlasPacker) SetGroup(chartID, group string) error {
	return errNotImplemented
}

// SetPadding changes the border of one chart.
func (p *LightmapAtlasPacker) SetPadding(chartID string, padding int) error {
	return errNotImplemented
}

// SetPageLimit changes how many pages the next atlas may use.
func (p *LightmapAtlasPacker) SetPageLimit(limit int) error {
	return errNotImplemented
}

// Pack builds the atlas for one frame.
func (p *LightmapAtlasPacker) Pack(frame uint64) (PackResult, error) {
	return PackResult{}, errNotImplemented
}

// Publish freezes the atlas packed for the given frame.
func (p *LightmapAtlasPacker) Publish(frame uint64) (PackResult, error) {
	return PackResult{}, errNotImplemented
}

// Validate checks the current atlas for overlap, padding and group issues.
func (p *LightmapAtlasPacker) Validate() []ValidationIssue {
	return nil
}

// ExplainPlacement returns the stable placement of one chart.
func (p *LightmapAtlasPacker) ExplainPlacement(chartID string) (Placement, bool) {
	return Placement{}, false
}

// ChartCount reports how many charts are registered.
func (p *LightmapAtlasPacker) ChartCount() int {
	return 0
}

// Snapshot exports charts, limits and the published atlas.
func (p *LightmapAtlasPacker) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads a snapshot atomically.
func (p *LightmapAtlasPacker) Restore(data []byte) error {
	return errNotImplemented
}

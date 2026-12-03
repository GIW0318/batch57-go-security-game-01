package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
)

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

	charts    map[string]Chart
	pageLimit int
	dirty     bool

	hasPack       bool
	lastPackFrame uint64
	packed        *PackResult
	pending       bool
	published     *PackResult
}

// NewLightmapAtlasPacker builds an empty packer with the given geometry.
func NewLightmapAtlasPacker(cfg AtlasConfig) *LightmapAtlasPacker {
	return &LightmapAtlasPacker{
		cfg:       cfg,
		charts:    make(map[string]Chart),
		pageLimit: cfg.MaxPages,
	}
}

// Config returns the geometry the packer was built with.
func (p *LightmapAtlasPacker) Config() AtlasConfig {
	return p.cfg
}

// AddChart adds one chart to the packer.
func (p *LightmapAtlasPacker) AddChart(chart Chart) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if !p.validChart(chart) {
		return classifyChartError(p, chart)
	}
	if _, exists := p.charts[chart.ID]; exists {
		return ErrChartExists
	}
	if len(p.charts) >= p.cfg.MaxCharts {
		return ErrChartLimit
	}
	p.charts[chart.ID] = chart
	p.dirty = true
	return nil
}

// RemoveChart removes one chart from the packer.
func (p *LightmapAtlasPacker) RemoveChart(chartID string) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if _, exists := p.charts[chartID]; !exists {
		return ErrChartNotFound
	}
	delete(p.charts, chartID)
	p.dirty = true
	return nil
}

// SetGroup changes the group of one chart.
func (p *LightmapAtlasPacker) SetGroup(chartID, group string) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	chart, exists := p.charts[chartID]
	if !exists {
		return ErrChartNotFound
	}
	if strings.TrimSpace(group) == "" {
		return ErrInvalidGroup
	}
	chart.Group = group
	p.charts[chartID] = chart
	p.dirty = true
	return nil
}

// SetPadding changes the border of one chart.
func (p *LightmapAtlasPacker) SetPadding(chartID string, padding int) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	chart, exists := p.charts[chartID]
	if !exists {
		return ErrChartNotFound
	}
	if padding < 0 || padding > p.cfg.MaxPadding {
		return ErrInvalidPadding
	}
	chart.Padding = padding
	p.charts[chartID] = chart
	p.dirty = true
	return nil
}

// SetPageLimit changes how many pages the next atlas may use.
func (p *LightmapAtlasPacker) SetPageLimit(limit int) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if limit < 1 || limit > p.cfg.MaxPages {
		return ErrPageLimit
	}
	p.pageLimit = limit
	p.dirty = true
	return nil
}

// Pack builds the atlas for one frame.
func (p *LightmapAtlasPacker) Pack(frame uint64) (PackResult, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.hasPack && frame <= p.lastPackFrame {
		return PackResult{}, ErrFrameOrder
	}

	result := p.buildLocked(frame)
	p.lastPackFrame = frame
	p.hasPack = true
	p.packed = &result
	p.pending = true
	p.dirty = false
	return clonePackResult(result), nil
}

// Publish freezes the atlas packed for the given frame.
func (p *LightmapAtlasPacker) Publish(frame uint64) (PackResult, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if !p.pending || p.packed == nil {
		if p.published != nil && frame <= p.published.Frame {
			return PackResult{}, ErrFrameOrder
		}
		if p.hasPack && frame < p.lastPackFrame {
			return PackResult{}, ErrFrameOrder
		}
		return PackResult{}, ErrNoPendingPack
	}
	if frame < p.lastPackFrame {
		return PackResult{}, ErrFrameOrder
	}
	if frame != p.lastPackFrame {
		if p.published != nil && frame <= p.published.Frame {
			return PackResult{}, ErrFrameOrder
		}
		return PackResult{}, ErrNoPendingPack
	}
	if p.published != nil && frame <= p.published.Frame {
		return PackResult{}, ErrFrameOrder
	}

	p.published = clonePackResultPtr(p.packed)
	p.pending = false
	return clonePackResult(*p.published), nil
}

// Validate checks the current atlas for overlap, padding and group issues.
func (p *LightmapAtlasPacker) Validate() []ValidationIssue {
	p.mu.Lock()
	defer p.mu.Unlock()

	result := p.activeLocked()
	if result == nil {
		return nil
	}

	issues := make([]ValidationIssue, 0)
	pageGroups := make(map[string][]int)

	for pagePos, page := range result.Pages {
		pageNumber := page.Index
		if pageNumber < 0 {
			pageNumber = pagePos
		}
		pageGroups[page.Group] = append(pageGroups[page.Group], pageNumber)

		for _, placement := range page.Placements {
			left, top, right, bottom := reservedRect(placement)
			if left < 0 || top < 0 || right > p.cfg.PageWidth || bottom > p.cfg.PageHeight {
				issues = append(issues, ValidationIssue{
					ChartID: placement.ChartID,
					Page:    pageNumber,
					Code:    IssueOutOfBounds,
					Detail: fmt.Sprintf(
						"reserved rectangle (%d,%d)-(%d,%d) exceeds page %dx%d",
						left, top, right, bottom, p.cfg.PageWidth, p.cfg.PageHeight,
					),
				})
			}
		}

		for i := 0; i < len(page.Placements); i++ {
			a := page.Placements[i]
			aInner := innerRect(a)
			aReserved := rectFromPlacement(a)
			for j := i + 1; j < len(page.Placements); j++ {
				b := page.Placements[j]
				bInner := innerRect(b)
				bReserved := rectFromPlacement(b)

				if rectsIntersect(aInner, bInner) {
					issues = append(issues,
						ValidationIssue{
							ChartID: a.ChartID,
							Page:    pageNumber,
							Code:    IssueOverlap,
							Detail:  fmt.Sprintf("chart overlaps %q", b.ChartID),
						},
						ValidationIssue{
							ChartID: b.ChartID,
							Page:    pageNumber,
							Code:    IssueOverlap,
							Detail:  fmt.Sprintf("chart overlaps %q", a.ChartID),
						},
					)
					continue
				}

				if rectsIntersect(aReserved, bReserved) {
					issues = append(issues,
						ValidationIssue{
							ChartID: a.ChartID,
							Page:    pageNumber,
							Code:    IssuePadding,
							Detail:  fmt.Sprintf("reserved area overlaps %q padding", b.ChartID),
						},
						ValidationIssue{
							ChartID: b.ChartID,
							Page:    pageNumber,
							Code:    IssuePadding,
							Detail:  fmt.Sprintf("reserved area overlaps %q padding", a.ChartID),
						},
					)
				}
			}
		}
	}

	for group, pages := range pageGroups {
		if len(pages) < 2 {
			continue
		}
		sort.Ints(pages)
		firstPage := pages[0]
		for _, page := range result.Pages {
			pageNumber := page.Index
			if pageNumber < 0 {
				pageNumber = 0
			}
			if page.Group != group || pageNumber == firstPage {
				continue
			}
			for _, placement := range page.Placements {
				issues = append(issues, ValidationIssue{
					ChartID: placement.ChartID,
					Page:    pageNumber,
					Code:    IssueSplitGroup,
					Detail:  fmt.Sprintf("group %q is split across pages %d and %d", group, firstPage, pageNumber),
				})
			}
		}
	}

	sort.Slice(issues, func(i, j int) bool {
		if issues[i].Page != issues[j].Page {
			return issues[i].Page < issues[j].Page
		}
		if issues[i].ChartID != issues[j].ChartID {
			return issues[i].ChartID < issues[j].ChartID
		}
		if issues[i].Code != issues[j].Code {
			return issues[i].Code < issues[j].Code
		}
		return issues[i].Detail < issues[j].Detail
	})
	return issues
}

// ExplainPlacement returns the stable placement of one chart.
func (p *LightmapAtlasPacker) ExplainPlacement(chartID string) (Placement, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()

	result := p.activeLocked()
	if result == nil {
		return Placement{}, false
	}
	for _, page := range result.Pages {
		for _, placement := range page.Placements {
			if placement.ChartID == chartID {
				return placement, true
			}
		}
	}
	return Placement{}, false
}

// ChartCount reports how many charts are registered.
func (p *LightmapAtlasPacker) ChartCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.charts)
}

type atlasSnapshot struct {
	Version       int         `json:"version"`
	Config        AtlasConfig `json:"config"`
	PageLimit     int         `json:"page_limit"`
	Charts        []Chart     `json:"charts"`
	Published     *PackResult `json:"published,omitempty"`
	HasPack       bool        `json:"has_pack"`
	LastPackFrame uint64      `json:"last_pack_frame,omitempty"`
}

const snapshotVersion = 1

// Snapshot exports charts, limits and the published atlas.
func (p *LightmapAtlasPacker) Snapshot() ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	charts := make([]Chart, 0, len(p.charts))
	for _, chart := range p.charts {
		charts = append(charts, chart)
	}
	sort.Slice(charts, func(i, j int) bool {
		return charts[i].ID < charts[j].ID
	})

	snapshot := atlasSnapshot{
		Version:       snapshotVersion,
		Config:        p.cfg,
		PageLimit:     p.pageLimit,
		Charts:        charts,
		Published:     clonePackResultPtr(p.published),
		HasPack:       p.hasPack,
		LastPackFrame: p.lastPackFrame,
	}
	return json.Marshal(snapshot)
}

// Restore loads a snapshot atomically.
func (p *LightmapAtlasPacker) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snapshot atlasSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Version != snapshotVersion || snapshot.Config != p.cfg {
		return ErrBadSnapshot
	}
	if snapshot.PageLimit < 1 || snapshot.PageLimit > p.cfg.MaxPages {
		return ErrBadSnapshot
	}
	if len(snapshot.Charts) > p.cfg.MaxCharts {
		return ErrBadSnapshot
	}

	charts := make(map[string]Chart, len(snapshot.Charts))
	for _, chart := range snapshot.Charts {
		if !p.validStoredChart(chart) {
			return ErrBadSnapshot
		}
		if _, exists := charts[chart.ID]; exists {
			return ErrBadSnapshot
		}
		charts[chart.ID] = chart
	}
	if snapshot.Published != nil && !p.validSnapshotResult(snapshot.Published) {
		return ErrBadSnapshot
	}

	lastPackFrame := snapshot.LastPackFrame
	hasPack := snapshot.HasPack
	if snapshot.Published != nil {
		if !hasPack || lastPackFrame < snapshot.Published.Frame {
			lastPackFrame = snapshot.Published.Frame
		}
		hasPack = true
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	p.charts = charts
	p.pageLimit = snapshot.PageLimit
	p.dirty = false
	p.hasPack = hasPack
	p.lastPackFrame = lastPackFrame
	p.packed = nil
	p.pending = false
	p.published = clonePackResultPtr(snapshot.Published)
	return nil
}

func (p *LightmapAtlasPacker) validChart(chart Chart) bool {
	if !p.validStoredChart(chart) {
		return false
	}
	return p.chartFitsPage(chart)
}

func (p *LightmapAtlasPacker) validStoredChart(chart Chart) bool {
	return strings.TrimSpace(chart.ID) != "" &&
		chart.Width > 0 &&
		chart.Height > 0 &&
		chart.Padding >= 0 &&
		chart.Padding <= p.cfg.MaxPadding &&
		strings.TrimSpace(chart.Group) != ""
}

func classifyChartError(p *LightmapAtlasPacker, chart Chart) error {
	if strings.TrimSpace(chart.ID) == "" || chart.Width <= 0 || chart.Height <= 0 {
		return ErrInvalidChart
	}
	if chart.Padding < 0 || chart.Padding > p.cfg.MaxPadding {
		return ErrInvalidPadding
	}
	if !p.chartFitsPage(chart) {
		return ErrInvalidChart
	}
	if strings.TrimSpace(chart.Group) == "" {
		return ErrInvalidGroup
	}
	return ErrInvalidChart
}

func (p *LightmapAtlasPacker) chartFitsPage(chart Chart) bool {
	unrotatedFits := chart.Width+2*chart.Padding <= p.cfg.PageWidth &&
		chart.Height+2*chart.Padding <= p.cfg.PageHeight
	rotatedFits := chart.Height+2*chart.Padding <= p.cfg.PageWidth &&
		chart.Width+2*chart.Padding <= p.cfg.PageHeight
	return unrotatedFits || rotatedFits
}

func (p *LightmapAtlasPacker) buildLocked(frame uint64) PackResult {
	result := PackResult{
		Frame:    frame,
		Pages:    make([]AtlasPage, 0),
		Rejected: make([]string, 0),
	}

	grouped := make(map[string][]Chart)
	for _, chart := range p.charts {
		grouped[chart.Group] = append(grouped[chart.Group], chart)
	}

	groups := make([]string, 0, len(grouped))
	for group := range grouped {
		groups = append(groups, group)
	}
	sort.Strings(groups)

	for _, group := range groups {
		charts := grouped[group]
		sort.Slice(charts, func(i, j int) bool {
			return charts[i].ID < charts[j].ID
		})

		if len(result.Pages) >= p.pageLimit {
			result.Rejected = append(result.Rejected, group)
			continue
		}

		page, ok := p.packGroup(group, len(result.Pages), charts)
		if !ok {
			result.Rejected = append(result.Rejected, group)
			continue
		}
		result.Pages = append(result.Pages, page)
	}

	return result
}

func (p *LightmapAtlasPacker) packGroup(group string, pageIndex int, charts []Chart) (AtlasPage, bool) {
	page := AtlasPage{
		Index:      pageIndex,
		Group:      group,
		Placements: make([]Placement, 0, len(charts)),
	}

	rowX, rowY, rowHeight := 0, 0, 0
	for _, chart := range charts {
		unrotatedWidth := chart.Width + 2*chart.Padding
		unrotatedHeight := chart.Height + 2*chart.Padding
		rotatedWidth := chart.Height + 2*chart.Padding
		rotatedHeight := chart.Width + 2*chart.Padding

		placed := false
		if rowX+unrotatedWidth <= p.cfg.PageWidth && rowY+unrotatedHeight <= p.cfg.PageHeight {
			page.Placements = append(page.Placements,
				makePlacement(chart, pageIndex, rowX, rowY, false))
			rowX += unrotatedWidth
			rowHeight = maxInt(rowHeight, unrotatedHeight)
			page.UsedArea += unrotatedWidth * unrotatedHeight
			placed = true
		} else if rowX+rotatedWidth <= p.cfg.PageWidth && rowY+rotatedHeight <= p.cfg.PageHeight {
			page.Placements = append(page.Placements,
				makePlacement(chart, pageIndex, rowX, rowY, true))
			rowX += rotatedWidth
			rowHeight = maxInt(rowHeight, rotatedHeight)
			page.UsedArea += rotatedWidth * rotatedHeight
			placed = true
		}
		if placed {
			continue
		}

		rowY += rowHeight
		rowX = 0
		rowHeight = 0
		if unrotatedWidth <= p.cfg.PageWidth && rowY+unrotatedHeight <= p.cfg.PageHeight {
			page.Placements = append(page.Placements,
				makePlacement(chart, pageIndex, 0, rowY, false))
			rowX = unrotatedWidth
			rowHeight = unrotatedHeight
			page.UsedArea += unrotatedWidth * unrotatedHeight
			continue
		}
		if rotatedWidth <= p.cfg.PageWidth && rowY+rotatedHeight <= p.cfg.PageHeight {
			page.Placements = append(page.Placements,
				makePlacement(chart, pageIndex, 0, rowY, true))
			rowX = rotatedWidth
			rowHeight = rotatedHeight
			page.UsedArea += rotatedWidth * rotatedHeight
			continue
		}
		return AtlasPage{}, false
	}
	return page, true
}

func makePlacement(chart Chart, page, x, y int, rotated bool) Placement {
	width, height := chart.Width, chart.Height
	if rotated {
		width, height = chart.Height, chart.Width
	}
	return Placement{
		ChartID: chart.ID,
		Page:    page,
		X:       x + chart.Padding,
		Y:       y + chart.Padding,
		Width:   width,
		Height:  height,
		Padding: chart.Padding,
		Rotated: rotated,
	}
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

type rectangle struct {
	left, top, right, bottom int
}

func innerRect(placement Placement) rectangle {
	return rectangle{
		left:   placement.X,
		top:    placement.Y,
		right:  placement.X + placement.Width,
		bottom: placement.Y + placement.Height,
	}
}

func rectFromPlacement(placement Placement) rectangle {
	left, top, right, bottom := reservedRect(placement)
	return rectangle{left: left, top: top, right: right, bottom: bottom}
}

func reservedRect(placement Placement) (left, top, right, bottom int) {
	left = placement.X - placement.Padding
	top = placement.Y - placement.Padding
	right = placement.X + placement.Width + placement.Padding
	bottom = placement.Y + placement.Height + placement.Padding
	return
}

func rectsIntersect(a, b rectangle) bool {
	return a.left < b.right && b.left < a.right && a.top < b.bottom && b.top < a.bottom
}

func (p *LightmapAtlasPacker) activeLocked() *PackResult {
	if p.published != nil {
		return p.published
	}
	return p.packed
}

func (p *LightmapAtlasPacker) validSnapshotResult(result *PackResult) bool {
	if len(result.Pages) > p.cfg.MaxPages {
		return false
	}
	for i, page := range result.Pages {
		if page.Index != i {
			return false
		}
		for _, placement := range page.Placements {
			if placement.Page != page.Index || strings.TrimSpace(placement.ChartID) == "" {
				return false
			}
		}
	}
	return true
}

func clonePackResultPtr(result *PackResult) *PackResult {
	if result == nil {
		return nil
	}
	cloned := clonePackResult(*result)
	return &cloned
}

func clonePackResult(result PackResult) PackResult {
	cloned := PackResult{
		Frame:    result.Frame,
		Pages:    make([]AtlasPage, len(result.Pages)),
		Rejected: append([]string(nil), result.Rejected...),
	}
	for i, page := range result.Pages {
		cloned.Pages[i] = AtlasPage{
			Index:      page.Index,
			Group:      page.Group,
			Placements: append([]Placement(nil), page.Placements...),
			UsedArea:   page.UsedArea,
		}
	}
	return cloned
}

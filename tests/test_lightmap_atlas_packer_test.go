package task

import (
	"errors"
	"reflect"
	"testing"

	impl "gsb/batch57-go-game-render-14"
)

func newPacker(width, height, maxPages, maxCharts, maxPadding int) *impl.LightmapAtlasPacker {
	return impl.NewLightmapAtlasPacker(impl.AtlasConfig{
		PageWidth:  width,
		PageHeight: height,
		MaxPages:   maxPages,
		MaxCharts:  maxCharts,
		MaxPadding: maxPadding,
	})
}

func addChart(t *testing.T, p *impl.LightmapAtlasPacker, id string, width, height, padding int, group string) {
	t.Helper()
	chart := impl.Chart{ID: id, Width: width, Height: height, Padding: padding, Group: group}
	if err := p.AddChart(chart); err != nil {
		t.Fatalf("AddChart(%+v) failed: %v", chart, err)
	}
}

func findPlacement(t *testing.T, result impl.PackResult, chartID string) impl.Placement {
	t.Helper()
	for _, page := range result.Pages {
		for _, placement := range page.Placements {
			if placement.ChartID == chartID {
				return placement
			}
		}
	}
	t.Fatalf("chart %q not placed; result = %+v", chartID, result)
	return impl.Placement{}
}

func checkWithinPage(t *testing.T, cfg impl.AtlasConfig, placement impl.Placement) {
	t.Helper()
	left := placement.X - placement.Padding
	top := placement.Y - placement.Padding
	right := placement.X + placement.Width + placement.Padding
	bottom := placement.Y + placement.Height + placement.Padding
	if left < 0 || top < 0 || right > cfg.PageWidth || bottom > cfg.PageHeight {
		t.Fatalf("placement %+v reserved rect (%d,%d)-(%d,%d) outside page %dx%d",
			placement, left, top, right, bottom, cfg.PageWidth, cfg.PageHeight)
	}
}

func checkNoReservedOverlap(t *testing.T, placements []impl.Placement) {
	t.Helper()
	for i := 0; i < len(placements); i++ {
		for j := i + 1; j < len(placements); j++ {
			a := placements[i]
			b := placements[j]
			leftA := a.X - a.Padding
			topA := a.Y - a.Padding
			rightA := a.X + a.Width + a.Padding
			bottomA := a.Y + a.Height + a.Padding
			leftB := b.X - b.Padding
			topB := b.Y - b.Padding
			rightB := b.X + b.Width + b.Padding
			bottomB := b.Y + b.Height + b.Padding
			if leftA < rightB && leftB < rightA && topA < bottomB && topB < bottomA {
				t.Fatalf("reserved areas overlap: %+v and %+v", a, b)
			}
		}
	}
}

func TestAddChartValidation(t *testing.T) {
	p := newPacker(16, 16, 4, 3, 4)
	if got := p.Config(); got.PageWidth != 16 || got.MaxCharts != 3 || got.MaxPadding != 4 {
		t.Fatalf("Config() = %+v, want 16x16 max charts 3 max padding 4", got)
	}
	if err := p.AddChart(impl.Chart{ID: "", Width: 4, Height: 4, Group: "g"}); !errors.Is(err, impl.ErrInvalidChart) {
		t.Fatalf("blank id error = %v, want ErrInvalidChart", err)
	}
	if err := p.AddChart(impl.Chart{ID: "a", Width: 0, Height: 4, Group: "g"}); !errors.Is(err, impl.ErrInvalidChart) {
		t.Fatalf("zero width error = %v, want ErrInvalidChart", err)
	}
	if err := p.AddChart(impl.Chart{ID: "a", Width: 17, Height: 17, Group: "g"}); !errors.Is(err, impl.ErrInvalidChart) {
		t.Fatalf("oversized chart error = %v, want ErrInvalidChart", err)
	}
	if err := p.AddChart(impl.Chart{ID: "a", Width: 4, Height: 4, Padding: 5, Group: "g"}); !errors.Is(err, impl.ErrInvalidPadding) {
		t.Fatalf("oversized padding error = %v, want ErrInvalidPadding", err)
	}
	if err := p.AddChart(impl.Chart{ID: "a", Width: 4, Height: 4, Padding: -1, Group: "g"}); !errors.Is(err, impl.ErrInvalidPadding) {
		t.Fatalf("negative padding error = %v, want ErrInvalidPadding", err)
	}
	if err := p.AddChart(impl.Chart{ID: "a", Width: 4, Height: 4, Padding: 1, Group: "  "}); !errors.Is(err, impl.ErrInvalidGroup) {
		t.Fatalf("blank group error = %v, want ErrInvalidGroup", err)
	}
	addChart(t, p, "a", 4, 4, 1, "g")
	if err := p.AddChart(impl.Chart{ID: "a", Width: 4, Height: 4, Padding: 1, Group: "g"}); !errors.Is(err, impl.ErrChartExists) {
		t.Fatalf("duplicate chart error = %v, want ErrChartExists", err)
	}
	addChart(t, p, "b", 4, 4, 1, "g")
	addChart(t, p, "c", 4, 4, 1, "g")
	if err := p.AddChart(impl.Chart{ID: "d", Width: 4, Height: 4, Padding: 1, Group: "g"}); !errors.Is(err, impl.ErrChartLimit) {
		t.Fatalf("chart over limit error = %v, want ErrChartLimit", err)
	}
}

func TestRemoveChartRebuildsAtlas(t *testing.T) {
	p := newPacker(16, 16, 2, 4, 4)
	addChart(t, p, "a", 4, 4, 1, "g")
	addChart(t, p, "b", 4, 4, 1, "g")
	if err := p.RemoveChart("a"); err != nil {
		t.Fatalf("RemoveChart(a) failed: %v", err)
	}
	if got := p.ChartCount(); got != 1 {
		t.Fatalf("ChartCount() = %d, want 1", got)
	}
	if err := p.RemoveChart("a"); !errors.Is(err, impl.ErrChartNotFound) {
		t.Fatalf("second RemoveChart(a) error = %v, want ErrChartNotFound", err)
	}
	result, err := p.Pack(1)
	if err != nil {
		t.Fatalf("Pack(1) failed: %v", err)
	}
	if len(result.Pages) != 1 || len(result.Pages[0].Placements) != 1 {
		t.Fatalf("atlas after removal = %+v, want one page with one placement", result)
	}
	if got := result.Pages[0].Placements[0].ChartID; got != "b" {
		t.Fatalf("remaining chart = %q, want b", got)
	}
}

func TestSetGroupPaddingAndPageLimit(t *testing.T) {
	p := newPacker(16, 16, 4, 4, 4)
	addChart(t, p, "a", 4, 4, 1, "g1")
	addChart(t, p, "b", 4, 4, 1, "g1")
	if err := p.SetGroup("a", ""); !errors.Is(err, impl.ErrInvalidGroup) {
		t.Fatalf("blank group error = %v, want ErrInvalidGroup", err)
	}
	if err := p.SetGroup("missing", "g2"); !errors.Is(err, impl.ErrChartNotFound) {
		t.Fatalf("unknown group chart error = %v, want ErrChartNotFound", err)
	}
	if err := p.SetPadding("missing", 1); !errors.Is(err, impl.ErrChartNotFound) {
		t.Fatalf("unknown padding chart error = %v, want ErrChartNotFound", err)
	}
	if err := p.SetPadding("a", 5); !errors.Is(err, impl.ErrInvalidPadding) {
		t.Fatalf("oversized padding error = %v, want ErrInvalidPadding", err)
	}
	if err := p.SetPageLimit(0); !errors.Is(err, impl.ErrPageLimit) {
		t.Fatalf("zero page limit error = %v, want ErrPageLimit", err)
	}
	if err := p.SetPageLimit(5); !errors.Is(err, impl.ErrPageLimit) {
		t.Fatalf("oversized page limit error = %v, want ErrPageLimit", err)
	}
	if err := p.SetPageLimit(2); err != nil {
		t.Fatalf("SetPageLimit(2) failed: %v", err)
	}
	if err := p.SetGroup("b", "g2"); err != nil {
		t.Fatalf("SetGroup(b, g2) failed: %v", err)
	}
	result, err := p.Pack(1)
	if err != nil {
		t.Fatalf("Pack(1) failed: %v", err)
	}
	if len(result.Pages) != 2 {
		t.Fatalf("pages = %d, want 2", len(result.Pages))
	}
	if result.Pages[0].Group != "g1" || result.Pages[1].Group != "g2" {
		t.Fatalf("page groups = %q, %q; want g1 g2", result.Pages[0].Group, result.Pages[1].Group)
	}
}

func TestPackKeepsPlacementsInsidePages(t *testing.T) {
	p := newPacker(20, 20, 2, 4, 4)
	addChart(t, p, "a", 6, 4, 1, "g")
	addChart(t, p, "b", 4, 4, 2, "g")
	addChart(t, p, "c", 5, 3, 1, "g")
	addChart(t, p, "d", 3, 2, 1, "g")
	result, err := p.Pack(1)
	if err != nil {
		t.Fatalf("Pack(1) failed: %v", err)
	}
	if len(result.Pages) != 1 || len(result.Pages[0].Placements) != 4 {
		t.Fatalf("atlas = %+v, want one page with four placements", result)
	}
	cfg := p.Config()
	for _, placement := range result.Pages[0].Placements {
		checkWithinPage(t, cfg, placement)
	}
	checkNoReservedOverlap(t, result.Pages[0].Placements)
}

func TestSameGroupSharesOnePage(t *testing.T) {
	p := newPacker(20, 20, 4, 4, 4)
	addChart(t, p, "a", 4, 4, 1, "alpha")
	addChart(t, p, "b", 4, 4, 1, "alpha")
	addChart(t, p, "c", 4, 4, 1, "beta")
	result, err := p.Pack(1)
	if err != nil {
		t.Fatalf("Pack(1) failed: %v", err)
	}
	if len(result.Pages) != 2 {
		t.Fatalf("pages = %d, want 2", len(result.Pages))
	}
	pageOfChart := make(map[string]int)
	groupOfPage := make(map[int]string)
	for _, page := range result.Pages {
		groupOfPage[page.Index] = page.Group
		for _, placement := range page.Placements {
			if placement.Page != page.Index {
				t.Fatalf("placement %+v page mismatch", placement)
			}
			pageOfChart[placement.ChartID] = placement.Page
		}
	}
	if pageOfChart["a"] != pageOfChart["b"] {
		t.Fatalf("same group split: a on %d, b on %d", pageOfChart["a"], pageOfChart["b"])
	}
	if groupOfPage[pageOfChart["a"]] != "alpha" || groupOfPage[pageOfChart["c"]] != "beta" {
		t.Fatalf("page groups = %+v, want alpha and beta", groupOfPage)
	}
}

func TestRotationWhenRowWidthIsInsufficient(t *testing.T) {
	p := newPacker(16, 16, 2, 4, 4)
	addChart(t, p, "a", 8, 2, 1, "g")
	addChart(t, p, "b", 5, 2, 1, "g")
	result, err := p.Pack(1)
	if err != nil {
		t.Fatalf("Pack(1) failed: %v", err)
	}
	a := findPlacement(t, result, "a")
	if a.Rotated || a.Width != 8 || a.Height != 2 || a.X != 1 || a.Y != 1 {
		t.Fatalf("placement a = %+v, want unrotated 8x2 at (1,1)", a)
	}
	b := findPlacement(t, result, "b")
	if !b.Rotated || b.Width != 2 || b.Height != 5 {
		t.Fatalf("placement b = %+v, want rotated 2x5", b)
	}
	if b.X != 11 || b.Y != 1 {
		t.Fatalf("rotated placement b at (%d,%d), want (11,1)", b.X, b.Y)
	}
	checkWithinPage(t, p.Config(), b)
	checkNoReservedOverlap(t, result.Pages[0].Placements)
}

func TestPageLimitRejectsOverflowGroup(t *testing.T) {
	p := newPacker(16, 16, 4, 4, 4)
	addChart(t, p, "a", 4, 4, 1, "alpha")
	addChart(t, p, "b", 4, 4, 1, "beta")
	if err := p.SetPageLimit(1); err != nil {
		t.Fatalf("SetPageLimit(1) failed: %v", err)
	}
	result, err := p.Pack(1)
	if err != nil {
		t.Fatalf("Pack(1) failed: %v", err)
	}
	if len(result.Pages) != 1 || result.Pages[0].Group != "alpha" {
		t.Fatalf("pages = %+v, want only alpha", result.Pages)
	}
	if len(result.Rejected) != 1 || result.Rejected[0] != "beta" {
		t.Fatalf("rejected = %v, want [beta]", result.Rejected)
	}
	if _, ok := p.ExplainPlacement("b"); ok {
		t.Fatalf("ExplainPlacement(b) reported a placement for a rejected group")
	}
}

func TestPackIsStableWhenConfigUnchanged(t *testing.T) {
	p := newPacker(20, 20, 2, 4, 4)
	addChart(t, p, "a", 6, 4, 1, "g")
	addChart(t, p, "b", 4, 3, 1, "g")
	first, err := p.Pack(1)
	if err != nil {
		t.Fatalf("Pack(1) failed: %v", err)
	}
	second, err := p.Pack(2)
	if err != nil {
		t.Fatalf("Pack(2) failed: %v", err)
	}
	if first.Frame != 1 || second.Frame != 2 {
		t.Fatalf("frames = %d, %d; want 1, 2", first.Frame, second.Frame)
	}
	if !reflect.DeepEqual(first.Pages, second.Pages) {
		t.Fatalf("packaging moved without a config change:\nfirst %+v\nsecond %+v", first.Pages, second.Pages)
	}
}

func TestPackRejectsNonIncreasingFrames(t *testing.T) {
	p := newPacker(16, 16, 2, 2, 4)
	addChart(t, p, "a", 4, 4, 1, "g")
	if _, err := p.Pack(2); err != nil {
		t.Fatalf("Pack(2) failed: %v", err)
	}
	if _, err := p.Pack(2); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("repeated frame error = %v, want ErrFrameOrder", err)
	}
	if _, err := p.Pack(1); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("older frame error = %v, want ErrFrameOrder", err)
	}
	if _, err := p.Pack(3); err != nil {
		t.Fatalf("Pack(3) failed: %v", err)
	}
}

func TestPublishRequiresMatchingPack(t *testing.T) {
	p := newPacker(16, 16, 2, 2, 4)
	addChart(t, p, "a", 4, 4, 1, "g")
	if _, err := p.Publish(1); !errors.Is(err, impl.ErrNoPendingPack) {
		t.Fatalf("publish before pack error = %v, want ErrNoPendingPack", err)
	}
	if _, err := p.Pack(1); err != nil {
		t.Fatalf("Pack(1) failed: %v", err)
	}
	if _, err := p.Publish(2); !errors.Is(err, impl.ErrNoPendingPack) {
		t.Fatalf("publish at later frame error = %v, want ErrNoPendingPack", err)
	}
	published, err := p.Publish(1)
	if err != nil {
		t.Fatalf("Publish(1) failed: %v", err)
	}
	if len(published.Pages) != 1 || published.Frame != 1 {
		t.Fatalf("published atlas = %+v, want one page at frame 1", published)
	}
	if _, err := p.Publish(1); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("second publish error = %v, want ErrFrameOrder", err)
	}
	if _, ok := p.ExplainPlacement("a"); !ok {
		t.Fatalf("ExplainPlacement(a) lost after publish")
	}
}

func TestExplainPlacementIsStable(t *testing.T) {
	p := newPacker(20, 20, 2, 2, 4)
	addChart(t, p, "a", 6, 4, 1, "g")
	addChart(t, p, "b", 4, 4, 1, "g")
	if _, ok := p.ExplainPlacement("a"); ok {
		t.Fatalf("ExplainPlacement before pack reported a placement")
	}
	if _, err := p.Pack(1); err != nil {
		t.Fatalf("Pack(1) failed: %v", err)
	}
	placement, ok := p.ExplainPlacement("a")
	if !ok {
		t.Fatalf("ExplainPlacement(a) not found after pack")
	}
	if placement.Page != 0 || placement.Width != 6 || placement.Height != 4 || placement.X != 1 || placement.Y != 1 {
		t.Fatalf("placement a = %+v, want page 0 6x4 at (1,1)", placement)
	}
	again, ok := p.ExplainPlacement("a")
	if !ok || !reflect.DeepEqual(placement, again) {
		t.Fatalf("ExplainPlacement changed between calls: %+v %+v", placement, again)
	}
	if _, ok := p.ExplainPlacement("missing"); ok {
		t.Fatalf("ExplainPlacement(missing) reported a placement")
	}
}

func TestValidateReportsCleanAtlas(t *testing.T) {
	p := newPacker(20, 20, 2, 3, 4)
	addChart(t, p, "a", 5, 4, 1, "g")
	addChart(t, p, "b", 4, 4, 2, "g")
	addChart(t, p, "c", 3, 3, 1, "g")
	result, err := p.Pack(1)
	if err != nil {
		t.Fatalf("Pack(1) failed: %v", err)
	}
	if len(result.Pages) != 1 || len(result.Pages[0].Placements) != 3 {
		t.Fatalf("atlas = %+v, want three placements on one page", result)
	}
	if issues := p.Validate(); len(issues) != 0 {
		t.Fatalf("Validate() = %+v, want no issues", issues)
	}
}

func TestSnapshotRestoreKeepsPublishedAtlas(t *testing.T) {
	p := newPacker(20, 20, 2, 4, 4)
	addChart(t, p, "a", 6, 4, 1, "g")
	addChart(t, p, "b", 5, 3, 2, "g")
	if _, err := p.Pack(1); err != nil {
		t.Fatalf("Pack(1) failed: %v", err)
	}
	if _, err := p.Publish(1); err != nil {
		t.Fatalf("Publish(1) failed: %v", err)
	}
	before, ok := p.ExplainPlacement("a")
	if !ok {
		t.Fatalf("ExplainPlacement(a) not found before snapshot")
	}
	data, err := p.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newPacker(20, 20, 2, 4, 4)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.ChartCount(); got != 2 {
		t.Fatalf("restored ChartCount() = %d, want 2", got)
	}
	after, ok := restored.ExplainPlacement("a")
	if !ok || !reflect.DeepEqual(before, after) {
		t.Fatalf("restored placement = %+v, %v; want %+v", after, ok, before)
	}
	next, err := restored.Pack(2)
	if err != nil {
		t.Fatalf("Pack(2) after restore failed: %v", err)
	}
	if len(next.Pages) != 1 || len(next.Pages[0].Placements) != 2 {
		t.Fatalf("atlas after restore = %+v, want two placements", next)
	}
}

func TestBadSnapshotLeavesAtlasUntouched(t *testing.T) {
	p := newPacker(20, 20, 2, 2, 4)
	addChart(t, p, "a", 6, 4, 1, "g")
	if _, err := p.Pack(1); err != nil {
		t.Fatalf("Pack(1) failed: %v", err)
	}
	before, ok := p.ExplainPlacement("a")
	if !ok {
		t.Fatalf("ExplainPlacement(a) not found before bad restore")
	}
	if err := p.Restore([]byte("{")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot error = %v, want ErrBadSnapshot", err)
	}
	if err := p.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil snapshot error = %v, want ErrBadSnapshot", err)
	}
	after, ok := p.ExplainPlacement("a")
	if !ok || !reflect.DeepEqual(before, after) {
		t.Fatalf("placement changed by bad restore: before %+v after %+v", before, after)
	}
	if got := p.ChartCount(); got != 1 {
		t.Fatalf("ChartCount() after bad restore = %d, want 1", got)
	}
}

func TestChartIDOrderDrivesPlacementOrder(t *testing.T) {
	p := newPacker(24, 24, 2, 5, 4)
	addChart(t, p, "chart-c", 4, 4, 1, "g")
	addChart(t, p, "chart-a", 4, 4, 1, "g")
	addChart(t, p, "chart-b", 4, 4, 1, "g")
	result, err := p.Pack(1)
	if err != nil {
		t.Fatalf("Pack(1) failed: %v", err)
	}
	placements := result.Pages[0].Placements
	got := []string{placements[0].ChartID, placements[1].ChartID, placements[2].ChartID}
	want := []string{"chart-a", "chart-b", "chart-c"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("placement order = %v, want %v", got, want)
		}
	}
	for i := 1; i < len(placements); i++ {
		if placements[i].X < placements[i-1].X {
			t.Fatalf("placement x decreased at %d: %+v", i, placements)
		}
	}
}

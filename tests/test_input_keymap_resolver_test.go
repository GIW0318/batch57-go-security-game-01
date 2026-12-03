package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-other-01"
)

var keymapConfig = impl.KeymapConfig{MaxBindings: 32, MaxPresetEntries: 8}

func newResolver(t *testing.T) *impl.InputKeymapResolver {
	t.Helper()
	return impl.NewInputKeymapResolver(keymapConfig)
}

func mustMap(t *testing.T, r *impl.InputKeymapResolver, id, action, scope string, keys []string, priority int) impl.Binding {
	t.Helper()
	b, err := r.MapAction(id, action, scope, keys, priority)
	if err != nil {
		t.Fatalf("MapAction(%q, %q, %q, %v, %d) failed: %v", id, action, scope, keys, priority, err)
	}
	return b
}

func mustResolve(t *testing.T, r *impl.InputKeymapResolver, scope string, keys []string) impl.Resolution {
	t.Helper()
	res, err := r.Resolve(scope, keys)
	if err != nil {
		t.Fatalf("Resolve(%q, %v) failed: %v", scope, keys, err)
	}
	return res
}

func mustBinding(t *testing.T, r *impl.InputKeymapResolver, id string) impl.Binding {
	t.Helper()
	b, ok := r.Binding(id)
	if !ok {
		t.Fatalf("Binding(%q) not found", id)
	}
	return b
}

func TestMapActionValidation(t *testing.T) {
	r := newResolver(t)
	if _, err := r.MapAction("", "jump", "keyboard", []string{"space"}, 1); !errors.Is(err, impl.ErrInvalidBinding) {
		t.Fatalf("blank binding id error = %v, want ErrInvalidBinding", err)
	}
	if _, err := r.MapAction("b-1", " ", "keyboard", []string{"space"}, 1); !errors.Is(err, impl.ErrInvalidBinding) {
		t.Fatalf("blank action error = %v, want ErrInvalidBinding", err)
	}
	if _, err := r.MapAction("b-1", "jump", " ", []string{"space"}, 1); !errors.Is(err, impl.ErrInvalidBinding) {
		t.Fatalf("blank scope error = %v, want ErrInvalidBinding", err)
	}
	if _, err := r.MapAction("b-1", "jump", "keyboard", nil, 1); !errors.Is(err, impl.ErrInvalidChord) {
		t.Fatalf("empty chord error = %v, want ErrInvalidChord", err)
	}
	if _, err := r.MapAction("b-1", "jump", "keyboard", []string{"a+b"}, 1); !errors.Is(err, impl.ErrInvalidChord) {
		t.Fatalf("key with separator error = %v, want ErrInvalidChord", err)
	}
	if _, err := r.MapAction("b-1", "jump", "keyboard", []string{"space"}, -1); !errors.Is(err, impl.ErrInvalidBinding) {
		t.Fatalf("negative priority error = %v, want ErrInvalidBinding", err)
	}
	b := mustMap(t, r, "b-1", "jump", "keyboard", []string{"Space"}, 1)
	if b.State != impl.BindingEffective || b.Ordinal != 1 || b.Action != "jump" || b.Scope != "keyboard" {
		t.Fatalf("binding = %+v, want effective ordinal 1", b)
	}
	if _, err := r.MapAction("b-1", "dash", "keyboard", []string{"k"}, 1); !errors.Is(err, impl.ErrBindingExists) {
		t.Fatalf("duplicate binding error = %v, want ErrBindingExists", err)
	}
	limited := impl.NewInputKeymapResolver(impl.KeymapConfig{MaxBindings: 4, MaxPresetEntries: 4})
	mustMap(t, limited, "l-1", "a1", "keyboard", []string{"1"}, 1)
	mustMap(t, limited, "l-2", "a2", "keyboard", []string{"2"}, 1)
	mustMap(t, limited, "l-3", "a3", "keyboard", []string{"3"}, 1)
	mustMap(t, limited, "l-4", "a4", "keyboard", []string{"4"}, 1)
	if _, err := limited.MapAction("l-5", "a5", "keyboard", []string{"5"}, 1); !errors.Is(err, impl.ErrBindingLimit) {
		t.Fatalf("binding limit error = %v, want ErrBindingLimit", err)
	}
}

func TestNormalizeChordIsOrderIndependent(t *testing.T) {
	r := newResolver(t)
	one, err := r.NormalizeChord([]string{"Shift", "ctrl", "A"})
	if err != nil {
		t.Fatalf("NormalizeChord failed: %v", err)
	}
	two, err := r.NormalizeChord([]string{"a", "CTRL", "shift"})
	if err != nil {
		t.Fatalf("NormalizeChord failed: %v", err)
	}
	if one != "ctrl+shift+a" || two != one {
		t.Fatalf("normalized chords = %q and %q, want ctrl+shift+a", one, two)
	}
	deduped, err := r.NormalizeChord([]string{"ctrl", "ctrl", "a"})
	if err != nil {
		t.Fatalf("NormalizeChord failed: %v", err)
	}
	if deduped != "ctrl+a" {
		t.Fatalf("deduped chord = %q, want ctrl+a", deduped)
	}
	if _, err := r.NormalizeChord(nil); !errors.Is(err, impl.ErrInvalidChord) {
		t.Fatalf("empty chord error = %v, want ErrInvalidChord", err)
	}
	if _, err := r.NormalizeChord([]string{"  "}); !errors.Is(err, impl.ErrInvalidChord) {
		t.Fatalf("blank key error = %v, want ErrInvalidChord", err)
	}
	if _, err := r.NormalizeChord([]string{"a+b"}); !errors.Is(err, impl.ErrInvalidChord) {
		t.Fatalf("key with separator error = %v, want ErrInvalidChord", err)
	}
}

func TestResolveOrderInsensitiveLookup(t *testing.T) {
	r := newResolver(t)
	mustMap(t, r, "b-1", "dash", "keyboard", []string{"k", "shift", "ctrl"}, 3)
	res := mustResolve(t, r, "keyboard", []string{"CTRL", "k", "Shift"})
	if !res.Found || res.Action != "dash" || res.BindingID != "b-1" || res.Chord != "ctrl+shift+k" {
		t.Fatalf("resolution = %+v, want dash on ctrl+shift+k", res)
	}
	other := mustResolve(t, r, "gamepad", []string{"ctrl", "shift", "k"})
	if other.Found || other.BindingID != "" {
		t.Fatalf("resolution in other scope = %+v, want not found", other)
	}
	if _, err := r.Resolve("keyboard", nil); !errors.Is(err, impl.ErrInvalidChord) {
		t.Fatalf("empty lookup error = %v, want ErrInvalidChord", err)
	}
}

func TestPriorityResolvesConflict(t *testing.T) {
	r := newResolver(t)
	mustMap(t, r, "b-low", "dash", "keyboard", []string{"j", "ctrl"}, 5)
	mustMap(t, r, "b-high", "dash", "keyboard", []string{"ctrl", "j"}, 9)
	low := mustBinding(t, r, "b-low")
	high := mustBinding(t, r, "b-high")
	if low.State != impl.BindingSuppressed || high.State != impl.BindingEffective {
		t.Fatalf("states = %s/%s, want suppressed/effective", low.State, high.State)
	}
	res := mustResolve(t, r, "keyboard", []string{"j", "ctrl"})
	if !res.Found || res.BindingID != "b-high" || res.Action != "dash" {
		t.Fatalf("resolution = %+v, want the high priority binding", res)
	}
	list := r.Bindings("keyboard")
	if len(list) != 2 || list[0].ID != "b-low" || list[1].ID != "b-high" {
		t.Fatalf("bindings = %+v, want both in ordinal order", list)
	}
	explain, err := r.Explain("b-low")
	if err != nil {
		t.Fatalf("Explain failed: %v", err)
	}
	if explain.State != impl.BindingSuppressed || explain.ConflictWith != "b-high" || explain.Chord != "ctrl+j" {
		t.Fatalf("explanation = %+v, want suppressed by b-high on ctrl+j", explain)
	}
}

func TestEqualPriorityFallsBackToOrdinal(t *testing.T) {
	r := newResolver(t)
	first := mustMap(t, r, "b-first", "fire", "keyboard", []string{"f"}, 2)
	second := mustMap(t, r, "b-second", "altfire", "keyboard", []string{"f"}, 2)
	if first.Ordinal != 1 || second.Ordinal != 2 {
		t.Fatalf("ordinals = %d/%d, want 1/2", first.Ordinal, second.Ordinal)
	}
	if mustBinding(t, r, "b-first").State != impl.BindingSuppressed {
		t.Fatalf("first binding state = %s, want suppressed", mustBinding(t, r, "b-first").State)
	}
	if mustBinding(t, r, "b-second").State != impl.BindingEffective {
		t.Fatalf("second binding state = %s, want effective", mustBinding(t, r, "b-second").State)
	}
	res := mustResolve(t, r, "keyboard", []string{"f"})
	if res.BindingID != "b-second" || res.Action != "altfire" {
		t.Fatalf("resolution = %+v, want the later binding", res)
	}
}

func TestReservedChordIsRejected(t *testing.T) {
	r := newResolver(t)
	reserved, err := r.SetReserved([]string{"delete", "alt", "ctrl"})
	if err != nil {
		t.Fatalf("SetReserved failed: %v", err)
	}
	if len(reserved) != 1 || reserved[0] != "ctrl+alt+delete" {
		t.Fatalf("reserved = %v, want [ctrl+alt+delete]", reserved)
	}
	if got := r.Reserved(); len(got) != 1 || got[0] != "ctrl+alt+delete" {
		t.Fatalf("Reserved() = %v, want [ctrl+alt+delete]", got)
	}
	if _, err := r.MapAction("b-bad", "reboot", "keyboard", []string{"ctrl", "alt", "delete"}, 1); !errors.Is(err, impl.ErrReservedChord) {
		t.Fatalf("reserved map error = %v, want ErrReservedChord", err)
	}
	mustMap(t, r, "b-ok", "jump", "keyboard", []string{"space"}, 1)
	if _, err := r.SetChord("b-ok", []string{"ctrl", "alt", "delete"}); !errors.Is(err, impl.ErrReservedChord) {
		t.Fatalf("reserved rebind error = %v, want ErrReservedChord", err)
	}
	res := mustResolve(t, r, "keyboard", []string{"space"})
	if !res.Found || res.BindingID != "b-ok" {
		t.Fatalf("resolution after rejected rebind = %+v, want original chord", res)
	}
	if _, err := r.SetReserved(nil); !errors.Is(err, impl.ErrInvalidChord) {
		t.Fatalf("empty reserved error = %v, want ErrInvalidChord", err)
	}
}

func TestSetChordMovesBinding(t *testing.T) {
	r := newResolver(t)
	mustMap(t, r, "b-1", "jump", "keyboard", []string{"ctrl", "a"}, 1)
	if _, err := r.SetChord("b-1", []string{"b", "ctrl"}); err != nil {
		t.Fatalf("SetChord failed: %v", err)
	}
	old := mustResolve(t, r, "keyboard", []string{"ctrl", "a"})
	if old.Found {
		t.Fatalf("old chord resolution = %+v, want not found", old)
	}
	moved := mustResolve(t, r, "keyboard", []string{"ctrl", "b"})
	if !moved.Found || moved.BindingID != "b-1" || moved.Action != "jump" {
		t.Fatalf("new chord resolution = %+v, want b-1 on ctrl+b", moved)
	}
	if got := mustBinding(t, r, "b-1").Ordinal; got != 1 {
		t.Fatalf("ordinal after rebind = %d, want 1", got)
	}
	if _, err := r.SetChord("b-missing", []string{"ctrl", "c"}); !errors.Is(err, impl.ErrBindingNotFound) {
		t.Fatalf("rebind missing error = %v, want ErrBindingNotFound", err)
	}
}

func TestRemoveChordRestoresPeer(t *testing.T) {
	r := newResolver(t)
	mustMap(t, r, "b-low", "dash", "keyboard", []string{"ctrl", "j"}, 1)
	mustMap(t, r, "b-high", "fire", "keyboard", []string{"ctrl", "j"}, 4)
	if mustBinding(t, r, "b-high").State != impl.BindingEffective {
		t.Fatalf("winner state = %s, want effective", mustBinding(t, r, "b-high").State)
	}
	removed, err := r.RemoveChord("b-high")
	if err != nil {
		t.Fatalf("RemoveChord failed: %v", err)
	}
	if removed.State != impl.BindingUnbound || len(removed.Keys) != 0 {
		t.Fatalf("removed binding = %+v, want unbound without keys", removed)
	}
	res := mustResolve(t, r, "keyboard", []string{"ctrl", "j"})
	if !res.Found || res.BindingID != "b-low" || res.Action != "dash" {
		t.Fatalf("resolution after removal = %+v, want the suppressed peer to win", res)
	}
	explain, err := r.Explain("b-low")
	if err != nil {
		t.Fatalf("Explain failed: %v", err)
	}
	if explain.State != impl.BindingEffective || explain.ConflictWith != "" {
		t.Fatalf("explanation = %+v, want effective without conflict", explain)
	}
}

func TestSameChordDifferentScopes(t *testing.T) {
	r := newResolver(t)
	mustMap(t, r, "b-key", "fire", "keyboard", []string{"ctrl", "1"}, 1)
	mustMap(t, r, "b-pad", "boost", "gamepad", []string{"ctrl", "1"}, 1)
	if mustBinding(t, r, "b-key").State != impl.BindingEffective || mustBinding(t, r, "b-pad").State != impl.BindingEffective {
		t.Fatalf("states = %s/%s, want both effective", mustBinding(t, r, "b-key").State, mustBinding(t, r, "b-pad").State)
	}
	key := mustResolve(t, r, "keyboard", []string{"ctrl", "1"})
	pad := mustResolve(t, r, "gamepad", []string{"ctrl", "1"})
	if key.Action != "fire" || pad.Action != "boost" {
		t.Fatalf("actions = %q/%q, want fire/boost", key.Action, pad.Action)
	}
	if _, err := r.DisableScope("keyboard"); err != nil {
		t.Fatalf("DisableScope failed: %v", err)
	}
	if got := mustResolve(t, r, "keyboard", []string{"ctrl", "1"}); got.Found {
		t.Fatalf("keyboard resolution = %+v, want not found after disable", got)
	}
	still := mustResolve(t, r, "gamepad", []string{"ctrl", "1"})
	if !still.Found || still.Action != "boost" {
		t.Fatalf("gamepad resolution = %+v, want unaffected", still)
	}
}

func TestDisableAndEnableScope(t *testing.T) {
	r := newResolver(t)
	mustMap(t, r, "b-1", "jump", "keyboard", []string{"space"}, 1)
	mustMap(t, r, "b-2", "dash", "keyboard", []string{"shift"}, 3)
	mustMap(t, r, "b-3", "boost", "gamepad", []string{"g"}, 1)
	disabled, err := r.DisableScope("keyboard")
	if err != nil {
		t.Fatalf("DisableScope failed: %v", err)
	}
	if disabled != 2 {
		t.Fatalf("disabled count = %d, want 2", disabled)
	}
	if got := mustResolve(t, r, "keyboard", []string{"space"}); got.Found {
		t.Fatalf("resolution after disable = %+v, want not found", got)
	}
	if got := mustResolve(t, r, "gamepad", []string{"g"}); !got.Found {
		t.Fatalf("gamepad resolution = %+v, want still found", got)
	}
	enabled, err := r.EnableScope("keyboard")
	if err != nil {
		t.Fatalf("EnableScope failed: %v", err)
	}
	if enabled != 2 {
		t.Fatalf("enabled count = %d, want 2", enabled)
	}
	if got := mustResolve(t, r, "keyboard", []string{"space"}); !got.Found || got.BindingID != "b-1" {
		t.Fatalf("resolution after enable = %+v, want b-1", got)
	}
	if _, err := r.DisableScope("unknown"); !errors.Is(err, impl.ErrScopeNotFound) {
		t.Fatalf("unknown scope error = %v, want ErrScopeNotFound", err)
	}
	if _, err := r.EnableScope("unknown"); !errors.Is(err, impl.ErrScopeNotFound) {
		t.Fatalf("unknown scope enable error = %v, want ErrScopeNotFound", err)
	}
}

func TestApplyPresetReplacesTable(t *testing.T) {
	r := newResolver(t)
	mustMap(t, r, "old-jump", "jump", "keyboard", []string{"space"}, 1)
	preset, err := r.ApplyPreset("p-1", []impl.BindingSpec{
		{ID: "p-dash", Action: "dash", Scope: "keyboard", Keys: []string{"shift", "ctrl", "k"}, Priority: 1},
		{ID: "p-fire", Action: "fire", Scope: "keyboard", Keys: []string{"f"}, Priority: 5},
		{ID: "p-boost", Action: "boost", Scope: "gamepad", Keys: []string{"g"}, Priority: 2},
	})
	if err != nil {
		t.Fatalf("ApplyPreset failed: %v", err)
	}
	if !preset.Applied || preset.Size != 3 || preset.ID != "p-1" {
		t.Fatalf("preset = %+v, want applied p-1 with 3 entries", preset)
	}
	if _, ok := r.Binding("old-jump"); ok {
		t.Fatal("old binding survived preset application")
	}
	if got := mustResolve(t, r, "keyboard", []string{"space"}); got.Found {
		t.Fatalf("old chord resolution = %+v, want not found", got)
	}
	fire := mustResolve(t, r, "keyboard", []string{"f"})
	if !fire.Found || fire.BindingID != "p-fire" || fire.Action != "fire" {
		t.Fatalf("preset resolution = %+v, want p-fire", fire)
	}
	list := r.Bindings("keyboard")
	if len(list) != 2 || list[0].Ordinal != 1 || list[1].Ordinal != 2 {
		t.Fatalf("preset bindings = %+v, want two entries with ordinals 1 and 2", list)
	}
}

func TestApplyPresetIsAtomic(t *testing.T) {
	r := newResolver(t)
	mustMap(t, r, "keep-1", "jump", "keyboard", []string{"space"}, 2)
	mustMap(t, r, "keep-2", "dash", "keyboard", []string{"shift"}, 1)
	if _, err := r.SetReserved([]string{"ctrl", "alt", "delete"}); err != nil {
		t.Fatalf("SetReserved failed: %v", err)
	}
	cases := [][]impl.BindingSpec{
		{
			{ID: "bad-reserved", Action: "reboot", Scope: "keyboard", Keys: []string{"ctrl", "alt", "delete"}, Priority: 1},
		},
		{
			{ID: "dup", Action: "one", Scope: "keyboard", Keys: []string{"1"}, Priority: 1},
			{ID: "dup", Action: "two", Scope: "keyboard", Keys: []string{"2"}, Priority: 1},
		},
		{
			{ID: "blank-action", Action: " ", Scope: "keyboard", Keys: []string{"3"}, Priority: 1},
		},
	}
	for _, specs := range cases {
		if _, err := r.ApplyPreset("p-bad", specs); !errors.Is(err, impl.ErrInvalidPreset) {
			t.Fatalf("invalid preset error = %v, want ErrInvalidPreset for %+v", err, specs)
		}
	}
	if got := mustResolve(t, r, "keyboard", []string{"space"}); !got.Found || got.BindingID != "keep-1" {
		t.Fatalf("resolution after rejected presets = %+v, want keep-1 intact", got)
	}
	if got := len(r.Bindings("keyboard")); got != 2 {
		t.Fatalf("binding count after rejected presets = %d, want 2", got)
	}
	if got := mustBinding(t, r, "keep-2").Ordinal; got != 2 {
		t.Fatalf("ordinal after rejected presets = %d, want 2", got)
	}
}

func TestExplainEffectiveBinding(t *testing.T) {
	r := newResolver(t)
	mustMap(t, r, "b-1", "jump", "keyboard", []string{"ctrl", "space"}, 4)
	explain, err := r.Explain("b-1")
	if err != nil {
		t.Fatalf("Explain failed: %v", err)
	}
	if explain.BindingID != "b-1" || explain.Action != "jump" || explain.Scope != "keyboard" || explain.Chord != "ctrl+space" {
		t.Fatalf("explanation = %+v, want b-1 jump keyboard ctrl+space", explain)
	}
	if explain.State != impl.BindingEffective || explain.ConflictWith != "" {
		t.Fatalf("explanation state = %+v, want effective without conflict", explain)
	}
	if _, err := r.Explain("b-missing"); !errors.Is(err, impl.ErrBindingNotFound) {
		t.Fatalf("missing explain error = %v, want ErrBindingNotFound", err)
	}
}

func TestSnapshotRestoreAndMalformedPayload(t *testing.T) {
	r := newResolver(t)
	mustMap(t, r, "b-low", "dash", "keyboard", []string{"ctrl", "j"}, 1)
	mustMap(t, r, "b-high", "fire", "keyboard", []string{"ctrl", "j"}, 6)
	mustMap(t, r, "b-pad", "boost", "gamepad", []string{"ctrl", "j"}, 2)
	if _, err := r.SetReserved([]string{"ctrl", "alt", "delete"}); err != nil {
		t.Fatalf("SetReserved failed: %v", err)
	}
	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}
	if _, err := r.RemoveChord("b-high"); err != nil {
		t.Fatalf("RemoveChord failed: %v", err)
	}
	if _, err := r.DisableScope("gamepad"); err != nil {
		t.Fatalf("DisableScope failed: %v", err)
	}
	if err := r.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	res := mustResolve(t, r, "keyboard", []string{"ctrl", "j"})
	if !res.Found || res.BindingID != "b-high" {
		t.Fatalf("resolution after restore = %+v, want b-high", res)
	}
	if got := mustBinding(t, r, "b-high").State; got != impl.BindingEffective {
		t.Fatalf("binding state after restore = %s, want effective", got)
	}
	if got := r.Reserved(); len(got) != 1 || got[0] != "ctrl+alt+delete" {
		t.Fatalf("reserved after restore = %v, want [ctrl+alt+delete]", got)
	}
	if got := mustResolve(t, r, "gamepad", []string{"ctrl", "j"}); !got.Found {
		t.Fatalf("gamepad after restore = %+v, want found", got)
	}
	if err := r.Restore([]byte("not a keymap snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if got := mustResolve(t, r, "keyboard", []string{"ctrl", "j"}); !got.Found || got.BindingID != "b-high" {
		t.Fatalf("state changed after rejected restore: %+v", got)
	}
}

func TestConcurrentMapAction(t *testing.T) {
	r := newResolver(t)
	const workers = 10
	ids := []string{"c-0", "c-1", "c-2", "c-3", "c-4", "c-5", "c-6", "c-7", "c-8", "c-9"}
	keys := []string{"q", "w", "e", "r", "t", "y", "u", "i", "o", "p"}
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			_, errs[idx] = r.MapAction(ids[idx], "act-"+ids[idx], "keyboard", []string{keys[idx]}, idx)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("concurrent MapAction #%d failed: %v", i, err)
		}
	}
	list := r.Bindings("keyboard")
	if len(list) != workers {
		t.Fatalf("binding count = %d, want %d", len(list), workers)
	}
	seen := make(map[int]bool, workers)
	for _, b := range list {
		if b.Ordinal < 1 || b.Ordinal > workers || seen[b.Ordinal] {
			t.Fatalf("ordinal %d is out of range or duplicated", b.Ordinal)
		}
		seen[b.Ordinal] = true
	}
	if len(seen) != workers {
		t.Fatalf("distinct ordinals = %d, want %d", len(seen), workers)
	}
}

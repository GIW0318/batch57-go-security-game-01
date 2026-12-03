package task

import (
	"errors"
	"testing"

	impl "gsb/batch57-go-game-other-03"
)

func newLocale(t *testing.T) *impl.LocaleFallbackChain {
	t.Helper()
	return impl.NewLocaleFallbackChain(impl.LocaleConfig{MaxChain: 3})
}

func chainOf(t *testing.T, c *impl.LocaleFallbackChain, langs ...string) {
	t.Helper()
	if err := c.SetChain(langs); err != nil {
		t.Fatalf("SetChain(%v) returned %v", langs, err)
	}
}

func pack(t *testing.T, c *impl.LocaleFallbackChain, lang string, entries map[string]string) {
	t.Helper()
	if _, err := c.LoadPack(lang, entries); err != nil {
		t.Fatalf("LoadPack(%s) returned %v", lang, err)
	}
	if _, err := c.SealPack(lang); err != nil {
		t.Fatalf("SealPack(%s) returned %v", lang, err)
	}
}

func TestConfigDefaults(t *testing.T) {
	c := impl.NewLocaleFallbackChain(impl.LocaleConfig{})
	cfg := c.Config()
	if cfg.MaxChain != 3 {
		t.Fatalf("default MaxChain = %d, want 3", cfg.MaxChain)
	}
	if cfg.Marker != "[missing]" {
		t.Fatalf("default Marker = %q, want %q", cfg.Marker, "[missing]")
	}
}

func TestSetChainRejectsTooLong(t *testing.T) {
	c := newLocale(t)
	chainOf(t, c, "zh-Hans", "zh", "en")
	err := c.SetChain([]string{"zh-Hans", "zh-Hant", "zh", "en"})
	if !errors.Is(err, impl.ErrChainTooLong) {
		t.Fatalf("SetChain with four languages = %v, want ErrChainTooLong", err)
	}
	got := c.Chain()
	if len(got) != 3 || got[0] != "zh-Hans" {
		t.Fatalf("chain changed after rejected set: %v", got)
	}
}

func TestSetChainRejectsCycle(t *testing.T) {
	c := newLocale(t)
	err := c.SetChain([]string{"fr", "en", "fr"})
	if !errors.Is(err, impl.ErrChainCycle) {
		t.Fatalf("SetChain with repeated language = %v, want ErrChainCycle", err)
	}
	if len(c.Chain()) != 0 {
		t.Fatalf("chain should stay empty after rejected set, got %v", c.Chain())
	}
}

func TestSetChainAcceptsThree(t *testing.T) {
	c := newLocale(t)
	chainOf(t, c, "fr-CA", "fr", "en")
	got := c.Chain()
	want := []string{"fr-CA", "fr", "en"}
	if len(got) != len(want) {
		t.Fatalf("chain length = %d, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("chain[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestLoadPackUnknownLanguage(t *testing.T) {
	c := newLocale(t)
	chainOf(t, c, "fr", "en")
	_, err := c.LoadPack("de", map[string]string{"menu.start": "Start"})
	if !errors.Is(err, impl.ErrUnknownLanguage) {
		t.Fatalf("LoadPack for undeclared language = %v, want ErrUnknownLanguage", err)
	}
}

func TestPackLifecycle(t *testing.T) {
	c := newLocale(t)
	chainOf(t, c, "fr", "en")
	status, err := c.LoadPack("fr", map[string]string{"menu.start": "Demarrer"})
	if err != nil {
		t.Fatalf("LoadPack: %v", err)
	}
	if status.State != impl.PackPartial {
		t.Fatalf("state after load = %q, want %q", status.State, impl.PackPartial)
	}
	status, err = c.SealPack("fr")
	if err != nil {
		t.Fatalf("SealPack: %v", err)
	}
	if status.State != impl.PackComplete {
		t.Fatalf("state after seal = %q, want %q", status.State, impl.PackComplete)
	}
	status, err = c.InvalidatePack("fr")
	if err != nil {
		t.Fatalf("InvalidatePack: %v", err)
	}
	if status.State != impl.PackInvalid {
		t.Fatalf("state after invalidate = %q, want %q", status.State, impl.PackInvalid)
	}
	if _, err := c.SealPack("fr"); !errors.Is(err, impl.ErrPackState) {
		t.Fatalf("SealPack on invalid pack = %v, want ErrPackState", err)
	}
}

func TestLookupExactHit(t *testing.T) {
	c := newLocale(t)
	chainOf(t, c, "fr-CA", "fr", "en")
	pack(t, c, "fr-CA", map[string]string{"menu.start": "Demarrer ici"})
	pack(t, c, "fr", map[string]string{"menu.start": "Demarrer"})
	pack(t, c, "en", map[string]string{"menu.start": "Start"})
	tr, err := c.Lookup("menu.start")
	if err != nil {
		t.Fatalf("Lookup: %v", err)
	}
	if !tr.Found || tr.Missing {
		t.Fatalf("Lookup result found=%v missing=%v, want found", tr.Found, tr.Missing)
	}
	if tr.Language != "fr-CA" || tr.Text != "Demarrer ici" {
		t.Fatalf("Lookup = (%q, %q), want (fr-CA, Demarrer ici)", tr.Language, tr.Text)
	}
}

func TestLookupFallsBackToBase(t *testing.T) {
	c := newLocale(t)
	chainOf(t, c, "fr-CA", "fr", "en")
	pack(t, c, "fr-CA", map[string]string{"menu.quit": "Quitter"})
	pack(t, c, "fr", map[string]string{"menu.start": "Demarrer"})
	pack(t, c, "en", map[string]string{"menu.start": "Start"})
	tr, err := c.Lookup("menu.start")
	if err != nil {
		t.Fatalf("Lookup: %v", err)
	}
	if !tr.Found || tr.Language != "fr" || tr.Text != "Demarrer" {
		t.Fatalf("fallback result = %+v, want fr/Demarrer", tr)
	}
}

func TestLookupSkipsPlaceholderMismatch(t *testing.T) {
	c := newLocale(t)
	chainOf(t, c, "fr-CA", "fr", "en")
	pack(t, c, "fr-CA", map[string]string{"greet": "Salut {name} {extra}"})
	pack(t, c, "fr", map[string]string{"greet": "Bonjour {name} {count}"})
	pack(t, c, "en", map[string]string{"greet": "Hello {name} {count}"})
	tr, err := c.Lookup("greet")
	if err != nil {
		t.Fatalf("Lookup: %v", err)
	}
	if !tr.Found || tr.Language != "fr" || tr.Text != "Bonjour {name} {count}" {
		t.Fatalf("mismatched entry was not skipped: %+v", tr)
	}
}

func TestLookupMissingMarker(t *testing.T) {
	c := newLocale(t)
	chainOf(t, c, "fr", "en")
	pack(t, c, "fr", map[string]string{"menu.start": "Demarrer"})
	pack(t, c, "en", map[string]string{"menu.start": "Start"})
	tr, err := c.Lookup("menu.quit")
	if err != nil {
		t.Fatalf("Lookup: %v", err)
	}
	if tr.Found || !tr.Missing {
		t.Fatalf("missing lookup found=%v missing=%v, want missing", tr.Found, tr.Missing)
	}
	if tr.Text != c.Config().Marker {
		t.Fatalf("missing text = %q, want marker %q", tr.Text, c.Config().Marker)
	}
}

func TestMissingCountDistinct(t *testing.T) {
	c := newLocale(t)
	chainOf(t, c, "en")
	pack(t, c, "en", map[string]string{"menu.start": "Start"})
	if _, err := c.Lookup("menu.quit"); err != nil {
		t.Fatalf("Lookup menu.quit: %v", err)
	}
	if _, err := c.Lookup("menu.quit"); err != nil {
		t.Fatalf("Lookup menu.quit again: %v", err)
	}
	if _, err := c.Lookup("menu.about"); err != nil {
		t.Fatalf("Lookup menu.about: %v", err)
	}
	if got := c.MissingCount(); got != 2 {
		t.Fatalf("MissingCount = %d, want 2 distinct keys", got)
	}
	keys := c.MissingKeys()
	if len(keys) != 2 || keys[0] != "menu.about" || keys[1] != "menu.quit" {
		t.Fatalf("MissingKeys = %v, want sorted distinct keys", keys)
	}
}

func TestMissingMarkerAfterPackLoad(t *testing.T) {
	c := newLocale(t)
	chainOf(t, c, "fr", "en")
	if marker, ok := c.Missing("menu.start"); !ok || marker != "[missing]" {
		t.Fatalf("Missing before load = (%q, %v), want marker true", marker, ok)
	}
	pack(t, c, "fr", map[string]string{})
	pack(t, c, "en", map[string]string{"menu.start": "Start"})
	if marker, ok := c.Missing("menu.start"); ok || marker != "" {
		t.Fatalf("Missing after load = (%q, %v), want not missing", marker, ok)
	}
}

func TestLookupSkipsUnusablePacks(t *testing.T) {
	c := newLocale(t)
	chainOf(t, c, "fr-CA", "fr", "en")
	if _, err := c.LoadPack("fr-CA", map[string]string{"menu.start": "Demarrer ici"}); err != nil {
		t.Fatalf("LoadPack fr-CA: %v", err)
	}
	if _, err := c.SealPack("fr-CA"); err != nil {
		t.Fatalf("SealPack fr-CA: %v", err)
	}
	if _, err := c.InvalidatePack("fr-CA"); err != nil {
		t.Fatalf("InvalidatePack fr-CA: %v", err)
	}
	pack(t, c, "en", map[string]string{"menu.start": "Start"})
	tr, err := c.Lookup("menu.start")
	if err != nil {
		t.Fatalf("Lookup: %v", err)
	}
	if !tr.Found || tr.Language != "en" || tr.Text != "Start" {
		t.Fatalf("lookup did not skip unusable packs: %+v", tr)
	}
	steps, err := c.Explain("menu.start")
	if err != nil {
		t.Fatalf("Explain: %v", err)
	}
	if len(steps) != 3 {
		t.Fatalf("Explain returned %d steps, want 3", len(steps))
	}
	if steps[0].Outcome != impl.OutcomePackUnusable || steps[1].Outcome != impl.OutcomePackUnusable || steps[2].Outcome != impl.OutcomeHit {
		t.Fatalf("Explain outcomes = %v, want unavailable/unavailable/hit", steps)
	}
}

func TestExplainSteps(t *testing.T) {
	c := newLocale(t)
	chainOf(t, c, "fr-CA", "fr", "en")
	pack(t, c, "fr-CA", map[string]string{"menu.quit": "Quitter"})
	pack(t, c, "fr", map[string]string{"menu.start": "Demarrer"})
	pack(t, c, "en", map[string]string{"menu.start": "Start"})
	steps, err := c.Explain("menu.start")
	if err != nil {
		t.Fatalf("Explain: %v", err)
	}
	if len(steps) != 2 {
		t.Fatalf("Explain returned %d steps, want 2", len(steps))
	}
	if steps[0].Language != "fr-CA" || steps[0].Outcome != impl.OutcomeKeyAbsent {
		t.Fatalf("step 0 = %+v, want fr-CA/key_absent", steps[0])
	}
	if steps[1].Language != "fr" || steps[1].Outcome != impl.OutcomeHit {
		t.Fatalf("step 1 = %+v, want fr/hit", steps[1])
	}
}

func TestSnapshotRestore(t *testing.T) {
	c := newLocale(t)
	chainOf(t, c, "fr-CA", "fr", "en")
	pack(t, c, "fr-CA", map[string]string{"menu.start": "Demarrer ici"})
	pack(t, c, "fr", map[string]string{"menu.start": "Demarrer"})
	pack(t, c, "en", map[string]string{"menu.start": "Start"})
	if _, err := c.Lookup("menu.quit"); err != nil {
		t.Fatalf("Lookup menu.quit: %v", err)
	}
	data, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	restored := newLocale(t)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := restored.Chain(); len(got) != 3 || got[0] != "fr-CA" {
		t.Fatalf("restored chain = %v", got)
	}
	status, ok := restored.PackState("fr")
	if !ok || status.State != impl.PackComplete {
		t.Fatalf("restored fr pack = %+v ok=%v, want complete", status, ok)
	}
	if got := restored.MissingCount(); got != 1 {
		t.Fatalf("restored MissingCount = %d, want 1", got)
	}
	tr, err := restored.Lookup("menu.start")
	if err != nil || !tr.Found || tr.Text != "Demarrer ici" {
		t.Fatalf("restored Lookup = (%+v, %v)", tr, err)
	}
	if err := restored.Restore([]byte("{")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore malformed payload = %v, want ErrBadSnapshot", err)
	}
	if tr, err := restored.Lookup("menu.start"); err != nil || tr.Text != "Demarrer ici" {
		t.Fatalf("state changed after rejected restore: (%+v, %v)", tr, err)
	}
}

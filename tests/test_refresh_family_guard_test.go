package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-auth-03"
)

func newGuard() *impl.RefreshFamilyGuard {
	return impl.NewRefreshFamilyGuard(impl.GuardConfig{
		MaxGenerationsPerFamily:     8,
		MaxActiveFamiliesPerSubject: 4,
	})
}

func startFamily(t *testing.T, g *impl.RefreshFamilyGuard, subjectID, token string) impl.Family {
	t.Helper()
	family, err := g.StartFamily(subjectID, token)
	if err != nil {
		t.Fatalf("StartFamily(%q, %q) failed: %v", subjectID, token, err)
	}
	return family
}

func refreshToken(t *testing.T, g *impl.RefreshFamilyGuard, token string) impl.RefreshResult {
	t.Helper()
	result, err := g.Refresh(token)
	if err != nil {
		t.Fatalf("Refresh(%q) failed: %v", token, err)
	}
	return result
}

func requireFamily(t *testing.T, g *impl.RefreshFamilyGuard, familyID string) impl.Family {
	t.Helper()
	family, ok := g.FamilyStatus(familyID)
	if !ok {
		t.Fatalf("FamilyStatus(%q) not found", familyID)
	}
	return family
}

func TestStartFamilyValidation(t *testing.T) {
	g := newGuard()
	if _, err := g.StartFamily("  ", "tok-1"); !errors.Is(err, impl.ErrInvalidSubject) {
		t.Fatalf("blank subject error = %v, want ErrInvalidSubject", err)
	}
	if _, err := g.StartFamily("player-1", " "); !errors.Is(err, impl.ErrInvalidToken) {
		t.Fatalf("blank token error = %v, want ErrInvalidToken", err)
	}
	family := startFamily(t, g, "player-1", "tok-1")
	if family.ID == "" || family.State != impl.FamilyActive || family.CurrentGeneration != 1 || family.SubjectID != "player-1" {
		t.Fatalf("new family = %+v, want an active family at generation 1", family)
	}
	if _, err := g.StartFamily("player-2", "tok-1"); !errors.Is(err, impl.ErrTokenExists) {
		t.Fatalf("duplicate token error = %v, want ErrTokenExists", err)
	}
	chain, err := g.Chain(family.ID)
	if err != nil {
		t.Fatalf("Chain failed: %v", err)
	}
	if len(chain) != 1 || chain[0].State != impl.GenerationCurrent || !chain[0].Usable || chain[0].Token != "tok-1" {
		t.Fatalf("initial chain = %+v, want one usable current generation", chain)
	}
}

func TestStartFamilyPerSubjectLimit(t *testing.T) {
	g := impl.NewRefreshFamilyGuard(impl.GuardConfig{
		MaxGenerationsPerFamily:     8,
		MaxActiveFamiliesPerSubject: 2,
	})
	first := startFamily(t, g, "player-1", "tok-1")
	startFamily(t, g, "player-1", "tok-2")
	if _, err := g.StartFamily("player-1", "tok-3"); !errors.Is(err, impl.ErrFamilyLimit) {
		t.Fatalf("subject family over limit error = %v, want ErrFamilyLimit", err)
	}
	startFamily(t, g, "player-2", "tok-4")
	if _, err := g.RevokeFamily(first.ID, "logout"); err != nil {
		t.Fatalf("RevokeFamily failed: %v", err)
	}
	startFamily(t, g, "player-1", "tok-5")
	if active := g.ActiveFamilies("player-1"); active != 2 {
		t.Fatalf("active families = %d, want 2", active)
	}
}

func TestRefreshRotatesGeneration(t *testing.T) {
	g := newGuard()
	family := startFamily(t, g, "player-1", "tok-1")
	first := refreshToken(t, g, "tok-1")
	if first.Generation != 2 || first.Token == "" || first.Token == "tok-1" || first.PreviousToken != "tok-1" {
		t.Fatalf("first refresh = %+v, want generation 2 with a new token", first)
	}
	if first.Family.CurrentGeneration != 2 || first.Family.ID != family.ID {
		t.Fatalf("refreshed family = %+v, want current generation 2", first.Family)
	}
	chain, err := g.Chain(family.ID)
	if err != nil {
		t.Fatalf("Chain failed: %v", err)
	}
	if len(chain) != 2 {
		t.Fatalf("chain = %+v, want two generations", chain)
	}
	if chain[0].State != impl.GenerationConsumed || chain[0].Usable {
		t.Fatalf("first generation = %+v, want consumed and unusable", chain[0])
	}
	if chain[1].State != impl.GenerationCurrent || !chain[1].Usable {
		t.Fatalf("second generation = %+v, want current and usable", chain[1])
	}
	second := refreshToken(t, g, first.Token)
	if second.Generation != 3 {
		t.Fatalf("second refresh generation = %d, want 3", second.Generation)
	}
}

func TestRefreshUnknownAndBlankToken(t *testing.T) {
	g := newGuard()
	if _, err := g.Refresh(" "); !errors.Is(err, impl.ErrInvalidToken) {
		t.Fatalf("blank refresh error = %v, want ErrInvalidToken", err)
	}
	if _, err := g.Refresh("tok-missing"); !errors.Is(err, impl.ErrTokenUnknown) {
		t.Fatalf("unknown refresh error = %v, want ErrTokenUnknown", err)
	}
	if _, err := g.MarkUsed(" "); !errors.Is(err, impl.ErrInvalidToken) {
		t.Fatalf("blank mark used error = %v, want ErrInvalidToken", err)
	}
	if _, err := g.MarkUsed("tok-missing"); !errors.Is(err, impl.ErrTokenUnknown) {
		t.Fatalf("unknown mark used error = %v, want ErrTokenUnknown", err)
	}
}

func TestReuseRevokesFamily(t *testing.T) {
	g := newGuard()
	family := startFamily(t, g, "player-1", "tok-1")
	first := refreshToken(t, g, "tok-1")
	if _, err := g.Refresh("tok-1"); !errors.Is(err, impl.ErrTokenConsumed) {
		t.Fatalf("reused generation error = %v, want ErrTokenConsumed", err)
	}
	status := requireFamily(t, g, family.ID)
	if status.State != impl.FamilyRevoked || status.RevokeReason != impl.ReasonReusedGeneration || status.RevokeSeq == 0 {
		t.Fatalf("family after reuse = %+v, want revoked for reused generation", status)
	}
	if _, err := g.Refresh(first.Token); !errors.Is(err, impl.ErrFamilyRevoked) {
		t.Fatalf("refresh after family revocation error = %v, want ErrFamilyRevoked", err)
	}
	chain, err := g.Chain(family.ID)
	if err != nil {
		t.Fatalf("Chain failed: %v", err)
	}
	for _, generation := range chain {
		if generation.Usable {
			t.Fatalf("revoked family generation = %+v, want unusable", generation)
		}
	}
}

func TestRevokeFamilyIdempotent(t *testing.T) {
	g := newGuard()
	family := startFamily(t, g, "player-1", "tok-1")
	revoked, err := g.RevokeFamily(family.ID, "leak")
	if err != nil {
		t.Fatalf("RevokeFamily failed: %v", err)
	}
	if revoked.State != impl.FamilyRevoked || revoked.RevokeReason != "leak" || revoked.RevokeSeq == 0 {
		t.Fatalf("revoked family = %+v, want revoked with reason leak", revoked)
	}
	again, err := g.RevokeFamily(family.ID, "other")
	if err != nil {
		t.Fatalf("second RevokeFamily failed: %v", err)
	}
	if again.RevokeReason != "leak" || again.RevokeSeq != revoked.RevokeSeq {
		t.Fatalf("second revocation = %+v, want the first record", again)
	}
	if _, err := g.RevokeFamily("fam-missing", "leak"); !errors.Is(err, impl.ErrFamilyNotFound) {
		t.Fatalf("unknown family revocation error = %v, want ErrFamilyNotFound", err)
	}
	if _, err := g.RevokeFamily(family.ID, " "); !errors.Is(err, impl.ErrInvalidReason) {
		t.Fatalf("blank reason error = %v, want ErrInvalidReason", err)
	}
	if _, err := g.Refresh("tok-1"); !errors.Is(err, impl.ErrFamilyRevoked) {
		t.Fatalf("refresh revoked family error = %v, want ErrFamilyRevoked", err)
	}
}

func TestGenerationLimitStopsRotation(t *testing.T) {
	g := impl.NewRefreshFamilyGuard(impl.GuardConfig{
		MaxGenerationsPerFamily:     2,
		MaxActiveFamiliesPerSubject: 4,
	})
	family := startFamily(t, g, "player-1", "tok-1")
	first := refreshToken(t, g, "tok-1")
	if first.Generation != 2 {
		t.Fatalf("first refresh generation = %d, want 2", first.Generation)
	}
	if _, err := g.Refresh(first.Token); !errors.Is(err, impl.ErrGenerationLimit) {
		t.Fatalf("generation over limit error = %v, want ErrGenerationLimit", err)
	}
	chain, err := g.Chain(family.ID)
	if err != nil {
		t.Fatalf("Chain failed: %v", err)
	}
	if len(chain) != 2 {
		t.Fatalf("chain after limit = %d generations, want 2", len(chain))
	}
}

func TestActiveFamiliesCounting(t *testing.T) {
	g := newGuard()
	first := startFamily(t, g, "player-1", "tok-1")
	startFamily(t, g, "player-1", "tok-2")
	startFamily(t, g, "player-2", "tok-3")
	if active := g.ActiveFamilies("player-1"); active != 2 {
		t.Fatalf("player-1 active families = %d, want 2", active)
	}
	if active := g.ActiveFamilies("player-2"); active != 1 {
		t.Fatalf("player-2 active families = %d, want 1", active)
	}
	if active := g.ActiveFamilies("player-3"); active != 0 {
		t.Fatalf("player-3 active families = %d, want 0", active)
	}
	if _, err := g.RevokeFamily(first.ID, "logout"); err != nil {
		t.Fatalf("RevokeFamily failed: %v", err)
	}
	if active := g.ActiveFamilies("player-1"); active != 1 {
		t.Fatalf("player-1 active families after revocation = %d, want 1", active)
	}
}

func TestMarkUsedConsumesWithoutSuccessor(t *testing.T) {
	g := newGuard()
	family := startFamily(t, g, "player-1", "tok-1")
	used, err := g.MarkUsed("tok-1")
	if err != nil {
		t.Fatalf("MarkUsed failed: %v", err)
	}
	if used.State != impl.GenerationConsumed || used.Number != 1 {
		t.Fatalf("used generation = %+v, want consumed generation 1", used)
	}
	chain, err := g.Chain(family.ID)
	if err != nil {
		t.Fatalf("Chain failed: %v", err)
	}
	if len(chain) != 1 {
		t.Fatalf("chain after MarkUsed = %d generations, want 1", len(chain))
	}
	if _, err := g.Refresh("tok-1"); !errors.Is(err, impl.ErrTokenConsumed) {
		t.Fatalf("refresh of used token error = %v, want ErrTokenConsumed", err)
	}
	if status := requireFamily(t, g, family.ID); status.State != impl.FamilyRevoked {
		t.Fatalf("family after used token replay = %+v, want revoked", status)
	}
}

func TestChainOrderAndStates(t *testing.T) {
	g := newGuard()
	family := startFamily(t, g, "player-1", "tok-1")
	first := refreshToken(t, g, "tok-1")
	second := refreshToken(t, g, first.Token)
	chain, err := g.Chain(family.ID)
	if err != nil {
		t.Fatalf("Chain failed: %v", err)
	}
	if len(chain) != 3 {
		t.Fatalf("chain = %d generations, want 3", len(chain))
	}
	for index, generation := range chain {
		if generation.Number != index+1 || generation.FamilyID != family.ID {
			t.Fatalf("chain[%d] = %+v, want generation %d", index, generation, index+1)
		}
	}
	if chain[0].State != impl.GenerationConsumed || chain[1].State != impl.GenerationConsumed || chain[2].State != impl.GenerationCurrent {
		t.Fatalf("chain states = %q %q %q, want consumed consumed current", chain[0].State, chain[1].State, chain[2].State)
	}
	if chain[0].Usable || chain[1].Usable || !chain[2].Usable {
		t.Fatalf("chain usability = %v %v %v, want only the last usable", chain[0].Usable, chain[1].Usable, chain[2].Usable)
	}
	if second.Generation != 3 {
		t.Fatalf("second refresh generation = %d, want 3", second.Generation)
	}
	if _, err := g.Chain("fam-missing"); !errors.Is(err, impl.ErrFamilyNotFound) {
		t.Fatalf("unknown chain error = %v, want ErrFamilyNotFound", err)
	}
}

func TestConcurrentRefreshSingleWinner(t *testing.T) {
	g := newGuard()
	family := startFamily(t, g, "player-1", "tok-1")
	const workers = 16
	var wg sync.WaitGroup
	results := make(chan impl.RefreshResult, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			result, err := g.Refresh("tok-1")
			results <- result
			errs <- err
		}()
	}
	wg.Wait()
	close(results)
	close(errs)
	successes := 0
	for err := range errs {
		if err == nil {
			successes++
			continue
		}
		if !errors.Is(err, impl.ErrTokenConsumed) && !errors.Is(err, impl.ErrFamilyRevoked) {
			t.Fatalf("concurrent refresh error = %v, want consumed or revoked", err)
		}
	}
	if successes != 1 {
		t.Fatalf("concurrent successes = %d, want exactly 1", successes)
	}
	for result := range results {
		if result.Generation == 0 {
			continue
		}
		if result.Generation != 2 {
			t.Fatalf("winning generation = %d, want 2", result.Generation)
		}
	}
	chain, err := g.Chain(family.ID)
	if err != nil {
		t.Fatalf("Chain failed: %v", err)
	}
	if len(chain) != 2 {
		t.Fatalf("chain after concurrent refresh = %d generations, want 2", len(chain))
	}
	if status := requireFamily(t, g, family.ID); status.State != impl.FamilyRevoked {
		t.Fatalf("family after concurrent reuse = %+v, want revoked", status)
	}
}

func TestSweepExpiredFamilies(t *testing.T) {
	g := newGuard()
	kept := startFamily(t, g, "player-1", "tok-1")
	idle := startFamily(t, g, "player-2", "tok-2")
	first := refreshToken(t, g, "tok-1")
	refreshToken(t, g, first.Token)
	if removed := g.SweepExpired(2); removed != 1 {
		t.Fatalf("swept families = %d, want 1", removed)
	}
	if _, ok := g.FamilyStatus(idle.ID); ok {
		t.Fatal("idle family survived the sweep")
	}
	if _, err := g.Refresh("tok-2"); !errors.Is(err, impl.ErrTokenUnknown) {
		t.Fatalf("token of swept family error = %v, want ErrTokenUnknown", err)
	}
	if active := g.ActiveFamilies("player-2"); active != 0 {
		t.Fatalf("player-2 active families = %d, want 0", active)
	}
	if status := requireFamily(t, g, kept.ID); status.State != impl.FamilyActive {
		t.Fatalf("used family = %+v, want still active", status)
	}
	if removed := g.SweepExpired(0); removed != 0 {
		t.Fatalf("sweep with zero idle window removed %d families, want 0", removed)
	}
}

func TestSnapshotRestoreFamilies(t *testing.T) {
	g := newGuard()
	active := startFamily(t, g, "player-1", "tok-1")
	first := refreshToken(t, g, "tok-1")
	second := refreshToken(t, g, first.Token)
	revoked := startFamily(t, g, "player-2", "tok-2")
	if _, err := g.RevokeFamily(revoked.ID, "leak"); err != nil {
		t.Fatalf("RevokeFamily failed: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newGuard()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if status := requireFamily(t, restored, active.ID); status.State != impl.FamilyActive || status.CurrentGeneration != 3 {
		t.Fatalf("restored active family = %+v, want active at generation 3", status)
	}
	third := refreshToken(t, restored, second.Token)
	if third.Generation != 4 {
		t.Fatalf("refresh after restore generation = %d, want 4", third.Generation)
	}
	status := requireFamily(t, restored, revoked.ID)
	if status.State != impl.FamilyRevoked || status.RevokeReason != "leak" {
		t.Fatalf("restored revoked family = %+v, want revoked for leak", status)
	}
	if _, err := restored.Refresh("tok-2"); !errors.Is(err, impl.ErrFamilyRevoked) {
		t.Fatalf("refresh restored revoked family error = %v, want ErrFamilyRevoked", err)
	}
	if err := restored.Restore([]byte("nope")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := restored.TokenStatus(third.Token); !ok {
		t.Fatal("bad restore discarded the restored tokens")
	}
}

func TestTokenStatusLookup(t *testing.T) {
	g := newGuard()
	if _, ok := g.TokenStatus("tok-missing"); ok {
		t.Fatal("unknown token reported as known")
	}
	family := startFamily(t, g, "player-1", "tok-1")
	current, ok := g.TokenStatus("tok-1")
	if !ok || !current.Usable || current.Number != 1 {
		t.Fatalf("token status = %+v, %v; want the usable first generation", current, ok)
	}
	first := refreshToken(t, g, "tok-1")
	old, ok := g.TokenStatus("tok-1")
	if !ok || old.Usable {
		t.Fatalf("old token status = %+v, %v; want known and unusable", old, ok)
	}
	newest, ok := g.TokenStatus(first.Token)
	if !ok || !newest.Usable {
		t.Fatalf("new token status = %+v, %v; want usable", newest, ok)
	}
	if _, err := g.RevokeFamily(family.ID, "logout"); err != nil {
		t.Fatalf("RevokeFamily failed: %v", err)
	}
	revokedToken, ok := g.TokenStatus(first.Token)
	if !ok || revokedToken.Usable {
		t.Fatalf("token of revoked family = %+v, %v; want known and unusable", revokedToken, ok)
	}
}

func TestQueriesOnUnknownInputs(t *testing.T) {
	g := newGuard()
	if _, ok := g.FamilyStatus("fam-missing"); ok {
		t.Fatal("unknown family reported as found")
	}
	if _, err := g.Chain("fam-missing"); !errors.Is(err, impl.ErrFamilyNotFound) {
		t.Fatalf("unknown chain error = %v, want ErrFamilyNotFound", err)
	}
	if _, err := g.RevokeFamily("fam-missing", "leak"); !errors.Is(err, impl.ErrFamilyNotFound) {
		t.Fatalf("unknown revocation error = %v, want ErrFamilyNotFound", err)
	}
	if _, ok := g.TokenStatus("tok-missing"); ok {
		t.Fatal("unknown token reported as known")
	}
	if _, err := g.StartFamily(" ", "tok-1"); !errors.Is(err, impl.ErrInvalidSubject) {
		t.Fatalf("blank subject error = %v, want ErrInvalidSubject", err)
	}
	if active := g.ActiveFamilies("nobody"); active != 0 {
		t.Fatalf("active families for unknown subject = %d, want 0", active)
	}
	if removed := g.SweepExpired(-1); removed != 0 {
		t.Fatalf("negative sweep removed %d families, want 0", removed)
	}
}

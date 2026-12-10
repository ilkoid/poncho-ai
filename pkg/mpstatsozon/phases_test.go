package mpstatsozon

import (
	"strings"
	"testing"
)

func TestResolvePhases_Full(t *testing.T) {
	ps, err := ResolvePhases("", "", nil)
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if ps.Label() != PhaseSetFull {
		t.Errorf("label = %q, want full", ps.Label())
	}
	if d := ps.Disabled(); len(d) != 0 {
		t.Errorf("disabled = %v, want none", d)
	}
}

func TestResolvePhases_BuiltinAndYAML(t *testing.T) {
	// Зашитый набор.
	ps, err := ResolvePhases("nocategories", "", nil)
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if !ps.Skip(PhaseCategoriesList) || !ps.Skip(PhaseItemKeywords) {
		t.Errorf("nocategories должен скипать categories_list и item_keywords, disabled=%v", ps.Disabled())
	}
	if ps.Skip(PhaseNichesByDate) {
		t.Errorf("niches_by_date не должна скипаться в nocategories")
	}

	// yaml-набор с приоритетом над builtin.
	sets := map[string][]string{"niches_only": {"niche_sellers", "niche_keywords"}}
	ps, err = ResolvePhases("", "niches_only", sets)
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if !ps.Skip(PhaseNicheSellers) || !ps.Skip(PhaseNicheKeywords) {
		t.Errorf("yaml-набор не применился: disabled=%v", ps.Disabled())
	}
	if ps.Skip(PhaseNichesByDate) || ps.Skip(PhaseNicheItems) {
		t.Errorf("нишевые фазы не должны скипаться: disabled=%v", ps.Disabled())
	}
}

func TestResolvePhases_RejectsUnknown(t *testing.T) {
	if _, err := ResolvePhases("nosuchset", "", nil); err == nil {
		t.Fatal("опечатка в имени набора должна быть ошибкой")
	} else if !strings.Contains(err.Error(), "допустимы") {
		t.Errorf("ошибка без списка допустимых: %v", err)
	}

	sets := map[string][]string{"bad": {"nikhses_by_date"}}
	if _, err := ResolvePhases("bad", "", sets); err == nil {
		t.Fatal("опечатка в имени фазы должна быть ошибкой")
	}
}

func TestResolvePhases_ForbidsFullInYAML(t *testing.T) {
	sets := map[string][]string{"full": {}}
	if _, err := ResolvePhases("", "", sets); err == nil {
		t.Fatal("определять full в yaml запрещено")
	}
}

func TestResolvePhases_ForbidsSplitPair(t *testing.T) {
	sets := map[string][]string{"split": {"category_daily"}}
	if _, err := ResolvePhases("split", "", sets); err == nil {
		t.Fatal("разлучение пары category_daily/category_sellers должно быть ошибкой")
	}
	// Обе — можно.
	sets = map[string][]string{"ok": {"category_daily", "category_sellers"}}
	if _, err := ResolvePhases("ok", "", sets); err != nil {
		t.Fatalf("скип обеих пары допустим: %v", err)
	}
}

func TestAllPhases_TenAndOrder(t *testing.T) {
	ph := AllPhases()
	if len(ph) != 10 {
		t.Fatalf("фаз %d, ожидалось 10", len(ph))
	}
	if ph[0] != PhaseNichesByDate || ph[len(ph)-1] != PhaseItemKeywords {
		t.Errorf("канонический порядок нарушен: %v", ph)
	}
}

// TestBuiltinPhaseSets_KeywordGate — после O3 фазу niche_keywords скипают
// только catchup и positions; nofocus/nocategories её исполняют (их
// заявленная семантика «всё, кроме категорий/фокуса»). Ожидание
// зафиксировано явно: расширение поведения наборов не должно быть случайным.
func TestBuiltinPhaseSets_KeywordGate(t *testing.T) {
	cases := []struct {
		name string
		skip bool
	}{
		{"catchup", true},
		{"positions", true},
		{"nofocus", false},
		{"nocategories", false},
	}
	for _, c := range cases {
		ps, err := ResolvePhases(c.name, "", nil)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if got := ps.Skip(PhaseNicheKeywords); got != c.skip {
			t.Errorf("%s: Skip(niche_keywords) = %v, want %v", c.name, got, c.skip)
		}
	}
}

// TestResolvePhases_ProdCatchup — прод-наборы (download-mpstats-ozon-niche-v2-PG.yaml):
// catchup = ровно C-блок O4 (4 категорийные фазы включены, нишевые скипнуты),
// niches_only = 4 категорийные фазы скипнуты. Наборы дублируются здесь
// литералами осознанно: тест фиксирует контракт yaml до его правки.
func TestResolvePhases_ProdCatchup(t *testing.T) {
	prodSets := map[string][]string{
		"catchup": {"niches_by_date", "niche_items", "niche_sellers", "niche_keywords",
			"keyword_frequency", "item_keywords"},
		"niches_only": {"categories_list", "niche_categories", "category_daily",
			"category_sellers", "keyword_frequency", "item_keywords"},
	}
	cBlock := []Phase{PhaseCategoriesList, PhaseNicheCategories, PhaseCategoryDaily, PhaseCategorySellers}
	nichePhases := []Phase{PhaseNichesByDate, PhaseNicheItems, PhaseNicheSellers, PhaseNicheKeywords}

	ps, err := ResolvePhases("", "catchup", prodSets)
	if err != nil {
		t.Fatalf("catchup: %v", err)
	}
	if ps.Label() != "catchup" {
		t.Errorf("label = %q, want catchup", ps.Label())
	}
	for _, p := range cBlock {
		if ps.Skip(p) {
			t.Errorf("catchup: C-фаза %s скипнута, want исполняется", p)
		}
	}
	for _, p := range nichePhases {
		if !ps.Skip(p) {
			t.Errorf("catchup: нишевая фаза %s не скипнута", p)
		}
	}

	ps, err = ResolvePhases("", "niches_only", prodSets)
	if err != nil {
		t.Fatalf("niches_only: %v", err)
	}
	for _, p := range cBlock {
		if !ps.Skip(p) {
			t.Errorf("niches_only: C-фаза %s не скипнута (категорийный запрос в прод-дефолте)", p)
		}
	}
	for _, p := range nichePhases {
		if ps.Skip(p) {
			t.Errorf("niches_only: нишевая фаза %s скипнута", p)
		}
	}

	// Зашитые наборы обязаны совпадать с прод-литералами (catchup — C-блок).
	for name, wantSkip := range map[string][]Phase{
		"catchup": nichePhases,
	} {
		builtin, err := ResolvePhases(name, "", nil)
		if err != nil {
			t.Fatalf("%s (builtin): %v", name, err)
		}
		for _, p := range wantSkip {
			if !builtin.Skip(p) {
				t.Errorf("builtin %s: фаза %s не скипнута", name, p)
			}
		}
		for _, p := range cBlock {
			if builtin.Skip(p) {
				t.Errorf("builtin %s: C-фаза %s скипнута", name, p)
			}
		}
	}
}

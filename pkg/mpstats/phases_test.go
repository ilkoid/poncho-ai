package mpstats

import (
	"strings"
	"testing"
)

// canonicalSets — наборы из планов P4.1 + P5 (зеркало yaml download-all:
// D-пара в skip у catchup/nofocus/nocategories; positions БЕЗ D). Ловушка
// N4 kb/54: yaml побеждает builtin — тестовая копия обязана дублировать
// ПРОД-yaml 1:1, иначе резолверные проверки врут о прод-поведении.
func canonicalSets() map[string][]string {
	return map[string][]string{
		"catchup":      {"subjects_by_date", "items", "sellers", "keywords", "keyword_frequency", "item_keywords"},
		"positions":    {"subjects_by_date", "items", "sellers", "keywords"},
		"nofocus":      {"subject_categories", "category_daily", "category_sellers", "keyword_frequency", "item_keywords"},
		"nocategories": {"categories_list", "subject_categories", "category_daily", "category_sellers", "keyword_frequency", "item_keywords"},
	}
}

func TestPhaseSetZeroValueIsFull(t *testing.T) {
	// Нулевое значение PhaseSet = полный набор: ни одна из 10 фаз не скипнута.
	var ps PhaseSet
	for _, p := range AllPhases() {
		if ps.Skip(p) {
			t.Errorf("нулевый PhaseSet не должен скипать фазу %s", p)
		}
	}
	if got := ps.Disabled(); got != nil {
		t.Errorf("Disabled() нулевого значения = %v, want nil", got)
	}
	if got := ps.Label(); got != "full" {
		t.Errorf("Label() нулевого значения = %q, want full", got)
	}
}

func TestResolvePhasesFull(t *testing.T) {
	ps, err := ResolvePhases("full", "", canonicalSets())
	if err != nil {
		t.Fatal(err)
	}
	if ps.Name != "full" || len(ps.Disabled()) != 0 {
		t.Errorf("full: name=%q disabled=%v", ps.Name, ps.Disabled())
	}
	// Пустые cli и yaml — тоже полный набор (с именем full).
	ps, err = ResolvePhases("", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if ps.Name != "full" || ps.Disabled() != nil {
		t.Errorf("пустые имена: %+v", ps)
	}
}

func TestResolvePhasesNamedSet(t *testing.T) {
	ps, err := ResolvePhases("catchup", "", canonicalSets())
	if err != nil {
		t.Fatal(err)
	}
	if ps.Name != "catchup" {
		t.Errorf("name = %q, want catchup", ps.Name)
	}
	for _, p := range []Phase{PhaseSubjectsByDate, PhaseItems, PhaseSellers, PhaseKeywords} {
		if !ps.Skip(p) {
			t.Errorf("catchup должен скипать %s", p)
		}
	}
	for _, p := range []Phase{PhaseCategoriesList, PhaseSubjectCategories, PhaseCategoryDaily, PhaseCategorySellers} {
		if ps.Skip(p) {
			t.Errorf("catchup не должен скипать %s", p)
		}
	}
	// Disabled — в порядке реестра (D-пара в хвосте, после C — P5 §4).
	want := "subjects_by_date, items, sellers, keywords, keyword_frequency, item_keywords"
	if got := strings.Join(ps.Disabled(), ", "); got != want {
		t.Errorf("Disabled() = %q, want %q", got, want)
	}
}

// TestResolvePhasesDCanonicalSkips — кейс 10 §4 плана P5: D-пара в skip у
// catchup/nofocus/nocategories (их скоупы и цены не меняются), positions
// БЕЗ D («снимок позиций» расширяется на позицию слов наших SKU). Проверяем
// ОБЕ копии наборов: yaml-sets (canonicalSets — зеркало прод-yaml) И builtin
// (резолвер на конфиге без блока phases) — N4 kb/54: расхождение копий
// молча меняет цену прод-наборов.
func TestResolvePhasesDCanonicalSkips(t *testing.T) {
	dPair := []Phase{PhaseKeywordFrequency, PhaseItemKeywords}
	for _, set := range []string{"catchup", "nofocus", "nocategories"} {
		ps, err := ResolvePhases(set, "", canonicalSets())
		if err != nil {
			t.Fatalf("yaml-набор %s: %v", set, err)
		}
		for _, p := range dPair {
			if !ps.Skip(p) {
				t.Errorf("yaml-набор %s должен скипать D-фазу %s", set, p)
			}
		}
		// builtin-копия обязана совпадать (набор без блока phases).
		builtin, err := ResolvePhases(set, "", nil)
		if err != nil {
			t.Fatalf("builtin %s: %v", set, err)
		}
		if strings.Join(builtin.Disabled(), ",") != strings.Join(ps.Disabled(), ",") {
			t.Errorf("набор %s: builtin %v ≠ yaml %v (копии разошлись — N4 kb/54)",
				set, builtin.Disabled(), ps.Disabled())
		}
	}
	ps, err := ResolvePhases("positions", "", canonicalSets())
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range dPair {
		if ps.Skip(p) {
			t.Errorf("positions не должен скипать %s (D живёт в наборе позиций, TTL защищает цену)", p)
		}
	}
	// full — все 10 фаз живы.
	ps, err = ResolvePhases("full", "", canonicalSets())
	if err != nil {
		t.Fatal(err)
	}
	if len(ps.Disabled()) != 0 || ps.Skip(PhaseKeywordFrequency) || ps.Skip(PhaseItemKeywords) {
		t.Errorf("full обязан исполнять все 10 фаз: %v", ps.Disabled())
	}
}

func TestAllPhasesRegistryTen(t *testing.T) {
	// Реестр 8→10: D-пара ПОСЛЕ category_sellers (канонический порядок =
	// порядок исполнения, P5 §4); имена стабильны.
	all := AllPhases()
	if len(all) != 10 {
		t.Fatalf("реестр = %d фаз, want 10: %v", len(all), all)
	}
	if all[8] != PhaseKeywordFrequency || all[9] != PhaseItemKeywords {
		t.Errorf("D-пара обязана замыкать реестр: %v", all)
	}
}

func TestResolvePhasesUnknownSet(t *testing.T) {
	_, err := ResolvePhases("nosuch", "", canonicalSets())
	if err == nil {
		t.Fatal("неизвестный набор должен давать ошибку")
	}
	// Список допустимых: зашитый full + имена sets.
	for _, want := range []string{"full", "catchup", "positions", "nofocus", "nocategories"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("ошибка должна содержать %q: %v", want, err)
		}
	}
}

func TestResolvePhasesUnknownPhase(t *testing.T) {
	sets := map[string][]string{"typo": {"subjects_by_dete"}}
	_, err := ResolvePhases("typo", "", sets)
	if err == nil {
		t.Fatal("неизвестная фаза в skip-листе должна давать ошибку")
	}
	for _, p := range AllPhases() {
		if !strings.Contains(err.Error(), string(p)) {
			t.Errorf("ошибка должна содержать фазу %s: %v", p, err)
		}
	}
}

func TestResolvePhasesCliOverYaml(t *testing.T) {
	// CLI перебивает yaml default.
	ps, err := ResolvePhases("catchup", "nofocus", canonicalSets())
	if err != nil {
		t.Fatal(err)
	}
	if ps.Name != "catchup" || !ps.Skip(PhaseKeywords) || ps.Skip(PhaseSubjectCategories) {
		t.Errorf("приоритет CLI нарушен: %+v", ps)
	}
	// Пустой CLI — работает yaml default.
	ps, err = ResolvePhases("", "nofocus", canonicalSets())
	if err != nil {
		t.Fatal(err)
	}
	if ps.Name != "nofocus" || !ps.Skip(PhaseSubjectCategories) || !ps.Skip(PhaseCategoryDaily) {
		t.Errorf("yaml default не применён: %+v", ps)
	}
}

func TestResolvePhasesFullRedefinitionRejected(t *testing.T) {
	// full зашит: переопределение в yaml — ошибка (fail-fast на конфликт).
	sets := map[string][]string{"full": {"items"}}
	if _, err := ResolvePhases("catchup", "", sets); err == nil {
		t.Error("переопределение full в yaml должно отвергаться")
	}
}

func TestResolvePhasesSplitPairRejected(t *testing.T) {
	// P4.2, F1 kb/49: набор, разлучающий пару окна доли {category_daily,
	// category_sellers} ровно одним skip'ом, — ошибка запуска (раньше warn).
	// Проверяем обе стороны разлуки; canonical-наборы пару не разлучают.
	for _, skip := range [][]string{
		{"category_daily"},            // скипнут только знаменатель доли
		{"category_sellers"},          // скипнут только числитель доли
		{"items", "category_sellers"}, // разлука среди посторонних фаз
		{"subject_categories", "category_daily"},
	} {
		sets := map[string][]string{"split": skip}
		_, err := ResolvePhases("split", "", sets)
		if err == nil {
			t.Errorf("разлука пары skip=%v должна давать ошибку", skip)
			continue
		}
		for _, want := range []string{"разлучает пару окна доли", "category_daily", "category_sellers"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("ошибка должна содержать %q: %v", want, err)
			}
		}
	}
}

func TestResolvePhasesBothCategoryPhasesSkippedOk(t *testing.T) {
	// Обе фазы пары скипнуты — законный набор (полное отключение C3-цикла,
	// как в nofocus/nocategories); ни одной — тоже (canonical-наборы ниже
	// и TestResolvePhasesNamedSet не регрессируют).
	sets := map[string][]string{"bothoff": {"category_daily", "category_sellers"}}
	ps, err := ResolvePhases("bothoff", "", sets)
	if err != nil {
		t.Fatal(err)
	}
	if !ps.Skip(PhaseCategoryDaily) || !ps.Skip(PhaseCategorySellers) {
		t.Errorf("обе фазы должны быть скипнуты: %v", ps.Disabled())
	}
	if ps.Skip(PhaseItems) || ps.Skip(PhaseCategoriesList) {
		t.Errorf("лишние скипы: %v", ps.Disabled())
	}
	// Ни одной: catchup включает обе фазы C3 — не регрессия.
	ps, err = ResolvePhases("catchup", "", canonicalSets())
	if err != nil {
		t.Fatal(err)
	}
	if ps.Skip(PhaseCategoryDaily) || ps.Skip(PhaseCategorySellers) {
		t.Errorf("catchup не должен трогать пару C3: %v", ps.Disabled())
	}
}

func TestResolvePhasesBuiltinWithoutYaml(t *testing.T) {
	// Канонические наборы зашиты в резолвере: резолвятся и в конфиге БЕЗ
	// блока phases — иначе legacy-адаптер (categories_enabled=false →
	// nocategories) не работал бы на старых конфигах (золотой кейс 5
	// phase-registry.md §9).
	ps, err := ResolvePhases("nocategories", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	// 6 скипов: 4 фазы C + D-пара (P5 §4 — скоуп nocategories «только B» не меняется).
	if ps.Name != "nocategories" || len(ps.Disabled()) != 6 ||
		!ps.Skip(PhaseCategoriesList) || !ps.Skip(PhaseCategorySellers) ||
		!ps.Skip(PhaseKeywordFrequency) || !ps.Skip(PhaseItemKeywords) {
		t.Errorf("builtin nocategories: %+v disabled=%v", ps, ps.Disabled())
	}
	ps, err = ResolvePhases("", "nofocus", nil)
	if err != nil {
		t.Fatal(err)
	}
	if ps.Name != "nofocus" || !ps.Skip(PhaseCategoryDaily) || ps.Skip(PhaseItems) {
		t.Errorf("builtin nofocus через yaml default: %+v", ps)
	}
	// Yaml-набор расширяет зашитые имена (при совпадении приоритет у yaml).
	sets := map[string][]string{"catchup": {"sellers"}}
	ps, err = ResolvePhases("catchup", "", sets)
	if err != nil {
		t.Fatal(err)
	}
	if len(ps.Disabled()) != 1 || !ps.Skip(PhaseSellers) {
		t.Errorf("yaml переопределение canonical имени: %+v", ps.Disabled())
	}
}

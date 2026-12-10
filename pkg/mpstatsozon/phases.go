package mpstatsozon

import (
	"fmt"
	"sort"
	"strings"
)

// Phase — имя фазы прогона Ozon-ветки (зеркало WB pkg/mpstats/phases.go,
// этапы O1–O4). Имена стабильны навсегда: контракт между yaml-конфигами,
// CLI-флагом --phases и журналом mpstats_ozon_runs.
type Phase string

// Реестр фаз (10, зеркало WB; O1–O3 исполняют нишевые фазы (by_date, items,
// sellers, keywords) + справочник/мост, O4 — категорийные фазы (справочник
// категорий, мост категория→ниши, недельные бакеты, продавцы категорий),
// keyword_frequency/item_keywords объявлены для O5).
const (
	PhaseNichesByDate     Phase = "niches_by_date"    // /niche/by_date
	PhaseNicheItems       Phase = "niche_items"       // /niche/items
	PhaseNicheSellers     Phase = "niche_sellers"     // O2: /niche/sellers
	PhaseNicheKeywords    Phase = "niche_keywords"    // O3: /niche/keywords
	PhaseCategoriesList   Phase = "categories_list"   // O4: /category/list
	PhaseNicheCategories  Phase = "niche_categories"  // O4: /category/niches (мост)
	PhaseCategoryDaily    Phase = "category_daily"    // O4: /category/by_date
	PhaseCategorySellers  Phase = "category_sellers"  // O4: /category/sellers
	PhaseKeywordFrequency Phase = "keyword_frequency" // O5: /keywords/frequency
	PhaseItemKeywords     Phase = "item_keywords"     // O5: /items/{id}/keywords
)

// PhaseSetFull — имя зашитого набора «полный прогон» (все 10 фаз).
const PhaseSetFull = "full"

// builtinPhaseSets — canonical-наборы: зашиты в резолвере и доступны даже в
// конфиге без блока phases. yaml может ДОБАВЛЯТЬ свои наборы; при совпадении
// имени приоритет у yaml. Канонический порядок = порядок исполнения.
var builtinPhaseSets = map[string][]Phase{
	"catchup": {PhaseNichesByDate, PhaseNicheItems, PhaseNicheSellers, PhaseNicheKeywords,
		PhaseKeywordFrequency, PhaseItemKeywords},
	"positions": {PhaseNichesByDate, PhaseNicheItems, PhaseNicheSellers, PhaseNicheKeywords},
	"nofocus": {PhaseNicheCategories, PhaseCategoryDaily, PhaseCategorySellers,
		PhaseKeywordFrequency, PhaseItemKeywords},
	"nocategories": {PhaseCategoriesList, PhaseNicheCategories, PhaseCategoryDaily, PhaseCategorySellers,
		PhaseKeywordFrequency, PhaseItemKeywords},
}

// allPhases — реестр в каноническом порядке.
var allPhases = []Phase{
	PhaseNichesByDate,
	PhaseNicheItems,
	PhaseNicheSellers,
	PhaseNicheKeywords,
	PhaseCategoriesList,
	PhaseNicheCategories,
	PhaseCategoryDaily,
	PhaseCategorySellers,
	PhaseKeywordFrequency,
	PhaseItemKeywords,
}

// AllPhases возвращает реестр фаз в каноническом порядке (копия).
func AllPhases() []Phase { return append([]Phase(nil), allPhases...) }

// PhaseSet — набор фаз прогона: нулевое значение = полный набор.
type PhaseSet struct {
	Name     string
	disabled map[Phase]bool
}

// Skip сообщает, отключена ли фаза этим набором.
func (ps PhaseSet) Skip(p Phase) bool { return ps.disabled[p] }

// Disabled возвращает имена отключённых фаз в порядке реестра (nil = полный).
func (ps PhaseSet) Disabled() []string {
	var out []string
	for _, p := range allPhases {
		if ps.disabled[p] {
			out = append(out, string(p))
		}
	}
	return out
}

// Label — имя набора для журнала и Done-строки (пустое имя = full).
func (ps PhaseSet) Label() string {
	if ps.Name == "" {
		return PhaseSetFull
	}
	return ps.Name
}

// ResolvePhases выбирает набор фаз: приоритет cliName > yamlDefault; пустое
// имя — полный прогон (full, зашит). Наборы ищутся сначала в yaml
// (mpstats.phases.sets), затем среди зашитых canonical. Опечатка в имени
// набора или фазы — ошибка со списком допустимых значений; разлука пары окна
// доли {category_daily, category_sellers} ровно одним skip'ом — тоже ошибка.
// Всё — fail-fast до любых HTTP-запросов.
func ResolvePhases(cliName, yamlDefault string, sets map[string][]string) (PhaseSet, error) {
	if _, dup := sets[PhaseSetFull]; dup {
		return PhaseSet{}, fmt.Errorf("набор фаз %q зашит (полный прогон, без скипов), определять его в yaml запрещено", PhaseSetFull)
	}

	name := cliName
	if name == "" {
		name = yamlDefault
	}
	if name == "" || name == PhaseSetFull {
		return PhaseSet{Name: PhaseSetFull}, nil
	}

	skip, fromYaml := sets[name]
	if !fromYaml {
		if builtin, ok := builtinPhaseSets[name]; ok {
			skip = make([]string, len(builtin))
			for i, p := range builtin {
				skip[i] = string(p)
			}
		} else {
			return PhaseSet{}, fmt.Errorf("неизвестный набор фаз %q; допустимы: %s",
				name, strings.Join(validSetNames(sets), ", "))
		}
	}

	known := make(map[Phase]bool, len(allPhases))
	for _, p := range allPhases {
		known[p] = true
	}
	disabled := make(map[Phase]bool, len(skip))
	for _, s := range skip {
		p := Phase(s)
		if !known[p] {
			names := make([]string, len(allPhases))
			for i, ph := range allPhases {
				names[i] = string(ph)
			}
			return PhaseSet{}, fmt.Errorf("неизвестная фаза %q в наборе %q; допустимы: %s", s, name, strings.Join(names, ", "))
		}
		disabled[p] = true
	}
	// Пара окна доли: числитель и знаменатель приходят парой
	// category_daily + category_sellers одного окна d1-d2 — разлучение
	// запрещено на уровне резолвера (скипайте обе или ни одну).
	if disabled[PhaseCategoryDaily] != disabled[PhaseCategorySellers] {
		return PhaseSet{}, fmt.Errorf(
			"набор %q разлучает пару окна доли: category_daily и category_sellers скипайте обе или ни одну", name)
	}
	return PhaseSet{Name: name, disabled: disabled}, nil
}

// validSetNames — имена допустимых наборов для сообщений об ошибке.
func validSetNames(sets map[string][]string) []string {
	seen := map[string]bool{PhaseSetFull: true}
	names := []string{PhaseSetFull}
	for n := range builtinPhaseSets {
		if !seen[n] {
			seen[n] = true
			names = append(names, n)
		}
	}
	for n := range sets {
		if !seen[n] {
			seen[n] = true
			names = append(names, n)
		}
	}
	sort.Strings(names)
	return names
}

package mpstats

import (
	"fmt"
	"sort"
	"strings"
)

// Phase — имя фазы прогона (P4.1, план kb/49). Имена стабильны навсегда:
// это контракт между yaml-конфигами, CLI-флагом --phases, журналом
// mpstats_runs и внешними системами (ARM_AI) — см. docs/mpstats_api/phase-registry.md.
type Phase string

// Реестр фаз (8). Фаза A (справочник предметов + матчинг) — НЕ фаза:
// исполняется всегда (≈3 запроса, гейт свежести встроен).
const (
	PhaseSubjectsByDate    Phase = "subjects_by_date"   // B: subject/by_date
	PhaseItems             Phase = "items"              // B: subject/items
	PhaseSellers           Phase = "sellers"            // B: subject/sellers
	PhaseKeywords          Phase = "keywords"           // B: subject/keywords
	PhaseCategoriesList    Phase = "categories_list"    // C1: /category/list
	PhaseSubjectCategories Phase = "subject_categories" // C2: subject/categories (мост)
	PhaseCategoryDaily     Phase = "category_daily"     // C3: category/by_date
	PhaseCategorySellers   Phase = "category_sellers"   // C3: category/sellers
)

// PhaseSetFull — имя зашитого набора «полный прогон» (все 8 фаз, без скипов).
const PhaseSetFull = "full"

// builtinPhaseSets — canonical-наборы (план P4.1): зашиты в резолвере и
// доступны даже в конфиге без блока phases — иначе legacy-адаптер
// (categories_enabled=false → nocategories) не работал бы на старых конфигах
// (золотой кейс 5, phase-registry.md §9) и смоуки требовали бы полного yaml.
// Блок phases в canonical-конфиге дублирует их 1:1; yaml может ДОБАВЛЯТЬ
// свои наборы — при совпадении имени приоритет у yaml (расширение).
var builtinPhaseSets = map[string][]Phase{
	"catchup":      {PhaseSubjectsByDate, PhaseItems, PhaseSellers, PhaseKeywords},
	"positions":    {PhaseSubjectsByDate, PhaseItems, PhaseSellers, PhaseKeywords},
	"nofocus":      {PhaseSubjectCategories, PhaseCategoryDaily, PhaseCategorySellers},
	"nocategories": {PhaseCategoriesList, PhaseSubjectCategories, PhaseCategoryDaily, PhaseCategorySellers},
}

// allPhases — реестр в каноническом порядке (порядок фиксирован: в нём
// выдаются Disabled() и списки в ошибках резолвера).
var allPhases = []Phase{
	PhaseSubjectsByDate,
	PhaseItems,
	PhaseSellers,
	PhaseKeywords,
	PhaseCategoriesList,
	PhaseSubjectCategories,
	PhaseCategoryDaily,
	PhaseCategorySellers,
}

// AllPhases возвращает реестр фаз в каноническом порядке (копия).
func AllPhases() []Phase { return append([]Phase(nil), allPhases...) }

// PhaseSet — набор фаз прогона: нулевое значение = полный набор (все фазы
// исполняются). disabled — фазы, скипнутые именованным набором.
type PhaseSet struct {
	Name     string
	disabled map[Phase]bool
}

// Skip сообщает, отключена ли фаза этим набором.
func (ps PhaseSet) Skip(p Phase) bool { return ps.disabled[p] }

// Disabled возвращает имена отключённых фаз в порядке реестра (nil = полный
// набор) — для DownloadResult.PhasesDisabled, Done-строки и заголовка CLI.
func (ps PhaseSet) Disabled() []string {
	var out []string
	for _, p := range allPhases {
		if ps.disabled[p] {
			out = append(out, string(p))
		}
	}
	return out
}

// Label — имя набора для журнала mpstats_runs и Done-строки (пустое имя
// нулевого значения отображается как full).
func (ps PhaseSet) Label() string {
	if ps.Name == "" {
		return PhaseSetFull
	}
	return ps.Name
}

// ResolvePhases выбирает набор фаз: приоритет cliName > yamlDefault; пустое
// имя — полный прогон (full, зашит). Наборы ищутся сначала в yaml
// (mpstats.phases.sets), затем среди зашитых canonical (catchup/positions/
// nofocus/nocategories — для конфигов без блока phases). Опечатка в имени
// набора или фазы в skip-листе — ошибка со списком допустимых значений;
// разлука пары окна доли {category_daily, category_sellers} ровно одним
// skip'ом — тоже ошибка (F1, P4.2). Всё — fail-fast до любых HTTP-запросов.
func ResolvePhases(cliName, yamlDefault string, sets map[string][]string) (PhaseSet, error) {
	// full зашит: переопределение в yaml — конфликт с гарантированной
	// семантикой «полный прогон», отвергаем сразу.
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
	// F1 (kb/49, P4.2): числитель и знаменатель доли категории приходят
	// парой category_daily + category_sellers одного окна d1-d2; набор,
	// разлучающий пару, молча оставляет долю неконсистентной (знаменатель
	// неполный → доля завышена без ошибки). Разлучение запрещено на уровне
	// резолвера: скипайте обе или ни одну (раньше был warn в прогонах —
	// золотой кейс 7 phase-registry.md §9).
	if disabled[PhaseCategoryDaily] != disabled[PhaseCategorySellers] {
		return PhaseSet{}, fmt.Errorf(
			"набор %q разлучает пару окна доли (F1): category_daily и category_sellers скипайте обе или ни одну", name)
	}
	return PhaseSet{Name: name, disabled: disabled}, nil
}

// validSetNames — имена допустимых наборов для сообщений об ошибке: зашитый
// full + canonical-наборы + yaml-наборы (без дублей, сортировка).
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

package config

import (
	"os"
	"path/filepath"
	"testing"
)

// writeMpStatsCfg кладёт yaml во временную папку и возвращает путь.
func writeMpStatsCfg(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "mpstats.yaml")
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestMpStatsPhasesYAML(t *testing.T) {
	// Блок mpstats.phases: default + sets (структура из плана P4.1).
	path := writeMpStatsCfg(t, `
mpstats:
  window_days: 28
  phases:
    default: full
    sets:
      catchup:      {skip: [subjects_by_date, items, sellers, keywords]}
      nofocus:      {skip: [subject_categories, category_daily, category_sellers]}
      nocategories: {skip: [categories_list, subject_categories, category_daily, category_sellers]}
`)
	var cfg struct {
		MpStats MpStatsConfig `yaml:"mpstats"`
	}
	if err := LoadYAML(path, &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.MpStats.Phases == nil {
		t.Fatal("блок phases должен читаться")
	}
	if cfg.MpStats.Phases.Default != "full" {
		t.Errorf("default = %q, want full", cfg.MpStats.Phases.Default)
	}
	if len(cfg.MpStats.Phases.Sets) != 3 {
		t.Fatalf("sets = %d, want 3", len(cfg.MpStats.Phases.Sets))
	}
	catchup := cfg.MpStats.Phases.Sets["catchup"]
	if len(catchup.Skip) != 4 || catchup.Skip[0] != "subjects_by_date" || catchup.Skip[3] != "keywords" {
		t.Errorf("catchup.skip = %v", catchup.Skip)
	}
	// PhaseSets — карта для резолвера.
	sets := cfg.MpStats.PhaseSets()
	if sets["nofocus"][0] != "subject_categories" || len(sets["nocategories"]) != 4 {
		t.Errorf("PhaseSets() = %v", sets)
	}
}

func TestMpStatsPhasesAbsent(t *testing.T) {
	// Конфиг без блока phases (включая старые конфиги с legacy-ключами):
	// Phases == nil, PhaseSets() == nil — полный набор через legacy/CLI.
	path := writeMpStatsCfg(t, `
mpstats:
  window_days: 28
  subject_ttl_days: 7
`)
	var cfg struct {
		MpStats MpStatsConfig `yaml:"mpstats"`
	}
	if err := LoadYAML(path, &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.MpStats.Phases != nil {
		t.Errorf("Phases = %+v, want nil", cfg.MpStats.Phases)
	}
	if sets := cfg.MpStats.PhaseSets(); sets != nil {
		t.Errorf("PhaseSets() = %v, want nil", sets)
	}
}

func TestMpStatsCategoryAllowlistYAML(t *testing.T) {
	// category_allowlist (P4.2): доп. категории фокуса C3 поверх топа
	// max_categories. Дефолта нет — GetDefaults список не трогает.
	path := writeMpStatsCfg(t, `
mpstats:
  max_categories: 200
  category_allowlist:
    - "Аксессуары/Перчатки и варежки"
    - "Аксессуары/Перчатки и варежки/Перчатки"
`)
	var cfg struct {
		MpStats MpStatsConfig `yaml:"mpstats"`
	}
	if err := LoadYAML(path, &cfg); err != nil {
		t.Fatal(err)
	}
	if got := cfg.MpStats.CategoryAllowlist; len(got) != 2 ||
		got[0] != "Аксессуары/Перчатки и варежки" || got[1] != "Аксессуары/Перчатки и варежки/Перчатки" {
		t.Errorf("category_allowlist = %v", got)
	}
	// Блока нет → nil; GetDefaults не подставляет дефолт (пусто = только топ).
	path = writeMpStatsCfg(t, "mpstats:\n  window_days: 28\n")
	var cfg2 struct {
		MpStats MpStatsConfig `yaml:"mpstats"`
	}
	if err := LoadYAML(path, &cfg2); err != nil {
		t.Fatal(err)
	}
	if cfg2.MpStats.CategoryAllowlist != nil {
		t.Errorf("без блока category_allowlist должен быть nil: %v", cfg2.MpStats.CategoryAllowlist)
	}
	if def := cfg2.MpStats.GetDefaults(); def.CategoryAllowlist != nil {
		t.Errorf("GetDefaults не должен задавать category_allowlist: %v", def.CategoryAllowlist)
	}
}

func TestMpStatsLegacyFlagsBeforeDefaults(t *testing.T) {
	// Legacy-поля читаются из yaml указателями: «явно false» обязан быть
	// отличим от «не задано» ДО GetDefaults (и сохраниться ПОСЛЕ).
	path := writeMpStatsCfg(t, `
mpstats:
  categories_enabled: false
`)
	var cfg struct {
		MpStats MpStatsConfig `yaml:"mpstats"`
	}
	if err := LoadYAML(path, &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.MpStats.CategoriesEnabled == nil || *cfg.MpStats.CategoriesEnabled {
		t.Fatalf("явный false из yaml: %+v", cfg.MpStats.CategoriesEnabled)
	}
	if cfg.MpStats.CategoryRollupEnabled != nil {
		t.Errorf("незаданный rollup до GetDefaults должен быть nil: %+v", cfg.MpStats.CategoryRollupEnabled)
	}
	// GetDefaults: nil → true, явный false остаётся false.
	def := cfg.MpStats.GetDefaults()
	if def.CategoryRollupEnabled == nil || !*def.CategoryRollupEnabled {
		t.Errorf("незаданный rollup после GetDefaults = %+v, want true", def.CategoryRollupEnabled)
	}
	if def.CategoriesEnabled == nil || *def.CategoriesEnabled {
		t.Errorf("явный false затёрт дефолтом: %+v", def.CategoriesEnabled)
	}
}

func TestMpStatsPhaseDBlockYAMLAndDefaults(t *testing.T) {
	// Блок D (P5, план §5): ключи читаются из yaml; GetDefaults подставляет
	// дефолты только числам — списки (watchlist/allowlist) дефолта не имеют
	// (пусто = только автотопы/топ; наполнение — решение владельца).
	path := writeMpStatsCfg(t, `
mpstats:
  keywords_watchlist:
    - "перчатки"
    - "школьный комбинезон"
  keyword_seed_top_per_subject: 3
  keywords_max_words: 600
  keyword_frequency_ttl_days: 7
  item_keywords_top_skus: 200
  item_keywords_sku_allowlist:
    - 162301001
  item_keywords_max_pages: 2
  item_keywords_ttl_days: 7
`)
	var cfg struct {
		MpStats MpStatsConfig `yaml:"mpstats"`
	}
	if err := LoadYAML(path, &cfg); err != nil {
		t.Fatal(err)
	}
	if got := cfg.MpStats.KeywordsWatchlist; len(got) != 2 || got[0] != "перчатки" {
		t.Errorf("keywords_watchlist = %v", got)
	}
	if got := cfg.MpStats.ItemKeywordsSKUAllowlist; len(got) != 1 || got[0] != 162301001 {
		t.Errorf("item_keywords_sku_allowlist = %v", got)
	}

	// Дефолты: незаданные нули → значения плана §5.
	path = writeMpStatsCfg(t, "mpstats:\n  window_days: 28\n")
	var cfg2 struct {
		MpStats MpStatsConfig `yaml:"mpstats"`
	}
	if err := LoadYAML(path, &cfg2); err != nil {
		t.Fatal(err)
	}
	def := cfg2.MpStats.GetDefaults()
	if def.KeywordSeedTopPerSubject != 3 || def.KeywordsMaxWords != 600 || def.KeywordFrequencyTTLDays != 7 {
		t.Errorf("D1 дефолты: top=%d max=%d ttl=%d, want 3/600/7",
			def.KeywordSeedTopPerSubject, def.KeywordsMaxWords, def.KeywordFrequencyTTLDays)
	}
	if def.ItemKeywordsTopSKUs != 200 || def.ItemKeywordsMaxPages != 2 || def.ItemKeywordsTTLDays != 7 {
		t.Errorf("D2 дефолты: top=%d pages=%d ttl=%d, want 200/2/7",
			def.ItemKeywordsTopSKUs, def.ItemKeywordsMaxPages, def.ItemKeywordsTTLDays)
	}
	if def.KeywordsWatchlist != nil || def.ItemKeywordsSKUAllowlist != nil {
		t.Errorf("списки D не должны получать дефолт: %v / %v",
			def.KeywordsWatchlist, def.ItemKeywordsSKUAllowlist)
	}
}

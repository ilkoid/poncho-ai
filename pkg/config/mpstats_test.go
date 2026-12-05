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

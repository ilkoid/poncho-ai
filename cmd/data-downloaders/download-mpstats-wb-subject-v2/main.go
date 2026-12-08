// download-mpstats-wb-subject-v2 — рыночный бенчмарк предмета WB из внешней
// аналитики MPStats.io (REST): справочник предметов, дневные агрегаты
// (/subject/by_date), топ-товары (/subject/items), топ-200 продавцов
// (/subject/sellers) и топ поисковые запросы ниши (/subject/keywords)
// за окно 28д по нашим ~256 предметам (public.cards)
// → RAW-таблицы mpstats_* в PostgreSQL.
//
// V2-архитектура: логика в pkg/mpstats/, это тонкий CLI-драйвер.
// PG-only (канон PG-first для новых загрузчиков; SQLite-ветки нет).
//
// Семантика (аудит kb/45): fbs=1 всегда; срез [d2−27, d2], d2=вчера;
// доля рынка = наш гросс (public.sales) / total предмета — считайте от
// mpstats_subject_daily.revenue, НЕ от топ-500.
//
// ⚠️ Mock safety: --mock использует MockSource+DiscardWriter — ноль API, ноль БД.
//
// Usage:
//
//	go run . --mock                                          # mock: нет API, нет БД
//	go run . --dry-run --pg-database wb_data_test            # реальный API, без записи
//	go run . --config config.yaml --limit-subjects 3         # смоук на 3 предметах
//	go run . --config ../.configs/download-all/download-mpstats-wb-subject-v2-PG.yaml  # прод (вручную!)
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/ilkoid/poncho-ai/pkg/config"
	"github.com/ilkoid/poncho-ai/pkg/dllog"
	"github.com/ilkoid/poncho-ai/pkg/mpstats"
	"github.com/ilkoid/poncho-ai/pkg/storage/postgres"
)

// Config — YAML-конфигурация утилиты.
type Config struct {
	MpStats config.MpStatsConfig   `yaml:"mpstats"`
	Storage config.V2StorageConfig `yaml:"storage"`
}

func main() {
	configPath := flag.String("config", "config.yaml", "Path to config.yaml")
	pgDatabase := flag.String("pg-database", "", "PostgreSQL database (overrides config/env)")
	mockMode := flag.Bool("mock", false, "Mock source + discard writer (no API, no DB)")
	dryRun := flag.Bool("dry-run", false, "Fetch data but skip DB writes")
	date := flag.String("date", "", "Snapshot date d2 YYYY-MM-DD (default: yesterday; «сегодня» сдвигается на вчера)")
	limitSubjects := flag.Int("limit-subjects", 0, "Process only first N matched subjects (smoke; 0 = all)")
	refreshSubjects := flag.Bool("refresh-subjects", false, "Force subject directory refresh (ignore TTL)")
	// Фазы (P4.1): один флаг — имя набора. Приоритет: CLI > mpstats.phases.default
	// > legacy-ключи yaml (categories_enabled/category_rollup_enabled, deprecated).
	phasesName := flag.String("phases", "", "Phase set name (full|catchup|positions|nofocus|nocategories or from yaml; default: mpstats.phases.default)")
	maxCategories := flag.Int("max-categories", 0, "Focus-set cap by Σrevenue weight (0 = config default 200)")
	// Allow-list фокуса C3 (P4.2): повторяемый флаг, значения ДОБАВЛЯЮТСЯ к
	// yaml-набору mpstats.category_allowlist (не заменяют его).
	var allowCategories repeatableFlag
	flag.Var(&allowCategories, "allow-category", "Extra C3 focus category path, repeatable (appends to mpstats.category_allowlist)")
	// Фазы D (P5): --allow-keyword добавляет целевые слова D1 к yaml
	// keywords_watchlist; --allow-sku — фокус-SKU D2 к yaml item_keywords_sku_allowlist.
	var allowKeywords repeatableFlag
	flag.Var(&allowKeywords, "allow-keyword", "Extra D1 frequency keyword, repeatable (appends to mpstats.keywords_watchlist)")
	var allowSKUs repeatableInt64Flag
	flag.Var(&allowSKUs, "allow-sku", "Extra D2 focus SKU nm_id, repeatable (appends to mpstats.item_keywords_sku_allowlist)")
	categoriesTTLDays := flag.Int("categories-ttl-days", 0, "Category dictionary TTL days (0 = config default 7)")
	subjectCategoriesTTLDays := flag.Int("subject-categories-ttl-days", 0, "Subject→categories bridge TTL days (0 = config default 7)")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	cfg, err := loadConfig(*configPath)
	if err != nil {
		log.Fatalf("config: %v", err)
	}
	// Legacy-адаптер (P4.1): deprecated-ключи читаются ДО GetDefaults — иначе
	// «явно false» неотличим от «не задано» (GetDefaults заполняет nil → true).
	legacyCategories := cfg.MpStats.CategoriesEnabled
	legacyRollup := cfg.MpStats.CategoryRollupEnabled
	cfg.MpStats = cfg.MpStats.GetDefaults()
	cfg.Storage = cfg.Storage.GetDefaults()
	cfg.Storage.Backend = "postgres" // PG-only
	if *pgDatabase != "" {
		cfg.Storage.PgDatabase = *pgDatabase
	}
	if *maxCategories > 0 {
		cfg.MpStats.MaxCategories = *maxCategories
	}
	// CLI --allow-category ДОБАВЛЯЕТ пути к yaml category_allowlist (P4.2).
	cfg.MpStats.CategoryAllowlist = append(cfg.MpStats.CategoryAllowlist, allowCategories...)
	// Фазы D (P5): CLI добавляет к yaml-спискам (симметрия --allow-category).
	cfg.MpStats.KeywordsWatchlist = append(cfg.MpStats.KeywordsWatchlist, allowKeywords...)
	cfg.MpStats.ItemKeywordsSKUAllowlist = append(cfg.MpStats.ItemKeywordsSKUAllowlist, allowSKUs...)
	if *categoriesTTLDays > 0 {
		cfg.MpStats.CategoriesTTLDays = *categoriesTTLDays
	}
	if *subjectCategoriesTTLDays > 0 {
		cfg.MpStats.SubjectCategoriesTTLDays = *subjectCategoriesTTLDays
	}

	// Резолв набора фаз: CLI --phases > mpstats.phases.default > legacy-ключи.
	// Legacy применяется только если ни CLI, ни phases.default не заданы;
	// оба ключа false → nocategories (полное отключение фазы C).
	yamlPhasesDefault := ""
	if cfg.MpStats.Phases != nil {
		yamlPhasesDefault = cfg.MpStats.Phases.Default
	}
	cliPhases := *phasesName
	if cliPhases == "" && yamlPhasesDefault == "" {
		switch {
		case legacyCategories != nil && !*legacyCategories:
			cliPhases = "nocategories"
			log.Printf("mpstats: legacy-ключ categories_enabled депрекирован, используйте --phases nocategories (набор применён)")
		case legacyRollup != nil && !*legacyRollup:
			cliPhases = "nofocus"
			log.Printf("mpstats: legacy-ключ category_rollup_enabled депрекирован, используйте --phases nofocus (набор применён)")
		}
	} else if (legacyCategories != nil && !*legacyCategories) || (legacyRollup != nil && !*legacyRollup) {
		// Конфликт: legacy задан, но приоритет выше у --phases/phases.default —
		// ключ молча съесть нельзя (аудит kb/49 F7a), предупреждаем.
		log.Printf("mpstats: legacy-ключи categories_enabled/category_rollup_enabled проигнорированы (приоритет --phases/phases.default выше); ключи депрекированы — уберите их из конфига")
	}
	phaseSet, err := mpstats.ResolvePhases(cliPhases, yamlPhasesDefault, cfg.MpStats.PhaseSets())
	if err != nil {
		log.Fatalf("phases: %v", err) // fail-fast: до любых API-запросов и БД
	}

	mps := cfg.MpStats
	dllog.PrintHeader("MPStats WB Subject Benchmark v2",
		dllog.HeaderField{Key: "Config", Value: *configPath},
		dllog.HeaderField{Key: "DB", Value: cfg.Storage.DisplayDB()},
		dllog.HeaderField{Key: "Window", Value: fmt.Sprintf("%dd", mps.WindowDays)},
		dllog.HeaderField{Key: "Top", Value: fmt.Sprintf("%d items · %d keywords", mps.TopItems, mps.TopKeywords)},
		dllog.HeaderField{Key: "Rate", Value: fmt.Sprintf("%d/min", mps.RateLimitPerMin)},
		dllog.HeaderField{Key: "Phases", Value: fmt.Sprintf("%s skip=[%s] max=%d ttl=%d/%dd",
			phaseSet.Name, strings.Join(phaseSet.Disabled(), ", "), mps.MaxCategories,
			mps.CategoriesTTLDays, mps.SubjectCategoriesTTLDays)},
		dllog.HeaderField{Key: "Retry", Value: fmt.Sprintf("hint+eps %dms · attempts %d · quota-abort %dmin",
			mps.RetryEpsilonMs, mps.RetryAttempts, mps.QuotaRetryAbortSec/60)},
		dllog.HeaderField{Key: "Mock", Value: fmt.Sprintf("%v", *mockMode)},
		dllog.HeaderField{Key: "DryRun", Value: fmt.Sprintf("%v", *dryRun)},
	)

	// ⚠️ Mock safety: writer создаётся только в НЕ-mock ветке.
	var writer mpstats.Writer
	var cleanup func()
	var source mpstats.Source
	if *mockMode {
		writer = mpstats.NewDiscardWriter()
		source = mpstats.NewMockSource()
		cleanup = func() {}
	} else {
		token := os.Getenv(mps.TokenEnv)
		if token == "" {
			log.Fatalf("токен MPStats пуст: задай env %s (файл .env, см. AGENTS.md)", mps.TokenEnv)
		}
		client := mpstats.NewClient(mpstats.ClientOptions{
			Token:      token,
			BaseURL:    mps.BaseURL,
			Timeout:    time.Duration(mps.TimeoutSeconds) * time.Second,
			Attempts:   mps.RetryAttempts,
			Epsilon:    time.Duration(mps.RetryEpsilonMs) * time.Millisecond,
			RatePerMin: mps.RateLimitPerMin,
			QuotaAbort: time.Duration(mps.QuotaRetryAbortSec) * time.Second,
		})
		source = mpstats.NewRESTSource(client)

		dsn, err := cfg.Storage.GetEffectiveDSN()
		if err != nil {
			log.Fatalf("postgres DSN: %v", err)
		}
		pool, err := postgres.NewPool(ctx, dsn)
		if err != nil {
			log.Fatalf("postgres pool: %v", err)
		}
		repo := postgres.NewPgMpStatsRepo(pool.DB())
		if err := repo.InitSchema(ctx); err != nil {
			pool.Close()
			log.Fatalf("postgres schema: %v", err)
		}
		writer = repo
		cleanup = pool.Close
	}
	defer cleanup()

	opts := mpstats.DownloadOptions{
		Date:             *date,
		WindowDays:       mps.WindowDays,
		TopItems:         mps.TopItems,
		TopKeywords:      mps.TopKeywords,
		SubjectTTLDays:   mps.SubjectTTLDays,
		RefreshSubjects:  *refreshSubjects,
		LimitSubjects:    *limitSubjects,
		SubjectOverrides: mps.SubjectOverrides,
		DryRun:           *dryRun,
		// Фазы (P4.1): набор из резолвера (CLI > yaml > legacy).
		Phases:                   phaseSet,
		MaxCategories:            mps.MaxCategories,
		CategoryAllowlist:        mps.CategoryAllowlist,
		CategoriesTTLDays:        mps.CategoriesTTLDays,
		SubjectCategoriesTTLDays: mps.SubjectCategoriesTTLDays,
		// Фазы D (P5): семантика поиска.
		KeywordsWatchlist:        mps.KeywordsWatchlist,
		KeywordSeedTopPerSubject: mps.KeywordSeedTopPerSubject,
		KeywordsMaxWords:         mps.KeywordsMaxWords,
		KeywordFrequencyTTLDays:  mps.KeywordFrequencyTTLDays,
		ItemKeywordsTopSKUs:      mps.ItemKeywordsTopSKUs,
		ItemKeywordsSKUAllowlist: mps.ItemKeywordsSKUAllowlist,
		ItemKeywordsMaxPages:     mps.ItemKeywordsMaxPages,
		ItemKeywordsTTLDays:      mps.ItemKeywordsTTLDays,
		OnProgress: func() func(string) {
			var n int
			start := time.Now()
			return func(msg string) {
				n++
				dllog.Progress(n, 0, "mpstats", msg, start)
			}
		}(),
	}

	dl, err := mpstats.NewDownloader(source, writer, opts)
	if err != nil {
		log.Fatalf("downloader: %v", err)
	}
	result, err := dl.Run(ctx)

	dllog.Done(result.Duration,
		"phases=%s "+
			"subjects=%d (fresh=%v) matched=%d ambiguous=%d unmatched=%d daily=%d items=%d sellers=%d keywords=%d "+
			"categories=%d subjects_link=%d cat_daily=%d cat_sellers=%d aliases=%d "+
			"kw_words=%d kw_rows=%d item_skus=%d item_kw=%d item_pos=%d item_vis=%d errors=%d "+
			"disabled=[%s] ttl_skipped=[%s]",
		phaseSet.Label(),
		result.SubjectsLoaded, result.SubjectsFresh, result.Matched, result.Ambiguous,
		result.Unmatched, result.DailyRows, result.ItemRows, result.SellerRows, result.KeywordRows,
		result.CategoryRows, result.SubjectCategoryRows, result.CategoryDailyRows,
		result.CategorySellerRows, result.CategoryAliasRows,
		result.KeywordWords, result.KeywordFreqRows, result.ItemSkus,
		result.ItemKeywordRows, result.ItemKeywordPosRows, result.ItemVisibilityRows, result.Errors,
		strings.Join(result.PhasesDisabled, ", "), strings.Join(result.PhasesTTLSkipped, ", "))

	if err != nil {
		log.Fatalf("download: %v", err)
	}
	if result.Errors > 0 {
		log.Fatalf("honest FAIL: %d errors during download", result.Errors)
	}
}

func loadConfig(path string) (*Config, error) {
	var cfg Config
	if err := config.LoadYAML(path, &cfg); err != nil {
		return nil, err
	}
	return &cfg, nil
}

// repeatableFlag — повторяемый строковый флаг: каждое вхождение добавляет
// значение (--allow-category a --allow-category b → [a, b]). flag.FlagSet
// повторные -x не аккумулирует сам — только через flag.Var.
type repeatableFlag []string

func (f *repeatableFlag) String() string { return strings.Join(*f, ", ") }

func (f *repeatableFlag) Set(v string) error {
	*f = append(*f, v)
	return nil
}

// repeatableInt64Flag — повторяемый числовой флаг (--allow-sku 1 --allow-sku 2
// → [1, 2]); клона repeatableFlag для nm_id (P5).
type repeatableInt64Flag []int64

func (f *repeatableInt64Flag) String() string {
	parts := make([]string, len(*f))
	for i, v := range *f {
		parts[i] = fmt.Sprint(v)
	}
	return strings.Join(parts, ", ")
}

func (f *repeatableInt64Flag) Set(v string) error {
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return fmt.Errorf("--allow-sku: %q — ожидается целочисленный nm_id: %w", v, err)
	}
	*f = append(*f, n)
	return nil
}

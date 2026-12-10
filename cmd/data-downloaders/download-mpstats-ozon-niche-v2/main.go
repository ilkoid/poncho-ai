// download-mpstats-ozon-niche-v2 — рыночный бенчмарк ниши Ozon из внешней
// аналитики MPStats.io (REST analytics/v1/oz), этапы O1–O5 (09–10.12, зеркало
// download-mpstats-wb-subject-v2): справочник ниш (/niche/list), карточка
// ниши с мостом к нашим WB-предметам (/niche/{id} → wb_subjects), агрегаты
// ниши (/niche/by_date), топ-товаров (/niche/items), продавцов (/niche/sellers),
// поисковые запросы (/niche/keywords) за окно 28д по фокус-набору ниш
// (mpstats.niche_allowlist), категорийный контур O4: справочник
// категорий (/category/list), мост категория→ниши (/category/niches),
// недельные бакеты (/category/by_date) и топ-200 продавцов (/category/sellers)
// по области «предки фокуса ниш ∪ category_allowlist», а также семантика
// поиска O5: ряд частотности слов (/keywords/frequency) и слова/позиции
// фокус-SKU (/items/{id}/keywords)
// → RAW-таблицы raw.ozon_mpstats_* в ОТДЕЛЬНОЙ Ozon-БД (ozon_data_prod/test).
//
// V2-архитектура: логика в pkg/mpstatsozon/, это тонкий CLI-драйвер.
// PG-only. Правило доменов: WB-данные и Ozon-данные — РАЗНЫЕ базы.
//
// Семантика: fbs НЕ передаётся (на Ozon FBO-данные настоящие); срез
// [d2−27, d2], d2=вчера; Ozon-квота — отдельный пул ozon_external.
//
// ⚠️ Mock safety: --mock = MockSource + DiscardWriter — ноль API, ноль БД.
//
// Usage:
//
//	go run . --mock                                        # mock: нет API, нет БД
//	go run . --dry-run --pg-database ozon_data_test        # реальный API, без записи
//	go run . --config config.yaml --limit-niches 1         # смоук на 1 нише
//	go run . --config config.yaml --limit-categories 2     # смоук категорийного контура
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
	"github.com/ilkoid/poncho-ai/pkg/mpstatsozon"
	"github.com/ilkoid/poncho-ai/pkg/storage/postgres"
	"gopkg.in/yaml.v3"
)

// Config — YAML-конфигурация утилиты.
type Config struct {
	MpStats config.MpStatsOzonConfig `yaml:"mpstats"`
	Storage config.V2StorageConfig   `yaml:"storage"`
}

func main() {
	configPath := flag.String("config", "config.yaml", "Path to config.yaml")
	pgDatabase := flag.String("pg-database", "", "PostgreSQL database (overrides config/env; Ozon: ozon_data_test/prod)")
	mockMode := flag.Bool("mock", false, "Mock source + discard writer (no API, no DB)")
	dryRun := flag.Bool("dry-run", false, "Fetch data but skip DB writes")
	date := flag.String("date", "", "Snapshot date d2 YYYY-MM-DD (default: yesterday; «сегодня» сдвигается на вчера)")
	limitNiches := flag.Int("limit-niches", 0, "Process only first N focus niches (smoke; 0 = all)")
	phasesName := flag.String("phases", "", "Phase set name (full|catchup|positions|nofocus|nocategories or from yaml; default: mpstats.phases.default)")
	topItems := flag.Int("top-items", 0, "Top items per niche to save (0 = config default 1000)")
	topKeywords := flag.Int("top-keywords", 0, "Top keywords per niche to save (0 = config default 1000; cap 5000)")
	refreshNiches := flag.Bool("refresh-niches", false, "Перекачать справочник ниш даже при свежем по TTL (niches_ttl_days)")
	// Категорийный контур O4.
	limitCategories := flag.Int("limit-categories", 0, "Process only first N bridge categories and focus categories (smoke; 0 = all)")
	refreshCategories := flag.Bool("refresh-categories", false, "Перекачать справочник категорий даже при свежем по TTL (categories_ttl_days)")
	var allowCategories repeatableFlag
	flag.Var(&allowCategories, "allow-category", "Extra category path for the O4 bridge/focus, repeatable (appends to mpstats.category_allowlist)")
	// Блок D O5 (семантика поиска).
	refreshKeywords := flag.Bool("refresh-keywords", false, "Перекачать ряд частотности и слова SKU мимо TTL (keyword_frequency_ttl_days/item_keywords_ttl_days)")
	var allowWords repeatableFlag
	flag.Var(&allowWords, "allow-word", "Extra D1 keyword, repeatable (appends to mpstats.keywords_watchlist)")
	var allowSKUs int64ListFlag
	flag.Var(&allowSKUs, "allow-sku", "Extra D2 SKU nm_id (int64), repeatable (appends to mpstats.item_keywords_sku_allowlist)")
	flag.Parse()

	cfg, err := loadConfig(*configPath)
	if err != nil {
		log.Fatalf("config: %v", err)
	}

	// Намерение по базе фиксируем ДО GetDefaults: env PGDATABASE перекрывает
	// yaml pg_database молча (pgconfig.go), для Ozon-ветки это недопустимо —
	// иначе VerifyDatabase сравнивал бы env с env, и защита от записи Ozon-
	// данных в чужую БД не работала бы. wantDB — база из флага или yaml.
	// Проверка пустоты и env-гард — только в non-mock ветке ниже: --mock
	// обязан работать без настроек БД и не зависеть от ambient PGDATABASE.
	yamlDB := cfg.Storage.PgDatabase
	wantDB := *pgDatabase
	if wantDB == "" {
		wantDB = yamlDB
	}

	cfg.MpStats = cfg.MpStats.GetDefaults()
	cfg.Storage = cfg.Storage.GetDefaults()
	cfg.Storage.Backend = "postgres" // PG-only (канон PG-first для новых загрузчиков)

	if *pgDatabase != "" {
		cfg.Storage.PgDatabase = *pgDatabase
	}

	if *topItems > 0 {
		cfg.MpStats.TopItems = *topItems
	}
	if *topKeywords > 0 {
		cfg.MpStats.TopKeywords = *topKeywords
	}
	// CLI --allow-category ДОБАВЛЯЕТ пути к yaml category_allowlist (не заменяет).
	cfg.MpStats.CategoryAllowlist = append(cfg.MpStats.CategoryAllowlist, allowCategories...)
	// O5: --allow-word/--allow-sku ДОБАВЛЯЮТ к yaml-спискам (не заменяют).
	cfg.MpStats.KeywordsWatchlist = append(cfg.MpStats.KeywordsWatchlist, allowWords...)
	cfg.MpStats.ItemKeywordsSKUAllowlist = append(cfg.MpStats.ItemKeywordsSKUAllowlist, allowSKUs...)

	// Резолв набора фаз: CLI > mpstats.phases.default > full.
	phases, err := mpstatsozon.ResolvePhases(*phasesName, phasesDefault(cfg), cfg.MpStats.PhaseSets())
	if err != nil {
		log.Fatalf("phases: %v", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	started := time.Now()
	dllog.PrintHeader("MPStats Ozon Niche Benchmark v2", dllog.HeaderField{Key: "DB", Value: cfg.Storage.DisplayDB()})

	opts := mpstatsozon.DownloadOptions{
		Date:              *date,
		WindowDays:        cfg.MpStats.WindowDays,
		GroupBy:           cfg.MpStats.GroupBy,
		TopItems:          cfg.MpStats.TopItems,
		TopKeywords:       cfg.MpStats.TopKeywords,
		NicheAllowlist:    cfg.MpStats.NicheAllowlist,
		NichesTTLDays:     cfg.MpStats.NichesTTLDays,
		RefreshNiches:     *refreshNiches,
		MaxCategories:     cfg.MpStats.MaxCategories,
		CategoriesTTLDays: cfg.MpStats.CategoriesTTLDays,
		RefreshCategories: *refreshCategories,
		CategoryAllowlist: cfg.MpStats.CategoryAllowlist,
		LimitCategories:   *limitCategories,

		// Блок D O5.
		KeywordsMaxWords:         cfg.MpStats.KeywordsMaxWords,
		KeywordSeedTopPerNiche:   cfg.MpStats.KeywordSeedTopPerNiche,
		KeywordsWatchlist:        cfg.MpStats.KeywordsWatchlist,
		KeywordFrequencyTTLDays:  cfg.MpStats.KeywordFrequencyTTLDays,
		ItemKeywordsTopSKUs:      cfg.MpStats.ItemKeywordsTopSKUs,
		ItemKeywordsTTLDays:      cfg.MpStats.ItemKeywordsTTLDays,
		ItemKeywordsSKUAllowlist: cfg.MpStats.ItemKeywordsSKUAllowlist,
		RefreshKeywords:          *refreshKeywords,

		Phases: phases,
		OnProgress: func(format string, args ...any) {
			dllog.Progress(0, 0, "ozon", fmt.Sprintf(format, args...), time.Now())
		},
	}

	// Фокус-набор ограничиваем для смоука.
	if *limitNiches > 0 && len(opts.NicheAllowlist) > *limitNiches {
		opts.NicheAllowlist = opts.NicheAllowlist[:*limitNiches]
	}

	var source mpstatsozon.Source
	var writer mpstatsozon.Writer
	cleanup := func() {}

	if *mockMode {
		source = mpstatsozon.NewMockSource()
		writer = mpstatsozon.NewDiscardWriter()
	} else {
		if wantDB == "" {
			log.Fatalf("storage.pg_database не задан: укажите базу (ozon_data_test/ozon_data_prod) в config.yaml или флагом --pg-database (env PGDATABASE для Ozon-ветки не принимается)")
		}
		// Гард env PGDATABASE: GetEffectiveDSN повторно зовёт GetDefaults и
		// применяет env последним — перекрывает даже флаг. При расхождении с
		// целевой базой падаем до подключения: Ozon-данные в чужую БД не должны.
		if envDB := os.Getenv("PGDATABASE"); envDB != "" && envDB != wantDB {
			log.Fatalf("env PGDATABASE=%q расходится с целевой базой %q (config/--pg-database) — для Ozon-ветки это запрещено (уберите PGDATABASE из окружения)", envDB, wantDB)
		}
		token := os.Getenv(cfg.MpStats.TokenEnv)
		if token == "" {
			log.Fatalf("токен MPStats не найден: env %s пуст (секрет только в .env)", cfg.MpStats.TokenEnv)
		}
		client := mpstats.NewClient(mpstats.ClientOptions{
			Token:      token,
			BaseURL:    cfg.MpStats.BaseURL,
			Timeout:    time.Duration(cfg.MpStats.TimeoutSeconds) * time.Second,
			Attempts:   cfg.MpStats.RetryAttempts,
			Epsilon:    time.Duration(cfg.MpStats.RetryEpsilonMs) * time.Millisecond,
			RatePerMin: cfg.MpStats.RateLimitPerMin,
			QuotaAbort: time.Duration(cfg.MpStats.QuotaRetryAbortSec) * time.Second,
		})
		source = mpstatsozon.NewRESTSource(client)

		dsn, err := cfg.Storage.GetEffectiveDSN()
		if err != nil {
			log.Fatalf("dsn: %v", err)
		}
		pool, err := postgres.NewPool(ctx, dsn)
		if err != nil {
			log.Fatalf("pg connect: %v", err)
		}
		cleanup = pool.Close
		if err := postgres.VerifyDatabase(ctx, pool.DB(), wantDB); err != nil {
			log.Fatalf("db check: %v", err)
		}
		if *dryRun {
			writer = mpstatsozon.NewDiscardWriter()
		} else {
			repo := postgres.NewPgMpStatsOzonRepo(pool.DB())
			if err := repo.InitSchema(ctx); err != nil {
				log.Fatalf("init schema: %v", err)
			}
			writer = repo
		}
	}
	defer cleanup()

	dl, err := mpstatsozon.NewDownloader(source, writer, opts)
	if err != nil {
		log.Fatalf("downloader: %v", err)
	}
	res, err := dl.Run(ctx)

	if res != nil {
		dllog.Done(time.Since(started), "ниш справочник=%d (total=%d) фокус=%d мост=%d by_date=%d товаров=%d продавцов=%d фраз=%d категорий=%d связей=%d cat_daily=%d cat_продавцов=%d слов D1=%d точек=%d SKU D2=%d слов D2=%d позиций=%d ошибок=%d набор=%s",
			res.NichesLoaded, res.NichesTotal, res.FocusedNiches, res.BridgeRows,
			res.DailyRows, res.ItemRows, res.SellerRows, res.KeywordRows,
			res.CategoryRows, res.CategoryNicheRows, res.CategoryDailyRows, res.CategorySellerRows,
			res.KeywordWords, res.KeywordFreqRows, res.ItemKeywordSkus, res.ItemKeywordRows,
			res.ItemKeywordPositionRows, res.Errors, phases.Label())
		for _, m := range res.ErrMessages {
			log.Printf("  err: %s", m)
		}
	}
	if err != nil {
		log.Fatalf("прогон: %v", err)
	}
	if res != nil && res.Errors > 0 {
		log.Fatalf("honest FAIL: %d ошибок ниш", res.Errors)
	}
}

// phasesDefault возвращает имя набора по умолчанию из yaml (пусто = full).
func phasesDefault(cfg Config) string {
	if cfg.MpStats.Phases == nil {
		return ""
	}
	return cfg.MpStats.Phases.Default
}

// loadConfig читает YAML-конфиг.
func loadConfig(path string) (Config, error) {
	var cfg Config
	b, err := os.ReadFile(path) //nolint:gosec // G304: путь --config задаёт оператор в CLI, не сетевой ввод
	if err != nil {
		return cfg, err
	}
	if err := yaml.Unmarshal(b, &cfg); err != nil {
		return cfg, fmt.Errorf("parse %s: %w", path, err)
	}
	return cfg, nil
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

// int64ListFlag — повторяемый int64-флаг (--allow-sku): каждое вхождение
// парсится в int64 и добавляется в список.
type int64ListFlag []int64

func (f *int64ListFlag) String() string {
	parts := make([]string, len(*f))
	for i, v := range *f {
		parts[i] = strconv.FormatInt(v, 10)
	}
	return strings.Join(parts, ", ")
}

func (f *int64ListFlag) Set(v string) error {
	id, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
	if err != nil {
		return fmt.Errorf("--allow-sku %q: %w", v, err)
	}
	*f = append(*f, id)
	return nil
}

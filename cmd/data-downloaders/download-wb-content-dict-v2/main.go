// download-wb-content-dict-v2 — справочник WB Content API в PostgreSQL (PG-only).
//
// Три ручки категории «Контент»: GET /content/v2/object/parent/all,
// GET /content/v2/object/all (offset/limit), GET /content/v2/object/charcs/{id}.
// Значения характеристик карточек не качаются — это словарь структуры.
//
// V2-архитектура: логика в pkg/contentdict/, это тонкий CLI-драйвер.
//
// Семантика снапшота (план r10):
//   - полный прогон (пустые parent_ids/subject_ids) — замена только через HWM
//     по трём измерениям, одной транзакцией «данные + HWM»;
//   - частичный прогон (непустой любой из effective-наборов) — без глобальных
//     удалений, scoped shrink-гард (--allow-shrink);
//   - --force-full — ре-бейзлайн HWM, требует пустых фильтров;
//   - parent_ids и subject_ids одновременно — запрещено (два раздельных прогона).
//
// ⚠️ Read-only домен: --apply/--stage отсутствуют (WB API Safety / MASS WRITES
// FORBIDDEN). ⚠️ Mock safety: --mock = MockSource + DiscardWriter, БД НЕ
// открывается вообще; фильтры игнорируются с предупреждением.
//
// Usage:
//
//	go run . --config config.yaml --mock                    # mock: нет API, нет БД
//	go run . --config config.yaml --dry-run                 # реальный API, HWM из БД, без записи
//	go run . --config config.yaml --parent-id 479           # частичный прогон одной категории
//	go run . --config cmd/.configs/download-all/download-wb-content-dict-v2-PG.yaml \
//	         --force-full                                  # полный ре-бейзлайн HWM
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
	"github.com/ilkoid/poncho-ai/pkg/contentdict"
	"github.com/ilkoid/poncho-ai/pkg/dllog"
	"github.com/ilkoid/poncho-ai/pkg/storage/postgres"
	"github.com/ilkoid/poncho-ai/pkg/wb"
)

// Config — YAML-конфигурация утилиты.
type Config struct {
	WB          config.WBClientConfig    `yaml:"wb"`
	ContentDict config.ContentDictConfig `yaml:"content_dict"`
	Storage     config.V2StorageConfig   `yaml:"storage"`
}

func main() {
	configPath := flag.String("config", "config.yaml", "Path to config.yaml")
	pgDatabase := flag.String("pg-database", "", "PostgreSQL database (overrides config; prod: wb_data_prod)")
	mockMode := flag.Bool("mock", false, "MockSource + DiscardWriter (no API, no DB)")
	dryRun := flag.Bool("dry-run", false, "Real API, DiscardWriter seeded with HWM from DB (no writes, no schema)")
	forceFull := flag.Bool("force-full", false, "Skip HWM gates (re-baseline); requires empty parent_ids/subject_ids")
	allowShrink := flag.Bool("allow-shrink", false, "Allow shrink of a partial-run scope")
	allowEmptyCharcs := flag.Bool("allow-empty-charcs", false, "Accept empty characteristics response (after 3 retries)")
	allowEmptySubjects := flag.Bool("allow-empty-subjects", false, "Accept empty subjects response (after 3 retries)")
	var parentIDs int64ListFlag
	flag.Var(&parentIDs, "parent-id", "Parent category id for a partial run, repeatable (appends to yaml parent_ids)")
	var subjectIDs int64ListFlag
	flag.Var(&subjectIDs, "subject-id", "Subject id for characteristics collect, repeatable (appends to yaml subject_ids)")
	flag.Parse()

	cfg, err := loadConfig(*configPath)
	if err != nil {
		log.Fatalf("config: %v", err)
	}

	// Намерение по базе фиксируем ДО GetDefaults: env PGDATABASE перекрывает
	// yaml pg_database молча (pgconfig.go), VerifyDatabase должен сравнивать
	// фактическую current_database() с намерением.
	yamlDB := cfg.Storage.PgDatabase
	wantDB := *pgDatabase
	if wantDB == "" {
		wantDB = yamlDB
	}

	// Канон 429-схемы новых загрузчиков: 10 попыток и ε=110мс, если YAML не
	// задал иное (WBClientConfig.GetDefaults иначе поставит исторические 3/0).
	if cfg.WB.RetryAttempts == 0 {
		cfg.WB.RetryAttempts = 10
	}
	if cfg.WB.RetryEpsilonMs == 0 {
		cfg.WB.RetryEpsilonMs = 110
	}
	cfg.WB = cfg.WB.GetDefaults()
	cfg.ContentDict = cfg.ContentDict.GetDefaults()
	cfg.Storage = cfg.Storage.GetDefaults()
	cfg.Storage.Backend = "postgres" // PG-only: SQLite-адаптера у домена нет
	if *pgDatabase != "" {
		cfg.Storage.PgDatabase = *pgDatabase
	}

	// Приоритет флагов: effective-наборы = union(YAML, повторяемые CLI-флаги).
	effParents := unionIDs(cfg.ContentDict.ParentIDs, parentIDs)
	effSubjects := unionIDs(cfg.ContentDict.SubjectIDs, subjectIDs)

	// --mock игнорирует фильтры (единый контракт с §5/§6.1 плана): в Downloader
	// идут пустые списки → детерминированный полный mock-цикл. Предупреждение —
	// после шапки, чтобы не ломать её порядок.
	mockIgnoredParents, mockIgnoredSubjects := effParents, effSubjects
	if *mockMode {
		effParents, effSubjects = nil, nil
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	started := time.Now()
	mode := "full"
	if len(effParents) > 0 || len(effSubjects) > 0 {
		mode = "partial"
	}

	dllog.PrintHeader("WB Content Dict Downloader v2",
		dllog.HeaderField{Key: "Config", Value: *configPath},
		dllog.HeaderField{Key: "Mode", Value: mode},
		dllog.HeaderField{Key: "DB", Value: cfg.Storage.DisplayDB()},
		dllog.HeaderField{Key: "Mock", Value: fmt.Sprintf("%v", *mockMode)},
		dllog.HeaderField{Key: "DryRun", Value: fmt.Sprintf("%v", *dryRun)},
	)

	if *mockMode && (len(mockIgnoredParents) > 0 || len(mockIgnoredSubjects) > 0) {
		dllog.Log("warning: --mock игнорирует фильтры parent_ids=%v subject_ids=%v — детерминированный полный mock-цикл", mockIgnoredParents, mockIgnoredSubjects)
	}

	// force-full осмыслен только с полным прогоном; иначе пользователь ждёт
	// ре-бейзлайна, а получит частичный прогон.
	if *forceFull && (len(effParents) > 0 || len(effSubjects) > 0) {
		log.Fatalf("--force-full требует пустых parent_ids/subject_ids (effective: parents=%v subjects=%v) — ре-бейзлайн HWM возможен только полным прогоном", effParents, effSubjects)
	}
	if len(effParents) > 0 && len(effSubjects) > 0 {
		log.Fatalf("parent_ids и subject_ids несовместимы (effective: parents=%v subjects=%v) — категории и добор характеристик запускаются раздельными прогонами", effParents, effSubjects)
	}

	opts := contentdict.DownloadOptions{
		ParentIDs:          effParents,
		SubjectIDs:         effSubjects,
		ForceFull:          *forceFull,
		AllowShrink:        *allowShrink,
		AllowEmptyCharcs:   *allowEmptyCharcs,
		AllowEmptySubjects: *allowEmptySubjects,
		OnProgress: func(format string, args ...any) {
			dllog.Progress(0, 0, "content-dict", fmt.Sprintf(format, args...), started)
		},
	}

	var source contentdict.Source
	var writer contentdict.Writer
	cleanup := func() {}

	if *mockMode {
		// --mock: фильтры уже очищены выше, детерминированный полный mock-цикл;
		// БД не открывается вообще (ни DSN, ни пул, ни схема).
		source = contentdict.NewMockSource()
		writer = contentdict.NewDiscardWriter()
	} else {
		if wantDB == "" {
			log.Fatalf("storage.pg_database не задан: укажите базу (wb_data_test/wb_data_prod) в config.yaml или флагом --pg-database")
		}
		// Гард ambient PGDATABASE: GetEffectiveDSN повторно зовёт GetDefaults и
		// применяет env последним — перекрывает даже флаг.
		if envDB := os.Getenv("PGDATABASE"); envDB != "" && envDB != wantDB {
			log.Fatalf("env PGDATABASE=%q расходится с целевой базой %q (config/--pg-database) — уберите PGDATABASE из окружения", envDB, wantDB)
		}
		apiKey := resolveAPIKey(cfg)
		if apiKey == "" {
			log.Fatalf("токен категории «Контент» не найден: env %s пуст (секрет только в .env)", cfg.ContentDict.APIKeyEnv)
		}

		wbc := cfg.WB
		wbc.APIKey = apiKey
		client, err := wb.NewFromConfig(wbc.ToWBConfig())
		if err != nil {
			log.Fatalf("create WB client: %v", err)
		}
		rl := cfg.ContentDict.RateLimits
		// Три ручки делят ОДНО ведро категории «Контент» (100 req/min):
		// SetRateLimit на каноническом toolID + ShareRateLimit на остальные —
		// три раздельных лимитера дали бы 300 req/min → 429-шторм.
		client.SetRateLimit("get_wb_parent_categories",
			rl.ParentCategories, rl.ParentCategoriesBurst,
			rl.ParentCategoriesApi, rl.ParentCategoriesApiBurst)
		client.ShareRateLimit("get_wb_parent_categories",
			"get_wb_subjects", "get_wb_characteristics")
		client.SetAdaptiveParams(0, cfg.ContentDict.AdaptiveProbeAfter, cfg.ContentDict.MaxBackoffSeconds)
		source = contentdict.NewWBSource(client, cfg.WB.BaseURL, rl)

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
		repo := postgres.NewPgContentDictRepo(pool.DB())
		if *dryRun {
			// Схема НЕ создаётся: HWM читается read-only и сеется в
			// DiscardWriter, чтобы гейты полного прогона моделировались.
			h, err := repo.HighWaterMarks(ctx)
			if err != nil {
				log.Fatalf("dry-run: high-water marks: %v", err)
			}
			writer = contentdict.NewDiscardWriterWithHWM(h)
			dllog.Log("dry-run: HWM из БД parents=%d subjects=%d charcs=%d (схема не создаётся, запись отключена)",
				h.Parents, h.Subjects, h.Characteristics)
		} else {
			if err := repo.InitSchema(ctx); err != nil {
				log.Fatalf("init schema: %v", err)
			}
			writer = repo
		}
	}
	defer cleanup()

	dl, err := contentdict.NewDownloader(source, writer, opts)
	if err != nil {
		log.Fatalf("downloader: %v", err)
	}
	res, err := dl.Run(ctx)

	if res != nil {
		dllog.Done(time.Since(started),
			"mode=%s категорий %d (записано %d) предметов %d характеристик %d HWM=%d/%d/%d baseline=%v стопHWM=%v пустых-subjects=%d пустых-charcs=%d skip=%v/%v ошибок=%d",
			res.Mode, res.ParentsTotal, res.ParentsWritten, res.SubjectsWritten, res.CharcsWritten,
			res.HighWater.Parents, res.HighWater.Subjects, res.HighWater.Characteristics,
			res.BaselineSet, res.StoppedOnHighWater,
			res.EmptySubjectsParents, res.EmptyCharcsSubjects,
			res.SkipSubjectsGate, res.SkipCharcsGate, res.Errors)
		for _, m := range res.ErrMessages {
			log.Printf("  err: %s", m)
		}
	}
	if err != nil {
		log.Fatalf("прогон: %v", err)
	}
	if res != nil && res.Errors > 0 {
		os.Exit(1)
	}
}

// resolveAPIKey резолвит токен категории «Контент»: сначала env по имени
// content_dict.api_key_env (cards-прецедент), иначе wb.api_key из конфига.
func resolveAPIKey(cfg *Config) string {
	if env := cfg.ContentDict.APIKeyEnv; env != "" {
		if v := os.Getenv(env); v != "" {
			return v
		}
	}
	return cfg.WB.APIKey
}

// unionIDs объединяет YAML-набор и повторяемые CLI-флаги, first-wins.
func unionIDs(yamlIDs, cliIDs []int64) []int64 {
	seen := make(map[int64]bool, len(yamlIDs)+len(cliIDs))
	out := make([]int64, 0, len(yamlIDs)+len(cliIDs))
	for _, list := range [][]int64{yamlIDs, cliIDs} {
		for _, id := range list {
			if seen[id] {
				continue
			}
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// int64ListFlag — повторяемый int64-флаг (--parent-id/--subject-id).
type int64ListFlag []int64

func (f *int64ListFlag) String() string {
	parts := make([]string, 0, len(*f))
	for _, v := range *f {
		parts = append(parts, strconv.FormatInt(v, 10))
	}
	return strings.Join(parts, ", ")
}

func (f *int64ListFlag) Set(v string) error {
	n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
	if err != nil {
		return fmt.Errorf("ожидается int64: %w", err)
	}
	*f = append(*f, n)
	return nil
}

// loadConfig читает YAML (env-плейсхолдеры раскрывает config.LoadYAML).
func loadConfig(path string) (*Config, error) {
	var cfg Config
	if err := config.LoadYAML(path, &cfg); err != nil {
		return nil, err
	}
	return &cfg, nil
}

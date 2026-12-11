// download-wb-content-dirs-v2 — справочники значений WB Content API в PostgreSQL (PG-only).
//
// Девять ручек категории «Контент»:
//   - глобальные: directory/colors, directory/kinds, directory/countries,
//     directory/seasons, directory/vat, directory/tnved/all, directory/okpd/all
//     (полная замена таблиц wb_content_dir_*);
//   - subject-привязки: directory/tnved?subjectID= (с isKiz) и
//     directory/okpd?subjectId= — scoped replace по каждому предмету.
//
// V2-архитектура: логика в pkg/contentdirs/, это тонкий CLI-драйвер.
//
// ⚠️ Read-only домен: --apply/--stage отсутствуют (WB API Safety / MASS WRITES
// FORBIDDEN). ⚠️ Mock safety: --mock = MockSource + DiscardWriter, БД НЕ
// открывается вообще. --dry-run не пишет и не создаёт схему: БД открывается
// только на чтение списка предметов (если --subject-id не задан).
//
// Usage:
//
//	go run . --config config.yaml --mock                    # mock: нет API, нет БД
//	go run . --config config.yaml --dry-run                 # реальный API, без записи
//	go run . --config config.yaml --only colors,kinds       # только выбранные справочники
//	go run . --config config.yaml --only tnved_subjects --subject-id 69 --subject-id 11
//	go run . --config cmd/.configs/download-all/download-wb-content-dirs-v2-PG.yaml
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
	"github.com/ilkoid/poncho-ai/pkg/contentdirs"
	"github.com/ilkoid/poncho-ai/pkg/dllog"
	"github.com/ilkoid/poncho-ai/pkg/storage/postgres"
	"github.com/ilkoid/poncho-ai/pkg/wb"
)

// Config — YAML-конфигурация утилиты.
type Config struct {
	WB          config.WBClientConfig    `yaml:"wb"`
	ContentDirs config.ContentDirsConfig `yaml:"content_dirs"`
	Storage     config.V2StorageConfig   `yaml:"storage"`
}

func main() {
	configPath := flag.String("config", "config.yaml", "Path to config.yaml")
	pgDatabase := flag.String("pg-database", "", "PostgreSQL database (overrides config; prod: wb_data_prod)")
	mockMode := flag.Bool("mock", false, "MockSource + DiscardWriter (no API, no DB)")
	dryRun := flag.Bool("dry-run", false, "Real API, DiscardWriter (no writes, no schema; DB read-only for subject list)")
	onlyFlag := flag.String("only", "", "CSV of directories: colors,kinds,countries,seasons,vat,tnved_all,okpd_all,tnved_subjects,okpd_subjects (empty = all)")
	verbose := flag.Bool("verbose", false, "Print per-directory/per-subject progress")
	var subjectIDs int64ListFlag
	flag.Var(&subjectIDs, "subject-id", "Subject id for tnved/okpd subject endpoints, repeatable (appends to yaml subject_ids)")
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
	cfg.ContentDirs = cfg.ContentDirs.GetDefaults()
	cfg.Storage = cfg.Storage.GetDefaults()
	cfg.Storage.Backend = "postgres" // PG-only: SQLite-адаптера у домена нет
	if *pgDatabase != "" {
		cfg.Storage.PgDatabase = *pgDatabase
	}

	// --only: флаг главнее YAML; валидация ДО открытия БД/API (гейт G5).
	onlyInput := cfg.ContentDirs.Only
	if strings.TrimSpace(*onlyFlag) != "" {
		onlyInput = splitCSV(*onlyFlag)
	}
	parsedOnly, err := contentdirs.ParseOnly(onlyInput)
	if err != nil {
		log.Fatalf("--only: %v", err)
	}

	// Приоритет флагов: effective subject_ids = union(YAML, повторяемые CLI-флаги).
	effSubjects := unionIDs(cfg.ContentDirs.SubjectIDs, subjectIDs)

	// --mock: детерминированный полный mock-цикл; фильтры subject_ids
	// игнорируются (MockSource отдаёт свой список предметов), БД не открывается.
	mockIgnoredSubjects := effSubjects
	if *mockMode {
		effSubjects = nil
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	started := time.Now()
	mode := "live"
	switch {
	case *mockMode:
		mode = "mock"
	case *dryRun:
		mode = "dry-run"
	}
	dbDisplay := cfg.Storage.DisplayDB()
	if *mockMode {
		dbDisplay = "(не открывается)"
	}

	dllog.PrintHeader("WB Content Dirs Downloader v2",
		dllog.HeaderField{Key: "Config", Value: *configPath},
		dllog.HeaderField{Key: "Mode", Value: mode},
		dllog.HeaderField{Key: "Only", Value: strings.Join(parsedOnly, ",")},
		dllog.HeaderField{Key: "DB", Value: dbDisplay},
		dllog.HeaderField{Key: "Subjects", Value: fmt.Sprintf("%v", effSubjects)},
		dllog.HeaderField{Key: "Mock", Value: fmt.Sprintf("%v", *mockMode)},
		dllog.HeaderField{Key: "DryRun", Value: fmt.Sprintf("%v", *dryRun)},
	)

	if *mockMode && len(mockIgnoredSubjects) > 0 {
		dllog.Log("warning: --mock игнорирует subject_ids=%v — mock отдаёт свой детерминированный список предметов", mockIgnoredSubjects)
	}
	if !*mockMode && len(effSubjects) > 0 && !contentdirs.HasSubjectRepositories(parsedOnly) {
		dllog.Log("warning: --subject-id=%v игнорируются — в --only нет subject-справочников (tnved_subjects/okpd_subjects)", effSubjects)
	}

	opts := contentdirs.Options{
		Only:       parsedOnly,
		SubjectIDs: effSubjects,
	}
	if *verbose {
		opts.OnProgress = func(format string, args ...any) {
			dllog.Progress(0, 0, "content-dirs", fmt.Sprintf(format, args...), started)
		}
	}

	var source contentdirs.Source
	var writer contentdirs.Writer
	var lister contentdirs.SubjectLister
	cleanup := func() {}

	if *mockMode {
		// --mock: ни DSN, ни пул, ни схема — БД не открывается вообще.
		mock := contentdirs.NewMockSource()
		source = mock
		lister = mock
		writer = contentdirs.NewDiscardWriter()
	} else {
		apiKey := resolveAPIKey(cfg)
		if apiKey == "" {
			log.Fatalf("токен категории «Контент» не найден: env %s пуст (секрет только в .env)", cfg.ContentDirs.APIKeyEnv)
		}

		wbc := cfg.WB
		wbc.APIKey = apiKey
		client, err := wb.NewFromConfig(wbc.ToWBConfig())
		if err != nil {
			log.Fatalf("create WB client: %v", err)
		}
		rl := cfg.ContentDirs.RateLimits
		// Девять ручек делят ОДНО ведро категории «Контент» (100 req/min):
		// SetRateLimit на каноническом toolID + ShareRateLimit на восемь
		// остальных — раздельные лимитеры дали бы 9× лимит → 429-шторм.
		client.SetRateLimit("get_wb_colors",
			rl.Content, rl.ContentBurst, rl.ContentAPI, rl.ContentAPIBurst)
		client.ShareRateLimit("get_wb_colors",
			"get_wb_genders", "get_wb_seasons", "get_wb_vats", "get_wb_countries",
			"get_wb_tnved", "get_wb_tnved_all", "get_wb_okpd", "get_wb_okpd_all")
		source = contentdirs.NewWBSource(client, cfg.WB.BaseURL, rl)

		// БД нужна для записи (live) либо только на чтение списка предметов
		// (dry-run без статических subject_ids). Mock сюда не доходит.
		needDB := !*dryRun || (len(effSubjects) == 0 && contentdirs.HasSubjectRepositories(parsedOnly))
		if needDB {
			if wantDB == "" {
				log.Fatalf("storage.pg_database не задан: укажите базу (wb_data_test/wb_data_prod) в config.yaml или флагом --pg-database")
			}
			// Гард ambient PGDATABASE: GetEffectiveDSN повторно зовёт GetDefaults и
			// применяет env последним — перекрывает даже флаг.
			if envDB := os.Getenv("PGDATABASE"); envDB != "" && envDB != wantDB {
				log.Fatalf("env PGDATABASE=%q расходится с целевой базой %q (config/--pg-database) — уберите PGDATABASE из окружения", envDB, wantDB)
			}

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
			repo := postgres.NewPgContentDirsRepo(pool.DB())
			lister = repo
			if *dryRun {
				// Схема НЕ создаётся: БД только на чтение списка предметов.
				writer = contentdirs.NewDiscardWriter()
				dllog.Log("dry-run: запись отключена, схема не создаётся (БД только на чтение subject_id)")
			} else {
				if err := repo.InitSchema(ctx); err != nil {
					log.Fatalf("init schema: %v", err)
				}
				writer = repo
			}
		} else {
			writer = contentdirs.NewDiscardWriter()
			dllog.Log("dry-run: статические subject_ids заданы — БД не открывается, запись отключена")
		}
	}
	defer cleanup()

	dl, err := contentdirs.NewDownloader(source, writer, lister, opts)
	if err != nil {
		log.Fatalf("downloader: %v", err)
	}
	res, err := dl.Run(ctx)

	if res != nil {
		dllog.Done(time.Since(started),
			"mode=%s справочники=%s предметов %d ошибок %d; counts: colors=%d kinds=%d countries=%d seasons=%d vat=%d tnved=%d okpd=%d subject_tnved=%d/%d предметов subject_okpd=%d/%d предметов",
			mode, strings.Join(res.Only, ","), res.Subjects, res.Errors,
			res.Counts.Colors, res.Counts.Kinds, res.Counts.Countries, res.Counts.Seasons,
			res.Counts.Vats, res.Counts.TNVED, res.Counts.OKPD,
			res.Counts.SubjectTNVED, res.Counts.SubjectTNVEDSubjects,
			res.Counts.SubjectOKPD, res.Counts.SubjectOKPDSubjects)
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
// content_dirs.api_key_env (cards-прецедент), иначе wb.api_key из конфига.
func resolveAPIKey(cfg *Config) string {
	if env := cfg.ContentDirs.APIKeyEnv; env != "" {
		if v := os.Getenv(env); v != "" {
			return v
		}
	}
	return cfg.WB.APIKey
}

// splitCSV режет CSV на элементы (trim; пустые элементы сохраняются, чтобы
// ParseOnly дал честную ошибку G5).
func splitCSV(s string) []string {
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		out = append(out, strings.TrimSpace(p))
	}
	return out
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

// int64ListFlag — повторяемый int64-флаг (--subject-id).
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

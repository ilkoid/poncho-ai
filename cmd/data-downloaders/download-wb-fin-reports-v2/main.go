// download-wb-fin-reports-v2 — сырьё финансовых отчётов WB в PostgreSQL (PG-only).
//
// Четыре части прогона (--only):
//   - headers   — шапки отчётов реализации (POST /api/finance/v1/sales-reports/list);
//   - rows      — построчная детализация отчётов реализации
//     (POST /api/finance/v1/sales-reports/detailed, rrdId-курсор);
//   - acquiring — отчёты об издержках на приём платежей
//     (POST /api/finance/v1/acquiring/list + /detailed);
//   - tariffs   — комиссии WB по категориям (GET /api/v1/tariffs/commission).
//
// V2-архитектура: логика в pkg/finreports/, это тонкий CLI-драйвер.
//
// ⚠️ Read-only домен: --apply/--stage отсутствуют (WB API Safety / MASS WRITES
// FORBIDDEN). ⚠️ Mock safety: --mock = MockSource + DiscardWriter, БД НЕ
// открывается вообще. --dry-run = реальный Source + DiscardWriter, БД НЕ
// открывается и схема не создаётся.
//
// Usage:
//
//	go run . --config config.yaml --mock                    # mock: нет API, нет БД
//	go run . --config config.yaml --dry-run                 # реальный API, без записи/БД
//	go run . --config config.yaml --only headers,tariffs --from 2026-12-01 --to 2026-12-01
//	go run . --config config.yaml --pg-database wb_data_test
//	go run . --config cmd/.configs/download-all/download-wb-fin-reports-v2-PG.yaml
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/ilkoid/poncho-ai/pkg/config"
	"github.com/ilkoid/poncho-ai/pkg/dllog"
	"github.com/ilkoid/poncho-ai/pkg/finreports"
	"github.com/ilkoid/poncho-ai/pkg/storage/postgres"
	"github.com/ilkoid/poncho-ai/pkg/wb"
)

// msk — часовой пояс дат WB (API работает по МСК, UTC+3).
var msk = time.FixedZone("MSK", 3*60*60)

// Config — YAML-конфигурация утилиты.
type Config struct {
	WB         config.WBClientConfig   `yaml:"wb"`
	FinReports config.FinReportsConfig `yaml:"fin_reports"`
	Storage    config.V2StorageConfig  `yaml:"storage"`
}

func main() {
	configPath := flag.String("config", "config.yaml", "Path to config.yaml")
	pgDatabase := flag.String("pg-database", "", "PostgreSQL database (overrides config; prod: wb_data_prod)")
	mockMode := flag.Bool("mock", false, "MockSource + DiscardWriter (no API, no DB)")
	dryRun := flag.Bool("dry-run", false, "Real API, DiscardWriter (no writes, no schema, no DB)")
	onlyFlag := flag.String("only", "", "CSV of parts: headers,rows,acquiring,tariffs (empty = all)")
	daysFlag := flag.Int("days", 0, "Period in days ending yesterday MSK (overrides fin_reports.days)")
	fromFlag := flag.String("from", "", "Period start, YYYY-MM-DD or RFC3339 (with --to)")
	toFlag := flag.String("to", "", "Period end, YYYY-MM-DD or RFC3339 (with --from)")
	verbose := flag.Bool("verbose", false, "Print per-part progress")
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
	cfg.FinReports = cfg.FinReports.GetDefaults()
	cfg.Storage = cfg.Storage.GetDefaults()
	cfg.Storage.Backend = "postgres" // PG-only: SQLite-адаптера у домена нет
	if *pgDatabase != "" {
		cfg.Storage.PgDatabase = *pgDatabase
	}

	// --only: флаг главнее YAML; валидация ДО открытия БД/API.
	onlyInput := cfg.FinReports.Only
	if strings.TrimSpace(*onlyFlag) != "" {
		onlyInput = splitCSV(*onlyFlag)
	}
	parsedOnly, err := finreports.ParseOnly(onlyInput)
	if err != nil {
		log.Fatalf("--only: %v", err)
	}

	// Период: --from/--to вместе > --days/fin_reports.days. Days-режим
	// заканчивается вчера (сегодняшний отчёт ещё не сформирован).
	from, to, err := resolvePeriod(cfg.FinReports.Days, *daysFlag, *fromFlag, *toFlag)
	if err != nil {
		log.Fatalf("period: %v", err)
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
	if *mockMode || *dryRun {
		dbDisplay = "(не открывается)"
	}

	dllog.PrintHeader("WB Fin Reports Downloader v2",
		dllog.HeaderField{Key: "Config", Value: *configPath},
		dllog.HeaderField{Key: "Mode", Value: mode},
		dllog.HeaderField{Key: "Only", Value: strings.Join(parsedOnly, ",")},
		dllog.HeaderField{Key: "Period", Value: from + " -> " + to},
		dllog.HeaderField{Key: "DB", Value: dbDisplay},
		dllog.HeaderField{Key: "Mock", Value: fmt.Sprintf("%v", *mockMode)},
		dllog.HeaderField{Key: "DryRun", Value: fmt.Sprintf("%v", *dryRun)},
	)

	opts := finreports.Options{
		From: from,
		To:   to,
		Only: parsedOnly,
	}
	if *verbose {
		opts.OnProgress = func(format string, args ...any) {
			dllog.Progress(0, 0, "fin-reports", fmt.Sprintf(format, args...), started)
		}
	}

	var source finreports.Source
	var writer finreports.Writer
	cleanup := func() {}

	if *mockMode {
		// --mock: ни DSN, ни пул, ни схема — БД не открывается вообще.
		source = finreports.NewMockSource()
		writer = finreports.NewDiscardWriter()
	} else {
		apiKey := resolveAPIKey(cfg)
		if apiKey == "" {
			log.Fatalf("токен не найден: env %s пуст (секрет только в .env)", cfg.FinReports.APIKeyEnv)
		}

		wbc := cfg.WB
		wbc.APIKey = apiKey
		client, err := wb.NewFromConfig(wbc.ToWBConfig())
		if err != nil {
			log.Fatalf("create WB client: %v", err)
		}
		// finance-эндпоинты принимают finance-ключ; statistics-scoped apiKey
		// шлюз s2s-finance может отвергнуть 401. WB_API_KEY (multi-scope) —
		// fallback, как в sales-загрузчике.
		client.SetFinanceKey(os.Getenv("WB_API_KEY"))
		client.SetHTTPTimeout(10 * time.Minute)

		rl := cfg.FinReports.RateLimits
		// SetRateLimit ДО первого запроса: ToolID должен совпадать с тем, что
		// использует клиент (иначе отдельный лимитер без адаптивного состояния).
		client.SetRateLimit(wb.ToolIDFinanceSalesReportsList,
			rl.SalesList, rl.SalesListBurst, rl.SalesList, rl.SalesListBurst)
		client.SetRateLimit("finance_sales_report", // detailed: toolID зашит в pkg/wb
			rl.SalesDetailed, rl.SalesDetailedBurst, rl.SalesDetailed, rl.SalesDetailedBurst)
		client.SetRateLimit("finance_acquiring_report", // toolID зашит в pkg/wb
			rl.Acquiring, rl.AcquiringBurst, rl.Acquiring, rl.AcquiringBurst)
		client.SetRateLimit(wb.ToolIDTariffsCommission,
			rl.Tariffs, rl.TariffsBurst, rl.Tariffs, rl.TariffsBurst)

		source = finreports.NewWBSource(client, wb.FinanceReportsBaseURL, wb.CommonAPIBaseURL, rl)

		if *dryRun {
			// Схема НЕ создаётся, БД не открывается: только чтение API.
			writer = finreports.NewDiscardWriter()
			dllog.Log("dry-run: запись отключена, схема не создаётся, БД не открывается")
		} else {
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
			repo := postgres.NewPgFinReportsRepo(pool.DB())
			if err := repo.InitSchema(ctx); err != nil {
				log.Fatalf("init schema: %v", err)
			}
			writer = repo
		}
	}
	defer cleanup()

	dl, err := finreports.NewDownloader(source, writer, opts)
	if err != nil {
		log.Fatalf("downloader: %v", err)
	}
	res, err := dl.Run(ctx)

	if res != nil {
		dllog.Done(time.Since(started),
			"mode=%s части=%s период %s..%s ошибок %d; counts: sales_headers=%d sales_rows=%d acquiring_headers=%d acquiring_rows=%d tariffs=%d",
			mode, strings.Join(res.Only, ","), from, to, res.Errors,
			res.Counts.SalesReportHeaders, res.Counts.SalesReportRows,
			res.Counts.AcquiringReportHeaders, res.Counts.AcquiringReportRows,
			res.Counts.CommissionTariffs)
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

// resolveAPIKey резолвит токен: env по имени fin_reports.api_key_env
// (дефолт WB_STAT), затем WB_API_KEY (finance-ключ всё равно он), затем
// wb.api_key из конфига (литералы в YAML запрещены).
func resolveAPIKey(cfg *Config) string {
	if env := cfg.FinReports.APIKeyEnv; env != "" {
		if v := os.Getenv(env); v != "" {
			return v
		}
	}
	if v := os.Getenv("WB_API_KEY"); v != "" {
		return v
	}
	return cfg.WB.APIKey
}

// resolvePeriod вычисляет период прогона:
//   - --from/--to вместе — используются как есть;
//   - иначе days (флаг > cfg) дней, заканчиваясь вчера (МСК): days=1 —
//     только вчера, days=2 — вчера и позавчера.
func resolvePeriod(cfgDays, daysFlag int, from, to string) (string, string, error) {
	if from != "" || to != "" {
		if from == "" || to == "" {
			return "", "", fmt.Errorf("--from и --to задаются вместе")
		}
		if _, err := parseFlexDate(from); err != nil {
			return "", "", fmt.Errorf("--from: %w", err)
		}
		if _, err := parseFlexDate(to); err != nil {
			return "", "", fmt.Errorf("--to: %w", err)
		}
		return from, to, nil
	}

	days := cfgDays
	if daysFlag > 0 {
		days = daysFlag
	}
	if days <= 0 {
		days = 2
	}
	now := time.Now().In(msk)
	yesterday := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, msk).AddDate(0, 0, -1)
	begin := yesterday.AddDate(0, 0, -(days - 1))
	return begin.Format("2006-01-02"), yesterday.Format("2006-01-02"), nil
}

// parseFlexDate принимает YYYY-MM-DD и RFC3339.
func parseFlexDate(s string) (time.Time, error) {
	if t, err := time.Parse("2006-01-02", s); err == nil {
		return t, nil
	}
	return time.Parse(time.RFC3339, s)
}

// splitCSV режет CSV на элементы (trim; пустые элементы сохраняются, чтобы
// ParseOnly дал честную ошибку).
func splitCSV(s string) []string {
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		out = append(out, strings.TrimSpace(p))
	}
	return out
}

// loadConfig читает YAML (env-плейсхолдеры раскрывает config.LoadYAML).
func loadConfig(path string) (*Config, error) {
	var cfg Config
	if err := config.LoadYAML(path, &cfg); err != nil {
		return nil, err
	}
	return &cfg, nil
}

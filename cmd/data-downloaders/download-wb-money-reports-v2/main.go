// download-wb-money-reports-v2 — money-отчёты WB в PostgreSQL (PG-only).
//
// Семь частей прогона (--only):
//   - storage      — платное хранение (GET /api/v1/paid_storage, task-flow,
//     окно ≤8 дней, download — поток);
//   - acceptance   — операции приёмки (GET /api/v1/acceptance_report,
//     task-flow, окно ≤31 дня);
//   - measurements — замеры склада (GET /api/analytics/v1/warehouse-measurements);
//   - deductions   — подмены/неверные вложения (GET /api/analytics/v1/deductions);
//   - returns      — возвраты (GET /api/analytics/v1/item-returns);
//   - tariffs      — тарифы box/pallet/return (common-api, снапшоты);
//   - balance      — баланс продавца (finance-api, снапшот).
//
// V2-архитектура: логика в pkg/moneyreports/, это тонкий CLI-драйвер.
//
// ⚠️ Read-only домен: --apply/--stage отсутствуют (WB API Safety / MASS WRITES
// FORBIDDEN). ⚠️ Mock safety: --mock = MockSource + DiscardWriter, БД и API НЕ
// открываются. --dry-run = реальный Source + DiscardWriter, БД НЕ открывается,
// схема не создаётся.
//
// Usage:
//
//	go run . --mock                                        # mock: нет API, нет БД
//	go run . --dry-run --only tariffs,balance              # реальный API, без записи
//	go run . --config <PG.yaml> --only storage --days 8    # прод-прогон (user only)
//	go run . --config <PG.yaml> --pg-database wb_data_test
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
	"github.com/ilkoid/poncho-ai/pkg/moneyreports"
	"github.com/ilkoid/poncho-ai/pkg/storage/postgres"
	"github.com/ilkoid/poncho-ai/pkg/wb"
)

// msk — часовой пояс дат WB (API работает по МСК, UTC+3).
var msk = time.FixedZone("MSK", 3*60*60)

// Config — YAML-конфигурация утилиты.
type Config struct {
	WB           config.WBClientConfig     `yaml:"wb"`
	MoneyReports config.MoneyReportsConfig `yaml:"money_reports"`
	Storage      config.V2StorageConfig    `yaml:"storage"`
}

func main() {
	configPath := flag.String("config", "config.yaml", "Path to config.yaml")
	pgDatabase := flag.String("pg-database", "", "PostgreSQL database (overrides config; prod: wb_data_prod)")
	mockMode := flag.Bool("mock", false, "MockSource + DiscardWriter (no API, no DB)")
	dryRun := flag.Bool("dry-run", false, "Real API, DiscardWriter (no writes, no schema, no DB)")
	onlyFlag := flag.String("only", "", "CSV of parts: storage,acceptance,measurements,deductions,returns,tariffs,balance (empty = all)")
	daysFlag := flag.Int("days", 0, "Period in days ending yesterday MSK (overrides money_reports.days)")
	fromFlag := flag.String("from", "", "Period start, YYYY-MM-DD or RFC3339 (with --to)")
	toFlag := flag.String("to", "", "Period end, YYYY-MM-DD or RFC3339 (with --from)")
	fullArchive := flag.Bool("full-archive", false, "measurements/deductions without dateFrom; returns from 2020-01-01")
	verbose := flag.Bool("verbose", false, "Print per-part progress")
	flag.Parse()

	cfg, err := loadConfig(*configPath, *mockMode || *dryRun)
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

	// Канон 429-схемы новых загрузчиков: 10 попыток и ε=110мс.
	if cfg.WB.RetryAttempts == 0 {
		cfg.WB.RetryAttempts = 10
	}
	if cfg.WB.RetryEpsilonMs == 0 {
		cfg.WB.RetryEpsilonMs = 110
	}
	cfg.WB = cfg.WB.GetDefaults()
	cfg.MoneyReports = cfg.MoneyReports.GetDefaults()
	cfg.Storage = cfg.Storage.GetDefaults()
	cfg.Storage.Backend = "postgres" // PG-only: SQLite-адаптера у домена нет
	if *pgDatabase != "" {
		cfg.Storage.PgDatabase = *pgDatabase
	}

	// --only: флаг главнее YAML; валидация ДО открытия БД/API.
	onlyInput := cfg.MoneyReports.Only
	if strings.TrimSpace(*onlyFlag) != "" {
		onlyInput = splitCSV(*onlyFlag)
	}
	parsedOnly, err := moneyreports.ParseOnly(onlyInput)
	if err != nil {
		log.Fatalf("--only: %v", err)
	}

	// Период: --from/--to вместе > --days/money_reports.days. Days-режим
	// заканчивается вчера (сегодняшние отчёты ещё не сформированы).
	from, to, err := resolvePeriod(cfg.MoneyReports.Days, *daysFlag, *fromFlag, *toFlag)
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

	dllog.PrintHeader("WB Money Reports Downloader v2",
		dllog.HeaderField{Key: "Config", Value: *configPath},
		dllog.HeaderField{Key: "Mode", Value: mode},
		dllog.HeaderField{Key: "Only", Value: strings.Join(parsedOnly, ",")},
		dllog.HeaderField{Key: "Period", Value: from + " -> " + to},
		dllog.HeaderField{Key: "FullArchive", Value: fmt.Sprintf("%v", *fullArchive)},
		dllog.HeaderField{Key: "DB", Value: dbDisplay},
	)

	opts := moneyreports.Options{
		From:         from,
		To:           to,
		Only:         parsedOnly,
		FullArchive:  *fullArchive,
		PollInterval: time.Duration(cfg.MoneyReports.PollIntervalSec) * time.Second,
		PollTimeout:  time.Duration(cfg.MoneyReports.PollTimeoutMin) * time.Minute,
	}
	if *verbose {
		opts.OnProgress = func(format string, args ...any) {
			dllog.Progress(0, 0, "money-reports", fmt.Sprintf(format, args...), started)
		}
	}

	var source moneyreports.Source
	var writer moneyreports.Writer
	cleanup := func() {}

	if *mockMode {
		// --mock: ни ключей, ни DSN, ни пула, ни схемы.
		source = moneyreports.NewMockSource()
		writer = moneyreports.NewDiscardWriter()
	} else {
		// Ключи: три категории токена. Резолвим только те, что нужны выбранным
		// частям; пустой неиспользуемый ключ не валит прогон.
		analyticsKey := resolveKey(cfg.MoneyReports.APIKeyEnv)
		tariffsKey := resolveKey(cfg.MoneyReports.TariffsAPIKeyEnv)
		balanceKey := resolveKey(cfg.MoneyReports.BalanceAPIKeyEnv)

		needsAnalytics := needsAnalyticsKey(parsedOnly)
		if needsAnalytics && analyticsKey == "" {
			log.Fatalf("токен аналитики не найден: env %s пуст (секрет только в .env)", cfg.MoneyReports.APIKeyEnv)
		}
		if moneyreports.Selected(parsedOnly, moneyreports.PartTariffs) && tariffsKey == "" {
			log.Fatalf("токен тарифов не найден: env %s пуст (секрет только в .env)", cfg.MoneyReports.TariffsAPIKeyEnv)
		}
		if moneyreports.Selected(parsedOnly, moneyreports.PartBalance) && balanceKey == "" {
			log.Fatalf("finance-токен для баланса не найден: env %s пуст (секрет только в .env)", cfg.MoneyReports.BalanceAPIKeyEnv)
		}

		mainKey := firstNonEmpty(analyticsKey, balanceKey, tariffsKey)
		wbc := cfg.WB
		wbc.APIKey = mainKey
		client, err := wb.NewFromConfig(wbc.ToWBConfig())
		if err != nil {
			log.Fatalf("create WB client: %v", err)
		}
		// Баланс — finance-api: statistics-scoped ключ получает 403. Клиент
		// шлёт finance-ручки с этим ключом (GetWithFinanceKey).
		client.SetFinanceKey(balanceKey)
		// paid_storage download — поток ≥1.3 ГБ: http.Client.Timeout покрывает
		// чтение тела, 30 минут с запасом.
		client.SetHTTPTimeout(30 * time.Minute)

		tariffsClient, err := newTariffsClient(cfg.WB, firstNonEmpty(tariffsKey, mainKey))
		if err != nil {
			log.Fatalf("create WB tariffs client: %v", err)
		}

		// SetRateLimit ДО первого запроса. ToolID — из pkg/wb (контракт).
		applyAnalyticsRateLimits(client, cfg.MoneyReports.RateLimits)
		applyTariffsRateLimits(tariffsClient, cfg.MoneyReports.RateLimits)

		source = moneyreports.NewWBSource(client, tariffsClient, cfg.MoneyReports.RateLimits)

		if *dryRun {
			// Схема НЕ создаётся, БД не открывается: только чтение API.
			writer = moneyreports.NewDiscardWriter()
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
			// W3: окно storage (до ~2.5 млн строк staging + агрегат) не должно
			// упираться в 5-минутный statement_timeout дефолтного пула.
			pool, err := postgres.NewPool(ctx, dsn, postgres.WithStatementTimeout(30*time.Minute))
			if err != nil {
				log.Fatalf("pg connect: %v", err)
			}
			cleanup = pool.Close
			if err := postgres.VerifyDatabase(ctx, pool.DB(), wantDB); err != nil {
				log.Fatalf("db check: %v", err)
			}
			repo := postgres.NewPgMoneyReportsRepo(pool.DB())
			if err := repo.InitSchema(ctx); err != nil {
				log.Fatalf("init schema: %v", err)
			}
			// W7: run-level advisory lock — второй live-прогон получает ошибку.
			releaseRunLock, err := repo.AcquireRunLock(ctx)
			if err != nil {
				log.Fatalf("run lock: %v", err)
			}
			prevCleanup := cleanup
			cleanup = func() {
				releaseRunLock()
				prevCleanup()
			}
			writer = repo
		}
	}
	defer cleanup()

	dl, err := moneyreports.NewDownloader(source, writer, opts)
	if err != nil {
		log.Fatalf("downloader: %v", err)
	}
	res, err := dl.Run(ctx)

	if res != nil {
		dllog.Done(time.Since(started),
			"mode=%s части=%s период %s..%s ошибок %d; counts: storage_daily=%d acceptance=%d measurements=%d deductions=%d returns=%d tariffs_box=%d tariffs_pallet=%d tariffs_return=%d balance=%d tasks=%d",
			mode, strings.Join(res.Only, ","), from, to, res.Errors,
			res.Counts.PaidStorageDaily, res.Counts.AcceptanceReportRows,
			res.Counts.WarehouseMeasurements, res.Counts.Deductions, res.Counts.ItemReturns,
			res.Counts.TariffBoxSnapshots, res.Counts.TariffPalletSnapshots,
			res.Counts.TariffReturnSnapshots, res.Counts.AccountBalanceSnapshots,
			res.Counts.MoneyReportTasks)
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

// needsAnalyticsKey — true, если выбрана хотя бы одна seller-analytics-часть.
func needsAnalyticsKey(only []string) bool {
	for _, part := range []string{
		moneyreports.PartStorage, moneyreports.PartAcceptance,
		moneyreports.PartMeasurements, moneyreports.PartDeductions,
		moneyreports.PartReturns,
	} {
		if moneyreports.Selected(only, part) {
			return true
		}
	}
	return false
}

// applyAnalyticsRateLimits ставит лимитеры seller-analytics/finance-ручек.
func applyAnalyticsRateLimits(c *wb.Client, rl config.MoneyReportsRateLimits) {
	c.SetRateLimit(wb.ToolIDPaidStorageCreate, rl.StorageCreate, rl.StorageCreateBurst, rl.StorageCreateAPI, rl.StorageCreateAPIBurst)
	c.SetRateLimit(wb.ToolIDPaidStorageStatus, rl.StorageStatus, rl.StorageStatusBurst, rl.StorageStatusAPI, rl.StorageStatusAPIBurst)
	c.SetRateLimit(wb.ToolIDPaidStorageDownload, rl.StorageDownload, rl.StorageDownloadBurst, rl.StorageDownloadAPI, rl.StorageDownloadAPIBurst)

	c.SetRateLimit(wb.ToolIDAcceptanceCreate, rl.AcceptanceCreate, rl.AcceptanceCreateBurst, rl.AcceptanceCreateAPI, rl.AcceptanceCreateAPIBurst)
	c.SetRateLimit(wb.ToolIDAcceptanceStatus, rl.AcceptanceStatus, rl.AcceptanceStatusBurst, rl.AcceptanceStatusAPI, rl.AcceptanceStatusAPIBurst)
	c.SetRateLimit(wb.ToolIDAcceptanceDownload, rl.AcceptanceDownload, rl.AcceptanceDownloadBurst, rl.AcceptanceDownloadAPI, rl.AcceptanceDownloadAPIBurst)

	c.SetRateLimit(wb.ToolIDWarehouseMeasurements, rl.Measurements, rl.MeasurementsBurst, rl.MeasurementsAPI, rl.MeasurementsAPIBurst)
	c.SetRateLimit(wb.ToolIDDeductions, rl.Deductions, rl.DeductionsBurst, rl.DeductionsAPI, rl.DeductionsAPIBurst)
	c.SetRateLimit(wb.ToolIDItemReturns, rl.Returns, rl.ReturnsBurst, rl.ReturnsAPI, rl.ReturnsAPIBurst)
	c.SetRateLimit(wb.ToolIDAccountBalance, rl.Balance, rl.BalanceBurst, rl.BalanceAPI, rl.BalanceAPIBurst)
}

// applyTariffsRateLimits ставит лимитеры common-api-тарифов.
func applyTariffsRateLimits(c *wb.Client, rl config.MoneyReportsRateLimits) {
	c.SetRateLimit(wb.ToolIDTariffsBox, rl.Tariffs, rl.TariffsBurst, rl.TariffsAPI, rl.TariffsAPIBurst)
	c.SetRateLimit(wb.ToolIDTariffsPallet, rl.Tariffs, rl.TariffsBurst, rl.TariffsAPI, rl.TariffsAPIBurst)
	c.SetRateLimit(wb.ToolIDTariffsReturn, rl.Tariffs, rl.TariffsBurst, rl.TariffsAPI, rl.TariffsAPIBurst)
}

// newTariffsClient создаёт клиент common-api с отдельным statistics-ключом.
func newTariffsClient(cfg config.WBClientConfig, key string) (*wb.Client, error) {
	tcfg := cfg
	tcfg.APIKey = key
	client, err := wb.NewFromConfig(tcfg.ToWBConfig())
	if err != nil {
		return nil, err
	}
	client.SetHTTPTimeout(2 * time.Minute)
	return client, nil
}

// resolveKey резолвит токен: env по имени, затем WB_API_KEY (мультискоупный
// fallback). Значения не логируются.
func resolveKey(envName string) string {
	if envName != "" {
		if v := os.Getenv(envName); v != "" {
			return v
		}
	}
	return os.Getenv("WB_API_KEY")
}

// firstNonEmpty возвращает первое непустое значение.
func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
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
// Отсутствующий файл допускается только в mock/dry-run (код-дефолты полны,
// live-режим без файла валится на проверке pg_database) — иначе `go run .
// --mock` из корня репозитория (без config.yaml рядом) не стартовал бы.
func loadConfig(path string, allowMissing bool) (*Config, error) {
	if _, err := os.Stat(path); err != nil {
		if os.IsNotExist(err) && allowMissing {
			return &Config{}, nil
		}
	}
	var cfg Config
	if err := config.LoadYAML(path, &cfg); err != nil {
		return nil, err
	}
	return &cfg, nil
}

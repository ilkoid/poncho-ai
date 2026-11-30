// card-early-diagnostics — ранняя диагностика карточек WB без заказов (процесс гендира, 08.11).
//
// Ежедневный мониторинг: карточки, у которых нет заказов N полных дней с момента
// фактического начала продаж (первый день остатка>0 на складах WB). В xlsx попадают
// ТОЛЬКО строки по критериям гендира — то, что продаётся, фильтровать не нужно.
// Диагностика (видимость, наименование, конверсии, целостность размерного ряда
// карточки WB, поставки, продвижение) без рекомендаций и статусов: единственная
// сущность — ежедневный срез analytical.card_health_daily, отчёт рендерится из него же.
// v1.1 — факторы ОЭК (семаудит kb/22); v1.2 — «Держит ₽ WB» (главный денежной
// показатель); v2.0 — правило FBO (остаток только склады WB, якорь без товарного
// отчёта), целостность ряда по карточке WB, отменённые заказы, последняя поставка,
// позиция в поиске (бэклог kb/26; семаудит заменён живыми curl-пробами и прод-SQL —
// решение пользователя 29.11).
// Режим slow-start-only (семаудит kb/24): watch.signals/--signals [slow_start] —
// популяция без stall, xlsx без вырожденных для slow start колонок.
//
// Основа — collection-readiness (донор стилевой машины xlsx, фото, почты); тут другой
// двигатель: якорь начала продаж, счётчик полных дней, дерево гипотез.
//
// Отладка на Маке: --db wb_data_test (default) — полный цикл записи в тест-БД;
// read-only реализм: --dry-run --db wb_data_prod (без DDL и записи).
//
// Usage:
//
//	go run ./cmd/data-analyzers/card-early-diagnostics/ [options]
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	_ "golang.org/x/image/webp" // регистрация WebP-декодера для image.Decode (миниатюры WB .webp)

	"github.com/ilkoid/poncho-ai/pkg/storage/postgres"
)

func printHelp() {
	fmt.Printf(`Usage: %s [options]

Ранняя диагностика карточек WB без заказов (процесс гендира).
В xlsx — только карточки по критериям гендира. Анализ без рекомендаций.

Options:
  --config PATH     Путь к конфигу (default: config.yaml)
  --xlsx PATH       Выходной xlsx (пусто → card-diagnostics-YYYYMMDD.xlsx;
                    '-' → без xlsx — конвейер VPS2 на HTML-дашборде, 30.11)
  --db NAME         БД (overrides storage.pg_database; напр. wb_data_prod)
  --years A,B       Годы коллекции, 2- или 4-значные (26 или 2026; overrides config)
  --signals LIST    Сигналы популяции: slow_start,stall,pre_sales (overrides config;
                    пусто = все; [slow_start] — режим пилота ОЭК, xlsx без вырожденных
                    для slow start колонок, семаудит kb/24)
  --limit N         Ограничить вотчлист (0 = все; для отладки)
  --dry-run         Read-only: без DDL и записи в БД (реализм без side-эффектов)
  --mock            Демо-xlsx без БД (дымовой тест рендера)
  --no-photos       Не встраивать миниатюры (только колонка-ссылка)
  --mail            Отправить готовый xlsx по почте (секция email в config.yaml)
  -h, --help        Справка

Examples:
  %s --db wb_data_test                       # полный цикл в тест-БД
  %s --dry-run --db wb_data_prod             # read-only контрольный прогон по прод-данным
  %s --db wb_data_prod --signals slow_start  # пилот ОЭК: slow-start-only
  %s --mock
`, os.Args[0], os.Args[0], os.Args[0], os.Args[0], os.Args[0])
}

func main() {
	configPath := flag.String("config", "config.yaml", "Путь к конфигу")
	flag.StringVar(configPath, "c", "config.yaml", "Путь к конфигу (short)")
	xlsxPath := flag.String("xlsx", "", "Выходной xlsx (overrides config)")
	dbName := flag.String("db", "", "БД (overrides storage.pg_database)")
	yearsStr := flag.String("years", "", "Годы коллекции через запятую, 2- или 4-значные (26 или 2026; overrides config)")
	signalsStr := flag.String("signals", "", "Сигналы популяции: slow_start,stall,pre_sales (overrides config; пусто = все)")
	limit := flag.Int("limit", 0, "Ограничить вотчлист (0 = все)")
	dryRun := flag.Bool("dry-run", false, "Read-only: без DDL и записи в БД")
	mock := flag.Bool("mock", false, "Демо-xlsx без БД")
	noPhotos := flag.Bool("no-photos", false, "Не встраивать миниатюры")
	mail := flag.Bool("mail", false, "Отправить xlsx по почте")
	help := flag.Bool("help", false, "Справка")
	flag.BoolVar(help, "h", false, "Справка")
	flag.Parse()

	if *help {
		printHelp()
		os.Exit(0)
	}

	// Отсутствие конфига — норма (defaults); БИТЫЙ конфиг — fatal: молчаливая
	// подмена дефолтами прогоняла бы монитор не на тех порогах, которые правит
	// ОЭК в yaml (аудит 09.11, P3).
	var cfg *Config
	if _, statErr := os.Stat(*configPath); statErr != nil {
		log.Printf("  Конфиг не найден (%s) — defaults: %v", *configPath, statErr)
		cfg = defaultConfig()
	} else {
		var err error
		if cfg, err = loadConfig(*configPath); err != nil {
			log.Fatalf("  Конфиг %s битый: %v — чините yaml, тихие дефолты тут опасны", *configPath, err)
		}
	}
	cfg.applyDefaults()
	if *xlsxPath != "" {
		cfg.XLSX = *xlsxPath
	}
	if *dbName != "" {
		cfg.Storage.PgDatabase = *dbName
	}
	if *yearsStr != "" {
		cfg.Watch.AllowedYears = parseIntList(*yearsStr)
	}
	if *signalsStr != "" {
		cfg.Watch.Signals = parseSignalList(*signalsStr)
		if err := validateSignals(cfg.Watch.Signals); err != nil {
			log.Fatalf("  %v", err)
		}
	}

	today := todayMoscow() // один вызов: имя файла и snapshot_date не разъезжаются через полночь
	if cfg.XLSX == "" {
		cfg.XLSX = fmt.Sprintf("card-diagnostics-%s.xlsx", today)
	}
	// «--xlsx -» — не делать xlsx вовсе (решение пользователя 30.11: артефакт
	// конвейера — HTML-дашборд соседней утилиты). Миниатюры качаются только
	// для xlsx — пропуск экономит и их загрузку.
	skipXLSX := cfg.XLSX == "-"
	if skipXLSX && *mail {
		log.Fatalf("  --mail несовместим с --xlsx -: отправлять нечего")
	}

	// Graceful shutdown.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-sigChan
		fmt.Println("\n  Прервано!")
		cancel()
	}()

	sep := strings.Repeat("═", 60)
	fmt.Println(sep)
	fmt.Println("  РАННЯЯ ДИАГНОСТИКА КАРТОЧЕК БЕЗ ЗАКАЗОВ")
	fmt.Println(sep)
	fmt.Printf("  База:      %s%s\n", cfg.Storage.DisplayDB(), map[bool]string{true: " (dry-run: только чтение)", false: ""}[*dryRun])
	fmt.Printf("  Критерий:  без заказов ≥%d полных дней (stall ≥%d)\n",
		cfg.Watch.NoOrdersDays, cfg.Watch.StallDays)
	if cfg.Watch.SlowStartOnly() {
		fmt.Println("  Режим:     slow-start-only (stall не собирается; xlsx без вырожденных колонок)")
	} else if len(cfg.Watch.Signals) > 0 {
		fmt.Printf("  Режим:     сигналы %s\n", strings.Join(cfg.Watch.Signals, ","))
	}
	if len(cfg.Watch.AllowedYears) > 0 {
		fmt.Printf("  Коллекция: годы %s (символы 2-3 артикула)\n", joinYears(cfg.Watch.AllowedYears))
	} else {
		fmt.Println("  Коллекция: все годы (фильтр allowed_years пуст)")
	}
	fmt.Printf("  Срез:      %s\n", today)
	fmt.Printf("  Ревизия:   %s\n", codeRevision(ctx))
	fmt.Println(sep)

	start := time.Now()

	// ── --mock: демо-xlsx без БД ──
	if *mock {
		fmt.Println("\n  Режим --mock: генерация демо-xlsx без обращения к БД.")
		rows := mockRows(cfg, today)
		sortRows(rows)
		if skipXLSX {
			fmt.Printf("  Экспорт XLSX: пропущен (--xlsx -), строк %d\n", len(rows))
		} else if err := exportXLSX(rows, cfg.XLSX, cfg, nil, false, today, codeRevision(ctx)); err != nil {
			log.Fatalf("  Ошибка экспорта: %v", err)
		} else {
			fmt.Printf("  → %s  (%d строк, %s)\n", cfg.XLSX, len(rows), time.Since(start).Round(time.Millisecond))
		}
		if cfg.Email.Enabled || *mail {
			fmt.Println("\n  Почта пропущена: --mock — демо-прогон без side-эффектов (аудит 09.11)")
		}
		return
	}

	// ── Подключение ──
	dsn, err := cfg.Storage.GetEffectiveDSN()
	if err != nil {
		log.Fatalf("  DSN: %v", err)
	}
	fmt.Print("\n  Подключение к PostgreSQL...")
	// Тайм-аут запроса 15мин: тяжёлая выборка популяции на прод-БД VPS2 не
	// влезает в safety-net загрузчиков 5мин (инцидент 30.11, SQLSTATE 57014).
	pool, err := postgres.NewPool(ctx, dsn, postgres.WithStatementTimeout(15*time.Minute))
	if err != nil {
		log.Fatalf("  Пул БД: %v", err)
	}
	defer pool.Close()
	fmt.Println(" ok")

	// ── Свежесть источников + fail-fast (до пустого среза) ──
	cov, err := loadCoverage(ctx, pool.DB())
	if err != nil {
		log.Fatalf("  %v", err)
	}
	fmt.Printf("  Источники: stocks %s (%d строк с остатком), supply_goods %d (до %s), card_sizes %d, product_prices %d, cards %d\n",
		cov.StocksDate, cov.StocksQtyRows, cov.SuppliesGoods, cov.SuppliesDate, cov.CardSizes, cov.ProductPrices, cov.Cards)

	// ── Выборка и обогащение ──
	funnelFrom := shiftDate(today, -cfg.Watch.FunnelWindowDays+1)
	// Окно выкупа 14д «вчера без сегодня»: [today-14 .. today) — последний полный день «вчера».
	buyoutFrom := shiftDate(today, -14)
	fmt.Print("  Выборка популяции...")
	raw, err := loadRaw(ctx, pool.DB(), cfg, funnelFrom, buyoutFrom, today)
	if err != nil {
		log.Fatalf("  %v", err)
	}
	fmt.Printf(" %d карточек популяции\n", len(raw))

	rows := make([]Row, 0, 64)
	for _, r := range raw {
		if er := EnrichRow(r, cfg, today); er != nil {
			rows = append(rows, *er)
		}
	}
	fmt.Printf("  Вотчлист по критериям гендира: %d\n", len(rows))

	if *limit > 0 && len(rows) > *limit {
		sortRows(rows)
		rows = rows[:*limit]
		fmt.Printf("  --limit %d: усечён\n", *limit)
	}
	if len(rows) == 0 {
		fmt.Println("\n  Вотчлист пуст — карточек без заказов по критериям нет. Отчёт не собирается.")
		return
	}
	sortRows(rows)

	// ── Запись среза (кроме dry-run) ──
	if !*dryRun {
		fmt.Print("  Схема analytical...")
		if err := ensureSchema(ctx, pool.DB()); err != nil {
			log.Fatalf("  %v", err)
		}
		fmt.Println(" ok")
		fmt.Printf("  Запись среза %s...", today)
		saved, err := saveSnapshot(ctx, pool.DB(), rows)
		if err != nil {
			log.Fatalf("  %v", err)
		}
		fmt.Printf(" %d строк (идемпотентно: DELETE+INSERT)\n", saved)
		if n, err := trimRetention(ctx, pool.DB(), cfg.RetentionDays); err != nil {
			log.Printf("  WARN: retention: %v", err)
		} else if n > 0 {
			fmt.Printf("  Retention %d дней: удалено срезов %d\n", cfg.RetentionDays, n)
		}
	}

	// ── Фото (после фильтрации — вотчлист мал; без xlsx не нужны) ──
	var photoBytes map[int64][]byte
	embed := cfg.EmbedPhotos && !*noPhotos && !skipXLSX
	if embed {
		nmIDs := make([]int64, 0, len(rows))
		for i := range rows {
			nmIDs = append(nmIDs, rows[i].NmID)
		}
		urls, err := loadPhotoURLs(ctx, pool.DB(), nmIDs)
		if err != nil {
			log.Printf("  WARN: фото URL не загружены (%v) — продолжаем без фото", err)
			embed = false
		} else {
			for i := range rows {
				if u, ok := urls[rows[i].NmID]; ok {
					rows[i].PhotoTM, rows[i].PhotoBig = u.TM, u.Big
				}
			}
			urlMap := make(map[int64]string, len(urls))
			for nm, u := range urls {
				urlMap[nm] = u.TM
			}
			fmt.Printf("  Миниатюры (%d)...", len(urlMap))
			photoBytes = downloadThumbnails(ctx, urlMap)
			fmt.Printf(" %d ok\n", len(photoBytes))
		}
	}

	// ── Экспорт ──
	if skipXLSX {
		fmt.Println("  Экспорт XLSX: пропущен (--xlsx -)")
	} else {
		fmt.Printf("  Экспорт XLSX: %s...", cfg.XLSX)
		if err := exportXLSX(rows, cfg.XLSX, cfg, photoBytes, embed, today, codeRevision(ctx)); err != nil {
			log.Fatalf("  Экспорт: %v", err)
		}
		fmt.Println(" ok")
	}

	printSummary(rows)
	if skipXLSX {
		fmt.Printf("  Готово за %s (без xlsx)\n", time.Since(start).Round(time.Millisecond))
	} else {
		fmt.Printf("  Готово за %s → %s\n", time.Since(start).Round(time.Millisecond), cfg.XLSX)
	}

	// Почта — не в dry-run: сухой прогон обещает read-only без side-эффектов
	// (аудит 09.11, P3) — контрольный прогон по прод-данным не должен рассылать письма.
	if *dryRun {
		if cfg.Email.Enabled || *mail {
			fmt.Println("\n  Почта пропущена: dry-run (read-only, без side-эффектов)")
		}
		return
	}
	escalated := 0
	for _, r := range rows {
		if r.FullDays >= 7 {
			escalated++
		}
	}
	maybeMail(ctx, cfg, *mail, len(rows), escalated)
}

// codeRevision — короткий git-хеш + признак несохранённых правок каталога
// утилиты: файл отчёта с одной датой может быть собран разной логикой
// («мы эволюционируем»), ревизия делает сборку отличимой. При недоступном
// git (не репо / не установлен) — «неизвестно», прогон не ломается.
func codeRevision(ctx context.Context) string {
	out, err := exec.CommandContext(ctx, "git", "rev-parse", "--short", "HEAD").Output()
	if err != nil {
		return "неизвестно"
	}
	rev := strings.TrimSpace(string(out))
	st, err := exec.CommandContext(ctx, "git", "status", "--porcelain",
		"cmd/data-analyzers/card-early-diagnostics").Output()
	if err == nil && strings.TrimSpace(string(st)) != "" {
		return rev + "+правки"
	}
	return rev
}

// printSummary — консольная сводка прогона.
func printSummary(rows []Row) {
	var slow, stall, pre, d7, p1, p2, p3 int
	hypo := map[string]int{}
	for _, r := range rows {
		switch r.Signal {
		case SignalSlowStart:
			slow++
		case SignalStall:
			stall++
		case SignalPreSales:
			pre++
		}
		if r.FullDays >= 7 {
			d7++
		}
		switch r.Priority {
		case "P1":
			p1++
		case "P2":
			p2++
		case "P3":
			p3++
		}
		hypo[r.HypoCode]++
	}
	top := make([]string, 0, len(hypo))
	for code, n := range hypo {
		top = append(top, fmt.Sprintf("%s=%d", code, n))
	}
	fmt.Printf("\n  Всего: %d | медленный старт: %d | остановка продаж: %d | pre_sales: %d | 7+ дней: %d\n",
		len(rows), slow, stall, pre, d7)
	fmt.Printf("  Приоритет: P1=%d P2=%d P3=%d\n", p1, p2, p3)
	if len(top) > 0 {
		fmt.Printf("  Гипотезы: %s\n", strings.Join(top, ", "))
	}
}

// maybeMail отправляет готовый xlsx, когда email включён (config ИЛИ --mail).
func maybeMail(ctx context.Context, cfg *Config, mailFlag bool, watchTotal, escalated int) {
	if !cfg.Email.Enabled && !mailFlag {
		return
	}
	to := cfg.Email.Recipients.To
	if len(to) == 0 {
		log.Fatalf("  Отправка письма: нет получателей (email.recipients.to в config.yaml)")
	}
	fmt.Printf("\n  Отправка письма → %s ...\n", strings.Join(to, ", "))
	if err := sendReport(ctx, cfg.Email, cfg.XLSX, watchTotal, escalated); err != nil {
		log.Fatalf("  %v", err)
	}
	fmt.Println("  ok — письмо отправлено.")
}

// parseSignalList — "slow_start,stall" → ["slow_start","stall"] (тримминг пробелов).
func parseSignalList(s string) []string {
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// shiftDate — дата ±N дней в каноническом формате.
func shiftDate(d string, days int) string {
	t, err := time.ParseInLocation(dateLayout, d, mskTZ)
	if err != nil {
		return d
	}
	return t.AddDate(0, 0, days).Format(dateLayout)
}

// parseIntList парсит список целых через запятую ("26,25" → [26,25]);
// некорректные токены пропускаются (копия конвенции collection-readiness).
func parseIntList(s string) []int {
	parts := strings.Split(s, ",")
	out := make([]int, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if n, err := strconv.Atoi(p); err == nil {
			out = append(out, n)
		}
	}
	return out
}

// joinYears — компактное перечисление годов коллекции (нормализация к 20XX).
func joinYears(y []int) string {
	parts := make([]string, len(y))
	for i, v := range y {
		if v > 100 {
			v %= 100
		}
		parts[i] = strconv.Itoa(2000 + v)
	}
	return strings.Join(parts, ", ")
}

// mockRows — детерминированные демо-строки для --mock: проходят полный конвейер
// EnrichRow (сырые → якорь → сигнал → гипотеза), поэтому демо-xlsx не может
// разойтись с боевым рендером. v2.0: остатки только FBO (stocks), ряды —
// «доступно/всего» по карточке WB, новые поля — отмены/поставка/поиск.
func mockRows(cfg *Config, today string) []Row {
	nmA, nmB, nmC, nmD := int64(1536932431), int64(441002233), int64(441002234), int64(441002235)
	start := shiftDate(today, -11) // 11 дней назад
	supplyOld := shiftDate(today, -37)
	supplyNew := shiftDate(today, -5)
	statusAccepted := 5
	raws := []rawRow{
		// Кейс гендира: «Ботинки», показы есть (98), корзин нет, наименование-дубликат.
		{NmID: nmA, Article: "32616702", Title: "Ботинки", Subject: "Ботинки", Category1C: "Обувь",
			Season1C: "Осень-Зима", NameIM: "Ботинки зимние детские", CardCreated: "2026-09-07T14:26:05Z",
			DescriptionLen: 850, HasVideo: true,
			FirstStock: &start, Opens7d: 98, Carts7d: 0, PhotoCount: 8, CharCount: 10,
			Orders7d: int64Ptr(0), FunnelDays: intPtr(7),
			StockQty: int64Ptr(61), StockSizes: intPtr(5), SizesTotal: intPtr(6),
			PortalQty: int64Ptr(90), StockValue: int64Ptr(1500000), PortalAvail: "nonLiquid",
			PriceWB: floatPtr(25000), CancelsTotal: 3,
			PriceClubWB: floatPtr(24250), DiscountPct: intPtr(30), PriceOEK: floatPtr(24900),
			PricePrev: floatPtr(25000), PriceOEKPrev: floatPtr(24900),
			LastSupplyDate: &supplyOld, LastSupplyStatus: &statusAccepted,
			Feedbacks: 0, Questions: 0, Campaigns: 0},
		// Стоп-кейс: разгонялась (12 заказов за жизнь), тишина 4 дня → stall.
		{NmID: nmB, Article: "32588011", Title: "Кроссовки детские PLAYToday для школы", Subject: "Кроссовки",
			Category1C: "Обувь", Season1C: "Школа", NameIM: "Кроссовки", CardCreated: "2026-08-01T10:00:00Z",
			DescriptionLen: 1200, HasVideo: false,
			FirstStock: &start, LastOrder: strPtr(shiftDate(today, -5)), OrdersTotal: 12, Opens7d: 12, Carts7d: 2,
			PhotoCount: 9, CharCount: 15, StockQty: int64Ptr(140), StockSizes: intPtr(4), SizesTotal: intPtr(6),
			Orders7d: int64Ptr(12), FunnelDays: intPtr(7),
			Orders14: int64Ptr(64), Buyouts14: int64Ptr(20), Cancels14: int64Ptr(28),
			StockValue: int64Ptr(320000), PriceWB: floatPtr(2286), CancelsTotal: 8,
			PriceClubWB: floatPtr(2217), DiscountPct: intPtr(39), PriceOEK: floatPtr(2590),
			PricePrev: floatPtr(2499), PriceOEKPrev: floatPtr(2290),
			LastSupplyDate: &supplyNew, LastSupplyStatus: &statusAccepted, SearchAvgPos: floatPtr(14.2),
			Feedbacks: 7, Questions: 2, Campaigns: 1},
		// Скрытая из каталога (0 заказов → slow_start); описания нет, ряда нет (н/д).
		{NmID: nmC, Article: "32599045", Title: "Сапоги демисезонные для девочки", Subject: "Сапоги",
			Category1C: "Обувь", Season1C: "Осень", NameIM: "Сапожки", CardCreated: "2026-09-20T08:00:00Z",
			DescriptionLen: 0, HasVideo: false,
			FirstStock: &start, Opens7d: 0, Carts7d: 0, PhotoCount: 6, CharCount: 12,
			StockQty: int64Ptr(3), StockSizes: intPtr(2),
			PortalQty: int64Ptr(7), StockValue: int64Ptr(9000), PortalAvail: "invalidData",
			Feedbacks: 0, Questions: 1, IsShadowed: boolPtr(true), Campaigns: 0},
		// Продалось чуть-чуть (2 заказа, 5 отмен) → slow_start; поиск н/д.
		{NmID: nmD, Article: "32601122", Title: "Сандалии детские лёгкие", Subject: "Сандалии",
			Category1C: "Обувь", Season1C: "Лето", NameIM: "Сандалии", CardCreated: "2026-09-25T08:00:00Z",
			DescriptionLen: 300, HasVideo: true,
			FirstStock: &start, OrdersTotal: 2, LastOrder: strPtr(shiftDate(today, -6)), Opens7d: 40, Carts7d: 3,
			PhotoCount: 2, CharCount: 9,
			StockQty: int64Ptr(20), StockSizes: intPtr(2), SizesTotal: intPtr(3),
			StockValue: int64Ptr(40000), PriceWB: floatPtr(2000), CancelsTotal: 5,
			DiscountPct: intPtr(45), // клуба нет (nil), ОЭК нет (nil) — обе колонки переоценок н/д
			PortalAvail: "balanced", Feedbacks: 1, Questions: 0, Campaigns: 0},
	}
	rows := make([]Row, 0, len(raws))
	for _, r := range raws {
		if er := EnrichRow(r, cfg, today); er != nil {
			rows = append(rows, *er)
		}
	}
	return rows
}

func int64Ptr(v int64) *int64     { return &v }
func floatPtr(v float64) *float64 { return &v }
func intPtr(v int) *int           { return &v }
func strPtr(s string) *string     { return &s }
func boolPtr(b bool) *bool        { return &b }

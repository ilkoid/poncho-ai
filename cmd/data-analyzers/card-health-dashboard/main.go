// card-health-dashboard — статический HTML-дашборд поверх среза
// card-early-diagnostics (analytical.card_health_daily).
//
// Главный артефакт потребления ранней диагностики: один самодостаточный
// HTML-файл (фильтры/сводка/глоссарий в браузере, офлайн) в reports/.
// xlsx утилиты-источника остаётся backup-рендером. ТОЛЬКО ЧТЕНИЕ: ни записей
// в БД, ни WB API; новых расчётов нет — отображаются метрики среза, семантика
// и пороги подсветки перенесены из card-early-diagnostics (глоссарий, slow-
// start-only вырожденные колонки, триггеры ячеек).
//
// Режим slow-start-only определяется ПО ДАННЫМ среза (все строки slow_start):
// вырожденные колонки прячутся, сводные счётчики stall/pre_sales/fast_sell
// не показываются (семаудит kb/24, С4ii — «не собирается», а не «равно нулю»).
//
// Фото — прямыми ссылками на CDN WB (public.card_photos, tm+big), в файл
// не встраиваются: дашборд лёгкий, при офлайн-просмотре миниатюры не грузятся.
//
// Usage:
//
//	go run ./cmd/data-analyzers/card-health-dashboard/ [options]
//
//	--db wb_data_prod --html auto
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/ilkoid/poncho-ai/pkg/config"
	"github.com/ilkoid/poncho-ai/pkg/storage/postgres"
)

func printHelp() {
	fmt.Printf(`Usage: %s [options]

HTML-дашборд среза analytical.card_health_daily (card-early-diagnostics):
вотчлист с фильтрами, сводка среза (P1/P2/P3, эскалация 7+, перцентили
остатков ₽ — данные для порога ОЭК+ДУА), оценка WB «Доступность товара»
(категории официальные, от Wildberries дословно), глоссарий всех колонок.

Options:
  --config PATH   Путь к конфигу (default: config.yaml рядом с утилитой)
  --db NAME       БД (overrides storage.pg_database; прод: --db wb_data_prod)
  --html PATH     Выходной HTML: "auto" = reports/card-health-<дата>.html,
                  "" (в конфиге) = не собирать, путь = своё имя
  --dry-run       Показать параметры без обращения к БД
  -h, --help      Справка

Требует свежий срез card-early-diagnostics в analytical.card_health_daily
(последний snapshot_date) и public.card_photos (миниатюры CDN WB).
`, os.Args[0])
}

func main() {
	configPath := flag.String("config", "config.yaml", "Путь к конфигу")
	flag.StringVar(configPath, "c", "config.yaml", "Путь к конфигу (short)")
	dbName := flag.String("db", "", "БД (overrides storage.pg_database)")
	htmlPath := flag.String("html", "", "Выходной HTML (пусто = как в конфиге)")
	dryRun := flag.Bool("dry-run", false, "Показать параметры без обращения к БД")
	help := flag.Bool("help", false, "Справка")
	flag.BoolVar(help, "h", false, "Справка")
	flag.Parse()

	if *help {
		printHelp()
		os.Exit(0)
	}

	cfg, err := loadConfig(*configPath)
	if err != nil {
		log.Printf("Конфиг %s не найден (%v), используем значения по умолчанию.", *configPath, err)
		cfg = defaultConfig()
	}
	cfg.applyDefaults()
	if *dbName != "" {
		cfg.Storage.PgDatabase = *dbName
	}
	if *htmlPath != "" {
		cfg.HTML = *htmlPath
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-sigChan
		fmt.Println("\n  Прервано!")
		cancel()
	}()

	sep := strings.Repeat("═", 64)
	fmt.Println(sep)
	fmt.Println("  РАННЯЯ ДИАГНОСТИКА · HTML-ДАШБОРД (card_health_daily)")
	fmt.Println(sep)
	fmt.Printf("  База:        %s\n", cfg.Storage.DisplayDB())
	fmt.Printf("  Пороги подсветки: те же, что у card-early-diagnostics (см. config.yaml)\n")
	fmt.Println(sep)

	if *dryRun {
		fmt.Println("\n  --dry-run: параметры (без обращения к БД):")
		fmt.Printf("    backend: %s\n    база:    %s\n    html:    %s\n",
			cfg.Storage.Backend, cfg.Storage.DisplayDB(), cfg.HTML)
		return
	}

	start := time.Now()

	dsn, err := cfg.Storage.GetEffectiveDSN()
	if err != nil {
		log.Fatalf("  DSN: %v", err)
	}
	fmt.Print("\n  Подключение к PostgreSQL...")
	pool, err := postgres.NewPool(ctx, dsn)
	if err != nil {
		log.Fatalf("  Пул БД: %v", err)
	}
	defer pool.Close()
	fmt.Println(" ok")

	fmt.Print("  Чтение последнего среза (payload)...")
	payload, err := loadPayload(ctx, pool.DB(), cfg)
	if err != nil {
		log.Fatalf("  %v\n  Данных ждёт от card-early-diagnostics (analytical.card_health_daily).", err)
	}
	mode := "полный"
	if payload.Meta.SlowOnly {
		mode = "slow-start-only (вырожденные колонки скрыты)"
	}
	fmt.Printf(" ok (%d карточек, срез %s, %s)\n",
		len(payload.Rows), payload.Meta.SnapshotDate, mode)

	cfg.HTML = resolveHTMLPath(cfg.HTML, payload.Meta.SnapshotDate, "card-health")
	if cfg.HTML != "" {
		fmt.Print("  Сборка HTML-дашборда...")
		size, err := exportHTML(payload, cfg.HTML, cfg)
		if err != nil {
			log.Fatalf("  HTML: %v", err)
		}
		fmt.Printf(" ok (%.1f МБ) → %s\n", float64(size)/1024/1024, cfg.HTML)
	} else {
		fmt.Println("  HTML отключён (html: \"\")")
	}

	c := payload.Meta.Counts
	fmt.Println("\n  ── СВОДКА ──")
	fmt.Printf("    Вотчлист: %d · P1 %d / P2 %d / P3 %d · эскалация 7+ %d\n",
		c.Total, c.P1, c.P2, c.P3, c.Days7)
	if !payload.Meta.SlowOnly {
		fmt.Printf("    Сигналы: slow_start %d · stall %d · pre_sales %d\n", c.Slow, c.Stall, c.Pre)
	}
	sv := payload.Meta.StockValue
	if sv.N > 0 {
		fmt.Printf("    Держит ₽ WB: P50 %s · P75 %s · P90 %s · макс %s · сумма %s\n",
			fmtRub(sv.P50), fmtRub(sv.P75), fmtRub(sv.P90), fmtRub(sv.Max), fmtRub(sv.Sum))
	} else {
		fmt.Println("    Держит ₽ WB: н/д (данных в срезе нет)")
	}
	fmt.Printf("  Готово за %s → %s\n", time.Since(start).Round(time.Second), cfg.HTML)
}

// ── Конфигурация ──

// Config — конфигурация утилиты (config.yaml + CLI overrides).
type Config struct {
	// Thresholds — пороги подсветки ячеек: те же значения, что у
	// card-early-diagnostics (его config.yaml секция thresholds). Дашборд
	// новых расчётов не вводит — пороги нужны только рендеру триггеров.
	Thresholds ThresholdsConfig `yaml:"thresholds"`
	// Storage — параметры подключения к БД (только чтение).
	Storage config.V2StorageConfig `yaml:"storage"`
	// HTML — путь к выходному дашборду; "auto" = reports/card-health-<дата>.html.
	HTML string `yaml:"html"`
}

// ThresholdsConfig — рендер-пороги (копия используемых дашбордом ключей секции
// thresholds card-early-diagnostics; изменение там — синхронизировать здесь,
// иначе подсветка разъедется с xlsx). json-теги = yaml-тегам: payload дашборда
// использует те же имена ключей. photo_min не нужен: подсветки/фактора по
// числу фото в рендере v2.0 нет.
type ThresholdsConfig struct {
	TitleLenCritical int     `yaml:"title_len_critical" json:"title_len_critical"` // «совсем короткое» наименование, <
	TitleLenWarning  int     `yaml:"title_len_warning" json:"title_len_warning"`   // «коротковатое», <
	SizesRatioMin    float64 `yaml:"sizes_ratio_min" json:"sizes_ratio_min"`       // норма доли доступных размеров карточки WB (v2.0: было WB/1С)
	ConvOpenCartPct  float64 `yaml:"conv_open_cart_pct" json:"conv_open_cart_pct"` // норма открытие→корзина, %
	ConvCartOrderPct float64 `yaml:"conv_cart_order_pct" json:"conv_cart_order_pct"`
	BuyoutMinOrders  int     `yaml:"buyout_min_orders" json:"buyout_min_orders"` // гард выкупа (заказов 14д)
	BuyoutMinPct     float64 `yaml:"buyout_min_pct" json:"buyout_min_pct"`       // норма выкупа, %
	P1StockValueRub  int64   `yaml:"p1_stock_value_rub" json:"p1_stock_value_rub"`
}

func loadConfig(path string) (*Config, error) {
	cfg := defaultConfig()
	if err := config.LoadYAML(path, cfg); err != nil {
		return nil, err
	}
	return cfg, nil
}

func defaultConfig() *Config {
	return &Config{
		Thresholds: ThresholdsConfig{
			TitleLenCritical: 20,
			TitleLenWarning:  25,
			SizesRatioMin:    0.5,
			ConvOpenCartPct:  9.0,
			ConvCartOrderPct: 25.0,
			BuyoutMinOrders:  50,
			BuyoutMinPct:     35.0,
			P1StockValueRub:  1000000,
		},
		Storage: config.V2StorageConfig{
			Backend:       "postgres",
			PgDatabase:    "wb_data_test",
			PgPasswordEnv: "PG_PWD",
		},
		HTML: "auto",
	}
}

func (c *Config) applyDefaults() {
	d := defaultConfig()
	if c.Thresholds.TitleLenCritical <= 0 {
		c.Thresholds.TitleLenCritical = d.Thresholds.TitleLenCritical
	}
	if c.Thresholds.TitleLenWarning <= 0 {
		c.Thresholds.TitleLenWarning = d.Thresholds.TitleLenWarning
	}
	if c.Thresholds.SizesRatioMin <= 0 {
		c.Thresholds.SizesRatioMin = d.Thresholds.SizesRatioMin
	}
	if c.Thresholds.ConvOpenCartPct <= 0 {
		c.Thresholds.ConvOpenCartPct = d.Thresholds.ConvOpenCartPct
	}
	if c.Thresholds.ConvCartOrderPct <= 0 {
		c.Thresholds.ConvCartOrderPct = d.Thresholds.ConvCartOrderPct
	}
	if c.Thresholds.BuyoutMinOrders <= 0 {
		c.Thresholds.BuyoutMinOrders = d.Thresholds.BuyoutMinOrders
	}
	if c.Thresholds.BuyoutMinPct <= 0 {
		c.Thresholds.BuyoutMinPct = d.Thresholds.BuyoutMinPct
	}
	if c.Thresholds.P1StockValueRub <= 0 {
		c.Thresholds.P1StockValueRub = d.Thresholds.P1StockValueRub
	}
	if c.Storage.Backend == "" {
		c.Storage.Backend = d.Storage.Backend
	}
	if c.Storage.PgDatabase == "" {
		c.Storage.PgDatabase = d.Storage.PgDatabase
	}
	if c.Storage.PgPasswordEnv == "" {
		c.Storage.PgPasswordEnv = d.Storage.PgPasswordEnv
	}
}

// resolveHTMLPath — три состояния html: "auto" → reports/<имя>-<дата среза>.html
// (дата среза, не «сегодня»: файл имени снапшота, который он описывает),
// "" → не собирать, явный путь → как есть (конвенция size-availability-report).
func resolveHTMLPath(html, snapshotDate, name string) string {
	switch html {
	case "":
		return ""
	case "auto":
		return filepath.Join("reports", fmt.Sprintf("%s-%s.html", name, snapshotDate))
	default:
		return html
	}
}

// fmtRub — тысячи с пробелом + ₽ (консольная сводка).
func fmtRub(v int64) string {
	s := fmt.Sprintf("%d", v)
	var b []byte
	for i, ch := range []byte(s) {
		if i > 0 && (len(s)-i)%3 == 0 {
			b = append(b, ' ')
		}
		b = append(b, ch)
	}
	return string(b) + " ₽"
}

// config.go — конфигурация утилиты card-early-diagnostics (config.yaml + CLI overrides).
package main

import (
	"fmt"

	"github.com/ilkoid/poncho-ai/pkg/config"
	"github.com/ilkoid/poncho-ai/pkg/email"
)

// Config — конфигурация утилиты (config.yaml + CLI overrides).
//
// Storage встраивает config.V2StorageConfig (как у collection-readiness и v2-загрузчиков),
// чтобы backend/dsn/pg_database/pg_password_env работали единообразно.
type Config struct {
	// Storage — параметры подключения к БД. Дефолт wb_data_test: отладка на Маке
	// идёт в тест-БД, боевой прогон на VPS2 переопределяет --db wb_data_prod.
	Storage config.V2StorageConfig `yaml:"storage"`

	// Watch — критерии гендира: кого считать «карточкой без заказов».
	Watch WatchConfig `yaml:"watch"`

	// Thresholds — пороги триггеров диагностики (подсветка xlsx + дерево гипотез).
	Thresholds ThresholdsConfig `yaml:"thresholds"`

	// Onec — параметры 1С-источников (каскад FBO-складов).
	Onec OnecConfig `yaml:"onec"`

	// XLSX — путь к выходному файлу. Пусто → card-diagnostics-YYYYMMDD.xlsx в cwd.
	XLSX string `yaml:"xlsx"`

	// EmbedPhotos — встраивать ли миниатюры WB (100×75 JPEG) в колонку «Фото».
	// Вотчлист мал (~десятки строк), поэтому миниатюры дёшевы.
	EmbedPhotos bool `yaml:"embed_photos"`

	// RetentionDays — хранить дневные срезы N дней (0 = не чистить).
	RetentionDays int `yaml:"retention_days"`

	// Email — опциональная отправка готового xlsx по почте через pkg/email.
	Email EmailConfig `yaml:"email"`
}

// WatchConfig — «кого флагуем». Все параметры гендира вынесены в yaml, чтобы
// регламент ОЭК (к 13.11) мог уточнить пороги без правки кода.
type WatchConfig struct {
	// NoOrdersDays — N полных дней без заказов для сигнала slow_start («выведено,
	// но не разогналась»). Письмо гендира: 3.
	NoOrdersDays int `yaml:"no_orders_days"`

	// SlowStartMaxOrders — «не разогналась»: заказов за жизнь ≤ N (включая ноль).
	// Разрез slow_start/stall: что было ДО тишины — карточка не разогналась с
	// начала продаж или разгонялась и остановилась. Дефолт 2: 0 = «не продалось
	// ни разу», 1-2 = «продалось чуть-чуть и умерло» — обе ранняя неудача.
	SlowStartMaxOrders int `yaml:"slow_start_max_orders"`

	// StallDays — N полных дней тишины для сигнала stall («разгонялась и
	// остановилась», заказов за жизнь больше порога). Тоже 3 по письму; отдельный
	// ключ — вдруг регламент разведёт. Stall — категория наблюдения: длинный хвост
	// одежды продаётся не каждый день.
	StallDays int `yaml:"stall_days"`

	// ModelStatusWhitelist — белый список onec_goods.model_status (фильтр входа:
	// мониторим начало продаж УЖЕ одобренных товаров, статусы подготовки — мимо).
	ModelStatusWhitelist []string `yaml:"model_status_whitelist"`

	// AllowedYears — фильтр по году коллекции: символы 2-3 артикула продавца → 20XX
	// (конвенция репо: allowed_years в collection-readiness, pkg/config YearFilterConfig).
	// Гендира волнует «выведено только что и не продаётся» — а это свежая коллекция
	// с понятным текущим годом ([26] = осень-зима 2026). Годы 2- или 4-значные
	// (26 и 2026 эквивалентны, нормализация в applyDefaults). Пусто = без фильтра.
	// При активном фильтре легаси-артикулы с мусорным «годом» отсеиваются SQL-side.
	AllowedYears []int `yaml:"allowed_years"`

	// FunnelWindowDays — окно воронки (opens/carts), дней.
	FunnelWindowDays int `yaml:"funnel_window_days"`

	// MinSizesRatio — критерий ВХОДА в отбор из презентации ОЭК: доступно не менее
	// 51% размерного ряда. Ниже — карточка не мониторится (товар фактически
	// распродан/выбит, это не «нет заказов при полном ряде»). 0 = критерий выключен.
	// NULL-ratio (нет размерных данных) не отсекается.
	MinSizesRatio float64 `yaml:"min_sizes_ratio"`

	// IncludePreSales — включать info-строки pre_sales (одобрено, карточка есть,
	// но продажы не начались — остатка никогда не было). В процесс 3/5/7 не входят.
	IncludePreSales bool `yaml:"include_pre_sales"`

	// Signals — режим популяции: какие сигналы собираются в срез. Пусто = все
	// (полный режим, обратная совместимость). Пилот ОЭК на VPS2: [slow_start] —
	// stall не собирается, из xlsx уходят колонки, вырожденные для slow start
	// (семаудит kb/24). Допустимые значения: slow_start | stall | pre_sales.
	Signals []string `yaml:"signals"`
}

// SignalAllowed — входит ли сигнал в разрешённые (пустой Signals = все разрешены).
func (w *WatchConfig) SignalAllowed(signal string) bool {
	if len(w.Signals) == 0 {
		return true
	}
	for _, s := range w.Signals {
		if s == signal {
			return true
		}
	}
	return false
}

// SlowStartOnly — режим slow-start-only: популяция сужена до slow_start
// (управляет и набором колонок xlsx — семаудит kb/24).
func (w *WatchConfig) SlowStartOnly() bool {
	return len(w.Signals) == 1 && w.Signals[0] == SignalSlowStart
}

// ThresholdsConfig — пороги триггеров факторов (подсветка + гипотезы).
type ThresholdsConfig struct {
	// TitleLenCritical — «совсем короткое наименование» (символов строго меньше;
	// кейс гендира: «Ботинки» = 7). Плюс триггер: однословное или == предмету.
	TitleLenCritical int `yaml:"title_len_critical"`

	// TitleLenWarning — «коротковатое» (строго меньше).
	TitleLenWarning int `yaml:"title_len_warning"`

	// PhotoMin — норма фото: меньше — триггер (в парке 21% карточек с <4).
	PhotoMin int `yaml:"photo_min"`

	// SizesRatioMin — норма полноты размерного ряда WB/1С: ниже — триггер.
	SizesRatioMin float64 `yaml:"sizes_ratio_min"`

	// CampaignActiveStatuses — статусы кампаний, считающиеся «живыми»
	// (pkg/wb/promotion_types.go: 9 = Активна, 11 = На паузе).
	CampaignActiveStatuses []int `yaml:"campaign_active_statuses"`

	// — v1.1: пороги факторов ОЭК (семаудит kb/business-logic/22) —

	// ConvMinOpens — минимальные открытия 7д для конверсий: ниже — н/д (не 0!).
	ConvMinOpens int `yaml:"conv_min_opens"`

	// ConvLowReliabilityOpens — ниже этого открытий конверсия «низкая достоверность»
	// (50–150: 95%ДИ ±8 п.п. — вердиктов не даём, но значение показываем).
	ConvLowReliabilityOpens int `yaml:"conv_low_reliability_opens"`

	// ConvOpenCartPct — норма конверсии открытие→корзина, % (презентация: 9).
	ConvOpenCartPct float64 `yaml:"conv_open_cart_pct"`

	// ConvCartOrderPct — норма конверсии корзина→заказ, % (презентация: 25).
	ConvCartOrderPct float64 `yaml:"conv_cart_order_pct"`

	// BuyoutMinOrders — гард выкупа: заказов за окно 14д меньше — н/д (презентация: 50).
	BuyoutMinOrders int `yaml:"buyout_min_orders"`

	// BuyoutMinPct — норма выкупа, % (ОЗ26: 35); ниже — триггер (только slow movers
	// со стажем; у slow start почти всегда н/д — нет завершённых заказов).
	BuyoutMinPct float64 `yaml:"buyout_min_pct"`

	// FastSellHorizonDays — горизонт «ранней распродажи», дней: запас меньше — сигнал.
	FastSellHorizonDays int `yaml:"fast_sell_horizon_days"`

	// P1StockValueRub — «значимый остаток», ₽ оценки в розничных ценах. ВРЕМЕННЫЙ
	// дефолт до утверждения порога ОЭК+ДУА (перцентили — на листе «Сводка»).
	P1StockValueRub int64 `yaml:"p1_stock_value_rub"`
}

// OnecConfig — каскад 1С-складов для размерного ряда.
type OnecConfig struct {
	// FboStorages — приоритетные склады (у кого есть строки — берём оттуда).
	FboStorages []string `yaml:"fbo_storages"`

	// FboFallback — fallback, если на приоритетных складах строк нет.
	// «Склад ОПТ» — зеркало-дубль Внукова, в каскад НЕ включать.
	FboFallback []string `yaml:"fbo_fallback"`
}

// EmailConfig — настройки отправки отчёта по почте (как в collection-readiness).
type EmailConfig struct {
	Enabled    bool             `yaml:"enabled"`
	SMTP       email.SMTPConfig `yaml:"smtp"`
	Recipients email.Recipients `yaml:"recipients"`
	Subject    string           `yaml:"subject"`
	Body       string           `yaml:"body"`
}

// loadConfig загружает конфигурацию из YAML файла (defaults → yaml.Unmarshal поверх).
func loadConfig(path string) (*Config, error) {
	cfg := defaultConfig()
	if err := config.LoadYAML(path, cfg); err != nil {
		return nil, err
	}
	if err := validateSignals(cfg.Watch.Signals); err != nil {
		return nil, err
	}
	return cfg, nil
}

// validateSignals — fail-fast на неизвестный сигнал: опечатка в yaml/CLI молча
// сузила бы популяцию до пустой (тот же принцип, что битый конфиг — fatal).
func validateSignals(signals []string) error {
	for _, s := range signals {
		switch s {
		case SignalSlowStart, SignalStall, SignalPreSales:
		default:
			return fmt.Errorf("watch.signals: неизвестный сигнал %q (допустимо slow_start|stall|pre_sales)", s)
		}
	}
	return nil
}

// defaultConfig возвращает конфигурацию по умолчанию.
func defaultConfig() *Config {
	return &Config{
		Storage: config.V2StorageConfig{
			Backend:       "postgres",
			PgDatabase:    "wb_data_test",
			PgPasswordEnv: "PG_PWD",
		},
		Watch: WatchConfig{
			NoOrdersDays:         3,
			SlowStartMaxOrders:   2,
			StallDays:            3,
			ModelStatusWhitelist: []string{"Утверждена к отгрузке"},
			FunnelWindowDays:     7,
			MinSizesRatio:        0.51,
		},
		Thresholds: ThresholdsConfig{
			TitleLenCritical:        20,
			TitleLenWarning:         25,
			PhotoMin:                4,
			SizesRatioMin:           0.5,
			CampaignActiveStatuses:  []int{9},
			ConvMinOpens:            50,
			ConvLowReliabilityOpens: 150,
			ConvOpenCartPct:         9.0,
			ConvCartOrderPct:        25.0,
			BuyoutMinOrders:         50,
			BuyoutMinPct:            35.0,
			FastSellHorizonDays:     14,
			P1StockValueRub:         1000000,
		},
		Onec: OnecConfig{
			FboStorages: []string{"РВБ ФБО"},
			FboFallback: []string{"Внуково"},
		},
		EmbedPhotos:   true,
		RetentionDays: 90,
	}
}

// applyDefaults заполняет нулевые поля значениями по умолчанию (после yaml + до CLI).
func (c *Config) applyDefaults() {
	d := defaultConfig()
	if c.Storage.Backend == "" {
		c.Storage.Backend = d.Storage.Backend
	}
	if c.Storage.PgDatabase == "" {
		c.Storage.PgDatabase = d.Storage.PgDatabase
	}
	if c.Storage.PgPasswordEnv == "" {
		c.Storage.PgPasswordEnv = d.Storage.PgPasswordEnv
	}
	if c.Watch.NoOrdersDays <= 0 {
		c.Watch.NoOrdersDays = d.Watch.NoOrdersDays
	}
	if c.Watch.SlowStartMaxOrders < 0 {
		c.Watch.SlowStartMaxOrders = d.Watch.SlowStartMaxOrders
	}
	if c.Watch.StallDays <= 0 {
		c.Watch.StallDays = d.Watch.StallDays
	}
	if len(c.Watch.ModelStatusWhitelist) == 0 {
		c.Watch.ModelStatusWhitelist = d.Watch.ModelStatusWhitelist
	}
	// Годы: 4-значные → 2-значные (2026 → 26) — конвенция allowed_years по репо.
	for i, y := range c.Watch.AllowedYears {
		if y > 100 {
			c.Watch.AllowedYears[i] = y % 100
		}
	}
	if c.Watch.FunnelWindowDays <= 0 {
		c.Watch.FunnelWindowDays = d.Watch.FunnelWindowDays
	}
	// MinSizesRatio — только защита от отрицательных (0 = выключен осознанно).
	if c.Watch.MinSizesRatio < 0 {
		c.Watch.MinSizesRatio = d.Watch.MinSizesRatio
	}
	if c.Thresholds.TitleLenCritical <= 0 {
		c.Thresholds.TitleLenCritical = d.Thresholds.TitleLenCritical
	}
	if c.Thresholds.TitleLenWarning <= 0 {
		c.Thresholds.TitleLenWarning = d.Thresholds.TitleLenWarning
	}
	if c.Thresholds.PhotoMin <= 0 {
		c.Thresholds.PhotoMin = d.Thresholds.PhotoMin
	}
	if c.Thresholds.SizesRatioMin <= 0 {
		c.Thresholds.SizesRatioMin = d.Thresholds.SizesRatioMin
	}
	if len(c.Thresholds.CampaignActiveStatuses) == 0 {
		c.Thresholds.CampaignActiveStatuses = d.Thresholds.CampaignActiveStatuses
	}
	// v1.1
	if c.Thresholds.ConvMinOpens <= 0 {
		c.Thresholds.ConvMinOpens = d.Thresholds.ConvMinOpens
	}
	if c.Thresholds.ConvLowReliabilityOpens < c.Thresholds.ConvMinOpens {
		c.Thresholds.ConvLowReliabilityOpens = d.Thresholds.ConvLowReliabilityOpens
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
	if c.Thresholds.FastSellHorizonDays <= 0 {
		c.Thresholds.FastSellHorizonDays = d.Thresholds.FastSellHorizonDays
	}
	if c.Thresholds.P1StockValueRub <= 0 {
		c.Thresholds.P1StockValueRub = d.Thresholds.P1StockValueRub
	}
	if len(c.Onec.FboStorages) == 0 {
		c.Onec.FboStorages = d.Onec.FboStorages
	}
	if len(c.Onec.FboFallback) == 0 {
		c.Onec.FboFallback = d.Onec.FboFallback
	}
}

// CascadeStorages — полный список складов каскада в порядке приоритета
// (FboStorages, затем FboFallback; без дублей).
func (c *Config) CascadeStorages() []string {
	out := make([]string, 0, len(c.Onec.FboStorages)+len(c.Onec.FboFallback))
	seen := map[string]bool{}
	for _, s := range append(append([]string{}, c.Onec.FboStorages...), c.Onec.FboFallback...) {
		if s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

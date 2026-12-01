// data.go — строка среза, payload дашборда и рендер-логика (русские ярлыки,
// триггеры подсветки, сводка, перцентили). Семантика и тексты перенесены из
// card-early-diagnostics (row.go, report.go, glossary.go) без изменений:
// дашборд отображает существующие метрики, новых расчётов не вводит.
package main

import (
	"sort"
	"strconv"
	"time"
)

// Коды сигналов (schema.go источника).
const (
	signalSlowStart = "slow_start"
	signalStall     = "stall"
	signalPreSales  = "pre_sales"
)

// SnapshotRow — строка analytical.card_health_daily как из БД (NULL → указатель).
type SnapshotRow struct {
	NmID       int64
	Category1C string
	SubjectWB  string
	Article1C  string
	TitleWB    string
	Season1C   string

	SalesStart   *string
	AnchorSource string
	FullDays     int
	Signal       string
	OrdersTotal  int64
	CancelsTotal int64 // отменённых заказов за жизнь (is_cancel=true) — не спрос
	Opens7d      int64
	Carts7d      int64

	IsShadowed *bool
	CardRating *float64
	NameIM1C   string

	WBStockTotal   *int64
	SizesWB        *int     // размеров с остатком>0 на складах WB (FBO)
	SizesTotal     *int     // всего размеров в карточке WB (card_sizes); nil = строки нет
	SizesAvailPct  *float64 // доступно размеров, %; nil = н/д
	LastSupplyDate *string  // последняя поставка с nm; nil = нет в истории
	StockAvail     string
	Campaigns      int
	Feedbacks      *int
	Questions      *int

	ConvOpenCart    *float64
	ConvCartOrder   *float64
	ConvReliability *string
	BuyoutPct       *float64
	BuyoutOrders    *int64

	OrdersRate   *float64
	DaysLeft     *float64
	FastSellRisk *bool
	StockValue   *int64 // оценка ВСЕГО товара артикула (товарный отчёт, диагностическая)
	StockValueWB *int64 // «держит на WB»: остаток WB × цена WB — главный денежной показатель (v1.2)
	Priority     string

	// В2. Поставка и поиск (v2.0 источника).
	LastSupplyStatus *int     // statusID последней поставки (1-6, официальный enum WB)
	SearchAvgPosDB   *float64 // средняя позиция в органике из СРЕЗА (колонка v2.0); nil = нет строки

	// Ценовой контекст (v2.1 источника): сырьевые цены, БЕЗ производных —
	// спред и прочие расчёты пользователь отверг. v2.2 (терминология 30.11):
	// «переоценка» = смена БАЗОВОЙ цены в 1С; смена витринной цены WB —
	// отдельная колонка.
	PriceWB         *float64 // цена продавца после скидки (COALESCE(discounted_price, price); не витринная — замер 01.12)
	PriceClubWB     *float64 // цена WB Клуба (club_discounted_price)
	DiscountPct     *int     // скидка продавца, % — готовое поле WB (discount)
	PriceOEK        *float64 // «Розничная цена ОЭК» — прямой тип цены 1С (onec_prices)
	PriceChanged14d *bool    // витринная цена WB менялась за 14д (срезы product_prices); nil = н/д (нет среза −14д)
	OekReval14d     *bool    // переоценка 1С: базовая цена («Розничная цена ОЭК») менялась за 14д; nil = н/д (нет цены ОЭК или среза −14д)

	TopHypothesis string

	// Рендер-поля (из card_photos/campaign_stats/search_positions, в БД среза не живут).
	PhotoTM    string
	PhotoBig   string
	PromoViews *int64   // показы кампаний за 7д; nil = кампаний/статистики нет
	SearchVis  *float64 // доля видимости в поиске (последний срез); nil = нет данных
	SearchTop  *int64   // кластеров в топ-100
	SearchAvg  *float64 // средняя позиция (живой джойн подсказки)
}

// ── Русские ярлыки (дословный перенос report.go источника) ──

// anchorSourceRu — v2.0: значение stock_products больше не пишется (товарный
// отчёт вырезан из каскада якоря правилом FBO 29.11).
func anchorSourceRu(src string) string {
	switch src {
	case "stocks":
		return "остаток WB"
	case "funnel_open":
		return "первый показ"
	case "cards_created":
		return "создание карточки"
	default:
		return "—"
	}
}

func signalRu(s string) string {
	switch s {
	case signalSlowStart:
		return "медленный старт"
	case signalStall:
		return "остановка продаж"
	case signalPreSales:
		return "продажи не начались"
	default:
		return s
	}
}

func availabilityRu(code string) string {
	switch code {
	case "nonLiquid":
		return "залежался (неликвид)"
	case "balanced":
		return "баланс (норма)"
	case "deficient":
		return "дефицит (мало товара)"
	case "nonActual":
		return "неактуальный (не сезон)"
	case "actual":
		return "актуальный (продаётся)"
	case "invalidData":
		return "не рассчитано"
	default:
		return code
	}
}

func reliabilityRu(v *string) string {
	if v == nil {
		return "н/д"
	}
	switch *v {
	case "ok":
		return "ок"
	case "low":
		return "низкая"
	default:
		return *v
	}
}

// supplyStatusRu — официальные названия статусов поставки WB ДОСЛОВНО
// (07-orders-fbw.yaml:1663, enum HandySupplyStatus; в данных встречаются
// 1/2/3/5). Неизвестный код показывается как есть, не маскируется (та же
// политика, что availabilityRu). Перенос report.go источника v2.0.
func supplyStatusRu(v *int) string {
	if v == nil {
		return ""
	}
	switch *v {
	case 1:
		return "не запланировано"
	case 2:
		return "запланировано"
	case 3:
		return "отгрузка разрешена"
	case 4:
		return "идёт приёмка"
	case 5:
		return "принято"
	case 6:
		return "отгружено на воротах"
	default:
		return strconv.Itoa(*v)
	}
}

// ── Payload ──

// DashRow — строка для браузера: готовые к показу значения (н/д уже текстом),
// сырые коды для фильтров и флаги подсветки (hl), посчитанные в Go.
type DashRow struct {
	// Идентификация.
	Cat1     string `json:"cat1"`
	Subject  string `json:"subject"`
	Article  string `json:"article"`
	Nm       int64  `json:"nm"`
	Title    string `json:"title"`
	Season   string `json:"season"`
	NameIM1C string `json:"name_1c"`

	// Продажи (строковые даты уже с «—» для пустых).
	Start     string `json:"start"`
	Anchor    string `json:"anchor"`
	Days      int    `json:"days"`
	Signal    string `json:"signal"`     // по-русски
	SignalRaw string `json:"signal_raw"` // код (фильтр)
	Orders    int64  `json:"orders"`
	Cancels   int64  `json:"cancels"` // отменённые заказы за жизнь — не спрос
	Opens7d   int64  `json:"opens"`
	Carts7d   int64  `json:"carts"`

	// Воронка/выкуп (н/д = null в JSON: «н/д ≠ 0»).
	ConvOpenCart  *float64 `json:"c_oc"`
	ConvCartOrder *float64 `json:"c_co"`
	Reliab        string   `json:"reliab"` // по-русски (н/д текстом)
	ReliabRaw     *string  `json:"reliab_raw"`
	BuyoutPct     *float64 `json:"buyout"`
	BuyoutOrders  *int64   `json:"orders14"`
	OrdersRate    *float64 `json:"rate"`
	DaysLeft      *float64 `json:"daysleft"`
	FastSellRisk  *bool    `json:"fastrisk"`
	StockValue    *int64   `json:"sval"`    // весь товар артикула (диагностическая)
	StockValueWB  *int64   `json:"sval_wb"` // «держит на WB» — главный денежной показатель
	Priority      string   `json:"prio"`

	// Факторы.
	IsShadowed *bool    `json:"shadow"`
	ShadowTxt  string   `json:"shadow_txt"` // ДА | «» | н/д
	CardRating *float64 `json:"rating"`
	StockTotal *int64   `json:"stock"`
	SizesWB    *int     `json:"swb"`
	SizesTotal *int     `json:"stotal"`    // всего размеров карточки WB
	Avail      string   `json:"avail"`     // по-русски
	AvailRaw   string   `json:"avail_raw"` // код WB
	Campaigns  int      `json:"camps"`
	Feedbacks  *int     `json:"feedbacks"`
	Questions  *int     `json:"questions"`

	// В2. Поставка и поиск (v2.0).
	SizesAvailPct  *float64 `json:"savail"`   // доступно размеров, %
	SupplyDate     *string  `json:"supply_d"` // последняя поставка; nil = н/д
	SupplyStatus   string   `json:"supply_s"` // по-русски (официальный enum WB); "" = н/д
	SearchAvgPosDB *float64 `json:"apos"`     // средняя позиция из среза; nil = н/д

	// Ценовой контекст (v2.1+v2.2): сырьевые цены без производных (спред отвергнут);
	// терминология 30.11 разводит витринный факт и переоценку 1С.
	PriceWB         *float64 `json:"pwb"`   // цена WB — продавца после скидки, не витринная; nil = н/д
	PriceClubWB     *float64 `json:"pclub"` // цена WB Клуба; nil = н/д
	DiscountPct     *int     `json:"disc"`  // скидка продавца, % (готовое поле WB)
	PriceOEK        *float64 `json:"poek"`  // розничная цена ОЭК (1С); nil = н/д
	PriceChanged14d *bool    `json:"pchg"`  // витринная цена WB менялась 14д; nil = н/д (молодая цена)
	OekReval14d     *bool    `json:"oeval"` // переоценка ОЭК 14д (смена базовой цены 1С); nil = н/д

	// Итог.
	Hypothesis string `json:"hypo"`

	// Рендер.
	PhotoTM    string   `json:"photo_tm"`
	PhotoBig   string   `json:"photo_big"`
	PromoViews *int64   `json:"promo_views"` // показы кампаний 7д (тултип)
	SearchVis  *float64 `json:"svis"`        // видимость в поиске, доля 0..1 (тултип)
	SearchTop  *int64   `json:"stop100"`     // кластеров топ-100 (тултип)
	SearchAvg  *float64 `json:"spos"`        // средняя позиция (тултип)

	// Подсветка (посчитана в Go по порогам конфига — тех же, что у xlsx).
	HL rowHighlight `json:"hl"`
}

// rowHighlight — триггеры ячеек: JS только красит, решений не принимает.
// Дни: 0 = нет, 3 = янтарь (3–4), 5 = оранж (5–6), 7 = красный (7+).
type rowHighlight struct {
	Days       int    `json:"days"`
	Title      string `json:"title"`    // "" | warn | bad
	SizesAvail bool   `json:"savail"`   // выбитый ряд: доступно размеров < нормы
	Shadow     bool   `json:"shadow"`   // скрыта
	Avail      bool   `json:"avail"`    // nonLiquid
	Camps      bool   `json:"camps"`    // нет кампаний и нет открытий
	ConvOC     bool   `json:"c_oc"`     // откр→корз ниже нормы (достоверность «ок»)
	ConvCO     bool   `json:"c_co"`     // корз→зак ниже нормы (достоверность «ок»)
	Buyout     bool   `json:"buyout"`   // выкуп ниже нормы (гард исполнен)
	FastSell   bool   `json:"fastrisk"` // риск распродажи
	P1         bool   `json:"p1"`       // приоритет P1
}

// snapshotCounts — счётчики среза (эквивалент листа «Сводка» xlsx).
type snapshotCounts struct {
	Total    int `json:"total"`
	Slow     int `json:"slow"`
	Stall    int `json:"stall"`
	Pre      int `json:"pre"`
	Days34   int `json:"days34"`
	Days56   int `json:"days56"`
	Days7    int `json:"days7"`
	Shadowed int `json:"shadowed"`
	NoVis    int `json:"novis"`
	P1       int `json:"p1"`
	P2       int `json:"p2"`
	P3       int `json:"p3"`
	FastSell int `json:"fastsell"`
}

// stockValueSummary — перцентили розничной оценки остатков (калибровка порога
// P1 «значимый остаток»; утверждают ОЭК+ДУА — вердикт С4/П4 семаудита kb/22).
type stockValueSummary struct {
	N   int   `json:"n"`
	P50 int64 `json:"p50"`
	P75 int64 `json:"p75"`
	P90 int64 `json:"p90"`
	Max int64 `json:"max"`
	Sum int64 `json:"sum"`
}

// meta — шапка дашборда (передаётся в JS как P.meta).
type meta struct {
	SnapshotDate string            `json:"snapshot_date"`
	GeneratedAt  string            `json:"generated_at"`
	DB           string            `json:"db"`
	SlowOnly     bool              `json:"slow_only"`
	Counts       snapshotCounts    `json:"counts"`
	StockValue   stockValueSummary `json:"stock_value"`
	Thresholds   ThresholdsConfig  `json:"thresholds"`
	Availability map[string]int    `json:"availability"` // код WB → строк среза
}

// payload — весь JSON, уезжающий в браузер.
type payload struct {
	Meta meta      `json:"meta"`
	Cols []dashCol `json:"cols"`
	Rows []DashRow `json:"rows"`
}

// buildPayload собирает payload из строк среза: сводка, перцентили, ярлыки,
// подсветка, набор колонок по режиму.
func buildPayload(rows []SnapshotRow, snapshotDate, db string, cfg *Config) *payload {
	counts := snapshotCounts{}
	stockValues := make([]int64, 0, len(rows))
	availCounts := map[string]int{}
	slowOnly := len(rows) > 0
	for i := range rows {
		r := &rows[i]
		switch r.Signal {
		case signalSlowStart:
			counts.Slow++
		case signalStall:
			counts.Stall++
			slowOnly = false
		case signalPreSales:
			counts.Pre++
			slowOnly = false
		default:
			slowOnly = false
		}
		switch {
		case r.FullDays >= 7:
			counts.Days7++
		case r.FullDays >= 5:
			counts.Days56++
		case r.FullDays >= 3:
			counts.Days34++
		}
		if r.IsShadowed != nil && *r.IsShadowed {
			counts.Shadowed++
		}
		if r.Opens7d == 0 {
			counts.NoVis++
		}
		switch r.Priority {
		case "P1":
			counts.P1++
		case "P2":
			counts.P2++
		case "P3":
			counts.P3++
		}
		if r.FastSellRisk != nil && *r.FastSellRisk {
			counts.FastSell++
		}
		if r.StockValueWB != nil {
			stockValues = append(stockValues, *r.StockValueWB)
		}
		if r.StockAvail != "" {
			availCounts[r.StockAvail]++
		}
	}
	counts.Total = len(rows)

	// Перцентили «Держит ₽ WB» (главный денежной показатель, решение 29.11) —
	// тот же метод, что addSummarySheet источника: сортировка, индексы
	// n/2 · 3n/4 · 9n/10.
	sort.Slice(stockValues, func(i, j int) bool { return stockValues[i] < stockValues[j] })
	sv := stockValueSummary{N: len(stockValues)}
	if len(stockValues) > 0 {
		sv.P50 = stockValues[len(stockValues)/2]
		sv.P75 = stockValues[len(stockValues)*3/4]
		sv.P90 = stockValues[len(stockValues)*9/10]
		sv.Max = stockValues[len(stockValues)-1]
		for _, v := range stockValues {
			sv.Sum += v
		}
	}

	dash := make([]DashRow, len(rows))
	for i := range rows {
		dash[i] = toDashRow(&rows[i], cfg)
	}

	return &payload{
		Meta: meta{
			SnapshotDate: snapshotDate,
			GeneratedAt:  time.Now().In(moscow()).Format("02.01.2006 15:04"),
			DB:           db,
			SlowOnly:     slowOnly,
			Counts:       counts,
			StockValue:   sv,
			Thresholds:   cfg.Thresholds,
			Availability: availCounts,
		},
		Cols: activeDashCols(slowOnly),
		Rows: dash,
	}
}

// moscow — МСК для штампа генерации (конвенция fbs-supplies-report: не локальное
// время машины).
func moscow() *time.Location {
	loc, err := time.LoadLocation("Europe/Moscow")
	if err != nil {
		return time.FixedZone("MSK", 3*3600)
	}
	return loc
}

// toDashRow — конвертация строки БД в браузерную: русские ярлыки, «—» для
// пустых дат, подсветка по порогам.
func toDashRow(r *SnapshotRow, cfg *Config) DashRow {
	d := DashRow{
		Cat1:     r.Category1C,
		Subject:  r.SubjectWB,
		Article:  r.Article1C,
		Nm:       r.NmID,
		Title:    r.TitleWB,
		Season:   r.Season1C,
		NameIM1C: r.NameIM1C,

		Start:     dateOrDash(r.SalesStart),
		Anchor:    anchorSourceRu(r.AnchorSource),
		Days:      r.FullDays,
		Signal:    signalRu(r.Signal),
		SignalRaw: r.Signal,
		Orders:    r.OrdersTotal,
		Cancels:   r.CancelsTotal,
		Opens7d:   r.Opens7d,
		Carts7d:   r.Carts7d,

		ConvOpenCart:  r.ConvOpenCart,
		ConvCartOrder: r.ConvCartOrder,
		Reliab:        reliabilityRu(r.ConvReliability),
		ReliabRaw:     r.ConvReliability,
		BuyoutPct:     r.BuyoutPct,
		BuyoutOrders:  r.BuyoutOrders,
		OrdersRate:    r.OrdersRate,
		DaysLeft:      r.DaysLeft,
		FastSellRisk:  r.FastSellRisk,
		StockValue:    r.StockValue,
		StockValueWB:  r.StockValueWB,
		Priority:      r.Priority,

		IsShadowed: r.IsShadowed,
		ShadowTxt:  shadowTxt(r.IsShadowed),
		CardRating: r.CardRating,
		StockTotal: r.WBStockTotal,
		SizesWB:    r.SizesWB,
		SizesTotal: r.SizesTotal,
		Avail:      availabilityRu(r.StockAvail),
		AvailRaw:   r.StockAvail,
		Campaigns:  r.Campaigns,
		Feedbacks:  r.Feedbacks,
		Questions:  r.Questions,

		SizesAvailPct:  r.SizesAvailPct,
		SupplyDate:     r.LastSupplyDate,
		SupplyStatus:   supplyStatusRu(r.LastSupplyStatus),
		SearchAvgPosDB: r.SearchAvgPosDB,

		PriceWB:         r.PriceWB,
		PriceClubWB:     r.PriceClubWB,
		DiscountPct:     r.DiscountPct,
		PriceOEK:        r.PriceOEK,
		PriceChanged14d: r.PriceChanged14d,
		OekReval14d:     r.OekReval14d,

		Hypothesis: r.TopHypothesis,

		PhotoTM:    r.PhotoTM,
		PhotoBig:   r.PhotoBig,
		PromoViews: r.PromoViews,
		SearchVis:  r.SearchVis,
		SearchTop:  r.SearchTop,
		SearchAvg:  r.SearchAvg,
	}

	// ── Подсветка (перенос триггеров exportXLSX v2.0) ──
	hl := rowHighlight{}
	switch {
	case r.FullDays >= 7:
		hl.Days = 7
	case r.FullDays >= 5:
		hl.Days = 5
	case r.FullDays >= 3:
		hl.Days = 3
	}
	if titleBad(r.TitleWB, r.SubjectWB, &cfg.Thresholds) {
		hl.Title = "bad"
	} else if titleShort(r.TitleWB, &cfg.Thresholds) {
		hl.Title = "warn"
	}
	// Выбитый ряд: доступно размеров карточки WB < sizes_ratio_min × 100 (v2.0
	// заменила WB/1С; новые колонки «Отменённых»/«Поставки»/«Позиция» — без триггеров).
	hl.SizesAvail = r.SizesAvailPct != nil && *r.SizesAvailPct < cfg.Thresholds.SizesRatioMin*100
	hl.Shadow = r.IsShadowed != nil && *r.IsShadowed
	hl.Avail = r.StockAvail == "nonLiquid"
	hl.Camps = r.Opens7d == 0 && r.Campaigns == 0 && r.Signal != signalPreSales
	// Конверсии — только при достоверности «ок» (на «низкой» вердиктов не даём).
	if r.ConvReliability != nil && *r.ConvReliability == "ok" {
		hl.ConvOC = r.ConvOpenCart != nil && *r.ConvOpenCart < cfg.Thresholds.ConvOpenCartPct
		hl.ConvCO = r.ConvCartOrder != nil && *r.ConvCartOrder < cfg.Thresholds.ConvCartOrderPct
	}
	// Выкуп — при исполненном гарде заказов (buyout_orders ≥ порога).
	hl.Buyout = r.BuyoutOrders != nil && *r.BuyoutOrders >= int64(cfg.Thresholds.BuyoutMinOrders) &&
		r.BuyoutPct != nil && *r.BuyoutPct < cfg.Thresholds.BuyoutMinPct
	hl.FastSell = r.FastSellRisk != nil && *r.FastSellRisk
	hl.P1 = r.Priority == "P1"
	d.HL = hl
	return d
}

func dateOrDash(s *string) string {
	if s == nil || *s == "" {
		return "—"
	}
	return *s
}

func shadowTxt(v *bool) string {
	if v == nil {
		return "н/д"
	}
	if *v {
		return "ДА"
	}
	return ""
}

// ── Триггеры наименования (дословный перенос detect.go источника) ──

func titleBad(title, subject string, cfg *ThresholdsConfig) bool {
	t := trimSpaces(title)
	if t == "" {
		return true
	}
	return len([]rune(t)) < cfg.TitleLenCritical ||
		titleWordCount(t) == 1 ||
		titleEqSubject(t, subject)
}

func titleShort(title string, cfg *ThresholdsConfig) bool {
	t := trimSpaces(title)
	return t != "" && len([]rune(t)) < cfg.TitleLenWarning
}

func titleWordCount(s string) int {
	n := 0
	inWord := false
	for _, r := range s {
		if r == ' ' || r == '\t' {
			inWord = false
		} else if !inWord {
			inWord = true
			n++
		}
	}
	return n
}

func titleEqSubject(title, subject string) bool {
	return trimSpaces(title) != "" && trimSpaces(title) == trimSpaces(subject)
}

func trimSpaces(s string) string {
	start, end := 0, len(s)
	for start < end && (s[start] == ' ' || s[start] == '\t') {
		start++
	}
	for end > start && (s[end-1] == ' ' || s[end-1] == '\t') {
		end--
	}
	return s[start:end]
}

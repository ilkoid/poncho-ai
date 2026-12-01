// row.go — финальная строка среза analytical.card_health_daily (+ render-поля).
package main

// Row — обогащённая строка вотчлиста: то, что пишется в БД, плюс поля,
// живущие только при рендере xlsx (HypoCode для сводки, PhotoTM/PhotoBig).
type Row struct {
	SnapshotDate string
	NmID         int64

	// А. Идентификация
	Category1C string
	SubjectWB  string
	Article1C  string
	TitleWB    string
	Season1C   string

	// Б. Продажи
	SalesStart   string // '' = продажи не начались
	AnchorSource string
	FullDays     int
	Signal       string
	LastOrder    string // '' = заказов не было никогда
	OrdersTotal  int64  // заказов за жизнь (is_cancel=false) — критерий разреза slow_start/stall
	CancelsTotal int64  // отменённых заказов за жизнь (is_cancel=true) — не спрос, диагностика
	Opens7d      int64
	Carts7d      int64

	// Б/В. Воронка, выкуп и приоритет (v1.1; nil = нет данных, никогда «ноль»)
	FunnelDays      *int     // дней окна 7д со строками воронки
	ConvOpenCart    *float64 // открытие→корзина, %; nil = нет данных/нет открытий
	ConvCartOrder   *float64 // корзина→заказ, %; nil = нет данных/нет корзин
	ConvReliability *string  // ok | low; nil = открытий меньше минимума
	BuyoutPct       *float64 // выкуп среди завершённых заказов, %, окно 14д
	BuyoutOrders    *int64   // заказы воронки за окно выкупа (гард ≥50)
	OrdersRate      *float64 // заказов/день за 7д (воронка)
	DaysLeft        *float64 // запас в днях; nil при темпе 0
	FastSellRisk    *bool    // дней запаса меньше горизонта
	StockValue      *int64   // оценка ВСЕГО товара артикула в розничных ценах WB (товарный отчёт); nil = н/д
	StockValueWB    *int64   // «держит на WB»: остаток WB × цена WB, ₽ — главный денежной показатель (решение 29.11)
	P1Significant   *bool    // «значимый остаток» по «Держит ₽ WB»; nil = стоимости нет
	Priority        string   // P1 | P2 | P3 ('' не бывает для строк среза)

	// В. Факторы
	IsShadowed    *bool
	CardRating    *float64
	TitleLen      int
	DescLen       int // длина описания карточки, символы (0 = описания нет)
	NameIM1C      string
	PhotoCount    int
	HasVideo      bool
	CharCount     int
	WBStockTotal  *int64
	SizesWB       *int     // размеров с остатком>0 на складах WB (FBO)
	SizesTotal    *int     // всего размеров в карточке WB (card_sizes); nil = строки нет
	SizesAvailPct *float64 // доступно размеров, % = SizesWB/SizesTotal×100; nil = н/д
	StockAvail    string
	Campaigns     int
	Feedbacks     int // отзывов за жизнь
	Questions     int // вопросов покупателей за жизнь

	// В2. Поставка и поиск (v2.0, Б3/Б7)
	LastSupplyDate   *string  // дата последней поставки с этим nm; nil = нет в истории
	LastSupplyStatus *int     // statusID той поставки (1-6, официальный enum WB)
	SearchAvgPos     *float64 // средняя позиция в органике, последний срез; nil = нет строки

	// В3. Цена (v2.1): только сырьё, совпавшее в сверках; производных нет.
	PriceWB         *float64 // цена продавца после скидки (Seller API discounted_price; витрина ниже: слой ×0,79 + клуб); nil = нет строки цены
	PriceClubWB     *float64 // цена WB Клуба (club_discounted_price) — что видит подписчик; nil = нет строки
	DiscountPct     *int     // скидка продавца, % (готовое поле WB); nil = нет строки
	PriceOEK        *float64 // «Розничная цена ОЭК» (1С, onec_prices); nil = типа цены нет
	PriceChanged14d *bool    // витринная цена WB менялась за 14д (срезы product_prices); nil = н/д (нет среза −14д)
	OekReval14d     *bool    // переоценка 1С: базовая цена («Розничная цена ОЭК») менялась за 14д; nil = н/д (нет цены ОЭК или среза −14д)

	// Г. Итог
	TopHypothesis string
	HypoCode      string // только для сводки xlsx, в БД не пишется

	// Render-поля (в БД не пишутся).
	PhotoTM  string
	PhotoBig string
}

// AnchorSourceRu — якорь начала продаж по-русски (для xlsx).
func (r *Row) AnchorSourceRu() string {
	switch r.AnchorSource {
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

// SignalRu — сигнал по-русски (для xlsx).
func (r *Row) SignalRu() string {
	switch r.Signal {
	case SignalSlowStart:
		return "медленный старт"
	case SignalStall:
		return "остановка продаж"
	case SignalPreSales:
		return "продажи не начались"
	default:
		return r.Signal
	}
}

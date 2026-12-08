// Package mpstats — v2-загрузчик рыночного бенчмарка предмета WB из внешней
// аналитики MPStats.io (REST-канал, PG-only).
//
// Ежедневный срез по предметам нашего ассортимента (~256 subject_name из
// public.cards): справочник предметов MPStats, дневные агрегаты предмета
// (/subject/by_date) и топ-товары предмета (/subject/items) за окно 28д.
// Всё пишется как RAW (schema public, таблицы mpstats_*): каждая строка
// хранит исходный JSON в Raw — страховка от дрейфа полей API.
//
// Семантика (аудит kb/45, 04.12):
//   - fbs=1 всегда = весь WB (FBO+FBS); при fbs=0 метрики врут.
//   - «сегодня» в d1/d2 не передаём: срез = [d2−27, d2], d2=вчера.
//   - by_date: sales/revenue — потоки (суммировать можно); items/balance/
//     avg_price/comments/rating — снапшот-на-день.
//   - items: строки — 28д-агрегаты «на snapshot_date», окна соседних снапшотов
//     перекрываются — потребителям sum() по snapshot_date запрещён.
//   - sellers: топ-200 по выручке (кап ручки), все метрики строки — в пределах
//     предмета; sum() по snapshot_date и суммирование продавца по предметам
//     запрещены; «мы» = seller_id 799 (= supplier_id), матч по ID (kb/46).
//   - keywords: топ поисковых запросов ниши (кап ручки 5000, порядок не
//     частотный — локальная сортировка по count); все метрики — снапшот на
//     d2, окно d1 влияет только на items_count; count и wb_count — разные
//     шкалы (внутренний индекс MPStats vs «частотность на WB»), conversion —
//     самостоятельная метрика; sum() по snapshot_date запрещён (kb/47).
//   - Фаза C (P4, категорийный rollup — kb/48): справочник категорий
//     /category/list (TTL 7д, снимок на дату), мост «предмет → его
//     категории» /subject/categories (TTL 7д, полный список, история срезов),
//     дневные тоталы /category/by_date + топ-200 продавцов /category/sellers
//     по фокус-набору ≤max_categories категорий с весом Σrevenue связей;
//     rollup СУММИРОВАНИЕМ предметов запрещён (двойной счёт, issue #14);
//     дерево категорий не аддитивно (родитель меньше ребёнка); промо-пути
//     нормализуются локальными алиасами по наибольшему суффиксу из словаря.
//   - Доля рынка = наш гросс-выкуп (public.sales) / total предмета
//     (mpstats_subject_daily.revenue за окно), НЕ от топ-500.
//
// Key design (по канону pkg/itemrating): автономный домен без зависимости от
// pkg/wb — MPStats чужой сервис, тонкий HTTP-клиент свой (прецедент ФСА).
package mpstats

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"time"
)

// PageSizeMax — потолок окна AG-Grid (startRow..endRow) за один вызов.
const PageSizeMax = 500

// KeywordsCap — потолок ручки /subject/keywords: ровно 5000 queries
// независимо от body/пагинации (пробы 04.12; план/аудит kb/47).
const KeywordsCap = 5000

// num — число, которое MPStats шлёт то числом, то строкой ('17.00' в примерах
// спеки /subject/list против живых чисел). Все числовые поля API декодируются
// через num; точность double достаточна (величины ≤ ~1e12 < 2^53).
type num float64

// UnmarshalJSON принимает число, строку с числом и null (null → 0).
func (n *num) UnmarshalJSON(b []byte) error {
	s := strings.TrimSpace(string(b))
	if s == "" || s == "null" {
		*n = 0
		return nil
	}
	if len(s) >= 2 && s[0] == '"' {
		if s == `""` {
			*n = 0
			return nil
		}
		s = strings.TrimSpace(s[1 : len(s)-1])
		if s == "" {
			*n = 0
			return nil
		}
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return err
	}
	*n = num(f)
	return nil
}

// Float возвращает значение как float64.
func (n num) Float() float64 { return float64(n) }

// Int64 возвращает значение как int64 (обрезание дробной части — поля счётчиков).
func (n num) Int64() int64 { return int64(n) }

// NumOf конструирует num из float64 — для внешних пакетов (тесты репозиториев,
// моки), которым поле num непрозрачно.
func NumOf(f float64) num { return num(f) }

// numPtr — nullable-вариант num (план P5/R4, аудит kb/54 N1): у полей
// avg_organic_position / organic_position / ad_original_position «нет данных»
// (null) — это НЕ 0, поэтому num (разворачивающий null в 0, types.go выше)
// для них искажает семантику; numPtr хранит флаг наличия и пишется в PG как
// NULL. Декод: null/"" → не задано; число/строка с числом — как num.
type numPtr struct {
	v  num
	ok bool
}

// UnmarshalJSON принимает null (→ не задано) и всё, что принимает num.
func (n *numPtr) UnmarshalJSON(b []byte) error {
	s := strings.TrimSpace(string(b))
	if s == "" || s == "null" || s == `""` {
		n.v, n.ok = 0, false
		return nil
	}
	var v num
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	n.v, n.ok = v, true
	return nil
}

// IsSet сообщает, было ли значение (false → в БД пишется NULL).
func (n numPtr) IsSet() bool { return n.ok }

// Float возвращает значение (не задано → 0; проверяйте IsSet).
func (n numPtr) Float() float64 { return n.v.Float() }

// Arg возвращает аргумент для pgx: nil = NULL, иначе float64.
func (n numPtr) Arg() any {
	if !n.ok {
		return nil
	}
	return n.v.Float()
}

// NumPtrOf конструирует заданное значение (для моков/тестов).
func NumPtrOf(f float64) numPtr { return numPtr{v: num(f), ok: true} }

// AdAutoOf конструирует auto-объект активной автокампании (для моков/тестов
// репозиториев; original_position — не задан = NULL, как в живых пробах).
func AdAutoOf(cpm float64, adType string, adPosition float64) adAuto {
	return adAuto{Present: true, CPM: num(cpm), AdType: adType, AdPosition: num(adPosition)}
}

// AdAutoZero конструирует auto=0 «кампании нет» (для моков/тестов).
func AdAutoZero() adAuto { return adAuto{} }

// adAuto — ПОЛИМОРФНОЕ поле auto точки dates{} слова ответа
// /items/{nmId}/keywords (план P5 §0/§3, аудит kb/54 N1): при активной
// автокампании — объект {cpm, original_position, ad_type, ad_position}
// (~69% точек пробы), при её отсутствии — ЧИСЛО 0 (~31% точек; json-число
// в структуру не декодируется — потому свой UnmarshalJSON). Число 0 (и null,
// которого в пробах не было, но безопасно считать тем же) = кампании нет →
// ВСЕ ad_* колонки позиционной строки NULL; булев флаг в БД не нужен —
// заполненность ad_type самодостаточна. Внутри объекта original_position
// бывает null (проба 08.12) — nullable numPtr.
type adAuto struct {
	Present          bool   // объект = кампания есть; число 0/null = нет
	CPM              num    `json:"cpm"`
	OriginalPosition numPtr `json:"original_position"`
	AdType           string `json:"ad_type"`
	AdPosition       num    `json:"ad_position"`
}

// UnmarshalJSON развивает полиморфизм: объект → Present=true с полями;
// число (обычно 0) или null → Present=false (ad_* NULL).
func (a *adAuto) UnmarshalJSON(b []byte) error {
	s := strings.TrimSpace(string(b))
	if s == "" || s == "null" {
		*a = adAuto{}
		return nil
	}
	if s[0] != '{' {
		// Число (0 = «кампании нет»; иные числа не встречались — трактуем
		// одинаково: автокампании нет).
		*a = adAuto{}
		return nil
	}
	type alias adAuto
	var v alias
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	*a = adAuto(v)
	a.Present = true
	return nil
}

// SubjectRow — строка справочника предметов (POST /subject/list).
// Зерно: mpstats_subject_id (PK).
//
// Готча: комиссии здесь называются commision_* (опечатка API) и в примерах
// спеки приходят строками; в /subject/items те же комиссии — commission_*
// числами. Живой формат имени — «Категория / Предмет» (поле category из
// примера спеки в живых ответах встречается не всегда).
type SubjectRow struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Category string `json:"category"`

	FirstDate           string `json:"first_date"`
	CommisionFBO        num    `json:"commision_fbo"` // опечатка API, не переименовывать
	CommisionFBS        num    `json:"commision_fbs"`
	Purchase            num    `json:"purchase"`
	PurchaseAfterReturn num    `json:"purchase_after_return"`

	Items            num `json:"items"`
	ItemsNew         num `json:"items_new"`
	ItemsWithSells   num `json:"items_with_sells"`
	Brands           num `json:"brands"`
	Sellers          num `json:"sellers"`
	Sales            num `json:"sales"`
	SalesEstimated   num `json:"sales_estimated"`
	Revenue          num `json:"revenue"`
	RevenueEstimated num `json:"revenue_estimated"`

	MedianPriceFinal num `json:"median_price_final"`
	AvgPriceFinal    num `json:"avg_price_final"`
	TurnoverInDays   num `json:"turnover_in_days"`
	LostProfit       num `json:"lost_profit"`

	// Raw — исходный JSON строки (страховка дрейфа полей).
	Raw []byte `json:"-"`
}

// UnmarshalJSON декодирует строку и сохраняет её исходный JSON в Raw.
func (r *SubjectRow) UnmarshalJSON(b []byte) error {
	type alias SubjectRow
	var a alias
	if err := json.Unmarshal(b, &a); err != nil {
		return err
	}
	*r = SubjectRow(a)
	r.Raw = append([]byte(nil), b...)
	return nil
}

// DailyRow — один день предмета (POST /subject/by_date, groupBy=day).
// Зерно: (subject_id, period_date); upsert идемпотентен, самолечит дыры.
//
// Потоки (суммировать по окну можно): Sales, Revenue, RevenueEstimated,
// RevenueEstimatedBeforeSPP. Снапшот-на-день (НЕ суммировать): Balance,
// BalancePrice, Items, ItemsWithSells, Brands, Sellers, AvgPrice, Comments,
// Rating.
type DailyRow struct {
	SubjectID  int64
	PeriodDate string `json:"period"` // YYYY-MM-DD

	Balance      num `json:"balance"`
	BalancePrice num `json:"balance_price"`
	AvgPrice     num `json:"avg_price"`
	AvgSalePrice num `json:"avg_sale_price"`

	Items            num `json:"items"`
	ItemsWithSells   num `json:"items_with_sells"`
	Brands           num `json:"brands"`
	BrandsWithSells  num `json:"brands_with_sells"`
	Sellers          num `json:"sellers"`
	SellersWithSells num `json:"sellers_with_sells"`

	Sales                     num `json:"sales"`
	Revenue                   num `json:"revenue"`
	RevenueEstimated          num `json:"revenue_estimated"`
	RevenueEstimatedBeforeSPP num `json:"revenue_estimated_before_spp"`

	Comments num `json:"comments"` // дробное среднее (33.34), НЕ счётчик
	Rating   num `json:"rating"`

	Raw []byte `json:"-"`
}

// UnmarshalJSON декодирует день и сохраняет исходный JSON в Raw.
func (r *DailyRow) UnmarshalJSON(b []byte) error {
	type alias DailyRow
	var a alias
	if err := json.Unmarshal(b, &a); err != nil {
		return err
	}
	*r = DailyRow(a)
	r.Raw = append([]byte(nil), b...)
	return nil
}

// ItemRow — товар из топа предмета (POST /subject/items), 28д-агрегат
// «на snapshot_date». Зерно: (subject_id, snapshot_date, nm_id).
//
// Идентификаторы: NmID = поле API `id` (это nmId, матчится с public.cards),
// ItemID = поле `itemid` (imt_id — НЕ использовать для матчинга).
type ItemRow struct {
	SubjectID    int64
	SnapshotDate string // YYYY-MM-DD (= d2)
	PeriodStart  string
	PeriodEnd    string

	NmID         int64  `json:"id"`
	ItemID       int64  `json:"itemid"`
	Name         string `json:"name"`
	Brand        string `json:"brand"`
	Seller       string `json:"seller"`
	SupplierID   int64  `json:"supplier_id"`
	Country      string `json:"country"`
	SkuFirstDate string `json:"sku_first_date"`

	// Цены: final-семейство — витринная цена со всеми скидками MPStats;
	// basic — базовая цена продавца (пара для нашего product_prices.discounted_price);
	// позиция final в стеке скидок WB не подтверждена спекой (kb/45, «не проверено»).
	FinalPrice        num `json:"final_price"`
	FinalPriceAverage num `json:"final_price_average"`
	FinalPriceMin     num `json:"final_price_min"`
	FinalPriceMax     num `json:"final_price_max"`
	FinalPriceMedian  num `json:"final_price_median"`
	BasicSale         num `json:"basic_sale"`
	BasicPrice        num `json:"basic_price"`
	PromoSale         num `json:"promo_sale"`
	ClientSale        num `json:"client_sale"`
	ClientPrice       num `json:"client_price"`
	StartPrice        num `json:"start_price"`
	WalletPrice       num `json:"wallet_price"`

	// Остатки: при fbs=1 balance = видимые FBO+FBS, систематически неполон по
	// FBO-части; IsBalanceCapped=1 — оценка обрезана сверху (не точное значение).
	Balance         num `json:"balance"`
	IsBalanceCapped num `json:"is_balance_capped"`
	BalanceFBS      num `json:"balance_fbs"` // семантика не задокументирована (kb/45)

	DaysInStock   num `json:"days_in_stock"`
	DaysInSite    num `json:"days_in_site"`
	DaysWithSales num `json:"days_with_sales"`

	Sales                     num `json:"sales"`
	Revenue                   num `json:"revenue"`
	RevenueEstimated          num `json:"revenue_estimated"`
	RevenueEstimatedBeforeSPP num `json:"revenue_estimated_before_spp"`
	SPPAvg                    num `json:"spp_avg"`
	LostProfit                num `json:"lost_profit"`
	LostProfitPercent         num `json:"lost_profit_percent"`

	Comments          num `json:"comments"`
	CommentsForPeriod num `json:"comments_for_period"`
	Rating            num `json:"rating"`
	CommentsValuation num `json:"commentsvaluation"`
	TurnoverDays      num `json:"turnover_days"`
	TurnoverOnce      num `json:"turnover_once"`

	SearchVisibility    num `json:"search_visibility"`
	SearchPositionAvg   num `json:"search_position_avg"`
	SearchWordsCount    num `json:"search_words_count"`
	CategoryPosition    num `json:"category_position"`
	CategoryPositionAvg num `json:"category_position_avg"`

	CommissionFBO num `json:"commission_fbo"` // здесь — правильное написание и числа
	CommissionFBS num `json:"commission_fbs"`

	IsFBS num `json:"is_fbs"`

	Raw []byte `json:"-"`
}

// UnmarshalJSON декодирует товар и сохраняет исходный JSON в Raw.
func (r *ItemRow) UnmarshalJSON(b []byte) error {
	type alias ItemRow
	var a alias
	if err := json.Unmarshal(b, &a); err != nil {
		return err
	}
	*r = ItemRow(a)
	r.Raw = append([]byte(nil), b...)
	return nil
}

// SellerRow — продавец из топа предмета (POST /subject/sellers), 28д-агрегат
// «на snapshot_date». Зерно: (subject_id, snapshot_date, seller_id).
//
// Ручка возвращает только топ-200 по выручке (кап API, total зажат на 200,
// пагинация игнорируется) — 1 запрос на предмет. graph_* (4 графика × 28
// точек динамики продавца в нише) и summary (тоталы предмета, дубль by_date)
// остаются только в Raw (аудит kb/46).
type SellerRow struct {
	SubjectID    int64
	SnapshotDate string // YYYY-MM-DD (= d2)
	PeriodStart  string
	PeriodEnd    string

	Position int64  `json:"position"` // ранг по revenue за окно среди топ-200
	SellerID int64  `json:"id"`       // = supplier_id WB (наш — 799); матчится с public.cards
	Name     string `json:"name"`
	INN      string `json:"inn"` // строка; "" = нет данных; НЕ уникален (до 13 кабинетов на ИНН)

	Items                  num `json:"items"` // счётчики в нише, снапшот
	ItemsWithSells         num `json:"items_with_sells"`
	ItemsWithSellsPercent  num `json:"items_with_sells_percent"` // дробная
	Brands                 num `json:"brands"`                   // счётчики в нише, снапшот
	BrandsWithSells        num `json:"brands_with_sells"`
	BrandsWithSellsPercent num `json:"brands_with_sells_percent"` // дробная

	Sales                     num `json:"sales"` // агрегаты окна 28д
	SalesEstimated            num `json:"sales_estimated"`
	Revenue                   num `json:"revenue"`
	RevenueEstimated          num `json:"revenue_estimated"`
	RevenueEstimatedBeforeSPP num `json:"revenue_estimated_before_spp"`

	SalesPerItemsAverage            num `json:"sales_per_items_average"`
	SalesPerItemsWithSellsAverage   num `json:"sales_per_items_with_sells_average"`
	RevenuePerItemsAverage          num `json:"revenue_per_items_average"`
	RevenuePerItemsWithSellsAverage num `json:"revenue_per_items_with_sells_average"`

	Balance      num `json:"balance"`       // снапшот остатков продавца В НИШЕ (не глобальный)
	BalancePrice num `json:"balance_price"` // снапшот, в нише
	AvgPrice     num `json:"avg_price"`     // база (окно/снапшот) не проверена (kb/46)
	Rating       num `json:"rating"`        // дробный 4.23–4.99; 0 = нет данных; агрегат по нише
	Comments     num `json:"comments"`      // дробное среднее по товарам ниши, НЕ счётчик

	Raw []byte `json:"-"`
}

// UnmarshalJSON декодирует продавца и сохраняет его исходный JSON в Raw.
func (r *SellerRow) UnmarshalJSON(b []byte) error {
	type alias SellerRow
	var a alias
	if err := json.Unmarshal(b, &a); err != nil {
		return err
	}
	*r = SellerRow(a)
	r.Raw = append([]byte(nil), b...)
	return nil
}

// KeywordRow — поисковый запрос предмета (POST /subject/keywords), снапшот
// «на snapshot_date». Зерно: (subject_id, snapshot_date, keyword).
//
// Ручка отдаёт плоский queries[] (кап 5000, порядок НЕ частотный — блоки
// кластеров повторяются; дублей/пустых word нет); words[] — производная
// морфологическая кластеризация (~75% объёма ответа) — не декодируем и не
// храним. Все метрики, кроме items_count, — внутреннее окно MPStats на d2:
// d1 на них не влияет (пробы 04.12, аудит kb/47).
type KeywordRow struct {
	SubjectID    int64
	SnapshotDate string // YYYY-MM-DD (= d2)
	PeriodStart  string
	PeriodEnd    string

	Word         string `json:"word"`          // поисковая фраза (PK-часть)
	QueryCluster string `json:"query_cluster"` // группировка MPStats, не наша

	// Две частотности РАЗНЫХ шкал (окончательный смысл не документирован,
	// kb/47): count — внутренний индекс MPStats (по нему ранжируем топ);
	// wb_count — «частотность на WB» (mcp-tools.md:78). wb_count > count у
	// ~84% строк, нули независимы — напрямую не сопоставлять.
	Count   num `json:"count"`
	WBCount num `json:"wb_count"`

	// Единственное поле окна вызова: от d1 зависит только оно (товары,
	// показывавшиеся по запросу за окно вызова: 1965@28д vs 765@7д).
	ItemsCount num `json:"items_count"`

	// Воронка запроса (монотонна opencard ≥ addtocard ≥ itemwithorder).
	// conversion — самостоятельная метрика 0..100: round(itemwithorder/
	// addtocard×100) лишь приближение — сохранённое значение канонично.
	// subjectwithorder неаддитивен (в words[] агрегируется MAX'ом) — sum()
	// по строкам бессмыслен.
	Opencard         num `json:"opencard"`
	Addtocard        num `json:"addtocard"`
	Opentocart       num `json:"opentocart"`
	Itemwithorder    num `json:"itemwithorder"`
	Conversion       num `json:"conversion"`
	Subjectwithorder num `json:"subjectwithorder"`

	Raw []byte `json:"-"`
}

// UnmarshalJSON декодирует запрос и сохраняет его исходный JSON в Raw.
func (r *KeywordRow) UnmarshalJSON(b []byte) error {
	type alias KeywordRow
	var a alias
	if err := json.Unmarshal(b, &a); err != nil {
		return err
	}
	*r = KeywordRow(a)
	r.Raw = append([]byte(nil), b...)
	return nil
}

// CategoryRow — строка справочника категорий WB (POST /category/list).
// Зерно: mpstats_categories (PK category_path).
//
// Справочник — СНИМОК на snapshot_date: метрики — внутреннее окно MPStats на
// дату вызова (в спеке ручки нет d1/d2 — окно не настраивается; параметры
// date/currency/currency_rate осознанно не передаём: семантика date не
// документирована, currency по умолчанию RUB, include_promo=0 — стабильное
// дерево; план P4/V1). Справочник НЕ полная вселенная категорий: ~6-8% путей
// связок /subject/categories отсутствует в list (витрины «Сделано в
// России/…», «Новый год/…» — аудит V2, kb/48) — отсутствие пути в list НЕ
// означает несуществующей категории.
type CategoryRow struct {
	Path string `json:"name"` // путь «Женщинам/Джинсы» — единственный ключ (числового ID нет)

	Revenue         num `json:"revenue"`
	RevenuePrevious num `json:"revenue_previous"` // предыдущее внутреннее окно
	Sales           num `json:"sales"`
	SalesPrevious   num `json:"sales_previous"`
	Items           num `json:"items"`
	ItemsPrevious   num `json:"items_previous"`
	ItemsWithSales  num `json:"items_with_sales"`
	Brands          num `json:"brands"`
	Sellers         num `json:"sellers"`

	SnapshotDate string // YYYY-MM-DD (= d2 прогона)
	Raw          []byte `json:"-"`
}

// UnmarshalJSON декодирует категорию и сохраняет исходный JSON в Raw.
func (r *CategoryRow) UnmarshalJSON(b []byte) error {
	type alias CategoryRow
	var a alias
	if err := json.Unmarshal(b, &a); err != nil {
		return err
	}
	*r = CategoryRow(a)
	r.Raw = append([]byte(nil), b...)
	return nil
}

// SubjectCategoryRow — связка «предмет → его категория» (POST
// /subject/categories), срез за окно вызова [d1, d2]. Зерно:
// mpstats_subject_categories (PK subject_id+snapshot_date+category_path,
// история срезов — Требование 1 issue #1).
//
// Метрики строки — срез «предмет в категории» за ОКНО вызова; семантика
// уровней дерева НЕ документирована (родитель меньше ребёнка — включение
// уровней опровергнуто, kb/48); трактовка «товары предмета в категории» —
// рабочая гипотеза. Rank назначаем сами после локальной пересортировки
// revenue desc (порядок выдачи ручки не документирован). Список ПОЛНЫЙ,
// без среза топ-K (доля предмета в категориях мимо топа не должна теряться
// — критерий 4 issue #1).
type SubjectCategoryRow struct {
	SubjectID    int64
	SnapshotDate string // YYYY-MM-DD (= d2)
	PeriodStart  string // параметры вызова (окно метрик)
	PeriodEnd    string

	CategoryPath string `json:"name"` // путь категории (PK-часть)
	Rank         int    // место по revenue среди связей предмета в срезе (наша пересортировка)

	Items                   num `json:"items"` // скоуп «предмет в категории»
	ItemsWithSells          num `json:"items_with_sells"`
	ItemsWithSellsPercent   num `json:"items_with_sells_percent"` // дробная
	Brands                  num `json:"brands"`
	BrandsWithSells         num `json:"brands_with_sells"`
	BrandsWithSellsPercent  num `json:"brands_with_sells_percent"` // дробная
	Sellers                 num `json:"sellers"`
	SellersWithSells        num `json:"sellers_with_sells"`
	SellersWithSellsPercent num `json:"sellers_with_sells_percent"` // дробная

	Sales                     num `json:"sales"` // агрегаты окна вызова
	SalesEstimated            num `json:"sales_estimated"`
	Revenue                   num `json:"revenue"`
	RevenueEstimated          num `json:"revenue_estimated"`
	RevenueEstimatedBeforeSPP num `json:"revenue_estimated_before_spp"`

	SalesPerItemsAverage            num `json:"sales_per_items_average"`
	SalesPerItemsWithSellsAverage   num `json:"sales_per_items_with_sells_average"`
	RevenuePerItemsAverage          num `json:"revenue_per_items_average"`
	RevenuePerItemsWithSellsAverage num `json:"revenue_per_items_with_sells_average"`

	AvgPrice num `json:"avg_price"`
	Rating   num `json:"rating"`
	Comments num `json:"comments"` // дробное среднее, НЕ счётчик

	Raw []byte `json:"-"`
}

// UnmarshalJSON декодирует связку и сохраняет исходный JSON в Raw.
func (r *SubjectCategoryRow) UnmarshalJSON(b []byte) error {
	type alias SubjectCategoryRow
	var a alias
	if err := json.Unmarshal(b, &a); err != nil {
		return err
	}
	*r = SubjectCategoryRow(a)
	r.Raw = append([]byte(nil), b...)
	return nil
}

// CategoryDailyRow — один день категории (POST /category/by_date,
// groupBy=day). Зерно: (category_path, period_date); upsert идемпотентен,
// самолечит дыры перепрогонами. Клон DailyRow + CategoryPath + SalesEstimated.
//
// ЕДИНСТВЕННЫЙ честный rollup категории (issue #14: сумма предметов — двойной
// счёт). Потоки (суммировать по окну можно): Sales, SalesEstimated, Revenue,
// RevenueEstimated*, у свежих дней estimated=0 = «оценка не готова», НЕ
// ноль-метрика (следующий прогон долечивает upsert-ом).
type CategoryDailyRow struct {
	CategoryPath string
	PeriodDate   string `json:"period"` // YYYY-MM-DD

	Balance      num `json:"balance"`
	BalancePrice num `json:"balance_price"`
	AvgPrice     num `json:"avg_price"`
	AvgSalePrice num `json:"avg_sale_price"`

	Items            num `json:"items"`
	ItemsWithSells   num `json:"items_with_sells"`
	Brands           num `json:"brands"`
	BrandsWithSells  num `json:"brands_with_sells"`
	Sellers          num `json:"sellers"`
	SellersWithSells num `json:"sellers_with_sells"`

	Sales                     num `json:"sales"`
	SalesEstimated            num `json:"sales_estimated"`
	Revenue                   num `json:"revenue"`
	RevenueEstimated          num `json:"revenue_estimated"`
	RevenueEstimatedBeforeSPP num `json:"revenue_estimated_before_spp"`

	Comments num `json:"comments"` // дробное среднее, НЕ счётчик
	Rating   num `json:"rating"`

	Raw []byte `json:"-"`
}

// UnmarshalJSON декодирует день и сохраняет исходный JSON в Raw.
func (r *CategoryDailyRow) UnmarshalJSON(b []byte) error {
	type alias CategoryDailyRow
	var a alias
	if err := json.Unmarshal(b, &a); err != nil {
		return err
	}
	*r = CategoryDailyRow(a)
	r.Raw = append([]byte(nil), b...)
	return nil
}

// CategorySellerRow — продавец из топа категории (POST /category/sellers),
// 28д-агрегат «на snapshot_date». Зерно: (category_path, snapshot_date,
// seller_id). Клон SellerRow с CategoryPath вместо SubjectID: состав полей
// строки идентичен /subject/sellers 1:1 (аудит kb/48, Ж1).
type CategorySellerRow struct {
	CategoryPath string
	SnapshotDate string // YYYY-MM-DD (= d2)
	PeriodStart  string
	PeriodEnd    string

	Position int64  `json:"position"` // ранг по revenue за окно среди топ-200
	SellerID int64  `json:"id"`       // = supplier_id WB (наш — 799)
	Name     string `json:"name"`
	INN      string `json:"inn"`

	Items                  num `json:"items"`
	ItemsWithSells         num `json:"items_with_sells"`
	ItemsWithSellsPercent  num `json:"items_with_sells_percent"`
	Brands                 num `json:"brands"`
	BrandsWithSells        num `json:"brands_with_sells"`
	BrandsWithSellsPercent num `json:"brands_with_sells_percent"`

	Sales                     num `json:"sales"`
	SalesEstimated            num `json:"sales_estimated"`
	Revenue                   num `json:"revenue"`
	RevenueEstimated          num `json:"revenue_estimated"`
	RevenueEstimatedBeforeSPP num `json:"revenue_estimated_before_spp"`

	SalesPerItemsAverage            num `json:"sales_per_items_average"`
	SalesPerItemsWithSellsAverage   num `json:"sales_per_items_with_sells_average"`
	RevenuePerItemsAverage          num `json:"revenue_per_items_average"`
	RevenuePerItemsWithSellsAverage num `json:"revenue_per_items_with_sells_average"`

	Balance      num `json:"balance"`       // снапшот остатков продавца В КАТЕГОРИИ
	BalancePrice num `json:"balance_price"` // снапшот, в категории
	AvgPrice     num `json:"avg_price"`
	Rating       num `json:"rating"`   // 0 = нет данных
	Comments     num `json:"comments"` // дробное среднее, НЕ счётчик

	Raw []byte `json:"-"`
}

// UnmarshalJSON декодирует продавца и сохраняет его исходный JSON в Raw.
func (r *CategorySellerRow) UnmarshalJSON(b []byte) error {
	type alias CategorySellerRow
	var a alias
	if err := json.Unmarshal(b, &a); err != nil {
		return err
	}
	*r = CategorySellerRow(a)
	r.Raw = append([]byte(nil), b...)
	return nil
}

// CategoryAliasRow — наша локальная деривация промо-алиаса (0 запросов API,
// Требование 3-б issue #1): наибольший суффикс промо-пути, присутствующий в
// словаре mpstats_categories. CleanPath="" → NULL = чистого соответствия нет.
// Raw предметов НЕ изменяется (базовый вариант 3-а сохранён).
type CategoryAliasRow struct {
	PromoPath string
	CleanPath string // "" = писать NULL
}

// CategoryFocus — категория фокус-набора C3: путь + вес Σrevenue связей
// последнего среза моста. Вес — ЭВРИСТИКА ВЫБОРА набора (кап max_categories),
// НЕ хранимая метрика (план P4/V3).
type CategoryFocus struct {
	Path   string
	Weight float64

	// FromAllowlist — категория добавлена allow-list'ом (P4.2), а не вошла в
	// топ по весу моста: Weight=0, качается теми же ручками C3. Только для
	// логов/прогресса, не пишется в БД.
	FromAllowlist bool
}

// KeywordFrequencyRow — точка ряда частотности слова (фаза D1, GET
// /keywords/frequency). Ответ — плоский массив таких точек, ПОЛНАЯ история
// с 09.2022 (217+ точек), недельный шаг, свежая точка = вчера. Зерно:
// mpstats_keyword_frequency (PK keyword, date). d1/d2 ручка не принимает.
type KeywordFrequencyRow struct {
	Keyword   string // заполняет Source
	Date      string `json:"date"`      // YYYY-MM-DD
	Frequency num    `json:"frequency"` // частотность слова на дату (шкала провайдера, RAW)
}

// ItemKeywordRow — слово из ответа /items/{nmId}/keywords (фаза D2): снапшот
// «на snapshot_date» (= d2 вызова). Зерно: mpstats_item_keywords
// (PK nm_id, snapshot_date, query). Типизированная репликация БЕЗ raw-JSONB
// (план P5 §3: ~400 МБ/нед raw; все известные поля покрыты, schema drift
// ловится золотой фикстурой testdata/, R2).
type ItemKeywordRow struct {
	NmID           int64
	SnapshotDate   string // YYYY-MM-DD (= d2)
	Query          string `json:"query"`         // поисковая фраза (PK-часть)
	QueryCluster   string `json:"query_cluster"` // группировка MPStats, не наша
	Count          num    `json:"count"`         // внутренний индекс MPStats (шкала не документирована, R3)
	WBCount        num    `json:"wb_count"`
	WBClusterCount num    `json:"wb_cluster_count"` // в спеке-примере отсутствует — живое поле (пробы 08.12)
	TotalFound     num    `json:"total_found"`
	AvgPosition    num    `json:"avg_position"`
	AvgAdPosition  num    `json:"avg_ad_position"`
	// AvgOrganicPosition — nullable: null при count>0 без органических
	// показов (проба 08.12) — «нет данных» ≠ 0 (R4).
	AvgOrganicPosition numPtr `json:"avg_organic_position"`
	ResultAvgPosition  num    `json:"result_avg_position"` // семантика не документирована (R3); в спеке-примере отсутствует
	Opencard           num    `json:"opencard"`            // воронка (монотонна)
	Addtocard          num    `json:"addtocard"`
	Opentocart         num    `json:"opentocart"`
	Itemwithorder      num    `json:"itemwithorder"`
	Conversion         num    `json:"conversion"`       // самостоятельная метрика 0..100
	Subjectwithorder   num    `json:"subjectwithorder"` // неаддитивен (прецедент P3)
	WordsTotal         int    // total ручки (число слов SKU) — фиксация скоупа
	PagesFetched       int    // сколько страниц выкачано (скоуп, план §3)

	// Dates — SPARSE-динамика слова по датам окна: наличие даты ≠ нулевая
	// позиция, отсутствие ≠ 0 (развёрнутся в mpstats_item_keyword_positions).
	Dates map[string]ItemKeywordDatePoint `json:"dates"`
}

// ItemKeywordDatePoint — точка dates{} слова: позиция слова в выдаче SKU на
// дату + автокампания (полиморфное auto, N1) + органика (nullable).
type ItemKeywordDatePoint struct {
	Position        num    `json:"position"`
	Auto            adAuto `json:"auto"`             // объект | число 0 (см. adAuto)
	OrganicPosition numPtr `json:"organic_position"` // nullable (R4)
	WBCount         num    `json:"wb_count"`
	WBClusterCount  num    `json:"wb_cluster_count"`
	TotalFound      num    `json:"total_found"`
	Traffic         num    `json:"traffic"`
}

// ItemKeywordPositionRow — строка позиционной таблицы mpstats_item_keyword_
// positions (PK nm_id, snapshot_date, query, date): разворот map Dates слова
// (позиция слова на дату). ad_* — из объекта auto; auto=0 (число) → ВСЕ ad_*
// NULL (N1: флаг не нужен, заполненность ad_type самодостаточна);
// ad_original_position NULL и при null внутри объекта (проба 08.12).
type ItemKeywordPositionRow struct {
	NmID               int64
	SnapshotDate       string // YYYY-MM-DD (= d2)
	Query              string
	Date               string // YYYY-MM-DD (ключ maps dates)
	Position           num
	AdCPM              numPtr  // NULL при auto=0
	AdOriginalPosition numPtr  // NULL при auto=0 и при null внутри объекта
	AdType             *string // nil при auto=0
	AdPosition         numPtr  // NULL при auto=0
	OrganicPosition    numPtr  // nullable (R4)
	WBCount            num
	WBClusterCount     num
	TotalFound         num
	Traffic            num
}

// ItemVisibilityRow — день SKU-потока из data.dates ответа
// /items/{nmId}/keywords (фаза D2): дневная видимость конкретного SKU за окно
// вызова. Зерно: mpstats_item_visibility_daily (PK nm_id, date) — ПОТОК
// last-write-wins, окна соседних снапшотов перекрываются (значения между
// снапшотами дрейфуют — «что сказал API последним», план §11.2).
type ItemVisibilityRow struct {
	NmID            int64
	Date            string // YYYY-MM-DD (ключ map data.dates)
	Visibility      num    `json:"visibility"` // RAW, шкала провайдера
	Sales           num    `json:"sales"`
	Revenue         num    `json:"revenue"` // RAW без интерпретации (RUB по умолчанию, методика провайдера)
	Balance         num    `json:"balance"`
	IsBalanceCapped num    `json:"is_balance_capped"`
	ClientPrice     num    `json:"client_price"`
	WBCount         num    `json:"wb_count"`
	TotalFound      num    `json:"total_found"`
	AvgPosition     num    `json:"avg_position"`
	Traffic         num    `json:"traffic"`
}

// ItemKeywordsPage — результат ОДНОЙ страницы /items/{nmId}/keywords
// (обёртка AG-Grid; цикл страниц ведёт Downloader, план §1).
type ItemKeywordsPage struct {
	Words []ItemKeywordRow
	Dates []ItemVisibilityRow // SKU-поток за окно — сохраняется только с ПОСЛЕДНЕЙ страницы (план §3)
	Total int                 // всего слов SKU (для пагинации и words_total)
}

// FrequencySeed — слово-кандидат seed'а D1 из снапшота P3: топ-K слов
// СВЕЖАЙШЕГО среза mpstats_subject_keywords предмета (план §2).
type FrequencySeed struct {
	SubjectID int64
	Word      string
	Count     float64 // внутренний индекс MPStats (ранжирование seed'а, не хранится)
}

// SkuFocus — SKU фокус-набора D2: топ по Σ(for_pay) окна из
// public.operational_sales (настоящее нетто: R*-возвраты отрицательные;
// public.sales отвергнут аудитом kb/54 N2). Weight — ЭВРИСТИКА ВЫБОРА
// набора (прецедент Weight у C3), НЕ сохраняется как метрика.
type SkuFocus struct {
	NmID   int64
	Weight float64

	// FromAllowlist — SKU добавлен allow-list'ом (--allow-sku / yaml), а не
	// вошёл в топ: Weight=0. Только для логов/прогресса.
	FromAllowlist bool
}

// SubjectMatch — результат матчинга нашего subject_name ↔ предмет MPStats.
// Пишется всегда, включая unmatched/ambiguous (прогон не падает —
// обрабатываем сматченные; коллизии решает subject_overrides в конфиге).
type SubjectMatch struct {
	CardSubjectName string
	MpSubjectID     int64 // 0 = не сматчен
	MpSubjectName   string
	MatchType       string // auto | override | unmatched | ambiguous
	Detail          string // для ambiguous — список кандидатов «id:name»
}

// SubjectBaseName возвращает последнее звено имени предмета MPStats
// («Мужчинам / Одежда / Футболки» → «Футболки»); имя без « / » — как есть.
func SubjectBaseName(name string) string {
	if i := strings.LastIndex(name, " / "); i >= 0 {
		return strings.TrimSpace(name[i+3:])
	}
	return strings.TrimSpace(name)
}

// MatchKey — ключ матчинга: верхний регистр + trim базового имени.
func MatchKey(s string) string {
	return strings.ToUpper(SubjectBaseName(s))
}

// Page — результат одной страницы /subject/list (обёртка AG-Grid).
type Page struct {
	Rows  []SubjectRow
	Total int
}

// ItemPage — результат вызова /subject/items (обёртка AG-Grid).
type ItemPage struct {
	Rows  []ItemRow
	Total int // всего товаров в предмете (≈9755 в примере) — для флага покрытия
}

// Source — источник данных MPStats.
// Реализации: RESTSource (реальный API), MockSource (--mock / тесты).
type Source interface {
	// ListSubjectsPage выкачивает одну страницу справочника предметов.
	// Сортировка не задаётся — обход по порядку сервера до Total.
	ListSubjectsPage(ctx context.Context, startRow, endRow int) (Page, error)

	// SubjectByDate возвращает дневные агрегаты предмета за [d1, d2].
	SubjectByDate(ctx context.Context, subjectID int64, d1, d2 string) ([]DailyRow, error)

	// SubjectItems возвращает топ-товаров предмета за [d1, d2]
	// (sortModel revenue desc, limit ≤ 500).
	SubjectItems(ctx context.Context, subjectID int64, d1, d2 string, limit int) (ItemPage, error)

	// SubjectSellers возвращает топ-200 продавцов предмета за [d1, d2]
	// (sortModel revenue desc; кап ручки 200, пагинация игнорируется).
	SubjectSellers(ctx context.Context, subjectID int64, d1, d2 string) ([]SellerRow, error)

	// SubjectKeywords возвращает поисковые запросы предмета за [d1, d2]
	// (кап ручки KeywordsCap, порядок не частотный; words-блок не декодируется).
	SubjectKeywords(ctx context.Context, subjectID int64, d1, d2 string) ([]KeywordRow, error)

	// CategoryList возвращает справочник всех категорий WB одним запросом
	// (include_promo=0; пагинации нет; метрики — внутреннее окно MPStats на
	// дату вызова, окно не настраивается). SnapshotDate заполняется = d2.
	CategoryList(ctx context.Context, snapshotDate string) ([]CategoryRow, error)

	// SubjectCategories возвращает ПОЛНЫЙ список категорий предмета за
	// [d1, d2] (конверт плоский). Порядок выдачи не документирован —
	// Downloader пересортирует revenue desc и назначает Rank.
	SubjectCategories(ctx context.Context, subjectID int64, d1, d2 string) ([]SubjectCategoryRow, error)

	// CategoryByDate возвращает дневные тоталы категории за [d1, d2]
	// (groupBy=day; единственный честный rollup категории — issue #14).
	CategoryByDate(ctx context.Context, path, d1, d2 string) ([]CategoryDailyRow, error)

	// CategorySellers возвращает топ-200 продавцов категории за [d1, d2]
	// (кап ручки: total зажат на 200 у крупных, у малых — фактический;
	// пагинация мертва — 1 запрос; summary не декодируется).
	CategorySellers(ctx context.Context, path, d1, d2 string) ([]CategorySellerRow, error)

	// KeywordFrequency возвращает ряд частотности слова (фаза D1,
	// GET /keywords/frequency): полная история с 09.2022, недельный шаг.
	// Кириллица/пробелы слова — через url.Values.Encode (percent-encoding).
	KeywordFrequency(ctx context.Context, keyword string) ([]KeywordFrequencyRow, error)

	// ItemKeywords выкачивает ОДНУ страницу слов SKU за [d1, d2] (фаза D2,
	// POST /items/{nmId}/keywords): query {fbs, d1, d2} + body
	// {startRow, endRow, sortModel count desc} единым AG-Grid-блоком (канал
	// подтверждён пробами 08.12, kb/54 N5). Окно ≤500 строк; цикл страниц —
	// в Downloader (план §1).
	ItemKeywords(ctx context.Context, nmID int64, d1, d2 string, startRow, endRow int) (ItemKeywordsPage, error)
}

// Writer — интерфейс персистенции (ISP: только то, что зовёт Downloader.Run).
// Реализации: PgMpStatsRepo (pkg/storage/postgres), DiscardWriter (--mock).
type Writer interface {
	// SaveSubjects upsert-ит справочник предметов. Возвращает число строк.
	SaveSubjects(ctx context.Context, rows []SubjectRow) (int, error)

	// LoadSubjects возвращает весь справочник (id, name) для матчинга.
	LoadSubjects(ctx context.Context) ([]SubjectRow, error)

	// SubjectsFreshSince сообщает, обновлялся ли справочник после t.
	SubjectsFreshSince(ctx context.Context, t time.Time) (bool, error)

	// ListCardSubjects возвращает distinct subject_name из public.cards —
	// наша вселенная предметов для матчинга.
	ListCardSubjects(ctx context.Context) ([]string, error)

	// SaveSubjectMatch пишет результаты матчинга (включая unmatched/ambiguous).
	SaveSubjectMatch(ctx context.Context, rows []SubjectMatch) (int, error)

	// SaveSubjectDaily upsert-ит дневные строки предмета (идемпотентно).
	SaveSubjectDaily(ctx context.Context, rows []DailyRow) (int, error)

	// SaveSubjectItems upsert-ит товары предмета (идемпотентно по PK).
	SaveSubjectItems(ctx context.Context, rows []ItemRow) (int, error)

	// SaveSubjectSellers upsert-ит топ-200 продавцов предмета (идемпотентно
	// по PK).
	SaveSubjectSellers(ctx context.Context, rows []SellerRow) (int, error)

	// SaveSubjectKeywords upsert-ит топ-фразы предмета (идемпотентно по PK).
	SaveSubjectKeywords(ctx context.Context, rows []KeywordRow) (int, error)

	// SaveCategories upsert-ит справочник категорий (снимок «последний срез»).
	SaveCategories(ctx context.Context, rows []CategoryRow) (int, error)

	// CategoriesFreshSince сообщает, обновлялся ли справочник категорий
	// после t (TTL фазы C1).
	CategoriesFreshSince(ctx context.Context, t time.Time) (bool, error)

	// LoadCategoryPaths возвращает словарь путей справочника (для суффикс-матча
	// алиасов и сверки фокус-набора со справочником).
	LoadCategoryPaths(ctx context.Context) ([]string, error)

	// SaveSubjectCategories пишет срез моста «предмет → категории» (новый
	// срез = новая snapshot_date; история не затирается).
	SaveSubjectCategories(ctx context.Context, rows []SubjectCategoryRow) (int, error)

	// SubjectCategoriesFreshSince сообщает, перекачивался ли мост после t
	// (TTL фазы C2).
	SubjectCategoriesFreshSince(ctx context.Context, t time.Time) (bool, error)

	// LoadFocusCategories возвращает фокус-набор C3: union связок ПОСЛЕДНЕГО
	// среза моста (per-subject) с весом Σrevenue связей, cap по весу desc.
	LoadFocusCategories(ctx context.Context, limit int) ([]CategoryFocus, error)

	// LoadPromoCategoryPaths возвращает distinct промо-пути из
	// mpstats_subject_items.raw->>'category' (вход деривации алиасов).
	LoadPromoCategoryPaths(ctx context.Context) ([]string, error)

	// SaveCategoryDaily upsert-ит дневные тоталы категории (идемпотентно).
	SaveCategoryDaily(ctx context.Context, rows []CategoryDailyRow) (int, error)

	// SaveCategorySellers upsert-ит топ-200 продавцов категории (снапшот).
	SaveCategorySellers(ctx context.Context, rows []CategorySellerRow) (int, error)

	// SaveCategoryAliases upsert-ит промо-алиасы (локальная деривация);
	// выпавшие promo_path НЕ удаляются — свежесть алиаса по updated_at.
	SaveCategoryAliases(ctx context.Context, rows []CategoryAliasRow) (int, error)

	// SaveRun пишет строку журнала прогонов mpstats_runs (один прогон = одна
	// строка, в конце прогона в любом исходе; P4.1). Ошибка записи НЕ роняет
	// прогон — Downloader только логирует.
	SaveRun(ctx context.Context, r RunLog) error

	// LoadPhaseSnapshots возвращает фактические срезы фаз на момент вызова
	// (P4.2): {фаза: 'YYYY-MM-DD'} по MAX(snapshot_date/period_date) таблиц
	// фазы; ключ subjects — справочник (фаза A, по updated_at). Пустая таблица
	// → ключа в карте нет. Идёт в mpstats_runs.phase_snapshots; ошибка сбора
	// не роняет журнал (Downloader предупреждает и пишет без срезов).
	LoadPhaseSnapshots(ctx context.Context) (map[string]string, error)

	// SaveKeywordFrequency upsert-ит ряд частотности слова (фаза D1, PK
	// (keyword, date); fetched_at=now() — маркер свежести слова). Ряд слова
	// переписывается целиком при каждом обновлении (канон истории провайдера).
	SaveKeywordFrequency(ctx context.Context, keyword string, rows []KeywordFrequencyRow) (int, error)

	// KeywordFrequencyStaleSince возвращает STALE-подмножество слов: нет
	// строки или MAX(fetched_at) < cutoff (TTL per word, ДО запросов).
	KeywordFrequencyStaleSince(ctx context.Context, words []string, cutoff time.Time) ([]string, error)

	// LoadFrequencySeed возвращает seed D1: топ-K слов (по count desc)
	// СВЕЖАЙШЕГО среза mpstats_subject_keywords каждого предмета
	// (MAX(snapshot_date) per subject, ROW_NUMBER ≤ K; план §2).
	LoadFrequencySeed(ctx context.Context, topPerSubject int) ([]FrequencySeed, error)

	// LoadFocusSKUs возвращает фокус-набор D2: топ limit НАШИХ nm_id по
	// Σ(for_pay) окна [d1, d2] из public.operational_sales (настоящее нетто,
	// R*<0; kb/54 N2 — public.sales отвергнут). Эвристика ВЫБОРА, не метрика.
	LoadFocusSKUs(ctx context.Context, limit int, d1, d2 string) ([]SkuFocus, error)

	// ItemKeywordsStaleSince возвращает STALE-подмножество SKU: нет снапшота
	// или MAX(snapshot_date) старше cutoff (TTL per SKU, ДО запросов).
	ItemKeywordsStaleSince(ctx context.Context, nmIDs []int64, cutoff time.Time) ([]int64, error)

	// SaveItemKeywords upsert-ит снапшот слов SKU (PK nm_id, snapshot_date,
	// query; идемпотентен при ретрае страницы).
	SaveItemKeywords(ctx context.Context, rows []ItemKeywordRow) (int, error)

	// SaveItemKeywordPositions upsert-ит sparse-позиции слов SKU (PK + date).
	SaveItemKeywordPositions(ctx context.Context, rows []ItemKeywordPositionRow) (int, error)

	// SaveItemVisibilityDaily upsert-ит ПОТОК дневной видимости SKU
	// (PK nm_id, date; last-write-wins, окна перекрываются).
	SaveItemVisibilityDaily(ctx context.Context, rows []ItemVisibilityRow) (int, error)
}

// DownloadOptions настраивает прогон Downloader.
type DownloadOptions struct {
	// Date — дата снапшота d2 (YYYY-MM-DD). Пусто или сегодня → вчера
	// (данные за сегодня у MPStats не готовы, «сегодня» в d1/d2 не передаём).
	Date string

	// WindowDays — окно среза [d2−(WindowDays−1), d2] (default 28).
	WindowDays int

	// TopItems — топ товаров предмета (default 500, потолок AG-Grid).
	TopItems int

	// TopKeywords — сколько топ-фраз предмета сохранять после сортировки
	// по count desc (default 1000; потолок KeywordsCap=5000 — кап ручки;
	// топ-1000 ≈ 87–89% Σcount ниши, kb/47).
	TopKeywords int

	// SubjectTTLDays — перекачка справочника, если он старше (default 7).
	SubjectTTLDays int

	// Phases — набор фаз прогона (P4.1): какие из 10 фаз (реестр P5)
	// исполнять. Нулевое
	// значение = полный набор (все фазы); частичные наборы собирает
	// ResolvePhases (CLI --phases / mpstats.phases yaml). Имя набора
	// попадает в журнал mpstats_runs и Done-строку. Замена снятых
	// bool-флагов CategoriesEnabled/CategoryRollupEnabled (наборы
	// nocategories/nofocus воспроизводят старое поведение).
	Phases PhaseSet

	// MaxCategories — кап фокус-набора C3 по весу Σrevenue связей (default 200).
	MaxCategories int

	// CategoryAllowlist — дополнительные категории фокуса C3 поверх топа
	// MaxCategories (P4.2): пути, которые надо качать обеими ручками C3 даже
	// вне топа по весу моста (Weight=0, FromAllowlist=true). Источник — yaml
	// mpstats.category_allowlist + повторяемый CLI-флаг --allow-category
	// (CLI ДОБАВЛЯЕТ к yaml). Дефолта нет: пусто = только топ. Опечатка пути
	// НЕ ошибка: качаются 2 запроса + warn (витрины не отбрасываем,
	// logFocusOutsideDict).
	CategoryAllowlist []string

	// CategoriesTTLDays — перекачка справочника категорий (default 7).
	CategoriesTTLDays int

	// SubjectCategoriesTTLDays — перекачка моста «предмет → категории»
	// (default 7).
	SubjectCategoriesTTLDays int

	// RefreshSubjects форсирует перекачку справочника независимо от TTL.
	RefreshSubjects bool

	// --- Блок D (P5, kb/54): семантика поиска ---

	// KeywordsWatchlist — целевые слова D1 поверх автотопов (yaml
	// keywords_watchlist ∪ CLI --allow-keyword). Дедуп против seed'а.
	KeywordsWatchlist []string

	// KeywordSeedTopPerSubject — топ-K слов предмета из снапшота P3 в seed
	// D1 (default 3).
	KeywordSeedTopPerSubject int

	// KeywordsMaxWords — глобальный кап слов D1 (default 600): watchlist
	// первыми, автотопы добираются round-robin по предметам (план §2).
	KeywordsMaxWords int

	// KeywordFrequencyTTLDays — перекачка слова, если его ряд старше
	// (default 7 — родной шаг метрики недельный).
	KeywordFrequencyTTLDays int

	// ItemKeywordsTopSKUs — кап фокус-набора D2 по Σ(for_pay) окна
	// (default 200).
	ItemKeywordsTopSKUs int

	// ItemKeywordsSKUAllowlist — доп. SKU поверх топа (yaml ∪ CLI
	// --allow-sku; в конец, Weight=0).
	ItemKeywordsSKUAllowlist []int64

	// ItemKeywordsMaxPages — потолок страниц по 500 на SKU (default 2 →
	// скоуп «топ-1000 слов SKU по count», документированная граница).
	ItemKeywordsMaxPages int

	// ItemKeywordsTTLDays — перекачка SKU, если его снапшот старше
	// (default 7: ответ несёт всё окно 28д по дням).
	ItemKeywordsTTLDays int

	// LimitSubjects обрезает число обрабатываемых предметов (смоук; 0 = все).
	LimitSubjects int

	// SubjectOverrides решает коллизии матчинга: наш subject_name → id MPStats.
	SubjectOverrides map[string]int64

	// DryRun пропускает запись в БД (данные скачиваются).
	DryRun bool

	// OnProgress — колбэк прогресса (nil = молча).
	OnProgress func(msg string)
}

// DownloadResult — итог прогона.
type DownloadResult struct {
	SubjectsLoaded int  // строк справочника (0, если не перекачивали)
	SubjectsFresh  bool // справочник был свеж по TTL
	Matched        int
	Ambiguous      int
	Unmatched      int
	DailyRows      int
	ItemRows       int
	SellerRows     int
	KeywordRows    int

	// Фаза C (P4): 0 = не перекачивали/пропущено.
	CategoryRows        int // строк справочника категорий (C1)
	CategoryAliasRows   int // промо-алиасов перестроено (C1, локально)
	SubjectCategoryRows int // строк моста «предмет → категории» (C2)
	CategoryDailyRows   int // дневных тоталов категорий (C3)
	CategorySellerRows  int // строк топ-200 продавцов категорий (C3)

	// Фазы D (P5): 0 = не перекачывали/пропущено.
	KeywordWords       int // слов D1 перекачано (фаза keyword_frequency)
	KeywordFreqRows    int // точек ряда частотности upsert (D1)
	ItemSkus           int // SKU D2 перекачано (фаза item_keywords)
	ItemKeywordRows    int // строк слов SKU (D2, снапшот)
	ItemKeywordPosRows int // sparse-позиций слов SKU (D2, снапшот)
	ItemVisibilityRows int // строк дневной видимости SKU (D2, поток)

	// Фазы (P4.1): отключённые набором (--phases / mpstats.phases) и
	// скипнутые TTL-гейтами свежести (TTL проверяется только у фаз, где он
	// есть: C1 справочник, C2 мост).
	PhasesDisabled   []string
	PhasesTTLSkipped []string

	// windowD1/windowD2 — окно прогона [d1, d2]; phases — имя набора фаз
	// (для журнала mpstats_runs).
	windowD1, windowD2 string
	phases             string

	Errors   int // ошибки предметов/категорий (прогон продолжается)
	Duration time.Duration
}

// RunLog — строка журнала прогонов mpstats_runs (P4.1): один прогон = одна
// строка, пишется в конце в любом исходе. Поля зеркалят DDL таблицы.
type RunLog struct {
	StartedAt  time.Time
	FinishedAt time.Time
	PhaseSet   string // имя набора ('full' если ничего не задано)
	D1, D2     string // окно прогона (YYYY-MM-DD)
	Status     string // ok | errors | failed | interrupted

	Subjects     int // строк справочника, перекачанных в этом прогоне
	DailyRows    int
	ItemRows     int
	SellerRows   int
	KeywordRows  int
	Categories   int // C1: строк справочника категорий
	SubjectsLink int // C2: строк моста «предмет → категории»
	CatDaily     int // C3: дневных тоталов категорий
	CatSellers   int // C3: строк топ-200 продавцов категорий
	Aliases      int // C1: промо-алиасов перестроено
	// Фазы D (P5): зеркалят 6 INT-колонок mpstats_runs (ALTER ADD COLUMN).
	KeywordWords       int // D1: слов перекачано
	KeywordFreqRows    int // D1: точек ряда upsert
	ItemSkus           int // D2: SKU перекачано
	ItemKeywordRows    int // D2: строк слов SKU
	ItemKeywordPosRows int // D2: sparse-позиций слов
	ItemVisibilityRows int // D2: строк дневной видимости SKU

	Errors      int
	DurationSec int

	PhasesDisabled   []string
	PhasesTTLSkipped []string

	// PhaseSnapshots — фактические срезы фаз на момент записи строки журнала
	// (P4.2): {фаза: 'YYYY-MM-DD'}, ключ subjects = справочник (фаза A).
	// nil/пустая → NULL в колонке phase_snapshots. Собирается ДО SaveRun,
	// чтобы попасть в ту же строку.
	PhaseSnapshots map[string]string
}

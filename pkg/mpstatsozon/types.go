// Package mpstatsozon — v2-загрузчик рыночного бенчмарка НИШИ Ozon из внешней
// аналитики MPStats.io (REST-канал analytics/v1/oz, PG-only).
//
// Зеркало WB-контура pkg/mpstats (этапы O1–O4, 09–10.12): справочник ниш
// (/niche/list), карточка ниши с мостом к нашим WB-предметам (/niche/{id} →
// wb_subjects[].subject_id), дневные/недельные агрегаты ниши (/niche/by_date),
// топ-товаров ниши (/niche/items), топ-200 продавцов (/niche/sellers),
// поисковые запросы ниши (/niche/keywords) за окно 28д по фокус-набору ниш
// (mpstats.niche_allowlist) и категорийный контур O4: справочник категорий
// (/category/list), мост категория→ниши (/category/niches), недельные бакеты
// категории (/category/by_date) и топ-200 продавцов категории
// (/category/sellers) по области «предки фокуса ниш ∪ category_allowlist».
//
// Семантика (пробы 09–10.12, аналитика-oz.yaml):
//   - fbs НЕ передаётся (решение владельца 09.12: на Ozon FBO-данные настоящие,
//     fbs=1 — норма только WB; режим игнорируется).
//   - «сегодня» в d1/d2 не передаём: срез = [d2−27, d2], d2=вчера (МСК).
//   - by_date: sales/revenue — потоки (суммировать можно); items/balance/
//     avg_price/comments/rating — снапшот-на-день.
//   - items: строки — 28д-агрегаты «на snapshot_date», окна соседних снапшотов
//     перекрываются — потребителям sum() по snapshot_date запрещён.
//   - keywords: ручка отдаёт до 5000 queries (кап, total/пагинации нет);
//     храним топ-N по count (top_keywords, дефолт 1000), поэтому отсутствие
//     фразы ≠ 0; words[] (производная морфология, 78% объёма) не декодируем.
//   - Мост ниша↔WB-предмет (wb_subjects) — справочник клиента: он не мержит
//     WB и Ozon (правило доменов), а связывает их по общему ключу subject_id.
//   - Категорийный контур O4: справочник /category/list — плоский массив путей
//     (числового id нет), /category/niches — contribution-срез «все ниши
//     категории с долями вклада» (Σrevenue строк = выручка категории за окно),
//     /category/by_date — недельные бакеты, клипаемые окном вызова (отсюда
//     coverage_days/window_* и upsert «не уменьшать покрытие»), /category/sellers
//     — ровно топ-200 продавцов категории.
//
// Квоты: один токен на WB и Ozon; Ozon-ветка жжёт отдельный пул
// ozon_external (10 000/день), с WB-прогоном не конкурирует.
package mpstatsozon

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"time"
)

// PageSizeMax — потолок окна AG-Grid (startRow..endRow) за один вызов.
const PageSizeMax = 500

// KeywordsCap — кап ручки /niche/keywords: до 5000 queries независимо от
// параметров (live-наблюдение: ровно 5000 на больших нишах; в спеке кап и
// пагинация не описаны — зеркало WB pkg/mpstats/types.go KeywordsCap).
const KeywordsCap = 5000

// num — число, которое MPStats шлёт то числом, то строкой. Все числовые поля
// API декодируются через num; точность double достаточна (≤ ~1e12 < 2^53).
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

// Int64 возвращает значение как int64 (обрезание дробной части — счётчики).
func (n num) Int64() int64 { return int64(n) }

// NumOf конструирует num из float64 — для моков/тестов (поле num непрозрачно).
func NumOf(f float64) num { return num(f) }

// RawMessage — исходный JSON строки (страховка от дрейфа полей API).
// Алиас для читаемости сигнатур.
type RawMessage = json.RawMessage

// NicheRow — строка справочника ниш (POST /niche/list). Поле ID — id ниши
// (в API называется `id`; в таблице — колонка niche_id, чтобы не путать
// с внутренним PK). Live-контракт ≠ пример в спеке (там строка без `id`,
// с category_id/days): live отдаёт числовой `id` — код под устаревший
// пример спеки не «исправлять».
type NicheRow struct {
	ID                         int64  `json:"id"`
	Category                   string `json:"category"`   // полный путь ниши
	FirstDate                  string `json:"first_date"` // дата первого товара (YYYY-MM-DD)
	Items                      num    `json:"items"`
	ItemsNew                   num    `json:"items_new"`
	ItemsWithCount             num    `json:"items_with_count"`
	ItemsWithCountPercent      num    `json:"items_with_count_percent"`
	ItemsWithSells             num    `json:"items_with_sells"`
	ItemsWithSellsPercent      num    `json:"items_with_sells_percent"`
	ItemsWithSellsPercentCount num    `json:"items_with_sells_percent_count"`
	Brands                     num    `json:"brands"`
	BrandsWithSells            num    `json:"brands_with_sells"`
	BrandsWithSellsPercent     num    `json:"brands_with_sells_percent"`
	Sellers                    num    `json:"sellers"`
	SellersWithSells           num    `json:"sellers_with_sells"`
	SellersWithSellsPercent    num    `json:"sellers_with_sells_percent"`
	Sales                      num    `json:"sales"`
	SalesEstimated             num    `json:"sales_estimated"`
	Revenue                    num    `json:"revenue"`
	RevenueEstimated           num    `json:"revenue_estimated"`
	MinPriceFinal              num    `json:"min_price_final"`
	MaxPriceFinal              num    `json:"max_price_final"`
	AvgPriceFinal              num    `json:"avg_price_final"`
	MedianPriceFinal           num    `json:"median_price_final"`
	MinPriceFinalWithSells     num    `json:"min_price_final_with_sells"`
	MaxPriceFinalWithSells     num    `json:"max_price_final_with_sells"`
	AvgPriceFinalWithSells     num    `json:"avg_price_final_with_sells"`
	MedianPriceFinalWithSells  num    `json:"median_price_final_with_sells"`
	AvgRating                  num    `json:"avg_rating"`
	AvgRatingWithSells         num    `json:"avg_rating_with_sells"`
	CountSum                   num    `json:"count_sum"` // суммарный остаток, шт
	TurnoverInDays             num    `json:"turnover_in_days"`
	RevenuePotential           num    `json:"revenue_potential"`
	LostProfit                 num    `json:"lost_profit"`
	LostProfitPercent          num    `json:"lost_profit_percent"`
	FrozenStocks               num    `json:"frozen_stocks"`
	FrozenStocksCost           num    `json:"frozen_stocks_cost"`
	FrozenStocksPercent        num    `json:"frozen_stocks_percent"`
	SeasonalityLevel           num    `json:"seasonality_level"`
	Favorite                   bool   `json:"favorite"`

	// SnapshotDate — дата справочника (d2 прогона), заполняет Downloader.
	SnapshotDate string `json:"-"`

	// Raw — исходный JSON строки.
	Raw json.RawMessage `json:"-"`
}

// NicheSubjectRow — мост ниша Ozon → WB-предмет (GET /niche/{id} → wb_subjects).
// subject_id — WB subject_id, общий ключ (public.cards.subject_id в poncho-ai).
type NicheSubjectRow struct {
	NicheID      int64  // id ниши Ozon
	SubjectID    int64  // WB subject_id
	SubjectGroup string // группа WB-предмета (subject_group)
	SubjectName  string // имя (subject_name)
}

// NicheDailyRow — строка агрегата ниши за период (POST /niche/by_date).
// Период определяется groupBy: для week `period` — НАЧАЛО недели (понедельник;
// live: 11-09, 11-16, …, 12-07), НЕ конец. Края окна частичные: окно
// 11-11…12-08 захватывает неполные недели 11-09…11-15 и 12-07…12-08 — sum()
// по строкам ≠ сумме ровно за окно; для точного окна — group_by: day или
// клиппинг периодов. Поля — как в ответе: потоки (sales/revenue) против
// снапшот-на-период (items/balance/...).
type NicheDailyRow struct {
	NicheID          int64
	PeriodDate       string // period (YYYY-MM-DD) — начало периода (week: понедельник)
	Balance          num    `json:"balance"`
	BalancePrice     num    `json:"balance_price"`
	AvgPrice         num    `json:"avg_price"`
	Items            num    `json:"items"`
	ItemsWithSells   num    `json:"items_with_sells"`
	Brands           num    `json:"brands"`
	BrandsWithSells  num    `json:"brands_with_sells"`
	Sellers          num    `json:"sellers"`
	SellersWithSells num    `json:"sellers_with_sells"`
	Sales            num    `json:"sales"`
	SalesEstimated   num    `json:"sales_estimated"`
	Revenue          num    `json:"revenue"`
	RevenueEstimated num    `json:"revenue_estimated"`
	Comments         num    `json:"comments"`
	Rating           num    `json:"rating"`
	AvgSalePrice     num    `json:"avg_sale_price"`

	// Raw — исходный JSON строки.
	Raw json.RawMessage `json:"-"`
}

// nicheDailyWire — промежуточная структура для декодирования ответа
// /niche/by_date: поле period → PeriodDate. ВАЖНО: для groupBy=week
// period = начало недели (понедельник), не конец — см. NicheDailyRow.
type nicheDailyWire struct {
	Period           string `json:"period"`
	Balance          num    `json:"balance"`
	BalancePrice     num    `json:"balance_price"`
	AvgPrice         num    `json:"avg_price"`
	Items            num    `json:"items"`
	ItemsWithSells   num    `json:"items_with_sells"`
	Brands           num    `json:"brands"`
	BrandsWithSells  num    `json:"brands_with_sells"`
	Sellers          num    `json:"sellers"`
	SellersWithSells num    `json:"sellers_with_sells"`
	Sales            num    `json:"sales"`
	SalesEstimated   num    `json:"sales_estimated"`
	Revenue          num    `json:"revenue"`
	RevenueEstimated num    `json:"revenue_estimated"`
	Comments         num    `json:"comments"`
	Rating           num    `json:"rating"`
	AvgSalePrice     num    `json:"avg_sale_price"`
}

// NicheItemRow — строка товара ниши (POST /niche/items). NMID — id товара
// Ozon (в API `id`); NMID выбираем как семантически нейтральное имя колонки.
// Графовые массивы (graph, price_graph, ...) и thumb/url в типизированные
// поля не разворачиваются — они целиком в Raw (страховка и экономия колонок).
type NicheItemRow struct {
	NMID     int64  `json:"id"`
	Name     string `json:"name"`
	Brand    string `json:"brand"`
	Seller   string `json:"seller"`
	SellerID num    `json:"seller_id"`
	// NicheID — id ниши (в API `niche_id`); служебное для записи в таблицу.
	NicheID             int64  `json:"niche_id"`
	Category            string `json:"category"`
	CategoryPosition    num    `json:"category_position"`
	CategoriesCount     num    `json:"categories_count"`
	FinalPrice          num    `json:"final_price"`
	FinalPriceAverage   num    `json:"final_price_average"`
	FinalPriceMin       num    `json:"final_price_min"`
	FinalPriceMax       num    `json:"final_price_max"`
	FinalPriceMedian    num    `json:"final_price_median"`
	StartPrice          num    `json:"start_price"`
	OzonCardPrice       num    `json:"ozon_card_price"`
	Balance             num    `json:"balance"`
	BalanceFBS          num    `json:"balance_fbs"`
	DaysInStock         num    `json:"days_in_stock"`
	DaysInSite          num    `json:"days_in_site"`
	Sales               num    `json:"sales"`
	SalesEstimated      num    `json:"sales_estimated"`
	SalesPerDayAverage  num    `json:"sales_per_day_average"`
	SalesPerComments    num    `json:"sales_per_comments"`
	Revenue             num    `json:"revenue"`
	RevenueEstimated    num    `json:"revenue_estimated"`
	DaysWithSales       num    `json:"days_with_sales"`
	AverageIfInStock    num    `json:"average_if_in_stock"`
	RevenuePotential    num    `json:"revenue_potential"`
	RevenueAverage      num    `json:"revenue_average"`
	LostProfit          num    `json:"lost_profit"`
	LostProfitPercent   num    `json:"lost_profit_percent"`
	PercentFromRevenue  num    `json:"percent_from_revenue"`
	ModelID             num    `json:"model_id"`
	ModelRevenue        num    `json:"model_revenue"`
	ModelRevenuePercent num    `json:"model_revenue_percent"`
	Comments            num    `json:"comments"`
	CommentsForPeriod   num    `json:"comments_for_period"`
	Rating              num    `json:"rating"`
	IsFBS               num    `json:"is_fbs"`
	SKUFirstDate        string `json:"sku_first_date"`
	PicsCount           num    `json:"picscount"`
	HasVideo            num    `json:"hasvideo"`
	TurnoverDays        num    `json:"turnover_days"`
	TurnoverOnce        num    `json:"turnover_once"`
	FrozenStocks        num    `json:"frozen_stocks"`
	FrozenStocksCost    num    `json:"frozen_stocks_cost"`
	FrozenStocksPercent num    `json:"frozen_stocks_percent"`
	WarehousesCount     num    `json:"warehouses_count"`
	NameLength          num    `json:"name_length"`

	// SnapshotDate — дата снимка (d2 прогона), заполняет Downloader.
	SnapshotDate string `json:"-"`

	// Raw — исходный JSON строки (включая графовые массивы).
	Raw json.RawMessage `json:"-"`
}

// NicheSellerRow — строка продавца ниши (POST /niche/sellers), 28д-агрегат
// «на snapshot_date». Зерно: (niche_id, snapshot_date, seller_id).
//
// Ручка отдаёт только топ-200 по выручке (кап API: live при endRow=500
// вернула ровно 200 строк, полей total/пагинации в конверте нет) — 1 запрос
// на нишу. graph-массивы (4 × окно дней динамики) остаются в Raw; summary —
// поле конверта, не строки: не декодируется и не хранится.
type NicheSellerRow struct {
	NicheID      int64  `json:"-"` // id ниши (query path), заполняет Source
	SnapshotDate string `json:"-"` // YYYY-MM-DD (= d2), заполняет Source

	Position        num    `json:"position"` // ранг по revenue за окно среди топ-200
	SellerID        int64  `json:"-"`        // id продавца Ozon: число или строка (заполняет UnmarshalJSON); 0 = «Озон»
	SellerIDPresent bool   `json:"-"`        // id присутствовал в JSON (null/отсутствие → false)
	Name            string `json:"name"`
	OGRN            string `json:"ogrn"` // 13 (ЮЛ) / 15 (ИП) цифр; "" = нет данных

	Items                  num `json:"items"` // счётчики в нише, снапшот
	ItemsWithSells         num `json:"items_with_sells"`
	ItemsWithSellsPercent  num `json:"items_with_sells_percent"`
	Brands                 num `json:"brands"`
	BrandsWithSells        num `json:"brands_with_sells"`
	BrandsWithSellsPercent num `json:"brands_with_sells_percent"`

	Sales            num `json:"sales"` // потоки за окно 28д
	SalesEstimated   num `json:"sales_estimated"`
	Revenue          num `json:"revenue"`
	RevenueEstimated num `json:"revenue_estimated"`

	SalesPerItemsAverage            num `json:"sales_per_items_average"`
	SalesPerItemsWithSellsAverage   num `json:"sales_per_items_with_sells_average"`
	RevenuePerItemsAverage          num `json:"revenue_per_items_average"`
	RevenuePerItemsWithSellsAverage num `json:"revenue_per_items_with_sells_average"`

	Balance      num `json:"balance"`       // снапшот остатков В НИШЕ
	BalancePrice num `json:"balance_price"` // снапшот, в нише
	AvgPrice     num `json:"avg_price"`     // база (окно/снапшот) спекой не описана
	Rating       num `json:"rating"`        // live 0..5; в примере спеки 485.27 — NUMERIC(10,2)
	Comments     num `json:"comments"`      // дробное среднее, НЕ счётчик

	// Raw — исходный JSON строки (graph, graph_sales_estimated,
	// graph_revenue, graph_revenue_estimated — 4 массива).
	Raw json.RawMessage `json:"-"`
}

// UnmarshalJSON декодирует строку и сохраняет id отдельно: MPStats может
// прислать id числом или строкой (пакет уже терпит оба варианта через num),
// а null/отсутствие id — контрактный дрейф, который нельзя молча превращать
// в 0 («Озон»): иначе такая строка перезапишет настоящую строку Ozon в том
// же (niche_id, snapshot_date). Raw сохраняется здесь же.
func (r *NicheSellerRow) UnmarshalJSON(b []byte) error {
	type alias NicheSellerRow
	var a alias
	if err := json.Unmarshal(b, &a); err != nil {
		return err
	}
	var probe struct {
		ID json.RawMessage `json:"id"`
	}
	if err := json.Unmarshal(b, &probe); err != nil {
		return err
	}
	*r = NicheSellerRow(a)
	if len(probe.ID) > 0 && string(probe.ID) != "null" {
		var n num
		if err := n.UnmarshalJSON(probe.ID); err != nil {
			return err
		}
		r.SellerID = n.Int64()
		r.SellerIDPresent = true
	}
	r.Raw = append([]byte(nil), b...)
	return nil
}

// NicheKeywordRow — поисковый запрос ниши (POST /niche/keywords), снапшот
// «на snapshot_date». Зерно: (niche_id, snapshot_date, word).
//
// Ручка отдаёт до капа 5000 queries (live: ровно 5000 на больших нишах;
// total/пагинации нет), sorted count desc; d1 влияет только на items_count
// (и производный efficiency); words[] — производная кластеризация
// (78% декодированного объёма) — не декодируется; query_cluster из примера
// спеки в live отсутствует (устаревший пример — см. пакетный COMMENT).
type NicheKeywordRow struct {
	NicheID      int64  // заполняет Source (path)
	SnapshotDate string // = d2, заполняет Source
	PeriodStart  string // = d1
	PeriodEnd    string // = d2

	Word       string `json:"word"`        // PK-часть
	Count      num    `json:"count"`       // частотность в нише
	WBCount    num    `json:"wb_count"`    // частотность «на WB» — другая шкала
	ItemsCount num    `json:"items_count"` // товаров ниши по фразе за окно
	Efficiency num    `json:"efficiency"`  // count/items_count; int при целом

	Raw json.RawMessage `json:"-"`
}

// UnmarshalJSON декодирует строку и сохраняет её исходный JSON в Raw.
func (r *NicheKeywordRow) UnmarshalJSON(b []byte) error {
	type alias NicheKeywordRow
	var a alias
	if err := json.Unmarshal(b, &a); err != nil {
		return err
	}
	*r = NicheKeywordRow(a)
	r.Raw = append([]byte(nil), b...)
	return nil
}

// nullableNum — num, различающий null (нет данных) и 0. Нужен для
// /category/niches: rating/rating_with_sells/comments/avg_price_with_sells/
// median_price_with_sells приходят null (проба 10.12); обычный num схлопнул бы
// null в 0 и соврал бы. Декод ДЕЛЕГИРУЕТСЯ num (число ИЛИ строка с числом, как
// MPStats шлёт через num; эталон WB numPtr, pkg/mpstats/types.go):
// "null"/""/отсутствие → ok=false; иначе num.UnmarshalJSON, ошибка парсинга —
// ошибка всей строки, как у num. Ptr(): null → nil → SQL NULL.
type nullableNum struct {
	v  num
	ok bool
}

// UnmarshalJSON принимает null/""/"null" (→ не задано) и всё, что принимает num.
func (n *nullableNum) UnmarshalJSON(b []byte) error {
	s := strings.TrimSpace(string(b))
	if s == "" || s == "null" || s == `""` || s == `"null"` {
		n.v, n.ok = 0, false
		return nil
	}
	var v num
	if err := v.UnmarshalJSON(b); err != nil {
		return err
	}
	n.v, n.ok = v, true
	return nil
}

// IsSet сообщает, было ли значение (false → в БД пишется NULL).
func (n nullableNum) IsSet() bool { return n.ok }

// Float возвращает значение (не задано → 0; проверяйте IsSet).
func (n nullableNum) Float() float64 { return n.v.Float() }

// Ptr возвращает nil при отсутствии значения — аргумент pgx для NULL-колонок.
func (n nullableNum) Ptr() *float64 {
	if !n.ok {
		return nil
	}
	f := n.v.Float()
	return &f
}

// NullableNumOf конструирует заданное значение (для моков/тестов).
func NullableNumOf(f float64) nullableNum { return nullableNum{v: num(f), ok: true} }

// Int64Ptr возвращает nil при отсутствии значения — аргумент pgx для
// BIGINT-колонки, различающей NULL и 0 (frequency в keyword_frequency).
func (n nullableNum) Int64Ptr() *int64 {
	if !n.ok {
		return nil
	}
	v := n.v.Int64()
	return &v
}

// ============================================================================
// O5 (семантика поиска Ozon): ряд частотности слова и слова/позиции SKU.
// ============================================================================

// KeywordFrequencyRow — точка ряда частотности слова (GET /keywords/frequency,
// этап O5/D1). Зерно: (keyword, date). Frequency — nullableNum: null ≠ 0
// (провайдер может не дать значение на дату; схлопывание в 0 соврало бы).
type KeywordFrequencyRow struct {
	Keyword   string          // нормализованное слово (lower+trim), заполняет Source
	Date      string          `json:"date"`      // YYYY-MM-DD (понедельник, недельный шаг)
	Frequency nullableNum     `json:"frequency"` // частотность на дату; null = нет данных
	Raw       json.RawMessage `json:"-"`         // исходный элемент {date, frequency}
}

// UnmarshalJSON декодирует точку ряда и сохраняет исходный JSON в Raw
// (в таблице raw JSONB NOT NULL: nil → SQL NULL → INSERT упадёт).
func (r *KeywordFrequencyRow) UnmarshalJSON(b []byte) error {
	type alias KeywordFrequencyRow
	var a alias
	if err := json.Unmarshal(b, &a); err != nil {
		return err
	}
	*r = KeywordFrequencyRow(a)
	r.Raw = append([]byte(nil), b...)
	return nil
}

// ItemKeywordRow — слово SKU с позициями по дням окна (GET /items/{id}/keywords,
// этап O5/D2). Зерно: (nm_id, snapshot_date, query). Positions — массив по
// дням окна [d1,d2]: число или null; null = слова НЕ БЫЛО в выдаче в этот
// день (sparse, null ≠ 0). Длина массива = d2−d1+1 (окно в строке, потому что
// дат в ответе нет). Rank/WordsTotal — наша сортировка и скоуп ответа SKU.
type ItemKeywordRow struct {
	NMID         int64  // path-параметр id, заполняет Source
	SnapshotDate string // = d2, заполняет Source
	WindowD1     string // = d1; единственное место — Source/Downloader вызова
	WindowD2     string

	Query       string          `json:"query"`
	Count       num             `json:"count"`        // внутренний индекс MPStats, НЕ показы
	Total       num             `json:"total"`        // в пробах всегда 0; семантика не описана
	AvgPosition num             `json:"avg_position"` // каноническое значение ответа, не пересчитывать
	Positions   posList         `json:"positions"`    // null-элементы сохраняются
	Raw         json.RawMessage `json:"-"`

	// Rank — наша сортировка count desc (tie query), 1 = лидер; заполняет
	// Downloader (rankItemKeywordRows), репозиторий требует Rank > 0.
	Rank int `json:"-"`
	// WordsTotal — число строк ЗАПИСАННОГО среза SKU (ответ после отбора
	// пустых/дублей; ручка без total/пагинации — полноту проверить нельзя);
	// заполняет Downloader одинаковым значением во все строки среза.
	WordsTotal int `json:"-"`
}

// UnmarshalJSON декодирует слово SKU и сохраняет исходный JSON в Raw.
func (r *ItemKeywordRow) UnmarshalJSON(b []byte) error {
	type alias ItemKeywordRow
	var a alias
	if err := json.Unmarshal(b, &a); err != nil {
		return err
	}
	*r = ItemKeywordRow(a)
	r.Raw = append([]byte(nil), b...)
	return nil
}

// posList — массив позиций слова по дням окна: число (числом или строкой,
// как num) или null. null = слова не было в выдаче в этот день (sparse,
// null ≠ 0) — поэтому элемент — указатель, а не int32 со значением 0.
type posList []*int32

// UnmarshalJSON принимает null/"" (→ nil-массив) и массив элементов
// «число | строка с числом | null». Ошибка парсинга элемента — ошибка строки
// (не молчаливый 0).
func (p *posList) UnmarshalJSON(b []byte) error {
	s := strings.TrimSpace(string(b))
	if s == "null" || s == `""` {
		*p = nil
		return nil
	}
	var items []json.RawMessage
	if err := json.Unmarshal(b, &items); err != nil {
		return err
	}
	out := make(posList, len(items))
	for i, raw := range items {
		rs := strings.TrimSpace(string(raw))
		if rs == "" || rs == "null" || rs == `""` || rs == `"null"` {
			out[i] = nil
			continue
		}
		var n num
		if err := n.UnmarshalJSON(raw); err != nil {
			return err
		}
		v := int32(n.Int64())
		out[i] = &v
	}
	*p = out
	return nil
}

// Len возвращает длину массива (число дней окна).
func (p posList) Len() int { return len(p) }

// JSONArg сериализует массив для JSONB: null-элементы сохраняются, nil-массив
// становится [] (колонка NOT NULL и не должна получать SQL NULL).
func (p posList) JSONArg() []byte {
	if p == nil {
		return []byte("[]")
	}
	b, err := json.Marshal([]*int32(p))
	if err != nil {
		return []byte("[]")
	}
	return b
}

// NonNil считает ненулевые позиции (счётчик журнала: покрытие среза).
func (p posList) NonNil() int {
	n := 0
	for _, v := range p {
		if v != nil {
			n++
		}
	}
	return n
}

// NicheWordSeed — seed D1 из /niche/keywords. Count — шкала провайдера;
// НЕ строго «в нише»: у части слов совпадает между нишами (глобальная шкала:
// «куртка» 108659/108659), у части различается («куртка зимняя женская»
// 256059/315674 — живой срез 2026-12-08). Сравнивать count между нишами
// нельзя; внутри ниши — рабочий ранг.
type NicheWordSeed struct {
	NicheID int64
	Word    string
	Count   float64
}

// SkuFocus — фокус D2: nm_id + вес (revenue последнего снапшота niche_items).
// Weight — эвристика выбора набора, не хранимая метрика; revenue относится к
// окну вызова [d1,d2] (в niche_items окно не хранится) — при смене window_days
// веса разных срезов несопоставимы.
type SkuFocus struct {
	NmID          int64
	Weight        float64
	FromAllowlist bool
}

// CategoryRow — строка справочника категорий Ozon (POST /category/list).
// Зерно: raw.ozon_mpstats_categories (PK category_path).
//
// Справочник — плоский массив из 6303 уникальных путей (проба 10.12), 10 полей,
// сортировка revenue desc. Метрики — внутреннее окно MPStats на дату вызова
// (d1/d2 ручка не принимает); revenue_previous — предыдущее окно. Числового id
// у категории НЕТ: путь — единственный ключ, переименование = новая строка.
type CategoryRow struct {
	Path string `json:"name"` // путь «Одежда/Женская одежда» — единственный ключ

	Revenue         num `json:"revenue"`
	RevenuePrevious num `json:"revenue_previous"` // предыдущее внутреннее окно
	Sales           num `json:"sales"`
	SalesPrevious   num `json:"sales_previous"`
	Items           num `json:"items"`
	ItemsPrevious   num `json:"items_previous"`
	ItemsWithSales  num `json:"items_with_sales"`
	Brands          num `json:"brands"`
	Sellers         num `json:"sellers"`

	// SnapshotDate — дата справочника (d2 прогона), заполняет Downloader.
	SnapshotDate string `json:"-"`

	// Raw — исходный JSON строки.
	Raw json.RawMessage `json:"-"`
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

// CategoryNicheRow — строка моста «категория → её ниши» (POST /category/niches),
// срез за окно вызова [d1, d2]. Зерно: raw.ozon_mpstats_niche_categories
// (PK category_path+snapshot_date+niche_id, история срезов).
//
// Ручка возвращает ПОЛНЫЙ набор ниш категории с долями вклада (contribution),
// НЕ поддерево и не «предметы категории»: лист 7530 вернул 28 ниш, включая
// посторонние категории (7545, revenue_percent 0.09). Σrevenue строк = выручка
// категории за окно (проба: 10 804 210 345), Σrevenue_percent ≈ 100 (99.99).
// Метрики строки ПРИВЯЗАНЫ к запрошенному path: одна и та же ниша в разных
// категориях имеет разный revenue (7545: 4.79 млрд в «Одежда» vs 23.6 млн в
// «Одежда/Женская одежда» vs 10.1 млн в листе 7530) — sum() по niche_id между
// категориями ЗАПРЕЩЁН. Все возвращённые строки храним (не только наши ниши):
// иначе теряются кросс-категорийные ниши и знаменатель.
// graph/graph_sales_estimated — только в Raw.
type CategoryNicheRow struct {
	// CategoryPath — входной path запроса (нормализованный), заполняет Source.
	CategoryPath string
	// SnapshotDate — d2 вызова, заполняет Source.
	SnapshotDate string
	// PeriodStart/PeriodEnd — окно метрик (d1/d2), заполняет Source.
	PeriodStart string
	PeriodEnd   string

	NicheID int64  `json:"-"` // id ниши Ozon: число или строка (заполняет UnmarshalJSON); 0 = дрейф
	Rank    int    // наша локальная пересортировка revenue desc (1 = лидер), заполняет Downloader
	Name    string `json:"name"`

	RevenuePercent num `json:"revenue_percent"` // вклад ниши в выручку категории, %

	Sales                           num         `json:"sales"`
	SalesEstimated                  num         `json:"sales_estimated"`
	Balance                         num         `json:"balance"`
	Revenue                         num         `json:"revenue"`
	RevenueEstimated                num         `json:"revenue_estimated"`
	RevenuePotential                num         `json:"revenue_potential"`
	RevenuePerItemsAverage          num         `json:"revenue_per_items_average"`
	RevenuePerItemsWithSellsAverage num         `json:"revenue_per_items_with_sells_average"`
	LostProfit                      num         `json:"lost_profit"`
	LostProfitPercent               num         `json:"lost_profit_percent"`
	Items                           num         `json:"items"`
	ItemsWithSells                  num         `json:"items_with_sells"`
	ItemsWithSellsPercent           num         `json:"items_with_sells_percent"`
	ItemsWithCount                  num         `json:"items_with_count"`
	ItemsWithCountPercent           num         `json:"items_with_count_percent"`
	LiveItems                       num         `json:"live_items"`
	Sellers                         num         `json:"sellers"`
	SellersWithSells                num         `json:"sellers_with_sells"`
	SellersWithSellsPercent         num         `json:"sellers_with_sells_percent"`
	Brands                          num         `json:"brands"`
	BrandsWithSells                 num         `json:"brands_with_sells"`
	BrandsWithSellsPercent          num         `json:"brands_with_sells_percent"`
	SalesPerItemsAverage            num         `json:"sales_per_items_average"`
	SalesPerItemsWithSellsAverage   num         `json:"sales_per_items_with_sells_average"`
	AvgPrice                        num         `json:"avg_price"`
	AvgPriceWithSells               nullableNum `json:"avg_price_with_sells"` // nullable в API
	MinPrice                        num         `json:"min_price"`
	MinPriceWithSells               num         `json:"min_price_with_sells"`
	MaxPrice                        num         `json:"max_price"`
	MaxPriceWithSells               num         `json:"max_price_with_sells"`
	MedianPrice                     num         `json:"median_price"`
	MedianPriceWithSells            nullableNum `json:"median_price_with_sells"` // nullable в API
	Rating                          nullableNum `json:"rating"`                  // nullable; в примере спеки 464.8
	RatingWithSells                 nullableNum `json:"rating_with_sells"`       // nullable
	Comments                        nullableNum `json:"comments"`                // nullable; дробное среднее, НЕ счётчик
	TurnoverInDays                  num         `json:"turnover_in_days"`

	// Raw — исходный JSON строки (graph-серии — только здесь).
	Raw json.RawMessage `json:"-"`
}

// UnmarshalJSON декодирует строку моста и сохраняет Raw. id принимается числом
// ИЛИ строкой с числом (пакет уже фиксирует дрейф id, эталон NicheSellerRow):
// строковый id не должен ронять мост пути. null/отсутствие id оставляют
// NicheID=0 — контрактной ошибкой это делает Source (не молчать).
func (r *CategoryNicheRow) UnmarshalJSON(b []byte) error {
	type alias CategoryNicheRow
	var a alias
	if err := json.Unmarshal(b, &a); err != nil {
		return err
	}
	var probe struct {
		ID json.RawMessage `json:"id"`
	}
	if err := json.Unmarshal(b, &probe); err != nil {
		return err
	}
	*r = CategoryNicheRow(a)
	if len(probe.ID) > 0 && string(probe.ID) != "null" {
		var n num
		if err := n.UnmarshalJSON(probe.ID); err != nil {
			return err
		}
		r.NicheID = n.Int64()
	}
	r.Raw = append([]byte(nil), b...)
	return nil
}

// CategoryDailyRow — недельный бакет категории (POST /category/by_date,
// groupBy жёстко week). Зерно: raw.ozon_mpstats_category_daily
// (PK category_path, period_date). Зеркало NicheDailyRow без niche_id.
//
// Значения бакета КЛИПАЮТСЯ окном [d1,d2]: ведущий бакет помечен
// понедельником, но содержит только дни внутри окна (проба: d1=2026-11-11 →
// period 11-09 = 20 343 275 844, d1=2026-11-14 → тот же period = 7 665 520 178).
// Поэтому Source заполняет CoverageDays = |[period, period+6] ∩ [window_d1,
// window_d2]| и сами window_*: из (period, coverage_days) однозначно не
// восстановить, с какого края бакет обрезан.
type CategoryDailyRow struct {
	// CategoryPath — входной path запроса (нормализованный), заполняет Source.
	CategoryPath string
	PeriodDate   string `json:"period"` // YYYY-MM-DD — НАЧАЛО периода (week: понедельник)
	// CoverageDays — сколько дней периода попало в окно вызова (1..7), заполняет Source.
	CoverageDays int
	// WindowD1/WindowD2 — окно вызова, которым получено текущее значение строки.
	WindowD1 string
	WindowD2 string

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

	Sales            num `json:"sales"` // потоки за период (суммировать по окну можно)
	SalesEstimated   num `json:"sales_estimated"`
	Revenue          num `json:"revenue"`
	RevenueEstimated num `json:"revenue_estimated"`

	Comments num `json:"comments"` // дробное среднее, НЕ счётчик
	Rating   num `json:"rating"`

	// Raw — исходный JSON строки.
	Raw json.RawMessage `json:"-"`
}

// UnmarshalJSON декодирует бакет и сохраняет исходный JSON в Raw.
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
// 28д-агрегат «на snapshot_date». Зерно: raw.ozon_mpstats_category_sellers
// (PK category_path, snapshot_date, seller_id).
//
// Ручка отдаёт ровно 200 строк при любом теле — кап сервера, total/startRow/
// endRow в конверте НЕТ; summary (4 граф-серии) — агрегат ТОП-200, не всей
// категории, не хранится. Скоуп строки — категория (гипотеза по контракту/
// WB-прецеденту; живой пробой не доказан). graph-серии — только в Raw.
type CategorySellerRow struct {
	// CategoryPath — входной path запроса (нормализованный), заполняет Source.
	CategoryPath string
	// SnapshotDate — d2 вызова, заполняет Source.
	SnapshotDate string

	Position        num    `json:"position"` // ранг по revenue за окно среди топ-200
	SellerID        int64  `json:"-"`        // id продавца Ozon: число или строка (заполняет UnmarshalJSON)
	SellerIDPresent bool   `json:"-"`        // id присутствовал в JSON (null/отсутствие → false)
	Name            string `json:"name"`
	OGRN            string `json:"ogrn"` // 13 (ЮЛ) / 15 (ИП) цифр; "" = нет данных

	Items                  num `json:"items"` // счётчики категории, снапшот
	ItemsWithSells         num `json:"items_with_sells"`
	ItemsWithSellsPercent  num `json:"items_with_sells_percent"`
	Brands                 num `json:"brands"`
	BrandsWithSells        num `json:"brands_with_sells"`
	BrandsWithSellsPercent num `json:"brands_with_sells_percent"`

	Sales            num `json:"sales"` // потоки за окно
	SalesEstimated   num `json:"sales_estimated"`
	Revenue          num `json:"revenue"`
	RevenueEstimated num `json:"revenue_estimated"`

	SalesPerItemsAverage            num `json:"sales_per_items_average"`
	SalesPerItemsWithSellsAverage   num `json:"sales_per_items_with_sells_average"`
	RevenuePerItemsAverage          num `json:"revenue_per_items_average"`
	RevenuePerItemsWithSellsAverage num `json:"revenue_per_items_with_sells_average"`

	Balance      num `json:"balance"`       // снапшот остатков В КАТЕГОРИИ
	BalancePrice num `json:"balance_price"` // снапшот, в категории
	AvgPrice     num `json:"avg_price"`
	Rating       num `json:"rating"`   // live 0..5; в примере спеки 485.27
	Comments     num `json:"comments"` // дробное среднее, НЕ счётчик

	// Raw — исходный JSON строки (graph, graph_revenue,
	// graph_sales_estimated, graph_revenue_estimated — 4 массива).
	Raw json.RawMessage `json:"-"`
}

// UnmarshalJSON декодирует строку и сохраняет id отдельно: MPStats может
// прислать id числом или строкой; null/отсутствие id — контрактный дрейф,
// который Source отвергает (нельзя молча превращать в 0).
func (r *CategorySellerRow) UnmarshalJSON(b []byte) error {
	type alias CategorySellerRow
	var a alias
	if err := json.Unmarshal(b, &a); err != nil {
		return err
	}
	var probe struct {
		ID json.RawMessage `json:"id"`
	}
	if err := json.Unmarshal(b, &probe); err != nil {
		return err
	}
	*r = CategorySellerRow(a)
	if len(probe.ID) > 0 && string(probe.ID) != "null" {
		var n num
		if err := n.UnmarshalJSON(probe.ID); err != nil {
			return err
		}
		r.SellerID = n.Int64()
		r.SellerIDPresent = true
	}
	r.Raw = append([]byte(nil), b...)
	return nil
}

// CategoryFocus — категория фокус-набора C3: путь + вес Σrevenue связей
// последнего среза моста. Вес — ЭВРИСТИКА ВЫБОРА набора (кап max_categories),
// НЕ хранимая метрика (эталон mpstats.CategoryFocus). Σrevenue связей
// категории = выручка категории за окно моста (проба: 10 804 210 345 при
// Σpercent 99.99), поэтому вес честный; list.revenue справочника несравним
// (×2.0–2.6 — другое внутреннее окно).
type CategoryFocus struct {
	Path   string
	Weight float64

	// FromAllowlist — категория добавлена category_allowlist, а не вошла в
	// топ по весу моста: Weight=0, качается теми же ручками C3.
	FromAllowlist bool
}

// NichePage — обложка одной страницы /niche/list.
type NichePage struct {
	Rows  []NicheRow
	Total int
}

// NicheItemPage — обложка одной страницы /niche/items.
type NicheItemPage struct {
	Rows  []NicheItemRow
	Total int // всего товаров ниши — для флага покрытия
}

// NicheInfo — карточка ниши (/niche/{id}): id, имя, мост к WB-предметам.
type NicheInfo struct {
	ID         int64              `json:"id"`
	Name       string             `json:"name"`
	WBSubjects []NicheSubjectWire `json:"wb_subjects"`
}

// NicheSubjectWire — один элемент wb_subjects карточки ниши.
type NicheSubjectWire struct {
	SubjectID    int64  `json:"subject_id"`
	SubjectGroup string `json:"subject_group"`
	SubjectName  string `json:"subject_name"`
}

// Source — источник данных Ozon MPStats.
// Реализации: RESTSource (реальный API), MockSource (--mock / тесты).
type Source interface {
	// ListNichesPage выкачивает одну страницу справочника ниш на дату
	// snapshotDate (POST /niche/list, пагинация AG-Grid до Total).
	ListNichesPage(ctx context.Context, snapshotDate string, startRow, endRow int) (NichePage, error)

	// NicheInfo возвращает карточку ниши (GET /niche/{id}) с мостом к WB.
	NicheInfo(ctx context.Context, nicheID int64) (NicheInfo, error)

	// NicheByDate возвращает агрегаты ниши за [d1, d2] (POST /niche/by_date,
	// groupBy: day|week|month; пусто → week).
	NicheByDate(ctx context.Context, nicheID int64, d1, d2, groupBy string) ([]NicheDailyRow, error)

	// NicheItems возвращает одну страницу топ-товаров ниши за [d1, d2]
	// (POST /niche/items, sortModel revenue desc, окно ≤ 500).
	NicheItems(ctx context.Context, nicheID int64, d1, d2 string, startRow, endRow int) (NicheItemPage, error)

	// NicheSellers возвращает топ-200 продавцов ниши за [d1, d2]
	// (POST /niche/sellers, sortModel revenue desc). Ручка сама зажимает
	// выдачу: live при endRow=500 вернула ровно 200 строк, total/пагинации
	// в ответе нет — 1 запрос на нишу.
	NicheSellers(ctx context.Context, nicheID int64, d1, d2 string) ([]NicheSellerRow, error)

	// NicheKeywords возвращает поисковые запросы ниши за [d1, d2]
	// (POST /niche/keywords). Ручка отдаёт до капа 5000 queries, total/
	// пагинации нет — 1 запрос на нишу.
	NicheKeywords(ctx context.Context, nicheID int64, d1, d2 string) ([]NicheKeywordRow, error)

	// CategoryList возвращает плоский справочник категорий Ozon
	// (POST /category/list, без параметров: d1/d2 ручка не принимает).
	CategoryList(ctx context.Context) ([]CategoryRow, error)

	// CategoryNiches возвращает полный набор ниш категории path с долями
	// вклада за [d1, d2] (POST /category/niches). path нормализуется
	// (NormalizeCategoryPath); пустой path — ошибка до HTTP.
	CategoryNiches(ctx context.Context, path, d1, d2 string) ([]CategoryNicheRow, error)

	// CategoryByDate возвращает недельные бакеты категории path за [d1, d2]
	// (POST /category/by_date). groupBy для категорийного контура — только
	// CategoryGroupByWeek (связывающее решение O4): значение опции
	// mpstats.group_by сюда не протекает. Source сам заполняет CoverageDays/
	// WindowD1/WindowD2.
	CategoryByDate(ctx context.Context, path, d1, d2, groupBy string) ([]CategoryDailyRow, error)

	// CategorySellers возвращает топ-200 продавцов категории path за [d1, d2]
	// (POST /category/sellers). data == nil или > CategorySellersCap строк —
	// ошибка (дрейф капа), строка без id — ошибка.
	CategorySellers(ctx context.Context, path, d1, d2 string) ([]CategorySellerRow, error)

	// KeywordFrequency — вся история слова плоским массивом
	// (GET /keywords/frequency, O5/D1). Пустое слово — ошибка до HTTP.
	// Ответ не массив (null) — контрактный дрейф; пустой массив — валидное
	// «нет данных» (nil, без ошибки).
	KeywordFrequency(ctx context.Context, keyword string) ([]KeywordFrequencyRow, error)

	// ItemKeywords — ВСЕ слова SKU за [d1,d2] одним вызовом
	// (GET /items/{id}/keywords, O5/D2). Пагинации у ручки нет (проба: 330
	// строк одним ответом). d1/d2 обязательны (дефолтное окно ручки — 30/31
	// день): пустые — ошибка до HTTP. nmID <= 0 — ошибка. Ответ не массив
	// (null) — контрактный дрейф. Source НЕ фильтрует строки: пустые query и
	// дубли считает Downloader, репозиторий — второй рубеж.
	ItemKeywords(ctx context.Context, nmID int64, d1, d2 string) ([]ItemKeywordRow, error)
}

// Writer — интерфейс персистенции (ISP: только то, что зовёт Downloader.Run).
// Реализации: PgMpStatsOzonRepo (pkg/storage/postgres), DiscardWriter (--mock).
type Writer interface {
	// SaveNiches upsert-ит справочник ниш. Возвращает число строк.
	SaveNiches(ctx context.Context, rows []NicheRow) (int, error)

	// NichesFreshSince сообщает, обновлялся ли справочник ниш после t
	// (TTL-гард: свежий справочник не перекачивается).
	NichesFreshSince(ctx context.Context, t time.Time) (bool, error)

	// SaveNicheSubjects upsert-ит мост ниша↔WB-предмет.
	SaveNicheSubjects(ctx context.Context, rows []NicheSubjectRow) (int, error)

	// SaveNicheDaily upsert-ит строки агрегатов ниши (идемпотентно).
	SaveNicheDaily(ctx context.Context, rows []NicheDailyRow) (int, error)

	// SaveNicheItems upsert-ит товары ниши (идемпотентно по PK).
	SaveNicheItems(ctx context.Context, rows []NicheItemRow) (int, error)

	// SaveNicheSellers upsert-ит продавцов ниши (идемпотентно по PK).
	SaveNicheSellers(ctx context.Context, rows []NicheSellerRow) (int, error)

	// SaveNicheKeywords заменяет снапшот поисковых запросов ниши:
	// DELETE (nicheID, snapshotDate) + INSERT rows в одной транзакции.
	// nicheID/snapshotDate задают область замены явно; строки обязаны им
	// соответствовать (проверка в репозитории). Пустой (после dedup) набор
	// не делает DELETE — снапшот не затирается.
	SaveNicheKeywords(ctx context.Context, nicheID int64, snapshotDate string, rows []NicheKeywordRow) (int, error)

	// SaveCategories upsert-ит справочник категорий (снимок «последний срез»;
	// одна транзакция на все чанки — иначе частичная запись обновит updated_at
	// и TTL сочтёт справочник свежим).
	SaveCategories(ctx context.Context, rows []CategoryRow) (int, error)

	// CategoriesFreshSince сообщает, обновлялся ли справочник категорий после t.
	CategoriesFreshSince(ctx context.Context, t time.Time) (bool, error)

	// CountCategories возвращает число путей последнего среза справочника
	// (база shrink-гарда; мёртвые пути прошлых переименований не считаются).
	CountCategories(ctx context.Context) (int, error)

	// LoadCategoryPaths возвращает пути последнего среза справочника
	// (словарь предков моста и сверки фокус-набора).
	LoadCategoryPaths(ctx context.Context) ([]string, error)

	// LoadNichePaths возвращает id→путь ниш справочника. Запрошенные, но
	// отсутствующие id получают пустую запись (Downloader считает это ошибкой).
	LoadNichePaths(ctx context.Context, ids []int64) (map[int64]string, error)

	// LoadFocusCategories возвращает фокус-набор C3: per-category ПОСЛЕДНИЙ
	// срез моста, вес Σrevenue связей, сортировка по весу desc, cap limit.
	LoadFocusCategories(ctx context.Context, limit int) ([]CategoryFocus, error)

	// SaveCategoryNiches заменяет срез моста (categoryPath, snapshotDate):
	// DELETE + INSERT в одной транзакции. Строки обязаны соответствовать
	// области; дубликат niche_id — ошибка; пустой (после dedup) набор не
	// делает DELETE — срез не затирается.
	SaveCategoryNiches(ctx context.Context, categoryPath, snapshotDate string, rows []CategoryNicheRow) (int, error)

	// SaveCategoryDaily upsert-ит недельные бакеты категорий с guard'ом
	// «не уменьшать покрытие» (строки с coverage_days <= 0 пропускаются).
	// Возвращает RowsAffected (строки, реально затронутые в БД).
	SaveCategoryDaily(ctx context.Context, rows []CategoryDailyRow) (int, error)

	// SaveCategorySellers заменяет срез продавцов области
	// (category_path, snapshot_date): DELETE + INSERT в одной транзакции
	// (повторный прогон той же даты не оставляет >200 строк при сдвиге топ-200).
	// Все строки вызова — одна область; дубликат seller_id — ошибка.
	SaveCategorySellers(ctx context.Context, rows []CategorySellerRow) (int, error)

	// SaveKeywordFrequency upsert-ит точки ряда слова ОДНОЙ транзакцией на все
	// чанки: частичная запись обновила бы MAX(fetched_at) при усечённом ряде →
	// слово считалось бы свежим с дырой. Пустой набор → 0, nil (fetched_at НЕ
	// двигается — пустой ответ оставляет слово протухшим).
	SaveKeywordFrequency(ctx context.Context, keyword string, rows []KeywordFrequencyRow) (int, error)

	// KeywordFrequencyStaleSince — слова без строк или с MAX(fetched_at) < cutoff.
	KeywordFrequencyStaleSince(ctx context.Context, words []string, cutoff time.Time) ([]string, error)

	// LoadFrequencySeed — топ-K слов (count desc) ПОСЛЕДНЕГО среза
	// /niche/keywords каждой ниши из nicheIDs (per-niche MAX(snapshot_date));
	// пустой nicheIDs → nil. Ранг по count — В ПРЕДЕЛАХ ниши (count между
	// нишами несопоставим).
	LoadFrequencySeed(ctx context.Context, nicheIDs []int64, topPerNiche int) ([]NicheWordSeed, error)

	// SaveItemKeywords заменяет срез области (nmID, snapshotDate): DELETE+INSERT
	// в одной транзакции. Строки обязаны соответствовать области; дубликат
	// query — ошибка; пустой набор DELETE не делает.
	SaveItemKeywords(ctx context.Context, nmID int64, snapshotDate string, rows []ItemKeywordRow) (int, error)

	// ItemKeywordsStaleSince — SKU без снапшота или с MAX(updated_at) < cutoff
	// (TTL по МАРКЕРУ СЪЁМКИ, не по snapshot_date — бэкфилл не должен давать
	// вечную протухлость).
	ItemKeywordsStaleSince(ctx context.Context, nmIDs []int64, cutoff time.Time) ([]int64, error)

	// LoadFocusSKUs — фокус D2: топ limit по MAX(revenue) последнего снапшота
	// /niche/items КАЖДОЙ ниши из nicheIDs (НЕ SUM по нишам — двойной счёт).
	// Вес = revenue окна вызова [d1,d2]: в самой таблице окно не хранится —
	// при смене window_days веса разных срезов несопоставимы.
	LoadFocusSKUs(ctx context.Context, nicheIDs []int64, limit int) ([]SkuFocus, error)

	// SaveRun пишет журнал прогона (mpstats_ozon_runs).
	SaveRun(ctx context.Context, log RunLog) error
}

// DownloadOptions — параметры прогона (из конфига и CLI).
type DownloadOptions struct {
	// Date — дата снапшота d2 (YYYY-MM-DD). Пусто или сегодня → вчера
	// (данные за сегодня у MPStats не готовы).
	Date string

	// WindowDays — окно среза [d2−(WindowDays−1), d2] (default 28).
	WindowDays int

	// GroupBy — гранулярность by_date: day|week|month (default week для Ozon:
	// ответ недельный, родной шаг метрики).
	GroupBy string

	// TopItems — сколько топ-товаров ниши сохранять (2 страницы × 500 = 1000
	// по умолчанию; потолок AG-Grid 500 на страницу).
	TopItems int

	// TopKeywords — сколько фраз ниши сохранять (default 1000, кап 5000 =
	// кап ручки /niche/keywords; зеркало WB top_keywords).
	TopKeywords int

	// NicheAllowlist — фокус-набор ниш (niche_id). Пусто = только справочник.
	NicheAllowlist []int64

	// NichesTTLDays — перекачка справочника ниш, если он старше (default 7).
	NichesTTLDays int

	// RefreshNiches — принудительная перекачка справочника даже при свежем
	// по TTL (CLI --refresh-niches).
	RefreshNiches bool

	// MaxCategories — кап фокус-набора C3 по весу Σrevenue связей моста
	// (default 200, как у WB).
	MaxCategories int

	// CategoriesTTLDays — перекачка справочника категорий, если он старше
	// (default 7). У моста категория→ниши TTL НЕТ: срез пишется каждый прогон.
	CategoriesTTLDays int

	// RefreshCategories — принудительная перекачка справочника категорий даже
	// при свежем по TTL (CLI --refresh-categories).
	RefreshCategories bool

	// CategoryAllowlist — дополнительные пути категорий фокуса C3 поверх топа
	// по весу моста. Пути добавляются В КОНЕЦ с Weight=0 и всегда входят в
	// область моста (иначе у категории нет знаменателя доли).
	CategoryAllowlist []string

	// LimitCategories — смоук-кап (CLI --limit-categories): обрезает область
	// моста до первых N путей после сортировки и фокус C3 до первых N.
	// 0 = без капа (обычный прогон); max_categories при этом не меняется.
	LimitCategories int

	// --- Блок D (O5): семантика поиска ---

	// KeywordsMaxWords — глобальный кап слов D1 (default 200; WB 600).
	// Watchlist первым, автотопы — round-robin по нишам.
	KeywordsMaxWords int

	// KeywordSeedTopPerNiche — топ-K слов ниши из свежайшего снапшота
	// /niche/keywords в seed D1 (default 25; WB 3). Отсечка применяется в
	// ОБОИХ seed-путях (память прогона и SQL), иначе объём D1 плавал бы.
	KeywordSeedTopPerNiche int

	// KeywordsWatchlist — целевые слова D1 поверх автотопов (yaml ∪ CLI).
	// Дефолта нет: пусто = только автотопы.
	KeywordsWatchlist []string

	// KeywordFrequencyTTLDays — перекачка слова, если ряд старше (default 7 —
	// родной недельный шаг метрики; TTL по MAX(fetched_at), не по MAX(date)).
	KeywordFrequencyTTLDays int

	// ItemKeywordsTopSKUs — кап фокус-набора D2 по MAX(revenue) последнего
	// снапшота niche_items (default 100; WB 200; эвристика, не метрика).
	ItemKeywordsTopSKUs int

	// ItemKeywordsTTLDays — перекачка SKU, если снапшот старше (default 7;
	// TTL по MAX(updated_at) — маркеру съёмки, не по snapshot_date).
	ItemKeywordsTTLDays int

	// ItemKeywordsSKUAllowlist — доп. SKU поверх топа (в конец, Weight=0).
	// Дефолта нет; CLI --allow-sku ДОБАВЛЯЕТ к списку.
	ItemKeywordsSKUAllowlist []int64

	// RefreshKeywords — принудительная перекачка обеих фаз D мимо TTL
	// (CLI --refresh-keywords; нужен для проверки идемпотентности).
	RefreshKeywords bool

	// Phases — набор фаз прогона (как у WB). Нулевое значение = полный набор.
	Phases PhaseSet

	// OnProgress — колбэк прогресса (nil = без вывода).
	OnProgress func(format string, args ...any)
}

// DownloadResult — итог прогона.
type DownloadResult struct {
	NichesLoaded  int  // строк справочника (0, если не перекачивали)
	NichesFresh   bool // справочник был свеж по TTL
	NichesTotal   int  // total ниш в справочнике (для лога)
	FocusedNiches int  // ниш в фокус-наборе
	BridgeRows    int  // строк моста ниша↔WB
	DailyRows     int  // строк by_date
	ItemRows      int  // строк товаров ниши
	SellerRows    int  // строк продавцов ниши
	KeywordRows   int  // строк поисковых запросов ниши (после top-N и dedup)

	// Категорийный контур O4 (фазы C1–C3).
	CategoryRows       int  // строк справочника категорий (0, если TTL-скип)
	CategoriesFresh    bool // справочник категорий был свеж по TTL
	CategoryNicheRows  int  // строк моста категория→ниши (записанных)
	CategoryDailyRows  int  // строк недельных бакетов (RowsAffected в БД)
	CategorySellerRows int  // строк продавцов категорий (RowsAffected в БД)

	// Блок D O5 (порядок = порядок колонок журнала: между
	// category_seller_rows и errors).
	KeywordWords            int // слов D1 реально перекачано (TTL-скипы не считаются)
	KeywordFreqRows         int // точек ряда записано
	ItemKeywordSkus         int // SKU D2 перекачано
	ItemKeywordRows         int // слов D2 записано
	ItemKeywordPositionRows int // ненулевых позиций в записанных массивах

	// PhasesDisabled — отключённые набором фазы (--phases / mpstats.phases).
	PhasesDisabled []string

	// Errors — число ошибок по нишам (honest FAIL при > 0).
	Errors int

	// ErrMessages — тексты ошибок (первые N) для лога.
	ErrMessages []string

	// snapshotD2/windowD1 — вычисленные даты окна для журнала прогона.
	snapshotD2 string
	windowD1   string
}

// RunLog — строка журнала прогона (mpstats_ozon_runs).
type RunLog struct {
	StartedAt      string
	FinishedAt     string
	SnapshotDate   string
	WindowD1       string
	WindowD2       string
	PhaseSet       string
	PhasesDisabled []string
	NichesLoaded   int
	NichesFresh    bool
	NichesTotal    int
	FocusedNiches  int
	BridgeRows     int
	DailyRows      int
	ItemRows       int
	SellerRows     int
	KeywordRows    int
	// Категорийный контур O4 (порядок = порядок колонок журнала:
	// categories_rows, niche_category_rows, category_daily_rows,
	// category_seller_rows — между keyword_rows и errors).
	CategoryRows       int
	CategoryNicheRows  int
	CategoryDailyRows  int
	CategorySellerRows int
	// Блок D O5 — между category_seller_rows и errors (порядок колонок §3.3).
	KeywordWords            int
	KeywordFreqRows         int
	ItemKeywordSkus         int
	ItemKeywordRows         int
	ItemKeywordPositionRows int
	Errors                  int
	Status                  string // ok | errors | failed (errors = прогон дошёл, но были ошибки ниш)
	Error                   string
}

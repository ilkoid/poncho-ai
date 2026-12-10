// Package mpstatsozon — v2-загрузчик рыночного бенчмарка НИШИ Ozon из внешней
// аналитики MPStats.io (REST-канал analytics/v1/oz, PG-only).
//
// Зеркало WB-контура pkg/mpstats (этапы O1–O3, 09.12): справочник ниш
// (/niche/list), карточка ниши с мостом к нашим WB-предметам (/niche/{id} →
// wb_subjects[].subject_id), дневные/недельные агрегаты ниши (/niche/by_date),
// топ-товаров ниши (/niche/items), топ-200 продавцов (/niche/sellers) и
// поисковые запросы ниши (/niche/keywords) за окно 28д по фокус-набору ниш
// (mpstats.niche_allowlist).
//
// Семантика (пробы 09.12, аналитика-oz.yaml):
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
	Errors         int
	Status         string // ok | errors | failed (errors = прогон дошёл, но были ошибки ниш)
	Error          string
}

package mpstatsozon

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/ilkoid/poncho-ai/pkg/mpstats"
)

// RESTSource — Source поверх mpstats.Client (общий клиент WB-пакета:
// параметризован BaseURL, ретраи/pacing/ErrQuotaExhausted — те же).
//
// Конвенции (спека analytics-oz.yaml + пробы 09.12):
//   - простые параметры (path, d1, d2, groupBy, date) — в query;
//   - AG-Grid-обвязка (startRow/endRow/sortModel) — в JSON-body POST;
//   - fbs НЕ передаётся (решение владельца: на Ozon FBO-данные настоящие);
//   - «сегодня» в d1/d2 не передаём — даты готовит Downloader (d2=вчера).
type RESTSource struct {
	client *mpstats.Client
}

// NewRESTSource создаёт источник поверх готового клиента MPStats.
func NewRESTSource(c *mpstats.Client) *RESTSource { return &RESTSource{client: c} }

// gridBody — AG-Grid-обвязка для списковых ручек.
type gridBody struct {
	StartRow  int         `json:"startRow"`
	EndRow    int         `json:"endRow"`
	SortModel []sortModel `json:"sortModel,omitempty"`
}

type sortModel struct {
	ColID string `json:"colId"`
	Sort  string `json:"sort"`
}

// ListNichesPage выкачивает страницу справочника ниш на дату snapshotDate.
// Ответ — обложка AG-Grid {startRow, endRow, total, data}.
func (s *RESTSource) ListNichesPage(ctx context.Context, snapshotDate string, startRow, endRow int) (NichePage, error) {
	q := url.Values{}
	if snapshotDate != "" {
		q.Set("date", snapshotDate)
	}
	q.Set("type", "json")
	var env struct {
		StartRow int               `json:"startRow"`
		EndRow   int               `json:"endRow"`
		Total    int               `json:"total"`
		Data     []json.RawMessage `json:"data"`
	}
	if err := s.sinplePost(ctx, "/niche/list", q, gridBody{StartRow: startRow, EndRow: endRow}, &env); err != nil {
		return NichePage{}, fmt.Errorf("niche/list: %w", err)
	}
	rows := make([]NicheRow, 0, len(env.Data))
	for _, raw := range env.Data {
		var row NicheRow
		if err := json.Unmarshal(raw, &row); err != nil {
			return NichePage{}, fmt.Errorf("niche/list: decode row: %w", err)
		}
		row.Raw = raw
		rows = append(rows, row)
	}
	return NichePage{Rows: rows, Total: env.Total}, nil
}

// NicheInfo возвращает карточку ниши с мостом к WB-предметам.
func (s *RESTSource) NicheInfo(ctx context.Context, nicheID int64) (NicheInfo, error) {
	var info NicheInfo
	path := "/niche/" + strconv.FormatInt(nicheID, 10)
	if err := s.sinpleGet(ctx, path, url.Values{}, &info); err != nil {
		return NicheInfo{}, fmt.Errorf("niche/%d: %w", nicheID, err)
	}
	return info, nil
}

// NicheByDate возвращает агрегаты ниши за [d1, d2] с гранулярностью groupBy
// (day|week|month; пусто → week). Ответ — плоский массив (без AG-Grid-обёртки).
func (s *RESTSource) NicheByDate(ctx context.Context, nicheID int64, d1, d2, groupBy string) ([]NicheDailyRow, error) {
	if groupBy == "" {
		groupBy = "week"
	}
	q := url.Values{
		"path":    {strconv.FormatInt(nicheID, 10)},
		"groupBy": {groupBy},
		"d1":      {d1},
		"d2":      {d2},
	}
	var wire []json.RawMessage
	if err := s.sinplePost(ctx, "/niche/by_date", q, json.RawMessage(`{}`), &wire); err != nil {
		return nil, fmt.Errorf("niche/by_date %d: %w", nicheID, err)
	}
	out := make([]NicheDailyRow, 0, len(wire))
	for _, raw := range wire {
		var w nicheDailyWire
		if err := json.Unmarshal(raw, &w); err != nil {
			return nil, fmt.Errorf("niche/by_date %d: decode row: %w", nicheID, err)
		}
		row := NicheDailyRow{
			NicheID:          nicheID,
			PeriodDate:       w.Period,
			Balance:          w.Balance,
			BalancePrice:     w.BalancePrice,
			AvgPrice:         w.AvgPrice,
			Items:            w.Items,
			ItemsWithSells:   w.ItemsWithSells,
			Brands:           w.Brands,
			BrandsWithSells:  w.BrandsWithSells,
			Sellers:          w.Sellers,
			SellersWithSells: w.SellersWithSells,
			Sales:            w.Sales,
			SalesEstimated:   w.SalesEstimated,
			Revenue:          w.Revenue,
			RevenueEstimated: w.RevenueEstimated,
			Comments:         w.Comments,
			Rating:           w.Rating,
			AvgSalePrice:     w.AvgSalePrice,
			Raw:              raw,
		}
		out = append(out, row)
	}
	return out, nil
}

// NicheItems выкачивает одну страницу топ-товаров ниши (sortModel revenue desc).
func (s *RESTSource) NicheItems(ctx context.Context, nicheID int64, d1, d2 string, startRow, endRow int) (NicheItemPage, error) {
	q := url.Values{
		"path": {strconv.FormatInt(nicheID, 10)},
		"d1":   {d1},
		"d2":   {d2},
	}
	var env struct {
		StartRow int               `json:"startRow"`
		EndRow   int               `json:"endRow"`
		Total    int               `json:"total"`
		Data     []json.RawMessage `json:"data"`
	}
	body := gridBody{
		StartRow:  startRow,
		EndRow:    endRow,
		SortModel: []sortModel{{ColID: "revenue", Sort: "desc"}},
	}
	if err := s.sinplePost(ctx, "/niche/items", q, body, &env); err != nil {
		return NicheItemPage{}, fmt.Errorf("niche/items %d: %w", nicheID, err)
	}
	rows := make([]NicheItemRow, 0, len(env.Data))
	for _, raw := range env.Data {
		var row NicheItemRow
		if err := json.Unmarshal(raw, &row); err != nil {
			return NicheItemPage{}, fmt.Errorf("niche/items %d: decode row: %w", nicheID, err)
		}
		row.Raw = raw
		if row.NicheID == 0 {
			row.NicheID = nicheID
		}
		rows = append(rows, row)
	}
	return NicheItemPage{Rows: rows, Total: env.Total}, nil
}

// NicheSellers возвращает топ-200 продавцов ниши за [d1, d2] (sortModel
// revenue desc). Ручка сама зажимает выдачу (live при endRow=500 — ровно
// 200 строк, total/пагинации в конверте нет), поэтому окно AG-Grid задаём
// с запасом (PageSizeMax) и делаем ровно один запрос. summary (агрегат
// топ-200: 4 графика) сознательно не декодируем и не храним; graph_*
// продавцов остаются в Raw.
func (s *RESTSource) NicheSellers(ctx context.Context, nicheID int64, d1, d2 string) ([]NicheSellerRow, error) {
	q := url.Values{
		"path": {strconv.FormatInt(nicheID, 10)},
		"d1":   {d1},
		"d2":   {d2},
	}
	body := gridBody{
		StartRow:  0,
		EndRow:    PageSizeMax,
		SortModel: []sortModel{{ColID: "revenue", Sort: "desc"}},
	}
	var env struct {
		Data []json.RawMessage `json:"data"`
	}
	if err := s.sinplePost(ctx, "/niche/sellers", q, body, &env); err != nil {
		return nil, fmt.Errorf("niche/sellers %d: %w", nicheID, err)
	}
	rows := make([]NicheSellerRow, 0, len(env.Data))
	for _, raw := range env.Data {
		var row NicheSellerRow
		if err := json.Unmarshal(raw, &row); err != nil {
			return nil, fmt.Errorf("niche/sellers %d: decode row: %w", nicheID, err)
		}
		if !row.SellerIDPresent || row.SellerID < 0 {
			return nil, fmt.Errorf("niche/sellers %d: строка без id (position=%d) — контракт ручки изменился",
				nicheID, row.Position.Int64())
		}
		row.NicheID = nicheID
		row.SnapshotDate = d2
		rows = append(rows, row)
	}
	return rows, nil
}

// NicheKeywords — поисковые запросы ниши за [d1, d2] (POST /niche/keywords).
// Ответ — объект {queries, words}: queries до капа 5000 (live: ровно 5000 на
// больших нишах), sorted count desc;
// words не декодируем (производная морфология, 78% декодированного объёма).
// Тело {} — как в пробах 09.12 (nil-body на этой ручке не проверялся);
// fbs/currency/currency_rate/filters не передаём (решение владельца).
func (s *RESTSource) NicheKeywords(ctx context.Context, nicheID int64, d1, d2 string) ([]NicheKeywordRow, error) {
	q := url.Values{
		"path": {strconv.FormatInt(nicheID, 10)},
		"d1":   {d1},
		"d2":   {d2},
	}
	var resp struct {
		Queries *[]NicheKeywordRow `json:"queries"`
	}
	if err := s.sinplePost(ctx, "/niche/keywords", q, json.RawMessage(`{}`), &resp); err != nil {
		return nil, fmt.Errorf("niche/keywords %d: %w", nicheID, err)
	}
	// Указатель различает [] (пустая выдача — валидна) и null/отсутствие ключа
	// (контрактный дрейф: ручка всегда отдаёт массив) — не молчаливые 0 строк.
	if resp.Queries == nil {
		return nil, fmt.Errorf("niche/keywords %d: ответ без queries — контракт ручки изменился", nicheID)
	}
	for i := range *resp.Queries {
		(*resp.Queries)[i].NicheID = nicheID
		(*resp.Queries)[i].SnapshotDate = d2
		(*resp.Queries)[i].PeriodStart = d1
		(*resp.Queries)[i].PeriodEnd = d2
	}
	return *resp.Queries, nil
}

// CategorySellersCap — кап ручки /category/sellers: ровно 200 строк при любом
// теле (проба 10.12: тело {} вернуло ровно 200; total/startRow/endRow в
// конверте НЕТ). Единственный кап контура: 201..500 строк не проходят Source
// и не отбрасываются молча Downloader'ом.
const CategorySellersCap = 200

// CategoryGroupByWeek — гранулярность /category/by_date для категорийного
// контура (связывающее решение O4): week + механизм coverage_days/window_*. WB
// для той же ручки использует day; смена значения здесь меняет семантику
// накопленных бакетов — только отдельным решением.
const CategoryGroupByWeek = "week"

// NormalizeCategoryPath нормализует путь категории: TrimSpace каждого сегмента,
// склейка «/», схлопывание пустых сегментов. Нужна из-за дрейфа: /niche/list
// отдаёт «Одежда / Женская одежда / …», /category/list — «Одежда/Женская
// одежда/…» (без нормализации совпадают 3 пути из 4377, проба 10.12). Регистр
// не меняется: сравнение без регистра — там, где это нужно (дедуп).
func NormalizeCategoryPath(p string) string {
	parts := strings.Split(p, "/")
	out := make([]string, 0, len(parts))
	for _, s := range parts {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		out = append(out, s)
	}
	return strings.Join(out, "/")
}

// CategoryList выкачивает плоский справочник категорий Ozon (POST
// /category/list). Параметров нет (fbs/currency/date не передаём — связывающее
// решение O4: d1/d2 ручка не принимает, окно метрик внутреннее). Ответ —
// плоский массив; null/отсутствие — контрактный дрейф (не молчаливые 0 строк).
func (s *RESTSource) CategoryList(ctx context.Context) ([]CategoryRow, error) {
	var wire *[]json.RawMessage
	if err := s.sinplePost(ctx, "/category/list", url.Values{}, json.RawMessage(`{}`), &wire); err != nil {
		return nil, fmt.Errorf("category/list: %w", err)
	}
	if wire == nil {
		return nil, fmt.Errorf("category/list: ответ не массив — контракт ручки изменился")
	}
	out := make([]CategoryRow, 0, len(*wire))
	for _, raw := range *wire {
		var row CategoryRow
		if err := json.Unmarshal(raw, &row); err != nil {
			return nil, fmt.Errorf("category/list: decode row: %w", err)
		}
		out = append(out, row)
	}
	return out, nil
}

// CategoryNiches возвращает полный набор ниш категории path с долями вклада за
// [d1, d2] (POST /category/niches, плоский массив). path нормализуется; пустой
// — ошибка до HTTP. Каждой строке Source заполняет CategoryPath, SnapshotDate
// (= d2 — область замены снапшота в репозитории) и PeriodStart/PeriodEnd; Rank
// назначает Downloader после локальной сортировки. Строка без id (id <= 0) —
// контрактный дрейф: ошибка, а не молчаливая запись.
func (s *RESTSource) CategoryNiches(ctx context.Context, path, d1, d2 string) ([]CategoryNicheRow, error) {
	path = NormalizeCategoryPath(path)
	if path == "" {
		return nil, fmt.Errorf("category/niches: пустой path")
	}
	q := url.Values{
		"path": {path},
		"d1":   {d1},
		"d2":   {d2},
	}
	var wire []json.RawMessage
	if err := s.sinplePost(ctx, "/category/niches", q, json.RawMessage(`{}`), &wire); err != nil {
		return nil, fmt.Errorf("category/niches %s: %w", path, err)
	}
	if wire == nil {
		return nil, fmt.Errorf("category/niches %s: ответ не массив — контракт ручки изменился", path)
	}
	out := make([]CategoryNicheRow, 0, len(wire))
	for _, raw := range wire {
		var row CategoryNicheRow
		if err := json.Unmarshal(raw, &row); err != nil {
			return nil, fmt.Errorf("category/niches %s: decode row: %w", path, err)
		}
		if row.NicheID <= 0 {
			return nil, fmt.Errorf("category/niches %s: строка без id (name=%q) — контракт ручки изменился",
				path, row.Name)
		}
		row.CategoryPath = path
		row.SnapshotDate = d2
		row.PeriodStart, row.PeriodEnd = d1, d2
		out = append(out, row)
	}
	return out, nil
}

// CategoryByDate возвращает недельные бакеты категории path за [d1, d2]
// (POST /category/by_date, groupBy — только CategoryGroupByWeek; иное значение
// — ошибка, а не молчаливая подмена). Source САМ заполняет CategoryPath,
// WindowD1/WindowD2 и CoverageDays = |[period, period+6] ∩ [d1,d2]| — ключи
// строк обязаны быть заполнены до записи (пустые репозиторий пропустит);
// неразобранный period — контрактный дрейф (ошибка, не пустой ключ).
func (s *RESTSource) CategoryByDate(ctx context.Context, path, d1, d2, groupBy string) ([]CategoryDailyRow, error) {
	path = NormalizeCategoryPath(path)
	if path == "" {
		return nil, fmt.Errorf("category/by_date: пустой path")
	}
	if groupBy != CategoryGroupByWeek {
		return nil, fmt.Errorf("category/by_date %s: groupBy=%q — категорийный контур поддерживает только %q (связывающее решение O4)",
			path, groupBy, CategoryGroupByWeek)
	}
	q := url.Values{
		"path":    {path},
		"groupBy": {groupBy},
		"d1":      {d1},
		"d2":      {d2},
	}
	var wire []json.RawMessage
	if err := s.sinplePost(ctx, "/category/by_date", q, json.RawMessage(`{}`), &wire); err != nil {
		return nil, fmt.Errorf("category/by_date %s: %w", path, err)
	}
	if wire == nil {
		return nil, fmt.Errorf("category/by_date %s: ответ не массив — контракт ручки изменился", path)
	}
	out := make([]CategoryDailyRow, 0, len(wire))
	for _, raw := range wire {
		var row CategoryDailyRow
		if err := json.Unmarshal(raw, &row); err != nil {
			return nil, fmt.Errorf("category/by_date %s: decode row: %w", path, err)
		}
		coverage, err := categoryCoverageDays(row.PeriodDate, d1, d2)
		if err != nil {
			return nil, fmt.Errorf("category/by_date %s: %w", path, err)
		}
		row.CategoryPath = path
		row.WindowD1, row.WindowD2 = d1, d2
		row.CoverageDays = coverage
		out = append(out, row)
	}
	return out, nil
}

// categoryCoverageDays — число дней пересечения [period, period+6] (недельный
// бакет) с окном [d1, d2] (включительно). Единственное место расчёта
// покрытия: Downloader значения не пересчитывает. Формула пиннится тестом;
// неразобранная дата — ошибка (пустой ключ молча пропал бы на записи).
func categoryCoverageDays(period, d1, d2 string) (int, error) {
	p, err := time.Parse("2006-01-02", period)
	if err != nil {
		return 0, fmt.Errorf("период %q не разобран (YYYY-MM-DD): %w", period, err)
	}
	w1, err := time.Parse("2006-01-02", d1)
	if err != nil {
		return 0, fmt.Errorf("d1 %q не разобран: %w", d1, err)
	}
	w2, err := time.Parse("2006-01-02", d2)
	if err != nil {
		return 0, fmt.Errorf("d2 %q не разобран: %w", d2, err)
	}
	start, end := p, p.AddDate(0, 0, 6) // week: [period, period+6]
	if start.Before(w1) {
		start = w1
	}
	if end.After(w2) {
		end = w2
	}
	days := int(end.Sub(start).Hours()/24) + 1
	if days < 0 {
		return 0, nil
	}
	return days, nil
}

// CategorySellers возвращает топ-200 продавцов категории path за [d1, d2]
// (POST /category/sellers, тело {}). Конверт {data, summary}; summary (4
// граф-серии агрегата топ-200) не декодируется и не хранится. data == nil —
// контрактный дрейф; > CategorySellersCap строк — ошибка сразу здесь (иначе
// 201..500 строк прошли бы Source и молча отбросились Downloader'ом); строка
// без id — ошибка. Source заполняет CategoryPath и SnapshotDate = d2.
func (s *RESTSource) CategorySellers(ctx context.Context, path, d1, d2 string) ([]CategorySellerRow, error) {
	path = NormalizeCategoryPath(path)
	if path == "" {
		return nil, fmt.Errorf("category/sellers: пустой path")
	}
	q := url.Values{
		"path": {path},
		"d1":   {d1},
		"d2":   {d2},
	}
	var env struct {
		Data *[]json.RawMessage `json:"data"`
	}
	if err := s.sinplePost(ctx, "/category/sellers", q, json.RawMessage(`{}`), &env); err != nil {
		return nil, fmt.Errorf("category/sellers %s: %w", path, err)
	}
	if env.Data == nil {
		return nil, fmt.Errorf("category/sellers %s: ответ без data — контракт ручки изменился", path)
	}
	if len(*env.Data) > CategorySellersCap {
		return nil, fmt.Errorf("category/sellers %s: %d строк при капе %d — контракт ручки изменился",
			path, len(*env.Data), CategorySellersCap)
	}
	out := make([]CategorySellerRow, 0, len(*env.Data))
	for _, raw := range *env.Data {
		var row CategorySellerRow
		if err := json.Unmarshal(raw, &row); err != nil {
			return nil, fmt.Errorf("category/sellers %s: decode row: %w", path, err)
		}
		if !row.SellerIDPresent || row.SellerID < 0 {
			return nil, fmt.Errorf("category/sellers %s: строка без id (position=%d) — контракт ручки изменился",
				path, row.Position.Int64())
		}
		row.CategoryPath = path
		row.SnapshotDate = d2
		out = append(out, row)
	}
	return out, nil
}

// sinplePost — POST с телом любого типа через клиент MPStats.
func (s *RESTSource) sinplePost(ctx context.Context, path string, q url.Values, body any, out any) error {
	return s.client.PostJSON(ctx, path, q, body, out)
}

// sinpleGet — GET через клиент MPStats.
func (s *RESTSource) sinpleGet(ctx context.Context, path string, q url.Values, out any) error {
	return s.client.GetJSON(ctx, path, q, out)
}

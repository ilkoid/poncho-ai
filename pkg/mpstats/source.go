package mpstats

import (
	"context"
	"fmt"
	"net/url"
	"sort"
	"strconv"
)

// RESTSource — Source поверх Client (реальный API MPStats).
//
// Конвенции (живые пробы 04.12 + спека analytics-wb.yaml):
//   - простые параметры (path, d1, d2, fbs, groupBy) — в query;
//   - AG-Grid-обвязка (startRow/endRow/sortModel) — в JSON-body POST;
//   - fbs=1 всегда (fbs=0 на WB врёт: FBO-остатки скрыты с августа 2026);
//   - «сегодня» в d1/d2 не передаём — даты готовит Downloader (d2=вчера).
type RESTSource struct {
	client *Client
}

// NewRESTSource создаёт источник поверх готового клиента.
func NewRESTSource(c *Client) *RESTSource { return &RESTSource{client: c} }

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

// ListSubjectsPage выкачивает страницу справочника предметов.
func (s *RESTSource) ListSubjectsPage(ctx context.Context, startRow, endRow int) (Page, error) {
	q := url.Values{"fbs": {"1"}}
	var env struct {
		StartRow int          `json:"startRow"`
		EndRow   int          `json:"endRow"`
		Total    int          `json:"total"`
		Data     []SubjectRow `json:"data"`
	}
	if err := s.client.postJSON(ctx, "/subject/list", q, gridBody{StartRow: startRow, EndRow: endRow}, &env); err != nil {
		return Page{}, fmt.Errorf("subject/list: %w", err)
	}
	return Page{Rows: env.Data, Total: env.Total}, nil
}

// SubjectByDate возвращает дневные строки предмета за [d1, d2] (groupBy=day).
// Ответ — плоский массив (без AG-Grid-обёртки), свежий день сверху.
func (s *RESTSource) SubjectByDate(ctx context.Context, subjectID int64, d1, d2 string) ([]DailyRow, error) {
	q := url.Values{
		"path":    {strconv.FormatInt(subjectID, 10)},
		"groupBy": {"day"},
		"d1":      {d1},
		"d2":      {d2},
		"fbs":     {"1"},
	}
	var rows []DailyRow
	if err := s.client.postJSON(ctx, "/subject/by_date", q, nil, &rows); err != nil {
		return nil, fmt.Errorf("subject/by_date id=%d: %w", subjectID, err)
	}
	for i := range rows {
		rows[i].SubjectID = subjectID
	}
	return rows, nil
}

// SubjectItems возвращает топ-товаров предмета за [d1, d2]
// (sortModel revenue desc; limit ≤ 500 — потолок окна AG-Grid).
func (s *RESTSource) SubjectItems(ctx context.Context, subjectID int64, d1, d2 string, limit int) (ItemPage, error) {
	if limit <= 0 || limit > PageSizeMax {
		limit = PageSizeMax
	}
	q := url.Values{
		"path": {strconv.FormatInt(subjectID, 10)},
		"d1":   {d1},
		"d2":   {d2},
		"fbs":  {"1"},
	}
	body := gridBody{
		StartRow:  0,
		EndRow:    limit,
		SortModel: []sortModel{{ColID: "revenue", Sort: "desc"}},
	}
	var env struct {
		StartRow int       `json:"startRow"`
		EndRow   int       `json:"endRow"`
		Total    int       `json:"total"`
		Data     []ItemRow `json:"data"`
	}
	if err := s.client.postJSON(ctx, "/subject/items", q, body, &env); err != nil {
		return ItemPage{}, fmt.Errorf("subject/items id=%d: %w", subjectID, err)
	}
	rows := env.Data
	for i := range rows {
		rows[i].SubjectID = subjectID
		rows[i].SnapshotDate = d2
		rows[i].PeriodStart = d1
		rows[i].PeriodEnd = d2
	}
	return ItemPage{Rows: rows, Total: env.Total}, nil
}

// SubjectSellers возвращает топ-продавцов предмета за [d1, d2]
// (sortModel revenue desc). Ручка сама зажимает выдачу на топ-200 (total=200,
// пагинация игнорируется — kb/46), поэтому окно AG-Grid задаём с запасом
// (PageSizeMax) и делаем ровно один запрос. summary (тоталы предмета, дубль
// by_date) не декодируем; graph_* продавцов остаются в Raw.
func (s *RESTSource) SubjectSellers(ctx context.Context, subjectID int64, d1, d2 string) ([]SellerRow, error) {
	q := url.Values{
		"path": {strconv.FormatInt(subjectID, 10)},
		"d1":   {d1},
		"d2":   {d2},
		"fbs":  {"1"},
	}
	body := gridBody{
		StartRow:  0,
		EndRow:    PageSizeMax,
		SortModel: []sortModel{{ColID: "revenue", Sort: "desc"}},
	}
	var env struct {
		StartRow int         `json:"startRow"`
		EndRow   int         `json:"endRow"`
		Total    int         `json:"total"`
		Data     []SellerRow `json:"data"`
	}
	if err := s.client.postJSON(ctx, "/subject/sellers", q, body, &env); err != nil {
		return nil, fmt.Errorf("subject/sellers id=%d: %w", subjectID, err)
	}
	for i := range env.Data {
		env.Data[i].SubjectID = subjectID
		env.Data[i].SnapshotDate = d2
		env.Data[i].PeriodStart = d1
		env.Data[i].PeriodEnd = d2
	}
	return env.Data, nil
}

// SubjectKeywords возвращает поисковые запросы предмета за [d1, d2]
// (POST /subject/keywords). Ответ — сырой список queries[] БЕЗ AG-Grid
// конверта; body, пагинация и sortModel ручкой игнорируются (пробы 04.12:
// три вариации body дали побайтно идентичные ответы), поэтому тело — nil.
// Кап ручки — ровно KeywordsCap=5000 queries (total не возвращается),
// порядок выдачи НЕ частотный — блоки кластеров повторяются; топ по count
// выбирает Downloader локально. d1 влияет только на items_count, остальные
// метрики — внутреннее окно MPStats на d2 (kb/47). words[] (производная
// морфологическая кластеризация, ~75% объёма ответа) не декодируем.
func (s *RESTSource) SubjectKeywords(ctx context.Context, subjectID int64, d1, d2 string) ([]KeywordRow, error) {
	q := url.Values{
		"path": {strconv.FormatInt(subjectID, 10)},
		"d1":   {d1},
		"d2":   {d2},
		"fbs":  {"1"},
	}
	var resp struct {
		Queries []KeywordRow `json:"queries"`
	}
	if err := s.client.postJSON(ctx, "/subject/keywords", q, nil, &resp); err != nil {
		return nil, fmt.Errorf("subject/keywords id=%d: %w", subjectID, err)
	}
	for i := range resp.Queries {
		resp.Queries[i].SubjectID = subjectID
		resp.Queries[i].SnapshotDate = d2
		resp.Queries[i].PeriodStart = d1
		resp.Queries[i].PeriodEnd = d2
	}
	return resp.Queries, nil
}

// CategoryList возвращает справочник ВСЕХ категорий WB одним запросом
// (POST /category/list). Ответ — плоский список, отсортированный по выручке;
// body/gridBody ручкой игнорируется (пробы 05.12: R1==R2 побайтно) —
// пагинации нет. include_promo=0 явно (акционные категории — шум для
// рыночного сравнения; мост промо-сегментов не содержит — план P4).
// Метрики — внутреннее окно MPStats на дату вызова: параметры
// date/currency/currency_rate осознанно не передаём (семантика date не
// документирована, currency = RUB по умолчанию — V1 аудита kb/48).
// Кириллица и слэши пути — в теле ответа, URL-кодирование не требуется.
func (s *RESTSource) CategoryList(ctx context.Context, snapshotDate string) ([]CategoryRow, error) {
	q := url.Values{
		"fbs":           {"1"},
		"include_promo": {"0"},
	}
	var rows []CategoryRow
	if err := s.client.postJSON(ctx, "/category/list", q, struct{}{}, &rows); err != nil {
		return nil, fmt.Errorf("category/list: %w", err)
	}
	for i := range rows {
		rows[i].SnapshotDate = snapshotDate
	}
	return rows, nil
}

// SubjectCategories возвращает ПОЛНЫЙ список категорий предмета за [d1, d2]
// (POST /subject/categories). path — ЦЕЛОЧИСЛЕННЫЙ id предмета (не имя!);
// конверт плоский (без AG-Grid), body игнорируется — шлём пустой объект.
// Порядок выдачи по живым пробам совпадает с revenue desc, но документации
// нет — ранжирование делает Downloader локальной пересортировкой (Rank).
func (s *RESTSource) SubjectCategories(ctx context.Context, subjectID int64, d1, d2 string) ([]SubjectCategoryRow, error) {
	q := url.Values{
		"path": {strconv.FormatInt(subjectID, 10)},
		"d1":   {d1},
		"d2":   {d2},
		"fbs":  {"1"},
	}
	var rows []SubjectCategoryRow
	if err := s.client.postJSON(ctx, "/subject/categories", q, struct{}{}, &rows); err != nil {
		return nil, fmt.Errorf("subject/categories id=%d: %w", subjectID, err)
	}
	for i := range rows {
		rows[i].SubjectID = subjectID
		rows[i].SnapshotDate = d2
		rows[i].PeriodStart = d1
		rows[i].PeriodEnd = d2
	}
	return rows, nil
}

// CategoryByDate возвращает дневные тоталы категории за [d1, d2]
// (POST /category/by_date, groupBy=day). Клон SubjectByDate: ответ — плоский
// массив (без AG-Grid-обёртки), nil-body. path — строка-путь категории:
// кириллица и слэши уходят через url.Values (Encode → %2F, percent-encoding).
func (s *RESTSource) CategoryByDate(ctx context.Context, path, d1, d2 string) ([]CategoryDailyRow, error) {
	q := url.Values{
		"path":    {path},
		"groupBy": {"day"},
		"d1":      {d1},
		"d2":      {d2},
		"fbs":     {"1"},
	}
	var rows []CategoryDailyRow
	if err := s.client.postJSON(ctx, "/category/by_date", q, nil, &rows); err != nil {
		return nil, fmt.Errorf("category/by_date path=%s: %w", path, err)
	}
	for i := range rows {
		rows[i].CategoryPath = path
	}
	return rows, nil
}

// CategorySellers возвращает топ-продавцов категории за [d1, d2]
// (POST /category/sellers). Клон SubjectSellers: ручка сама зажимает выдачу
// на топ-200 (total=200 у крупных категорий, у малых — фактическое число
// продавцов; пагинация игнорируется — kb/48), поэтому окно AG-Grid задаём с
// запасом (PageSizeMax) и делаем ровно один запрос. summary (графики
// категории, дубль by_date) не декодируем; graph_* продавцов остаются в Raw.
func (s *RESTSource) CategorySellers(ctx context.Context, path, d1, d2 string) ([]CategorySellerRow, error) {
	q := url.Values{
		"path": {path},
		"d1":   {d1},
		"d2":   {d2},
		"fbs":  {"1"},
	}
	body := gridBody{
		StartRow:  0,
		EndRow:    PageSizeMax,
		SortModel: []sortModel{{ColID: "revenue", Sort: "desc"}},
	}
	var env struct {
		StartRow int                 `json:"startRow"`
		EndRow   int                 `json:"endRow"`
		Total    int                 `json:"total"`
		Data     []CategorySellerRow `json:"data"`
	}
	if err := s.client.postJSON(ctx, "/category/sellers", q, body, &env); err != nil {
		return nil, fmt.Errorf("category/sellers path=%s: %w", path, err)
	}
	for i := range env.Data {
		env.Data[i].CategoryPath = path
		env.Data[i].SnapshotDate = d2
		env.Data[i].PeriodStart = d1
		env.Data[i].PeriodEnd = d2
	}
	return env.Data, nil
}

// KeywordFrequency возвращает ряд частотности слова (фаза D1, план P5 §2):
// GET /keywords/frequency?keyword=<слово>. Ручка БЕЗ d1/d2 и AG-Grid — отдаёт
// полную историю слова плоским массивом [{date, frequency}] (217+ точек с
// 09.2022, недельный шаг, свежая точка = вчера; проба 08.12). Кириллица и
// пробелы слова кодируются url.Values.Encode (percent-encoding, R6).
func (s *RESTSource) KeywordFrequency(ctx context.Context, keyword string) ([]KeywordFrequencyRow, error) {
	q := url.Values{"keyword": {keyword}}
	var rows []KeywordFrequencyRow
	if err := s.client.getJSON(ctx, "/keywords/frequency", q, &rows); err != nil {
		return nil, fmt.Errorf("keywords/frequency %q: %w", keyword, err)
	}
	for i := range rows {
		rows[i].Keyword = keyword
	}
	return rows, nil
}

// ItemKeywords выкачивает ОДНУ страницу слов SKU за [d1, d2] (фаза D2, план
// P5 §3): POST /items/{nmId}/keywords с query {fbs=1, d1, d2} и body
// {startRow, endRow, sortModel:[{colId:"count", sort:"desc"}]} единым
// AG-Grid-блоком (sortModel в query даёт 422; пагинация в body подтверждена
// пробой probe-sort3 08.12 — kb/54 N5). Окно ≤ PageSizeMax (422 «разница
// endRow-startRow > 500»); echo зажимает endRow к total. Ответ:
// {startRow, endRow, total, data:{dates{}, words[]}} — dates (SKU-поток за
// окно) повторяется на каждой странице, Downloader сохраняет его только с
// последней. WordsTotal/PagesFetched слов заполняет Downloader (фиксация
// скоупа), здесь — служебные поля строк (NmID, SnapshotDate=d2).
func (s *RESTSource) ItemKeywords(ctx context.Context, nmID int64, d1, d2 string, startRow, endRow int) (ItemKeywordsPage, error) {
	q := url.Values{
		"d1":  {d1},
		"d2":  {d2},
		"fbs": {"1"},
	}
	body := gridBody{
		StartRow:  startRow,
		EndRow:    endRow,
		SortModel: []sortModel{{ColID: "count", Sort: "desc"}},
	}
	var env struct {
		StartRow int `json:"startRow"`
		EndRow   int `json:"endRow"`
		Total    int `json:"total"`
		Data     struct {
			Dates map[string]ItemVisibilityRow `json:"dates"`
			Words []ItemKeywordRow             `json:"words"`
		} `json:"data"`
	}
	if err := s.client.postJSON(ctx, "/items/"+strconv.FormatInt(nmID, 10)+"/keywords", q, body, &env); err != nil {
		return ItemKeywordsPage{}, fmt.Errorf("items/%d/keywords: %w", nmID, err)
	}
	page := ItemKeywordsPage{Total: env.Total}
	for i := range env.Data.Words {
		w := &env.Data.Words[i]
		w.NmID = nmID
		w.SnapshotDate = d2
	}
	page.Words = env.Data.Words
	// dates — map «YYYY-MM-DD → точка»; разворачиваем в срез с датой-полем
	// (детерминизм: сортировка по дате).
	for date, v := range env.Data.Dates {
		row := v
		row.NmID = nmID
		row.Date = date
		page.Dates = append(page.Dates, row)
	}
	sort.Slice(page.Dates, func(i, j int) bool { return page.Dates[i].Date < page.Dates[j].Date })
	return page, nil
}

package mpstatsozon

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
)

// DiscardWriter — реализация Writer для --mock: ничего не пишет, считает
// строки. Позволяет прогнать весь цикл Downloader без API и без БД.
type DiscardWriter struct {
	Niches        int
	NicheSubjects int
	NicheDaily    int
	NicheItems    int
	NicheSellers  int
	NicheKeywords int
	Runs          int

	// Категорийный контур O4.
	Categories      int
	CategoryNiches  int
	CategoryDaily   int
	CategorySellers int

	// Блок D O5 — имена = полям RunLog.
	KeywordWords            int
	KeywordFreqRows         int
	ItemKeywordSkus         int
	ItemKeywordRows         int
	ItemKeywordPositionRows int
}

var _ Writer = (*DiscardWriter)(nil)

// NewDiscardWriter создаёт no-op писатель.
func NewDiscardWriter() *DiscardWriter { return &DiscardWriter{} }

// SaveNiches — no-op.
func (w *DiscardWriter) SaveNiches(_ context.Context, rows []NicheRow) (int, error) {
	w.Niches += len(rows)
	return len(rows), nil
}

// SaveNicheSubjects — no-op.
func (w *DiscardWriter) SaveNicheSubjects(_ context.Context, rows []NicheSubjectRow) (int, error) {
	w.NicheSubjects += len(rows)
	return len(rows), nil
}

// SaveNicheDaily — no-op.
func (w *DiscardWriter) SaveNicheDaily(_ context.Context, rows []NicheDailyRow) (int, error) {
	w.NicheDaily += len(rows)
	return len(rows), nil
}

// SaveNicheItems — no-op.
func (w *DiscardWriter) SaveNicheItems(_ context.Context, rows []NicheItemRow) (int, error) {
	w.NicheItems += len(rows)
	return len(rows), nil
}

// SaveNicheSellers — no-op.
func (w *DiscardWriter) SaveNicheSellers(_ context.Context, rows []NicheSellerRow) (int, error) {
	w.NicheSellers += len(rows)
	return len(rows), nil
}

// SaveNicheKeywords — no-op (snapshot replace без БД не эмулируется).
func (w *DiscardWriter) SaveNicheKeywords(_ context.Context, _ int64, _ string, rows []NicheKeywordRow) (int, error) {
	w.NicheKeywords += len(rows)
	return len(rows), nil
}

// SaveRun — no-op.
func (w *DiscardWriter) SaveRun(_ context.Context, _ RunLog) error {
	w.Runs++
	return nil
}

// NichesFreshSince — no-op: mock-справочник всегда считается несвежим
// (TTL-гард не перекачки не включает).
func (w *DiscardWriter) NichesFreshSince(_ context.Context, _ time.Time) (bool, error) {
	return false, nil
}

// ============================================================================
// Категорийный контур O4 (фазы C1–C3) — no-op счётчики.
// ============================================================================

// SaveCategories — no-op.
func (w *DiscardWriter) SaveCategories(_ context.Context, rows []CategoryRow) (int, error) {
	w.Categories += len(rows)
	return len(rows), nil
}

// CategoriesFreshSince — no-op: mock-справочник всегда несвеж (перекачивается).
func (w *DiscardWriter) CategoriesFreshSince(_ context.Context, _ time.Time) (bool, error) {
	return false, nil
}

// CountCategories — no-op: shrink-гард в mock не срабатывает.
func (w *DiscardWriter) CountCategories(_ context.Context) (int, error) { return 0, nil }

// LoadCategoryPaths — no-op: словарь пуст.
func (w *DiscardWriter) LoadCategoryPaths(_ context.Context) ([]string, error) {
	return nil, nil
}

// LoadNichePaths — no-op: путь ниши в mock приходит из справочника ниш прогона.
func (w *DiscardWriter) LoadNichePaths(_ context.Context, ids []int64) (map[int64]string, error) {
	out := make(map[int64]string, len(ids))
	for _, id := range ids {
		out[id] = ""
	}
	return out, nil
}

// LoadFocusCategories — no-op: фокус C3 в mock строится из памяти прогона.
func (w *DiscardWriter) LoadFocusCategories(_ context.Context, _ int) ([]CategoryFocus, error) {
	return nil, nil
}

// SaveCategoryNiches — no-op (снапшот replace без БД не эмулируется).
func (w *DiscardWriter) SaveCategoryNiches(_ context.Context, _, _ string, rows []CategoryNicheRow) (int, error) {
	w.CategoryNiches += len(rows)
	return len(rows), nil
}

// SaveCategoryDaily — no-op.
func (w *DiscardWriter) SaveCategoryDaily(_ context.Context, rows []CategoryDailyRow) (int, error) {
	w.CategoryDaily += len(rows)
	return len(rows), nil
}

// SaveCategorySellers — no-op (снапшот replace без БД не эмулируется).
func (w *DiscardWriter) SaveCategorySellers(_ context.Context, rows []CategorySellerRow) (int, error) {
	w.CategorySellers += len(rows)
	return len(rows), nil
}

// ============================================================================
// Блок D O5 (фазы D1/D2) — no-op счётчики и контракт TTL «всегда протухший».
// ============================================================================

// SaveKeywordFrequency — no-op: слово считается перекачанным, точки — записанными.
func (w *DiscardWriter) SaveKeywordFrequency(_ context.Context, _ string, rows []KeywordFrequencyRow) (int, error) {
	w.KeywordWords++
	w.KeywordFreqRows += len(rows)
	return len(rows), nil
}

// KeywordFrequencyStaleSince — обязательный контракт mock: «всегда протухший»
// (весь входной список). Без него mock-прогон скипнул бы D1 по TTL и счётчики
// остались бы нулями (парный контракт к NichesFreshSince=false).
func (w *DiscardWriter) KeywordFrequencyStaleSince(_ context.Context, words []string, _ time.Time) ([]string, error) {
	return append([]string(nil), words...), nil
}

// LoadFrequencySeed — no-op: seed D1 в mock строится из памяти прогона.
func (w *DiscardWriter) LoadFrequencySeed(_ context.Context, _ []int64, _ int) ([]NicheWordSeed, error) {
	return nil, nil
}

// SaveItemKeywords — no-op: SKU и строки слов считаются; позиции — по NonNil.
func (w *DiscardWriter) SaveItemKeywords(_ context.Context, _ int64, _ string, rows []ItemKeywordRow) (int, error) {
	w.ItemKeywordSkus++
	w.ItemKeywordRows += len(rows)
	for i := range rows {
		w.ItemKeywordPositionRows += rows[i].Positions.NonNil()
	}
	return len(rows), nil
}

// ItemKeywordsStaleSince — «всегда протухший»: весь входной список ID
// (иначе mock/dry-run скипнул бы D2 по TTL).
func (w *DiscardWriter) ItemKeywordsStaleSince(_ context.Context, nmIDs []int64, _ time.Time) ([]int64, error) {
	return append([]int64(nil), nmIDs...), nil
}

// LoadFocusSKUs — no-op: фокус D2 в mock строится из памяти прогона.
func (w *DiscardWriter) LoadFocusSKUs(_ context.Context, _ []int64, _ int) ([]SkuFocus, error) {
	return nil, nil
}

// MockSource — детерминированный источник для --mock и тестов.
type MockSource struct {
	NichesTotal      int
	NicheRows        []NicheRow
	Info             map[int64]NicheInfo
	DailyRows        int // строк by_date на нишу
	ItemsPerPage     int // товаров на страницу items
	SellersPerNiche  int // продавцов на нишу в mock-выдаче
	KeywordsPerNiche int // фраз на нишу в mock-выдаче (дефолт в NewMockSource)

	// Категорийный контур O4: 8 путей справочника (7 предков/листьев
	// mock-ниш + 1 служебный соседний), 3 связи моста на путь, 4 недельных
	// бакета (последний с coverage_days<7), 3 продавца на категорию.
	CategoryRows         []CategoryRow
	CategoryDailyBuckets int
	CategorySellersRows  int
}

var _ Source = (*MockSource)(nil)

// NewMockSource создаёт mock-источник с двумя нишами и мостом к WB.
func NewMockSource() *MockSource {
	raw := func(v any) json.RawMessage {
		b, _ := json.Marshal(v)
		return b
	}
	// Справочник категорий: 7 путей предков/листьев mock-ниш (7530/7545) +
	// 1 служебный соседний путь — ровно та область, которую строит C2.
	categoryPaths := []string{
		"Одежда",
		"Одежда/Женская одежда",
		"Одежда/Женская одежда/Верхняя одежда женская",
		"Одежда/Женская одежда/Верхняя одежда женская/Куртки и пуховики женские",
		"Одежда/Мужская одежда",
		"Одежда/Мужская одежда/Верхняя одежда мужская",
		"Одежда/Мужская одежда/Верхняя одежда мужская/Куртки и пуховики мужские",
		"Одежда/Брюки", // служебный соседний путь: в мост не входит
	}
	categoryRows := make([]CategoryRow, 0, len(categoryPaths))
	for i, p := range categoryPaths {
		categoryRows = append(categoryRows, CategoryRow{
			Path:    p,
			Revenue: NumOf(float64(1000000000 - i*1000000)),
			Sales:   NumOf(float64(1000 + i)),
			Items:   NumOf(float64(10000 + i)),
			Brands:  NumOf(float64(100 + i)),
			Sellers: NumOf(float64(1000 + i)),
			Raw:     raw(map[string]any{"name": p, "mock": true}),
		})
	}
	return &MockSource{
		NichesTotal: 2,
		NicheRows: []NicheRow{
			{ID: 7530, Category: "Одежда/Женская одежда/Верхняя одежда женская/Куртки и пуховики женские",
				Items: NumOf(1679865), Sales: NumOf(1895843), Revenue: NumOf(11174939878),
				AvgPriceFinal: NumOf(4710.97), TurnoverInDays: NumOf(22.72),
				Raw: raw(map[string]any{"id": 7530, "mock": true})},
			{ID: 7545, Category: "Одежда/Мужская одежда/Верхняя одежда мужская/Куртки и пуховики мужские",
				Items: NumOf(1151476), Sales: NumOf(864210), Revenue: NumOf(5571288997),
				AvgPriceFinal: NumOf(5120.5), TurnoverInDays: NumOf(19.4),
				Raw: raw(map[string]any{"id": 7545, "mock": true})},
		},
		Info: map[int64]NicheInfo{
			7530: {ID: 7530, Name: "Куртки и пуховики женские", WBSubjects: []NicheSubjectWire{
				{SubjectID: 168, SubjectGroup: "Куртки и пуховики женские", SubjectName: "Одежда/Женская одежда/Верхняя одежда женская/Куртки и пуховики женские"},
				{SubjectID: 174, SubjectGroup: "Куртки и пуховики женские", SubjectName: "Одежда/Женская одежда/Верхняя одежда женская/Куртки и пуховики женские"},
			}},
			7545: {ID: 7545, Name: "Куртки и пуховики мужские", WBSubjects: []NicheSubjectWire{
				{SubjectID: 172, SubjectGroup: "Куртки и пуховики мужские", SubjectName: "Одежда/Мужская одежда/Верхняя одежда мужская/Куртки и пуховики мужские"},
			}},
		},
		DailyRows:            4,
		ItemsPerPage:         5,
		SellersPerNiche:      3,
		KeywordsPerNiche:     6,
		CategoryRows:         categoryRows,
		CategoryDailyBuckets: 4,
		CategorySellersRows:  3,
	}
}

// ListNichesPage отдаёт страницу mock-ниш.
func (m *MockSource) ListNichesPage(_ context.Context, _ string, startRow, endRow int) (NichePage, error) {
	total := len(m.NicheRows)
	if startRow >= total {
		return NichePage{Total: total}, nil
	}
	end := endRow
	if end > total {
		end = total
	}
	return NichePage{Rows: m.NicheRows[startRow:end], Total: total}, nil
}

// NicheInfo отдаёт mock-карточку ниши.
func (m *MockSource) NicheInfo(_ context.Context, nicheID int64) (NicheInfo, error) {
	info, ok := m.Info[nicheID]
	if !ok {
		return NicheInfo{}, fmt.Errorf("mock: нет ниши %d", nicheID)
	}
	return info, nil
}

// NicheByDate отдаёт DailyRows строк агрегата за окно (groupBy игнорируется).
func (m *MockSource) NicheByDate(_ context.Context, nicheID int64, d1, d2, _ string) ([]NicheDailyRow, error) {
	rows := make([]NicheDailyRow, 0, m.DailyRows)
	for i := 0; i < m.DailyRows; i++ {
		rows = append(rows, NicheDailyRow{
			NicheID:    nicheID,
			PeriodDate: d2,
			Items:      NumOf(float64(1000 + i)),
			Sales:      NumOf(float64(500 + i)),
			Revenue:    NumOf(float64(100000 + i*1000)),
			Raw:        json.RawMessage(`{"mock":true}`),
		})
	}
	_ = d1
	return rows, nil
}

// NicheItems отдаёт страницу mock-товаров.
func (m *MockSource) NicheItems(_ context.Context, nicheID int64, d1, d2 string, startRow, endRow int) (NicheItemPage, error) {
	total := m.ItemsPerPage
	if startRow >= total {
		return NicheItemPage{Total: total}, nil
	}
	end := endRow
	if end > total {
		end = total
	}
	rows := make([]NicheItemRow, 0, end-startRow)
	for i := startRow; i < end; i++ {
		rows = append(rows, NicheItemRow{
			NMID:       int64(5000000000 + nicheID*100 + int64(i)),
			Name:       fmt.Sprintf("mock Ozon товар %d", i),
			Sales:      NumOf(float64(100 + i)),
			Revenue:    NumOf(float64(1000000 + i*10000)),
			FinalPrice: NumOf(float64(3000 + i*100)),
			Raw:        json.RawMessage(`{"mock":true}`),
		})
	}
	_ = d1
	_ = d2
	return NicheItemPage{Rows: rows, Total: total}, nil
}

// NicheSellers отдаёт SellersPerNiche mock-продавцов ниши.
func (m *MockSource) NicheSellers(_ context.Context, nicheID int64, d1, d2 string) ([]NicheSellerRow, error) {
	rows := make([]NicheSellerRow, 0, m.SellersPerNiche)
	for i := 0; i < m.SellersPerNiche; i++ {
		rows = append(rows, NicheSellerRow{
			NicheID:         nicheID,
			SnapshotDate:    d2,
			Position:        NumOf(float64(i + 1)),
			SellerID:        int64(500000 + nicheID*100 + int64(i)),
			SellerIDPresent: true,
			Name:            fmt.Sprintf("mock Ozon продавец %d", i),
			OGRN:            "1161690173534",
			Sales:           NumOf(float64(1000 + i)),
			Revenue:         NumOf(float64(10000000 + i*100000)),
			Rating:          NumOf(4.9),
			Comments:        NumOf(674.6),
			Raw:             json.RawMessage(`{"mock":true}`),
		})
	}
	_ = d1
	return rows, nil
}

// NicheKeywords отдаёт KeywordsPerNiche детерминированных фраз ниши:
// Count строго положительный и убывающий (1000−i для i=0..N−1), ItemsCount≥1,
// одна строка с WBCount=0 (валидный 0 другой шкалы); служебные поля заполнены
// по контракту Source (иначе capture-writer-тесты увидят пустые даты).
func (m *MockSource) NicheKeywords(_ context.Context, nicheID int64, d1, d2 string) ([]NicheKeywordRow, error) {
	rows := make([]NicheKeywordRow, 0, m.KeywordsPerNiche)
	for i := 0; i < m.KeywordsPerNiche; i++ {
		count := float64(1000 - i)
		items := float64(10 + i)
		row := NicheKeywordRow{
			NicheID:      nicheID,
			SnapshotDate: d2,
			PeriodStart:  d1,
			PeriodEnd:    d2,
			Word:         fmt.Sprintf("mock запрос %d", i),
			Count:        NumOf(count),
			ItemsCount:   NumOf(items),
			Efficiency:   NumOf(count / items),
		}
		if i != 1 { // одна строка с валидным 0 (другая шкала)
			row.WBCount = NumOf(count * 2)
		}
		raw, _ := json.Marshal(map[string]any{
			"word": row.Word, "count": count, "wb_count": row.WBCount.Float(),
			"items_count": items, "efficiency": row.Efficiency.Float(),
		})
		row.Raw = raw
		rows = append(rows, row)
	}
	return rows, nil
}

// ============================================================================
// Категорийный контур O4 (C1–C3) — детерминированная mock-выдача.
// ============================================================================

// CategoryList отдаёт mock-справочник (8 путей: 7 предков/листьев ниш +
// служебный соседний).
func (m *MockSource) CategoryList(_ context.Context) ([]CategoryRow, error) {
	out := make([]CategoryRow, len(m.CategoryRows))
	copy(out, m.CategoryRows)
	return out, nil
}

// CategoryNiches отдаёт 3 связи на путь: сам путь 80%, соседняя ниша 15%,
// кросс-категорийная 5% (Σ% = 100). Служебные поля заполняются как RESTSource.
func (m *MockSource) CategoryNiches(_ context.Context, path, d1, d2 string) ([]CategoryNicheRow, error) {
	path = NormalizeCategoryPath(path)
	selfID := int64(7530)
	for _, n := range m.NicheRows {
		if NormalizeCategoryPath(n.Category) == path {
			selfID = n.ID
		}
	}
	otherID := int64(7545)
	if selfID == 7545 {
		otherID = 7530
	}
	rows := []CategoryNicheRow{
		{NicheID: selfID, Name: path, RevenuePercent: NumOf(80), Sales: NumOf(100),
			Revenue: NumOf(800000000), Items: NumOf(1000), Sellers: NumOf(100)},
		{NicheID: otherID, Name: "mock соседняя ниша", RevenuePercent: NumOf(15), Sales: NumOf(50),
			Revenue: NumOf(150000000), Items: NumOf(500), Sellers: NumOf(50)},
		{NicheID: 9999, Name: "mock кросс-категорийная ниша", RevenuePercent: NumOf(5), Sales: NumOf(10),
			Revenue: NumOf(50000000), Items: NumOf(100), Sellers: NumOf(10)},
	}
	for i := range rows {
		rows[i].CategoryPath = path
		rows[i].SnapshotDate = d2
		rows[i].PeriodStart = d1
		rows[i].PeriodEnd = d2
		rows[i].Raw = json.RawMessage(`{"mock":true}`)
	}
	return rows, nil
}

// CategoryByDate отдаёт CategoryDailyBuckets недельных бакетов (последний —
// частичный, coverage_days=3); недели выровнены по d2 для детерминизма.
func (m *MockSource) CategoryByDate(_ context.Context, path, d1, d2, groupBy string) ([]CategoryDailyRow, error) {
	if groupBy != CategoryGroupByWeek {
		return nil, fmt.Errorf("mock category/by_date: groupBy=%q, want %q", groupBy, CategoryGroupByWeek)
	}
	path = NormalizeCategoryPath(path)
	n := m.CategoryDailyBuckets
	if n <= 0 {
		n = 4
	}
	rows := make([]CategoryDailyRow, 0, n)
	for i := 0; i < n; i++ {
		coverage := 7
		if i == n-1 {
			coverage = 3 // хвостовой бакет частичный
		}
		rows = append(rows, CategoryDailyRow{
			CategoryPath: path,
			PeriodDate:   shiftDate(d2, -7*i),
			CoverageDays: coverage,
			WindowD1:     d1,
			WindowD2:     d2,
			Items:        NumOf(float64(10000 + i*100)),
			Sales:        NumOf(float64(1000 + i*10)),
			Revenue:      NumOf(float64(800000000 - i*1000000)),
			Raw:          json.RawMessage(`{"mock":true}`),
		})
	}
	return rows, nil
}

// ============================================================================
// Блок D O5 (D1/D2) — детерминированная mock-выдача.
// ============================================================================

// mockFrequencyEnd — фиксированный конец mock-ряда D1 (воскресенье перед
// съёмкой конвейера 2026-12-08). Не зависит от даты прогона — детерминизм.
const mockFrequencyEnd = "2026-12-07"

// KeywordFrequency отдаёт 12 недельных точек (понедельники), убывающие от
// 12000, Frequency задан (null не нужен). Порядок — desc, как у live.
func (m *MockSource) KeywordFrequency(_ context.Context, keyword string) ([]KeywordFrequencyRow, error) {
	keyword = normalizeKeyword(keyword)
	if keyword == "" {
		return nil, fmt.Errorf("mock keywords/frequency: пустой keyword")
	}
	const n = 12
	rows := make([]KeywordFrequencyRow, 0, n)
	for i := 0; i < n; i++ {
		date := shiftDate(mockFrequencyEnd, -7*i)
		freq := float64(12000 - i*300)
		rows = append(rows, KeywordFrequencyRow{
			Keyword:   keyword,
			Date:      date,
			Frequency: NullableNumOf(freq),
			Raw:       json.RawMessage(fmt.Sprintf(`{"date":%q,"frequency":%d}`, date, int64(freq))),
		})
	}
	return rows, nil
}

// ItemKeywords отдаёт 6 слов SKU: Positions длиной окна (28 при окне
// конвейера), ведущие null у каждого слова (null ≠ 0), одна строка с nil внутри
// массива гарантирована; AvgPosition = floor(mean(ненулевых)) — инвариант §3.2
// соблюдается и на mock. Count убывает с индексом слова, но в ответе строки
// НЕ отсортированы (детерминированная перестановка) — проверка локальной
// сортировки в Downloader.
func (m *MockSource) ItemKeywords(_ context.Context, nmID int64, d1, d2 string) ([]ItemKeywordRow, error) {
	if nmID <= 0 {
		return nil, fmt.Errorf("mock items/keywords: некорректный id=%d", nmID)
	}
	days, err := keywordWindowDays(d1, d2)
	if err != nil {
		return nil, fmt.Errorf("mock items/keywords %d: %w", nmID, err)
	}
	const nWords = 6
	rows := make([]ItemKeywordRow, 0, nWords)
	for i := 0; i < nWords; i++ {
		positions := make(posList, days)
		var sum, cnt int64
		for j := 0; j < days; j++ {
			if j < i { // ведущие null: слово ещё не в выдаче
				continue
			}
			v := int32((i + 1) + j%4)
			positions[j] = &v
			sum += int64(v)
			cnt++
		}
		avg := float64(0)
		if cnt > 0 {
			avg = float64(sum / cnt) // floor(mean) для целых
		}
		row := ItemKeywordRow{
			NMID:         nmID,
			SnapshotDate: d2,
			WindowD1:     d1,
			WindowD2:     d2,
			Query:        fmt.Sprintf("mock слово %d", i),
			Count:        NumOf(float64(600 - i*100)),
			Total:        NumOf(0),
			AvgPosition:  NumOf(avg),
			Positions:    positions,
			Raw: json.RawMessage(fmt.Sprintf(
				`{"query":"mock слово %d","count":%d,"total":0,"avg_position":%d}`,
				i, 600-i*100, int64(avg))),
		}
		rows = append(rows, row)
	}
	// Детерминированная перестановка: ответ не отсортирован по count.
	order := []int{2, 0, 5, 1, 4, 3}
	out := make([]ItemKeywordRow, 0, len(rows))
	for _, idx := range order {
		out = append(out, rows[idx])
	}
	return out, nil
}

// CategorySellers отдаёт CategorySellersRows продавцов категории.
func (m *MockSource) CategorySellers(_ context.Context, path, d1, d2 string) ([]CategorySellerRow, error) {
	path = NormalizeCategoryPath(path)
	n := m.CategorySellersRows
	if n <= 0 {
		n = 3
	}
	rows := make([]CategorySellerRow, 0, n)
	for i := 0; i < n; i++ {
		rows = append(rows, CategorySellerRow{
			CategoryPath:    path,
			SnapshotDate:    d2,
			Position:        NumOf(float64(i + 1)),
			SellerID:        int64(600000 + i),
			SellerIDPresent: true,
			Name:            fmt.Sprintf("mock Ozon продавец категории %d", i),
			OGRN:            "1161690173534",
			Items:           NumOf(float64(100 + i)),
			Sales:           NumOf(float64(1000 + i)),
			Revenue:         NumOf(float64(10000000 - i*100000)),
			Rating:          NumOf(4.8),
			Comments:        NumOf(321.5),
			Raw:             json.RawMessage(`{"mock":true}`),
		})
	}
	_ = d1
	return rows, nil
}

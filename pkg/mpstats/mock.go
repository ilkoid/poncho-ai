package mpstats

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"sync"
	"time"
)

// DiscardWriter — no-op Writer для --mock: считает вызовы, никогда не трогает
// БД (mock-safety: --mock не открывает соединений). Для фазы C накапливает
// справочник/мост/промо-пути, чтобы локальные деривации (алиасы, фокус-набор)
// работали как на живой БД.
type DiscardWriter struct {
	mu           sync.Mutex
	subjects     int
	subjectNames []string
	match        int
	daily        int
	items        int
	sellers      int
	keywords     int
	fresh        bool // SubjectsFreshSince → всегда «протух» (перекачиваем)

	// Фаза C: CategoriesFresh/SubjectCategoriesFresh управляются тестами
	// (false = «протух» → фазы C1/C2 перекачивают).
	CategoriesFresh        bool
	SubjectCategoriesFresh bool
	categoryRows           []CategoryRow
	subjectCategoryRows    []SubjectCategoryRow
	categoryDaily          int
	categorySellers        int
	categoryAliases        []CategoryAliasRow
	itemsRaw               [][]byte // raw товаров — источник промо-путей

	// Фазы D (P5): TTL-гейты управляются тестами — KeywordFreqFetched/ItemKw-
	// Snapshots играют роль MAX(fetched_at)/MAX(snapshot_date) живой БД
	// (отсутствие ключа = строки нет → слово/SKU stale); FocusSKUs — ответ
	// LoadFocusSKUs (nil → дефолт мока).
	KeywordFreqFetched map[string]time.Time
	ItemKwSnapshots    map[int64]string
	FocusSKUs          []int64

	keywordFreqRows  int
	keywordFreqWords []string
	itemKeywordRows  int
	itemPosRows      int
	visibilityRows   int
}

// NewDiscardWriter создаёт no-op Writer.
func NewDiscardWriter() *DiscardWriter { return &DiscardWriter{} }

// SubjectsSaved — сколько строк справочника «сохранено» (посчитано).
func (w *DiscardWriter) SubjectsSaved() int { w.mu.Lock(); defer w.mu.Unlock(); return w.subjects }

// CardSubjects — имена, полученные от ListCardSubjects.
func (w *DiscardWriter) CardSubjects() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.subjectNames
}

// MatchSaved — сколько строк матчинга «сохранено».
func (w *DiscardWriter) MatchSaved() int { w.mu.Lock(); defer w.mu.Unlock(); return w.match }

// DailySaved — сколько дневных строк «сохранено».
func (w *DiscardWriter) DailySaved() int { w.mu.Lock(); defer w.mu.Unlock(); return w.daily }

// ItemsSaved — сколько товарных строк «сохранено».
func (w *DiscardWriter) ItemsSaved() int { w.mu.Lock(); defer w.mu.Unlock(); return w.items }

// SellersSaved — сколько строк продавцов «сохранено».
func (w *DiscardWriter) SellersSaved() int { w.mu.Lock(); defer w.mu.Unlock(); return w.sellers }

// KeywordsSaved — сколько строк поисковых фраз «сохранено».
func (w *DiscardWriter) KeywordsSaved() int { w.mu.Lock(); defer w.mu.Unlock(); return w.keywords }

// CategoriesSaved — сколько строк справочника категорий «сохранено».
func (w *DiscardWriter) CategoriesSaved() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.categoryRows)
}

// SubjectCategoriesSaved — сколько строк моста «сохранено» (сумма по срезам).
func (w *DiscardWriter) SubjectCategoriesSaved() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.subjectCategoryRows)
}

// CategoryDailySaved — сколько дневных строк категорий «сохранено».
func (w *DiscardWriter) CategoryDailySaved() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.categoryDaily
}

// CategorySellersSaved — сколько строк продавцов категорий «сохранено».
func (w *DiscardWriter) CategorySellersSaved() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.categorySellers
}

// CategoryAliasesSaved — какие промо-алиасы «сохранены».
func (w *DiscardWriter) CategoryAliasesSaved() []CategoryAliasRow {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]CategoryAliasRow(nil), w.categoryAliases...)
}

// KeywordFreqSaved — сколько точек ряда частотности «сохранено».
func (w *DiscardWriter) KeywordFreqSaved() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.keywordFreqRows
}

// KeywordFreqWords — какие слова D1 «сохранены» (порядок прихода).
func (w *DiscardWriter) KeywordFreqWords() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]string(nil), w.keywordFreqWords...)
}

// ItemKeywordSaved — сколько строк слов SKU «сохранено».
func (w *DiscardWriter) ItemKeywordSaved() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.itemKeywordRows
}

// ItemPositionsSaved — сколько sparse-позиций «сохранено».
func (w *DiscardWriter) ItemPositionsSaved() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.itemPosRows
}

// ItemVisibilitySaved — сколько строк дневной видимости «сохранено».
func (w *DiscardWriter) ItemVisibilitySaved() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.visibilityRows
}

func (w *DiscardWriter) SaveSubjects(_ context.Context, rows []SubjectRow) (int, error) {
	w.mu.Lock()
	w.subjects += len(rows)
	w.mu.Unlock()
	return len(rows), nil
}

func (w *DiscardWriter) LoadSubjects(_ context.Context) ([]SubjectRow, error) {
	return MockSubjects(), nil
}

func (w *DiscardWriter) SubjectsFreshSince(_ context.Context, _ time.Time) (bool, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.fresh, nil
}

func (w *DiscardWriter) ListCardSubjects(_ context.Context) ([]string, error) {
	return []string{"Футболки", "Костюмы", "Брюки", "Несуществующий предмет"}, nil
}

func (w *DiscardWriter) SaveSubjectMatch(_ context.Context, rows []SubjectMatch) (int, error) {
	w.mu.Lock()
	w.match += len(rows)
	w.mu.Unlock()
	return len(rows), nil
}

func (w *DiscardWriter) SaveSubjectDaily(_ context.Context, rows []DailyRow) (int, error) {
	w.mu.Lock()
	w.daily += len(rows)
	w.mu.Unlock()
	return len(rows), nil
}

func (w *DiscardWriter) SaveSubjectItems(_ context.Context, rows []ItemRow) (int, error) {
	w.mu.Lock()
	w.items += len(rows)
	for _, r := range rows {
		w.itemsRaw = append(w.itemsRaw, append([]byte(nil), r.Raw...))
	}
	w.mu.Unlock()
	return len(rows), nil
}

func (w *DiscardWriter) SaveSubjectSellers(_ context.Context, rows []SellerRow) (int, error) {
	w.mu.Lock()
	w.sellers += len(rows)
	w.mu.Unlock()
	return len(rows), nil
}

func (w *DiscardWriter) SaveSubjectKeywords(_ context.Context, rows []KeywordRow) (int, error) {
	w.mu.Lock()
	w.keywords += len(rows)
	w.mu.Unlock()
	return len(rows), nil
}

func (w *DiscardWriter) SaveCategories(_ context.Context, rows []CategoryRow) (int, error) {
	w.mu.Lock()
	w.categoryRows = append(w.categoryRows, rows...)
	w.mu.Unlock()
	return len(rows), nil
}

func (w *DiscardWriter) CategoriesFreshSince(_ context.Context, _ time.Time) (bool, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.CategoriesFresh, nil
}

// LoadCategoryPaths — словарь путей из накопленного справочника (мок БД).
func (w *DiscardWriter) LoadCategoryPaths(_ context.Context) ([]string, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := make([]string, 0, len(w.categoryRows))
	for _, r := range w.categoryRows {
		out = append(out, r.Path)
	}
	return out, nil
}

func (w *DiscardWriter) SaveSubjectCategories(_ context.Context, rows []SubjectCategoryRow) (int, error) {
	w.mu.Lock()
	w.subjectCategoryRows = append(w.subjectCategoryRows, rows...)
	w.mu.Unlock()
	return len(rows), nil
}

func (w *DiscardWriter) SubjectCategoriesFreshSince(_ context.Context, _ time.Time) (bool, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.SubjectCategoriesFresh, nil
}

// LoadFocusCategories — фокус-набор из накопленного моста: per-subject
// ПОСЛЕДНИЙ срез ЦЕЛИКОМ (max snapshot_date на предмет; мёртвые пути,
// выпавшие из последнего среза, не участвуют), Σrevenue по категориям,
// сортировка по весу desc (равные — по пути, детерминизм), cap.
// Клон SQL-логики PgMpStatsRepo (WITH latest + GROUP BY + ORDER BY + LIMIT).
func (w *DiscardWriter) LoadFocusCategories(_ context.Context, limit int) ([]CategoryFocus, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	lastSnapshot := make(map[int64]string) // subject → его последний срез
	for _, r := range w.subjectCategoryRows {
		if prev, ok := lastSnapshot[r.SubjectID]; !ok || r.SnapshotDate > prev {
			lastSnapshot[r.SubjectID] = r.SnapshotDate
		}
	}
	weight := make(map[string]float64)
	for _, r := range w.subjectCategoryRows {
		if r.SnapshotDate == lastSnapshot[r.SubjectID] {
			weight[r.CategoryPath] += r.Revenue.Float()
		}
	}
	focus := make([]CategoryFocus, 0, len(weight))
	for p, wt := range weight {
		focus = append(focus, CategoryFocus{Path: p, Weight: wt})
	}
	sort.Slice(focus, func(i, j int) bool {
		if focus[i].Weight != focus[j].Weight {
			return focus[i].Weight > focus[j].Weight
		}
		return focus[i].Path < focus[j].Path
	})
	if limit > 0 && len(focus) > limit {
		focus = focus[:limit]
	}
	return focus, nil
}

// LoadPromoCategoryPaths — distinct raw->>'category' из накопленных товаров.
func (w *DiscardWriter) LoadPromoCategoryPaths(_ context.Context) ([]string, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	seen := make(map[string]struct{})
	var out []string
	for _, raw := range w.itemsRaw {
		var obj map[string]any
		if err := json.Unmarshal(raw, &obj); err != nil {
			continue
		}
		if s, ok := obj["category"].(string); ok && s != "" {
			if _, dup := seen[s]; !dup {
				seen[s] = struct{}{}
				out = append(out, s)
			}
		}
	}
	sort.Strings(out)
	return out, nil
}

func (w *DiscardWriter) SaveCategoryDaily(_ context.Context, rows []CategoryDailyRow) (int, error) {
	w.mu.Lock()
	w.categoryDaily += len(rows)
	w.mu.Unlock()
	return len(rows), nil
}

func (w *DiscardWriter) SaveCategorySellers(_ context.Context, rows []CategorySellerRow) (int, error) {
	w.mu.Lock()
	w.categorySellers += len(rows)
	w.mu.Unlock()
	return len(rows), nil
}

func (w *DiscardWriter) SaveCategoryAliases(_ context.Context, rows []CategoryAliasRow) (int, error) {
	w.mu.Lock()
	w.categoryAliases = append(w.categoryAliases, rows...)
	w.mu.Unlock()
	return len(rows), nil
}

// SaveRun — no-op: журнал прогонов не пишется (mock-safety: --mock не трогает
// БД; счётчик вызовов не нужен — запись идёт ровно один раз за прогон).
func (w *DiscardWriter) SaveRun(_ context.Context, _ RunLog) error { return nil }

// LoadPhaseSnapshots — no-op: срезы фаз не собираются (mock-safety: --mock
// не читает БД; nil-карта = колонка phase_snapshots осталась бы NULL).
func (w *DiscardWriter) LoadPhaseSnapshots(_ context.Context) (map[string]string, error) {
	return nil, nil
}

// ============================================================================
// Фазы D (P5): no-op запись + БД-подобные чтения (seed/фокус/TTL) из
// накопленного состояния — локальные деривации работают как на живой БД.
// ============================================================================

func (w *DiscardWriter) SaveKeywordFrequency(_ context.Context, keyword string, rows []KeywordFrequencyRow) (int, error) {
	w.mu.Lock()
	w.keywordFreqRows += len(rows)
	w.keywordFreqWords = append(w.keywordFreqWords, keyword)
	w.mu.Unlock()
	return len(rows), nil
}

// KeywordFrequencyStaleSince — stale-подмножество по KeywordFreqFetched
// (клона MAX(fetched_at); нет ключа/старше cutoff → stale).
func (w *DiscardWriter) KeywordFrequencyStaleSince(_ context.Context, words []string, cutoff time.Time) ([]string, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	var stale []string
	for _, word := range words {
		fetched, ok := w.KeywordFreqFetched[word]
		if !ok || fetched.Before(cutoff) {
			stale = append(stale, word)
		}
	}
	return stale, nil
}

// LoadFrequencySeed — детерминированный сид мока: по 3 топ-слова на 2
// предмета (клон среза P3, отсортировано subject_id, ранг).
func (w *DiscardWriter) LoadFrequencySeed(_ context.Context, topPerSubject int) ([]FrequencySeed, error) {
	if topPerSubject <= 0 {
		topPerSubject = 3
	}
	words := []struct {
		subjectID int64
		ws        [3]string
	}{
		{201, [3]string{"mock seed 201-a", "mock seed 201-b", "mock seed 201-c"}},
		{301, [3]string{"mock seed 301-a", "mock seed 301-b", "mock seed 301-c"}},
	}
	var out []FrequencySeed
	for _, s := range words {
		n := topPerSubject
		if n > 3 {
			n = 3
		}
		for i := 0; i < n; i++ {
			out = append(out, FrequencySeed{SubjectID: s.subjectID, Word: s.ws[i], Count: float64(1000 - i)})
		}
	}
	return out, nil
}

// LoadFocusSKUs — фокус D2 мока: FocusSKUs (nil → дефолт 2 наших SKU;
// пустой НЕ-nil срез = пустой фокус — «operational_sales пуст»).
func (w *DiscardWriter) LoadFocusSKUs(_ context.Context, limit int, d1, d2 string) ([]SkuFocus, error) {
	w.mu.Lock()
	focusSet := w.FocusSKUs
	w.mu.Unlock()
	var focus []int64
	if focusSet == nil {
		focus = []int64{162301001, 162301002}
	} else {
		focus = append([]int64{}, focusSet...)
	}
	if limit > 0 && len(focus) > limit {
		focus = focus[:limit]
	}
	out := make([]SkuFocus, 0, len(focus))
	for i, id := range focus {
		out = append(out, SkuFocus{NmID: id, Weight: float64(1000000 - i*1000)})
	}
	return out, nil
}

// ItemKeywordsStaleSince — stale-подмножество по ItemKwSnapshots
// (клона MAX(snapshot_date); нет ключа/старше cutoff → stale).
func (w *DiscardWriter) ItemKeywordsStaleSince(_ context.Context, nmIDs []int64, cutoff time.Time) ([]int64, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	var stale []int64
	for _, id := range nmIDs {
		snap, ok := w.ItemKwSnapshots[id]
		if !ok {
			stale = append(stale, id)
			continue
		}
		t, err := time.Parse("2006-01-02", snap)
		if err != nil || t.Before(cutoff) {
			stale = append(stale, id)
		}
	}
	return stale, nil
}

func (w *DiscardWriter) SaveItemKeywords(_ context.Context, rows []ItemKeywordRow) (int, error) {
	w.mu.Lock()
	w.itemKeywordRows += len(rows)
	w.mu.Unlock()
	return len(rows), nil
}

func (w *DiscardWriter) SaveItemKeywordPositions(_ context.Context, rows []ItemKeywordPositionRow) (int, error) {
	w.mu.Lock()
	w.itemPosRows += len(rows)
	w.mu.Unlock()
	return len(rows), nil
}

func (w *DiscardWriter) SaveItemVisibilityDaily(_ context.Context, rows []ItemVisibilityRow) (int, error) {
	w.mu.Lock()
	w.visibilityRows += len(rows)
	w.mu.Unlock()
	return len(rows), nil
}

// MockSubjects — детерминированный справочник предметов: 3 матча к нашей
// вселенной (Футболки — неоднозначно: мужское и женское), 1 unmatched.
func MockSubjects() []SubjectRow {
	mk := func(id int64, name string) SubjectRow {
		raw, _ := json.Marshal(map[string]any{"id": id, "name": name})
		return SubjectRow{ID: id, Name: name, Raw: raw}
	}
	return []SubjectRow{
		mk(101, "Мужчинам / Одежда / Футболки"),
		mk(102, "Женщинам / Одежда / Футболки"),
		mk(201, "Мужчинам / Одежда / Костюмы"),
		mk(301, "Детям / Одежда / Брюки"),
	}
}

// MockSource — детерминированный источник для --mock и тестов:
// страницы справочника по PageSize, 7 дневных строк на предмет, 12 товаров.
// Квитирует контракт дат: d2 не «сегодня», d1 < d2 — иначе ошибка
// (защита правила «сегодня» в d1/d2 не передаём).
type MockSource struct {
	FailByDateAt    int64 // id предмета, чей by_date падает (0 = никогда)
	FailItemsAt     int64 // id предмета, чей items падает (0 = никогда)
	FailSellersAt   int64 // id предмета, чей sellers падает (0 = никогда)
	FailKeywordsAt  int64 // id предмета, чей keywords падает (0 = никогда)
	QuotaAtByDate   int64 // id предмета, чей by_date вернёт ErrQuotaExhausted
	QuotaAtSellers  int64 // id предмета, чей sellers вернёт ErrQuotaExhausted
	QuotaAtKeywords int64 // id предмета, чей keywords вернёт ErrQuotaExhausted

	// Фаза C: сбои/квоты. Мост — по id предмета (FailCategoriesAt/QuotaAtCategoriesAt),
	// C3 — по строке-пути категории; CategoryList — булевы флаги (ручка одна на прогон).
	FailCategoryList      bool
	QuotaAtCategoryList   bool
	FailCategoriesAt      int64  // id предмета, чей subject/categories падает
	QuotaAtCategoriesAt   int64  // id предмета, чей subject/categories вернёт квоту
	FailCategoryByDateAt  string // путь категории, чей by_date падает ("")
	QuotaAtCategoryByDate string // путь категории, чей by_date вернёт квоту
	FailCategorySellersAt string // путь категории, чей sellers падает ("")

	PagesServed   int
	ByDateCalls   int
	ItemsCalls    int
	SellersCalls  int
	KeywordsCalls int

	CategoryListCalls      int
	SubjectCategoriesCalls int
	CategoryByDateCalls    int
	CategorySellersCalls   int

	// Фазы D (P5): счётчики вызовов + сбои/квоты по слову/SKU.
	FailKeywordFrequencyAt string // слово, чей frequency падает ("")
	QuotaAtFrequencyAt     string // слово, чей frequency вернёт квоту ("")
	FailItemKeywordsAt     int64  // nm_id, чей keywords падает (0 = никогда)
	QuotaAtItemKeywordsAt  int64  // nm_id, чей keywords вернёт квоту

	KeywordFrequencyCalls int
	ItemKeywordsCalls     int

	// ItemKeywordsRows — сколько слов в выдаче мока (total; 0 → дефолт 7 —
	// две страницы по 5 при PageSizeMax-тестах). FrequencyKeywordsSeen —
	// слова, пришедшие в KeywordFrequency (порядок).
	ItemKeywordsRows      int
	FrequencyKeywordsSeen []string
	ItemKeywordsSeen      []int64

	// OpLog — последовательность операций (для тестов порядка фаз);
	// CategoryByDatePaths — пути, пришедшие в CategoryByDate (фокус-набор).
	mu                  sync.Mutex
	OpLog               []string
	CategoryByDatePaths []string
}

// NewMockSource создаёт источник по умолчанию.
func NewMockSource() *MockSource { return &MockSource{} }

// ListSubjectsPage отдаёт страницы справочника MockSubjects.
func (m *MockSource) ListSubjectsPage(_ context.Context, startRow, endRow int) (Page, error) {
	m.PagesServed++
	all := MockSubjects()
	if startRow >= len(all) {
		return Page{Total: len(all)}, nil
	}
	if endRow > len(all) {
		endRow = len(all)
	}
	// Копия с Raw, как реальный API.
	rows := append([]SubjectRow(nil), all[startRow:endRow]...)
	for i := range rows {
		raw, _ := json.Marshal(map[string]any{"id": rows[i].ID, "name": rows[i].Name})
		rows[i].Raw = raw
	}
	return Page{Rows: rows, Total: len(all)}, nil
}

// SubjectByDate отдаёт 7 дневных строк; проверяет контракт дат.
func (m *MockSource) SubjectByDate(_ context.Context, subjectID int64, d1, d2 string) ([]DailyRow, error) {
	m.ByDateCalls++
	if subjectID == m.FailByDateAt {
		return nil, fmt.Errorf("mock: by_date failure for subject %d", subjectID)
	}
	if subjectID == m.QuotaAtByDate {
		return nil, fmt.Errorf("wrap: %w", ErrQuotaExhausted)
	}
	today := time.Now().In(timeMoscow()).Format("2006-01-02")
	if d2 >= today || d1 >= d2 {
		return nil, fmt.Errorf("mock: нарушение контракта дат d1=%s d2=%s (сегодня=%s)", d1, d2, today)
	}
	rows := make([]DailyRow, 0, 7)
	day, _ := time.Parse("2006-01-02", d2)
	for i := 0; i < 7; i++ {
		pd := day.AddDate(0, 0, -i).Format("2006-01-02")
		raw, _ := json.Marshal(map[string]any{"period": pd, "sales": 100 - i})
		rows = append(rows, DailyRow{
			SubjectID:  subjectID,
			PeriodDate: pd,
			Sales:      num(100 - i),
			Revenue:    num(1000000 - i*1000),
			Raw:        raw,
		})
	}
	return rows, nil
}

// SubjectItems отдаёт 12 товаров; проверяет контракт дат.
func (m *MockSource) SubjectItems(_ context.Context, subjectID int64, d1, d2 string, limit int) (ItemPage, error) {
	m.ItemsCalls++
	if subjectID == m.FailItemsAt {
		return ItemPage{}, fmt.Errorf("mock: items failure for subject %d", subjectID)
	}
	today := time.Now().In(timeMoscow()).Format("2006-01-02")
	if d2 >= today || d1 >= d2 {
		return ItemPage{}, fmt.Errorf("mock: нарушение контракта дат d1=%s d2=%s (сегодня=%s)", d1, d2, today)
	}
	if limit > 12 {
		limit = 12
	}
	rows := make([]ItemRow, 0, limit)
	for i := 0; i < limit; i++ {
		nm := int64(162000000 + subjectID*1000 + int64(i))
		// category в raw — вход деривации промо-алиасов (фаза C1): три
		// distinct промо-пути, из них два имеют чистый суффикс в словаре.
		promo := []string{"Акции/Женщинам/Джинсы", "Акции/Дом/Посуда", "Хиты поспели/Нигде нет"}[i%3]
		raw, _ := json.Marshal(map[string]any{"id": nm, "revenue": 50000 - i*100, "category": promo})
		rows = append(rows, ItemRow{
			SubjectID:    subjectID,
			SnapshotDate: d2,
			PeriodStart:  d1,
			PeriodEnd:    d2,
			NmID:         nm,
			Name:         fmt.Sprintf("Mock item %d", nm),
			Brand:        "MockBrand",
			Sales:        num(50 - i),
			Revenue:      num(50000 - i*100),
			Raw:          raw,
		})
	}
	return ItemPage{Rows: rows, Total: 9755}, nil
}

// SubjectSellers отдаёт 5 продавцов (включая «нашего» 799); проверяет
// контракт дат.
func (m *MockSource) SubjectSellers(_ context.Context, subjectID int64, d1, d2 string) ([]SellerRow, error) {
	m.SellersCalls++
	if subjectID == m.FailSellersAt {
		return nil, fmt.Errorf("mock: sellers failure for subject %d", subjectID)
	}
	if subjectID == m.QuotaAtSellers {
		return nil, fmt.Errorf("wrap: %w", ErrQuotaExhausted)
	}
	today := time.Now().In(timeMoscow()).Format("2006-01-02")
	if d2 >= today || d1 >= d2 {
		return nil, fmt.Errorf("mock: нарушение контракта дат d1=%s d2=%s (сегодня=%s)", d1, d2, today)
	}
	rows := make([]SellerRow, 0, 5)
	for i := 0; i < 5; i++ {
		id := int64(250000000 + subjectID*10 + int64(i))
		if i == 4 {
			id = 799 // наш продавец (supplier_id 799, kb/46) — для реализма мока
		}
		raw, _ := json.Marshal(map[string]any{"id": id, "position": i + 1, "revenue": 9000000 - i*1000})
		rows = append(rows, SellerRow{
			SubjectID:    subjectID,
			SnapshotDate: d2,
			PeriodStart:  d1,
			PeriodEnd:    d2,
			Position:     int64(i + 1),
			SellerID:     id,
			Name:         fmt.Sprintf("Mock seller %d", id),
			INN:          fmt.Sprintf("7700%010d", id),
			Items:        num(8180 - i*100),
			Revenue:      num(9000000 - i*1000),
			Rating:       num(4.9 - float64(i)*0.1),
			Raw:          raw,
		})
	}
	return rows, nil
}

// SubjectKeywords отдаёт 30 фраз с УБЫВАЮЩИМ count (1000-i) — так срез
// TopKeywords в Downloader проверяется содержательно (топ-10 = первые 10
// по count). Порядок намеренно «не частотный» не эмулируем: ручка и так не
// гарантирует порядок, сортировка — задача Downloader. Проверяет контракт
// дат.
func (m *MockSource) SubjectKeywords(_ context.Context, subjectID int64, d1, d2 string) ([]KeywordRow, error) {
	m.KeywordsCalls++
	if subjectID == m.FailKeywordsAt {
		return nil, fmt.Errorf("mock: keywords failure for subject %d", subjectID)
	}
	if subjectID == m.QuotaAtKeywords {
		return nil, fmt.Errorf("wrap: %w", ErrQuotaExhausted)
	}
	today := time.Now().In(timeMoscow()).Format("2006-01-02")
	if d2 >= today || d1 >= d2 {
		return nil, fmt.Errorf("mock: нарушение контракта дат d1=%s d2=%s (сегодня=%s)", d1, d2, today)
	}
	rows := make([]KeywordRow, 0, 30)
	for i := 0; i < 30; i++ {
		raw, _ := json.Marshal(map[string]any{
			"word": fmt.Sprintf("mock keyword %d", i), "count": 1000 - i,
			"query_cluster": "mock cluster", "conversion": 21,
		})
		rows = append(rows, KeywordRow{
			SubjectID:        subjectID,
			SnapshotDate:     d2,
			PeriodStart:      d1,
			PeriodEnd:        d2,
			Word:             fmt.Sprintf("mock keyword %d", i),
			QueryCluster:     "mock cluster",
			Count:            num(1000 - i),
			WBCount:          num(5000 - i*10),
			ItemsCount:       num(76),
			Opencard:         num(22649 - i),
			Addtocard:        num(1658 - i),
			Opentocart:       num(7),
			Itemwithorder:    num(343 - i),
			Conversion:       num(21),
			Subjectwithorder: num(17),
			Raw:              raw,
		})
	}
	return rows, nil
}

// ============================================================================
// Фаза C: категорийный rollup (P4). Мок-справочник — 9 путей (включая
// глубину 4 слэша — V4 аудита kb/48); мост — общие категории у всех предметов
// + предметные, ПОРЯДОК НАМЕРЕННО ПЕРЕМЕШАН (пересортировка revenue desc и
// Rank — задача Downloader, порядок выдачи ручки не документирован).
// ============================================================================

// mockCategoryDict — детерминированный справочник категорий мока.
func mockCategoryDict() []string {
	return []string{
		"Женщинам/Джинсы",
		"Женщинам/Брюки/Брюки",
		"Мужчинам/Одежда/Футболки",
		"Дом/Посуда",
		"Детям/Игрушки",
		"Спорт/Товары для спорта",
		"Мужчинам/Одежда/Костюмы",
		"Мужчинам/Одежда/Пиджаки",
		"Дом/Досуг и творчество/Творчество и рукоделие/Аксессуары и материалы для рукоделия/Фурнитура",
	}
}

// mockSubjectLinks — связки «предмет → категория»: 3 общие у всех предметов
// (Σrevenue двух предметов выводит их в топ фокуса) + предметные. Витрина
// «Сделано в России/Перчатки» (все, кроме 301) ОТСУТСТВУЕТ в справочнике
// list — проверка аудита V2: путь не отбрасывается.
func mockSubjectLinks(subjectID int64) map[string]float64 {
	links := map[string]float64{
		"Женщинам/Джинсы":          50_000_000,
		"Женщинам/Брюки/Брюки":     30_000_000,
		"Мужчинам/Одежда/Футболки": 20_000_000,
	}
	offset := float64(subjectID) * 1000 // предметный сдвиг весов
	if subjectID == 301 {               // Брюки — свой набор
		links["Дом/Посуда"] = 10_000_000 + offset
		links["Детям/Игрушки"] = 5_000_000 + offset
		links["Спорт/Товары для спорта"] = 1_000_000 + offset
		return links
	}
	links["Мужчинам/Одежда/Костюмы"] = 8_000_000 + offset
	links["Мужчинам/Одежда/Пиджаки"] = 4_000_000 + offset
	links["Сделано в России/Перчатки"] = 2_000_000 + offset // вне словаря list (V2)
	return links
}

// mockOrder — перемешанный порядок выдачи моста: отсортированный по пути
// desc (противоположен revenue desc — сортировка Downloader обязательна).
func mockOrder(links map[string]float64) []string {
	paths := make([]string, 0, len(links))
	for p := range links {
		paths = append(paths, p)
	}
	sort.Sort(sort.Reverse(sort.StringSlice(paths)))
	return paths
}

func (m *MockSource) logOp(op string) {
	m.mu.Lock()
	m.OpLog = append(m.OpLog, op)
	m.mu.Unlock()
}

// mockDateContract проверяет контракт дат (d2 не «сегодня», d1 < d2).
func mockDateContract(d1, d2 string) error {
	today := time.Now().In(timeMoscow()).Format("2006-01-02")
	if d2 >= today || d1 >= d2 {
		return fmt.Errorf("mock: нарушение контракта дат d1=%s d2=%s (сегодня=%s)", d1, d2, today)
	}
	return nil
}

// CategoryList отдаёт справочник из 9 путей; SnapshotDate = параметр вызова.
func (m *MockSource) CategoryList(_ context.Context, snapshotDate string) ([]CategoryRow, error) {
	m.logOp("category/list")
	m.CategoryListCalls++
	if m.FailCategoryList {
		return nil, fmt.Errorf("mock: category/list failure")
	}
	if m.QuotaAtCategoryList {
		return nil, fmt.Errorf("wrap: %w", ErrQuotaExhausted)
	}
	dict := mockCategoryDict()
	rows := make([]CategoryRow, 0, len(dict))
	for i, p := range dict {
		raw, _ := json.Marshal(map[string]any{"name": p, "revenue": 230_000_000_000 - i})
		rows = append(rows, CategoryRow{
			Path: p, SnapshotDate: snapshotDate,
			Revenue: num(230_000_000_000 - i), Sales: num(1_000_000 - i), Items: num(50_000 - i),
			Brands: num(1000), Sellers: num(900), Raw: raw,
		})
	}
	return rows, nil
}

// SubjectCategories отдаёт ПОЛНЫЙ список категорий предмета в перемешанном
// порядке (пересортировка — задача Downloader); проверяет контракт дат.
func (m *MockSource) SubjectCategories(_ context.Context, subjectID int64, d1, d2 string) ([]SubjectCategoryRow, error) {
	m.logOp("subject/categories")
	m.SubjectCategoriesCalls++
	if subjectID == m.FailCategoriesAt {
		return nil, fmt.Errorf("mock: subject/categories failure for subject %d", subjectID)
	}
	if subjectID == m.QuotaAtCategoriesAt {
		return nil, fmt.Errorf("wrap: %w", ErrQuotaExhausted)
	}
	if err := mockDateContract(d1, d2); err != nil {
		return nil, err
	}
	links := mockSubjectLinks(subjectID)
	rows := make([]SubjectCategoryRow, 0, len(links))
	for _, p := range mockOrder(links) {
		rev := links[p]
		raw, _ := json.Marshal(map[string]any{"name": p, "revenue": rev, "items": 100})
		rows = append(rows, SubjectCategoryRow{
			SubjectID: subjectID, SnapshotDate: d2, PeriodStart: d1, PeriodEnd: d2,
			CategoryPath: p, Items: 100, ItemsWithSells: 90, ItemsWithSellsPercent: 90,
			Brands: 50, Sellers: 40, Sales: 1000, Revenue: num(rev),
			AvgPrice: 2000, Rating: 4.9, Comments: 100.5, Raw: raw,
		})
	}
	return rows, nil
}

// CategoryByDate отдаёт 7 дневных строк категории; проверяет контракт дат.
func (m *MockSource) CategoryByDate(_ context.Context, path, d1, d2 string) ([]CategoryDailyRow, error) {
	m.logOp("category/by_date")
	m.CategoryByDateCalls++
	m.mu.Lock()
	m.CategoryByDatePaths = append(m.CategoryByDatePaths, path)
	m.mu.Unlock()
	if path == m.FailCategoryByDateAt {
		return nil, fmt.Errorf("mock: category/by_date failure for %q", path)
	}
	if path == m.QuotaAtCategoryByDate {
		return nil, fmt.Errorf("wrap: %w", ErrQuotaExhausted)
	}
	if err := mockDateContract(d1, d2); err != nil {
		return nil, err
	}
	rows := make([]CategoryDailyRow, 0, 7)
	day, _ := time.Parse("2006-01-02", d2)
	for i := 0; i < 7; i++ {
		pd := day.AddDate(0, 0, -i).Format("2006-01-02")
		raw, _ := json.Marshal(map[string]any{"period": pd, "sales": 500 - i, "sales_estimated": 0})
		rows = append(rows, CategoryDailyRow{
			CategoryPath: path, PeriodDate: pd,
			Sales: num(500 - i), SalesEstimated: 0, // свежие дни: оценка не готова (план P4)
			Revenue: num(20_000_000 - i*1000), Sellers: num(1900), Raw: raw,
		})
	}
	return rows, nil
}

// CategorySellers отдаёт 5 продавцов категории (включая «нашего» 799).
func (m *MockSource) CategorySellers(_ context.Context, path, d1, d2 string) ([]CategorySellerRow, error) {
	m.logOp("category/sellers")
	m.CategorySellersCalls++
	if path == m.FailCategorySellersAt {
		return nil, fmt.Errorf("mock: category/sellers failure for %q", path)
	}
	if err := mockDateContract(d1, d2); err != nil {
		return nil, err
	}
	rows := make([]CategorySellerRow, 0, 5)
	for i := 0; i < 5; i++ {
		id := int64(260000000 + int64(i))
		if i == 4 {
			id = 799 // наш продавец (supplier_id 799) — для реализма мока
		}
		raw, _ := json.Marshal(map[string]any{"id": id, "position": i + 1, "revenue": 9000000 - i*1000})
		rows = append(rows, CategorySellerRow{
			CategoryPath: path, SnapshotDate: d2, PeriodStart: d1, PeriodEnd: d2,
			Position: int64(i + 1), SellerID: id,
			Name:  fmt.Sprintf("Mock category seller %d", id),
			Items: num(800 - i*100), Revenue: num(9000000 - i*1000),
			Rating: num(4.9 - float64(i)*0.1), Raw: raw,
		})
	}
	return rows, nil
}

// ============================================================================
// Фазы D (P5). KeywordFrequency: 5 точек ряда (недельный шаг от d2 не
// зависит — ручка без окна). ItemKeywords: честная AG-Grid-пагинация слов
// (total слов / окна по 500 / echo-зажим endRow к total) + обе формы auto
// (объект у чётных слов, число 0 у нечётных — N1) и nullable-поля (R4).
// ============================================================================

// KeywordFrequency отдаёт 5 точек ряда слова; слово №0 — с частотностью,
// убывающей по дате (детерминизм для тестов).
func (m *MockSource) KeywordFrequency(_ context.Context, keyword string) ([]KeywordFrequencyRow, error) {
	m.logOp("keywords/frequency")
	m.KeywordFrequencyCalls++
	m.mu.Lock()
	m.FrequencyKeywordsSeen = append(m.FrequencyKeywordsSeen, keyword)
	m.mu.Unlock()
	if keyword == m.FailKeywordFrequencyAt {
		return nil, fmt.Errorf("mock: keywords/frequency failure for %q", keyword)
	}
	if keyword == m.QuotaAtFrequencyAt {
		return nil, fmt.Errorf("wrap: %w", ErrQuotaExhausted)
	}
	rows := make([]KeywordFrequencyRow, 0, 5)
	for i := 0; i < 5; i++ {
		rows = append(rows, KeywordFrequencyRow{
			Keyword:   keyword,
			Date:      fmt.Sprintf("2026-11-%02d", 1+i*7),
			Frequency: num(1000 - i*100),
		})
	}
	return rows, nil
}

// ItemKeywords отдаёт ОДНУ страницу слов SKU: total из ItemKeywordsRows
// (default 7), окно [startRow, endRow) c зажимом к total; dates SKU-потока —
// 7 дней, повторяются на каждой странице (как живой API). Слово i: auto —
// объект при i%2==0 (cpm=50, ad_type="b", ad_position=i+1,
// original_position=null — nullable внутри объекта), ЧИСЛО 0 при i%2==1;
// organic_position null у i%3==0 (nullable R4), иначе позиция; dates-точки —
// 2 даты у каждого слова (sparse).
func (m *MockSource) ItemKeywords(_ context.Context, nmID int64, d1, d2 string, startRow, endRow int) (ItemKeywordsPage, error) {
	m.logOp("items/keywords")
	m.ItemKeywordsCalls++
	m.mu.Lock()
	m.ItemKeywordsSeen = append(m.ItemKeywordsSeen, nmID)
	m.mu.Unlock()
	if nmID == m.FailItemKeywordsAt {
		return ItemKeywordsPage{}, fmt.Errorf("mock: items/keywords failure for nm=%d", nmID)
	}
	if nmID == m.QuotaAtItemKeywordsAt {
		return ItemKeywordsPage{}, fmt.Errorf("wrap: %w", ErrQuotaExhausted)
	}
	if err := mockDateContract(d1, d2); err != nil {
		return ItemKeywordsPage{}, err
	}
	total := m.ItemKeywordsRows
	if total <= 0 {
		total = 7
	}
	if endRow > total {
		endRow = total // echo-зажим к total (проба itemkw3)
	}
	if startRow >= total || startRow < 0 {
		return ItemKeywordsPage{Total: total}, nil
	}
	page := ItemKeywordsPage{Total: total}
	for i := startRow; i < endRow; i++ {
		w := ItemKeywordRow{
			NmID: nmID, SnapshotDate: d2,
			Query:             fmt.Sprintf("mock sku word %d", i),
			QueryCluster:      "mock sku cluster",
			Count:             num(1000 - i*10),
			WBCount:           num(5000 - i*100),
			WBClusterCount:    num(300 - i),
			TotalFound:        num(2400 + i),
			AvgPosition:       num(i + 1),
			AvgAdPosition:     num(i + 2),
			ResultAvgPosition: num(i + 1),
			Opencard:          num(2000 - i*10),
			Addtocard:         num(200 - i),
			Opentocart:        num(7),
			Itemwithorder:     num(50 - i),
			Conversion:        num(21),
			Subjectwithorder:  num(17),
		}
		if i%3 != 0 {
			w.AvgOrganicPosition = NumPtrOf(float64(i + 3)) // nullable: null у трети слов
		}
		w.Dates = map[string]ItemKeywordDatePoint{}
		for d := 0; d < 2; d++ {
			p := ItemKeywordDatePoint{
				Position:       num(i + d + 1),
				WBCount:        num(100 - i),
				WBClusterCount: num(30 + d),
				TotalFound:     num(2400 + i),
				Traffic:        num(12.5),
			}
			if i%2 == 0 { // объект auto — кампания есть (N1: обе формы)
				p.Auto = adAuto{Present: true, CPM: num(50), AdType: "b", AdPosition: num(i + 1)}
				// OriginalPosition остаётся нулевым numPtr = NULL внутри объекта
			}
			// иначе auto = число 0 → Present=false → ad_* NULL (Unmarshal не участвует:
			// здесь конструируем структуру напрямую)
			if d == 1 {
				p.OrganicPosition = NumPtrOf(float64(i + 119)) // nullable у части точек
			}
			w.Dates[fmt.Sprintf("2026-11-%02d", 10+d)] = p
		}
		page.Words = append(page.Words, w)
	}
	// dates SKU-потока: 7 дней, повтор на каждой странице (как живой API).
	day, _ := time.Parse("2006-01-02", d2)
	for i := 0; i < 7; i++ {
		pd := day.AddDate(0, 0, -i).Format("2006-01-02")
		page.Dates = append(page.Dates, ItemVisibilityRow{
			NmID: nmID, Date: pd,
			Visibility: num(17 + i), Sales: num(4 + i), Revenue: num(31052 + i*100),
			Balance: num(1060), IsBalanceCapped: num(i % 2),
			ClientPrice: num(7763), WBCount: num(42316 - i), TotalFound: num(69612),
			AvgPosition: num(168 + i), Traffic: num(316.3),
		})
	}
	return page, nil
}

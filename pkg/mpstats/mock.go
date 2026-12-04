package mpstats

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"
)

// DiscardWriter — no-op Writer для --mock: считает вызовы, никогда не трогает
// БД (mock-safety: --mock не открывает соединений).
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

	PagesServed   int
	ByDateCalls   int
	ItemsCalls    int
	SellersCalls  int
	KeywordsCalls int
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
		raw, _ := json.Marshal(map[string]any{"id": nm, "revenue": 50000 - i*100})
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

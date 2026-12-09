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
	Runs          int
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

// MockSource — детерминированный источник для --mock и тестов.
type MockSource struct {
	NichesTotal     int
	NicheRows       []NicheRow
	Info            map[int64]NicheInfo
	DailyRows       int // строк by_date на нишу
	ItemsPerPage    int // товаров на страницу items
	SellersPerNiche int // продавцов на нишу в mock-выдаче
}

var _ Source = (*MockSource)(nil)

// NewMockSource создаёт mock-источник с двумя нишами и мостом к WB.
func NewMockSource() *MockSource {
	raw := func(v any) json.RawMessage {
		b, _ := json.Marshal(v)
		return b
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
		DailyRows:       4,
		ItemsPerPage:    5,
		SellersPerNiche: 3,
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

package contentdirs

import "context"

// ============================================================================
// MockSource — детерминированный источник для --mock и тестов.
// Все девять справочников непусты; два предмета с привязками ТНВЭД/ОКПД2.
// ============================================================================

// MockSource — детерминированный mock-справочник (без API).
type MockSource struct {
	ColorRows   []Color
	KindRows    []string
	CountryRows []Country
	SeasonRows  []string
	VatRows     []string
	TNVEDRows   []TNVEDCode
	OKPDRows    []OKPDCode

	SubjectTNVEDRows map[int64][]SubjectTNVED
	SubjectOKPDRows  map[int64][]SubjectOKPD

	// SubjectIDList — список предметов для subject-ручек (SubjectLister).
	SubjectIDList []int64

	// Err — если задан, каждый вызов источника возвращает его.
	Err error
}

var _ Source = (*MockSource)(nil)
var _ SubjectLister = (*MockSource)(nil)

// NewMockSource создаёт mock-источник: 7 глобальных справочников и 2 предмета
// (69: 2 кода ТНВЭД + 1 ОКПД2; 11: 1 код ТНВЭД + 1 ОКПД2). В tnved_all есть
// код с ведущим нулём.
func NewMockSource() *MockSource {
	return &MockSource{
		ColorRows: []Color{
			{Name: "белый", ParentName: "белый"},
			{Name: "алый", ParentName: "красный"},
			{Name: "тёмно-синий", ParentName: "синий"},
		},
		KindRows:    []string{"Женский", "Мужской", "Детский"},
		CountryRows: []Country{{ID: 15000170, Name: "Китай", FullName: "Китайская Народная Республика"}, {ID: 15000173, Name: "Россия", FullName: "Российская Федерация"}},
		SeasonRows:  []string{"Лето", "Зима", "Демисезон"},
		VatRows:     []string{"20%", "10%", "Без НДС"},
		TNVEDRows: []TNVEDCode{
			{Code: "0101210000", Description: "Лошади чистопородные племенные живые"},
			{Code: "4015900000", Description: "Прочие изделия из вулканизированной резины"},
			{Code: "6206100000", Description: "Блузки из шёлка"},
		},
		OKPDRows: []OKPDCode{
			{Code: "01.11.11", Description: "Пшеница твёрдая"},
			{Code: "01.11.11.110", Description: "Пшеница твёрдая прочая"},
		},
		SubjectTNVEDRows: map[int64][]SubjectTNVED{
			69: {
				{SubjectID: 69, Code: "0101210000", IsKiz: true},
				{SubjectID: 69, Code: "6206100000", IsKiz: false},
			},
			11: {
				{SubjectID: 11, Code: "6106903000", IsKiz: true},
			},
		},
		SubjectOKPDRows: map[int64][]SubjectOKPD{
			69: {{SubjectID: 69, Code: "61.06.90.300"}},
			11: {{SubjectID: 11, Code: "01.11.11"}},
		},
		SubjectIDList: []int64{69, 11},
	}
}

// SubjectIDs отдаёт mock-список предметов.
func (m *MockSource) SubjectIDs(_ context.Context) ([]int64, error) {
	if m.Err != nil {
		return nil, m.Err
	}
	return m.SubjectIDList, nil
}

func (m *MockSource) Colors(_ context.Context) ([]Color, error) {
	if m.Err != nil {
		return nil, m.Err
	}
	return m.ColorRows, nil
}

func (m *MockSource) Kinds(_ context.Context) ([]string, error) {
	if m.Err != nil {
		return nil, m.Err
	}
	return m.KindRows, nil
}

func (m *MockSource) Countries(_ context.Context) ([]Country, error) {
	if m.Err != nil {
		return nil, m.Err
	}
	return m.CountryRows, nil
}

func (m *MockSource) Seasons(_ context.Context) ([]string, error) {
	if m.Err != nil {
		return nil, m.Err
	}
	return m.SeasonRows, nil
}

func (m *MockSource) Vats(_ context.Context) ([]string, error) {
	if m.Err != nil {
		return nil, m.Err
	}
	return m.VatRows, nil
}

func (m *MockSource) TNVEDAll(_ context.Context) ([]TNVEDCode, error) {
	if m.Err != nil {
		return nil, m.Err
	}
	return m.TNVEDRows, nil
}

func (m *MockSource) OKPDAll(_ context.Context) ([]OKPDCode, error) {
	if m.Err != nil {
		return nil, m.Err
	}
	return m.OKPDRows, nil
}

func (m *MockSource) SubjectTNVED(_ context.Context, subjectID int64) ([]SubjectTNVED, error) {
	if m.Err != nil {
		return nil, m.Err
	}
	return m.SubjectTNVEDRows[subjectID], nil
}

func (m *MockSource) SubjectOKPD(_ context.Context, subjectID int64) ([]SubjectOKPD, error) {
	if m.Err != nil {
		return nil, m.Err
	}
	return m.SubjectOKPDRows[subjectID], nil
}

// ============================================================================
// DiscardWriter — no-op писатель для --mock/--dry-run и тестов домена:
// симулирует replace-семантику в памяти (глобальные таблицы и scoped-составы).
// ============================================================================

// DiscardWriter — реализация Writer без БД.
type DiscardWriter struct {
	counts Counts

	subjectTNVED map[int64]int
	subjectOKPD  map[int64]int

	// Replaces — сколько Replace-методов вызвано (для тестов/отчёта).
	Replaces int
}

var _ Writer = (*DiscardWriter)(nil)

// NewDiscardWriter создаёт no-op писатель с пустыми таблицами.
func NewDiscardWriter() *DiscardWriter {
	return &DiscardWriter{
		subjectTNVED: make(map[int64]int),
		subjectOKPD:  make(map[int64]int),
	}
}

func (w *DiscardWriter) ReplaceColors(_ context.Context, rows []Color) (int, error) {
	w.counts.Colors = int64(len(rows))
	w.Replaces++
	return len(rows), nil
}

func (w *DiscardWriter) ReplaceKinds(_ context.Context, rows []string) (int, error) {
	w.counts.Kinds = int64(len(rows))
	w.Replaces++
	return len(rows), nil
}

func (w *DiscardWriter) ReplaceCountries(_ context.Context, rows []Country) (int, error) {
	w.counts.Countries = int64(len(rows))
	w.Replaces++
	return len(rows), nil
}

func (w *DiscardWriter) ReplaceSeasons(_ context.Context, rows []string) (int, error) {
	w.counts.Seasons = int64(len(rows))
	w.Replaces++
	return len(rows), nil
}

func (w *DiscardWriter) ReplaceVats(_ context.Context, rows []string) (int, error) {
	w.counts.Vats = int64(len(rows))
	w.Replaces++
	return len(rows), nil
}

func (w *DiscardWriter) ReplaceTNVED(_ context.Context, rows []TNVEDCode) (int, error) {
	w.counts.TNVED = int64(len(rows))
	w.Replaces++
	return len(rows), nil
}

func (w *DiscardWriter) ReplaceOKPD(_ context.Context, rows []OKPDCode) (int, error) {
	w.counts.OKPD = int64(len(rows))
	w.Replaces++
	return len(rows), nil
}

func (w *DiscardWriter) ReplaceSubjectTNVED(_ context.Context, scope []int64, rows []SubjectTNVED) (int, error) {
	for _, id := range scope {
		delete(w.subjectTNVED, id)
	}
	for _, row := range rows {
		w.subjectTNVED[row.SubjectID]++
	}
	w.refreshSubjectTotals()
	w.Replaces++
	return len(rows), nil
}

func (w *DiscardWriter) ReplaceSubjectOKPD(_ context.Context, scope []int64, rows []SubjectOKPD) (int, error) {
	for _, id := range scope {
		delete(w.subjectOKPD, id)
	}
	for _, row := range rows {
		w.subjectOKPD[row.SubjectID]++
	}
	w.refreshSubjectTotals()
	w.Replaces++
	return len(rows), nil
}

func (w *DiscardWriter) refreshSubjectTotals() {
	var total int64
	for _, n := range w.subjectTNVED {
		total += int64(n)
	}
	w.counts.SubjectTNVED = total
	w.counts.SubjectTNVEDSubjects = int64(len(w.subjectTNVED))

	total = 0
	for _, n := range w.subjectOKPD {
		total += int64(n)
	}
	w.counts.SubjectOKPD = total
	w.counts.SubjectOKPDSubjects = int64(len(w.subjectOKPD))
}

// Counts отдаёт смоделированные totals.
func (w *DiscardWriter) Counts(_ context.Context) (Counts, error) {
	return w.counts, nil
}

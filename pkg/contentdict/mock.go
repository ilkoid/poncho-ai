package contentdict

import "context"

// ============================================================================
// MockSource — детерминированный источник для --mock и тестов.
// Полный цикл: ≥2 родительские категории, у каждой непустые предметы,
// у каждого предмета непустые характеристики.
// ============================================================================

// MockSource — детерминированный mock-справочник (без API).
type MockSource struct {
	ParentRows       []ParentCategoryRow
	SubjectsByParent map[int64][]SubjectRow
	CharcsBySubject  map[int64][]CharacteristicRow
}

var _ Source = (*MockSource)(nil)

// NewMockSource создаёт mock-источник с двумя категориями, четырьмя
// предметами и двумя характеристиками на предмет.
func NewMockSource() *MockSource {
	parents := []ParentCategoryRow{
		{ParentID: 101, Name: "Электроника", IsVisible: true},
		{ParentID: 202, Name: "Одежда", IsVisible: true},
	}
	subjects := map[int64][]SubjectRow{
		101: {
			{SubjectID: 105, ParentID: 101, SubjectName: "Наушники", ParentName: "Электроника"},
			{SubjectID: 106, ParentID: 101, SubjectName: "Колонки", ParentName: "Электроника"},
		},
		202: {
			{SubjectID: 210, ParentID: 202, SubjectName: "Куртки", ParentName: "Одежда"},
			{SubjectID: 211, ParentID: 202, SubjectName: "Брюки", ParentName: "Одежда"},
		},
	}
	charcs := map[int64][]CharacteristicRow{
		105: {
			{SubjectID: 105, CharcID: 54337, Name: "Размер", CharcType: 4, HasFilter: true, IsVariable: true, ExistNamedField: true},
			{SubjectID: 105, CharcID: 14177449, Name: "Цвет", UnitName: "", CharcType: 1, Popular: true},
		},
		106: {
			{SubjectID: 106, CharcID: 54337, Name: "Мощность", UnitName: "Вт", CharcType: 4},
			{SubjectID: 106, CharcID: 14177449, Name: "Цвет", CharcType: 1, Popular: true},
		},
		210: {
			{SubjectID: 210, CharcID: 54337, Name: "Размер", CharcType: 4, HasFilter: true, IsVariable: true, ExistNamedField: true},
			{SubjectID: 210, CharcID: 15001135, Name: "Сертификат", CharcType: 1},
		},
		211: {
			{SubjectID: 211, CharcID: 54337, Name: "Размер", CharcType: 4, HasFilter: true, IsVariable: true, ExistNamedField: true},
			{SubjectID: 211, CharcID: 14177449, Name: "Цвет", CharcType: 1, Popular: true},
		},
	}
	return &MockSource{ParentRows: parents, SubjectsByParent: subjects, CharcsBySubject: charcs}
}

// ParentCategories отдаёт mock-категории.
func (m *MockSource) ParentCategories(_ context.Context) ([]ParentCategoryRow, error) {
	return m.ParentRows, nil
}

// Subjects отдаёт mock-предметы категории (неизвестная → пусто, не ошибка).
func (m *MockSource) Subjects(_ context.Context, parentID int64) ([]SubjectRow, error) {
	return m.SubjectsByParent[parentID], nil
}

// Characteristics отдаёт mock-характеристики предмета.
func (m *MockSource) Characteristics(_ context.Context, subjectID int64) ([]CharacteristicRow, error) {
	return m.CharcsBySubject[subjectID], nil
}

// ============================================================================
// DiscardWriter — no-op писатель для --mock и тестов домена:
// ничего не пишет, считает строки и симулирует обновление HWM.
// ============================================================================

// DiscardWriter — реализация Writer без БД.
type DiscardWriter struct {
	HighWater HighWaterMarks

	Parents  int
	Subjects int
	Charcs   int

	ReplaceAllCalls    int
	UpsertParentsCalls int
	ScopeCalls         int
	CharcCalls         int
}

var _ Writer = (*DiscardWriter)(nil)

// NewDiscardWriter создаёт no-op писатель (HWM — нули, baseline).
func NewDiscardWriter() *DiscardWriter { return &DiscardWriter{} }

// NewDiscardWriterWithHWM создаёт no-op писатель с сидированным HWM:
// --dry-run читает HWM из БД read-only и сеет сюда, чтобы гейты полного
// прогона моделировались без записи.
func NewDiscardWriterWithHWM(h HighWaterMarks) *DiscardWriter {
	return &DiscardWriter{HighWater: h}
}

// HighWaterMarks отдаёт сидированные (или нулевые) high-water mark'и.
func (w *DiscardWriter) HighWaterMarks(_ context.Context) (HighWaterMarks, error) {
	return w.HighWater, nil
}

// ReplaceAll считает строки и «обновляет» HWM (симуляция успешной tx).
func (w *DiscardWriter) ReplaceAll(_ context.Context, parents []ParentCategoryRow, subjects []SubjectRow, charcs []CharacteristicRow, _, _, _ bool) (int, int, int, error) {
	w.ReplaceAllCalls++
	w.Parents += len(parents)
	w.Subjects += len(subjects)
	w.Charcs += len(charcs)
	w.HighWater = HighWaterMarks{
		Parents:         len(parents),
		Subjects:        len(subjects),
		Characteristics: len(charcs),
	}
	return len(parents), len(subjects), len(charcs), nil
}

// UpsertParents считает строки (HWM не трогает).
func (w *DiscardWriter) UpsertParents(_ context.Context, rows []ParentCategoryRow) (int, error) {
	w.UpsertParentsCalls++
	w.Parents += len(rows)
	return len(rows), nil
}

// ReplaceSubjectScope считает строки scope.
func (w *DiscardWriter) ReplaceSubjectScope(_ context.Context, _ []int64, subjects []SubjectRow, charcs []CharacteristicRow, _ bool) (int, int, error) {
	w.ScopeCalls++
	w.Subjects += len(subjects)
	w.Charcs += len(charcs)
	return len(subjects), len(charcs), nil
}

// ReplaceCharacteristicsBySubject считает строки добора.
func (w *DiscardWriter) ReplaceCharacteristicsBySubject(_ context.Context, _ int64, rows []CharacteristicRow, _ bool) (int, error) {
	w.CharcCalls++
	w.Charcs += len(rows)
	return len(rows), nil
}

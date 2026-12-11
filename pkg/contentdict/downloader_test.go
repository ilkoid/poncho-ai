package contentdict

import (
	"context"
	"testing"
)

// ============================================================================
// Fake Source/Writer для доменных тестов: без БД и без API.
// ============================================================================

type fakeSource struct {
	parents          []ParentCategoryRow
	subjectsByParent map[int64][]SubjectRow
	charcsBySubject  map[int64][]CharacteristicRow

	// emptySubjectCalls/emptyCharcCalls — сколько первых вызовов вернут пусто.
	emptySubjectCalls map[int64]int
	emptyCharcCalls   map[int64]int

	subjectCalls map[int64]int
	charcCalls   map[int64]int

	parentsCalls int
	err          error
}

func newFakeSource() *fakeSource {
	return &fakeSource{
		subjectsByParent:  make(map[int64][]SubjectRow),
		charcsBySubject:   make(map[int64][]CharacteristicRow),
		emptySubjectCalls: make(map[int64]int),
		emptyCharcCalls:   make(map[int64]int),
		subjectCalls:      make(map[int64]int),
		charcCalls:        make(map[int64]int),
	}
}

func (f *fakeSource) ParentCategories(ctx context.Context) ([]ParentCategoryRow, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if f.err != nil {
		return nil, f.err
	}
	f.parentsCalls++
	return f.parents, nil
}

func (f *fakeSource) Subjects(ctx context.Context, parentID int64) ([]SubjectRow, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if f.err != nil {
		return nil, f.err
	}
	f.subjectCalls[parentID]++
	if f.emptySubjectCalls[parentID] > 0 {
		f.emptySubjectCalls[parentID]--
		return nil, nil
	}
	return f.subjectsByParent[parentID], nil
}

func (f *fakeSource) Characteristics(ctx context.Context, subjectID int64) ([]CharacteristicRow, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if f.err != nil {
		return nil, f.err
	}
	f.charcCalls[subjectID]++
	if f.emptyCharcCalls[subjectID] > 0 {
		f.emptyCharcCalls[subjectID]--
		return nil, nil
	}
	return f.charcsBySubject[subjectID], nil
}

func (f *fakeSource) totalSubjectCalls() int {
	total := 0
	for _, n := range f.subjectCalls {
		total += n
	}
	return total
}

func (f *fakeSource) totalCharcCalls() int {
	total := 0
	for _, n := range f.charcCalls {
		total += n
	}
	return total
}

type replaceAllCall struct {
	parents          []ParentCategoryRow
	subjects         []SubjectRow
	charcs           []CharacteristicRow
	forceFull        bool
	skipSubjectsGate bool
	skipCharcsGate   bool
}

type scopeCall struct {
	parentIDs   []int64
	subjects    []SubjectRow
	charcs      []CharacteristicRow
	allowShrink bool
}

type charcCall struct {
	subjectID   int64
	rows        []CharacteristicRow
	allowShrink bool
}

type fakeWriter struct {
	hwm HighWaterMarks

	replaceAllCalls   []replaceAllCall
	upsertParentCalls [][]ParentCategoryRow
	scopeCalls        []scopeCall
	charcCalls        []charcCall

	err error
}

func (w *fakeWriter) HighWaterMarks(_ context.Context) (HighWaterMarks, error) {
	return w.hwm, w.err
}

func (w *fakeWriter) ReplaceAll(_ context.Context, parents []ParentCategoryRow, subjects []SubjectRow, charcs []CharacteristicRow, forceFull, skipSubjectsGate, skipCharcsGate bool) (int, int, int, error) {
	w.replaceAllCalls = append(w.replaceAllCalls, replaceAllCall{
		parents: parents, subjects: subjects, charcs: charcs,
		forceFull: forceFull, skipSubjectsGate: skipSubjectsGate, skipCharcsGate: skipCharcsGate,
	})
	if w.err != nil {
		return 0, 0, 0, w.err
	}
	w.hwm = HighWaterMarks{Parents: len(parents), Subjects: len(subjects), Characteristics: len(charcs)}
	return len(parents), len(subjects), len(charcs), nil
}

func (w *fakeWriter) UpsertParents(_ context.Context, rows []ParentCategoryRow) (int, error) {
	w.upsertParentCalls = append(w.upsertParentCalls, rows)
	if w.err != nil {
		return 0, w.err
	}
	return len(rows), nil
}

func (w *fakeWriter) ReplaceSubjectScope(_ context.Context, parentIDs []int64, subjects []SubjectRow, charcs []CharacteristicRow, allowShrink bool) (int, int, error) {
	w.scopeCalls = append(w.scopeCalls, scopeCall{
		parentIDs: parentIDs, subjects: subjects, charcs: charcs, allowShrink: allowShrink,
	})
	if w.err != nil {
		return 0, 0, w.err
	}
	return len(subjects), len(charcs), nil
}

func (w *fakeWriter) ReplaceCharacteristicsBySubject(_ context.Context, subjectID int64, rows []CharacteristicRow, allowShrink bool) (int, error) {
	w.charcCalls = append(w.charcCalls, charcCall{subjectID: subjectID, rows: rows, allowShrink: allowShrink})
	if w.err != nil {
		return 0, w.err
	}
	return len(rows), nil
}

// ============================================================================
// Построители тестовых данных.
// ============================================================================

// parentsRange — parent IDs [from..to].
func parentsRange(from, to int64) []ParentCategoryRow {
	out := make([]ParentCategoryRow, 0, to-from+1)
	for id := from; id <= to; id++ {
		out = append(out, ParentCategoryRow{ParentID: id, Name: "cat", IsVisible: true})
	}
	return out
}

// fillOnePerParent — каждому родителю один предмет (id = 1000+parentID) с
// одной характеристикой (id = 5000+subjectID). Возвращает наполненный source.
func fillOnePerParent(src *fakeSource, parents []ParentCategoryRow) {
	for _, p := range parents {
		sid := 1000 + p.ParentID
		src.subjectsByParent[p.ParentID] = []SubjectRow{
			{SubjectID: sid, ParentID: p.ParentID, SubjectName: "sub", ParentName: p.Name},
		}
		src.charcsBySubject[sid] = []CharacteristicRow{
			{SubjectID: sid, CharcID: 5000 + sid, Name: "charc", CharcType: 4},
		}
	}
}

func runDownloader(t *testing.T, src Source, w Writer, opts DownloadOptions) (*DownloadResult, error) {
	t.Helper()
	dl, err := NewDownloader(src, w, opts)
	if err != nil {
		t.Fatalf("NewDownloader: %v", err)
	}
	return dl.Run(context.Background())
}

// ============================================================================
// 1–17: кейсы §10 плана.
// ============================================================================

// #1: родительский HWM=100, N_parents=90 → стоп до скачивания, ноль записей.
func TestFullRunUsesHighWaterNotCount(t *testing.T) {
	src := newFakeSource()
	src.parents = parentsRange(1, 90)
	fillOnePerParent(src, src.parents)
	w := &fakeWriter{hwm: HighWaterMarks{Parents: 100}}

	res, err := runDownloader(t, src, w, DownloadOptions{})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !res.StoppedOnHighWater {
		t.Fatalf("StoppedOnHighWater = false, want true")
	}
	if len(w.replaceAllCalls) != 0 {
		t.Fatalf("ReplaceAll вызван %d раз, want 0", len(w.replaceAllCalls))
	}
	if got := src.totalSubjectCalls(); got != 0 {
		t.Fatalf("предметы скачивались (%d вызовов) до родительского гейта", got)
	}
	if res.ParentsWritten != 0 {
		t.Fatalf("ParentsWritten = %d, want 0", res.ParentsWritten)
	}
}

// #2: H_parents=90, H суб-measure=0 → срез 100 проходит, ReplaceAll + HWM 100.
func TestFullRunHighWaterAllowsAndRaises(t *testing.T) {
	src := newFakeSource()
	src.parents = parentsRange(1, 100)
	fillOnePerParent(src, src.parents)
	w := &fakeWriter{hwm: HighWaterMarks{Parents: 90}}

	res, err := runDownloader(t, src, w, DownloadOptions{})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.StoppedOnHighWater {
		t.Fatalf("StoppedOnHighWater = true, want false")
	}
	if len(w.replaceAllCalls) != 1 {
		t.Fatalf("ReplaceAll вызван %d раз, want 1", len(w.replaceAllCalls))
	}
	if len(w.replaceAllCalls[0].parents) != 100 {
		t.Fatalf("parents в ReplaceAll = %d, want 100", len(w.replaceAllCalls[0].parents))
	}
	if res.HighWater != (HighWaterMarks{Parents: 100, Subjects: 100, Characteristics: 100}) {
		t.Fatalf("HighWater = %+v, want 100/100/100", res.HighWater)
	}
}

// #3: H=0, срез 80 → ReplaceAll, BaselineSet=true.
func TestFirstFullRunSetsBaseline(t *testing.T) {
	src := newFakeSource()
	src.parents = parentsRange(1, 80)
	fillOnePerParent(src, src.parents)
	w := &fakeWriter{}

	res, err := runDownloader(t, src, w, DownloadOptions{})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !res.BaselineSet {
		t.Fatalf("BaselineSet = false, want true")
	}
	if len(w.replaceAllCalls) != 1 {
		t.Fatalf("ReplaceAll вызван %d раз, want 1", len(w.replaceAllCalls))
	}
}

// #4: два частичных снапшота 41 и 81 → только ReplaceSubjectScope, ReplaceAll
// (а значит и HWM) не вызывается ни разу.
func TestPartialRunTwoSnapshots41Then81NoGlobalDeletes(t *testing.T) {
	src := newFakeSource()
	src.parents = []ParentCategoryRow{{ParentID: 10}, {ParentID: 20}}
	subjects10 := make([]SubjectRow, 0, 41)
	for i := int64(1); i <= 41; i++ {
		subjects10 = append(subjects10, SubjectRow{SubjectID: 100 + i, ParentID: 10})
	}
	subjects20 := make([]SubjectRow, 0, 81)
	for i := int64(1); i <= 81; i++ {
		subjects20 = append(subjects20, SubjectRow{SubjectID: 200 + i, ParentID: 20})
	}
	src.subjectsByParent[10] = subjects10
	src.subjectsByParent[20] = subjects20
	for _, s := range append(append([]SubjectRow{}, subjects10...), subjects20...) {
		src.charcsBySubject[s.SubjectID] = []CharacteristicRow{{SubjectID: s.SubjectID, CharcID: 1}}
	}
	w := &fakeWriter{}

	if _, err := runDownloader(t, src, w, DownloadOptions{ParentIDs: []int64{10}}); err != nil {
		t.Fatalf("Run [10]: %v", err)
	}
	if _, err := runDownloader(t, src, w, DownloadOptions{ParentIDs: []int64{20}}); err != nil {
		t.Fatalf("Run [20]: %v", err)
	}

	if len(w.replaceAllCalls) != 0 {
		t.Fatalf("ReplaceAll вызван %d раз, want 0 (HWM пишется только в ReplaceAll)", len(w.replaceAllCalls))
	}
	if len(w.scopeCalls) != 2 {
		t.Fatalf("ReplaceSubjectScope вызван %d раз, want 2", len(w.scopeCalls))
	}
	if len(w.scopeCalls[0].parentIDs) != 1 || w.scopeCalls[0].parentIDs[0] != 10 || len(w.scopeCalls[0].subjects) != 41 {
		t.Fatalf("scope #1 = %+v, want parentIDs=[10] subjects=41", w.scopeCalls[0])
	}
	if len(w.scopeCalls[1].parentIDs) != 1 || w.scopeCalls[1].parentIDs[0] != 20 || len(w.scopeCalls[1].subjects) != 81 {
		t.Fatalf("scope #2 = %+v, want parentIDs=[20] subjects=81", w.scopeCalls[1])
	}
	if w.hwm != (HighWaterMarks{}) {
		t.Fatalf("HWM частичным прогоном изменён: %+v", w.hwm)
	}
}

// #5: пустой charcs предмета 3 раза → ошибка, ноль записей.
func TestFullRunEmptyCharacteristicsRetriesThenAborts(t *testing.T) {
	src := newFakeSource()
	src.parents = []ParentCategoryRow{{ParentID: 1}}
	src.subjectsByParent[1] = []SubjectRow{{SubjectID: 5, ParentID: 1}}
	// charcsBySubject[5] не задан → пусто всегда.
	w := &fakeWriter{}

	res, err := runDownloader(t, src, w, DownloadOptions{})
	if err == nil {
		t.Fatalf("Run: want error, got nil (res=%+v)", res)
	}
	if got := src.charcCalls[5]; got != 3 {
		t.Fatalf("charcs вызван %d раз, want 3", got)
	}
	if len(w.replaceAllCalls) != 0 {
		t.Fatalf("ReplaceAll вызван %d раз, want 0", len(w.replaceAllCalls))
	}
	if res.Errors == 0 {
		t.Fatalf("res.Errors = 0, want > 0 (addErr)")
	}
}

// #6: пусто всегда + AllowEmptyCharcs → без ошибки, EmptyCharcsSubjects++;
// ReplaceAll с skipCharcsGate=true, skipSubjectsGate=false, forceFull=false.
func TestFullRunEmptyCharacteristicsAllowFlag(t *testing.T) {
	src := newFakeSource()
	src.parents = []ParentCategoryRow{{ParentID: 1}}
	src.subjectsByParent[1] = []SubjectRow{{SubjectID: 5, ParentID: 1}, {SubjectID: 6, ParentID: 1}}
	// предмет 5 — пусто всегда; предмет 6 — одна характеристика (глобальный
	// guard «0 характеристик» иначе остановил бы прогон).
	src.charcsBySubject[6] = []CharacteristicRow{{SubjectID: 6, CharcID: 1}}
	w := &fakeWriter{hwm: HighWaterMarks{Subjects: 2, Characteristics: 10}}

	res, err := runDownloader(t, src, w, DownloadOptions{AllowEmptyCharcs: true})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.EmptyCharcsSubjects != 1 {
		t.Fatalf("EmptyCharcsSubjects = %d, want 1", res.EmptyCharcsSubjects)
	}
	if len(w.replaceAllCalls) != 1 {
		t.Fatalf("ReplaceAll вызван %d раз, want 1", len(w.replaceAllCalls))
	}
	call := w.replaceAllCalls[0]
	if !call.skipCharcsGate || call.skipSubjectsGate || call.forceFull {
		t.Fatalf("skip-флаги ReplaceAll = subjects:%v charcs:%v forceFull:%v, want false/true/false",
			call.skipSubjectsGate, call.skipCharcsGate, call.forceFull)
	}
}

// #7: H_subjects=100, скачано 90 → стоп ПОСЛЕ скачивания, ноль записей.
func TestFullRunSubjectsGateAfterFetch(t *testing.T) {
	src := newFakeSource()
	src.parents = []ParentCategoryRow{{ParentID: 1}}
	subjects := make([]SubjectRow, 0, 90)
	for i := int64(1); i <= 90; i++ {
		subjects = append(subjects, SubjectRow{SubjectID: i, ParentID: 1})
	}
	src.subjectsByParent[1] = subjects
	for _, s := range subjects {
		src.charcsBySubject[s.SubjectID] = []CharacteristicRow{{SubjectID: s.SubjectID, CharcID: 1}}
	}
	w := &fakeWriter{hwm: HighWaterMarks{Parents: 1, Subjects: 100}}

	res, err := runDownloader(t, src, w, DownloadOptions{})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !res.StoppedOnHighWater {
		t.Fatalf("StoppedOnHighWater = false, want true")
	}
	if src.totalSubjectCalls() == 0 {
		t.Fatalf("предметы не скачивались — гейт должен стоять ПОСЛЕ скачивания")
	}
	if len(w.replaceAllCalls) != 0 {
		t.Fatalf("ReplaceAll вызван %d раз, want 0", len(w.replaceAllCalls))
	}
}

// #8: DiscardWriter с родительским HWM>N → стоп, ReplaceAll не вызван.
func TestDryRunSeededHWMStops(t *testing.T) {
	src := newFakeSource()
	src.parents = parentsRange(1, 90)
	fillOnePerParent(src, src.parents)
	w := NewDiscardWriterWithHWM(HighWaterMarks{Parents: 100})

	res, err := runDownloader(t, src, w, DownloadOptions{})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !res.StoppedOnHighWater {
		t.Fatalf("StoppedOnHighWater = false, want true")
	}
	if w.ReplaceAllCalls != 0 {
		t.Fatalf("DiscardWriter.ReplaceAllCalls = %d, want 0", w.ReplaceAllCalls)
	}
}

// #9: пустые parents/subjects/characteristics → нет записей.
func TestEmptyAnswerNoWrite(t *testing.T) {
	t.Run("parents", func(t *testing.T) {
		src := newFakeSource()
		w := &fakeWriter{}
		if _, err := runDownloader(t, src, w, DownloadOptions{}); err == nil {
			t.Fatalf("Run: want error on empty parents")
		}
		if len(w.replaceAllCalls) != 0 || len(w.upsertParentCalls) != 0 || len(w.scopeCalls) != 0 {
			t.Fatalf("писатель вызван при пустом ответе parents")
		}
	})

	t.Run("subjects", func(t *testing.T) {
		src := newFakeSource()
		src.parents = []ParentCategoryRow{{ParentID: 1}}
		w := &fakeWriter{}
		if _, err := runDownloader(t, src, w, DownloadOptions{}); err == nil {
			t.Fatalf("Run: want error on empty subjects")
		}
		if len(w.replaceAllCalls) != 0 {
			t.Fatalf("ReplaceAll вызван при пустом ответе subjects")
		}
	})

	t.Run("characteristics", func(t *testing.T) {
		src := newFakeSource()
		src.parents = []ParentCategoryRow{{ParentID: 1}}
		src.subjectsByParent[1] = []SubjectRow{{SubjectID: 5, ParentID: 1}}
		w := &fakeWriter{}
		if _, err := runDownloader(t, src, w, DownloadOptions{}); err == nil {
			t.Fatalf("Run: want error on empty characteristics")
		}
		if len(w.replaceAllCalls) != 0 {
			t.Fatalf("ReplaceAll вызван при пустом ответе characteristics")
		}
	})
}

// #10: MockSource + DiscardWriter проходят полный цикл.
func TestMockDiscardWriterFullCycle(t *testing.T) {
	w := NewDiscardWriter()
	res, err := runDownloader(t, NewMockSource(), w, DownloadOptions{})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.ParentsWritten != 2 || res.SubjectsWritten != 4 || res.CharcsWritten != 8 {
		t.Fatalf("mock-цикл: parents=%d subjects=%d charcs=%d, want 2/4/8",
			res.ParentsWritten, res.SubjectsWritten, res.CharcsWritten)
	}
	if w.ReplaceAllCalls != 1 {
		t.Fatalf("ReplaceAllCalls = %d, want 1", w.ReplaceAllCalls)
	}
}

// #11: отмена ctx на выборке → без записи.
func TestContextCancel(t *testing.T) {
	src := newFakeSource()
	w := &fakeWriter{}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	dl, err := NewDownloader(src, w, DownloadOptions{})
	if err != nil {
		t.Fatalf("NewDownloader: %v", err)
	}
	if _, err := dl.Run(ctx); err == nil {
		t.Fatalf("Run: want ctx error")
	}
	if len(w.replaceAllCalls) != 0 || len(w.upsertParentCalls) != 0 || len(w.scopeCalls) != 0 || len(w.charcCalls) != 0 {
		t.Fatalf("писатель вызван после отмены ctx")
	}
}

// #12: переезд S A→B в частичном прогоне: ровно один ReplaceSubjectScope с
// корректным scope; в вызове только новые характеристики.
func TestPartialSubjectMovedAcrossParents(t *testing.T) {
	src := newFakeSource()
	src.parents = []ParentCategoryRow{{ParentID: 202, Name: "B"}}
	src.subjectsByParent[202] = []SubjectRow{{SubjectID: 999, ParentID: 202, SubjectName: "S"}}
	newCharcs := []CharacteristicRow{
		{SubjectID: 999, CharcID: 2},
		{SubjectID: 999, CharcID: 3},
	}
	src.charcsBySubject[999] = newCharcs
	w := &fakeWriter{}

	if _, err := runDownloader(t, src, w, DownloadOptions{ParentIDs: []int64{202}}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(w.scopeCalls) != 1 {
		t.Fatalf("ReplaceSubjectScope вызван %d раз, want 1", len(w.scopeCalls))
	}
	call := w.scopeCalls[0]
	if len(call.parentIDs) != 1 || call.parentIDs[0] != 202 {
		t.Fatalf("parentIDs = %v, want [202]", call.parentIDs)
	}
	if len(call.subjects) != 1 || call.subjects[0].SubjectID != 999 || call.subjects[0].ParentID != 202 {
		t.Fatalf("subjects = %+v, want [S(999) под 202]", call.subjects)
	}
	if len(call.charcs) != 2 {
		t.Fatalf("charcs = %d, want 2 (только новый набор)", len(call.charcs))
	}
}

// #13: AllowShrink пробрасывается в оба scoped-писателя без искажений.
func TestPartialShrinkFlagForwarded(t *testing.T) {
	src := newFakeSource()
	src.parents = []ParentCategoryRow{{ParentID: 1}}
	src.subjectsByParent[1] = []SubjectRow{{SubjectID: 5, ParentID: 1}}
	src.charcsBySubject[5] = []CharacteristicRow{{SubjectID: 5, CharcID: 1}}
	w := &fakeWriter{}

	if _, err := runDownloader(t, src, w, DownloadOptions{ParentIDs: []int64{1}, AllowShrink: true}); err != nil {
		t.Fatalf("Run category: %v", err)
	}
	if len(w.scopeCalls) != 1 || !w.scopeCalls[0].allowShrink {
		t.Fatalf("scope allowShrink = %v, want true", w.scopeCalls)
	}
	if len(w.scopeCalls[0].parentIDs) != 1 || w.scopeCalls[0].parentIDs[0] != 1 {
		t.Fatalf("scope parentIDs искажены: %v", w.scopeCalls[0].parentIDs)
	}

	if _, err := runDownloader(t, src, w, DownloadOptions{SubjectIDs: []int64{5}, AllowShrink: true}); err != nil {
		t.Fatalf("Run subject collect: %v", err)
	}
	if len(w.charcCalls) != 1 || !w.charcCalls[0].allowShrink {
		t.Fatalf("charcs allowShrink = %v, want true", w.charcCalls)
	}
	if w.charcCalls[0].subjectID != 5 {
		t.Fatalf("charcs subjectID = %d, want 5", w.charcCalls[0].subjectID)
	}
}

// #14: пустая категория + AllowEmptySubjects в полном прогоне → оба skip в
// ReplaceAll; контр-кейс без флага → addErr/стоп, ноль записей.
func TestFullRunEmptySubjectsSetsBothSkips(t *testing.T) {
	build := func() (*fakeSource, *fakeWriter) {
		src := newFakeSource()
		src.parents = parentsRange(1, 100)
		// Категория 1 пуста всегда; остальные — по одному предмету с charc.
		for _, p := range src.parents[1:] {
			sid := 1000 + p.ParentID
			src.subjectsByParent[p.ParentID] = []SubjectRow{{SubjectID: sid, ParentID: p.ParentID}}
			src.charcsBySubject[sid] = []CharacteristicRow{{SubjectID: sid, CharcID: 1}}
		}
		return src, &fakeWriter{hwm: HighWaterMarks{Parents: 100, Subjects: 100, Characteristics: 100}}
	}

	t.Run("allow", func(t *testing.T) {
		src, w := build()
		res, err := runDownloader(t, src, w, DownloadOptions{AllowEmptySubjects: true})
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
		if res.EmptySubjectsParents != 1 {
			t.Fatalf("EmptySubjectsParents = %d, want 1", res.EmptySubjectsParents)
		}
		if len(w.replaceAllCalls) != 1 {
			t.Fatalf("ReplaceAll вызван %d раз, want 1", len(w.replaceAllCalls))
		}
		call := w.replaceAllCalls[0]
		if !call.skipSubjectsGate || !call.skipCharcsGate || call.forceFull {
			t.Fatalf("skip-флаги = subjects:%v charcs:%v forceFull:%v, want true/true/false",
				call.skipSubjectsGate, call.skipCharcsGate, call.forceFull)
		}
	})

	t.Run("no allow", func(t *testing.T) {
		src, w := build()
		res, err := runDownloader(t, src, w, DownloadOptions{})
		if err == nil {
			t.Fatalf("Run: want error on empty subjects without allow (res=%+v)", res)
		}
		if res.Errors == 0 {
			t.Fatalf("res.Errors = 0, want > 0")
		}
		if len(w.replaceAllCalls) != 0 {
			t.Fatalf("ReplaceAll вызван %d раз, want 0", len(w.replaceAllCalls))
		}
	})
}

// #15: dedup в Downloader: subjects и charcs дедупятся до вызова писателя,
// весь scope — ОДНИМ ReplaceSubjectScope; конфликтующий parent_id — ошибка без
// вызовов писателя.
func TestDownloaderDedupsAndPassesScopeInOneCall(t *testing.T) {
	t.Run("dedup", func(t *testing.T) {
		src := newFakeSource()
		src.parents = []ParentCategoryRow{{ParentID: 1}, {ParentID: 2}}
		src.subjectsByParent[1] = []SubjectRow{
			{SubjectID: 11, ParentID: 1},
			{SubjectID: 12, ParentID: 1},
			{SubjectID: 11, ParentID: 1}, // одинаковый дубль — first-wins
		}
		src.subjectsByParent[2] = []SubjectRow{{SubjectID: 13, ParentID: 2}}
		src.charcsBySubject[11] = []CharacteristicRow{{SubjectID: 11, CharcID: 1}, {SubjectID: 11, CharcID: 1}}
		src.charcsBySubject[12] = []CharacteristicRow{{SubjectID: 12, CharcID: 2}}
		src.charcsBySubject[13] = []CharacteristicRow{{SubjectID: 13, CharcID: 3}}
		w := &fakeWriter{}

		res, err := runDownloader(t, src, w, DownloadOptions{ParentIDs: []int64{1, 2}})
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
		if len(w.scopeCalls) != 1 {
			t.Fatalf("ReplaceSubjectScope вызван %d раз, want 1", len(w.scopeCalls))
		}
		call := w.scopeCalls[0]
		if len(call.parentIDs) != 2 {
			t.Fatalf("parentIDs = %v, want [1 2]", call.parentIDs)
		}
		if len(call.subjects) != 3 {
			t.Fatalf("subjects post-dedup = %d, want 3", len(call.subjects))
		}
		if len(call.charcs) != 3 {
			t.Fatalf("charcs post-dedup = %d, want 3", len(call.charcs))
		}
		if res.SubjectsWritten != 3 || res.CharcsWritten != 3 {
			t.Fatalf("счётчики = %d/%d, want 3/3 (post-dedup)", res.SubjectsWritten, res.CharcsWritten)
		}
	})

	t.Run("conflicting parent", func(t *testing.T) {
		src := newFakeSource()
		src.parents = []ParentCategoryRow{{ParentID: 1}, {ParentID: 2}}
		src.subjectsByParent[1] = []SubjectRow{{SubjectID: 9, ParentID: 1}}
		src.subjectsByParent[2] = []SubjectRow{{SubjectID: 9, ParentID: 2}}
		src.charcsBySubject[9] = []CharacteristicRow{{SubjectID: 9, CharcID: 1}}
		w := &fakeWriter{}

		if _, err := runDownloader(t, src, w, DownloadOptions{ParentIDs: []int64{1, 2}}); err == nil {
			t.Fatalf("Run: want error on conflicting subject_id parents")
		}
		if len(w.upsertParentCalls) != 0 || len(w.scopeCalls) != 0 {
			t.Fatalf("писатель вызван при конфликтующем дубле")
		}
	})
}

// #16: multi-parent AllowEmptySubjects исключает принятую-пустую категорию из
// scope (старые строки остаются); контр-кейс без флага — стоп.
func TestPartialMultiParentEmptySubjectsExcludesCategory(t *testing.T) {
	build := func() (*fakeSource, *fakeWriter) {
		src := newFakeSource()
		src.parents = []ParentCategoryRow{{ParentID: 1}, {ParentID: 2}}
		src.subjectsByParent[1] = []SubjectRow{{SubjectID: 11, ParentID: 1}}
		src.charcsBySubject[11] = []CharacteristicRow{{SubjectID: 11, CharcID: 1}}
		// parent 2 — пусто всегда.
		return src, &fakeWriter{}
	}

	t.Run("excluded", func(t *testing.T) {
		src, w := build()
		res, err := runDownloader(t, src, w, DownloadOptions{ParentIDs: []int64{1, 2}, AllowEmptySubjects: true})
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
		if res.EmptySubjectsParents != 1 {
			t.Fatalf("EmptySubjectsParents = %d, want 1", res.EmptySubjectsParents)
		}
		if len(w.upsertParentCalls) != 1 || len(w.upsertParentCalls[0]) != 2 {
			t.Fatalf("UpsertParents должен получить обе выбранные категории: %+v", w.upsertParentCalls)
		}
		if len(w.scopeCalls) != 1 {
			t.Fatalf("ReplaceSubjectScope вызван %d раз, want 1", len(w.scopeCalls))
		}
		if len(w.scopeCalls[0].parentIDs) != 1 || w.scopeCalls[0].parentIDs[0] != 1 {
			t.Fatalf("scope parentIDs = %v, want [1] (категория 2 исключена)", w.scopeCalls[0].parentIDs)
		}
	})

	t.Run("no allow", func(t *testing.T) {
		src, w := build()
		res, err := runDownloader(t, src, w, DownloadOptions{ParentIDs: []int64{1, 2}})
		if err == nil {
			t.Fatalf("Run: want error on empty subjects without allow (res=%+v)", res)
		}
		if len(w.upsertParentCalls) != 0 || len(w.scopeCalls) != 0 {
			t.Fatalf("писатель вызван при пустоте без allow")
		}
	})
}

// #17: непустые parent_ids и subject_ids одновременно → ошибка ДО любых
// вызовов Source/Writer.
func TestParentAndSubjectIDsCombinedRejected(t *testing.T) {
	src := newFakeSource()
	w := &fakeWriter{}

	_, err := runDownloader(t, src, w, DownloadOptions{ParentIDs: []int64{1}, SubjectIDs: []int64{5}})
	if err == nil {
		t.Fatalf("Run: want error on parent_ids+subject_ids combination")
	}
	if src.parentsCalls != 0 || src.totalSubjectCalls() != 0 || src.totalCharcCalls() != 0 {
		t.Fatalf("Source вызван до проверки несовместимости: parents=%d subjects=%d charcs=%d",
			src.parentsCalls, src.totalSubjectCalls(), src.totalCharcCalls())
	}
	if len(w.replaceAllCalls) != 0 || len(w.upsertParentCalls) != 0 || len(w.scopeCalls) != 0 || len(w.charcCalls) != 0 {
		t.Fatalf("Writer вызван до проверки несовместимости")
	}
}

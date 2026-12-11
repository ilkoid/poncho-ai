package contentdirs

import (
	"context"
	"errors"
	"testing"
)

// ============================================================================
// Fake Source/Writer для доменных тестов: без БД и без API.
// ============================================================================

type fakeSource struct {
	calls map[string]int
	errs  map[string][]error // последовательность ошибок на метод/предмет

	colors    []Color
	kinds     []string
	countries []Country
	seasons   []string
	vats      []string
	tnved     []TNVEDCode
	okpd      []OKPDCode

	subjectTNVED map[int64][]SubjectTNVED
	subjectOKPD  map[int64][]SubjectOKPD

	listerIDs []int64
	listerErr error
}

func newFakeSource() *fakeSource {
	return &fakeSource{
		calls:        make(map[string]int),
		errs:         make(map[string][]error),
		subjectTNVED: make(map[int64][]SubjectTNVED),
		subjectOKPD:  make(map[int64][]SubjectOKPD),
	}
}

// hit считает вызов и снимает следующую ошибку из очереди метода (если есть).
func (f *fakeSource) hit(key string) error {
	f.calls[key]++
	seq := f.errs[key]
	if len(seq) == 0 {
		return nil
	}
	f.errs[key] = seq[1:]
	return seq[0]
}

func (f *fakeSource) Colors(_ context.Context) ([]Color, error) {
	if err := f.hit("colors"); err != nil {
		return nil, err
	}
	return f.colors, nil
}

func (f *fakeSource) Kinds(_ context.Context) ([]string, error) {
	if err := f.hit("kinds"); err != nil {
		return nil, err
	}
	return f.kinds, nil
}

func (f *fakeSource) Countries(_ context.Context) ([]Country, error) {
	if err := f.hit("countries"); err != nil {
		return nil, err
	}
	return f.countries, nil
}

func (f *fakeSource) Seasons(_ context.Context) ([]string, error) {
	if err := f.hit("seasons"); err != nil {
		return nil, err
	}
	return f.seasons, nil
}

func (f *fakeSource) Vats(_ context.Context) ([]string, error) {
	if err := f.hit("vat"); err != nil {
		return nil, err
	}
	return f.vats, nil
}

func (f *fakeSource) TNVEDAll(_ context.Context) ([]TNVEDCode, error) {
	if err := f.hit("tnved_all"); err != nil {
		return nil, err
	}
	return f.tnved, nil
}

func (f *fakeSource) OKPDAll(_ context.Context) ([]OKPDCode, error) {
	if err := f.hit("okpd_all"); err != nil {
		return nil, err
	}
	return f.okpd, nil
}

func (f *fakeSource) SubjectTNVED(_ context.Context, subjectID int64) ([]SubjectTNVED, error) {
	if err := f.hit("tnved:" + itoa(subjectID)); err != nil {
		return nil, err
	}
	return f.subjectTNVED[subjectID], nil
}

func (f *fakeSource) SubjectOKPD(_ context.Context, subjectID int64) ([]SubjectOKPD, error) {
	if err := f.hit("okpd:" + itoa(subjectID)); err != nil {
		return nil, err
	}
	return f.subjectOKPD[subjectID], nil
}

func (f *fakeSource) SubjectIDs(_ context.Context) ([]int64, error) {
	if f.listerErr != nil {
		return nil, f.listerErr
	}
	return f.listerIDs, nil
}

func (f *fakeSource) callCount(key string) int { return f.calls[key] }

func (f *fakeSource) totalCalls() int {
	total := 0
	for _, n := range f.calls {
		total += n
	}
	return total
}

// itoa — локальный форматтер (без strconv в тесте не нужен).
func itoa(v int64) string {
	if v == 0 {
		return "0"
	}
	neg := v < 0
	if neg {
		v = -v
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

type fakeWriter struct {
	calls map[string]int

	colors    []Color
	kinds     []string
	countries []Country
	seasons   []string
	vats      []string
	tnved     []TNVEDCode
	okpd      []OKPDCode

	subjectTNVEDScope []int64
	subjectTNVEDRows  []SubjectTNVED
	subjectOKPDScope  []int64
	subjectOKPDRows   []SubjectOKPD

	err error
}

func newFakeWriter() *fakeWriter {
	return &fakeWriter{calls: make(map[string]int)}
}

func (w *fakeWriter) callCount(key string) int { return w.calls[key] }

func (w *fakeWriter) ReplaceColors(_ context.Context, rows []Color) (int, error) {
	w.calls["colors"]++
	if w.err != nil {
		return 0, w.err
	}
	w.colors = rows
	return len(rows), nil
}

func (w *fakeWriter) ReplaceKinds(_ context.Context, rows []string) (int, error) {
	w.calls["kinds"]++
	if w.err != nil {
		return 0, w.err
	}
	w.kinds = rows
	return len(rows), nil
}

func (w *fakeWriter) ReplaceCountries(_ context.Context, rows []Country) (int, error) {
	w.calls["countries"]++
	if w.err != nil {
		return 0, w.err
	}
	w.countries = rows
	return len(rows), nil
}

func (w *fakeWriter) ReplaceSeasons(_ context.Context, rows []string) (int, error) {
	w.calls["seasons"]++
	if w.err != nil {
		return 0, w.err
	}
	w.seasons = rows
	return len(rows), nil
}

func (w *fakeWriter) ReplaceVats(_ context.Context, rows []string) (int, error) {
	w.calls["vat"]++
	if w.err != nil {
		return 0, w.err
	}
	w.vats = rows
	return len(rows), nil
}

func (w *fakeWriter) ReplaceTNVED(_ context.Context, rows []TNVEDCode) (int, error) {
	w.calls["tnved_all"]++
	if w.err != nil {
		return 0, w.err
	}
	w.tnved = rows
	return len(rows), nil
}

func (w *fakeWriter) ReplaceOKPD(_ context.Context, rows []OKPDCode) (int, error) {
	w.calls["okpd_all"]++
	if w.err != nil {
		return 0, w.err
	}
	w.okpd = rows
	return len(rows), nil
}

func (w *fakeWriter) ReplaceSubjectTNVED(_ context.Context, scope []int64, rows []SubjectTNVED) (int, error) {
	w.calls["tnved_subjects"]++
	if w.err != nil {
		return 0, w.err
	}
	w.subjectTNVEDScope = scope
	w.subjectTNVEDRows = rows
	return len(rows), nil
}

func (w *fakeWriter) ReplaceSubjectOKPD(_ context.Context, scope []int64, rows []SubjectOKPD) (int, error) {
	w.calls["okpd_subjects"]++
	if w.err != nil {
		return 0, w.err
	}
	w.subjectOKPDScope = scope
	w.subjectOKPDRows = rows
	return len(rows), nil
}

func (w *fakeWriter) Counts(_ context.Context) (Counts, error) {
	if w.err != nil {
		return Counts{}, w.err
	}
	c := Counts{
		Colors:    int64(len(w.colors)),
		Kinds:     int64(len(w.kinds)),
		Countries: int64(len(w.countries)),
		Seasons:   int64(len(w.seasons)),
		Vats:      int64(len(w.vats)),
		TNVED:     int64(len(w.tnved)),
		OKPD:      int64(len(w.okpd)),
	}
	if w.subjectTNVEDScope != nil {
		c.SubjectTNVED = int64(len(w.subjectTNVEDRows))
		c.SubjectTNVEDSubjects = int64(len(w.subjectTNVEDScope))
	}
	if w.subjectOKPDScope != nil {
		c.SubjectOKPD = int64(len(w.subjectOKPDRows))
		c.SubjectOKPDSubjects = int64(len(w.subjectOKPDScope))
	}
	return c, nil
}

// ============================================================================
// Построители тестовых данных.
// ============================================================================

// fillAllGlobals наполняет все 7 глобальных справочников непустыми данными.
func fillAllGlobals(src *fakeSource) {
	src.colors = []Color{{Name: "белый", ParentName: "белый"}, {Name: "алый", ParentName: "красный"}}
	src.kinds = []string{"Женский", "Мужской", "Детский"}
	src.countries = []Country{{ID: 15000170, Name: "Китай", FullName: "КНР"}, {ID: 15000173, Name: "Россия", FullName: "РФ"}}
	src.seasons = []string{"Лето", "Зима"}
	src.vats = []string{"20%", "10%"}
	src.tnved = []TNVEDCode{{Code: "0101210000", Description: "лошади"}, {Code: "6206100000", Description: "блузки"}}
	src.okpd = []OKPDCode{{Code: "01.11.11", Description: "пшеница"}, {Code: "61.06.90.300", Description: "бумага"}}
}

// fillSubjects наполняет subject-привязки для двух предметов.
func fillSubjects(src *fakeSource) {
	src.subjectTNVED[1] = []SubjectTNVED{{SubjectID: 1, Code: "0101210000", IsKiz: true}}
	src.subjectTNVED[2] = []SubjectTNVED{{SubjectID: 2, Code: "6206100000", IsKiz: false}, {SubjectID: 2, Code: "6106903000", IsKiz: true}}
	src.subjectOKPD[1] = []SubjectOKPD{{SubjectID: 1, Code: "01.11.11"}}
	src.subjectOKPD[2] = []SubjectOKPD{{SubjectID: 2, Code: "61.06.90.300"}}
}

func runDownloader(t *testing.T, src Source, w Writer, lister SubjectLister, opts Options) (*Result, error) {
	t.Helper()
	dl, err := NewDownloader(src, w, lister, opts)
	if err != nil {
		t.Fatalf("NewDownloader: %v", err)
	}
	return dl.Run(context.Background())
}

// ============================================================================
// T01–T11: кейсы §8.1 плана.
// ============================================================================

// T01: полный прогон — 7 глобальных справочников + 2 предмета; Writer получил
// все срезы, err=nil.
func TestT01FullRun(t *testing.T) {
	src := newFakeSource()
	fillAllGlobals(src)
	fillSubjects(src)
	w := newFakeWriter()

	res, err := runDownloader(t, src, w, nil, Options{SubjectIDs: []int64{1, 2}})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Errors != 0 {
		t.Fatalf("res.Errors = %d, want 0 (%v)", res.Errors, res.ErrMessages)
	}
	if res.Subjects != 2 {
		t.Fatalf("res.Subjects = %d, want 2", res.Subjects)
	}

	if len(w.colors) != 2 || len(w.kinds) != 3 || len(w.countries) != 2 ||
		len(w.seasons) != 2 || len(w.vats) != 2 || len(w.tnved) != 2 || len(w.okpd) != 2 {
		t.Fatalf("Writer получил не все глобальные срезы: colors=%d kinds=%d countries=%d seasons=%d vats=%d tnved=%d okpd=%d",
			len(w.colors), len(w.kinds), len(w.countries), len(w.seasons), len(w.vats), len(w.tnved), len(w.okpd))
	}
	if len(w.subjectTNVEDScope) != 2 || len(w.subjectTNVEDRows) != 3 {
		t.Fatalf("tnved_subjects: scope=%v rows=%d, want scope 2 / rows 3", w.subjectTNVEDScope, len(w.subjectTNVEDRows))
	}
	if len(w.subjectOKPDScope) != 2 || len(w.subjectOKPDRows) != 2 {
		t.Fatalf("okpd_subjects: scope=%v rows=%d, want scope 2 / rows 2", w.subjectOKPDScope, len(w.subjectOKPDRows))
	}
}

// T02: --only colors — вызван только Colors, остальные Source/Writer-методы нет.
func TestT02OnlyColors(t *testing.T) {
	src := newFakeSource()
	fillAllGlobals(src)
	fillSubjects(src)
	w := newFakeWriter()

	res, err := runDownloader(t, src, w, nil, Options{Only: []string{RepoColors}})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Only[0] != RepoColors || len(res.Only) != 1 {
		t.Fatalf("res.Only = %v, want [colors]", res.Only)
	}
	if got := src.totalCalls(); got != 1 {
		t.Fatalf("Source вызван %d раз, want 1 (только colors)", got)
	}
	if w.callCount("colors") != 1 {
		t.Fatalf("ReplaceColors вызван %d раз, want 1", w.callCount("colors"))
	}
	for _, name := range []string{"kinds", "countries", "seasons", "vat", "tnved_all", "okpd_all", "tnved_subjects", "okpd_subjects"} {
		if n := w.callCount(name); n != 0 {
			t.Fatalf("Writer.%s вызван %d раз при --only colors", name, n)
		}
	}
}

// T03: невалидный --only — ошибка до первого API-вызова.
func TestT03InvalidOnly(t *testing.T) {
	src := newFakeSource()
	fillAllGlobals(src)
	w := newFakeWriter()

	_, err := runDownloader(t, src, w, nil, Options{Only: []string{"cards"}})
	if err == nil {
		t.Fatalf("Run: want error on invalid --only")
	}
	if got := src.totalCalls(); got != 0 {
		t.Fatalf("Source вызван %d раз до валидации --only", got)
	}
	if len(w.calls) != 0 {
		t.Fatalf("Writer вызван до валидации --only")
	}
}

// T04: пустой colors — ошибка, ни один Writer-метод не вызван (G1).
func TestT04EmptyColorsGate(t *testing.T) {
	src := newFakeSource() // все пусто
	w := newFakeWriter()

	res, err := runDownloader(t, src, w, nil, Options{Only: []string{RepoColors}})
	if err == nil {
		t.Fatalf("Run: want error on empty colors (res=%+v)", res)
	}
	if w.callCount("colors") != 0 {
		t.Fatalf("ReplaceColors вызван при пустом ответе")
	}
	if got := src.callCount("colors"); got != emptyAnswerRetries {
		t.Fatalf("colors вызван %d раз, want %d (ретраи пустоты)", got, emptyAnswerRetries)
	}
}

// T05: пустой subject-ответ (0 кодов) — предмет в scope; старые строки
// предмета удаляются (G2).
func TestT05EmptySubjectInScope(t *testing.T) {
	src := newFakeSource()
	src.subjectTNVED[1] = []SubjectTNVED{{SubjectID: 1, Code: "0101210000", IsKiz: true}}
	src.subjectTNVED[2] = nil // легитимный пустой ответ
	w := newFakeWriter()

	res, err := runDownloader(t, src, w, nil, Options{
		Only:       []string{RepoTNVEDSubjects},
		SubjectIDs: []int64{1, 2},
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Errors != 0 {
		t.Fatalf("res.Errors = %d, want 0 (%v)", res.Errors, res.ErrMessages)
	}
	if len(w.subjectTNVEDScope) != 2 || w.subjectTNVEDScope[0] != 1 || w.subjectTNVEDScope[1] != 2 {
		t.Fatalf("scope = %v, want [1 2] (пустой предмет в scope)", w.subjectTNVEDScope)
	}
	if len(w.subjectTNVEDRows) != 1 || w.subjectTNVEDRows[0].SubjectID != 1 {
		t.Fatalf("rows = %+v, want только код предмета 1", w.subjectTNVEDRows)
	}
}

// T06: ошибка fetch на 1 предмете из 3 (3 попытки) — успешные записаны,
// упавший не в scope, err наружу.
func TestT06SubjectFailurePartialWrite(t *testing.T) {
	src := newFakeSource()
	src.subjectTNVED[1] = []SubjectTNVED{{SubjectID: 1, Code: "0101210000"}}
	src.subjectTNVED[2] = []SubjectTNVED{{SubjectID: 2, Code: "6206100000"}}
	src.subjectTNVED[3] = []SubjectTNVED{{SubjectID: 3, Code: "6106903000"}}
	src.errs["tnved:2"] = []error{errors.New("boom"), errors.New("boom"), errors.New("boom")}
	w := newFakeWriter()

	res, err := runDownloader(t, src, w, nil, Options{
		Only:       []string{RepoTNVEDSubjects},
		SubjectIDs: []int64{1, 2, 3},
	})
	if err == nil {
		t.Fatalf("Run: want error outward on subject failure")
	}
	if res.Errors == 0 {
		t.Fatalf("res.Errors = 0, want > 0")
	}
	if got := src.callCount("tnved:2"); got != emptyAnswerRetries {
		t.Fatalf("упавший предмет вызван %d раз, want %d", got, emptyAnswerRetries)
	}
	if len(w.subjectTNVEDScope) != 2 || w.subjectTNVEDScope[0] != 1 || w.subjectTNVEDScope[1] != 3 {
		t.Fatalf("scope = %v, want [1 3] (упавший не в scope)", w.subjectTNVEDScope)
	}
	if len(res.SubjectFailures) != 1 || res.SubjectFailures[0] != 2 {
		t.Fatalf("SubjectFailures = %v, want [2]", res.SubjectFailures)
	}
}

// T07: dedup — одинаковый дубль skip без ошибки; конфликт значения → ошибка.
func TestT07Dedup(t *testing.T) {
	t.Run("same duplicate skipped", func(t *testing.T) {
		src := newFakeSource()
		src.colors = []Color{
			{Name: "белый", ParentName: "белый"},
			{Name: "белый", ParentName: "белый"},
		}
		src.tnved = []TNVEDCode{
			{Code: "0101210000", Description: "лошади"},
			{Code: "0101210000", Description: "лошади"},
		}
		w := newFakeWriter()

		res, err := runDownloader(t, src, w, nil, Options{Only: []string{RepoColors, RepoTNVEDAll}})
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
		if res.Errors != 0 {
			t.Fatalf("res.Errors = %d, want 0", res.Errors)
		}
		if len(w.colors) != 1 || len(w.tnved) != 1 {
			t.Fatalf("post-dedup: colors=%d tnved=%d, want 1/1", len(w.colors), len(w.tnved))
		}
	})

	t.Run("conflicting color", func(t *testing.T) {
		src := newFakeSource()
		src.colors = []Color{
			{Name: "белый", ParentName: "белый"},
			{Name: "белый", ParentName: "серый"},
		}
		w := newFakeWriter()

		if _, err := runDownloader(t, src, w, nil, Options{Only: []string{RepoColors}}); err == nil {
			t.Fatalf("Run: want error on conflicting parent_name")
		}
		if len(w.calls) != 0 {
			t.Fatalf("Writer вызван при конфликте dedup")
		}
	})

	t.Run("conflicting tnved description", func(t *testing.T) {
		src := newFakeSource()
		src.tnved = []TNVEDCode{
			{Code: "0101210000", Description: "лошади"},
			{Code: "0101210000", Description: "не лошади"},
		}
		w := newFakeWriter()

		if _, err := runDownloader(t, src, w, nil, Options{Only: []string{RepoTNVEDAll}}); err == nil {
			t.Fatalf("Run: want error on conflicting description")
		}
		if len(w.calls) != 0 {
			t.Fatalf("Writer вызван при конфликте dedup")
		}
	})
}

// T08: коды сохраняются байт-в-байт: '0101210000' (с ведущим нулём) и
// '4015900000' (без нуля); ОКПД2 '01.11.11' (8 симв.) и '01.11.11.110'
// (12 симв.). Никакой нормализации/trim/дополнения/валидации длины.
func TestT08CodesPreservedByteForByte(t *testing.T) {
	src := newFakeSource()
	src.tnved = []TNVEDCode{
		{Code: "0101210000", Description: "лошади"},
		{Code: "4015900000", Description: "прочее"},
	}
	src.okpd = []OKPDCode{
		{Code: "01.11.11", Description: "пшеница"},
		{Code: "01.11.11.110", Description: "пшеница твёрдая"},
	}
	w := newFakeWriter()

	if _, err := runDownloader(t, src, w, nil, Options{Only: []string{RepoTNVEDAll, RepoOKPDAll}}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(w.tnved) != 2 {
		t.Fatalf("tnved rows = %d, want 2", len(w.tnved))
	}
	if got := w.tnved[0].Code; got != "0101210000" {
		t.Fatalf("код = %q, want \"0101210000\" (ведущий ноль сохранён)", got)
	}
	if got := w.tnved[1].Code; got != "4015900000" {
		t.Fatalf("код = %q, want \"4015900000\" (ровно как пришёл)", got)
	}
	if len(w.okpd) != 2 {
		t.Fatalf("okpd rows = %d, want 2", len(w.okpd))
	}
	if got := w.okpd[0].Code; got != "01.11.11" {
		t.Fatalf("ОКПД2 = %q, want \"01.11.11\"", got)
	}
	if got := w.okpd[1].Code; got != "01.11.11.110" {
		t.Fatalf("ОКПД2 = %q, want \"01.11.11.110\"", got)
	}
}

// T09: 429/транзиентная ошибка один раз — retry успешен, errors=0.
func TestT09TransientErrorRetried(t *testing.T) {
	src := newFakeSource()
	src.colors = []Color{{Name: "белый", ParentName: "белый"}}
	src.errs["colors"] = []error{errors.New("429 too many requests")}
	w := newFakeWriter()

	res, err := runDownloader(t, src, w, nil, Options{Only: []string{RepoColors}})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Errors != 0 {
		t.Fatalf("res.Errors = %d, want 0", res.Errors)
	}
	if got := src.callCount("colors"); got != 2 {
		t.Fatalf("colors вызван %d раз, want 2 (ошибка + retry)", got)
	}
	if len(w.colors) != 1 {
		t.Fatalf("ReplaceColors получил %d строк, want 1", len(w.colors))
	}
}

// T10: все subject-ответы пусты — гейт G3: ошибка, записи нет.
func TestT10AllSubjectsEmptyGate(t *testing.T) {
	src := newFakeSource() // subject-карты пусты → все ответы пустые
	w := newFakeWriter()

	res, err := runDownloader(t, src, w, nil, Options{
		Only:       []string{RepoTNVEDSubjects},
		SubjectIDs: []int64{1, 2, 3},
	})
	if err == nil {
		t.Fatalf("Run: want G3 error when all subject answers are empty")
	}
	if res.Errors == 0 {
		t.Fatalf("res.Errors = 0, want > 0")
	}
	if w.callCount("tnved_subjects") != 0 {
		t.Fatalf("ReplaceSubjectTNVED вызван %d раз, want 0", w.callCount("tnved_subjects"))
	}
}

// T11: Counts в отчёте — суммы сходятся с записанным.
func TestT11CountsMatchWritten(t *testing.T) {
	src := newFakeSource()
	fillAllGlobals(src)
	fillSubjects(src)
	w := newFakeWriter()

	res, err := runDownloader(t, src, w, nil, Options{SubjectIDs: []int64{1, 2}})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	want := Counts{
		Colors: 2, Kinds: 3, Countries: 2, Seasons: 2, Vats: 2, TNVED: 2, OKPD: 2,
		SubjectTNVED: 3, SubjectTNVEDSubjects: 2,
		SubjectOKPD: 2, SubjectOKPDSubjects: 2,
	}
	if res.Counts != want {
		t.Fatalf("res.Counts = %+v, want %+v", res.Counts, want)
	}
}

// Дополнительно: MockSource + DiscardWriter проходят полный цикл (смоук CLI mock).
func TestMockDiscardWriterFullCycle(t *testing.T) {
	w := NewDiscardWriter()
	res, err := runDownloader(t, NewMockSource(), w, NewMockSource(), Options{})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Errors != 0 {
		t.Fatalf("res.Errors = %d, want 0 (%v)", res.Errors, res.ErrMessages)
	}
	if res.Counts.Colors != 3 || res.Counts.Kinds != 3 || res.Counts.Countries != 2 ||
		res.Counts.Seasons != 3 || res.Counts.Vats != 3 || res.Counts.TNVED != 3 || res.Counts.OKPD != 2 {
		t.Fatalf("mock counts = %+v", res.Counts)
	}
	if res.Counts.SubjectTNVED != 3 || res.Counts.SubjectOKPD != 2 {
		t.Fatalf("mock subject counts = %+v", res.Counts)
	}
	if res.Counts.SubjectTNVEDSubjects != 2 || res.Counts.SubjectOKPDSubjects != 2 {
		t.Fatalf("mock subject totals = %+v", res.Counts)
	}
}

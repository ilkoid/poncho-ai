package finreports

import (
	"context"
	"errors"
	"testing"

	"github.com/ilkoid/poncho-ai/pkg/wb"
)

// ============================================================================
// Fake Source/Writer для доменных тестов: без БД и без API.
// ============================================================================

type fakeSource struct {
	calls map[string]int
	errs  map[string]error

	salesHeaders     []SalesReportHeader
	salesRows        []wb.RealizationReportRow
	acquiringHeaders []AcquiringReportHeader
	acquiringRows    []wb.AcquiringDetailedRow
	tariffs          []CommissionTariff
}

func newFakeSource() *fakeSource {
	return &fakeSource{calls: make(map[string]int), errs: make(map[string]error)}
}

func (f *fakeSource) hit(key string) error {
	f.calls[key]++
	return f.errs[key]
}

func (f *fakeSource) ListSalesReports(_ context.Context, _, _ string) ([]SalesReportHeader, error) {
	if err := f.hit("headers"); err != nil {
		return nil, err
	}
	return f.salesHeaders, nil
}

func (f *fakeSource) SalesReportRows(_ context.Context, _, _ string, cb func([]wb.RealizationReportRow) error) (int, error) {
	if err := f.hit("rows"); err != nil {
		return 0, err
	}
	if len(f.salesRows) > 0 {
		if err := cb(f.salesRows); err != nil {
			return 0, err
		}
	}
	return len(f.salesRows), nil
}

func (f *fakeSource) ListAcquiring(_ context.Context, _, _ string) ([]AcquiringReportHeader, error) {
	if err := f.hit("acquiring_list"); err != nil {
		return nil, err
	}
	return f.acquiringHeaders, nil
}

func (f *fakeSource) AcquiringRows(_ context.Context, _, _ string, cb func([]wb.AcquiringDetailedRow) error) (int, error) {
	if err := f.hit("acquiring_rows"); err != nil {
		return 0, err
	}
	if len(f.acquiringRows) > 0 {
		if err := cb(f.acquiringRows); err != nil {
			return 0, err
		}
	}
	return len(f.acquiringRows), nil
}

func (f *fakeSource) CommissionTariffs(_ context.Context) ([]CommissionTariff, error) {
	if err := f.hit("tariffs"); err != nil {
		return nil, err
	}
	return f.tariffs, nil
}

func (f *fakeSource) callCount(key string) int { return f.calls[key] }

func (f *fakeSource) totalCalls() int {
	total := 0
	for _, n := range f.calls {
		total += n
	}
	return total
}

type fakeWriter struct {
	calls map[string]int

	salesHeaders     []SalesReportHeader
	salesRows        []wb.RealizationReportRow
	acquiringHeaders []AcquiringReportHeader
	acquiringRows    []wb.AcquiringDetailedRow
	tariffRows       []CommissionTariff
	tariffSnapshot   string

	rowsErr error
	err     error
}

func newFakeWriter() *fakeWriter {
	return &fakeWriter{calls: make(map[string]int)}
}

func (w *fakeWriter) SaveSalesReportHeaders(_ context.Context, rows []SalesReportHeader) (int, error) {
	w.calls["headers"]++
	if w.err != nil {
		return 0, w.err
	}
	w.salesHeaders = append(w.salesHeaders, rows...)
	return len(rows), nil
}

func (w *fakeWriter) SaveSalesReportRows(_ context.Context, rows []wb.RealizationReportRow) (int, error) {
	w.calls["rows"]++
	if w.rowsErr != nil {
		return 0, w.rowsErr
	}
	w.salesRows = append(w.salesRows, rows...)
	return len(rows), nil
}

func (w *fakeWriter) SaveAcquiringReportHeaders(_ context.Context, rows []AcquiringReportHeader) (int, error) {
	w.calls["acquiring_headers"]++
	if w.err != nil {
		return 0, w.err
	}
	w.acquiringHeaders = append(w.acquiringHeaders, rows...)
	return len(rows), nil
}

func (w *fakeWriter) SaveAcquiringReportRows(_ context.Context, rows []wb.AcquiringDetailedRow) (int, error) {
	w.calls["acquiring_rows"]++
	if w.err != nil {
		return 0, w.err
	}
	w.acquiringRows = append(w.acquiringRows, rows...)
	return len(rows), nil
}

func (w *fakeWriter) ReplaceCommissionTariffs(_ context.Context, snapshotDate string, rows []CommissionTariff) (int, error) {
	w.calls["tariffs"]++
	if w.err != nil {
		return 0, w.err
	}
	w.tariffSnapshot = snapshotDate
	w.tariffRows = rows
	return len(rows), nil
}

func (w *fakeWriter) Counts(context.Context) (Counts, error) {
	if w.err != nil {
		return Counts{}, w.err
	}
	return Counts{
		SalesReportHeaders:     int64(len(w.salesHeaders)),
		SalesReportRows:        int64(len(w.salesRows)),
		AcquiringReportHeaders: int64(len(w.acquiringHeaders)),
		AcquiringReportRows:    int64(len(w.acquiringRows)),
		CommissionTariffs:      int64(len(w.tariffRows)),
	}, nil
}

func (w *fakeWriter) callCount(key string) int { return w.calls[key] }

// fillAllParts наполняет все четыре части непустыми данными.
func fillAllParts(src *fakeSource) {
	src.salesHeaders = []SalesReportHeader{
		{ReportID: 79920261201, ReportType: 1, Currency: "RUB"},
		{ReportID: 799202612011, ReportType: 2, Currency: "RUB"},
	}
	src.salesRows = []wb.RealizationReportRow{
		{RrdID: 1, RealizationReportID: 79920261201, DocTypeName: "Продажа", NmID: 10},
		{RrdID: 2, RealizationReportID: 79920261201, DocTypeName: "Возврат", NmID: 10},
	}
	src.acquiringHeaders = []AcquiringReportHeader{{ReportID: 1234567, Currency: "RUB"}}
	src.acquiringRows = []wb.AcquiringDetailedRow{{RrdID: 11, ReportID: 1234567, NmID: 10}}
	src.tariffs = []CommissionTariff{{SubjectID: 69, SubjectName: "Блузки", KgvpMarketplace: 18}}
}

func runDownloader(t *testing.T, src Source, w Writer, opts Options) (*Result, error) {
	t.Helper()
	dl, err := NewDownloader(src, w, opts)
	if err != nil {
		t.Fatalf("NewDownloader: %v", err)
	}
	return dl.Run(context.Background())
}

const (
	testFrom = "2026-12-01"
	testTo   = "2026-12-01"
)

// ============================================================================
// T01–T10: оркестрация домена.
// ============================================================================

// T01: полный прогон — все части получены и записаны, err=nil, Errors=0.
func TestT01FullRun(t *testing.T) {
	src := newFakeSource()
	fillAllParts(src)
	w := newFakeWriter()

	res, err := runDownloader(t, src, w, Options{From: testFrom, To: testTo})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Errors != 0 {
		t.Fatalf("res.Errors = %d, want 0 (%v)", res.Errors, res.ErrMessages)
	}
	wantCounts := Counts{
		SalesReportHeaders: 2, SalesReportRows: 2,
		AcquiringReportHeaders: 1, AcquiringReportRows: 1,
		CommissionTariffs: 1,
	}
	if res.Counts != wantCounts {
		t.Fatalf("res.Counts = %+v, want %+v", res.Counts, wantCounts)
	}
	if len(w.salesRows) != 2 || w.callCount("rows") != 1 {
		t.Fatalf("rows: written=%d calls=%d, want 2/1", len(w.salesRows), w.callCount("rows"))
	}
	if w.tariffSnapshot == "" {
		t.Fatalf("tariff snapshot date пуст")
	}
}

// T02: --only tariffs — вызван только CommissionTariffs, остальные методы нет.
func TestT02OnlyTariffs(t *testing.T) {
	src := newFakeSource()
	fillAllParts(src)
	w := newFakeWriter()

	res, err := runDownloader(t, src, w, Options{From: testFrom, To: testTo, Only: []string{PartTariffs}})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(res.Only) != 1 || res.Only[0] != PartTariffs {
		t.Fatalf("res.Only = %v, want [tariffs]", res.Only)
	}
	if got := src.totalCalls(); got != 1 {
		t.Fatalf("Source вызван %d раз, want 1", got)
	}
	if w.callCount("tariffs") != 1 {
		t.Fatalf("ReplaceCommissionTariffs вызван %d раз, want 1", w.callCount("tariffs"))
	}
	for _, name := range []string{"headers", "rows", "acquiring_headers", "acquiring_rows"} {
		if n := w.callCount(name); n != 0 {
			t.Fatalf("Writer.%s вызван %d раз при --only tariffs", name, n)
		}
	}
}

// T03: невалидный --only — ошибка до первого API-вызова.
func TestT03InvalidOnly(t *testing.T) {
	src := newFakeSource()
	fillAllParts(src)
	w := newFakeWriter()

	_, err := runDownloader(t, src, w, Options{From: testFrom, To: testTo, Only: []string{"cards"}})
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

// T04: пустая часть в --only — ошибка.
func TestT04EmptyOnlyElement(t *testing.T) {
	src := newFakeSource()
	w := newFakeWriter()
	if _, err := runDownloader(t, src, w, Options{From: testFrom, To: testTo, Only: []string{"headers", " "}}); err == nil {
		t.Fatalf("Run: want error on empty --only element")
	}
}

// T05: период — from позже to и пустые даты отвергаются до API.
func TestT05DateRangeValidation(t *testing.T) {
	cases := []struct {
		name string
		from string
		to   string
	}{
		{"from after to", "2026-12-02", "2026-12-01"},
		{"empty from", "", "2026-12-01"},
		{"empty to", "2026-12-01", ""},
		{"invalid from", "01.12.2026", "2026-12-01"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := newFakeSource()
			w := newFakeWriter()
			_, err := runDownloader(t, src, w, Options{From: tc.from, To: tc.to})
			if err == nil {
				t.Fatalf("Run: want error for %s", tc.name)
			}
			if got := src.totalCalls(); got != 0 {
				t.Fatalf("Source вызван %d раз до валидации периода", got)
			}
		})
	}
}

// T06: пустые ответы headers/acquiring — не ошибка и не пишутся (upsert без delete).
func TestT06EmptyAnswersNoWrite(t *testing.T) {
	src := newFakeSource()
	fillAllParts(src)
	src.salesHeaders = nil
	src.acquiringHeaders = nil
	src.acquiringRows = nil
	w := newFakeWriter()

	res, err := runDownloader(t, src, w, Options{From: testFrom, To: testTo})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Errors != 0 {
		t.Fatalf("res.Errors = %d, want 0 (%v)", res.Errors, res.ErrMessages)
	}
	if w.callCount("headers") != 0 || w.callCount("acquiring_headers") != 0 || w.callCount("acquiring_rows") != 0 {
		t.Fatalf("Writer вызван при пустых ответах: %v", w.calls)
	}
}

// T07: ошибка headers — копится, остальные части выполняются.
func TestT07HeadersErrorAccumulated(t *testing.T) {
	src := newFakeSource()
	fillAllParts(src)
	src.errs["headers"] = errors.New("boom")
	w := newFakeWriter()

	res, err := runDownloader(t, src, w, Options{From: testFrom, To: testTo})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Errors != 1 {
		t.Fatalf("res.Errors = %d, want 1 (%v)", res.Errors, res.ErrMessages)
	}
	if w.callCount("headers") != 0 {
		t.Fatalf("headers записаны при ошибке источника")
	}
	if w.callCount("rows") != 1 || w.callCount("tariffs") != 1 {
		t.Fatalf("остальные части не выполнены: %v", w.calls)
	}
}

// T08: ошибка записи строк detализации — копится, итератор прерывается.
func TestT08RowsWriteError(t *testing.T) {
	src := newFakeSource()
	fillAllParts(src)
	w := newFakeWriter()
	w.rowsErr = errors.New("pg down")

	res, err := runDownloader(t, src, w, Options{From: testFrom, To: testTo})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Errors == 0 {
		t.Fatalf("res.Errors = 0, want > 0")
	}
	if src.callCount("rows") != 1 {
		t.Fatalf("rows вызван %d раз, want 1", src.callCount("rows"))
	}
}

// T09: пустой tariffs — ошибка, снапшот НЕ заменяется (старые данные целы).
func TestT09EmptyTariffsGate(t *testing.T) {
	src := newFakeSource()
	fillAllParts(src)
	src.tariffs = nil
	w := newFakeWriter()

	res, err := runDownloader(t, src, w, Options{From: testFrom, To: testTo})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Errors == 0 {
		t.Fatalf("res.Errors = 0, want > 0")
	}
	if w.callCount("tariffs") != 0 {
		t.Fatalf("ReplaceCommissionTariffs вызван при пустом ответе")
	}
	if w.tariffSnapshot != "" {
		t.Fatalf("снапшот тронут при пустом ответе")
	}
}

// T10: MockSource + DiscardWriter проходят полный цикл (смоук CLI mock).
func TestMockDiscardFullCycle(t *testing.T) {
	w := NewDiscardWriter()
	res, err := runDownloader(t, NewMockSource(), w, Options{From: testFrom, To: testTo})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Errors != 0 {
		t.Fatalf("res.Errors = %d, want 0 (%v)", res.Errors, res.ErrMessages)
	}
	want := Counts{
		SalesReportHeaders: 2, SalesReportRows: 3,
		AcquiringReportHeaders: 1, AcquiringReportRows: 2,
		CommissionTariffs: 2,
	}
	if res.Counts != want {
		t.Fatalf("res.Counts = %+v, want %+v", res.Counts, want)
	}
}

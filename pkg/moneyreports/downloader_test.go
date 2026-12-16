package moneyreports

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/ilkoid/poncho-ai/pkg/wb"
)

// ============================================================================
// Fake Source/Writer для доменных тестов: без БД и без API.
// ============================================================================

type fakeSource struct {
	calls map[string]int
	errs  map[string]error

	storageRows      []wb.PaidStorageRow
	acceptanceRows   []wb.AcceptanceReportRow
	measurementRows  []wb.WarehouseMeasurementRow
	deductionRows    []wb.DeductionRow
	returnRows       []wb.ItemReturnRow
	activeReturnRows []wb.ItemReturnRow

	tariffBox    *TariffBoxSnapshot
	tariffPallet *TariffPalletSnapshot
	tariffReturn *TariffReturnSnapshot
	balance      *BalanceSnapshot

	// measurementsExtraTotal — искусственно завышенный total (проверка полноты).
	measurementsExtraTotal int
	measurementsTotalZero  bool
	deductionsTotalZero    bool
	returnsTotalZero       bool

	// Захваченные параметры вызовов.
	storageWindows   [][2]string
	measurementsFrom []string
	measurementsTo   []string
	deductionsFrom   []string
	deductionsTo     []string
	returnsFrom      []string
	returnsTo        []string
	returnStatuses   []string
	tariffDates      []string
}

func newFakeSource() *fakeSource {
	return &fakeSource{calls: make(map[string]int), errs: make(map[string]error)}
}

func (f *fakeSource) hit(key string) error {
	f.calls[key]++
	return f.errs[key]
}

func (f *fakeSource) CreatePaidStorageTask(_ context.Context, from, to string) (string, error) {
	f.storageWindows = append(f.storageWindows, [2]string{from, to})
	if err := f.hit("storage_create"); err != nil {
		return "", err
	}
	return "task-storage", nil
}

func (f *fakeSource) PaidStorageStatus(_ context.Context, _ string) (string, error) {
	if err := f.hit("storage_status"); err != nil {
		return "", err
	}
	return wb.WrStatusDone, nil
}

func (f *fakeSource) StreamPaidStorage(_ context.Context, _ string, cb func([]wb.PaidStorageRow) error) (int, error) {
	if err := f.hit("storage_stream"); err != nil {
		return 0, err
	}
	if len(f.storageRows) > 0 {
		if err := cb(f.storageRows); err != nil {
			return 0, err
		}
	}
	return len(f.storageRows), nil
}

func (f *fakeSource) CreateAcceptanceTask(_ context.Context, from, to string) (string, error) {
	if err := f.hit("acceptance_create"); err != nil {
		return "", err
	}
	return "task-acceptance", nil
}

func (f *fakeSource) AcceptanceStatus(_ context.Context, _ string) (string, error) {
	if err := f.hit("acceptance_status"); err != nil {
		return "", err
	}
	return wb.WrStatusDone, nil
}

func (f *fakeSource) StreamAcceptance(_ context.Context, _ string, cb func([]wb.AcceptanceReportRow) error) (int, error) {
	if err := f.hit("acceptance_stream"); err != nil {
		return 0, err
	}
	if len(f.acceptanceRows) > 0 {
		if err := cb(f.acceptanceRows); err != nil {
			return 0, err
		}
	}
	return len(f.acceptanceRows), nil
}

func (f *fakeSource) WarehouseMeasurements(_ context.Context, from, to string, cb func([]wb.WarehouseMeasurementRow) error) (int, int, error) {
	f.measurementsFrom = append(f.measurementsFrom, from)
	f.measurementsTo = append(f.measurementsTo, to)
	if err := f.hit("measurements"); err != nil {
		return 0, 0, err
	}
	if len(f.measurementRows) > 0 {
		if err := cb(f.measurementRows); err != nil {
			return 0, 0, err
		}
	}
	total := len(f.measurementRows) + f.measurementsExtraTotal
	if f.measurementsTotalZero {
		total = 0
	}
	return len(f.measurementRows), total, nil
}

func (f *fakeSource) Deductions(_ context.Context, from, to string, cb func([]wb.DeductionRow) error) (int, int, error) {
	f.deductionsFrom = append(f.deductionsFrom, from)
	f.deductionsTo = append(f.deductionsTo, to)
	if err := f.hit("deductions"); err != nil {
		return 0, 0, err
	}
	if len(f.deductionRows) > 0 {
		if err := cb(f.deductionRows); err != nil {
			return 0, 0, err
		}
	}
	total := len(f.deductionRows)
	if f.deductionsTotalZero {
		total = 0
	}
	return len(f.deductionRows), total, nil
}

func (f *fakeSource) ItemReturns(_ context.Context, from, to, status string, cb func([]wb.ItemReturnRow) error) (int, int, error) {
	f.returnsFrom = append(f.returnsFrom, from)
	f.returnsTo = append(f.returnsTo, to)
	f.returnStatuses = append(f.returnStatuses, status)
	if err := f.hit("returns_" + status); err != nil {
		return 0, 0, err
	}
	rows := f.returnRows
	if status == wb.ItemReturnStatusActive {
		rows = f.activeReturnRows
	}
	if len(rows) > 0 {
		if err := cb(rows); err != nil {
			return 0, 0, err
		}
	}
	total := len(rows)
	if f.returnsTotalZero {
		total = 0
	}
	return len(rows), total, nil
}

func (f *fakeSource) TariffsBox(_ context.Context, date string) (*TariffBoxSnapshot, error) {
	f.tariffDates = append(f.tariffDates, date)
	if err := f.hit("tariffs_box"); err != nil {
		return nil, err
	}
	return f.tariffBox, nil
}

func (f *fakeSource) TariffsPallet(_ context.Context, date string) (*TariffPalletSnapshot, error) {
	f.tariffDates = append(f.tariffDates, date)
	if err := f.hit("tariffs_pallet"); err != nil {
		return nil, err
	}
	return f.tariffPallet, nil
}

func (f *fakeSource) TariffsReturn(_ context.Context, date string) (*TariffReturnSnapshot, error) {
	f.tariffDates = append(f.tariffDates, date)
	if err := f.hit("tariffs_return"); err != nil {
		return nil, err
	}
	return f.tariffReturn, nil
}

func (f *fakeSource) AccountBalance(_ context.Context) (*BalanceSnapshot, error) {
	if err := f.hit("balance"); err != nil {
		return nil, err
	}
	return f.balance, nil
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

	stagingRows int64
	aggRows     int64
	acceptRows  []wb.AcceptanceReportRow
	measureRows []wb.WarehouseMeasurementRow
	deductRows  []wb.DeductionRow
	returnRows  []wb.ItemReturnRow

	tariffBox    []wb.TariffBoxWarehouse
	tariffPallet []wb.TariffPalletWarehouse
	tariffReturn []wb.TariffReturnWarehouse
	balanceSnaps int

	tasks map[string]TaskRecord

	err               error
	storageBatchErr   error
	storageReplaceErr error
	taskErr           error

	hasDownloadedStorage    bool
	hasDownloadedAcceptance bool
	hasDownloadedErr        error

	maxMeasurement string
	maxDeduction   string
	maxMeasureErr  error
	maxDeductErr   error
}

func newFakeWriter() *fakeWriter {
	return &fakeWriter{calls: make(map[string]int), tasks: make(map[string]TaskRecord)}
}

func (w *fakeWriter) TruncatePaidStorageStaging(_ context.Context) error {
	w.calls["truncate"]++
	if w.err != nil {
		return w.err
	}
	w.stagingRows = 0
	return nil
}

func (w *fakeWriter) SavePaidStorageBatch(_ context.Context, rows []wb.PaidStorageRow) (int, error) {
	w.calls["storage_batch"]++
	if w.storageBatchErr != nil {
		return 0, w.storageBatchErr
	}
	if w.err != nil {
		return 0, w.err
	}
	w.stagingRows += int64(len(rows))
	return len(rows), nil
}

func (w *fakeWriter) ReplacePaidStorageWindow(_ context.Context, _, _ string) (int, error) {
	w.calls["storage_replace"]++
	if w.storageReplaceErr != nil {
		return 0, w.storageReplaceErr
	}
	if w.err != nil {
		return 0, w.err
	}
	if w.stagingRows == 0 {
		return 0, errors.New("empty staging")
	}
	n := int(w.stagingRows)
	w.aggRows += int64(n)
	w.stagingRows = 0
	return n, nil
}

func (w *fakeWriter) ReplaceAcceptanceReportRows(_ context.Context, _, _ string, rows []wb.AcceptanceReportRow) (int, error) {
	w.calls["acceptance_replace"]++
	if w.err != nil {
		return 0, w.err
	}
	if len(rows) == 0 {
		return 0, errors.New("empty acceptance rows")
	}
	w.acceptRows = rows
	return len(rows), nil
}

func (w *fakeWriter) SaveWarehouseMeasurements(_ context.Context, rows []wb.WarehouseMeasurementRow) (int, error) {
	w.calls["measurements"]++
	if w.err != nil {
		return 0, w.err
	}
	w.measureRows = append(w.measureRows, rows...)
	return len(rows), nil
}

func (w *fakeWriter) SaveDeductions(_ context.Context, rows []wb.DeductionRow) (int, error) {
	w.calls["deductions"]++
	if w.err != nil {
		return 0, w.err
	}
	w.deductRows = append(w.deductRows, rows...)
	return len(rows), nil
}

func (w *fakeWriter) SaveItemReturns(_ context.Context, rows []wb.ItemReturnRow) (int, error) {
	w.calls["returns"]++
	if w.err != nil {
		return 0, w.err
	}
	w.returnRows = append(w.returnRows, rows...)
	return len(rows), nil
}

func (w *fakeWriter) ReplaceTariffsBox(_ context.Context, _ string, snap TariffBoxSnapshot) (int, error) {
	w.calls["tariffs_box"]++
	if w.err != nil {
		return 0, w.err
	}
	w.tariffBox = snap.Warehouses
	return len(snap.Warehouses), nil
}

func (w *fakeWriter) ReplaceTariffsPallet(_ context.Context, _ string, snap TariffPalletSnapshot) (int, error) {
	w.calls["tariffs_pallet"]++
	if w.err != nil {
		return 0, w.err
	}
	w.tariffPallet = snap.Warehouses
	return len(snap.Warehouses), nil
}

func (w *fakeWriter) ReplaceTariffsReturn(_ context.Context, _ string, snap TariffReturnSnapshot) (int, error) {
	w.calls["tariffs_return"]++
	if w.err != nil {
		return 0, w.err
	}
	w.tariffReturn = snap.Warehouses
	return len(snap.Warehouses), nil
}

func (w *fakeWriter) SaveAccountBalance(_ context.Context, _ BalanceSnapshot) (int, error) {
	w.calls["balance"]++
	if w.err != nil {
		return 0, w.err
	}
	w.balanceSnaps++
	return 1, nil
}

func (w *fakeWriter) SaveTask(_ context.Context, task TaskRecord) error {
	w.calls["task"]++
	if w.err != nil {
		return w.err
	}
	if w.taskErr != nil {
		return w.taskErr
	}
	w.tasks[task.TaskID] = task
	return nil
}

func (w *fakeWriter) HasDownloadedWindow(_ context.Context, reportType, _, _ string, _ time.Time) (bool, error) {
	if w.hasDownloadedErr != nil {
		return false, w.hasDownloadedErr
	}
	if reportType == PartAcceptance {
		return w.hasDownloadedAcceptance, nil
	}
	return w.hasDownloadedStorage, nil
}

func (w *fakeWriter) MaxMeasurementDt(_ context.Context) (string, bool, error) {
	if w.maxMeasureErr != nil {
		return "", false, w.maxMeasureErr
	}
	return w.maxMeasurement, w.maxMeasurement != "", nil
}

func (w *fakeWriter) MaxDeductionDt(_ context.Context) (string, bool, error) {
	if w.maxDeductErr != nil {
		return "", false, w.maxDeductErr
	}
	return w.maxDeduction, w.maxDeduction != "", nil
}

func (w *fakeWriter) Counts(context.Context) (Counts, error) {
	if w.err != nil {
		return Counts{}, w.err
	}
	return Counts{
		PaidStorageDaily:        w.aggRows,
		AcceptanceReportRows:    int64(len(w.acceptRows)),
		WarehouseMeasurements:   int64(len(w.measureRows)),
		Deductions:              int64(len(w.deductRows)),
		ItemReturns:             int64(len(w.returnRows)),
		TariffBoxSnapshots:      int64(len(w.tariffBox)),
		TariffPalletSnapshots:   int64(len(w.tariffPallet)),
		TariffReturnSnapshots:   int64(len(w.tariffReturn)),
		AccountBalanceSnapshots: int64(w.balanceSnaps),
		MoneyReportTasks:        int64(len(w.tasks)),
	}, nil
}

func (w *fakeWriter) callCount(key string) int { return w.calls[key] }

// fillAllParts наполняет все семь частей непустыми данными.
func fillAllParts(src *fakeSource) {
	src.storageRows = []wb.PaidStorageRow{
		{Date: "2026-12-08", NmID: 1502857195, ChrtID: 2267295950, GiID: 41355954,
			CalcType: "короба: товары свыше базы", WarehousePrice: 14.834336,
			BarcodesCount: 1, OriginalDate: "2026-12-08", TariffFixDate: "2026-09-15"},
		{Date: "2026-12-08", NmID: 1502857195, ChrtID: 2267295950, GiID: 41355954,
			CalcType: "скидка по спецусловиям", WarehousePrice: -14.834336,
			BarcodesCount: 0, OriginalDate: "2026-12-08", TariffFixDate: "2026-09-15"},
	}
	src.acceptanceRows = []wb.AcceptanceReportRow{
		{Count: 40, GiCreateDate: "2026-11-04", IncomeID: 11834106, NmID: 123456789,
			ShkCreateDate: "2026-11-14", SubjectName: "Добавки пищевые", Total: 873.04},
	}
	src.measurementRows = []wb.WarehouseMeasurementRow{
		{NmID: 200289474, DimID: 37436150, Volume: 24.924, Width: 67, Length: 31, Height: 12},
	}
	src.deductionRows = []wb.DeductionRow{
		{DtBonus: "2026-01-01T00:00:00Z", NmID: 173257104, OldShkID: 40805496036,
			NewShkID: 47135551431, BonusSumm: 1903, BonusType: "Неверное вложение FBW"},
	}
	src.returnRows = []wb.ItemReturnRow{
		{Srid: "06d81e413530403f8ee9ed8eb51c9999", NmID: 166752645, ShkID: 12183566870,
			OrderDt: "2024-01-02"},
	}
	src.activeReturnRows = []wb.ItemReturnRow{
		{Srid: "06d81e413530403f8ee9ed8eb51c999b", NmID: 166752647, ShkID: 12183566872,
			OrderDt: "2026-12-01"},
	}
	src.tariffBox = &TariffBoxSnapshot{
		Currency: "RUB", DtTillMax: "2026-12-19",
		Warehouses: []wb.TariffBoxWarehouse{{WarehouseName: "Склад ПФЦ РФ", GeoName: "Россия"}},
	}
	src.tariffPallet = &TariffPalletSnapshot{
		Currency: "RUB", Warehouses: []wb.TariffPalletWarehouse{{WarehouseName: "Атакент"}},
	}
	src.tariffReturn = &TariffReturnSnapshot{
		Currency: "RUB",
		Warehouses: []wb.TariffReturnWarehouse{
			{WarehouseName: "Склад WB РФ"},
			{WarehouseName: "Базовые тарифы"},
		},
	}
	src.balance = &BalanceSnapshot{Currency: "RUB", Current: 123456.78}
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
	testTo   = "2026-12-08"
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
	want := Counts{
		PaidStorageDaily: 2, AcceptanceReportRows: 1, WarehouseMeasurements: 1,
		Deductions: 1, ItemReturns: 2, TariffBoxSnapshots: 1,
		TariffPalletSnapshots: 1, TariffReturnSnapshots: 2,
		AccountBalanceSnapshots: 1, MoneyReportTasks: 2,
	}
	if res.Counts != want {
		t.Fatalf("res.Counts = %+v, want %+v", res.Counts, want)
	}
	if w.callCount("storage_replace") != 1 || w.callCount("acceptance_replace") != 1 {
		t.Fatalf("replace calls = %v", w.calls)
	}
	// M1: оба прохода returns — сначала active, затем archive.
	wantStatuses := []string{wb.ItemReturnStatusActive, wb.ItemReturnStatusArchive}
	if len(src.returnStatuses) != 2 || src.returnStatuses[0] != wantStatuses[0] || src.returnStatuses[1] != wantStatuses[1] {
		t.Fatalf("return statuses = %v, want %v", src.returnStatuses, wantStatuses)
	}
	if len(w.returnRows) != 2 {
		t.Fatalf("returns saved = %d, want 2 (active+archive)", len(w.returnRows))
	}
}

// T02: --only tariffs — вызваны только три тарифные ручки.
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
	if got := src.totalCalls(); got != 3 {
		t.Fatalf("Source вызван %d раз, want 3", got)
	}
	if w.callCount("tariffs_box") != 1 || w.callCount("tariffs_pallet") != 1 || w.callCount("tariffs_return") != 1 {
		t.Fatalf("tariff writes = %v", w.calls)
	}
	for _, name := range []string{"truncate", "storage_batch", "storage_replace", "acceptance_replace", "balance"} {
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
	if _, err := runDownloader(t, src, w, Options{From: testFrom, To: testTo, Only: []string{"storage", " "}}); err == nil {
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

// T06: пустые ответы — не ошибка и не пишутся (старые данные целы).
func TestT06EmptyAnswersNoWrite(t *testing.T) {
	src := newFakeSource()
	fillAllParts(src)
	src.storageRows = nil
	src.acceptanceRows = nil
	src.measurementRows = nil
	src.deductionRows = nil
	src.returnRows = nil
	src.activeReturnRows = nil
	w := newFakeWriter()

	res, err := runDownloader(t, src, w, Options{From: testFrom, To: testTo})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Errors != 0 {
		t.Fatalf("res.Errors = %d, want 0 (%v)", res.Errors, res.ErrMessages)
	}
	for _, name := range []string{"storage_replace", "acceptance_replace", "measurements", "deductions", "returns"} {
		if n := w.callCount(name); n != 0 {
			t.Fatalf("Writer.%s вызван %d раз при пустых ответах", name, n)
		}
	}
	// Tariffs и balance непусты — пишутся.
	if w.callCount("tariffs_box") != 1 || w.callCount("balance") != 1 {
		t.Fatalf("tariffs/balance не записаны: %v", w.calls)
	}
}

// T07: ошибка одной части копится, остальные выполняются.
func TestT07PartErrorAccumulated(t *testing.T) {
	src := newFakeSource()
	fillAllParts(src)
	src.errs["measurements"] = errors.New("boom")
	w := newFakeWriter()

	res, err := runDownloader(t, src, w, Options{From: testFrom, To: testTo})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Errors != 1 {
		t.Fatalf("res.Errors = %d, want 1 (%v)", res.Errors, res.ErrMessages)
	}
	if w.callCount("measurements") != 0 {
		t.Fatalf("measurements записаны при ошибке источника")
	}
	if w.callCount("storage_replace") != 1 || w.callCount("returns") != 2 || w.callCount("balance") != 1 {
		t.Fatalf("остальные части не выполнены: %v", w.calls)
	}
}

// T08: ошибка записи staging — копится, окно не заменяется.
func TestT08StorageWriteError(t *testing.T) {
	src := newFakeSource()
	fillAllParts(src)
	w := newFakeWriter()
	w.storageBatchErr = errors.New("pg down")

	res, err := runDownloader(t, src, w, Options{From: testFrom, To: testTo})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Errors == 0 {
		t.Fatalf("res.Errors = 0, want > 0")
	}
	if w.callCount("storage_replace") != 0 {
		t.Fatalf("ReplacePaidStorageWindow вызван при сбое staging")
	}
	// M3: сбой после create → status=error, error заполнен.
	task, ok := w.tasks["task-storage"]
	if !ok {
		t.Fatalf("журнал: task-storage не записан")
	}
	if task.Status != taskStatusError || task.Error == "" {
		t.Fatalf("journal task = %+v, want status=error с непустым error", task)
	}
}

// T09: пустые тарифы — ошибка, снапшоты НЕ заменяются.
func TestT09EmptyTariffsGate(t *testing.T) {
	src := newFakeSource()
	fillAllParts(src)
	src.tariffBox = nil
	src.tariffPallet = nil
	src.tariffReturn = nil
	w := newFakeWriter()

	res, err := runDownloader(t, src, w, Options{From: testFrom, To: testTo})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Errors != 3 {
		t.Fatalf("res.Errors = %d, want 3 (%v)", res.Errors, res.ErrMessages)
	}
	for _, name := range []string{"tariffs_box", "tariffs_pallet", "tariffs_return"} {
		if n := w.callCount(name); n != 0 {
			t.Fatalf("Writer.%s вызван при пустом ответе", name)
		}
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
		PaidStorageDaily: 3, AcceptanceReportRows: 2, WarehouseMeasurements: 2,
		Deductions: 2, ItemReturns: 3, TariffBoxSnapshots: 2,
		TariffPalletSnapshots: 1, TariffReturnSnapshots: 2,
		AccountBalanceSnapshots: 1, MoneyReportTasks: 2,
	}
	if res.Counts != want {
		t.Fatalf("res.Counts = %+v, want %+v", res.Counts, want)
	}
}

// ============================================================================
// Дополнительные: окна, full-archive, полнота пагинации.
// ============================================================================

// T11: окна storage ≤8 дней, acceptance ≤31 дня.
func TestT11WindowSplitting(t *testing.T) {
	src := newFakeSource()
	fillAllParts(src)
	w := newFakeWriter()

	// 20 дней → storage 8+8+4 = 3 окна; acceptance одно (≤31).
	res, err := runDownloader(t, src, w, Options{
		From: "2026-12-01", To: "2026-12-20", Only: []string{PartStorage},
	})
	if err != nil {
		t.Fatalf("storage run: %v", err)
	}
	if res.Errors != 0 {
		t.Fatalf("storage errors = %v", res.ErrMessages)
	}
	wantStorage := [][2]string{
		{"2026-12-01", "2026-12-08"},
		{"2026-12-09", "2026-12-16"},
		{"2026-12-17", "2026-12-20"},
	}
	if len(src.storageWindows) != len(wantStorage) {
		t.Fatalf("storage windows = %v, want %v", src.storageWindows, wantStorage)
	}
	for i := range wantStorage {
		if src.storageWindows[i] != wantStorage[i] {
			t.Fatalf("window %d = %v, want %v", i, src.storageWindows[i], wantStorage[i])
		}
	}

	// acceptance: 40 дней → 31 + 9 = 2 окна; проверим только вызовы create.
	src2 := newFakeSource()
	fillAllParts(src2)
	w2 := newFakeWriter()
	if _, err := runDownloader(t, src2, w2, Options{
		From: "2026-11-01", To: "2026-12-10", Only: []string{PartAcceptance},
	}); err != nil {
		t.Fatalf("acceptance run: %v", err)
	}
	if got := src2.callCount("acceptance_create"); got != 2 {
		t.Fatalf("acceptance create calls = %d, want 2", got)
	}
}

// T12: FullArchive — measurements без dateFrom, returns с 2020-01-01.
func TestT12FullArchive(t *testing.T) {
	src := newFakeSource()
	fillAllParts(src)
	w := newFakeWriter()

	if _, err := runDownloader(t, src, w, Options{
		From: "2026-01-01", To: "2026-12-01", FullArchive: true,
		Only: []string{PartMeasurements, PartReturns},
	}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(src.measurementsFrom) != 1 || src.measurementsFrom[0] != "" {
		t.Fatalf("measurements dateFrom = %v, want [\"\"]", src.measurementsFrom)
	}
	if len(src.returnsFrom) != 2 || src.returnsFrom[0] != returnsFullArchiveFrom || src.returnsFrom[1] != returnsFullArchiveFrom {
		t.Fatalf("returns dateFrom = %v, want два раза %s", src.returnsFrom, returnsFullArchiveFrom)
	}
}

// T13: неполная пагинация (собрано < total) — ошибка части.
func TestT13PaginationIncomplete(t *testing.T) {
	src := newFakeSource()
	fillAllParts(src)
	src.measurementsExtraTotal = 5
	w := newFakeWriter()

	res, err := runDownloader(t, src, w, Options{
		From: testFrom, To: testTo, Only: []string{PartMeasurements},
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Errors == 0 {
		t.Fatalf("res.Errors = 0, want > 0 (неполная выборка)")
	}
}

// T14: M1 — active и archive оба вызываются по одному окну, строки обоих
// попадают в запись.
func TestT14ReturnsActiveAndArchive(t *testing.T) {
	src := newFakeSource()
	fillAllParts(src)
	w := newFakeWriter()

	res, err := runDownloader(t, src, w, Options{
		From: "2026-12-10", To: "2026-12-11", Only: []string{PartReturns},
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Errors != 0 {
		t.Fatalf("res.Errors = %d (%v)", res.Errors, res.ErrMessages)
	}
	if got := strings.Join(src.returnStatuses, ","); got != "active,archive" {
		t.Fatalf("statuses = %q, want active,archive", got)
	}
	if len(w.returnRows) != 2 {
		t.Fatalf("saved = %d, want 2", len(w.returnRows))
	}
	if src.returnsFrom[0] != "2026-12-10" || src.returnsFrom[1] != "2026-12-10" {
		t.Fatalf("окно active/archive = %v, want оба 2026-12-10", src.returnsFrom)
	}
}

// T15: M2 — watermark. Пустая таблица → dateFrom="" (полный прогон);
// непустая → max−7 дней; FullArchive форсит полный.
func TestT15Watermark(t *testing.T) {
	t.Run("empty tables full", func(t *testing.T) {
		src := newFakeSource()
		fillAllParts(src)
		w := newFakeWriter()

		if _, err := runDownloader(t, src, w, Options{
			From: "2026-12-01", To: "2026-12-08",
			Only: []string{PartMeasurements, PartDeductions},
		}); err != nil {
			t.Fatalf("Run: %v", err)
		}
		if len(src.measurementsFrom) != 1 || src.measurementsFrom[0] != "" {
			t.Fatalf("measurements dateFrom = %v, want [\"\"]", src.measurementsFrom)
		}
		if len(src.deductionsFrom) != 1 || src.deductionsFrom[0] != "" {
			t.Fatalf("deductions dateFrom = %v, want [\"\"]", src.deductionsFrom)
		}
	})

	t.Run("non-empty overlap 7d", func(t *testing.T) {
		src := newFakeSource()
		fillAllParts(src)
		w := newFakeWriter()
		w.maxMeasurement = "2026-12-01T10:30:52Z"
		w.maxDeduction = "2026-12-02T00:00:00Z"

		if _, err := runDownloader(t, src, w, Options{
			From: "2026-01-01", To: "2026-12-08",
			Only: []string{PartMeasurements, PartDeductions},
		}); err != nil {
			t.Fatalf("Run: %v", err)
		}
		if len(src.measurementsFrom) != 1 || src.measurementsFrom[0] != "2026-11-24T00:00:00Z" {
			t.Fatalf("measurements dateFrom = %v, want 2026-11-24T00:00:00Z (max-7)", src.measurementsFrom)
		}
		if len(src.deductionsFrom) != 1 || src.deductionsFrom[0] != "2026-11-25T00:00:00Z" {
			t.Fatalf("deductions dateFrom = %v, want 2026-11-25T00:00:00Z (max-7)", src.deductionsFrom)
		}
	})

	t.Run("full archive wins", func(t *testing.T) {
		src := newFakeSource()
		fillAllParts(src)
		w := newFakeWriter()
		w.maxMeasurement = "2026-12-01T10:30:52Z"
		w.maxDeduction = "2026-12-02T00:00:00Z"

		if _, err := runDownloader(t, src, w, Options{
			From: "2026-12-01", To: "2026-12-08", FullArchive: true,
			Only: []string{PartMeasurements, PartDeductions},
		}); err != nil {
			t.Fatalf("Run: %v", err)
		}
		if src.measurementsFrom[0] != "" || src.deductionsFrom[0] != "" {
			t.Fatalf("FullArchive dateFrom = %q/%q, want пусто", src.measurementsFrom[0], src.deductionsFrom[0])
		}
	})

	// Fallback'и incrementalFrom тоже шлют date-time: отказ БД и неразбираемый
	// watermark дают dateFrom = начало периода в формате T00:00:00Z, а не date.
	t.Run("watermark error falls back to period start", func(t *testing.T) {
		src := newFakeSource()
		fillAllParts(src)
		w := newFakeWriter()
		w.maxMeasureErr = errors.New("db down")
		w.maxDeductErr = errors.New("db down")

		res, err := runDownloader(t, src, w, Options{
			From: "2026-01-01", To: "2026-12-08",
			Only: []string{PartMeasurements, PartDeductions},
		})
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
		if res.Errors != 2 {
			t.Fatalf("res.Errors = %d, want 2 (%v)", res.Errors, res.ErrMessages)
		}
		if len(src.measurementsFrom) != 1 || src.measurementsFrom[0] != "2026-01-01T00:00:00Z" {
			t.Fatalf("measurements dateFrom = %v, want 2026-01-01T00:00:00Z", src.measurementsFrom)
		}
		if len(src.deductionsFrom) != 1 || src.deductionsFrom[0] != "2026-01-01T00:00:00Z" {
			t.Fatalf("deductions dateFrom = %v, want 2026-01-01T00:00:00Z", src.deductionsFrom)
		}
	})

	t.Run("invalid watermark falls back to period start", func(t *testing.T) {
		src := newFakeSource()
		fillAllParts(src)
		w := newFakeWriter()
		w.maxMeasurement = "garbage"
		w.maxDeduction = "garbage"

		res, err := runDownloader(t, src, w, Options{
			From: "2026-01-01", To: "2026-12-08",
			Only: []string{PartMeasurements, PartDeductions},
		})
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
		if res.Errors != 2 {
			t.Fatalf("res.Errors = %d, want 2 (%v)", res.Errors, res.ErrMessages)
		}
		if len(src.measurementsFrom) != 1 || src.measurementsFrom[0] != "2026-01-01T00:00:00Z" {
			t.Fatalf("measurements dateFrom = %v, want 2026-01-01T00:00:00Z", src.measurementsFrom)
		}
		if len(src.deductionsFrom) != 1 || src.deductionsFrom[0] != "2026-01-01T00:00:00Z" {
			t.Fatalf("deductions dateFrom = %v, want 2026-01-01T00:00:00Z", src.deductionsFrom)
		}
	})
}

// T16: W1 — окно, скачанное <24ч назад, пропускается без create и без ошибки.
func TestT16RecentWindowSkip(t *testing.T) {
	src := newFakeSource()
	fillAllParts(src)
	w := newFakeWriter()
	w.hasDownloadedStorage = true
	w.hasDownloadedAcceptance = true

	res, err := runDownloader(t, src, w, Options{
		From: "2026-12-01", To: "2026-12-08",
		Only: []string{PartStorage, PartAcceptance},
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Errors != 0 {
		t.Fatalf("res.Errors = %d (%v), want 0 (пропуск — не ошибка)", res.Errors, res.ErrMessages)
	}
	if src.callCount("storage_create") != 0 || src.callCount("acceptance_create") != 0 {
		t.Fatalf("create вызван при свежем окне: %v", src.calls)
	}
	if w.callCount("storage_replace") != 0 || w.callCount("acceptance_replace") != 0 {
		t.Fatalf("replace вызван при свежем окне: %v", w.calls)
	}
}

// T17: W6 — сбой журнала задач копится, но загрузка/запись не отменяются.
func TestT17JournalFailure(t *testing.T) {
	src := newFakeSource()
	fillAllParts(src)
	w := newFakeWriter()
	w.taskErr = errors.New("journal down")

	res, err := runDownloader(t, src, w, Options{
		From: testFrom, To: testTo, Only: []string{PartStorage},
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Errors == 0 {
		t.Fatalf("res.Errors = 0, want > 0 (журнал)")
	}
	if w.callCount("storage_replace") != 1 {
		t.Fatalf("replace не выполнен при сбое журнала: %v", w.calls)
	}
}

// T18: m2 — total=0 при уже собранных строках: строки записаны, warning в
// progress, не «записей нет» и не ошибка.
func TestT18ZeroTotalWithRows(t *testing.T) {
	src := newFakeSource()
	fillAllParts(src)
	src.measurementsTotalZero = true
	w := newFakeWriter()

	var logs []string
	res, err := runDownloader(t, src, w, Options{
		From: testFrom, To: testTo, Only: []string{PartMeasurements},
		OnProgress: func(format string, args ...any) {
			logs = append(logs, fmt.Sprintf(format, args...))
		},
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Errors != 0 {
		t.Fatalf("res.Errors = %d (%v)", res.Errors, res.ErrMessages)
	}
	if len(w.measureRows) != 1 {
		t.Fatalf("saved = %d, want 1", len(w.measureRows))
	}
	joined := strings.Join(logs, "\n")
	if !strings.Contains(joined, "total=0") || !strings.Contains(joined, "полнота не проверена") {
		t.Fatalf("progress = %q, want warning про total=0/полноту", joined)
	}
}

// T19: m4 — нераспознанное число тарифа (Raw сохранён, numeric NULL) даёт
// warning в progress, а не молчание.
func TestT19TariffInvalidWarning(t *testing.T) {
	src := newFakeSource()
	fillAllParts(src)
	src.tariffBox.Warehouses[0].BoxDeliveryBase = wb.RateValue{Raw: "abc", Invalid: true}
	w := newFakeWriter()

	var logs []string
	res, err := runDownloader(t, src, w, Options{
		From: testFrom, To: testTo, Only: []string{PartTariffs},
		OnProgress: func(format string, args ...any) {
			logs = append(logs, fmt.Sprintf(format, args...))
		},
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Errors != 0 {
		t.Fatalf("res.Errors = %d (%v)", res.Errors, res.ErrMessages)
	}
	if !strings.Contains(strings.Join(logs, "\n"), "нераспознанных чисел 1") {
		t.Fatalf("progress = %q, want warning про нераспознанное число", strings.Join(logs, "\n"))
	}
}

// T20: dateTo WHM/deductions — RFC3339 конец дня UTC (спека date-time; иначе
// 400 "invalid parameter: dateTo"), item-returns — остаётся DATE.
func TestT20DateTimeToFormat(t *testing.T) {
	src := newFakeSource()
	fillAllParts(src)
	w := newFakeWriter()

	res, err := runDownloader(t, src, w, Options{
		From: "2026-12-01", To: "2026-12-11",
		Only: []string{PartMeasurements, PartDeductions, PartReturns},
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Errors != 0 {
		t.Fatalf("res.Errors = %d (%v)", res.Errors, res.ErrMessages)
	}

	const wantDateTime = "2026-12-11T23:59:59Z"
	if len(src.measurementsTo) != 1 || src.measurementsTo[0] != wantDateTime {
		t.Fatalf("measurements dateTo = %v, want [%s]", src.measurementsTo, wantDateTime)
	}
	if len(src.deductionsTo) != 1 || src.deductionsTo[0] != wantDateTime {
		t.Fatalf("deductions dateTo = %v, want [%s]", src.deductionsTo, wantDateTime)
	}
	if len(src.returnsTo) != 2 || src.returnsTo[0] != "2026-12-11" || src.returnsTo[1] != "2026-12-11" {
		t.Fatalf("returns dateTo = %v, want два раза 2026-12-11 (DATE)", src.returnsTo)
	}
}

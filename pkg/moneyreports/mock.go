package moneyreports

import (
	"context"
	"fmt"
	"time"

	"github.com/ilkoid/poncho-ai/pkg/wb"
)

// ============================================================================
// MockSource — детерминированный источник для --mock и тестов.
// Все семь частей непусты; статусы task-flow сразу done; ошибок нет.
// ============================================================================

// MockSource — детерминированный mock-источник (без API).
type MockSource struct {
	PaidStorageRows  []wb.PaidStorageRow
	AcceptanceRows   []wb.AcceptanceReportRow
	MeasurementRows  []wb.WarehouseMeasurementRow
	DeductionRows    []wb.DeductionRow
	ReturnRows       []wb.ItemReturnRow // archive
	ActiveReturnRows []wb.ItemReturnRow // active

	TariffBox    TariffBoxSnapshot
	TariffPallet TariffPalletSnapshot
	TariffReturn TariffReturnSnapshot
	Balance      BalanceSnapshot

	// Err — если задан, каждый вызов источника возвращает его (кроме статусов,
	// чтобы можно было смоделировать сбой конкретной ручки).
	Err error
}

var _ Source = (*MockSource)(nil)

// NewMockSource создаёт mock-источник с непустыми данными по всем частям.
func NewMockSource() *MockSource {
	return &MockSource{
		PaidStorageRows: []wb.PaidStorageRow{
			{
				Date: "2026-12-08", Warehouse: "Склад WB РФ", GiID: 41355954, ChrtID: 2267295950,
				Size: "128", Barcode: "4630636007638", Subject: "Куртки", Brand: "PlayToday",
				VendorCode: "32611371", NmID: 1502857195, Volume: 84.286,
				CalcType: "короба: товары свыше базы", WarehousePrice: 14.834336, BarcodesCount: 1,
				OriginalDate: "2026-12-08", TariffFixDate: "2026-09-15",
			},
			{
				Date: "2026-12-08", Warehouse: "Склад WB РФ", GiID: 41355954, ChrtID: 2267295950,
				Size: "128", Barcode: "4630636007638", Subject: "Куртки", Brand: "PlayToday",
				VendorCode: "32611371", NmID: 1502857195, Volume: 84.286,
				CalcType: "скидка по спецусловиям", WarehousePrice: -14.834336,
				OriginalDate: "2026-12-08", TariffFixDate: "2026-09-15",
			},
			{
				Date: "2026-12-08", Warehouse: "Склад WB РФ", ChrtID: 1791405149,
				Barcode: "4680618781735", Subject: "Брюки", Brand: "PlayToday",
				VendorCode: "32611372", NmID: 1217654232, Volume: 2.5,
				CalcType: "короба: товары ниже базы", WarehousePrice: 0.2, BarcodesCount: 5,
				OriginalDate: "2026-12-08", TariffFixDate: "2026-09-15",
			},
		},
		AcceptanceRows: []wb.AcceptanceReportRow{
			{Count: 40, GiCreateDate: "2026-11-04", IncomeID: 11834106, NmID: 123456789,
				ShkCreateDate: "2026-11-14", SubjectName: "Добавки пищевые", Total: 873.04},
			{Count: 12, GiCreateDate: "2026-11-04", IncomeID: 11834106, NmID: 123456790,
				ShkCreateDate: "2026-11-14", SubjectName: "Носки", Total: 240.5},
		},
		MeasurementRows: []wb.WarehouseMeasurementRow{
			{NmID: 200289474, SubjectName: "Куртки", DimID: 37436150, Volume: 24.924,
				Width: 67, Length: 31, Height: 12,
				PhotoURLs: []string{"https://example.invalid/1.jpg"}, Dt: "2024-03-23T10:30:52Z"},
			{NmID: 200289475, SubjectName: "Брюки", DimID: 37436151, Volume: 3.2,
				Width: 30, Length: 40, Height: 5, Dt: "2024-03-24T11:00:00Z"},
		},
		DeductionRows: []wb.DeductionRow{
			{DtBonus: "2026-01-01T00:00:00Z", NmID: 173257104, OldShkID: 40805496036,
				OldColor: "фуксия", OldSize: "146", OldSku: "4630047692225",
				OldVendorCode: "32321082", NewShkID: 47135551431, NewColor: "фуксия",
				NewSize: "134", NewSku: "4630047692188", NewVendorCode: "32321082",
				BonusSumm: 1903, BonusType: "Неверное вложение FBW"},
			{DtBonus: "2026-02-01T00:00:00Z", NmID: 173257105, OldShkID: 40805496037,
				NewShkID: 47135551432, BonusSumm: 188.5, BonusType: "Подмена FBW"},
		},
		ReturnRows: []wb.ItemReturnRow{
			{Sku: "4630047655565", Brand: "PlayToday", DstOfficeAddress: "Павловская Слобода",
				DstOfficeID: 136940, NmID: 166752645, OrderDt: "2024-01-02",
				ReturnType: "Возврат брака", ShkID: 12183566870,
				Srid: "06d81e413530403f8ee9ed8eb51c9999", ReturnStatus: "Выдано",
				SubjectName: "Туфли", TechSize: "38"},
			{Sku: "4630047655566", Brand: "PlayToday", NmID: 166752646, OrderDt: "2024-01-03",
				ReturnType: "Возврат брака", ShkID: 12183566871,
				Srid: "06d81e413530403f8ee9ed8eb51c999a", ReturnStatus: "Неподбор",
				SubjectName: "Туфли", TechSize: "39"},
		},
		ActiveReturnRows: []wb.ItemReturnRow{
			{Sku: "4630047655567", Brand: "PlayToday", NmID: 166752647, OrderDt: "2026-12-01",
				ReturnType: "Возврат брака", ShkID: 12183566872,
				Srid: "06d81e413530403f8ee9ed8eb51c999b", ReturnStatus: "В пути",
				SubjectName: "Туфли", TechSize: "40"},
		},
		TariffBox: TariffBoxSnapshot{
			Currency: "RUB", DtTillMax: "2026-12-19",
			Warehouses: []wb.TariffBoxWarehouse{
				{WarehouseName: "Склад ПФЦ РФ", GeoName: "Россия",
					BoxDeliveryBase: mustRate("78,2"), BoxStorageBase: mustRate("0,12")},
				{WarehouseName: "Маркетплейс: Казахстан", GeoName: "СНГ",
					BoxDeliveryBase: mustRate("46"), BoxStorageBase: mustRate("-")},
			},
		},
		TariffPallet: TariffPalletSnapshot{
			Currency: "RUB", DtTillMax: "2026-12-19",
			Warehouses: []wb.TariffPalletWarehouse{
				{WarehouseName: "Атакент", PalletDeliveryValueBase: mustRate("32,2"),
					PalletStorageValueExpr: mustRate("12.65")},
			},
		},
		TariffReturn: TariffReturnSnapshot{
			Currency: "RUB",
			Warehouses: []wb.TariffReturnWarehouse{
				{WarehouseName: "Склад WB РФ ДФО СГТ", DeliveryDumpKgtOfficeBase: mustRate("1 046")},
				{WarehouseName: "Базовые тарифы", DeliveryDumpKgtOfficeBase: mustRate("1 046")},
			},
		},
		Balance: BalanceSnapshot{
			SnapshotTS: time.Now(), Currency: "RUB", Current: 123456.78, ForWithdraw: 0,
		},
	}
}

// mustRate собирает RateValue из строки (nil для "-"/"").
func mustRate(raw string) wb.RateValue {
	var v wb.RateValue
	_ = v.UnmarshalJSON([]byte(`"` + raw + `"`))
	return v
}

func (m *MockSource) CreatePaidStorageTask(_ context.Context, _, _ string) (string, error) {
	if m.Err != nil {
		return "", m.Err
	}
	return "mock-paid-storage-task", nil
}

func (m *MockSource) PaidStorageStatus(_ context.Context, _ string) (string, error) {
	return wb.WrStatusDone, nil
}

func (m *MockSource) StreamPaidStorage(_ context.Context, _ string, cb func([]wb.PaidStorageRow) error) (int, error) {
	if m.Err != nil {
		return 0, m.Err
	}
	if len(m.PaidStorageRows) > 0 {
		if err := cb(m.PaidStorageRows); err != nil {
			return 0, err
		}
	}
	return len(m.PaidStorageRows), nil
}

func (m *MockSource) CreateAcceptanceTask(_ context.Context, _, _ string) (string, error) {
	if m.Err != nil {
		return "", m.Err
	}
	return "mock-acceptance-task", nil
}

func (m *MockSource) AcceptanceStatus(_ context.Context, _ string) (string, error) {
	return wb.WrStatusDone, nil
}

func (m *MockSource) StreamAcceptance(_ context.Context, _ string, cb func([]wb.AcceptanceReportRow) error) (int, error) {
	if m.Err != nil {
		return 0, m.Err
	}
	if len(m.AcceptanceRows) > 0 {
		if err := cb(m.AcceptanceRows); err != nil {
			return 0, err
		}
	}
	return len(m.AcceptanceRows), nil
}

func (m *MockSource) WarehouseMeasurements(_ context.Context, _, _ string, cb func([]wb.WarehouseMeasurementRow) error) (int, int, error) {
	if m.Err != nil {
		return 0, 0, m.Err
	}
	if len(m.MeasurementRows) > 0 {
		if err := cb(m.MeasurementRows); err != nil {
			return 0, 0, err
		}
	}
	return len(m.MeasurementRows), len(m.MeasurementRows), nil
}

func (m *MockSource) Deductions(_ context.Context, _, _ string, cb func([]wb.DeductionRow) error) (int, int, error) {
	if m.Err != nil {
		return 0, 0, m.Err
	}
	if len(m.DeductionRows) > 0 {
		if err := cb(m.DeductionRows); err != nil {
			return 0, 0, err
		}
	}
	return len(m.DeductionRows), len(m.DeductionRows), nil
}

func (m *MockSource) ItemReturns(_ context.Context, _, _, status string, cb func([]wb.ItemReturnRow) error) (int, int, error) {
	if m.Err != nil {
		return 0, 0, m.Err
	}
	rows := m.ReturnRows
	if status == wb.ItemReturnStatusActive {
		rows = m.ActiveReturnRows
	}
	if len(rows) > 0 {
		if err := cb(rows); err != nil {
			return 0, 0, err
		}
	}
	return len(rows), len(rows), nil
}

func (m *MockSource) TariffsBox(_ context.Context, _ string) (*TariffBoxSnapshot, error) {
	if m.Err != nil {
		return nil, m.Err
	}
	return &m.TariffBox, nil
}

func (m *MockSource) TariffsPallet(_ context.Context, _ string) (*TariffPalletSnapshot, error) {
	if m.Err != nil {
		return nil, m.Err
	}
	return &m.TariffPallet, nil
}

func (m *MockSource) TariffsReturn(_ context.Context, _ string) (*TariffReturnSnapshot, error) {
	if m.Err != nil {
		return nil, m.Err
	}
	return &m.TariffReturn, nil
}

func (m *MockSource) AccountBalance(_ context.Context) (*BalanceSnapshot, error) {
	if m.Err != nil {
		return nil, m.Err
	}
	snap := m.Balance
	snap.SnapshotTS = time.Now()
	return &snap, nil
}

// ============================================================================
// DiscardWriter — no-op писатель для --mock/--dry-run и тестов домена:
// симулирует staging/агрегат/upsert/снапшот-семантику в памяти.
// ============================================================================

// DiscardWriter — реализация Writer без БД.
type DiscardWriter struct {
	counts Counts

	stagingRows int64
	tasks       map[string]TaskRecord
	downloaded  map[windowKey]time.Time
	maxMeasure  string
	maxDeduct   string

	// Calls — сколько Writer-методов вызвано (для тестов/отчёта).
	Calls int
}

// windowKey — ключ успешно скачанного окна (W1).
type windowKey struct {
	reportType string
	from       string
	to         string
}

var _ Writer = (*DiscardWriter)(nil)

// NewDiscardWriter создаёт no-op писатель с пустыми таблицами.
func NewDiscardWriter() *DiscardWriter {
	return &DiscardWriter{
		tasks:      make(map[string]TaskRecord),
		downloaded: make(map[windowKey]time.Time),
	}
}

func (w *DiscardWriter) TruncatePaidStorageStaging(_ context.Context) error {
	w.stagingRows = 0
	w.Calls++
	return nil
}

func (w *DiscardWriter) SavePaidStorageBatch(_ context.Context, rows []wb.PaidStorageRow) (int, error) {
	w.stagingRows += int64(len(rows))
	w.Calls++
	return len(rows), nil
}

// ReplacePaidStorageWindow симулирует агрегат: число агрегатов = числу строк
// staging (mock-данные не группируются); пустой staging — ошибка контракта.
func (w *DiscardWriter) ReplacePaidStorageWindow(_ context.Context, _, _ string) (int, error) {
	if w.stagingRows == 0 {
		return 0, fmt.Errorf("moneyreports replace_paid_storage_window: пустой staging — окно не заменено")
	}
	w.counts.PaidStorageDaily += w.stagingRows
	n := int(w.stagingRows)
	w.stagingRows = 0
	w.Calls++
	return n, nil
}

// ReplaceAcceptanceReportRows симулирует replace окна: пустой набор — ошибка.
func (w *DiscardWriter) ReplaceAcceptanceReportRows(_ context.Context, _, _ string, rows []wb.AcceptanceReportRow) (int, error) {
	if len(rows) == 0 {
		return 0, fmt.Errorf("moneyreports replace_acceptance_report_rows: пустой набор — окно не заменено")
	}
	w.counts.AcceptanceReportRows = int64(len(rows))
	w.Calls++
	return len(rows), nil
}

func (w *DiscardWriter) SaveWarehouseMeasurements(_ context.Context, rows []wb.WarehouseMeasurementRow) (int, error) {
	for _, row := range rows {
		if row.Dt > w.maxMeasure {
			w.maxMeasure = row.Dt
		}
	}
	w.counts.WarehouseMeasurements += int64(len(rows))
	w.Calls++
	return len(rows), nil
}

func (w *DiscardWriter) SaveDeductions(_ context.Context, rows []wb.DeductionRow) (int, error) {
	for _, row := range rows {
		if row.DtBonus > w.maxDeduct {
			w.maxDeduct = row.DtBonus
		}
	}
	w.counts.Deductions += int64(len(rows))
	w.Calls++
	return len(rows), nil
}

func (w *DiscardWriter) SaveItemReturns(_ context.Context, rows []wb.ItemReturnRow) (int, error) {
	w.counts.ItemReturns += int64(len(rows))
	w.Calls++
	return len(rows), nil
}

func (w *DiscardWriter) ReplaceTariffsBox(_ context.Context, _ string, snap TariffBoxSnapshot) (int, error) {
	if len(snap.Warehouses) == 0 {
		return 0, fmt.Errorf("moneyreports replace_tariffs_box: пустой набор — снапшот не заменён")
	}
	w.counts.TariffBoxSnapshots = int64(len(snap.Warehouses))
	w.Calls++
	return len(snap.Warehouses), nil
}

func (w *DiscardWriter) ReplaceTariffsPallet(_ context.Context, _ string, snap TariffPalletSnapshot) (int, error) {
	if len(snap.Warehouses) == 0 {
		return 0, fmt.Errorf("moneyreports replace_tariffs_pallet: пустой набор — снапшот не заменён")
	}
	w.counts.TariffPalletSnapshots = int64(len(snap.Warehouses))
	w.Calls++
	return len(snap.Warehouses), nil
}

func (w *DiscardWriter) ReplaceTariffsReturn(_ context.Context, _ string, snap TariffReturnSnapshot) (int, error) {
	if len(snap.Warehouses) == 0 {
		return 0, fmt.Errorf("moneyreports replace_tariffs_return: пустой набор — снапшот не заменён")
	}
	w.counts.TariffReturnSnapshots = int64(len(snap.Warehouses))
	w.Calls++
	return len(snap.Warehouses), nil
}

func (w *DiscardWriter) SaveAccountBalance(_ context.Context, _ BalanceSnapshot) (int, error) {
	w.counts.AccountBalanceSnapshots++
	w.Calls++
	return 1, nil
}

func (w *DiscardWriter) SaveTask(_ context.Context, task TaskRecord) error {
	w.tasks[task.TaskID] = task
	if task.Status == wb.WrStatusDone && task.Error == "" {
		w.downloaded[windowKey{reportType: task.ReportType, from: task.DateFrom, to: task.DateTo}] = time.Now()
	}
	w.counts.MoneyReportTasks = int64(len(w.tasks))
	w.Calls++
	return nil
}

// HasDownloadedWindow — W1: успешное окно младше newerThan.
func (w *DiscardWriter) HasDownloadedWindow(_ context.Context, reportType, dateFrom, dateTo string, newerThan time.Time) (bool, error) {
	at, ok := w.downloaded[windowKey{reportType: reportType, from: dateFrom, to: dateTo}]
	return ok && !at.Before(newerThan), nil
}

// MaxMeasurementDt / MaxDeductionDt — watermark из смоделированных строк.
func (w *DiscardWriter) MaxMeasurementDt(_ context.Context) (string, bool, error) {
	return w.maxMeasure, w.maxMeasure != "", nil
}

func (w *DiscardWriter) MaxDeductionDt(_ context.Context) (string, bool, error) {
	return w.maxDeduct, w.maxDeduct != "", nil
}

// Counts отдаёт смоделированные totals.
func (w *DiscardWriter) Counts(_ context.Context) (Counts, error) {
	return w.counts, nil
}

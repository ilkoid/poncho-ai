package finreports

import (
	"context"
	"fmt"

	"github.com/ilkoid/poncho-ai/pkg/wb"
)

// ============================================================================
// MockSource — детерминированный источник для --mock и тестов.
// Все четыре части непусты; ошибок нет.
// ============================================================================

// MockSource — детерминированный mock-источник (без API).
type MockSource struct {
	SalesHeaders     []SalesReportHeader
	SalesRows        []wb.RealizationReportRow
	AcquiringHeaders []AcquiringReportHeader
	AcquiringRowList []wb.AcquiringDetailedRow
	TariffRows       []CommissionTariff

	// Err — если задан, каждый вызов источника возвращает его.
	Err error
}

var _ Source = (*MockSource)(nil)

// NewMockSource создаёт mock-источник: 2 шапки отчётов реализации (основной и
// по выкупам), 3 строки детализации, 1 шапка и 2 строки эквайринга,
// 2 тарифа комиссии (RF-набор).
func NewMockSource() *MockSource {
	return &MockSource{
		SalesHeaders: []SalesReportHeader{
			{
				ReportID: 79920261201, SellerFinanceName: "ООО Ромашка", DateFrom: "2026-12-01",
				DateTo: "2026-12-01", CreateDate: "2026-12-02", Currency: "RUB", ReportType: 1,
				RetailAmountSum: 24324883.21, ForPaySum: 17945984.88, DeliveryServiceSum: 180,
				DeductionSum: 3715781, PenaltySum: 33108.4, CashbackAmountSum: 76150,
				CashbackDiscountSum: 197204, CashbackCommissionChangeSum: 17313.02,
				BankPaymentSum: 14103452.46, PaymentSchedule: "0",
			},
			{
				ReportID: 799202612011, SellerFinanceName: "ООО Ромашка", DateFrom: "2026-12-01",
				DateTo: "2026-12-01", CreateDate: "2026-12-02", Currency: "RUB", ReportType: 2,
				RetailAmountSum: 568789.60, ForPaySum: 421224.00, BankPaymentSum: 421224,
			},
		},
		SalesRows: []wb.RealizationReportRow{
			{
				RrdID: 3139285453476, RealizationReportID: 79920261201, DocTypeName: "Продажа",
				NmID: 95619686, SupplierArticle: "32232302", SubjectName: "Мини-печи",
				Quantity: 1, PPVzForPay: 6084.06, RetailAmount: 10814, CommissionPercent: 41.6,
				SaleDT: "2026-12-01T00:00:00Z", RRDT: "2026-12-01", DeliveryAmount: 1,
				Title: "Мини-печь", OrderID: 2816993144,
			},
			{
				RrdID: 3139285453477, RealizationReportID: 79920261201, DocTypeName: "Возврат",
				NmID: 95619686, SupplierArticle: "32232302", SubjectName: "Мини-печи",
				Quantity: 1, PPVzForPay: -1000, RetailAmount: -2000, ReturnAmount: 1,
				SaleDT: "2026-12-01T00:00:00Z", RRDT: "2026-12-01",
			},
			{
				RrdID: 3139285453478, RealizationReportID: 79920261201, DocTypeName: "Продажа",
				NmID: 95619687, SupplierArticle: "32232303", SubjectName: "Мини-печи",
				Quantity: 0, PPVzForPay: -316.49, AcquiringFee: 316.49,
				SupplierOperName: "Корректировка эквайринга", SaleDT: "2026-12-01T00:00:00Z",
			},
		},
		AcquiringHeaders: []AcquiringReportHeader{
			{
				ReportID: 1234567, SellerFinanceName: "ООО Ромашка", DateFrom: "2026-12-01",
				DateTo: "2026-12-01", CreateDate: "2026-12-02", Currency: "RUB",
				AcquiringFeeSum: 14.89, AcquiringFeeVatSum: 4.06,
			},
		},
		AcquiringRowList: []wb.AcquiringDetailedRow{
			{
				RrdID: 1232610467, ReportID: 1234567, AcqDate: "2026-12-01", SaleDate: "2026-12-01",
				DocTypeName: "Продажа", NmID: 1234567, RetailAmount: 367, AcquiringFee: 14.89,
				AcquiringFeeVat: 4.06, AcquiringBank: "Тинькофф", Tin: "010101010101",
				Kpp: "7701123301", InvoiceNumber: "С/Ф 123", InvoiceDate: "2026-11-30",
				ShkID: 1239159661, Srid: "D0.r3f80c3eec6f845c6840128b4c19986f9.0.0", Currency: "RUB",
			},
			{
				RrdID: 1232610468, ReportID: 1234567, AcqDate: "2026-12-01", SaleDate: "2026-12-01",
				DocTypeName: "Возврат", NmID: 1234568, RetailAmount: -100, AcquiringFee: -4,
				AcquiringFeeVat: -1, AcquiringBank: "Тинькофф", Currency: "RUB",
			},
		},
		TariffRows: []CommissionTariff{
			{
				SubjectID: 69, SubjectName: "Блузки", ParentID: 1, ParentName: "Одежда",
				KgvpBooking: 15.5, KgvpMarketplace: 18, KgvpPickup: 12, KgvpSupplier: 10.5,
				KgvpSupplierExpress: 22, PaidStorageKgvp: 25.75,
			},
			{
				SubjectID: 11, SubjectName: "Носки", ParentID: 1, ParentName: "Одежда",
				KgvpBooking: 14, KgvpMarketplace: 16, KgvpPickup: 11, KgvpSupplier: 9,
				KgvpSupplierExpress: 20, PaidStorageKgvp: 24,
			},
		},
	}
}

func (m *MockSource) ListSalesReports(_ context.Context, _, _ string) ([]SalesReportHeader, error) {
	if m.Err != nil {
		return nil, m.Err
	}
	return m.SalesHeaders, nil
}

func (m *MockSource) SalesReportRows(_ context.Context, _, _ string, cb func([]wb.RealizationReportRow) error) (int, error) {
	if m.Err != nil {
		return 0, m.Err
	}
	if len(m.SalesRows) > 0 {
		if err := cb(m.SalesRows); err != nil {
			return 0, err
		}
	}
	return len(m.SalesRows), nil
}

func (m *MockSource) ListAcquiring(_ context.Context, _, _ string) ([]AcquiringReportHeader, error) {
	if m.Err != nil {
		return nil, m.Err
	}
	return m.AcquiringHeaders, nil
}

func (m *MockSource) AcquiringRows(_ context.Context, _, _ string, cb func([]wb.AcquiringDetailedRow) error) (int, error) {
	if m.Err != nil {
		return 0, m.Err
	}
	if len(m.AcquiringRowList) > 0 {
		if err := cb(m.AcquiringRowList); err != nil {
			return 0, err
		}
	}
	return len(m.AcquiringRowList), nil
}

func (m *MockSource) CommissionTariffs(_ context.Context) ([]CommissionTariff, error) {
	if m.Err != nil {
		return nil, m.Err
	}
	return m.TariffRows, nil
}

// ============================================================================
// DiscardWriter — no-op писатель для --mock/--dry-run и тестов домена:
// симулирует upsert/снапшот-семантику в памяти.
// ============================================================================

// DiscardWriter — реализация Writer без БД.
type DiscardWriter struct {
	counts Counts

	// Calls — сколько Writer-методов вызвано (для тестов/отчёта).
	Calls int
}

var _ Writer = (*DiscardWriter)(nil)

// NewDiscardWriter создаёт no-op писатель с пустыми таблицами.
func NewDiscardWriter() *DiscardWriter {
	return &DiscardWriter{}
}

func (w *DiscardWriter) SaveSalesReportHeaders(_ context.Context, rows []SalesReportHeader) (int, error) {
	w.counts.SalesReportHeaders += int64(len(rows))
	w.Calls++
	return len(rows), nil
}

func (w *DiscardWriter) SaveSalesReportRows(_ context.Context, rows []wb.RealizationReportRow) (int, error) {
	w.counts.SalesReportRows += int64(len(rows))
	w.Calls++
	return len(rows), nil
}

func (w *DiscardWriter) SaveAcquiringReportHeaders(_ context.Context, rows []AcquiringReportHeader) (int, error) {
	w.counts.AcquiringReportHeaders += int64(len(rows))
	w.Calls++
	return len(rows), nil
}

func (w *DiscardWriter) SaveAcquiringReportRows(_ context.Context, rows []wb.AcquiringDetailedRow) (int, error) {
	w.counts.AcquiringReportRows += int64(len(rows))
	w.Calls++
	return len(rows), nil
}

// ReplaceCommissionTariffs симулирует снапшот: пустой набор — ошибка без
// изменения счётчика (контракт репозитория).
func (w *DiscardWriter) ReplaceCommissionTariffs(_ context.Context, _ string, rows []CommissionTariff) (int, error) {
	if len(rows) == 0 {
		return 0, fmt.Errorf("finreports replace_commission_tariffs: пустой набор — снапшот не заменён")
	}
	w.counts.CommissionTariffs = int64(len(rows))
	w.Calls++
	return len(rows), nil
}

// Counts отдаёт смоделированные totals.
func (w *DiscardWriter) Counts(_ context.Context) (Counts, error) {
	return w.counts, nil
}

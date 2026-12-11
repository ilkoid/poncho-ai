package finreports

import (
	"context"
	"fmt"

	"github.com/ilkoid/poncho-ai/pkg/config"
	"github.com/ilkoid/poncho-ai/pkg/wb"
)

// salesReportPeriod — периодичность отчётов реализации. Daily-отчёты
// существуют и используются sales-загрузчиком; weekly — default спеки,
// поэтому period передаём явно.
const salesReportPeriod = "daily"

// WBSource — тонкий адаптер *wb.Client → Source: вызовы finance/common API и
// конвертация wb.* → доменные строки.
type WBSource struct {
	client         *wb.Client
	financeBaseURL string
	tariffsBaseURL string
	rl             config.FinReportsRateLimits
}

var _ Source = (*WBSource)(nil)

// NewWBSource создаёт источник поверх готового клиента WB. Пустые baseURL
// подставляются дефолтными хостами (finance-api / common-api).
func NewWBSource(client *wb.Client, financeBaseURL, tariffsBaseURL string, rl config.FinReportsRateLimits) *WBSource {
	if financeBaseURL == "" {
		financeBaseURL = wb.FinanceReportsBaseURL
	}
	if tariffsBaseURL == "" {
		tariffsBaseURL = wb.CommonAPIBaseURL
	}
	return &WBSource{client: client, financeBaseURL: financeBaseURL, tariffsBaseURL: tariffsBaseURL, rl: rl}
}

// ListSalesReports отдаёт шапки отчётов реализации за период.
func (s *WBSource) ListSalesReports(ctx context.Context, from, to string) ([]SalesReportHeader, error) {
	items, err := s.client.SalesReportList(ctx, s.financeBaseURL,
		s.rl.SalesList, s.rl.SalesListBurst,
		wb.SalesReportListReq{DateFrom: from, DateTo: to, Period: salesReportPeriod})
	if err != nil {
		return nil, fmt.Errorf("sales-reports/list: %w", err)
	}
	rows := make([]SalesReportHeader, 0, len(items))
	for _, it := range items {
		rows = append(rows, SalesReportHeader{
			ReportID:          it.ReportID,
			SellerFinanceName: it.SellerFinanceName,
			DateFrom:          it.DateFrom,
			DateTo:            it.DateTo,
			CreateDate:        it.CreateDate,
			Currency:          it.Currency,
			ReportType:        it.ReportType,

			RetailAmountSum:             float64(it.RetailAmountSum),
			ForPaySum:                   float64(it.ForPaySum),
			AvgSalePercent:              float64(it.AvgSalePercent),
			DeliveryServiceSum:          float64(it.DeliveryServiceSum),
			PaidStorageSum:              float64(it.PaidStorageSum),
			PaidAcceptanceSum:           float64(it.PaidAcceptanceSum),
			DeductionSum:                float64(it.DeductionSum),
			PenaltySum:                  float64(it.PenaltySum),
			AdditionalPaymentSum:        float64(it.AdditionalPaymentSum),
			CashbackAmountSum:           float64(it.CashbackAmountSum),
			CashbackDiscountSum:         float64(it.CashbackDiscountSum),
			CashbackCommissionChangeSum: float64(it.CashbackCommissionChangeSum),
			BankPaymentSum:              float64(it.BankPaymentSum),

			PaymentSchedule: it.PaymentSchedule,
		})
	}
	return rows, nil
}

// SalesReportRows перебирает детализацию отчётов реализации за период,
// передавая партии строк в callback. Возвращает число строк.
func (s *WBSource) SalesReportRows(ctx context.Context, from, to string, cb func([]wb.RealizationReportRow) error) (int, error) {
	n, err := s.client.SalesReportDetailedIterator(ctx, s.financeBaseURL,
		s.rl.SalesDetailed, s.rl.SalesDetailedBurst, from, to, salesReportPeriod, cb)
	if err != nil {
		return n, fmt.Errorf("sales-reports/detailed: %w", err)
	}
	return n, nil
}

// ListAcquiring отдаёт шапки отчётов об издержках на приём платежей.
func (s *WBSource) ListAcquiring(ctx context.Context, from, to string) ([]AcquiringReportHeader, error) {
	items, err := s.client.AcquiringReportList(ctx, s.financeBaseURL,
		s.rl.Acquiring, s.rl.AcquiringBurst, from, to)
	if err != nil {
		return nil, fmt.Errorf("acquiring/list: %w", err)
	}
	rows := make([]AcquiringReportHeader, 0, len(items))
	for _, it := range items {
		rows = append(rows, AcquiringReportHeader{
			ReportID:           it.ReportID,
			SellerFinanceName:  it.SellerFinanceName,
			DateFrom:           it.DateFrom,
			DateTo:             it.DateTo,
			CreateDate:         it.CreateDate,
			Currency:           it.Currency,
			AcquiringFeeSum:    float64(it.AcquiringFeeSum),
			AcquiringFeeVatSum: float64(it.AcquiringFeeVatSum),
		})
	}
	return rows, nil
}

// AcquiringRows перебирает детализацию отчётов об издержках на приём
// платежей, передавая партии строк в callback. Возвращает число строк.
func (s *WBSource) AcquiringRows(ctx context.Context, from, to string, cb func([]wb.AcquiringDetailedRow) error) (int, error) {
	n, err := s.client.AcquiringReportDetailedIterator(ctx, s.financeBaseURL,
		s.rl.Acquiring, s.rl.AcquiringBurst, from, to, cb)
	if err != nil {
		return n, fmt.Errorf("acquiring/detailed: %w", err)
	}
	return n, nil
}

// CommissionTariffs отдаёт комиссии WB по категориям (снапшот на дату прогона).
func (s *WBSource) CommissionTariffs(ctx context.Context) ([]CommissionTariff, error) {
	res, err := s.client.GetTariffsCommission(ctx, s.tariffsBaseURL,
		s.rl.Tariffs, s.rl.TariffsBurst, "")
	if err != nil {
		return nil, fmt.Errorf("tariffs/commission: %w", err)
	}
	rows := make([]CommissionTariff, 0, len(res.Report))
	for _, it := range res.Report {
		rows = append(rows, CommissionTariff{
			SubjectID:   int64(it.SubjectID),
			SubjectName: it.SubjectName,
			ParentID:    int64(it.ParentID),
			ParentName:  it.ParentName,

			KgvpBooking:         float64(it.KgvpBooking),
			KgvpMarketplace:     float64(it.KgvpMarketplace),
			KgvpPickup:          float64(it.KgvpPickup),
			KgvpSupplier:        float64(it.KgvpSupplier),
			KgvpSupplierExpress: float64(it.KgvpSupplierExpress),
			PaidStorageKgvp:     float64(it.PaidStorageKgvp),

			KgvpChina:         float64(it.KgvpChina),
			KgvpTurkey:        float64(it.KgvpTurkey),
			KgvpMarketplaceUz: float64(it.KgvpMarketplaceUz),
			KgvpPaidStorageUz: float64(it.KgvpPaidStorageUz),
			KgvpSupplierUz:    float64(it.KgvpSupplierUz),
			KgvpUAE:           float64(it.KgvpUAE),
		})
	}
	return rows, nil
}

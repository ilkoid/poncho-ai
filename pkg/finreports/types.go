// Package finreports — v2-загрузчик сырья финансовых отчётов WB.
//
// Четыре части прогона (--only):
//   - headers   — шапки отчётов реализации (POST /api/finance/v1/sales-reports/list);
//   - rows      — построчная детализация отчётов реализации
//     (POST /api/finance/v1/sales-reports/detailed, rrdId-курсор);
//   - acquiring — отчёты об издержках на приём платежей
//     (POST /api/finance/v1/acquiring/list + /detailed);
//   - tariffs   — комиссии WB по категориям
//     (GET /api/v1/tariffs/commission, снапшот на дату прогона).
//
// Домен — ТОЛЬКО сырьё для юнит-экономики: витрин, себестоимости и налога
// здесь нет (задача координатора отдельно).
//
// Семантика:
//   - ошибка части копится в Result.Errors, остальные части выполняются;
//   - пустой ответ headers/rows/acquiring легитимен и ничего не затирает
//     (upsert без delete);
//   - пустой ответ tariffs — ошибка: снапшот НЕ заменяется, старые строки целы.
//
// Домен зависит только от интерфейсов Source/Writer, не от storage-пакетов.
package finreports

import (
	"context"
	"fmt"
	"strings"

	"github.com/ilkoid/poncho-ai/pkg/wb"
)

// Имена частей прогона для --only (порядок — канонический порядок загрузки).
const (
	PartHeaders   = "headers"
	PartRows      = "rows"
	PartAcquiring = "acquiring"
	PartTariffs   = "tariffs"
)

// AllParts — все четыре части в каноническом порядке.
var AllParts = []string{PartHeaders, PartRows, PartAcquiring, PartTariffs}

var partSet = func() map[string]bool {
	m := make(map[string]bool, len(AllParts))
	for _, name := range AllParts {
		m[name] = true
	}
	return m
}()

// ParseOnly валидирует и нормализует список частей прогона.
// Пустой вход — все четыре. Пустой элемент или неизвестное имя — ошибка до
// любых вызовов Source/Writer.
func ParseOnly(only []string) ([]string, error) {
	if len(only) == 0 {
		return append([]string(nil), AllParts...), nil
	}
	seen := make(map[string]bool, len(only))
	out := make([]string, 0, len(only))
	for _, raw := range only {
		name := strings.TrimSpace(raw)
		if name == "" {
			return nil, fmt.Errorf("finreports: пустая часть в --only (допустимо: %s)", strings.Join(AllParts, ", "))
		}
		if !partSet[name] {
			return nil, fmt.Errorf("finreports: неизвестная часть %q в --only (допустимо: %s)", name, strings.Join(AllParts, ", "))
		}
		if seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, name)
	}
	return out, nil
}

// Selected сообщает, входит ли часть в нормализованный набор.
func Selected(only []string, name string) bool {
	for _, v := range only {
		if v == name {
			return true
		}
	}
	return false
}

// SalesReportHeader — шапка отчёта реализации (доменное представление
// wb.SalesReportListItem: flexFloat → float64).
type SalesReportHeader struct {
	ReportID          int64
	SellerFinanceName string
	DateFrom          string
	DateTo            string
	CreateDate        string
	Currency          string
	ReportType        int

	RetailAmountSum             float64
	ForPaySum                   float64
	AvgSalePercent              float64
	DeliveryServiceSum          float64
	PaidStorageSum              float64
	PaidAcceptanceSum           float64
	DeductionSum                float64
	PenaltySum                  float64
	AdditionalPaymentSum        float64
	CashbackAmountSum           float64
	CashbackDiscountSum         float64
	CashbackCommissionChangeSum float64
	BankPaymentSum              float64

	PaymentSchedule string
}

// AcquiringReportHeader — шапка отчёта об издержках на приём платежей
// (wb.AcquiringReportSummary).
type AcquiringReportHeader struct {
	ReportID           int64
	SellerFinanceName  string
	DateFrom           string
	DateTo             string
	CreateDate         string
	Currency           string
	AcquiringFeeSum    float64
	AcquiringFeeVatSum float64
}

// CommissionTariff — комиссии WB по предмету (wb.CommissionItem). Разные
// страны получают разные наборы kgvp*-полей; незаполненные остаются 0.
type CommissionTariff struct {
	SubjectID   int64
	SubjectName string
	ParentID    int64
	ParentName  string

	KgvpBooking         float64
	KgvpMarketplace     float64
	KgvpPickup          float64
	KgvpSupplier        float64
	KgvpSupplierExpress float64
	PaidStorageKgvp     float64

	KgvpChina         float64
	KgvpTurkey        float64
	KgvpMarketplaceUz float64
	KgvpPaidStorageUz float64
	KgvpSupplierUz    float64
	KgvpUAE           float64
}

// Counts — фактические totals пяти таблиц после прогона.
type Counts struct {
	SalesReportHeaders     int64
	SalesReportRows        int64
	AcquiringReportHeaders int64
	AcquiringReportRows    int64
	CommissionTariffs      int64
}

// Options — параметры прогона.
type Options struct {
	// From/To — период отчётов (YYYY-MM-DD или RFC3339, время МСК).
	// Оба обязательны: диапазон вычисляет CLI (--from/--to или --days).
	From string
	To   string

	// Only — части прогона (имена из AllParts; пусто = все).
	Only []string

	// OnProgress — колбэк статусов (nil = без вывода).
	OnProgress func(format string, args ...any)
}

// Result — итог прогона.
type Result struct {
	// Only — фактически обработанные части (после ParseOnly).
	Only []string

	// Counts — totals таблиц после записи.
	Counts Counts

	Errors      int
	ErrMessages []string
}

// addErr фиксирует ошибку прогона (без остановки — решение принимает вызывающий).
func (r *Result) addErr(msg string) {
	r.Errors++
	if len(r.ErrMessages) < 50 {
		r.ErrMessages = append(r.ErrMessages, msg)
	}
}

// Source — источник сырья финансовых отчётов. Реализуется WBSource (реальный
// API) и MockSource (--mock и тесты).
type Source interface {
	ListSalesReports(ctx context.Context, from, to string) ([]SalesReportHeader, error)
	SalesReportRows(ctx context.Context, from, to string, cb func([]wb.RealizationReportRow) error) (int, error)
	ListAcquiring(ctx context.Context, from, to string) ([]AcquiringReportHeader, error)
	AcquiringRows(ctx context.Context, from, to string, cb func([]wb.AcquiringDetailedRow) error) (int, error)
	CommissionTariffs(ctx context.Context) ([]CommissionTariff, error)
}

// Writer — персистентность сырья (5 таблиц + Counts).
//
// Headers/rows/acquiring — upsert по естественному ключу (ретро-изменения
// отчётов допустимы); пустой набор — валидный no-op. Тарифы — снапшот:
// DELETE WHERE snapshot_date + INSERT в одной tx; пустой набор — ошибка.
type Writer interface {
	SaveSalesReportHeaders(ctx context.Context, rows []SalesReportHeader) (int, error)
	SaveSalesReportRows(ctx context.Context, rows []wb.RealizationReportRow) (int, error)
	SaveAcquiringReportHeaders(ctx context.Context, rows []AcquiringReportHeader) (int, error)
	SaveAcquiringReportRows(ctx context.Context, rows []wb.AcquiringDetailedRow) (int, error)
	ReplaceCommissionTariffs(ctx context.Context, snapshotDate string, rows []CommissionTariff) (int, error)
	Counts(ctx context.Context) (Counts, error)
}

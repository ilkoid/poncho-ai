// Package moneyreports — v2-загрузчик money-отчётов WB (PG-only).
//
// Семь частей прогона (--only):
//   - storage      — платное хранение (GET /api/v1/paid_storage, task-flow;
//     download — поток ≥1.3 ГБ за 8 дней, окно ≤8 дней);
//   - acceptance   — операции приёмки (GET /api/v1/acceptance_report,
//     task-flow, окно ≤31 дня; 204 при done = нет данных);
//   - measurements — замеры склада (GET /api/analytics/v1/warehouse-measurements,
//     offset-пагинация, ключ dimId);
//   - deductions   — подмены/неверные вложения (GET /api/analytics/v1/deductions,
//     offset-пагинация, ключ dtBonus+nmId+oldShkId+newShkId+bonusSumm);
//   - returns      — возвраты (GET /api/analytics/v1/item-returns,
//     offset-пагинация, ключ srid; 204 = пустая страница);
//   - tariffs      — тарифы box/pallet/return (common-api, снапшоты на дату);
//   - balance      — баланс продавца (finance-api, снапшот на момент прогона).
//
// Семантика:
//   - ошибка части копится в Result.Errors, остальные части выполняются;
//   - пустые ответы не затирают прошлое: storage/acceptance — пустой поток
//     (0 строк/204) не вызывает replace окна; measurements/deductions — total=0
//     не пишется; returns — 204 не пишет; tariffs — пустой warehouseList —
//     ОШИБКА, снапшот не заменяется; balance — снапшот всегда один;
//   - пагинация проверяется на полноту: собрано < total/count ⇒ ошибка части;
//   - storage: сырые строки идут в UNLOGGED staging батчами, затем
//     ReplacePaidStorageWindow агрегирует SUM(warehouse_price) по разрезу
//     (date, original_date, nm_id, chrt_id, gi_id, calc_type, tariff_fix_date)
//     и заменяет окно в analytical.paid_storage_daily.
//
// Домен зависит только от интерфейсов Source/Writer, не от storage-пакетов.
package moneyreports

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/ilkoid/poncho-ai/pkg/wb"
)

// Имена частей прогона для --only (порядок — канонический порядок загрузки).
const (
	PartStorage      = "storage"
	PartAcceptance   = "acceptance"
	PartMeasurements = "measurements"
	PartDeductions   = "deductions"
	PartReturns      = "returns"
	PartTariffs      = "tariffs"
	PartBalance      = "balance"
)

// AllParts — все семь частей в каноническом порядке.
var AllParts = []string{
	PartStorage, PartAcceptance, PartMeasurements, PartDeductions,
	PartReturns, PartTariffs, PartBalance,
}

var partSet = func() map[string]bool {
	m := make(map[string]bool, len(AllParts))
	for _, name := range AllParts {
		m[name] = true
	}
	return m
}()

// ParseOnly валидирует и нормализует список частей прогона.
// Пустой вход — все семь. Пустой элемент или неизвестное имя — ошибка до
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
			return nil, fmt.Errorf("moneyreports: пустая часть в --only (допустимо: %s)", strings.Join(AllParts, ", "))
		}
		if !partSet[name] {
			return nil, fmt.Errorf("moneyreports: неизвестная часть %q в --only (допустимо: %s)", name, strings.Join(AllParts, ", "))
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

// TariffBoxSnapshot — снапшот тарифов box на дату (response-level метаданные
// + строки складов).
type TariffBoxSnapshot struct {
	Currency   string
	DtNextBox  string
	DtTillMax  string
	Warehouses []wb.TariffBoxWarehouse
}

// TariffPalletSnapshot — снапшот тарифов pallet.
type TariffPalletSnapshot struct {
	Currency     string
	DtNextPallet string
	DtTillMax    string
	Warehouses   []wb.TariffPalletWarehouse
}

// TariffReturnSnapshot — снапшот тарифов return (dtTillMax в API нет).
type TariffReturnSnapshot struct {
	Currency              string
	DtNextDeliveryDumpKgt string
	DtNextDeliveryDumpSrg string
	DtNextDeliveryDumpSup string
	Warehouses            []wb.TariffReturnWarehouse
}

// BalanceSnapshot — текущий баланс на момент прогона (одно значение, не ряд).
type BalanceSnapshot struct {
	SnapshotTS  time.Time
	Currency    string
	Current     float64
	ForWithdraw float64
}

// TaskRecord — запись журнала заданий task-flow (money_report_tasks).
// Нужна из-за отсутствия дедупа у create и 2-часового TTL отчёта: планировщик
// ведёт окно → taskId → status сам.
type TaskRecord struct {
	TaskID     string
	ReportType string // storage | acceptance
	DateFrom   string // YYYY-MM-DD
	DateTo     string // YYYY-MM-DD
	Status     string // wb.WrStatus*
	RowsLoaded int64
	Error      string
}

// Counts — фактические totals таблиц после прогона.
type Counts struct {
	PaidStorageDaily        int64
	AcceptanceReportRows    int64
	WarehouseMeasurements   int64
	Deductions              int64
	ItemReturns             int64
	TariffBoxSnapshots      int64
	TariffPalletSnapshots   int64
	TariffReturnSnapshots   int64
	AccountBalanceSnapshots int64
	MoneyReportTasks        int64
}

// Options — параметры прогона.
type Options struct {
	// From/To — период (YYYY-MM-DD или RFC3339, время МСК). Оба обязательны:
	// диапазон вычисляет CLI (--from/--to или --days).
	From string
	To   string

	// Only — части прогона (имена из AllParts; пусто = все).
	Only []string

	// FullArchive — для measurements/deductions не передавать dateFrom (API
	// отдаст с первых данных), для returns — с 2020-01-01. Для storage/
	// acceptance/tariffs/balance не влияет.
	FullArchive bool

	// PollInterval/PollTimeout — опрос статусов task-flow. Ноль = дефолты
	// (5s / 30min).
	PollInterval time.Duration
	PollTimeout  time.Duration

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

// Source — источник money-отчётов. Реализуется WBSource (реальный API) и
// MockSource (--mock и тесты).
//
// Пагинирующие методы вызывают callback для каждой страницы и возвращают
// (собрано, total). Стриминговые методы отдают батчи строк и число строк;
// 0 строк при 204 — валидный пустой ответ.
type Source interface {
	CreatePaidStorageTask(ctx context.Context, from, to string) (string, error)
	PaidStorageStatus(ctx context.Context, taskID string) (string, error)
	StreamPaidStorage(ctx context.Context, taskID string, cb func([]wb.PaidStorageRow) error) (int, error)

	CreateAcceptanceTask(ctx context.Context, from, to string) (string, error)
	AcceptanceStatus(ctx context.Context, taskID string) (string, error)
	StreamAcceptance(ctx context.Context, taskID string, cb func([]wb.AcceptanceReportRow) error) (int, error)

	WarehouseMeasurements(ctx context.Context, from, to string, cb func([]wb.WarehouseMeasurementRow) error) (collected, total int, err error)
	Deductions(ctx context.Context, from, to string, cb func([]wb.DeductionRow) error) (collected, total int, err error)
	// ItemReturns — одна страница-проход за status (archive|active). Downloader
	// делает два прохода по одному окну.
	ItemReturns(ctx context.Context, from, to, status string, cb func([]wb.ItemReturnRow) error) (collected, total int, err error)

	TariffsBox(ctx context.Context, date string) (*TariffBoxSnapshot, error)
	TariffsPallet(ctx context.Context, date string) (*TariffPalletSnapshot, error)
	TariffsReturn(ctx context.Context, date string) (*TariffReturnSnapshot, error)

	AccountBalance(ctx context.Context) (*BalanceSnapshot, error)
}

// Writer — персистентность money-отчётов.
//
// Storage: TruncatePaidStorageStaging один раз в начале части, батчи сырых
// строк → staging, затем ReplacePaidStorageWindow (агрегат + замена окна).
// Acceptance: replace по окну-источнику (пустой набор не вызывается).
// Measurements/deductions/returns: upsert по естественному ключу.
// Tariffs/balance: снапшоты (replace по дате / append по timestamp).
// SaveTask — журнал заданий; ошибка журнала не должна валить часть (Downloader
// копит её как ошибку части).
type Writer interface {
	TruncatePaidStorageStaging(ctx context.Context) error
	SavePaidStorageBatch(ctx context.Context, rows []wb.PaidStorageRow) (int, error)
	ReplacePaidStorageWindow(ctx context.Context, from, to string) (int, error)

	ReplaceAcceptanceReportRows(ctx context.Context, from, to string, rows []wb.AcceptanceReportRow) (int, error)
	SaveWarehouseMeasurements(ctx context.Context, rows []wb.WarehouseMeasurementRow) (int, error)
	SaveDeductions(ctx context.Context, rows []wb.DeductionRow) (int, error)
	SaveItemReturns(ctx context.Context, rows []wb.ItemReturnRow) (int, error)

	ReplaceTariffsBox(ctx context.Context, snapshotDate string, snap TariffBoxSnapshot) (int, error)
	ReplaceTariffsPallet(ctx context.Context, snapshotDate string, snap TariffPalletSnapshot) (int, error)
	ReplaceTariffsReturn(ctx context.Context, snapshotDate string, snap TariffReturnSnapshot) (int, error)

	SaveAccountBalance(ctx context.Context, snap BalanceSnapshot) (int, error)
	SaveTask(ctx context.Context, task TaskRecord) error

	// HasDownloadedWindow — есть ли успешно скачанное окно (done, error='',
	// downloaded_at >= newerThan) для дедупа create в пределах 24 ч.
	HasDownloadedWindow(ctx context.Context, reportType, dateFrom, dateTo string, newerThan time.Time) (bool, error)

	// MaxMeasurementDt / MaxDeductionDt — watermark инкремента: max(dt) /
	// max(dt_bonus). ok=false — таблица пуста (полный прогон).
	MaxMeasurementDt(ctx context.Context) (value string, ok bool, err error)
	MaxDeductionDt(ctx context.Context) (value string, ok bool, err error)

	Counts(ctx context.Context) (Counts, error)
}

package moneyreports

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"time"

	"github.com/ilkoid/poncho-ai/pkg/config"
	"github.com/ilkoid/poncho-ai/pkg/wb"
)

// pageSize — максимум для offset-ручек (WHM/deductions/returns).
const pageSize = 1000

// streamBatchSize — размер батча при потоковом чтении JSON-массива. Больше
// канонических 500: батч идёт в COPY (нет лимита параметров PG), а paid_storage
// отдаёт ~2.5 млн строк за 8 дней — 5000 сокращает число round-trip в разы.
const streamBatchSize = 5000

// WBSource — тонкий адаптер *wb.Client → Source.
//
// client        — seller-analytics и finance-api (ключ категории «Аналитика»,
//
//	finance-ключ задан через SetFinanceKey);
//
// tariffsClient — common-api для тарифов (statistics-ключ). nil → client.
type WBSource struct {
	client  *wb.Client
	tariffs *wb.Client
	rl      config.MoneyReportsRateLimits
}

var _ Source = (*WBSource)(nil)

// NewWBSource создаёт источник. tariffsClient может быть nil (тогда тарифы
// идут тем же клиентом).
func NewWBSource(client, tariffsClient *wb.Client, rl config.MoneyReportsRateLimits) *WBSource {
	if tariffsClient == nil {
		tariffsClient = client
	}
	return &WBSource{client: client, tariffs: tariffsClient, rl: rl}
}

// ============================================================================
// storage (task-flow)
// ============================================================================

func (s *WBSource) CreatePaidStorageTask(ctx context.Context, from, to string) (string, error) {
	return s.client.CreatePaidStorageReport(ctx, from, to,
		s.rl.StorageCreate, s.rl.StorageCreateBurst)
}

func (s *WBSource) PaidStorageStatus(ctx context.Context, taskID string) (string, error) {
	return s.client.GetPaidStorageStatus(ctx, taskID,
		s.rl.StorageStatus, s.rl.StorageStatusBurst)
}

func (s *WBSource) StreamPaidStorage(ctx context.Context, taskID string, cb func([]wb.PaidStorageRow) error) (int, error) {
	rc, err := s.client.OpenPaidStorageDownload(ctx, taskID,
		s.rl.StorageDownload, s.rl.StorageDownloadBurst)
	if err != nil {
		if wb.IsNoContent(err) {
			return 0, nil // нет данных — валидный пустой ответ
		}
		return 0, fmt.Errorf("storage download: %w", err)
	}
	defer func() { _ = rc.Close() }()
	return streamJSONArray(rc, streamBatchSize, cb)
}

// ============================================================================
// acceptance (task-flow)
// ============================================================================

func (s *WBSource) CreateAcceptanceTask(ctx context.Context, from, to string) (string, error) {
	return s.client.CreateAcceptanceReport(ctx, from, to,
		s.rl.AcceptanceCreate, s.rl.AcceptanceCreateBurst)
}

func (s *WBSource) AcceptanceStatus(ctx context.Context, taskID string) (string, error) {
	return s.client.GetAcceptanceStatus(ctx, taskID,
		s.rl.AcceptanceStatus, s.rl.AcceptanceStatusBurst)
}

func (s *WBSource) StreamAcceptance(ctx context.Context, taskID string, cb func([]wb.AcceptanceReportRow) error) (int, error) {
	rc, err := s.client.OpenAcceptanceDownload(ctx, taskID,
		s.rl.AcceptanceDownload, s.rl.AcceptanceDownloadBurst)
	if err != nil {
		if wb.IsNoContent(err) {
			return 0, nil // 204 при done = нет данных
		}
		return 0, fmt.Errorf("acceptance download: %w", err)
	}
	defer func() { _ = rc.Close() }()
	return streamJSONArray(rc, streamBatchSize, cb)
}

// ============================================================================
// measurements / deductions / returns (offset-пагинация)
// ============================================================================

func (s *WBSource) WarehouseMeasurements(ctx context.Context, from, to string, cb func([]wb.WarehouseMeasurementRow) error) (int, int, error) {
	return paginate(ctx, cb, func(offset int) ([]wb.WarehouseMeasurementRow, int, error) {
		return s.client.GetWarehouseMeasurements(ctx, from, to, pageSize, offset,
			s.rl.Measurements, s.rl.MeasurementsBurst)
	})
}

func (s *WBSource) Deductions(ctx context.Context, from, to string, cb func([]wb.DeductionRow) error) (int, int, error) {
	return paginate(ctx, cb, func(offset int) ([]wb.DeductionRow, int, error) {
		return s.client.GetDeductions(ctx, from, to, pageSize, offset,
			s.rl.Deductions, s.rl.DeductionsBurst)
	})
}

func (s *WBSource) ItemReturns(ctx context.Context, from, to, status string, cb func([]wb.ItemReturnRow) error) (int, int, error) {
	return paginate(ctx, cb, func(offset int) ([]wb.ItemReturnRow, int, error) {
		return s.client.GetItemReturns(ctx, from, to, status,
			pageSize, offset, s.rl.Returns, s.rl.ReturnsBurst)
	})
}

// ============================================================================
// tariffs (common-api, снапшоты)
// ============================================================================

func (s *WBSource) TariffsBox(ctx context.Context, date string) (*TariffBoxSnapshot, error) {
	res, err := s.tariffs.GetTariffsBox(ctx, wb.CommonAPIBaseURL, date,
		s.rl.Tariffs, s.rl.TariffsBurst)
	if err != nil {
		return nil, err
	}
	data := res.Response.Data
	return &TariffBoxSnapshot{
		Currency:   data.Currency,
		DtNextBox:  data.DtNextBox,
		DtTillMax:  data.DtTillMax,
		Warehouses: data.WarehouseList,
	}, nil
}

func (s *WBSource) TariffsPallet(ctx context.Context, date string) (*TariffPalletSnapshot, error) {
	res, err := s.tariffs.GetTariffsPallet(ctx, wb.CommonAPIBaseURL, date,
		s.rl.Tariffs, s.rl.TariffsBurst)
	if err != nil {
		return nil, err
	}
	data := res.Response.Data
	return &TariffPalletSnapshot{
		Currency:     data.Currency,
		DtNextPallet: data.DtNextPallet,
		DtTillMax:    data.DtTillMax,
		Warehouses:   data.WarehouseList,
	}, nil
}

func (s *WBSource) TariffsReturn(ctx context.Context, date string) (*TariffReturnSnapshot, error) {
	res, err := s.tariffs.GetTariffsReturn(ctx, wb.CommonAPIBaseURL, date,
		s.rl.Tariffs, s.rl.TariffsBurst)
	if err != nil {
		return nil, err
	}
	data := res.Response.Data
	return &TariffReturnSnapshot{
		Currency:              data.Currency,
		DtNextDeliveryDumpKgt: data.DtNextDeliveryDumpKgt,
		DtNextDeliveryDumpSrg: data.DtNextDeliveryDumpSrg,
		DtNextDeliveryDumpSup: data.DtNextDeliveryDumpSup,
		Warehouses:            data.WarehouseList,
	}, nil
}

// ============================================================================
// balance (finance-api, снапшот)
// ============================================================================

func (s *WBSource) AccountBalance(ctx context.Context) (*BalanceSnapshot, error) {
	bal, err := s.client.GetAccountBalance(ctx, wb.FinanceReportsBaseURL,
		s.rl.Balance, s.rl.BalanceBurst)
	if err != nil {
		return nil, err
	}
	return &BalanceSnapshot{
		SnapshotTS:  time.Now(),
		Currency:    bal.Currency,
		Current:     bal.Current,
		ForWithdraw: bal.ForWithdraw,
	}, nil
}

// ============================================================================
// Вспомогательные функции.
// ============================================================================

// streamJSONArray читает top-level JSON-массив потоково, отдавая cb батчи по
// batchSize. Возвращает число прочитанных элементов. Пустое тело (EOF до
// открывающей скобки) — 0, nil.
func streamJSONArray[T any](r io.Reader, batchSize int, cb func([]T) error) (int, error) {
	dec := json.NewDecoder(r)

	tok, err := dec.Token()
	if err == io.EOF {
		// W5: 200 с пустым/обрезанным телом — ошибка, не «пустой отчёт».
		// Легитимная пустота: 204 у task-flow или 200 с [] у plain-ручек.
		return 0, fmt.Errorf("пустой ответ при 200: ожидался JSON-массив (204 = нет данных)")
	}
	if err != nil {
		return 0, fmt.Errorf("ожидается JSON-массив: %w", err)
	}
	delim, ok := tok.(json.Delim)
	if !ok || delim != '[' {
		return 0, fmt.Errorf("ожидается JSON-массив, получено %v", tok)
	}

	total := 0
	batch := make([]T, 0, batchSize)
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		if err := cb(batch); err != nil {
			return err
		}
		total += len(batch)
		batch = batch[:0]
		return nil
	}

	for dec.More() {
		var item T
		if err := dec.Decode(&item); err != nil {
			return total, fmt.Errorf("декодирование элемента %d: %w", total+len(batch), err)
		}
		batch = append(batch, item)
		if len(batch) >= batchSize {
			if err := flush(); err != nil {
				return total, err
			}
		}
	}
	if _, err := dec.Token(); err != nil { // закрывающая ]
		return total, fmt.Errorf("закрытие JSON-массива: %w", err)
	}
	if err := flush(); err != nil {
		return total, err
	}
	return total, nil
}

// paginate — общий offset-цикл: page(offset) → []T, total. Стоп по пустой
// странице или offset >= total. Возвращает (собрано, total).
func paginate[T any](
	ctx context.Context,
	cb func([]T) error,
	page func(offset int) ([]T, int, error),
) (int, int, error) {
	var (
		offset    int
		collected int
		total     int
	)
	for {
		select {
		case <-ctx.Done():
			return collected, total, ctx.Err()
		default:
		}

		items, pageTotal, err := page(offset)
		if err != nil {
			return collected, total, err
		}
		if pageTotal > 0 {
			total = pageTotal
		}
		if len(items) == 0 {
			break
		}
		if err := cb(items); err != nil {
			return collected, total, err
		}
		collected += len(items)
		offset += len(items)
		if total > 0 && offset >= total {
			break
		}
	}
	return collected, total, nil
}

package moneyreports

import (
	"context"
	"fmt"
	"time"

	"github.com/ilkoid/poncho-ai/pkg/wb"
)

// msk — часовой пояс дат WB (время в API — МСК, UTC+3). Дата снапшота
// тарифов и границы окон фиксируются по календарю МСК.
var msk = time.FixedZone("MSK", 3*60*60)

// Максимальные окна task-flow (включительно): paid_storage — 8 дней,
// acceptance — 31 день. Превышение API отвергает 400.
const (
	storageWindowDays    = 8
	acceptanceWindowDays = 31
)

// returnsFullArchiveFrom — нижняя граница для --full-archive у returns:
// dateFrom обязателен, а самые ранние данные аккаунта начинаются в 2022-05,
// поэтому 2020-01-01 безопасно покрывает архив.
const returnsFullArchiveFrom = "2020-01-01"

// Дефолты опроса статусов task-flow.
const (
	defaultPollInterval = 5 * time.Second
	defaultPollTimeout  = 30 * time.Minute
)

// Дедуп create: окно, успешно скачанное менее 24 ч назад, повторно не
// запрашивается (create у WB не дедуплицируется, отчёт живёт 2 часа).
const recentDownloadWindow = 24 * time.Hour

// watermarkOverlapDays — перекрытие инкремента measurements/deductions: с
// max(dt)-7 дней, чтобы дозабрать строки, пришедшие с задержкой/пересчётом.
const watermarkOverlapDays = 7

// taskStatusError — статус журнала при сбое после создания задания. При
// таком статусе downloaded_at не ставится (M3).
const taskStatusError = "error"

// Downloader исполняет прогон money-отчётов WB.
type Downloader struct {
	source Source
	writer Writer
	opts   Options
}

// NewDownloader создаёт загрузчик.
func NewDownloader(source Source, writer Writer, opts Options) (*Downloader, error) {
	if source == nil {
		return nil, fmt.Errorf("moneyreports: nil source")
	}
	if writer == nil {
		return nil, fmt.Errorf("moneyreports: nil writer")
	}
	if opts.PollInterval <= 0 {
		opts.PollInterval = defaultPollInterval
	}
	if opts.PollTimeout <= 0 {
		opts.PollTimeout = defaultPollTimeout
	}
	return &Downloader{source: source, writer: writer, opts: opts}, nil
}

// progress отправляет статус в OnProgress (если задан).
func (d *Downloader) progress(format string, args ...any) {
	if d.opts.OnProgress != nil {
		d.opts.OnProgress(format, args...)
	}
}

// Run выбирает части (--only), валидирует период, выполняет выбранные части и
// читает totals таблиц. Ошибка части не останавливает прогон: копится в
// Result.Errors, остальные части выполняются. nil-error возвращается, если
// удался сам прогон (решение по exit code — за вызывающим).
func (d *Downloader) Run(ctx context.Context) (*Result, error) {
	res := &Result{}

	only, err := ParseOnly(d.opts.Only)
	if err != nil {
		return res, err // до любых вызовов Source/Writer
	}
	res.Only = only

	from, to, err := validateRange(d.opts.From, d.opts.To)
	if err != nil {
		return res, err // до любых вызовов API
	}

	if Selected(only, PartStorage) {
		d.runStorage(ctx, res, from, to)
	}
	if Selected(only, PartAcceptance) {
		d.runAcceptance(ctx, res, from, to)
	}
	if Selected(only, PartMeasurements) {
		d.runMeasurements(ctx, res, from, to)
	}
	if Selected(only, PartDeductions) {
		d.runDeductions(ctx, res, from, to)
	}
	if Selected(only, PartReturns) {
		d.runReturns(ctx, res, from, to)
	}
	if Selected(only, PartTariffs) {
		d.runTariffs(ctx, res)
	}
	if Selected(only, PartBalance) {
		d.runBalance(ctx, res)
	}

	counts, err := d.writer.Counts(ctx)
	if err != nil {
		return res, fmt.Errorf("moneyreports: counts: %w", err)
	}
	res.Counts = counts
	return res, nil
}

// validateRange проверяет период: обе границы обязательны, парсятся и
// from не позже to. Возвращает даты (без времени) для окон.
func validateRange(from, to string) (time.Time, time.Time, error) {
	if from == "" || to == "" {
		return time.Time{}, time.Time{}, fmt.Errorf("moneyreports: период обязателен (from=%q, to=%q)", from, to)
	}
	f, err := parseRangeDate(from)
	if err != nil {
		return time.Time{}, time.Time{}, fmt.Errorf("moneyreports: from: %w", err)
	}
	t, err := parseRangeDate(to)
	if err != nil {
		return time.Time{}, time.Time{}, fmt.Errorf("moneyreports: to: %w", err)
	}
	if f.After(t) {
		return time.Time{}, time.Time{}, fmt.Errorf("moneyreports: from %s позже to %s", from, to)
	}
	// Нормализуем к календарным датам МСК: окна и запросы WB — по датам.
	f = dateOnly(f.In(msk))
	t = dateOnly(t.In(msk))
	return f, t, nil
}

// parseRangeDate принимает YYYY-MM-DD и RFC3339 (WB допускает дату со временем).
func parseRangeDate(s string) (time.Time, error) {
	if t, err := time.Parse("2006-01-02", s); err == nil {
		return t, nil
	}
	return time.Parse(time.RFC3339, s)
}

// dateOnly обнуляет время в дате (зона сохраняется).
func dateOnly(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
}

// splitDateWindows режет [from, to] на окна включительной длины days.
func splitDateWindows(from, to time.Time, days int) [][2]string {
	var windows [][2]string
	for start := from; !start.After(to); {
		end := start.AddDate(0, 0, days-1)
		if end.After(to) {
			end = to
		}
		windows = append(windows, [2]string{
			start.Format("2006-01-02"),
			end.Format("2006-01-02"),
		})
		start = end.AddDate(0, 0, 1)
	}
	return windows
}

// ============================================================================
// storage: платное хранение — окна ≤8 дней, поток в staging, агрегат по окну.
// ============================================================================

func (d *Downloader) runStorage(ctx context.Context, res *Result, from, to time.Time) {
	if err := d.writer.TruncatePaidStorageStaging(ctx); err != nil {
		res.addErr(fmt.Sprintf("storage: очистка staging: %v", err))
		return
	}

	windows := splitDateWindows(from, to, storageWindowDays)
	aggregated := 0
	for _, w := range windows {
		select {
		case <-ctx.Done():
			res.addErr(fmt.Sprintf("storage: %v", ctx.Err()))
			return
		default:
		}

		// W1: create у WB не дедуплицируется — успешно скачанное <24ч окно
		// пропускаем без ошибки.
		skip, err := d.windowAlreadyDownloaded(ctx, PartStorage, w[0], w[1])
		if err != nil {
			res.addErr(fmt.Sprintf("storage %s..%s: проверка журнала: %v", w[0], w[1], err))
			continue
		}
		if skip {
			d.progress("storage %s..%s: окно уже скачано (done <24ч) — пропуск", w[0], w[1])
			continue
		}

		taskID, err := d.source.CreatePaidStorageTask(ctx, w[0], w[1])
		if err != nil {
			res.addErr(fmt.Sprintf("storage %s..%s: create: %v", w[0], w[1], err))
			continue
		}
		d.saveTask(ctx, res, TaskRecord{
			TaskID: taskID, ReportType: PartStorage, DateFrom: w[0], DateTo: w[1],
			Status: wb.WrStatusNew,
		})

		if _, err := d.pollTask(ctx, taskID, d.source.PaidStorageStatus); err != nil {
			res.addErr(fmt.Sprintf("storage %s..%s: %v", w[0], w[1], err))
			d.saveTask(ctx, res, TaskRecord{
				TaskID: taskID, ReportType: PartStorage, DateFrom: w[0], DateTo: w[1],
				Status: taskStatusError, Error: err.Error(),
			})
			continue
		}

		rawRows, err := d.source.StreamPaidStorage(ctx, taskID, func(batch []wb.PaidStorageRow) error {
			_, werr := d.writer.SavePaidStorageBatch(ctx, batch)
			return werr
		})
		if err != nil {
			res.addErr(fmt.Sprintf("storage %s..%s: download: %v (сырых строк до сбоя: %d)", w[0], w[1], err, rawRows))
			d.saveTask(ctx, res, TaskRecord{
				TaskID: taskID, ReportType: PartStorage, DateFrom: w[0], DateTo: w[1],
				Status: taskStatusError, RowsLoaded: int64(rawRows), Error: err.Error(),
			})
			// W4: частичные строки окна не должны утечь в следующий агрегат.
			d.resetStorageStaging(ctx, res)
			continue
		}
		if rawRows == 0 {
			// 204 или 200 [] — легитимно пустой отчёт; окно не трогаем.
			d.progress("storage %s..%s: пустой отчёт — окно не тронуто", w[0], w[1])
			d.saveTask(ctx, res, TaskRecord{
				TaskID: taskID, ReportType: PartStorage, DateFrom: w[0], DateTo: w[1],
				Status: wb.WrStatusDone,
			})
			continue
		}

		n, err := d.writer.ReplacePaidStorageWindow(ctx, w[0], w[1])
		if err != nil {
			res.addErr(fmt.Sprintf("storage %s..%s: агрегат окна: %v", w[0], w[1], err))
			d.saveTask(ctx, res, TaskRecord{
				TaskID: taskID, ReportType: PartStorage, DateFrom: w[0], DateTo: w[1],
				Status: taskStatusError, RowsLoaded: int64(rawRows), Error: err.Error(),
			})
			d.resetStorageStaging(ctx, res)
			continue
		}
		aggregated += n
		d.progress("storage %s..%s: сырых %d, агрегатов %d", w[0], w[1], rawRows, n)
		// M3: done с пустым error — только после успешного download+replace.
		d.saveTask(ctx, res, TaskRecord{
			TaskID: taskID, ReportType: PartStorage, DateFrom: w[0], DateTo: w[1],
			Status: wb.WrStatusDone, RowsLoaded: int64(rawRows),
		})
	}

	d.progress("storage: окон %d, агрегатов записано %d", len(windows), aggregated)
}

// ============================================================================
// acceptance: операции приёмки — окна ≤31 дня, поток в память окна, replace.
// ============================================================================

func (d *Downloader) runAcceptance(ctx context.Context, res *Result, from, to time.Time) {
	windows := splitDateWindows(from, to, acceptanceWindowDays)
	for _, w := range windows {
		select {
		case <-ctx.Done():
			res.addErr(fmt.Sprintf("acceptance: %v", ctx.Err()))
			return
		default:
		}

		skip, err := d.windowAlreadyDownloaded(ctx, PartAcceptance, w[0], w[1])
		if err != nil {
			res.addErr(fmt.Sprintf("acceptance %s..%s: проверка журнала: %v", w[0], w[1], err))
			continue
		}
		if skip {
			d.progress("acceptance %s..%s: окно уже скачано (done <24ч) — пропуск", w[0], w[1])
			continue
		}

		taskID, err := d.source.CreateAcceptanceTask(ctx, w[0], w[1])
		if err != nil {
			res.addErr(fmt.Sprintf("acceptance %s..%s: create: %v", w[0], w[1], err))
			continue
		}
		d.saveTask(ctx, res, TaskRecord{
			TaskID: taskID, ReportType: PartAcceptance, DateFrom: w[0], DateTo: w[1],
			Status: wb.WrStatusNew,
		})

		if _, err := d.pollTask(ctx, taskID, d.source.AcceptanceStatus); err != nil {
			res.addErr(fmt.Sprintf("acceptance %s..%s: %v", w[0], w[1], err))
			d.saveTask(ctx, res, TaskRecord{
				TaskID: taskID, ReportType: PartAcceptance, DateFrom: w[0], DateTo: w[1],
				Status: taskStatusError, Error: err.Error(),
			})
			continue
		}

		var rows []wb.AcceptanceReportRow
		n, err := d.source.StreamAcceptance(ctx, taskID, func(batch []wb.AcceptanceReportRow) error {
			rows = append(rows, batch...)
			return nil
		})
		if err != nil {
			res.addErr(fmt.Sprintf("acceptance %s..%s: download: %v", w[0], w[1], err))
			d.saveTask(ctx, res, TaskRecord{
				TaskID: taskID, ReportType: PartAcceptance, DateFrom: w[0], DateTo: w[1],
				Status: taskStatusError, RowsLoaded: int64(len(rows)), Error: err.Error(),
			})
			continue
		}
		if n == 0 {
			// 204 или 200 [] — легитимно пустой отчёт; старые строки целы.
			d.progress("acceptance %s..%s: 204/пусто — записей нет (старые строки целы)", w[0], w[1])
			d.saveTask(ctx, res, TaskRecord{
				TaskID: taskID, ReportType: PartAcceptance, DateFrom: w[0], DateTo: w[1],
				Status: wb.WrStatusDone,
			})
			continue
		}

		saved, err := d.writer.ReplaceAcceptanceReportRows(ctx, w[0], w[1], rows)
		if err != nil {
			res.addErr(fmt.Sprintf("acceptance %s..%s: запись: %v", w[0], w[1], err))
			d.saveTask(ctx, res, TaskRecord{
				TaskID: taskID, ReportType: PartAcceptance, DateFrom: w[0], DateTo: w[1],
				Status: taskStatusError, RowsLoaded: int64(n), Error: err.Error(),
			})
			continue
		}
		d.progress("acceptance %s..%s: получено %d, записано %d", w[0], w[1], n, saved)
		d.saveTask(ctx, res, TaskRecord{
			TaskID: taskID, ReportType: PartAcceptance, DateFrom: w[0], DateTo: w[1],
			Status: wb.WrStatusDone, RowsLoaded: int64(n),
		})
	}
}

// ============================================================================
// measurements / deductions / returns: offset-пагинация + проверка полноты.
// ============================================================================

func (d *Downloader) runMeasurements(ctx context.Context, res *Result, from, to time.Time) {
	dateFrom := d.incrementalFrom(ctx, res, "measurements", from, d.writer.MaxMeasurementDt)
	saved := 0
	collected, total, err := d.source.WarehouseMeasurements(ctx, dateFrom, formatDateEndOfDayUTC(to),
		func(batch []wb.WarehouseMeasurementRow) error {
			n, werr := d.writer.SaveWarehouseMeasurements(ctx, batch)
			if werr != nil {
				return werr
			}
			saved += n
			return nil
		})
	if err != nil {
		res.addErr(fmt.Sprintf("measurements: %v (записано до сбоя: %d)", err, saved))
		return
	}
	if total == 0 {
		d.warnZeroTotal("measurements", collected)
		return
	}
	if collected < total {
		res.addErr(fmt.Sprintf("measurements: неполная выборка: собрано %d из %d", collected, total))
	}
	d.progress("measurements: dateFrom=%q, собрано %d из %d, записано %d", dateFrom, collected, total, saved)
}

func (d *Downloader) runDeductions(ctx context.Context, res *Result, from, to time.Time) {
	dateFrom := d.incrementalFrom(ctx, res, "deductions", from, d.writer.MaxDeductionDt)
	saved := 0
	collected, total, err := d.source.Deductions(ctx, dateFrom, formatDateEndOfDayUTC(to),
		func(batch []wb.DeductionRow) error {
			n, werr := d.writer.SaveDeductions(ctx, batch)
			if werr != nil {
				return werr
			}
			saved += n
			return nil
		})
	if err != nil {
		res.addErr(fmt.Sprintf("deductions: %v (записано до сбоя: %d)", err, saved))
		return
	}
	if total == 0 {
		d.warnZeroTotal("deductions", collected)
		return
	}
	if collected < total {
		res.addErr(fmt.Sprintf("deductions: неполная выборка: собрано %d из %d", collected, total))
	}
	d.progress("deductions: dateFrom=%q, собрано %d из %d, записано %d", dateFrom, collected, total, saved)
}

func (d *Downloader) runReturns(ctx context.Context, res *Result, from, to time.Time) {
	dateFrom := formatDate(from)
	if d.opts.FullArchive {
		dateFrom = returnsFullArchiveFrom
	}
	// M1: два прохода по одному окну — сначала active, затем archive.
	for _, status := range []string{wb.ItemReturnStatusActive, wb.ItemReturnStatusArchive} {
		saved := 0
		collected, total, err := d.source.ItemReturns(ctx, dateFrom, formatDate(to), status,
			func(batch []wb.ItemReturnRow) error {
				n, werr := d.writer.SaveItemReturns(ctx, batch)
				if werr != nil {
					return werr
				}
				saved += n
				return nil
			})
		if err != nil {
			res.addErr(fmt.Sprintf("returns %s: %v (записано до сбоя: %d)", status, err, saved))
			continue
		}
		if total == 0 {
			d.warnZeroTotal("returns "+status, collected)
			continue
		}
		if collected < total {
			res.addErr(fmt.Sprintf("returns %s: неполная выборка: собрано %d из %d", status, collected, total))
		}
		d.progress("returns %s: собрано %d из %d, записано %d", status, collected, total, saved)
	}
}

// ============================================================================
// tariffs: снапшоты трёх ручек на дату прогона (МСК).
// Пустой warehouseList — ошибка: старый снапшот НЕ заменяется.
// ============================================================================

func (d *Downloader) runTariffs(ctx context.Context, res *Result) {
	snapshotDate := time.Now().In(msk).Format("2006-01-02")

	if snap, err := d.source.TariffsBox(ctx, snapshotDate); err != nil {
		res.addErr(fmt.Sprintf("tariffs box: %v", err))
	} else if snap == nil || len(snap.Warehouses) == 0 {
		res.addErr("tariffs box: пустой warehouseList — снапшот не заменён, старые данные целы")
	} else if n, werr := d.writer.ReplaceTariffsBox(ctx, snapshotDate, *snap); werr != nil {
		res.addErr(fmt.Sprintf("tariffs box: запись снапшота %s: %v", snapshotDate, werr))
	} else {
		d.progress("tariffs box: снапшот %s, складов %d, записано %d%s",
			snapshotDate, len(snap.Warehouses), n, invalidRateWarningBox(snap.Warehouses))
	}

	if snap, err := d.source.TariffsPallet(ctx, snapshotDate); err != nil {
		res.addErr(fmt.Sprintf("tariffs pallet: %v", err))
	} else if snap == nil || len(snap.Warehouses) == 0 {
		res.addErr("tariffs pallet: пустой warehouseList — снапшот не заменён, старые данные целы")
	} else if n, werr := d.writer.ReplaceTariffsPallet(ctx, snapshotDate, *snap); werr != nil {
		res.addErr(fmt.Sprintf("tariffs pallet: запись снапшота %s: %v", snapshotDate, werr))
	} else {
		d.progress("tariffs pallet: снапшот %s, складов %d, записано %d%s",
			snapshotDate, len(snap.Warehouses), n, invalidRateWarningPallet(snap.Warehouses))
	}

	if snap, err := d.source.TariffsReturn(ctx, snapshotDate); err != nil {
		res.addErr(fmt.Sprintf("tariffs return: %v", err))
	} else if snap == nil || len(snap.Warehouses) == 0 {
		res.addErr("tariffs return: пустой warehouseList — снапшот не заменён, старые данные целы")
	} else if n, werr := d.writer.ReplaceTariffsReturn(ctx, snapshotDate, *snap); werr != nil {
		res.addErr(fmt.Sprintf("tariffs return: запись снапшота %s: %v", snapshotDate, werr))
	} else {
		d.progress("tariffs return: снапшот %s, складов %d, записано %d%s",
			snapshotDate, len(snap.Warehouses), n, invalidRateWarningReturn(snap.Warehouses))
	}
}

// ============================================================================
// balance: один снапшот на момент прогона.
// ============================================================================

func (d *Downloader) runBalance(ctx context.Context, res *Result) {
	snap, err := d.source.AccountBalance(ctx)
	if err != nil {
		res.addErr(fmt.Sprintf("balance: %v", err))
		return
	}
	if snap == nil {
		res.addErr("balance: пустой ответ")
		return
	}
	n, err := d.writer.SaveAccountBalance(ctx, *snap)
	if err != nil {
		res.addErr(fmt.Sprintf("balance: запись снапшота: %v", err))
		return
	}
	d.progress("balance: снапшот %s, записано %d", snap.SnapshotTS.Format(time.RFC3339), n)
}

// ============================================================================
// Общие helpers.
// ============================================================================

// pollTask опрашивает статус задания до done / терминального отказа / таймаута.
// Возвращает последний известный статус даже при ошибке.
func (d *Downloader) pollTask(
	ctx context.Context,
	taskID string,
	statusFn func(context.Context, string) (string, error),
) (string, error) {
	deadline := time.Now().Add(d.opts.PollTimeout)
	lastStatus := ""
	for {
		status, err := statusFn(ctx, taskID)
		if err != nil {
			return lastStatus, fmt.Errorf("status %s: %w", taskID, err)
		}
		lastStatus = status

		switch status {
		case wb.WrStatusDone:
			return status, nil
		case wb.WrStatusPurged, wb.WrStatusCanceled:
			return status, fmt.Errorf("задание %s в статусе %q (отчёт недоступен)", taskID, status)
		}

		if time.Now().After(deadline) {
			return status, fmt.Errorf("таймаут ожидания задания %s (последний статус %q)", taskID, status)
		}
		select {
		case <-ctx.Done():
			return status, ctx.Err()
		case <-time.After(d.opts.PollInterval):
		}
	}
}

// saveTask пишет запись журнала заданий. Ошибка журнала — ошибка части, но не
// повод прерывать загрузку.
func (d *Downloader) saveTask(ctx context.Context, res *Result, task TaskRecord) {
	if task.TaskID == "" {
		return
	}
	if err := d.writer.SaveTask(ctx, task); err != nil {
		res.addErr(fmt.Sprintf("%s task %s: журнал: %v", task.ReportType, task.TaskID, err))
	}
}

// windowAlreadyDownloaded — W1: окно успешно скачано менее 24 ч назад.
func (d *Downloader) windowAlreadyDownloaded(ctx context.Context, reportType, from, to string) (bool, error) {
	return d.writer.HasDownloadedWindow(ctx, reportType, from, to, time.Now().Add(-recentDownloadWindow))
}

// incrementalFrom — M2: dateFrom для measurements/deductions.
// FullArchive → "" (API отдаёт с первых данных). Пустая таблица → "" (полный
// прогон). Непустая → max(dt) − 7 дней перекрытия.
// dateFrom у обеих ручек — только date-time: date-only даёт 400 "invalid
// parameter: dateFrom" (issue #8, прогоны 15–16.12).
func (d *Downloader) incrementalFrom(
	ctx context.Context,
	res *Result,
	part string,
	from time.Time,
	maxFn func(context.Context) (string, bool, error),
) string {
	if d.opts.FullArchive {
		return ""
	}
	value, ok, err := maxFn(ctx)
	if err != nil {
		res.addErr(fmt.Sprintf("%s: watermark: %v (dateFrom = начало периода)", part, err))
		return formatDateStartOfDayUTC(from)
	}
	if !ok {
		return ""
	}
	maxTime, err := parseRangeDate(value)
	if err != nil {
		res.addErr(fmt.Sprintf("%s: watermark %q: %v (dateFrom = начало периода)", part, value, err))
		return formatDateStartOfDayUTC(from)
	}
	maxTime = dateOnly(maxTime.In(msk)).AddDate(0, 0, -watermarkOverlapDays)
	return formatDateStartOfDayUTC(maxTime)
}

// warnZeroTotal — m2: total=0 при уже собранных строках не «записей нет», а
// warning о непроверенной полноте.
func (d *Downloader) warnZeroTotal(part string, collected int) {
	if collected > 0 {
		d.progress("warning: %s: API вернул %d строк при total=0 — полнота не проверена", part, collected)
		return
	}
	d.progress("%s: total=0 — записей нет (старые строки целы)", part)
}

// resetStorageStaging — W4: очистить частичные строки сбойного окна, чтобы
// они не попали в агрегат следующего окна.
func (d *Downloader) resetStorageStaging(ctx context.Context, res *Result) {
	if err := d.writer.TruncatePaidStorageStaging(ctx); err != nil {
		res.addErr(fmt.Sprintf("storage: очистка staging после сбоя: %v", err))
	}
}

// invalidRateWarningBox/Pallet/Return — m4: нераспознанные числа тарифов
// (Raw сохранён, numeric NULL) не молчим, а предупреждаем в progress.
func invalidRateWarningBox(rows []wb.TariffBoxWarehouse) string {
	n := 0
	for _, row := range rows {
		for _, v := range []wb.RateValue{
			row.BoxDeliveryBase, row.BoxDeliveryCoefExpr, row.BoxDeliveryLiter,
			row.BoxDeliveryMarketplaceBase, row.BoxDeliveryMarketplaceCoefExpr,
			row.BoxDeliveryMarketplaceLiter, row.BoxStorageBase,
			row.BoxStorageCoefExpr, row.BoxStorageLiter,
		} {
			if v.Invalid {
				n++
			}
		}
	}
	return invalidRateSuffix(n)
}

func invalidRateWarningPallet(rows []wb.TariffPalletWarehouse) string {
	n := 0
	for _, row := range rows {
		for _, v := range []wb.RateValue{
			row.PalletDeliveryExpr, row.PalletDeliveryValueBase,
			row.PalletDeliveryValueLiter, row.PalletStorageExpr,
			row.PalletStorageValueExpr,
		} {
			if v.Invalid {
				n++
			}
		}
	}
	return invalidRateSuffix(n)
}

func invalidRateWarningReturn(rows []wb.TariffReturnWarehouse) string {
	n := 0
	for _, row := range rows {
		for _, v := range []wb.RateValue{
			row.DeliveryDumpKgtOfficeBase, row.DeliveryDumpKgtOfficeLiter,
			row.DeliveryDumpKgtReturnExpr, row.DeliveryDumpSrgOfficeExpr,
			row.DeliveryDumpSrgReturnExpr, row.DeliveryDumpSupCourierBase,
			row.DeliveryDumpSupCourierLiter, row.DeliveryDumpSupOfficeBase,
			row.DeliveryDumpSupOfficeLiter, row.DeliveryDumpSupReturnExpr,
		} {
			if v.Invalid {
				n++
			}
		}
	}
	return invalidRateSuffix(n)
}

func invalidRateSuffix(n int) string {
	if n == 0 {
		return ""
	}
	return fmt.Sprintf("; warning: нераспознанных чисел %d (Raw сохранён, numeric NULL)", n)
}

// formatDate — YYYY-MM-DD.
func formatDate(t time.Time) string {
	return t.Format("2006-01-02")
}

// formatDateStartOfDayUTC — начало дня UTC (YYYY-MM-DDT00:00:00Z). Нужен для
// dateFrom у warehouse-measurements и deductions: спека объявляет его
// format: date-time (12-reports.yaml:934-940, :1025-1031), и живой прогон
// получил 400 "invalid parameter: dateFrom" на date-only (issue #8).
func formatDateStartOfDayUTC(t time.Time) string {
	return t.Format("2006-01-02") + "T00:00:00Z"
}

// formatDateEndOfDayUTC — конец дня UTC (YYYY-MM-DDT23:59:59Z). Нужен для
// dateTo у warehouse-measurements и deductions: спека объявляет его
// format: date-time (12-reports.yaml:941-948, :1032-1038), и живой смоук
// получил 400 "invalid parameter: dateTo" на dateTo=YYYY-MM-DD. Форматтер
// остаётся отдельным от dateFrom (00:00:00Z): граница конца дня не должна
// съехать. item-returns/acceptance/paid_storage остаются на DATE — их не трогаем.
func formatDateEndOfDayUTC(t time.Time) string {
	return t.Format("2006-01-02") + "T23:59:59Z"
}

package finreports

import (
	"context"
	"fmt"
	"time"

	"github.com/ilkoid/poncho-ai/pkg/dllog"
	"github.com/ilkoid/poncho-ai/pkg/wb"
)

// msk — часовой пояс дат WB (время в API — МСК, UTC+3). Дата снапшота
// тарифов фиксируется по календарю МСК, чтобы не зависеть от TZ машины.
var msk = time.FixedZone("MSK", 3*60*60)

// Downloader исполняет прогон сырья финансовых отчётов WB.
type Downloader struct {
	source Source
	writer Writer
	opts   Options
}

// NewDownloader создаёт загрузчик.
func NewDownloader(source Source, writer Writer, opts Options) (*Downloader, error) {
	if source == nil {
		return nil, fmt.Errorf("finreports: nil source")
	}
	if writer == nil {
		return nil, fmt.Errorf("finreports: nil writer")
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

	if err := validateRange(d.opts.From, d.opts.To); err != nil {
		return res, err // до любых вызовов API
	}

	if Selected(only, PartHeaders) {
		d.runHeaders(ctx, res)
	}
	if Selected(only, PartRows) {
		d.runRows(ctx, res)
	}
	if Selected(only, PartAcquiring) {
		d.runAcquiring(ctx, res)
	}
	if Selected(only, PartTariffs) {
		d.runTariffs(ctx, res)
	}

	counts, err := d.writer.Counts(ctx)
	if err != nil {
		return res, fmt.Errorf("finreports: counts: %w", err)
	}
	res.Counts = counts
	return res, nil
}

// validateRange проверяет период: обе границы обязательны, парсятся и
// from не позже to.
func validateRange(from, to string) error {
	if from == "" || to == "" {
		return fmt.Errorf("finreports: период обязателен (from=%q, to=%q)", from, to)
	}
	f, err := parseRangeDate(from)
	if err != nil {
		return fmt.Errorf("finreports: from: %w", err)
	}
	t, err := parseRangeDate(to)
	if err != nil {
		return fmt.Errorf("finreports: to: %w", err)
	}
	if f.After(t) {
		return fmt.Errorf("finreports: from %s позже to %s", from, to)
	}
	return nil
}

// parseRangeDate принимает YYYY-MM-DD и RFC3339 (WB допускает дату со временем).
func parseRangeDate(s string) (time.Time, error) {
	if t, err := time.Parse("2006-01-02", s); err == nil {
		return t, nil
	}
	return time.Parse(time.RFC3339, s)
}

// ============================================================================
// headers: шапки отчётов реализации.
// ============================================================================

func (d *Downloader) runHeaders(ctx context.Context, res *Result) {
	rows, err := d.source.ListSalesReports(ctx, d.opts.From, d.opts.To)
	if err != nil {
		res.addErr(fmt.Sprintf("headers: %v", err))
		return
	}
	if len(rows) == 0 {
		d.progress("headers: пустой ответ — записей нет (старые строки целы)")
		return
	}
	n, err := d.writer.SaveSalesReportHeaders(ctx, rows)
	if err != nil {
		res.addErr(fmt.Sprintf("headers: запись: %v", err))
		return
	}
	d.progress("headers: получено %d, записано %d", len(rows), n)
}

// ============================================================================
// rows: построчная детализация отчётов реализации (партии из итератора).
// ============================================================================

func (d *Downloader) runRows(ctx context.Context, res *Result) {
	saved := 0
	total, err := d.source.SalesReportRows(ctx, d.opts.From, d.opts.To,
		func(batch []wb.RealizationReportRow) error {
			n, werr := d.writer.SaveSalesReportRows(ctx, batch)
			if werr != nil {
				return werr
			}
			saved += n
			return nil
		})
	if err != nil {
		res.addErr(fmt.Sprintf("rows: %v (записано строк до сбоя: %d)", err, saved))
		return
	}
	if total == 0 {
		d.progress("rows: пустой ответ — записей нет (старые строки целы)")
		return
	}
	d.progress("rows: получено %d, записано %d", total, saved)
}

// ============================================================================
// acquiring: шапки и детализация отчётов об издержках на приём платежей.
// Список и детализация независимы: сбой одного не отменяет другой.
// ============================================================================

func (d *Downloader) runAcquiring(ctx context.Context, res *Result) {
	headers, err := d.source.ListAcquiring(ctx, d.opts.From, d.opts.To)
	if err != nil {
		res.addErr(fmt.Sprintf("acquiring: list: %v", err))
	} else if len(headers) == 0 {
		d.progress("acquiring: список пуст — записей нет (старые строки целы)")
	} else {
		n, werr := d.writer.SaveAcquiringReportHeaders(ctx, headers)
		if werr != nil {
			res.addErr(fmt.Sprintf("acquiring: запись шапок: %v", werr))
		} else {
			d.progress("acquiring: шапок получено %d, записано %d", len(headers), n)
		}
	}

	saved := 0
	total, err := d.source.AcquiringRows(ctx, d.opts.From, d.opts.To,
		func(batch []wb.AcquiringDetailedRow) error {
			n, werr := d.writer.SaveAcquiringReportRows(ctx, batch)
			if werr != nil {
				return werr
			}
			saved += n
			return nil
		})
	if err != nil {
		res.addErr(fmt.Sprintf("acquiring: detailed: %v (записано строк до сбоя: %d)", err, saved))
		return
	}
	if total == 0 {
		d.progress("acquiring: детализация пуста — записей нет (старые строки целы)")
		return
	}
	d.progress("acquiring: строк получено %d, записано %d", total, saved)
}

// ============================================================================
// tariffs: снапшот комиссий на дату прогона (МСК).
// Пустой ответ — ошибка: старый снапшот НЕ заменяется.
// ============================================================================

func (d *Downloader) runTariffs(ctx context.Context, res *Result) {
	rows, err := d.source.CommissionTariffs(ctx)
	if err != nil {
		res.addErr(fmt.Sprintf("tariffs: %v", err))
		return
	}
	if len(rows) == 0 {
		res.addErr("tariffs: пустой ответ — снапшот не заменён, старые данные целы")
		dllog.Log("warning: tariffs: пустой ответ — снапшот не заменён, старые данные целы")
		return
	}
	snapshotDate := time.Now().In(msk).Format("2006-01-02")
	n, err := d.writer.ReplaceCommissionTariffs(ctx, snapshotDate, rows)
	if err != nil {
		res.addErr(fmt.Sprintf("tariffs: запись снапшота %s: %v", snapshotDate, err))
		return
	}
	d.progress("tariffs: снапшот %s, получено %d, записано %d", snapshotDate, len(rows), n)
}

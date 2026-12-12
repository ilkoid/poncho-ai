// Package wb — операции приёмки (task-flow GET create → status → download).
package wb

import (
	"context"
	"fmt"
	"io"
	"net/url"
)

const (
	acceptanceCreatePath   = "/api/v1/acceptance_report"
	acceptanceStatusPath   = "/api/v1/acceptance_report/tasks/%s/status"
	acceptanceDownloadPath = "/api/v1/acceptance_report/tasks/%s/download"
)

// AcceptanceReportRow — строка отчёта об операциях приёмки
// (схема в 12-reports.yaml:1418-1453).
//
// Форма живьём не наблюдалась (на аккаунте оба окна 2026 вернули 204), поля —
// по спеке. total — суммарная стоимость приёмки, ₽ с копейками.
type AcceptanceReportRow struct {
	Count         int64   `json:"count"`         // количество товаров, шт
	GiCreateDate  string  `json:"giCreateDate"`  // дата создания поставки
	IncomeID      int64   `json:"incomeId"`      // номер поставки
	NmID          int64   `json:"nmID"`          // артикул WB
	ShkCreateDate string  `json:"shkCreateDate"` // дата приёмки
	SubjectName   string  `json:"subjectName"`
	Total         float64 `json:"total"` // ₽ с копейками
}

// CreateAcceptanceReport создаёт задание на генерацию отчёта об операциях
// приёмки. Окно — максимум 31 календарный день включительно (иначе 400).
//
// GET /api/v1/acceptance_report?dateFrom=...&dateTo=...
// Лимит: 1 req/min, burst 1.
func (c *Client) CreateAcceptanceReport(ctx context.Context, dateFrom, dateTo string, rateLimit, burst int) (string, error) {
	params := url.Values{}
	params.Set("dateFrom", dateFrom)
	params.Set("dateTo", dateTo)

	var resp TaskCreateResponse
	if err := c.Get(ctx, ToolIDAcceptanceCreate, SellerAnalyticsBaseURL, rateLimit, burst,
		acceptanceCreatePath, params, &resp); err != nil {
		return "", fmt.Errorf("create acceptance_report: %w", err)
	}
	return resp.Data.TaskID, nil
}

// GetAcceptanceStatus возвращает статус задания acceptance_report
// (new/processing/done/purged/canceled).
//
// GET /api/v1/acceptance_report/tasks/{id}/status
// Лимит: 1 req/5 sec, burst 1.
func (c *Client) GetAcceptanceStatus(ctx context.Context, taskID string, rateLimit, burst int) (string, error) {
	path := fmt.Sprintf(acceptanceStatusPath, taskID)

	var resp TaskStatusResponse
	if err := c.Get(ctx, ToolIDAcceptanceStatus, SellerAnalyticsBaseURL, rateLimit, burst,
		path, nil, &resp); err != nil {
		return "", fmt.Errorf("acceptance_report status %s: %w", taskID, err)
	}
	return resp.Data.Status, nil
}

// OpenAcceptanceDownload открывает поток отчёта об операциях приёмки. Ответ —
// top-level JSON-массив; 204 (нет данных при status=done) →
// wb.IsNoContent(err). Вызывающий обязан закрыть ReadCloser.
//
// GET /api/v1/acceptance_report/tasks/{id}/download
// Лимит: 1 req/min, burst 1.
func (c *Client) OpenAcceptanceDownload(ctx context.Context, taskID string, rateLimit, burst int) (io.ReadCloser, error) {
	path := fmt.Sprintf(acceptanceDownloadPath, taskID)
	// errNoContent не оборачиваем: IsNoContent сравнивает ошибку по идентичности.
	return c.GetRawStream(ctx, ToolIDAcceptanceDownload, SellerAnalyticsBaseURL, rateLimit, burst, path, nil)
}

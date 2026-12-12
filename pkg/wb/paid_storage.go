// Package wb — платное хранение (task-flow GET create → status → download).
package wb

import (
	"context"
	"fmt"
	"io"
	"net/url"
)

const (
	paidStorageCreatePath   = "/api/v1/paid_storage"
	paidStorageStatusPath   = "/api/v1/paid_storage/tasks/%s/status"
	paidStorageDownloadPath = "/api/v1/paid_storage/tasks/%s/download"
)

// PaidStorageRow — строка отчёта о платном хранении
// (GET /api/v1/paid_storage/tasks/{id}/download, схема ResponsePaidStorage).
//
// Все числовые поля в живом ответе 2026-12 — JSON-числа (не строки).
// warehousePrice — стоимость хранения ПАРТИИ (barcodesCount штук) за расчётные
// сутки; отрицательные строки — скидки по спецусловиям (barcodesCount=0).
// Дедуп по естественному ключу запрещён: разные партии/склады дают полные
// дубли. Деньги считаются только суммой всех строк.
type PaidStorageRow struct {
	Date             string  `json:"date"` // дата расчёта, ГГГГ-ММ-ДД
	LogWarehouseCoef float64 `json:"logWarehouseCoef"`
	OfficeID         int64   `json:"officeId"`
	Warehouse        string  `json:"warehouse"`
	WarehouseCoef    float64 `json:"warehouseCoef"`
	GiID             int64   `json:"giId"` // 0 = сток без поставки
	ChrtID           int64   `json:"chrtId"`
	Size             string  `json:"size"`
	Barcode          string  `json:"barcode"`
	Subject          string  `json:"subject"`
	Brand            string  `json:"brand"`
	VendorCode       string  `json:"vendorCode"`
	NmID             int64   `json:"nmId"`
	Volume           float64 `json:"volume"` // литры
	CalcType         string  `json:"calcType"`
	WarehousePrice   float64 `json:"warehousePrice"` // ₽; отрицательные — скидки
	BarcodesCount    int64   `json:"barcodesCount"`
	PalletPlaceCode  int64   `json:"palletPlaceCode"`
	PalletCount      float64 `json:"palletCount"`
	OriginalDate     string  `json:"originalDate"` // дата первичного расчёта
	LoyaltyDiscount  float64 `json:"loyaltyDiscount"`
	TariffFixDate    string  `json:"tariffFixDate"`   // "" = тариф не зафиксирован
	TariffLowerDate  string  `json:"tariffLowerDate"` // "" = не применялся
}

// CreatePaidStorageReport создаёт задание на генерацию отчёта о платном
// хранении. Окно — максимум 8 календарных дней включительно (иначе 400).
//
// GET /api/v1/paid_storage?dateFrom=...&dateTo=...
// Лимит: 1 req/min, burst 5.
func (c *Client) CreatePaidStorageReport(ctx context.Context, dateFrom, dateTo string, rateLimit, burst int) (string, error) {
	params := url.Values{}
	params.Set("dateFrom", dateFrom)
	params.Set("dateTo", dateTo)

	var resp TaskCreateResponse
	if err := c.Get(ctx, ToolIDPaidStorageCreate, SellerAnalyticsBaseURL, rateLimit, burst,
		paidStorageCreatePath, params, &resp); err != nil {
		return "", fmt.Errorf("create paid_storage report: %w", err)
	}
	return resp.Data.TaskID, nil
}

// GetPaidStorageStatus возвращает статус задания paid_storage
// (new/processing/done/purged/canceled).
//
// GET /api/v1/paid_storage/tasks/{id}/status
// Лимит: 1 req/5 sec, burst 5.
func (c *Client) GetPaidStorageStatus(ctx context.Context, taskID string, rateLimit, burst int) (string, error) {
	path := fmt.Sprintf(paidStorageStatusPath, taskID)

	var resp TaskStatusResponse
	if err := c.Get(ctx, ToolIDPaidStorageStatus, SellerAnalyticsBaseURL, rateLimit, burst,
		path, nil, &resp); err != nil {
		return "", fmt.Errorf("paid_storage status %s: %w", taskID, err)
	}
	return resp.Data.Status, nil
}

// OpenPaidStorageDownload открывает поток отчёта paid_storage. Ответ —
// top-level JSON-массив без обёртки; читать через json.Decoder. 204 →
// wb.IsNoContent(err). Вызывающий обязан закрыть ReadCloser.
//
// GET /api/v1/paid_storage/tasks/{id}/download
// Лимит: 1 req/min, burst 1.
func (c *Client) OpenPaidStorageDownload(ctx context.Context, taskID string, rateLimit, burst int) (io.ReadCloser, error) {
	path := fmt.Sprintf(paidStorageDownloadPath, taskID)
	// errNoContent не оборачиваем: wb.IsNoContent сравнивает ошибку по
	// идентичности (err == errNoContent), обёртка сломала бы проверку.
	return c.GetRawStream(ctx, ToolIDPaidStorageDownload, SellerAnalyticsBaseURL, rateLimit, burst, path, nil)
}

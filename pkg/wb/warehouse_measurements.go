// Package wb — замеры склада (GET /api/analytics/v1/warehouse-measurements).
package wb

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
)

const warehouseMeasurementsPath = "/api/analytics/v1/warehouse-measurements"

// WarehouseMeasurementRow — один замер склада (схема WHM в 12-reports.yaml).
// dimId уникален — естественный ключ. dt в required схемы не входит, но живьём
// присутствует всегда.
type WarehouseMeasurementRow struct {
	NmID        int64    `json:"nmId"`
	SubjectName string   `json:"subjectName"`
	DimID       int64    `json:"dimId"`
	Volume      float64  `json:"volume"` // литры
	Width       float64  `json:"width"`  // см; живьём бывает дробным (28.5)
	Length      float64  `json:"length"` // см; не гарантированно целое
	Height      float64  `json:"height"` // см; не гарантированно целое
	PhotoURLs   []string `json:"photoUrls"`
	Dt          string   `json:"dt"` // RFC3339 UTC
}

// WarehouseMeasurementsResponse — ответ ручки: {"data":{"reports":[],"total":N}}.
type WarehouseMeasurementsResponse struct {
	Data struct {
		Reports []WarehouseMeasurementRow `json:"reports"`
		Total   int                       `json:"total"`
	} `json:"data"`
}

// GetWarehouseMeasurements получает одну страницу замеров склада.
// dateFrom опционален (пусто = с даты первых данных), dateTo обязателен.
// limit — max 1000; offset — сдвиг. HTTP 204 трактуется как пустая страница
// (у ручки 204 не наблюдался, но guard общий).
//
// Лимит: 1 req/min, burst 1. Ведро отдельное от deductions/measurement-penalties.
func (c *Client) GetWarehouseMeasurements(
	ctx context.Context,
	dateFrom, dateTo string,
	limit, offset, rateLimit, burst int,
) ([]WarehouseMeasurementRow, int, error) {
	params := url.Values{}
	setIfNotEmpty(params, "dateFrom", dateFrom)
	params.Set("dateTo", dateTo)
	params.Set("limit", strconv.Itoa(limit))
	params.Set("offset", strconv.Itoa(offset))

	var resp WarehouseMeasurementsResponse
	err := c.Get(ctx, ToolIDWarehouseMeasurements, SellerAnalyticsBaseURL, rateLimit, burst,
		warehouseMeasurementsPath, params, &resp)
	if IsNoContent(err) {
		return nil, 0, nil
	}
	if err != nil {
		return nil, 0, fmt.Errorf("warehouse measurements %s..%s (offset=%d): %w", dateFrom, dateTo, offset, err)
	}
	return resp.Data.Reports, resp.Data.Total, nil
}

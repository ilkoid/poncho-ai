// Package wb — подмены и неверные вложения (GET /api/analytics/v1/deductions).
package wb

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
)

const deductionsPath = "/api/analytics/v1/deductions"

// DeductionRow — одно удержание за подмену/неверное вложение (схема
// SuccessSubstIncorAttachResponse в 12-reports.yaml). Ключ-кандидат
// dtBonus+nmId+oldShkId+newShkId+bonusSumm проверен живьём как уникальный.
type DeductionRow struct {
	DtBonus       string   `json:"dtBonus"` // RFC3339 UTC, всегда T00:00:00Z
	NmID          int64    `json:"nmId"`
	OldShkID      int64    `json:"oldShkId"`
	OldColor      string   `json:"oldColor"`
	OldSize       string   `json:"oldSize"`
	OldSku        string   `json:"oldSku"`
	OldVendorCode string   `json:"oldVendorCode"`
	NewShkID      int64    `json:"newShkId"`
	NewColor      string   `json:"newColor"`
	NewSize       string   `json:"newSize"`
	NewSku        string   `json:"newSku"`
	NewVendorCode string   `json:"newVendorCode"`
	BonusSumm     float64  `json:"bonusSumm"` // ₽, бывает с копейками
	BonusType     string   `json:"bonusType"`
	PhotoURLs     []string `json:"photoUrls"`
}

// DeductionsResponse — ответ ручки: {"data":{"reports":[],"total":N}}.
type DeductionsResponse struct {
	Data struct {
		Reports []DeductionRow `json:"reports"`
		Total   int            `json:"total"`
	} `json:"data"`
}

// GetDeductions получает одну страницу удержаний. dateFrom опционален
// (пусто = с даты первых данных), dateTo обязателен. Сортировка фиксирована
// (dtBonus asc) ради стабильной offset-пагинации.
//
// Лимит: 1 req/min, burst 1. Ведро отдельное от warehouse-measurements.
func (c *Client) GetDeductions(
	ctx context.Context,
	dateFrom, dateTo string,
	limit, offset, rateLimit, burst int,
) ([]DeductionRow, int, error) {
	params := url.Values{}
	setIfNotEmpty(params, "dateFrom", dateFrom)
	params.Set("dateTo", dateTo)
	params.Set("sort", "dtBonus")
	params.Set("order", "asc")
	params.Set("limit", strconv.Itoa(limit))
	params.Set("offset", strconv.Itoa(offset))

	var resp DeductionsResponse
	err := c.Get(ctx, ToolIDDeductions, SellerAnalyticsBaseURL, rateLimit, burst,
		deductionsPath, params, &resp)
	if IsNoContent(err) {
		return nil, 0, nil
	}
	if err != nil {
		return nil, 0, fmt.Errorf("deductions %s..%s (offset=%d): %w", dateFrom, dateTo, offset, err)
	}
	return resp.Data.Reports, resp.Data.Total, nil
}

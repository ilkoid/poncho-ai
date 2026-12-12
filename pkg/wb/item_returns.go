// Package wb — отчёт о возвратах товаров продавцу
// (GET /api/analytics/v1/item-returns).
package wb

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
)

const itemReturnsPath = "/api/analytics/v1/item-returns"

// Статусы возврата для item-returns.
const (
	ItemReturnStatusArchive = "archive" // архивный (default)
	ItemReturnStatusActive  = "active"  // активный
)

// ItemReturnRow — одна строка отчёта о возвратах (схема
// ItemReturns200Response в 12-reports.yaml). srid уникален; shkId — НЕТ
// (бывают два srid на один shkId с разными returnStatus).
//
// Даты orderDt — ГГГГ-ММ-ДД; completedDt/readyToReturnDt живьём приходят как
// "ГГГГ-ММ-ДД ЧЧ:ММ:СС" (пробел, без TZ), в спеке — с T. Оба варианта
// допустимы, разбор — на стороне storage. null — указатели.
type ItemReturnRow struct {
	Sku              string  `json:"sku"`
	Brand            string  `json:"brand"`
	CompletedDt      *string `json:"completedDt"`
	DstOfficeAddress string  `json:"dstOfficeAddress"`
	DstOfficeID      int64   `json:"dstOfficeId"`
	ExpiredDt        *string `json:"expiredDt"`
	Kiz              *string `json:"kiz"`
	NmID             int64   `json:"nmId"`
	OrderDt          string  `json:"orderDt"`
	OrderID          int64   `json:"orderId"`
	ReadyToReturnDt  *string `json:"readyToReturnDt"`
	ReturnType       string  `json:"returnType"`
	ReturnStatus     string  `json:"returnStatus"`
	ShkID            int64   `json:"shkId"`
	Srid             string  `json:"srid"`
	StickerID        string  `json:"stickerId"`
	SubjectName      string  `json:"subjectName"`
	TechSize         string  `json:"techSize"`

	// ReturnReason спека обещает для «Возврат неопознанного товара», живьём
	// поле отсутствует у всех строк — считать опциональным.
	ReturnReason *string `json:"returnReason"`
}

// ItemReturnsResponse — ответ ручки: {"count":N,"report":[...]}. count —
// ОБЩЕЕ число за период, не размер страницы.
type ItemReturnsResponse struct {
	Count  int             `json:"count"`
	Report []ItemReturnRow `json:"report"`
}

// GetItemReturns получает одну страницу возвратов. status — archive|active
// (пусто = archive на стороне WB). HTTP 204 = пустая страница (нет данных за
// период ИЛИ offset за пределами count) — не ошибка.
//
// Лимит: 1 req/min, burst 10.
func (c *Client) GetItemReturns(
	ctx context.Context,
	dateFrom, dateTo, status string,
	limit, offset, rateLimit, burst int,
) ([]ItemReturnRow, int, error) {
	params := url.Values{}
	params.Set("dateFrom", dateFrom)
	params.Set("dateTo", dateTo)
	setIfNotEmpty(params, "status", status)
	params.Set("limit", strconv.Itoa(limit))
	params.Set("offset", strconv.Itoa(offset))

	var resp ItemReturnsResponse
	err := c.Get(ctx, ToolIDItemReturns, SellerAnalyticsBaseURL, rateLimit, burst,
		itemReturnsPath, params, &resp)
	if IsNoContent(err) {
		return nil, 0, nil
	}
	if err != nil {
		return nil, 0, fmt.Errorf("item returns %s..%s (offset=%d): %w", dateFrom, dateTo, offset, err)
	}
	return resp.Report, resp.Count, nil
}

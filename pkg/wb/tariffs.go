package wb

import (
	"context"
	"net/url"
)

// ============================================================================
// Common API — комиссии по категориям (GET /api/v1/tariffs/commission)
// ============================================================================
// Плановая экономика: комиссия WB по моделям продаж для каждого предмета.
// Ответ — oneOf схем Fee/FeeChina/FeeTurkey/FeeUzbekistan/FeeUAE
// (docs/wb_api_swagger/10-rates.yaml:70 — эндпоинт, :759 — Fee, далее
// FeeChina/FeeTurkey/FeeUzbekistan/FeeUAE): в зависимости от страны продавца
// в report приходит набор kgvp*-полей. Все возможные поля собраны в один
// CommissionItem; отсутствующие в ответе остаются 0.
//
// Хост — common-api.wildberries.ru, лимит 1 req/min, burst 2.
// ============================================================================

const (
	// CommonAPIBaseURL — хост common-api (тарифы/комиссии).
	CommonAPIBaseURL = "https://common-api.wildberries.ru"

	// ToolIDTariffsCommission — ToolID лимитера комиссий; SetRateLimit в
	// вызывающем коде обязан использовать то же имя.
	ToolIDTariffsCommission = "tariffs_commission"

	tariffsCommissionPath = "/api/v1/tariffs/commission"
)

// TariffsCommission — ответ GET /api/v1/tariffs/commission.
type TariffsCommission struct {
	Report []CommissionItem `json:"report"`
}

// CommissionItem — строка комиссий по предмету. Поля kgvp* — проценты;
// WB отдаёт их числами, но на всякий случай принимаем и строки (flexFloat).
// Разные страны получают разные наборы полей: в одном ответе заполнен только
// соответствующий набор (RF — kgvpBooking..paidStorageKgvp, Китай — kgvpChina,
// Турция — kgvpTurkey, Узбекистан — kgvpMarketplaceUz..kgvpSupplierUz,
// ОАЭ — kgvpUAE).
type CommissionItem struct {
	ParentID    int    `json:"parentID"`
	ParentName  string `json:"parentName"`
	SubjectID   int    `json:"subjectID"`
	SubjectName string `json:"subjectName"`

	KgvpBooking         flexFloat `json:"kgvpBooking"`
	KgvpMarketplace     flexFloat `json:"kgvpMarketplace"`
	KgvpPickup          flexFloat `json:"kgvpPickup"`
	KgvpSupplier        flexFloat `json:"kgvpSupplier"`
	KgvpSupplierExpress flexFloat `json:"kgvpSupplierExpress"`
	PaidStorageKgvp     flexFloat `json:"paidStorageKgvp"`

	KgvpChina         flexFloat `json:"kgvpChina"`
	KgvpTurkey        flexFloat `json:"kgvpTurkey"`
	KgvpMarketplaceUz flexFloat `json:"kgvpMarketplaceUz"`
	KgvpPaidStorageUz flexFloat `json:"kgvpPaidStorageUz"`
	KgvpSupplierUz    flexFloat `json:"kgvpSupplierUz"`
	KgvpUAE           flexFloat `json:"kgvpUAE"`
}

// GetTariffsCommission получает комиссии по категориям.
//
// baseURL обычно CommonAPIBaseURL; передаётся параметром для тестируемости.
// locale — "ru"|"en"|"zh" (пусто = локаль по умолчанию на стороне WB).
// HTTP 204 (нет данных) — пустой результат и nil-ошибка, не ошибка.
func (c *Client) GetTariffsCommission(
	ctx context.Context,
	baseURL string,
	rateLimit int,
	burst int,
	locale string,
) (*TariffsCommission, error) {
	params := url.Values{}
	if locale != "" {
		params.Set("locale", locale)
	}

	var out TariffsCommission
	err := c.Get(ctx, ToolIDTariffsCommission, baseURL, rateLimit, burst,
		tariffsCommissionPath, params, &out)
	if IsNoContent(err) {
		return &TariffsCommission{}, nil
	}
	if err != nil {
		return nil, err
	}
	return &out, nil
}

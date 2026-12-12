// Package wb — общие типы и константы money-отчётов WB (seller-analytics,
// common-api, finance-api).
//
// Домен «деньги сверх отчёта реализации»: платное хранение, операции приёмки,
// замеры склада, удержания за подмены, возвраты, тарифы (box/pallet/return) и
// баланс продавца. Все ручки — read-only GET.
//
// SellerAnalyticsBaseURL — единый хост seller-analytics-api. Исторические
// файлы (warehouse_remains.go, penalties.go, stocks.go, nm_report.go) держат
// собственные литералы и намеренно НЕ переписаны; новые ручки используют
// константу.
package wb

import "net/url"

// SellerAnalyticsBaseURL — хост seller-analytics-api.wildberries.ru.
const SellerAnalyticsBaseURL = "https://seller-analytics-api.wildberries.ru"

// ToolID лимитеров money-отчётов. Имена — часть контракта между pkg/wb и
// CLI: SetRateLimit(toolID, ...) обязан использовать ровно эти значения,
// иначе клиент создаст отдельный лимитер без адаптивного состояния.
const (
	ToolIDPaidStorageCreate   = "paid_storage_create"
	ToolIDPaidStorageStatus   = "paid_storage_status"
	ToolIDPaidStorageDownload = "paid_storage_download"

	ToolIDAcceptanceCreate   = "acceptance_report_create"
	ToolIDAcceptanceStatus   = "acceptance_report_status"
	ToolIDAcceptanceDownload = "acceptance_report_download"

	ToolIDWarehouseMeasurements = "warehouse_measurements"
	ToolIDDeductions            = "deductions"
	ToolIDItemReturns           = "item_returns"

	ToolIDTariffsBox    = "tariffs_box"
	ToolIDTariffsPallet = "tariffs_pallet"
	ToolIDTariffsReturn = "tariffs_return"

	ToolIDAccountBalance = "account_balance"
)

// TaskCreateResponse — ответ create-ручек task-flow (paid_storage,
// acceptance_report): {"data":{"taskId":"..."}} (спека 12-reports.yaml,
// CreateTaskResponse).
type TaskCreateResponse struct {
	Data struct {
		TaskID string `json:"taskId"`
	} `json:"data"`
}

// TaskStatusResponse — ответ status-ручек task-flow:
// {"data":{"id":"...","status":"..."}} (спека GetTasksResponse).
// Статусы — те же, что у warehouse remains: см. WrStatus* в types.go.
type TaskStatusResponse struct {
	Data struct {
		ID     string `json:"id"`
		Status string `json:"status"`
	} `json:"data"`
}

// setIfNotEmpty ставит query-параметр, если значение непустое.
func setIfNotEmpty(params url.Values, key, value string) {
	if value != "" {
		params.Set(key, value)
	}
}

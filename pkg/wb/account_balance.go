// Package wb — баланс продавца (GET /api/v1/account/balance, finance-api).
package wb

import (
	"context"
	"fmt"
	"net/url"
)

const accountBalancePath = "/api/v1/account/balance"

// AccountBalance — данные виджета баланса. Это ОДНО текущее значение, не
// временной ряд: API истории не отдаёт. current/for_withdraw — JSON-числа
// (не строки), в отличие от тарифов.
type AccountBalance struct {
	Currency    string  `json:"currency"`
	Current     float64 `json:"current"`
	ForWithdraw float64 `json:"for_withdraw"`
}

// GetAccountBalance получает текущий баланс продавца. Требует токен категории
// «Финансы» (в этой среде — WB_API_KEY); statistics-scoped ключ получает 403
// "scope is not allowed for this resource", поэтому запрос идёт finance-aware
// GET'ом (SetFinanceKey, как у sales-reports).
//
// GET /api/v1/account/balance на finance-api.wildberries.ru
// Лимит: 1 req/min, burst 1.
func (c *Client) GetAccountBalance(ctx context.Context, baseURL string, rateLimit, burst int) (*AccountBalance, error) {
	if baseURL == "" {
		baseURL = FinanceReportsBaseURL
	}

	var out AccountBalance
	if err := c.GetWithFinanceKey(ctx, ToolIDAccountBalance, baseURL, rateLimit, burst,
		accountBalancePath, url.Values{}, &out); err != nil {
		return nil, fmt.Errorf("account/balance: %w", err)
	}
	return &out, nil
}

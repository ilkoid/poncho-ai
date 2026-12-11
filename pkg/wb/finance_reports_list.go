package wb

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"time"
)

// ============================================================================
// Finance API — список отчётов реализации (/sales-reports/list)
// ============================================================================
// Шапка отчёта реализации: итоги периода (retailAmountSum, forPaySum,
// deliveryServiceSum, paidStorageSum, ... bankPaymentSum) без построчной
// детализации. Детализация — sales-reports/detailed (см. finance_reports.go).
//
// Swagger: docs/wb_api_swagger/13-finances.yaml:128 (эндпоинт),
// :963-1010 (SalesReportListReq/Res). Лимит 1 req/min, burst 1.
//
// Механика запроса (лимитер + min-interval, 204, 429-cooldown) повторяет
// postAcquiringJSON из acquiring_reports.go. Сознательно дублируем: прод-путь
// acquiring и существующий detailed не трогаем.
// ============================================================================

const (
	salesReportsListPath = "/api/finance/v1/sales-reports/list"

	// ToolIDFinanceSalesReportsList — ToolID лимитера списка отчётов.
	// SetRateLimit в вызывающем коде обязан использовать то же имя (иначе
	// создастся отдельный лимитер без адаптивного состояния).
	ToolIDFinanceSalesReportsList = "finance_sales_reports_list"
)

// SalesReportListReq — тело POST /sales-reports/list (SalesReportListReq,
// yaml:963-1010).
type SalesReportListReq struct {
	DateFrom string `json:"dateFrom"` // RFC3339 или YYYY-MM-DD (MSK UTC+3)
	DateTo   string `json:"dateTo"`
	Limit    int    `json:"limit"`            // макс. 1000, default 1000
	Offset   int    `json:"offset"`           // сколько элементов пропустить
	Period   string `json:"period,omitempty"` // "daily" | "weekly" (пусто = weekly на стороне WB)
}

// SalesReportListItem — отчёт из списка (SalesReportListRes, yaml:1010-1150).
// Денежные суммы WB отдаёт строками ("24324883.21"), avgSalePercent — числом;
// flexFloat принимает оба формата.
type SalesReportListItem struct {
	ReportID          int64  `json:"reportId"`
	SellerFinanceName string `json:"sellerFinanceName"`
	DateFrom          string `json:"dateFrom"`
	DateTo            string `json:"dateTo"`
	CreateDate        string `json:"createDate"`
	Currency          string `json:"currency"`
	ReportType        int    `json:"reportType"` // 1 — основной, 2 — по выкупам

	RetailAmountSum             flexFloat `json:"retailAmountSum"`
	ForPaySum                   flexFloat `json:"forPaySum"`
	AvgSalePercent              flexFloat `json:"avgSalePercent"`
	DeliveryServiceSum          flexFloat `json:"deliveryServiceSum"`
	PaidStorageSum              flexFloat `json:"paidStorageSum"`
	PaidAcceptanceSum           flexFloat `json:"paidAcceptanceSum"`
	DeductionSum                flexFloat `json:"deductionSum"`
	PenaltySum                  flexFloat `json:"penaltySum"`
	AdditionalPaymentSum        flexFloat `json:"additionalPaymentSum"`
	CashbackAmountSum           flexFloat `json:"cashbackAmountSum"`
	CashbackDiscountSum         flexFloat `json:"cashbackDiscountSum"`
	CashbackCommissionChangeSum flexFloat `json:"cashbackCommissionChangeSum"`
	BankPaymentSum              flexFloat `json:"bankPaymentSum"`

	PaymentSchedule string `json:"paymentSchedule"`
}

// SalesReportList возвращает ВСЕ отчёты реализации за период
// (offset-пагинация до неполной страницы/204).
//
// rateLimit/burst ≤0 → 1 (персональный лимит finance — 1 req/min, burst 1).
// req.Limit ≤0 или >1000 → 1000 (максимум спеки). Пагинация начинается с
// req.Offset и идёт шагом limit.
func (c *Client) SalesReportList(
	ctx context.Context,
	baseURL string,
	rateLimit int,
	burst int,
	req SalesReportListReq,
) ([]SalesReportListItem, error) {
	if rateLimit <= 0 {
		rateLimit = 1
	}
	if burst <= 0 {
		burst = 1
	}
	if req.Limit <= 0 || req.Limit > 1000 {
		req.Limit = 1000
	}

	var all []SalesReportListItem
	for offset := req.Offset; ; offset += req.Limit {
		pageReq := req
		pageReq.Offset = offset

		status, body, err := c.salesReportListPage(ctx, baseURL, rateLimit, burst, pageReq)
		if err != nil {
			return nil, err
		}
		if status == http.StatusNoContent {
			return all, nil
		}

		var page []SalesReportListItem
		if err := json.Unmarshal(body, &page); err != nil {
			return nil, fmt.Errorf("decode sales report list: %w (body head: %s)", err, headForLog(body))
		}
		if len(page) == 0 {
			return all, nil
		}
		all = append(all, page...)
		if len(page) < req.Limit {
			return all, nil
		}
	}
}

// salesReportListPage выполняет один запрос страницы списка с ретраями:
// postFinanceJSON сам делает 429-cooldown и возвращает ошибку, повтор —
// здесь (как в SalesReportDetailedIterator). Ретраятся только временные
// ошибки (429/5xx/сеть), конфигурация попыток — c.retryAttempts.
func (c *Client) salesReportListPage(
	ctx context.Context,
	baseURL string,
	rateLimit int,
	burst int,
	req SalesReportListReq,
) (int, []byte, error) {
	attempts := c.retryAttempts
	if attempts <= 0 {
		attempts = 3
	}

	var lastErr error
	for attempt := 0; attempt < attempts; attempt++ {
		status, body, err := c.postFinanceJSON(ctx, ToolIDFinanceSalesReportsList,
			baseURL+salesReportsListPath, rateLimit, burst, req)
		if err == nil {
			return status, body, nil
		}
		lastErr = err
		if !isRetryableError(err) || attempt == attempts-1 {
			return 0, nil, err
		}
		backoff := time.Duration(attempt+1) * 5 * time.Second
		fmt.Fprintf(os.Stderr, "\u26a0\ufe0f  sales-reports/list: повтор #%d через %v: %v\n",
			attempt+1, backoff, err)
		select {
		case <-ctx.Done():
			return 0, nil, ctx.Err()
		case <-time.After(backoff):
		}
	}
	return 0, nil, lastErr
}

// postFinanceJSON выполняет POST к finance-эндпоинту с указанным toolID:
// token-bucket + минимальный интервал между реальными запросами, 429 —
// адаптивный cooldown, 204 — конец пагинации без ошибки. Тело ответа
// прочитано целиком; на 200 возвращает (200, body, nil).
func (c *Client) postFinanceJSON(
	ctx context.Context,
	toolID string,
	u string,
	rateLimit int,
	burst int,
	req any,
) (int, []byte, error) {
	limiter := c.getOrCreateLimiter(toolID, rateLimit, burst)
	if err := limiter.Wait(ctx); err != nil {
		return 0, nil, fmt.Errorf("rate limiter wait: %w", err)
	}

	minInterval := time.Duration(float64(time.Minute) / float64(rateLimit))
	c.mu.RLock()
	lastReqTime := c.lastRequestTime[toolID]
	c.mu.RUnlock()
	if !lastReqTime.IsZero() {
		if elapsed := time.Since(lastReqTime); elapsed < minInterval {
			select {
			case <-ctx.Done():
				return 0, nil, ctx.Err()
			case <-time.After(minInterval - elapsed):
			}
		}
	}

	parsed, err := url.Parse(u)
	if err != nil {
		return 0, nil, fmt.Errorf("invalid url: %w", err)
	}

	bodyJSON, err := json.Marshal(req)
	if err != nil {
		return 0, nil, fmt.Errorf("marshal body: %w", err)
	}

	resp, body, err := c.sendFinanceRequest(ctx, parsed.String(), bodyJSON)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNoContent {
		c.adaptiveRecoverOK(toolID)
		c.mu.Lock()
		c.lastRequestTime[toolID] = time.Now()
		c.mu.Unlock()
		return http.StatusNoContent, nil, nil
	}

	if resp.StatusCode == http.StatusTooManyRequests {
		serverRetrySec := 0 // 0 = подсказки нет (заголовок отсутствует/некорректен)
		if s := resp.Header.Get("X-Ratelimit-Retry"); s != "" {
			if sec, err := strconv.Atoi(s); err == nil && sec > 0 {
				serverRetrySec = sec
			}
		}
		waitDur := c.adaptiveReduce(toolID, serverRetrySec)
		fmt.Fprintf(os.Stderr, "\u26a0\ufe0f  429 for %s, cooling down %v (server: %ds)\n",
			toolID, waitDur.Truncate(time.Second), serverRetrySec)
		select {
		case <-ctx.Done():
			return 0, nil, ctx.Err()
		case <-time.After(waitDur):
		}
		return 0, nil, fmt.Errorf("wb api error: status 429, body: %s", string(body))
	}

	if resp.StatusCode != http.StatusOK {
		return 0, nil, fmt.Errorf("wb api error: status %d, body: %s", resp.StatusCode, string(body))
	}

	c.adaptiveRecoverOK(toolID)
	c.mu.Lock()
	c.lastRequestTime[toolID] = time.Now()
	c.mu.Unlock()
	return http.StatusOK, body, nil
}

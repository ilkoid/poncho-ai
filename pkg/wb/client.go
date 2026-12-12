// Package wb provides a reusable SDK for Wildberries API.
//
// Architecture:
//
// This is an **API SDK**, not just a "dumb" HTTP client. It provides:
//   - HTTP client with retry, rate limiting, and error classification
//   - High-level methods that handle WB API-specific response wrappers
//   - Auto-pagination for endpoints that return partial data
//   - Client-side filtering for API limitations (workarounds)
//
// Comparison with S3 client:
//   - S3 client (pkg/s3storage) is a "dumb" client - S3 API is simple and standardized
//   - WB client is an SDK - WB API is complex with custom response formats and quirks
//
// Usage pattern:
//   - pkg/wb - reusable SDK (can be used in any project)
//   - pkg/tools/std - thin wrappers for LLM function calling
//
// Design rationale:
// Auto-pagination and filtering are NOT business logic - they are technical workarounds
// for WB API limitations. Moving them to tools would violate DRY and make code harder
// to maintain.
package wb

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ilkoid/poncho-ai/pkg/config"
	"golang.org/x/time/rate"
)

// errNoContent is returned when the API returns 204 No Content (no data for the request).
var errNoContent = fmt.Errorf("no content")

// IsNoContent checks if the error is a 204 No Content response.
func IsNoContent(err error) bool {
	return err == errNoContent
}

// Константы удалены - все параметры теперь из config.yaml
// Defaults для tools задаются в wb секции config.yaml

// ErrorType представляет тип ошибки при работе с WB API.
type ErrorType int

const (
	ErrUnknown ErrorType = iota
	ErrAuthFailed
	ErrTimeout
	ErrNetwork
	ErrRateLimit
)

// String возвращает строковое представление типа ошибки.
func (e ErrorType) String() string {
	switch e {
	case ErrAuthFailed:
		return "authentication_failed"
	case ErrTimeout:
		return "timeout"
	case ErrNetwork:
		return "network_error"
	case ErrRateLimit:
		return "rate_limit"
	default:
		return "unknown"
	}
}

// HumanMessage возвращает человекочитаемое сообщение для типа ошибки.
func (e ErrorType) HumanMessage() string {
	switch e {
	case ErrAuthFailed:
		return "API ключ недействителен или отсутствует. Проверьте WB_API_KEY в конфигурации."
	case ErrTimeout:
		return "Превышено время ожидания. Сервер WB не отвечает или проблемы с сетью."
	case ErrNetwork:
		return "Сервер WB недоступен. Проверьте подключение к интернету."
	case ErrRateLimit:
		return "Превышен лимит запросов. Подождите перед следующей попыткой."
	default:
		return "Неизвестная ошибка при подключении к WB API."
	}
}

// isRetryableError проверяет, является ли ошибка повторяемой (временной).
// К повторяемым ошибкам относятся: таймауты, сетевые ошибки, разрывы соединения.
func isRetryableError(err error) bool {
	if err == nil {
		return false
	}

	// Check for net.Error (timeout, temporary)
	if netErr, ok := err.(net.Error); ok {
		return netErr.Timeout() || netErr.Temporary()
	}

	// Check for specific error strings
	errStr := err.Error()
	retryablePatterns := []string{
		"i/o timeout",
		"connection reset",
		"connection refused",
		"broken pipe",
		"EOF",
		"timeout",
		"deadline exceeded", // context.DeadlineExceeded from http.Client.Timeout
		"temporary failure",
		"stream error", // HTTP/2 INTERNAL_ERROR from peer (large responses)
		"status 429",   // Rate limited â adaptive limiter handles cooldown
	}
	for _, pattern := range retryablePatterns {
		if strings.Contains(errStr, pattern) {
			return true
		}
	}

	return false
}

// normalizeDateTime converts datetime to RFC3339 format.
// WB API often returns dates as YYYY-MM-DD; we normalize to RFC3339 (YYYY-MM-DDTHH:MM:SS+03:00)
// for consistent parsing and storage (required by GetLastSaleDT, resume mode).
func normalizeDateTime(dt string) string {
	if dt == "" {
		return dt
	}
	// Already has time component (RFC3339 or similar)
	if strings.Contains(dt, "T") {
		return dt
	}
	// Convert YYYY-MM-DD to YYYY-MM-DDT23:59:59+03:00
	return dt + "T23:59:59+03:00"
}

// HTTPClient интерфейс для выполнения HTTP запросов.
//
// Позволяет мокировать HTTP клиент в тестах (Rule 9).
// Стандартный *http.Client реализует этот интерфейс.
type HTTPClient interface {
	Do(req *http.Request) (*http.Response, error)
}

type Client struct {
	apiKey      string
	calendarKey string // API key for calendar endpoints (dp-calendar-api.wildberries.ru)
	// financeKey — токен для finance endpoint (finance-api.wildberries.ru).
	// Шлюз s2s-finance отвергает statistics-scoped apiKey по scope-проверке
	// с 401 "token scope not allowed". Если ключ задан — SalesReportDetailedPage
	// шлёт запросы сразу с ним, без предварительной попытки с apiKey (каждый
	// лишний запрос под тем же seller-UUID насыщает глобальный лимит продавца).
	// Обычно сюда передают главный WB_API_KEY с широким scope.
	financeKey    string
	httpClient    HTTPClient // Интерфейс вместо конкретного типа для testability
	retryAttempts int        // Количество retry попыток

	// retry429Epsilon — надбавка к подсказке сервера X-Ratelimit-Retry, с которой
	// мы повторяем запрос после 429 (дефолт 200мс, меняется через Set429RetryEpsilon).
	// Подсказка = момент освобождения слота; выстрел ровно на раздаче даёт шанс
	// выиграть слот у конкурента, вычерпывающего ведро непрерывно, а сон дольше —
	// гарантированный пропуск раздачи.
	retry429Epsilon time.Duration

	// Adaptive rate limiting tuning (configurable via SetAdaptiveParams)
	adaptiveRecoverAfter int // consecutive OKs to restore to api floor after 429
	adaptiveProbeAfter   int // consecutive OKs at api floor before probing desired again
	maxBackoffSeconds    int // cap for exponential backoff

	mu              sync.RWMutex
	limiters        map[string]*rate.Limiter   // tool ID → limiter
	adaptive        map[string]*rateLimitState // tool ID → adaptive state (for 429 recovery)
	lastRequestTime map[string]time.Time       // tool ID → last HTTP request time (for min interval check)
	limiterAliases  map[string]string          // alias tool ID → canonical tool ID (for shared rate limits)
	stormSkip       map[string]bool            // resolved tool ID → шторм-режим: следующая ПЕРВАЯ попытка без очереди
}

// rateLimitState tracks adaptive rate limiting after 429 responses.
// When the API returns 429, the limiter is auto-reduced to apiFloor (swagger limit).
// Once reduced, it stays at apiFloor forever — no probing back to desired rate.
// This simplifies behavior and prevents repeated 429s from aggressive probing.
type rateLimitState struct {
	desiredLimit  rate.Limit // user-configured aggressive rate (from config)
	desiredBurst  int        // burst for desired rate (stored for potential future use)
	apiFloor      rate.Limit // swagger-documented safe rate (immediate drop on 429)
	apiFloorBurst int
	reduced       bool // true after 429 — stays at api floor forever
	consecutiveOK int  // successes since last 429 (for potential future use)
}

// IsDemoKey проверяет что используется demo ключ (для mock режима).
func (c *Client) IsDemoKey() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.apiKey == "demo_key"
}

// SetCalendarKey sets an alternative API key for calendar endpoints
// (dp-calendar-api.wildberries.ru). If not set, calendar methods use the default apiKey.
func (c *Client) SetCalendarKey(key string) *Client {
	c.calendarKey = key
	return c
}

// SetFinanceKey sets the API key used for the finance endpoint
// (finance-api.wildberries.ru). When set, SalesReportDetailedPage sends all
// requests with this key immediately — the statistics-scoped apiKey would be
// rejected by the s2s-finance gateway with 401 "token scope not allowed", and
// each rejected attempt still counts toward the seller's global rate limit.
// Typically the main WB_API_KEY (multi-scope) is passed here.
func (c *Client) SetFinanceKey(key string) *Client {
	c.financeKey = key
	return c
}

// authKey returns the override auth key if provided, otherwise the default apiKey.
func (c *Client) authKey(override string) string {
	if override != "" {
		return override
	}
	return c.apiKey
}

// New создает новый клиент для работы с Wildberries API.
//
// Параметры:
//   - apiKey: API ключ для авторизации в Wildberries
//
// Возвращает настроенный клиент с дефолтными значениями из WBConfig.GetDefaults().
// Рекомендуется использовать NewFromConfig для конфигурируемого клиента.
//
// DEPRECATED: Используйте NewFromConfig для явного указания всех параметров.
func New(apiKey string) *Client {
	// Используем дефолтную конфигурацию для согласованности с NewFromConfig
	defaultCfg := config.WBConfig{
		APIKey:        apiKey,
		RateLimit:     100,   // дефолтный rate limit
		BurstLimit:    5,     // дефолтный burst
		RetryAttempts: 3,     // дефолтный retry
		Timeout:       "30s", // дефолтный timeout
	}
	cfg := defaultCfg.GetDefaults()

	// Парсим timeout (заведомо валидный, но на всякий случай)
	timeout, _ := time.ParseDuration(cfg.Timeout)

	return &Client{
		apiKey:               cfg.APIKey,
		retryAttempts:        cfg.RetryAttempts,
		retry429Epsilon:      200 * time.Millisecond,
		adaptiveRecoverAfter: 5,
		adaptiveProbeAfter:   10,
		maxBackoffSeconds:    60,
		httpClient: &http.Client{
			Timeout: timeout,
		},
		limiters:        make(map[string]*rate.Limiter),
		adaptive:        make(map[string]*rateLimitState),
		lastRequestTime: make(map[string]time.Time),
		limiterAliases:  make(map[string]string),
		stormSkip:       make(map[string]bool),
	}
}

// SetHTTPTimeout обновляет Timeout HTTP-клиента.
// Используется для шагов с большими ответами (скачивание async-отчётов).
// Дефолтный Timeout от New() — 30s, что может быть мало для больших файлов.
func (c *Client) SetHTTPTimeout(d time.Duration) {
	if hc, ok := c.httpClient.(*http.Client); ok {
		hc.Timeout = d
	}
}

// NewFromConfig создает новый клиент из конфигурации.
//
// Параметры:
//   - cfg: Конфигурация WB API с настройками timeout
//
// Возвращает настроенный клиент с параметрами из конфига.
// Лимитеры создаются динамически при вызове Get().
// Поля с нулевыми значениями используют дефолтные значения через GetDefaults().
func NewFromConfig(cfg config.WBConfig) (*Client, error) {
	// Применяем дефолтные значения
	cfg = cfg.GetDefaults()

	if cfg.APIKey == "" {
		return nil, fmt.Errorf("wb.api_key is required")
	}

	// Парсим timeout
	timeout, err := time.ParseDuration(cfg.Timeout)
	if err != nil {
		return nil, fmt.Errorf("invalid wb.timeout format: %w", err)
	}

	// Создаем HTTP Transport с расширенными настройками таймаута
	// Это необходимо для больших ответов от WB API (100K+ строк)
	transport := &http.Transport{
		// DialContextTimeout - таймаут на установление TCP соединения
		// Используем 30 секунд для установки соединения
		DialContext: (&net.Dialer{
			Timeout:   30 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,

		// MaxIdleConns - максимальное количество idle соединений
		MaxIdleConns:          100,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,

		// ResponseHeaderTimeout - таймаут на ожидание заголовков ответа
		// Это критично для больших ответов - даем серверу время начать отправку
		ResponseHeaderTimeout: timeout,

		// Отключаем принудительное закрытие idle соединений
		ForceAttemptHTTP2: true,
	}

	client := &Client{
		apiKey:               cfg.APIKey,
		retryAttempts:        cfg.RetryAttempts,
		retry429Epsilon:      200 * time.Millisecond,
		adaptiveRecoverAfter: 5,
		adaptiveProbeAfter:   10,
		maxBackoffSeconds:    60,
		httpClient: &http.Client{
			Timeout:   timeout,
			Transport: transport,
		},
		limiters:        make(map[string]*rate.Limiter),
		adaptive:        make(map[string]*rateLimitState),
		lastRequestTime: make(map[string]time.Time),
		limiterAliases:  make(map[string]string),
		stormSkip:       make(map[string]bool),
	}
	// wb.retry_epsilon_ms из конфига (каноническое место настройки ε;
	// 0/отсутствие = дефолт 200мс). Доменные сеттеры поверх — главнее.
	if cfg.RetryEpsilonMs > 0 {
		client.Set429RetryEpsilon(time.Duration(cfg.RetryEpsilonMs) * time.Millisecond)
	}
	return client, nil
}

// ClassifyError классифицирует ошибку по типу для лучшей диагностики.
//
// Анализирует текст ошибки и возвращает соответствующий тип:
//   - ErrAuthFailed: ошибки 401, unauthorized, Forbidden
//   - ErrTimeout: timeout, deadline exceeded
//   - ErrNetwork: connection refused, no such host
//   - ErrRateLimit: ошибки 429, Too Many Requests
//   - ErrUnknown: все остальные ошибки
func (c *Client) ClassifyError(err error) ErrorType {
	if err == nil {
		return ErrUnknown
	}

	errMsg := err.Error()
	errMsgLower := strings.ToLower(errMsg)

	// Проверка ошибок авторизации
	if strings.Contains(errMsg, "401") ||
		strings.Contains(errMsgLower, "unauthorized") ||
		strings.Contains(errMsg, "Forbidden") {
		return ErrAuthFailed
	}

	// Проверка таймаутов
	if strings.Contains(errMsgLower, "timeout") ||
		strings.Contains(errMsg, "deadline exceeded") {
		return ErrTimeout
	}

	// Проверка сетевых ошибок
	if strings.Contains(errMsg, "connection refused") ||
		strings.Contains(errMsg, "no such host") {
		return ErrNetwork
	}

	// Проверка rate limiting
	if strings.Contains(errMsg, "429") ||
		strings.Contains(errMsg, "Too Many Requests") {
		return ErrRateLimit
	}

	return ErrUnknown
}

// httpRequest описывает параметры HTTP запроса.
type httpRequest struct {
	method string
	url    string
	body   io.Reader
	// bodyBytes stores raw body for retry (Readers can only be read once)
	bodyBytes []byte
	// authKey overrides Authorization header if non-empty
	authKey string
}

// transientBackoff — пауза перед повтором при 5xx: не быстрее собственного
// ритма тул-а плюс 3с запаса. Ретрай «через 5с» для эндпоинта с интервалом
// 60с (order-feed, 1 req/min) гарантированно ловит 429 того же минутного
// окна и сжигает попытку (инцидент 03:01 МСК 25.08.2026: 503 → 5с → 429 →
// бюджет попыток исчерпан при живом 5-минутном окне 503 у WB).
func transientBackoff(minInterval time.Duration) time.Duration {
	base := 5 * time.Second
	if minInterval > base {
		base = minInterval
	}
	return base + 3*time.Second
}

// doRequest выполняет HTTP запрос с retry логикой и rate limiting.
//
// Общий метод для Get() и Post(), реализующий retry loop, rate limiting
// и обработку 429 ответов.
func (c *Client) doRequest(ctx context.Context, toolID string, rateLimit int, burst int, req httpRequest, dest interface{}) error {
	// Resolve alias for lastRequestTime lookups (limiter/adaptive resolved internally)
	resolvedID := c.resolveToolID(toolID)

	// Получаем или создаём limiter для этого tool
	limiter := c.getOrCreateLimiter(toolID, rateLimit, burst)

	var lastErr error

	// Track timing for rate limiting.
	// Jitter: add random 0–50% of minInterval to prevent synchronization with
	// server-side fixed-window rate limiters (e.g., WB 3 req/min per calendar minute).
	// Without jitter, evenly-spaced requests at exact minInterval can cluster at
	// minute boundaries, triggering 429s that shouldn't occur with sliding-window logic.
	minInterval := time.Duration(float64(time.Minute) / float64(rateLimit)) // 3/min → 20s
	jitterRange := minInterval / 2                                          // 0–10s for 3/min

	// Retry loop.
	//
	// hintDriven — попытка без локального пейсинга: (а) повтор после живой
	// подсказки сервера (сон «X-RateLimit-Retry + ε» уже выдержан в 429-ветке —
	// пейсинг добавлял 0,5–2с поверх подсказки и сдвигал выстрел мимо раздачи,
	// замер 16.10); (б) ПЕРВАЯ попытка следующего запроса после 429 (шторм-режим
	// stormSkip): в пустом ведре ждать слот бессмысленно — сразу в гонку, свежая
	// подсказка скажет, когда стрелять. Пейсинг таких попыток делает сам сервер.
	// Успех «вежливой» (через limiter.Wait) попытки возвращает обычную очередь —
	// спокойная фаза не меняется.
	hintDriven := c.takeStormSkip(resolvedID)
	for i := 0; i < c.retryAttempts; i++ {
		if hintDriven {
			hintDriven = false
		} else {
			if err := limiter.Wait(ctx); err != nil {
				return fmt.Errorf("rate limiter wait: %w", err)
			}

			// Additional delay: ensure minimum interval since last HTTP request
			c.mu.RLock()
			lastRequestTime := c.lastRequestTime[resolvedID]
			c.mu.RUnlock()

			if !lastRequestTime.IsZero() {
				sinceLastReq := time.Since(lastRequestTime)
				effectiveInterval := minInterval + time.Duration(rand.Int64N(int64(jitterRange)))
				if sinceLastReq < effectiveInterval {
					additionalWait := effectiveInterval - sinceLastReq
					select {
					case <-time.After(additionalWait):
					case <-ctx.Done():
						return ctx.Err()
					}
				}
			}
		}

		// Create request body reader (recreate on retry for POST requests)
		var bodyReader io.Reader
		if len(req.bodyBytes) > 0 {
			bodyReader = bytes.NewReader(req.bodyBytes)
		} else if req.body != nil {
			bodyReader = req.body
		}

		httpReq, err := http.NewRequestWithContext(ctx, req.method, req.url, bodyReader)
		if err != nil {
			return err
		}

		httpReq.Header.Set("Authorization", c.authKey(req.authKey))
		httpReq.Header.Set("Content-Type", "application/json")
		httpReq.Header.Set("Accept", "application/json")

		resp, err := c.httpClient.Do(httpReq)
		if err != nil {
			lastErr = err
			// Exponential backoff for network errors (5s, 10s, 15s...)
			if i < c.retryAttempts-1 {
				backoff := time.Duration(i+1) * 5 * time.Second
				fmt.Fprintf(os.Stderr, "⚠️  Network error for %s: %v, retrying in %v... (attempt %d/%d)\n",
					toolID, err, backoff.Truncate(time.Second), i+2, c.retryAttempts)
				select {
				case <-ctx.Done():
					return err
				case <-time.After(backoff):
					continue
				}
			}
			continue
		}
		defer resp.Body.Close()

		body, _ := io.ReadAll(resp.Body)

		// Обработка 429 (Too Many Requests) — adaptive rate limiting
		if resp.StatusCode == http.StatusTooManyRequests {
			// Parse 429 error details
			var err429 struct {
				Title     string `json:"title"`
				Detail    string `json:"detail"`
				Code      string `json:"code"`
				RequestID string `json:"requestId"`
				Origin    string `json:"origin"`
				Status    int    `json:"status"`
				Timestamp string `json:"timestamp"`
			}
			_ = json.Unmarshal(body, &err429)

			serverRetrySec := 0 // 0 = подсказки нет (заголовок отсутствует/некорректен)
			if s := resp.Header.Get("X-Ratelimit-Retry"); s != "" {
				if sec, err := strconv.Atoi(s); err == nil && sec > 0 {
					serverRetrySec = sec
				}
			}
			// Плоский cooldown без множителя на номер попытки: семантика внутри
			// adaptiveReduce — «подсказка сервера + ε» при живой подсказке,
			// интервал apiFloor без неё. Повтор раньше подсказки гарантированно
			// даёт 429 (доки WB), а сон дольше сжигает попытки в конкурентно
			// вычерпываемом ведре.
			waitDur := c.adaptiveReduce(toolID, serverRetrySec)

			lastErr = fmt.Errorf("429 rate limited: %s", err429.Detail)

			// Log 429 details
			fmt.Fprintf(os.Stderr, "⚠️  429 for %s, cooling down %v (server: %ds, attempt %d/%d)\n",
				toolID, waitDur.Truncate(100*time.Millisecond), serverRetrySec, i+1, c.retryAttempts)
			if err429.Detail != "" {
				fmt.Fprintf(os.Stderr, "    429 detail: %s | code: %s | origin: %s | time: %s\n",
					err429.Detail, err429.Code, err429.Origin, err429.Timestamp)
			} else if len(body) > 0 {
				fmt.Fprintf(os.Stderr, "    429 body: %s\n", string(body))
			}

			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(waitDur):
				// Выжали подсказку: следующий выстрел — в её момент, локальный
				// pacing пропускаем (см. hintDriven наверху петли). Без подсказки
				// (serverRetrySec=0, сон был по apiFloor) pacing остаётся.
				hintDriven = serverRetrySec > 0
				// Шторм-режим для СЛЕДУЮЩЕГО запроса этого tool'а: его первая
				// попытка тоже пойдёт без очереди (ведро пусто — ждать слот
				// бессмысленно). Гаснут флаг сам, как только «вежливая»
				// попытка пройдёт без 429 (спокойная фаза).
				c.setStormSkip(resolvedID, serverRetrySec > 0)
				continue
			}
		}

		// 204 No Content = no data for this request (not an error)
		if resp.StatusCode == http.StatusNoContent {
			c.adaptiveRecoverOK(toolID)
			c.mu.Lock()
			c.lastRequestTime[resolvedID] = time.Now()
			c.mu.Unlock()
			return errNoContent
		}

		if resp.StatusCode != http.StatusOK {
			// Check if it's a transient 5xx error (and we have retries left)
			isTransient5xx := resp.StatusCode >= 500 && resp.StatusCode < 600
			if isTransient5xx && i < c.retryAttempts-1 {
				lastErr = fmt.Errorf("wb api error: status %d, body: %s", resp.StatusCode, string(body))
				backoff := transientBackoff(minInterval)
				fmt.Fprintf(os.Stderr, "⚠️  Transient 5xx (%d) for %s, retrying in %v... (attempt %d/%d)\n",
					resp.StatusCode, toolID, backoff.Truncate(time.Second), i+2, c.retryAttempts)
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(backoff):
					continue
				}
			}
			return fmt.Errorf("wb api error: status %d, body: %s", resp.StatusCode, string(body))
		}

		// Track successful request for adaptive recovery
		c.adaptiveRecoverOK(toolID)

		// Update lastRequestTime AFTER response consumed (not before request).
		// This ensures min_interval accounts for full request-response cycle,
		// preventing 429 when API responses are slow (e.g., fullstats takes 45s).
		c.mu.Lock()
		c.lastRequestTime[resolvedID] = time.Now()
		c.mu.Unlock()

		if err := json.Unmarshal(body, dest); err != nil {
			return fmt.Errorf("unmarshal error: %w", err)
		}

		return nil // Успех
	}

	return fmt.Errorf("max retries exceeded, last error: %v", lastErr)
}

// Get выполняет GET запрос к Wildberries API с поддержкой Rate Limit и Retries.
//
// Параметры передаются при каждом вызове, что позволяет каждому tool иметь
// свой endpoint и rate limit.
//
// Параметры:
//   - ctx: контекст для отмены
//   - toolID: идентификатор tool для выбора limiter (например, "get_wb_parent_categories")
//   - baseURL: базовый URL API (например, "https://content-api.wildberries.ru")
//   - rateLimit: лимит запросов в минуту
//   - burst: burst для rate limiter
//   - path: путь к endpoint (например, "/api/v1/directory/parent-categories")
//   - params: query параметры (может быть nil)
//   - dest: указатель на структуру для unmarshal результата
//
// Возвращает ошибку если запрос не удался.
func (c *Client) Get(ctx context.Context, toolID string, baseURL string, rateLimit int, burst int, path string, params url.Values, dest interface{}) error {
	return c.getWithKey(ctx, toolID, baseURL, rateLimit, burst, path, params, "", dest)
}

// getWithKey is like Get but accepts an authKey override.
// If authKey is empty, falls back to the default apiKey.
func (c *Client) getWithKey(ctx context.Context, toolID string, baseURL string, rateLimit int, burst int, path string, params url.Values, authKey string, dest interface{}) error {
	if baseURL == "" {
		return fmt.Errorf("baseURL is required (tool should provide value from config)")
	}
	if rateLimit <= 0 {
		return fmt.Errorf("rateLimit must be positive (tool should provide value from config)")
	}
	if burst <= 0 {
		return fmt.Errorf("burst must be positive (tool should provide value from config)")
	}

	u, err := url.Parse(baseURL + path)
	if err != nil {
		return fmt.Errorf("invalid url: %w", err)
	}
	if params != nil {
		u.RawQuery = params.Encode()
	}

	return c.doRequest(ctx, toolID, rateLimit, burst, httpRequest{
		method:  "GET",
		url:     u.String(),
		body:    nil,
		authKey: authKey,
	}, dest)
}

// GetWithFinanceKey выполняет GET с finance-ключом (financeKey, если задан,
// иначе apiKey). Нужен для finance-api ручек, которые отвергают
// statistics-scoped ключ по scope (например, /api/v1/account/balance: 403
// "scope is not allowed for this resource"). Тот же протокол ретраев/лимитов,
// что у Get.
func (c *Client) GetWithFinanceKey(ctx context.Context, toolID string, baseURL string, rateLimit int, burst int, path string, params url.Values, dest interface{}) error {
	c.mu.RLock()
	key := c.financeKey
	c.mu.RUnlock()
	return c.getWithKey(ctx, toolID, baseURL, rateLimit, burst, path, params, key, dest)
}

// GetStream выполняет GET запрос с rate limiting и retries,
// но вместо io.ReadAll + json.Unmarshal использует json.Decoder
// для потоковой десериализации прямо из resp.Body.
//
// Экономит память на больших payload (fullstats): нет промежуточного []byte.
// dest должен быть указателем (как в Get), но для top-level массивов
// json.Decoder читает срез по одному элементу.
func (c *Client) GetStream(ctx context.Context, toolID string, baseURL string, rateLimit int, burst int, path string, params url.Values, dest interface{}) error {
	resolvedID := c.resolveToolID(toolID)
	if baseURL == "" {
		return fmt.Errorf("baseURL is required")
	}
	if rateLimit <= 0 {
		return fmt.Errorf("rateLimit must be positive")
	}
	if burst <= 0 {
		return fmt.Errorf("burst must be positive")
	}

	u, err := url.Parse(baseURL + path)
	if err != nil {
		return fmt.Errorf("invalid url: %w", err)
	}
	if params != nil {
		u.RawQuery = params.Encode()
	}

	limiter := c.getOrCreateLimiter(toolID, rateLimit, burst)
	var lastErr error

	// Track timing for rate limiting.
	// Jitter: add random 0–50% of minInterval to prevent synchronization with
	// server-side fixed-window rate limiters (e.g., WB 3 req/min per calendar minute).
	minInterval := time.Duration(float64(time.Minute) / float64(rateLimit)) // 3/min → 20s
	jitterRange := minInterval / 2                                          // 0–10s for 3/min

	// hintDriven — повтор после живой подсказки или шторм-режим первой попытки:
	// локальный pacing пропускаем, иначе выстрел сдвигается на 0,5–2с мимо
	// раздачи токена (см. doRequest).
	hintDriven := c.takeStormSkip(resolvedID)
	for i := 0; i < c.retryAttempts; i++ {
		if hintDriven {
			hintDriven = false
		} else {
			if err := limiter.Wait(ctx); err != nil {
				return fmt.Errorf("rate limiter wait: %w", err)
			}

			// Additional delay: ensure minimum interval since last HTTP request
			// This is needed because limiter.Wait() measures from last limiter.Wait() call,
			// not from last actual HTTP request. After retries/429, this matters.
			c.mu.RLock()
			lastRequestTime := c.lastRequestTime[resolvedID]
			c.mu.RUnlock()

			if !lastRequestTime.IsZero() {
				sinceLastReq := time.Since(lastRequestTime)
				effectiveInterval := minInterval + time.Duration(rand.Int64N(int64(jitterRange)))
				if sinceLastReq < effectiveInterval {
					additionalWait := effectiveInterval - sinceLastReq
					select {
					case <-time.After(additionalWait):
					case <-ctx.Done():
						return ctx.Err()
					}
				}
			}
		}

		httpReq, err := http.NewRequestWithContext(ctx, "GET", u.String(), nil)
		if err != nil {
			return err
		}
		httpReq.Header.Set("Authorization", c.apiKey)
		httpReq.Header.Set("Content-Type", "application/json")
		httpReq.Header.Set("Accept", "application/json")

		resp, err := c.httpClient.Do(httpReq)
		if err != nil {
			lastErr = err
			// Exponential backoff for network errors (5s, 10s, 15s...)
			if i < c.retryAttempts-1 {
				backoff := time.Duration(i+1) * 5 * time.Second
				fmt.Fprintf(os.Stderr, "⚠️  Network error for %s: %v, retrying in %v... (attempt %d/%d)\n",
					toolID, err, backoff.Truncate(time.Second), i+2, c.retryAttempts)
				select {
				case <-ctx.Done():
					return err
				case <-time.After(backoff):
					continue
				}
			}
			continue
		}

		// Обработка 429 — adaptive rate limiting
		if resp.StatusCode == http.StatusTooManyRequests {
			// Read response body for debugging
			body, _ := io.ReadAll(resp.Body)
			resp.Body.Close()

			// Parse 429 error details
			var err429 struct {
				Title     string `json:"title"`
				Detail    string `json:"detail"`
				Code      string `json:"code"`
				RequestID string `json:"requestId"`
				Origin    string `json:"origin"`
				Status    int    `json:"status"`
				Timestamp string `json:"timestamp"`
			}
			_ = json.Unmarshal(body, &err429)

			serverRetrySec := 0 // 0 = подсказки нет (заголовок отсутствует/некорректен)
			if s := resp.Header.Get("X-Ratelimit-Retry"); s != "" {
				if sec, err := strconv.Atoi(s); err == nil && sec > 0 {
					serverRetrySec = sec
				}
			}
			// Плоский cooldown без множителя на номер попытки: семантика внутри
			// adaptiveReduce — «подсказка сервера + ε» при живой подсказке,
			// интервал apiFloor без неё. Повтор раньше подсказки гарантированно
			// даёт 429 (доки WB), а сон дольше сжигает попытки в конкурентно
			// вычерпываемом ведре.
			waitDur := c.adaptiveReduce(toolID, serverRetrySec)

			lastErr = fmt.Errorf("429 rate limited: %s", err429.Detail)

			// Log 429 details
			fmt.Fprintf(os.Stderr, "⚠️  429 for %s, cooling down %v (server: %ds, attempt %d/%d)\n",
				toolID, waitDur.Truncate(100*time.Millisecond), serverRetrySec, i+1, c.retryAttempts)
			if err429.Detail != "" {
				fmt.Fprintf(os.Stderr, "    429 detail: %s | code: %s | origin: %s | time: %s\n",
					err429.Detail, err429.Code, err429.Origin, err429.Timestamp)
			} else if len(body) > 0 {
				fmt.Fprintf(os.Stderr, "    429 body: %s\n", string(body))
			}

			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(waitDur):
				// Выжали подсказку: следующий выстрел — в её момент, локальный
				// pacing пропускаем (см. hintDriven наверху петли) + шторм-флаг
				// для следующего запроса tool'а.
				hintDriven = serverRetrySec > 0
				c.setStormSkip(resolvedID, serverRetrySec > 0)
				continue
			}
		}

		// 204 No Content = no data for this request (not an error)
		if resp.StatusCode == http.StatusNoContent {
			c.adaptiveRecoverOK(toolID)
			c.mu.Lock()
			c.lastRequestTime[resolvedID] = time.Now()
			c.mu.Unlock()
			return errNoContent
		}

		if resp.StatusCode != http.StatusOK {
			body, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			// Check if it's a transient 5xx error (and we have retries left)
			isTransient5xx := resp.StatusCode >= 500 && resp.StatusCode < 600
			if isTransient5xx && i < c.retryAttempts-1 {
				lastErr = fmt.Errorf("wb api error: status %d, body: %s", resp.StatusCode, string(body))
				backoff := transientBackoff(minInterval)
				fmt.Fprintf(os.Stderr, "⚠️  Transient 5xx (%d) for %s, retrying in %v... (attempt %d/%d)\n",
					resp.StatusCode, toolID, backoff.Truncate(time.Second), i+2, c.retryAttempts)
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(backoff):
					continue
				}
			}
			return fmt.Errorf("wb api error: status %d, body: %s", resp.StatusCode, string(body))
		}

		// Track successful request for adaptive recovery
		c.adaptiveRecoverOK(toolID)

		// Streaming decode — без промежуточного []byte
		decoder := json.NewDecoder(resp.Body)
		if err := decoder.Decode(dest); err != nil {
			resp.Body.Close()
			return fmt.Errorf("stream unmarshal error: %w", err)
		}
		// Update lastRequestTime AFTER response consumed.
		c.mu.Lock()
		c.lastRequestTime[resolvedID] = time.Now()
		c.mu.Unlock()
		resp.Body.Close()
		return nil
	}

	return fmt.Errorf("max retries exceeded, last error: %v", lastErr)
}

// getOrCreateLimiter возвращает существующий limiter для toolID или создаёт новый.
//
// Параметры:
//   - toolID: идентификатор tool (ключ для map)
//   - rateLimit: запросов в минуту
//   - burst: burst для rate limiter
//
// Возвращает *rate.Limiter для этого tool.
func (c *Client) getOrCreateLimiter(toolID string, rateLimit int, burst int) *rate.Limiter {
	c.mu.Lock()
	defer c.mu.Unlock()

	// Resolve alias: multiple toolIDs may share one limiter (e.g., supply goods/packages/details)
	if c.limiterAliases != nil {
		if canonical, ok := c.limiterAliases[toolID]; ok {
			toolID = canonical
		}
	}

	// Если limiter уже существует - возвращаем (игнорируем переданные rateLimit/burst)
	if limiter, exists := c.limiters[toolID]; exists {
		return limiter
	}

	// Создаём новый limiter
	// rateLimit в запросах/минуту → rate.Limit в запросах/секунду
	ratePerSec := float64(rateLimit) / 60.0
	limiter := rate.NewLimiter(rate.Limit(ratePerSec), burst)
	c.limiters[toolID] = limiter

	return limiter
}

// SetRateLimit pre-sets rate limiter for a toolID.
// Must be called before API methods that use this toolID.
// Overrides the default rate limit passed to Get()/Post().
//
// Parameters:
//   - desiredRate: user-configured rate (can exceed swagger — adaptive handles 429)
//   - desiredBurst: burst for desired rate
//   - apiRate: swagger-documented safe rate (recovery target after 429)
//   - apiBurst: burst for api rate
func (c *Client) SetRateLimit(toolID string, desiredRate, desiredBurst, apiRate, apiBurst int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	desiredPerSec := float64(desiredRate) / 60.0
	apiPerSec := float64(apiRate) / 60.0
	c.limiters[toolID] = rate.NewLimiter(rate.Limit(desiredPerSec), desiredBurst)
	c.adaptive[toolID] = &rateLimitState{
		desiredLimit:  rate.Limit(desiredPerSec),
		desiredBurst:  desiredBurst,
		apiFloor:      rate.Limit(apiPerSec),
		apiFloorBurst: apiBurst,
	}
}

// ShareRateLimit makes aliasIDs share the rate limiter that was set up for canonicalID
// via SetRateLimit. All aliased toolIDs use the same rate.Limiter, adaptive state,
// and lastRequestTime — ensuring they respect a shared global API limit.
//
// Must be called AFTER SetRateLimit(canonicalID, ...).
// The canonicalID must already have a limiter registered via SetRateLimit.
//
// Example (WB Supplies API shares 30 req/min across goods/packages/details):
//
//	client.SetRateLimit("supply_ops", 25, 5, 25, 5)
//	client.ShareRateLimit("supply_ops", "get_supply_goods", "get_supply_packages", "get_supply_details")
func (c *Client) ShareRateLimit(canonicalID string, aliasIDs ...string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, id := range aliasIDs {
		c.limiterAliases[id] = canonicalID
	}
}

// resolveToolID returns the canonical toolID for rate limiter lookups.
// If toolID is registered as an alias, returns the canonical ID.
// Otherwise returns toolID unchanged. Caller must NOT hold c.mu.
func (c *Client) resolveToolID(toolID string) string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.limiterAliases != nil {
		if canonical, ok := c.limiterAliases[toolID]; ok {
			return canonical
		}
	}
	return toolID
}

// SetAdaptiveParams configures adaptive rate limiting tuning.
// Must be called before API methods. Zero values keep defaults.
func (c *Client) SetAdaptiveParams(recoverAfter, probeAfter, maxBackoff int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if recoverAfter > 0 {
		c.adaptiveRecoverAfter = recoverAfter
	}
	if probeAfter > 0 {
		c.adaptiveProbeAfter = probeAfter
	}
	if maxBackoff > 0 {
		c.maxBackoffSeconds = maxBackoff
	}
}

// Set429RetryEpsilon задаёт надбавку к подсказке сервера X-Ratelimit-Retry, с
// которой повторяется запрос после 429 (см. adaptiveReduce; дефолт 200мс).
// Значения <= 0 игнорируются.
func (c *Client) Set429RetryEpsilon(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if d > 0 {
		c.retry429Epsilon = d
	}
}

// takeStormSkip возвращает и гасит шторм-флаг tool'а: если прошлая попытка
// встретила 429 с живой подсказкой (ведро пусто — конкурент держит), первая
// попытка СЛЕДУЮЩЕГО запроса идёт без очереди в лимитере (сразу занимает
// место в гонке; отклонённый 429 для сервера бесплатен — ведро не трогает).
// Успех «вежливой» попытки гасит флаг естественно: никто его больше не ставит.
func (c *Client) takeStormSkip(id string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	v := c.stormSkip[id]
	c.stormSkip[id] = false
	return v
}

// setStormSkip ставит/снимает шторм-флаг (см. takeStormSkip).
func (c *Client) setStormSkip(id string, v bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.stormSkip[id] = v
}

// RetryScheme возвращает человекочитаемую строку схемы ретраев 429 для шапки
// лога утилиты: значения из самого клиента (актуальные ε и попытки), а не из
// конфига — в логе виден факт, а не замысел. Пример: «hint+eps 110ms · retries 10».
func (c *Client) RetryScheme() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return fmt.Sprintf("hint+eps %dms · retries %d",
		c.retry429Epsilon.Milliseconds(), c.retryAttempts)
}

// SetHTTPClient injects a custom HTTP client (for testing).
func (c *Client) SetHTTPClient(hc HTTPClient) {
	c.httpClient = hc
}

// RateLimiters returns current rate limit per toolID (for testing).
func (c *Client) RateLimiters() map[string]rate.Limit {
	c.mu.RLock()
	defer c.mu.RUnlock()
	result := make(map[string]rate.Limit, len(c.limiters))
	for id, lim := range c.limiters {
		result[id] = lim.Limit()
	}
	return result
}

// adaptiveReduce immediately drops the rate limiter to api floor after a 429 response.
// Cooldown: при живой подсказке X-Ratelimit-Retry — «подсказка + ε» (retry429Epsilon,
// сеттер Set429RetryEpsilon); без подсказки (serverRetrySec=0) — интервал apiFloor
// (период генерации токена). Cap — maxBackoffSeconds.
func (c *Client) adaptiveReduce(toolID string, serverRetrySec int) time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()

	// Resolve alias: 429 on any aliased endpoint should reduce the shared limiter
	if c.limiterAliases != nil {
		if canonical, ok := c.limiterAliases[toolID]; ok {
			toolID = canonical
		}
	}

	state, exists := c.adaptive[toolID]
	if !exists {
		state = &rateLimitState{}
		c.adaptive[toolID] = state
	}

	state.consecutiveOK = 0
	state.reduced = true

	// Immediately drop to api floor (swagger-documented safe rate)
	if limiter, ok := c.limiters[toolID]; ok {
		if state.apiFloor > 0 && rate.Limit(state.apiFloor) < limiter.Limit() {
			limiter.SetLimit(state.apiFloor)
			limiter.SetBurst(state.apiFloorBurst)
			fmt.Fprintf(os.Stderr, "⚠️  Adaptive rate limit: %s dropped to %.1f req/min (api floor)\n",
				toolID, state.apiFloor*60)
		}
	}

	// Cooldown после 429: при живой подсказке X-Ratelimit-Retry ждём ровно
	// «подсказка + ε» (retry429Epsilon) — сервер сам указывает момент освобождения
	// слота, и только выстрел на раздаче даёт шанс выиграть её у конкурента,
	// вычерпывающего ведро непрерывно. Прежний флор max(подсказка, интервал
	// apiFloor) при подсказках 1–18с систематически перегонял момент раздачи
	// (токен забирали до нашего выстрела). Без подсказки (serverRetrySec=0 —
	// заголовка нет) ждём один интервал apiFloor — период генерации токена.
	// Повтор РАНЬШЕ подсказки гарантированно даёт 429 (доки WB).
	var waitDur time.Duration
	if serverRetrySec > 0 {
		waitDur = time.Duration(serverRetrySec)*time.Second + c.retry429Epsilon
	} else if state.apiFloor > 0 {
		waitDur = time.Duration(float64(time.Second) / float64(state.apiFloor))
	} else {
		waitDur = 20 * time.Second
	}

	// Cap at maxBackoffSeconds
	if c.maxBackoffSeconds > 0 && waitDur > time.Duration(c.maxBackoffSeconds)*time.Second {
		waitDur = time.Duration(c.maxBackoffSeconds) * time.Second
	}

	return waitDur
}

// adaptiveRecoverOK tracks consecutive successes and manages recovery after 429.
//
// After a 429, the limiter is immediately at api floor. After adaptiveProbeAfter
// at api floor forever. No probing back to desired rate.
//
// Simplified behavior: desired → 429 → immediate drop to api floor → stay forever
func (c *Client) adaptiveRecoverOK(toolID string) {
	c.mu.Lock()
	defer c.mu.Unlock()

	state, exists := c.adaptive[toolID]
	if !exists {
		return
	}

	state.consecutiveOK++

	// No probing - stay at api floor forever after first 429
	// Future: could log "N successful requests at api floor" for debugging
}

// Post выполняет POST запрос к Wildberries API с поддержкой Rate Limit и Retries.
//
// Параметры передаются при каждом вызове, что позволяет каждому tool иметь
// свой endpoint и rate limit.
//
// Параметры:
//   - ctx: контекст для отмены
//   - toolID: идентификатор tool для выбора limiter (например, "search_wb_products")
//   - baseURL: базовый URL API (например, "https://content-api.wildberries.ru")
//   - rateLimit: лимит запросов в минуту
//   - burst: burst для rate limiter
//   - path: путь к endpoint (например, "/api/v2/list/goods")
//   - body: тело запроса (будет сериализовано в JSON)
//   - dest: указатель на структуру для unmarshal результата
//
// Возвращает ошибку если запрос не удался.
func (c *Client) Post(ctx context.Context, toolID string, baseURL string, rateLimit int, burst int, path string, body interface{}, dest interface{}) error {
	// Валидация обязательных параметров - client "тупой", ожидает что их предоставит tool
	if baseURL == "" {
		return fmt.Errorf("baseURL is required (tool should provide value from config)")
	}
	if rateLimit <= 0 {
		return fmt.Errorf("rateLimit must be positive (tool should provide value from config)")
	}
	if burst <= 0 {
		return fmt.Errorf("burst must be positive (tool should provide value from config)")
	}

	u, err := url.Parse(baseURL + path)
	if err != nil {
		return fmt.Errorf("invalid url: %w", err)
	}

	// Сериализуем body
	bodyJSON, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("marshal body: %w", err)
	}

	return c.doRequest(ctx, toolID, rateLimit, burst, httpRequest{
		method:    "POST",
		url:       u.String(),
		body:      strings.NewReader(string(bodyJSON)),
		bodyBytes: bodyJSON, // Store for retry (Reader can only be read once)
	}, dest)
}

// PingResponse представляет ответ от ping endpoint Wildberries Content API.
//
// Поля:
//   - Status: Статус сервиса (обычно "OK" при успешном ответе)
//   - TS: Timestamp ответа сервера
type PingResponse struct {
	Status string `json:"Status"`
	TS     string `json:"TS"`
}

// Ping проверяет связь именно с сервисом Content API.
//
// Параметры:
//   - ctx: контекст для отмены
//   - baseURL: базовый URL API (например, "https://content-api.wildberries.ru")
//   - rateLimit: лимит запросов в минуту
//   - burst: burst для rate limiter
//
// Возвращает ответ от API или ошибку. Полезен для диагностики:
// - проверка доступности сервиса
// - проверка валидности API ключа (401 = unauthorized)
// - определение сетевых проблем
func (c *Client) Ping(ctx context.Context, baseURL string, rateLimit int, burst int) (*PingResponse, error) {
	var resp PingResponse

	// Ping возвращает простой JSON без обертки APIResponse[T]
	err := c.Get(ctx, "ping_wb_api", baseURL, rateLimit, burst, "/ping", nil, &resp)
	if err != nil {
		return nil, fmt.Errorf("ping failed: %w", err)
	}

	if resp.Status != "OK" {
		return nil, fmt.Errorf("ping status not OK: %s", resp.Status)
	}

	return &resp, nil
}

// GetRaw выполняет GET запрос и возвращает сырые байты ответа.
//
// Используется для скачивания бинарных данных (ZIP архивы, CSV файлы и т.д.).
// В отличие от Get(), не парсит JSON и не десериализует ответ.
//
// Параметры:
//   - ctx: контекст для отмены
//   - toolID: идентификатор инструмента для rate limiting
//   - baseURL: базовый URL API
//   - rateLimit: лимит запросов в минуту
//   - burst: burst для rate limiter
//   - path: путь запроса (например, "/api/v1/endpoint")
//   - params: query параметры (опционально)
//
// Возвращает сырой []byte тела ответа или ошибку.
func (c *Client) GetRaw(ctx context.Context, toolID string, baseURL string, rateLimit int, burst int, path string, params map[string]string) ([]byte, error) {
	resolvedID := c.resolveToolID(toolID)
	if baseURL == "" {
		return nil, fmt.Errorf("baseURL is required")
	}
	if rateLimit <= 0 {
		return nil, fmt.Errorf("rateLimit must be positive")
	}
	if burst <= 0 {
		return nil, fmt.Errorf("burst must be positive")
	}

	// Build URL
	u, err := url.Parse(baseURL + path)
	if err != nil {
		return nil, fmt.Errorf("invalid url: %w", err)
	}

	// Add query params
	if params != nil {
		q := u.Query()
		for k, v := range params {
			q.Set(k, v)
		}
		u.RawQuery = q.Encode()
	}

	// Get limiter
	limiter := c.getOrCreateLimiter(toolID, rateLimit, burst)
	minInterval := time.Duration(float64(time.Minute) / float64(rateLimit))

	// Retry loop
	var lastErr error
	for i := 0; i < c.retryAttempts; i++ {
		// Rate limiter wait
		if err := limiter.Wait(ctx); err != nil {
			return nil, fmt.Errorf("rate limiter wait: %w", err)
		}

		// Minimum interval since last request
		c.mu.RLock()
		lastRequestTime := c.lastRequestTime[resolvedID]
		c.mu.RUnlock()

		if !lastRequestTime.IsZero() {
			sinceLastReq := time.Since(lastRequestTime)
			if sinceLastReq < minInterval {
				additionalWait := minInterval - sinceLastReq
				time.Sleep(additionalWait)
			}
		}

		// Make HTTP request
		req, err := http.NewRequestWithContext(ctx, "GET", u.String(), nil)
		if err != nil {
			return nil, fmt.Errorf("create request: %w", err)
		}

		// Set headers
		req.Header.Set("Authorization", c.apiKey)
		req.Header.Set("Accept", "application/zip") // For ZIP downloads

		// Execute request
		resp, err := c.httpClient.Do(req)
		if err != nil {
			lastErr = fmt.Errorf("http request: %w", err)
			// Exponential backoff for network errors (5s, 10s, 15s...)
			if i < c.retryAttempts-1 {
				backoff := time.Duration(i+1) * 5 * time.Second
				fmt.Fprintf(os.Stderr, "⚠️  Network error for %s: %v, retrying in %v... (attempt %d/%d)\n",
					toolID, err, backoff.Truncate(time.Second), i+2, c.retryAttempts)
				select {
				case <-ctx.Done():
					return nil, err
				case <-time.After(backoff):
					continue
				}
			}
			continue
		}
		defer resp.Body.Close()

		// Handle rate limiting (429)
		if resp.StatusCode == 429 {
			serverRetrySec := 0 // 0 = подсказки нет (заголовок отсутствует/некорректен)
			if s := resp.Header.Get("X-Ratelimit-Retry"); s != "" {
				if sec, err := strconv.Atoi(s); err == nil && sec > 0 {
					serverRetrySec = sec
				}
			}
			c.adaptiveReduce(toolID, serverRetrySec)
			lastErr = fmt.Errorf("got 429, retrying after %d sec", serverRetrySec)
			continue
		}

		// Check status code
		if resp.StatusCode != http.StatusOK {
			body, _ := io.ReadAll(resp.Body)
			return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, string(body))
		}

		// Recovery after successful request
		c.adaptiveRecoverOK(toolID)

		// Read raw bytes
		data, err := io.ReadAll(resp.Body)
		if err != nil {
			return nil, fmt.Errorf("read response body: %w", err)
		}
		// Update lastRequestTime AFTER response consumed.
		c.mu.Lock()
		c.lastRequestTime[resolvedID] = time.Now()
		c.mu.Unlock()

		return data, nil
	}

	return nil, lastErr
}

// ReportDetailByPeriodPageResult представляет результат одной страницы пагинации.
type ReportDetailByPeriodPageResult struct {
	Rows       []RealizationReportRow // Строки отчета
	HasMore    bool                   // Есть ли еще данные
	LastRrdID  int                    // Последний rrd_id (для следующей страницы)
	StatusCode int                    // HTTP статус код
}

// ReportDetailByPeriodPage получает одну страницу отчета реализации.
//
// Параметры:
//   - ctx: контекст для отмены
//   - baseURL: базовый URL Statistics API
//   - rateLimit: лимит запросов в минуту
//   - burst: burst для rate limiter
//   - dateFrom: начало периода (формат: YYYY-MM-DD)
//   - dateTo: конец периода (формат: YYYY-MM-DD)
//   - rrdid: ID последней записи для пагинации (0 при первом запросе)
//
// Возвращает страницу данных или ошибку. HTTP 204 означает конец пагинации.
func (c *Client) ReportDetailByPeriodPage(
	ctx context.Context,
	baseURL string,
	rateLimit int,
	burst int,
	dateFrom int,
	dateTo int,
	rrdid int,
) (*ReportDetailByPeriodPageResult, error) {
	// Формируем параметры запроса
	// Преобразуем YYYYMMDD в YYYY-MM-DD
	dateFromStr := fmt.Sprintf("%04d-%02d-%02d", dateFrom/10000, (dateFrom%10000)/100, dateFrom%100)
	dateToStr := fmt.Sprintf("%04d-%02d-%02d", dateTo/10000, (dateTo%10000)/100, dateTo%100)

	params := url.Values{}
	params.Set("dateFrom", dateFromStr)
	params.Set("dateTo", dateToStr)
	params.Set("limit", "100000")
	if rrdid > 0 {
		params.Set("rrdid", fmt.Sprintf("%d", rrdid))
	}

	// Выполняем запрос
	var rows []RealizationReportRow

	// Создаем HTTP запрос вручную для обработки 204
	limiter := c.getOrCreateLimiter("report_detail_by_period", rateLimit, burst)
	if err := limiter.Wait(ctx); err != nil {
		return nil, fmt.Errorf("rate limiter wait: %w", err)
	}

	// Additional delay: ensure minimum interval since last actual HTTP request.
	// Token bucket burst allows rapid fire, but API rate limits don't.
	minInterval := time.Duration(float64(time.Minute) / float64(rateLimit))
	c.mu.RLock()
	lastReqTime := c.lastRequestTime["report_detail_by_period"]
	c.mu.RUnlock()
	if !lastReqTime.IsZero() {
		if elapsed := time.Since(lastReqTime); elapsed < minInterval {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(minInterval - elapsed):
			}
		}
	}

	reqURL, err := url.Parse(baseURL + "/api/v5/supplier/reportDetailByPeriod")
	if err != nil {
		return nil, fmt.Errorf("invalid url: %w", err)
	}
	reqURL.RawQuery = params.Encode()

	httpReq, err := http.NewRequestWithContext(ctx, "GET", reqURL.String(), nil)
	if err != nil {
		return nil, err
	}

	httpReq.Header.Set("Authorization", c.apiKey)
	httpReq.Header.Set("Accept", "application/json")

	// DEBUG: логируем URL для отладки
	fmt.Printf("[DEBUG ReportDetailByPeriodPage] Request URL: %s\n", reqURL.String())

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("http request failed: %w", err)
	}
	defer resp.Body.Close()

	// DEBUG: логируем статус ответа
	fmt.Printf("[DEBUG ReportDetailByPeriodPage] Response Status: %d, ContentLength: %d\n", resp.StatusCode, resp.ContentLength)

	// HTTP 204 = конец пагинации
	if resp.StatusCode == http.StatusNoContent {
		c.adaptiveRecoverOK("report_detail_by_period")
		c.mu.Lock()
		c.lastRequestTime["report_detail_by_period"] = time.Now()
		c.mu.Unlock()
		return &ReportDetailByPeriodPageResult{
			Rows:       nil,
			HasMore:    false,
			LastRrdID:  rrdid,
			StatusCode: 204,
		}, nil
	}

	// Читаем тело ответа один раз
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read body: %w", err)
	}

	// DEBUG: логируем размер тела
	fmt.Printf("[DEBUG ReportDetailByPeriodPage] Body size: %d bytes\n", len(body))

	// Handle 429 Too Many Requests — adaptive rate limiting
	if resp.StatusCode == http.StatusTooManyRequests {
		serverRetrySec := 0 // 0 = подсказки нет (заголовок отсутствует/некорректен)
		if s := resp.Header.Get("X-Ratelimit-Retry"); s != "" {
			if sec, err := strconv.Atoi(s); err == nil && sec > 0 {
				serverRetrySec = sec
			}
		}
		waitDur := c.adaptiveReduce("report_detail_by_period", serverRetrySec)
		fmt.Fprintf(os.Stderr, "\u26a0\ufe0f  429 for report_detail_by_period, cooling down %v (server: %ds)\n",
			waitDur.Truncate(time.Second), serverRetrySec)
		if len(body) > 0 {
			fmt.Fprintf(os.Stderr, "    429 body: %s\n", string(body))
		}
		// Wait for cooldown before returning error (so iterator retry has a chance)
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(waitDur):
		}
		return nil, fmt.Errorf("wb api error: status 429, body: %s", string(body))
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("wb api error: status %d, body: %s", resp.StatusCode, string(body))
	}

	// Track successful request for adaptive recovery + timing guardrail
	c.adaptiveRecoverOK("report_detail_by_period")
	c.mu.Lock()
	c.lastRequestTime["report_detail_by_period"] = time.Now()
	c.mu.Unlock()

	// Парсим JSON ответ
	if err := json.Unmarshal(body, &rows); err != nil {
		return nil, fmt.Errorf("unmarshal error: %w", err)
	}

	// Нормализуем даты в RFC3339 формат (API возвращает YYYY-MM-DD)
	// Это нужно для корректной работы GetLastSaleDT() и resume mode
	for i := range rows {
		rows[i].RRDT = normalizeDateTime(rows[i].RRDT)
		rows[i].OrderDT = normalizeDateTime(rows[i].OrderDT)
		rows[i].SaleDT = normalizeDateTime(rows[i].SaleDT)
		if rows[i].CancelDateTime != nil {
			normalized := normalizeDateTime(*rows[i].CancelDateTime)
			rows[i].CancelDateTime = &normalized
		}
	}

	// DEBUG: логируем количество строк
	fmt.Printf("[DEBUG ReportDetailByPeriodPage] Rows parsed: %d\n", len(rows))

	// Определяем последний rrd_id для следующей страницы
	lastRrdID := rrdid
	if len(rows) > 0 {
		lastRrdID = rows[len(rows)-1].RrdID
	}

	return &ReportDetailByPeriodPageResult{
		Rows:       rows,
		HasMore:    len(rows) > 0,
		LastRrdID:  lastRrdID,
		StatusCode: 200,
	}, nil
}

// ReportDetailByPeriodPageWithTime получает одну страницу отчета реализации с поддержкой времени.
//
// Параметры:
//   - ctx: контекст для отмены
//   - baseURL: базовый URL Statistics API
//   - rateLimit: лимит запросов в минуту
//   - burst: burst для rate limiter
//   - dateFrom: начало периода (формат RFC3339: "2026-01-25T12:00:00")
//   - dateTo: конец периода (формат RFC3339: "2026-01-25T23:59:59")
//   - rrdid: ID последней записи для пагинации (0 при первом запросе)
//   - limit: лимит строк на странице (по умолчанию 100000)
//
// Возвращает страницу данных или ошибку. HTTP 204 означает конец пагинации.
func (c *Client) ReportDetailByPeriodPageWithTime(
	ctx context.Context,
	baseURL string,
	rateLimit int,
	burst int,
	dateFrom string,
	dateTo string,
	rrdid int,
	limit int,
) (*ReportDetailByPeriodPageResult, error) {
	// Формируем параметры запроса
	params := url.Values{}
	params.Set("dateFrom", dateFrom)
	params.Set("dateTo", dateTo)
	params.Set("limit", fmt.Sprintf("%d", limit))
	params.Set("period", "daily") // Периодичность: daily для поддержки времени
	if rrdid > 0 {
		params.Set("rrdid", fmt.Sprintf("%d", rrdid))
	}

	// Выполняем запрос
	var rows []RealizationReportRow

	// Создаем HTTP запрос вручную для обработки 204
	limiter := c.getOrCreateLimiter("report_detail_by_period_with_time", rateLimit, burst)
	if err := limiter.Wait(ctx); err != nil {
		return nil, fmt.Errorf("rate limiter wait: %w", err)
	}

	// Additional delay: ensure minimum interval since last actual HTTP request.
	// Token bucket burst allows rapid fire, but API rate limits don't.
	minInterval := time.Duration(float64(time.Minute) / float64(rateLimit))
	c.mu.RLock()
	lastReqTime := c.lastRequestTime["report_detail_by_period_with_time"]
	c.mu.RUnlock()
	if !lastReqTime.IsZero() {
		if elapsed := time.Since(lastReqTime); elapsed < minInterval {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(minInterval - elapsed):
			}
		}
	}

	reqURL, err := url.Parse(baseURL + "/api/v5/supplier/reportDetailByPeriod")
	if err != nil {
		return nil, fmt.Errorf("invalid url: %w", err)
	}
	reqURL.RawQuery = params.Encode()

	// DEBUG: логируем URL для отладки
	fmt.Printf("[DEBUG] Request URL: %s\n", reqURL.String())

	httpReq, err := http.NewRequestWithContext(ctx, "GET", reqURL.String(), nil)
	if err != nil {
		return nil, err
	}

	httpReq.Header.Set("Authorization", c.apiKey)
	httpReq.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("http request failed: %w", err)
	}
	defer resp.Body.Close()

	// HTTP 204 = конец пагинации
	if resp.StatusCode == http.StatusNoContent {
		c.adaptiveRecoverOK("report_detail_by_period_with_time")
		c.mu.Lock()
		c.lastRequestTime["report_detail_by_period_with_time"] = time.Now()
		c.mu.Unlock()
		return &ReportDetailByPeriodPageResult{
			Rows:       nil,
			HasMore:    false,
			LastRrdID:  rrdid,
			StatusCode: 204,
		}, nil
	}

	// Читаем тело ответа один раз
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read body: %w", err)
	}

	// DEBUG: логируем размер тела
	fmt.Printf("[DEBUG ReportDetailByPeriodPage] Body size: %d bytes\n", len(body))

	// Handle 429 Too Many Requests â adaptive rate limiting
	if resp.StatusCode == http.StatusTooManyRequests {
		serverRetrySec := 0 // 0 = подсказки нет (заголовок отсутствует/некорректен)
		if s := resp.Header.Get("X-Ratelimit-Retry"); s != "" {
			if sec, err := strconv.Atoi(s); err == nil && sec > 0 {
				serverRetrySec = sec
			}
		}
		waitDur := c.adaptiveReduce("report_detail_by_period_with_time", serverRetrySec)
		fmt.Fprintf(os.Stderr, "\u26a0\ufe0f  429 for report_detail_by_period_with_time, cooling down %v (server: %ds)\n",
			waitDur.Truncate(time.Second), serverRetrySec)
		if len(body) > 0 {
			fmt.Fprintf(os.Stderr, "    429 body: %s\n", string(body))
		}
		// Wait for cooldown before returning error (so iterator retry has a chance)
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(waitDur):
		}
		return nil, fmt.Errorf("wb api error: status 429, body: %s", string(body))
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("wb api error: status %d, body: %s", resp.StatusCode, string(body))
	}

	// Track successful request for adaptive recovery + timing guardrail
	c.adaptiveRecoverOK("report_detail_by_period_with_time")
	c.mu.Lock()
	c.lastRequestTime["report_detail_by_period_with_time"] = time.Now()
	c.mu.Unlock()

	// Парсим JSON ответ
	if err := json.Unmarshal(body, &rows); err != nil {
		return nil, fmt.Errorf("unmarshal error: %w", err)
	}

	// Нормализуем даты в RFC3339 формат (API возвращает YYYY-MM-DD)
	// Это нужно для корректной работы GetLastSaleDT() и resume mode
	for i := range rows {
		rows[i].RRDT = normalizeDateTime(rows[i].RRDT)
		rows[i].OrderDT = normalizeDateTime(rows[i].OrderDT)
		rows[i].SaleDT = normalizeDateTime(rows[i].SaleDT)
		if rows[i].CancelDateTime != nil {
			normalized := normalizeDateTime(*rows[i].CancelDateTime)
			rows[i].CancelDateTime = &normalized
		}
	}

	// DEBUG: логируем количество строк
	fmt.Printf("[DEBUG ReportDetailByPeriodPage] Rows parsed: %d\n", len(rows))

	// Определяем последний rrd_id для следующей страницы
	lastRrdID := rrdid
	if len(rows) > 0 {
		lastRrdID = rows[len(rows)-1].RrdID
	}

	return &ReportDetailByPeriodPageResult{
		Rows:       rows,
		HasMore:    len(rows) > 0,
		LastRrdID:  lastRrdID,
		StatusCode: 200,
	}, nil
}

// ReportDetailByPeriodIterator - итератор по всем страницам отчета.
// Использует callback для обработки каждой порции данных (stream processing).
//
// Параметры:
//   - ctx: контекст для отмены
//   - baseURL: базовый URL Statistics API
//   - rateLimit: лимит запросов в минуту
//   - burst: burst для rate limiter
//   - dateFrom: начало периода (формат: YYYYMMDD)
//   - dateTo: конец периода (формат: YYYYMMDD)
//   - callback: функция для обработки каждой страницы (возвращает ошибку для прерывания)
//
// Возвращает общее количество обработанных строк или ошибку.
func (c *Client) ReportDetailByPeriodIterator(
	ctx context.Context,
	baseURL string,
	rateLimit int,
	burst int,
	dateFrom int,
	dateTo int,
	callback func([]RealizationReportRow) error,
) (int, error) {
	totalCount := 0
	rrdid := 0

	// Retry settings for transient network errors
	const maxRetries = 3
	const baseBackoff = 5 * time.Second

	for {
		var page *ReportDetailByPeriodPageResult
		var err error

		// Retry loop with exponential backoff
		for attempt := 0; attempt < maxRetries; attempt++ {
			page, err = c.ReportDetailByPeriodPage(ctx, baseURL, rateLimit, burst, dateFrom, dateTo, rrdid)
			if err == nil {
				break // Success
			}

			// Check if error is retryable (timeout, network error)
			isRetryable := isRetryableError(err)
			if !isRetryable || attempt == maxRetries-1 {
				return totalCount, err
			}

			// Calculate backoff: 5s, 10s, 20s
			backoff := baseBackoff * time.Duration(1<<attempt)
			fmt.Printf("  ⚠️  Сетевая ошибка, повтор #%d через %v: %v\n", attempt+1, backoff, err)
			time.Sleep(backoff)
		}

		// Конец пагинации
		if !page.HasMore {
			break
		}

		// Обрабатываем строки через callback (stream processing)
		if err := callback(page.Rows); err != nil {
			return totalCount, err
		}

		totalCount += len(page.Rows)
		rrdid = page.LastRrdID
	}

	return totalCount, nil
}

// ReportDetailByPeriodIteratorWithTime - итератор по всем страницам отчета с поддержкой времени.
// Использует callback для обработки каждой порции данных (stream processing).
//
// Параметры:
//   - ctx: контекст для отмены
//   - baseURL: базовый URL Statistics API
//   - rateLimit: лимит запросов в минуту
//   - burst: burst для rate limiter
//   - dateFrom: начало периода (формат RFC3339: "2026-01-25T00:00:00")
//   - dateTo: конец периода (формат RFC3339: "2026-01-25T12:00:00")
//   - callback: функция для обработки каждой страницы (возвращает ошибку для прерывания)
//
// Возвращает общее количество обработанных строк или ошибку.
//
// Примеры:
//   - Полдень: dateFrom="2025-01-01T00:00:00", dateTo="2025-01-01T12:00:00"
//   - Один час: dateFrom="2025-01-01T10:00:00", dateTo="2025-01-01T11:00:00"
func (c *Client) ReportDetailByPeriodIteratorWithTime(
	ctx context.Context,
	baseURL string,
	rateLimit int,
	burst int,
	dateFrom string,
	dateTo string,
	callback func([]RealizationReportRow) error,
) (int, error) {
	totalCount := 0
	rrdid := 0
	limit := 100000

	// Retry settings for transient network errors
	const maxRetries = 3
	const baseBackoff = 5 * time.Second

	for {
		var page *ReportDetailByPeriodPageResult
		var err error

		// Retry loop with exponential backoff
		for attempt := 0; attempt < maxRetries; attempt++ {
			page, err = c.ReportDetailByPeriodPageWithTime(ctx, baseURL, rateLimit, burst, dateFrom, dateTo, rrdid, limit)
			if err == nil {
				break // Success
			}

			// Check if error is retryable (timeout, network error)
			isRetryable := isRetryableError(err)
			if !isRetryable || attempt == maxRetries-1 {
				return totalCount, err
			}

			// Calculate backoff: 5s, 10s, 20s
			backoff := baseBackoff * time.Duration(1<<attempt)
			fmt.Printf("  ⚠️  Сетевая ошибка, повтор #%d через %v: %v\n", attempt+1, backoff, err)
			time.Sleep(backoff)
		}

		// Конец пагинации
		if !page.HasMore {
			break
		}

		// Обрабатываем строки через callback (stream processing)
		if err := callback(page.Rows); err != nil {
			return totalCount, err
		}

		totalCount += len(page.Rows)
		rrdid = page.LastRrdID
	}

	return totalCount, nil
}

// ============================================================================
// Orders (Statistics API — /api/v1/supplier/orders)
// ============================================================================

// OrdersPageResult представляет результат одной страницы заказов.
type OrdersPageResult struct {
	Orders         []OrdersItem
	HasMore        bool
	LastChangeDate string // для пагинации: dateFrom следующей страницы
	StatusCode     int
}

// OrdersPage получает одну страницу заказов из Statistics API.
//
// Параметры:
//   - ctx: контекст для отмены
//   - baseURL: базовый URL Statistics API
//   - rateLimit: лимит запросов в минуту
//   - burst: burst для rate limiter
//   - dateFrom: начало периода (RFC3339: "2026-01-25T00:00:00")
//   - flag: 0 = все заказы, 1 = только с изменениями (default: 0)
//
// Возвращает страницу данных или ошибку. HTTP 204 или пустой массив = конец пагинации.
func (c *Client) OrdersPage(
	ctx context.Context,
	baseURL string,
	rateLimit int,
	burst int,
	dateFrom string,
	flag int,
) (*OrdersPageResult, error) {
	params := url.Values{}
	params.Set("dateFrom", dateFrom)
	if flag > 0 {
		params.Set("flag", fmt.Sprintf("%d", flag))
	}

	// Rate limiter
	limiter := c.getOrCreateLimiter("wb_orders", rateLimit, burst)
	if err := limiter.Wait(ctx); err != nil {
		return nil, fmt.Errorf("rate limiter wait: %w", err)
	}

	// Additional delay: ensure minimum interval since last actual HTTP request.
	// Token bucket (burst=10) allows rapid fire, but WB Statistics API only
	// tolerates 1 req/min. Without this guard, every page after the first
	// immediately hits 429.
	minInterval := time.Duration(float64(time.Minute) / float64(rateLimit))
	c.mu.RLock()
	lastReqTime := c.lastRequestTime["wb_orders"]
	c.mu.RUnlock()
	if !lastReqTime.IsZero() {
		if elapsed := time.Since(lastReqTime); elapsed < minInterval {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(minInterval - elapsed):
			}
		}
	}

	reqURL, err := url.Parse(baseURL + "/api/v1/supplier/orders")
	if err != nil {
		return nil, fmt.Errorf("invalid url: %w", err)
	}
	reqURL.RawQuery = params.Encode()

	httpReq, err := http.NewRequestWithContext(ctx, "GET", reqURL.String(), nil)
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Authorization", c.apiKey)
	httpReq.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("http request failed: %w", err)
	}
	defer resp.Body.Close()

	// HTTP 204 = конец пагинации
	if resp.StatusCode == http.StatusNoContent {
		c.adaptiveRecoverOK("wb_orders")
		c.mu.Lock()
		c.lastRequestTime["wb_orders"] = time.Now()
		c.mu.Unlock()
		return &OrdersPageResult{
			Orders:     nil,
			HasMore:    false,
			StatusCode: 204,
		}, nil
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read body: %w", err)
	}

	// Handle 429 Too Many Requests — adaptive rate limiting
	if resp.StatusCode == http.StatusTooManyRequests {
		serverRetrySec := 0 // 0 = подсказки нет (заголовок отсутствует/некорректен)
		if s := resp.Header.Get("X-Ratelimit-Retry"); s != "" {
			if sec, err := strconv.Atoi(s); err == nil && sec > 0 {
				serverRetrySec = sec
			}
		}
		waitDur := c.adaptiveReduce("wb_orders", serverRetrySec)
		fmt.Fprintf(os.Stderr, "⚠️  429 for wb_orders, cooling down %v (server: %ds)\n",
			waitDur.Truncate(time.Second), serverRetrySec)
		if len(body) > 0 {
			fmt.Fprintf(os.Stderr, "    429 body: %s\n", string(body))
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(waitDur):
		}
		return nil, fmt.Errorf("wb api error: status 429, body: %s", string(body))
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("wb api error: status %d, body: %s", resp.StatusCode, string(body))
	}

	// Track successful request for adaptive recovery + timing guardrail
	c.adaptiveRecoverOK("wb_orders")
	c.mu.Lock()
	c.lastRequestTime["wb_orders"] = time.Now()
	c.mu.Unlock()

	// Response is direct []OrdersItem (not wrapped in an object)
	var orders []OrdersItem
	if err := json.Unmarshal(body, &orders); err != nil {
		return nil, fmt.Errorf("unmarshal error: %w", err)
	}

	// Empty array = end of pagination
	if len(orders) == 0 {
		return &OrdersPageResult{
			Orders:     nil,
			HasMore:    false,
			StatusCode: 200,
		}, nil
	}

	// Extract lastChangeDate from last row for next page
	lastChangeDate := orders[len(orders)-1].LastChangeDate

	return &OrdersPageResult{
		Orders:         orders,
		HasMore:        true,
		LastChangeDate: lastChangeDate,
		StatusCode:     200,
	}, nil
}

// OrdersIterator итерирует по всем страницам заказов.
// Использует callback для обработки каждой порции данных (stream processing).
//
// Параметры:
//   - ctx: контекст для отмены
//   - baseURL: базовый URL Statistics API
//   - rateLimit: лимит запросов в минуту
//   - burst: burst для rate limiter
//   - dateFrom: начало периода (RFC3339: "2026-01-25T00:00:00")
//   - callback: функция для обработки каждой страницы (возвращает ошибку для прерывания)
//
// Возвращает общее количество обработанных заказов или ошибку.
func (c *Client) OrdersIterator(
	ctx context.Context,
	baseURL string,
	rateLimit int,
	burst int,
	dateFrom string,
	callback func([]OrdersItem) error,
) (int, error) {
	totalCount := 0

	// Retry settings for transient network errors
	const maxRetries = 3
	const baseBackoff = 5 * time.Second

	for {
		var page *OrdersPageResult
		var err error

		// Retry loop with exponential backoff
		for attempt := 0; attempt < maxRetries; attempt++ {
			page, err = c.OrdersPage(ctx, baseURL, rateLimit, burst, dateFrom, 0)
			if err == nil {
				break // Success
			}

			isRetryable := isRetryableError(err)
			if !isRetryable || attempt == maxRetries-1 {
				return totalCount, err
			}

			backoff := baseBackoff * time.Duration(1<<attempt)
			fmt.Printf("  ⚠️  Сетевая ошибка, повтор #%d через %v: %v\n", attempt+1, backoff, err)
			time.Sleep(backoff)
		}

		// End of pagination
		if !page.HasMore {
			break
		}

		// Process rows through callback
		if err := callback(page.Orders); err != nil {
			return totalCount, err
		}

		totalCount += len(page.Orders)
		dateFrom = page.LastChangeDate
	}

	return totalCount, nil
}

// SalesPageResult представляет результат одной страницы оперативных продаж.
type SalesPageResult struct {
	Sales          []SalesItem
	HasMore        bool
	LastChangeDate string // для пагинации: dateFrom следующей страницы
	StatusCode     int
}

// SalesPage получает одну страницу оперативных продаж из Statistics API.
//
// Параметры:
//   - ctx: контекст для отмены
//   - baseURL: базовый URL Statistics API
//   - rateLimit: лимит запросов в минуту
//   - burst: burst для rate limiter
//   - dateFrom: начало периода (RFC3339: "2026-01-25T00:00:00")
//
// Возвращает страницу данных или ошибку. Пустой массив = конец пагинации.
func (c *Client) SalesPage(
	ctx context.Context,
	baseURL string,
	rateLimit int,
	burst int,
	dateFrom string,
) (*SalesPageResult, error) {
	params := url.Values{}
	params.Set("dateFrom", dateFrom)

	// Rate limiter
	limiter := c.getOrCreateLimiter("wb_opsales", rateLimit, burst)
	if err := limiter.Wait(ctx); err != nil {
		return nil, fmt.Errorf("rate limiter wait: %w", err)
	}

	// Additional delay: ensure minimum interval since last actual HTTP request.
	// Token bucket (burst=10) allows rapid fire, but WB Statistics API only
	// tolerates 1 req/min. Without this guard, every page after the first
	// immediately hits 429.
	minInterval := time.Duration(float64(time.Minute) / float64(rateLimit))
	c.mu.RLock()
	lastReqTime := c.lastRequestTime["wb_opsales"]
	c.mu.RUnlock()
	if !lastReqTime.IsZero() {
		if elapsed := time.Since(lastReqTime); elapsed < minInterval {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(minInterval - elapsed):
			}
		}
	}

	reqURL, err := url.Parse(baseURL + "/api/v1/supplier/sales")
	if err != nil {
		return nil, fmt.Errorf("invalid url: %w", err)
	}
	reqURL.RawQuery = params.Encode()

	httpReq, err := http.NewRequestWithContext(ctx, "GET", reqURL.String(), nil)
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Authorization", c.apiKey)
	httpReq.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("http request failed: %w", err)
	}
	defer resp.Body.Close()

	// HTTP 204 = конец пагинации
	if resp.StatusCode == http.StatusNoContent {
		c.adaptiveRecoverOK("wb_opsales")
		c.mu.Lock()
		c.lastRequestTime["wb_opsales"] = time.Now()
		c.mu.Unlock()
		return &SalesPageResult{
			Sales:      nil,
			HasMore:    false,
			StatusCode: 204,
		}, nil
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read body: %w", err)
	}

	// Handle 429 Too Many Requests — adaptive rate limiting
	if resp.StatusCode == http.StatusTooManyRequests {
		serverRetrySec := 0 // 0 = подсказки нет (заголовок отсутствует/некорректен)
		if s := resp.Header.Get("X-Ratelimit-Retry"); s != "" {
			if sec, err := strconv.Atoi(s); err == nil && sec > 0 {
				serverRetrySec = sec
			}
		}
		waitDur := c.adaptiveReduce("wb_opsales", serverRetrySec)
		fmt.Fprintf(os.Stderr, "⚠️  429 for wb_opsales, cooling down %v (server: %ds)\n",
			waitDur.Truncate(time.Second), serverRetrySec)
		if len(body) > 0 {
			fmt.Fprintf(os.Stderr, "    429 body: %s\n", string(body))
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(waitDur):
		}
		return nil, fmt.Errorf("wb api error: status 429, body: %s", string(body))
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("wb api error: status %d, body: %s", resp.StatusCode, string(body))
	}

	// Track successful request for adaptive recovery + timing guardrail
	c.adaptiveRecoverOK("wb_opsales")
	c.mu.Lock()
	c.lastRequestTime["wb_opsales"] = time.Now()
	c.mu.Unlock()

	// Response is direct []SalesItem (not wrapped in an object)
	var sales []SalesItem
	if err := json.Unmarshal(body, &sales); err != nil {
		return nil, fmt.Errorf("unmarshal error: %w", err)
	}

	// Empty array = end of pagination
	if len(sales) == 0 {
		return &SalesPageResult{
			Sales:      nil,
			HasMore:    false,
			StatusCode: 200,
		}, nil
	}

	// Extract lastChangeDate from last row for next page
	lastChangeDate := sales[len(sales)-1].LastChangeDate

	return &SalesPageResult{
		Sales:          sales,
		HasMore:        true,
		LastChangeDate: lastChangeDate,
		StatusCode:     200,
	}, nil
}

// SalesIterator итерирует по всем страницам оперативных продаж.
// Использует callback для обработки каждой порции данных (stream processing).
//
// Параметры:
//   - ctx: контекст для отмены
//   - baseURL: базовый URL Statistics API
//   - rateLimit: лимит запросов в минуту
//   - burst: burst для rate limiter
//   - dateFrom: начало периода (RFC3339: "2026-01-25T00:00:00")
//   - callback: функция для обработки каждой страницы (возвращает ошибку для прерывания)
//
// Возвращает общее количество обработанных продаж или ошибку.
func (c *Client) SalesIterator(
	ctx context.Context,
	baseURL string,
	rateLimit int,
	burst int,
	dateFrom string,
	callback func([]SalesItem) error,
) (int, error) {
	totalCount := 0

	// Retry settings for transient network errors
	const maxRetries = 3
	const baseBackoff = 5 * time.Second

	for {
		var page *SalesPageResult
		var err error

		// Retry loop with exponential backoff
		for attempt := 0; attempt < maxRetries; attempt++ {
			page, err = c.SalesPage(ctx, baseURL, rateLimit, burst, dateFrom)
			if err == nil {
				break // Success
			}

			isRetryable := isRetryableError(err)
			if !isRetryable || attempt == maxRetries-1 {
				return totalCount, err
			}

			backoff := baseBackoff * time.Duration(1<<attempt)
			fmt.Printf("  ⚠️  Сетевая ошибка, повтор #%d через %v: %v\n", attempt+1, backoff, err)
			time.Sleep(backoff)
		}

		// End of pagination
		if !page.HasMore {
			break
		}

		// Process rows through callback
		if err := callback(page.Sales); err != nil {
			return totalCount, err
		}

		totalCount += len(page.Sales)
		dateFrom = page.LastChangeDate
	}

	return totalCount, nil
}

// ============================================================================
// Product Prices (Discounts-Prices API)
// ============================================================================

const pricesBaseURL = "https://discounts-prices-api.wildberries.ru"

// GetPrices fetches one page of products with prices from WB Discounts-Prices API.
// GET /api/v2/list/goods/filter with offset-based pagination.
// Max 1000 products per page. Rate limit: 10 req/6sec, burst 5.
// Returns parsed products, count fetched, and error.
func (c *Client) GetPrices(ctx context.Context, limit, offset, rateLimit, burst int) ([]ProductPrice, int, error) {
	params := url.Values{}
	params.Set("limit", fmt.Sprintf("%d", limit))
	params.Set("offset", fmt.Sprintf("%d", offset))

	var resp PricesResponse
	err := c.Get(ctx, "get_prices", pricesBaseURL, rateLimit, burst, "/api/v2/list/goods/filter", params, &resp)
	if err != nil {
		return nil, 0, fmt.Errorf("get prices: %w", err)
	}

	if resp.Error {
		return nil, 0, fmt.Errorf("prices API error: %s", resp.ErrorText)
	}

	// Flatten response: extract price from sizes[0] (all sizes have same price)
	prices := make([]ProductPrice, 0, len(resp.Data.ListGoods))
	for _, item := range resp.Data.ListGoods {
		p := ProductPrice{
			NmID:              item.NmID,
			VendorCode:        item.VendorCode,
			Discount:          item.Discount,
			ClubDiscount:      item.ClubDiscount,
			Currency:          item.CurrencyIsoCode4217,
			EditableSizePrice: item.EditableSizePrice,
		}

		if len(item.Sizes) > 0 {
			p.Price = item.Sizes[0].Price
			p.DiscountedPrice = item.Sizes[0].DiscountedPrice
			p.ClubDiscountedPrice = item.Sizes[0].ClubDiscountedPrice
		}

		prices = append(prices, p)
	}

	return prices, len(prices), nil
}

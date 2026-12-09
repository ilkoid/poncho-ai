package mpstats

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"
)

// ErrQuotaExhausted — дневная квота MPStats исчерпана (429 с Retry-After
// порядка часов). Прогон должен честно завершиться exit 1, ретраи не жечь.
var ErrQuotaExhausted = errors.New("mpstats: дневная квота исчерпана (Retry-After слишком велик)")

// Client — тонкий HTTP-клиент MPStats REST (прецедент: ФСА-клиент
// validate-certificates). Секрет только из env, в argv/логи не попадает.
//
// Схема ретраев — канон rate-limit-retry-scheme: 429 → сон
// Retry-After + ε; 5xx/сеть → линейный бэкофф; 4xx (кроме 429) — фатальны
// без ретрая. Мягкий темп: не чаще одного запроса в minInterval.
type Client struct {
	hc              *http.Client
	token           string
	baseURL         string
	attempts        int
	epsilon         time.Duration
	quotaAbortAfter time.Duration

	mu          sync.Mutex
	lastRequest time.Time
	minInterval time.Duration
}

// ClientOptions — параметры Client (из config.MpStatsConfig).
type ClientOptions struct {
	Token      string
	BaseURL    string
	Timeout    time.Duration
	Attempts   int           // default 10
	Epsilon    time.Duration // default 110мс
	RatePerMin int           // default 30
	QuotaAbort time.Duration // Retry-After выше → ErrQuotaExhausted; default 30м
}

// NewClient создаёт клиент MPStats.
func NewClient(opts ClientOptions) *Client {
	if opts.Timeout <= 0 {
		opts.Timeout = 60 * time.Second
	}
	if opts.Attempts <= 0 {
		opts.Attempts = 10
	}
	if opts.Epsilon <= 0 {
		opts.Epsilon = 110 * time.Millisecond
	}
	if opts.RatePerMin <= 0 {
		opts.RatePerMin = 30
	}
	if opts.QuotaAbort <= 0 {
		opts.QuotaAbort = 30 * time.Minute
	}
	return &Client{
		hc:              &http.Client{Timeout: opts.Timeout},
		token:           opts.Token,
		baseURL:         opts.BaseURL,
		attempts:        opts.Attempts,
		epsilon:         opts.Epsilon,
		quotaAbortAfter: opts.QuotaAbort,
		minInterval:     time.Minute / time.Duration(opts.RatePerMin),
	}
}

// PostJSON — публичная обёртка над postJSON для внешних доменов на том же
// клиенте (Ozon-ветка MPStats, pkg/mpstatsozon: тот же хост/токен/ретраи,
// другой base_url). Поведение 1:1 с приватным postJSON.
func (c *Client) PostJSON(ctx context.Context, path string, query url.Values, body any, out any) error {
	return c.postJSON(ctx, path, query, body, out)
}

// GetJSON — публичная обёртка над getJSON (см. PostJSON).
func (c *Client) GetJSON(ctx context.Context, path string, query url.Values, out any) error {
	return c.getJSON(ctx, path, query, out)
}

// postJSON выполняет POST к пути API: простые параметры в query,
// AG-Grid-обвязка (startRow/endRow/sortModel) — в JSON-body
// (официальная дока body-parameters; живые пробы 04.12 подтвердили оба канала).
func (c *Client) postJSON(ctx context.Context, path string, query url.Values, body any, out any) error {
	return c.doJSON(ctx, http.MethodPost, path, query, body, out)
}

// getJSON выполняет GET к пути API (фаза D1: /keywords/frequency — GET-ручка,
// d1/d2 не принимает, body нет). Ретраи/лимиты/ErrQuotaExhausted — те же, что
// у postJSON (общее ядро doJSON; план P5 §1).
func (c *Client) getJSON(ctx context.Context, path string, query url.Values, out any) error {
	return c.doJSON(ctx, http.MethodGet, path, query, nil, out)
}

// doJSON — общее ядро POST/GET: мягкий темп, ретраи 429 (Retry-After + ε) и
// 5xx/сети, фатальные 4xx, ErrQuotaExhausted при длинном Retry-After.
func (c *Client) doJSON(ctx context.Context, method, path string, query url.Values, body any, out any) error {
	// мягкий темп: метка последнего запроса обновляется ПОСЛЕ ожидания,
	// иначе пауза накладывается на время предыдущей записи, а не вылёта.
	c.mu.Lock()
	wait := c.minInterval - time.Since(c.lastRequest)
	c.mu.Unlock()
	if wait > 0 {
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	c.mu.Lock()
	c.lastRequest = time.Now()
	c.mu.Unlock()

	u := c.baseURL + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}

	var reqBody io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("marshal body: %w", err)
		}
		reqBody = bytes.NewReader(b)
	}

	var lastErr error
	for attempt := 1; attempt <= c.attempts; attempt++ {
		if attempt > 1 {
			if reqBody != nil {
				if s, ok := reqBody.(*bytes.Reader); ok {
					s.Seek(0, io.SeekStart)
				}
			}
		}
		if err := ctx.Err(); err != nil {
			return err
		}

		req, err := http.NewRequestWithContext(ctx, method, u, reqBody)
		if err != nil {
			return fmt.Errorf("build request: %w", err)
		}
		req.Header.Set("X-Mpstats-TOKEN", c.token)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}

		resp, err := c.hc.Do(req)
		if err != nil {
			lastErr = fmt.Errorf("request: %w", err)
			if !sleepBackoff(ctx, time.Duration(attempt)*time.Second) {
				return ctx.Err()
			}
			continue
		}

		switch {
		case resp.StatusCode == http.StatusOK:
			b, err := io.ReadAll(resp.Body)
			resp.Body.Close()
			if err != nil {
				return fmt.Errorf("read body: %w", err)
			}
			if out == nil {
				return nil
			}
			if err := json.Unmarshal(b, out); err != nil {
				return fmt.Errorf("parse JSON: %w", err)
			}
			return nil

		case resp.StatusCode == http.StatusTooManyRequests:
			ra := parseRetryAfter(resp.Header.Get("Retry-After"))
			resp.Body.Close()
			if ra >= c.quotaAbortAfter {
				return fmt.Errorf("%w: Retry-After=%s", ErrQuotaExhausted, ra)
			}
			lastErr = fmt.Errorf("429 rate limit, Retry-After=%s", ra)
			if !sleepBackoff(ctx, ra+c.epsilon) {
				return ctx.Err()
			}

		case resp.StatusCode >= 500:
			b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
			resp.Body.Close()
			lastErr = fmt.Errorf("mpstats %d: %s", resp.StatusCode, bytes.TrimSpace(b))
			if !sleepBackoff(ctx, time.Duration(attempt)*time.Second) {
				return ctx.Err()
			}

		default: // 4xx — фатально, ретрай не имеет смысла
			b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
			resp.Body.Close()
			return fmt.Errorf("mpstats %d: %s", resp.StatusCode, bytes.TrimSpace(b))
		}
	}
	return fmt.Errorf("после %d попыток: %w", c.attempts, lastErr)
}

// parseRetryAfter парсит заголовок Retry-After (секунды; формат даты не
// встречается у MPStats — квота дневная, подсказка в секундах).
func parseRetryAfter(v string) time.Duration {
	if v == "" {
		return 0
	}
	if sec, err := strconv.Atoi(v); err == nil && sec >= 0 {
		return time.Duration(sec) * time.Second
	}
	return 0
}

// sleepBackoff ждёт d с учётом отмены контекста; false — контекст отменён.
func sleepBackoff(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		d = time.Millisecond // ε=0 не должен превращаться в жёсткий цикл
	}
	select {
	case <-time.After(d):
		return true
	case <-ctx.Done():
		return false
	}
}

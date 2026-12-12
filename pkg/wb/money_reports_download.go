// Package wb — потоковое скачивание больших отчётов.
package wb

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"time"
)

// GetRawStream выполняет GET и возвращает тело ответа как поток (io.ReadCloser)
// без чтения и без JSON-декодирования. Рассчитан на гигантские отчёты
// (paid_storage: ~1.3 ГБ за 8 дней), которые нельзя держать в памяти.
//
// Поведение повторяет doRequest по 429/X-Ratelimit-Retry, 5xx и сетевым
// ошибкам, но тело успешного ответа НЕ читается: вызывающий обязан закрыть
// ReadCloser. HTTP 204 → errNoContent (проверять wb.IsNoContent), тело уже
// закрыто.
//
// Важно: lastRequestTime фиксируется в момент получения заголовков, а не
// после исчерпания тела. Для последовательного загрузчика это эквивалентно
// (следующий запрос того же ведра будет не раньше, чем через минуту), но
// при конкурентном чтении двух потоков одного toolID пейсинг считается от
// старта первого.
func (c *Client) GetRawStream(
	ctx context.Context,
	toolID string,
	baseURL string,
	rateLimit int,
	burst int,
	path string,
	params url.Values,
) (io.ReadCloser, error) {
	if baseURL == "" {
		return nil, fmt.Errorf("baseURL is required")
	}
	if rateLimit <= 0 {
		return nil, fmt.Errorf("rateLimit must be positive")
	}
	if burst <= 0 {
		return nil, fmt.Errorf("burst must be positive")
	}

	u, err := url.Parse(baseURL + path)
	if err != nil {
		return nil, fmt.Errorf("invalid url: %w", err)
	}
	if params != nil {
		u.RawQuery = params.Encode()
	}

	resolvedID := c.resolveToolID(toolID)
	limiter := c.getOrCreateLimiter(toolID, rateLimit, burst)

	// Jitter — как в GetStream: не синхронизироваться с фиксированными окнами
	// серверного лимитера.
	minInterval := time.Duration(float64(time.Minute) / float64(rateLimit))
	jitterRange := minInterval / 2

	var lastErr error
	hintDriven := c.takeStormSkip(resolvedID)

	for i := 0; i < c.retryAttempts; i++ {
		if hintDriven {
			hintDriven = false
		} else {
			if err := limiter.Wait(ctx); err != nil {
				return nil, fmt.Errorf("rate limiter wait: %w", err)
			}

			c.mu.RLock()
			lastRequestTime := c.lastRequestTime[resolvedID]
			c.mu.RUnlock()

			if !lastRequestTime.IsZero() {
				sinceLastReq := time.Since(lastRequestTime)
				effectiveInterval := minInterval
				if jitterRange > 0 {
					effectiveInterval += time.Duration(rand.Int64N(int64(jitterRange)))
				}
				if sinceLastReq < effectiveInterval {
					select {
					case <-time.After(effectiveInterval - sinceLastReq):
					case <-ctx.Done():
						return nil, ctx.Err()
					}
				}
			}
		}

		httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
		if err != nil {
			return nil, err
		}
		httpReq.Header.Set("Authorization", c.authKey(""))
		httpReq.Header.Set("Content-Type", "application/json")
		httpReq.Header.Set("Accept", "application/json")

		resp, err := c.httpClient.Do(httpReq)
		if err != nil {
			lastErr = err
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

		if resp.StatusCode == http.StatusTooManyRequests {
			body, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()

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

			serverRetrySec := 0
			if s := resp.Header.Get("X-Ratelimit-Retry"); s != "" {
				if sec, aerr := strconv.Atoi(s); aerr == nil && sec > 0 {
					serverRetrySec = sec
				}
			}
			waitDur := c.adaptiveReduce(toolID, serverRetrySec)
			lastErr = fmt.Errorf("429 rate limited: %s", err429.Detail)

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
				return nil, ctx.Err()
			case <-time.After(waitDur):
				hintDriven = serverRetrySec > 0
				c.setStormSkip(resolvedID, serverRetrySec > 0)
				continue
			}
		}

		// 204 No Content = нет данных (не ошибка); тело пустое.
		if resp.StatusCode == http.StatusNoContent {
			_ = resp.Body.Close()
			c.adaptiveRecoverOK(toolID)
			c.mu.Lock()
			c.lastRequestTime[resolvedID] = time.Now()
			c.mu.Unlock()
			return nil, errNoContent
		}

		if resp.StatusCode != http.StatusOK {
			body, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			isTransient5xx := resp.StatusCode >= 500 && resp.StatusCode < 600
			if isTransient5xx && i < c.retryAttempts-1 {
				lastErr = fmt.Errorf("wb api error: status %d, body: %s", resp.StatusCode, string(body))
				backoff := transientBackoff(minInterval)
				fmt.Fprintf(os.Stderr, "⚠️  Transient 5xx (%d) for %s, retrying in %v... (attempt %d/%d)\n",
					resp.StatusCode, toolID, backoff.Truncate(time.Second), i+2, c.retryAttempts)
				select {
				case <-ctx.Done():
					return nil, ctx.Err()
				case <-time.After(backoff):
					continue
				}
			}
			return nil, fmt.Errorf("wb api error: status %d, body: %s", resp.StatusCode, string(body))
		}

		c.adaptiveRecoverOK(toolID)
		c.mu.Lock()
		c.lastRequestTime[resolvedID] = time.Now()
		c.mu.Unlock()
		return resp.Body, nil
	}

	if lastErr != nil {
		return nil, fmt.Errorf("max retries exceeded: %w", lastErr)
	}
	return nil, fmt.Errorf("max retries exceeded")
}

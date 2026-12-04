// Package config — блок mpstats для v2-загрузчика рыночного бенчмарка предмета
// WB (download-mpstats-wb-subject-v2).
//
// MPStats — внешний рыночный источник (вся ниша WB, не только наши SKU);
// канал REST, авторизация заголовком X-Mpstats-TOKEN из env (MPSTATS_TOKEN,
// см. .env; один токен на REST и MCP). Квоты: 30к/день всего, из них
// wb_external 10к; наш периметр ≈ 530 запросов/день.
package config

// MpStatsConfig настраивает доступ к внешней аналитике MPStats.io
// и параметры ежедневного среза предметов.
//
// YAML example:
//
//	mpstats:
//	  token_env: "MPSTATS_TOKEN"
//	  base_url: "https://mpstats.io/api/analytics/v1/wb"
//	  timeout_seconds: 60
//	  retry_attempts: 10        # 429/5xx/сеть: Retry-After + ε (канон rate-limit-retry-scheme)
//	  retry_epsilon_ms: 110
//	  rate_limit_per_min: 30    # мягкий темп (530 запросов ≈ 18 мин)
//	  quota_retry_abort_sec: 1800 # Retry-After выше — квота исчерпана, честный exit 1
//	  window_days: 28           # окно среза = [d2−27, d2], сопоставимо с MA-28
//	  top_items: 500            # топ товаров предмета (потолок окна AG-Grid)
//	  top_keywords: 1000        # топ фраз предмета по count (потолок 5000 = кап ручки)
//	  subject_ttl_days: 7       # справочник предметов перекачивать раз в неделю
//	  subject_overrides:        # наш subject_name → id предмета MPStats (решение коллизий)
//	    "Футболки": 247
type MpStatsConfig struct {
	// TokenEnv имена env-переменную с токеном MPStats (секрет только в .env).
	TokenEnv string `yaml:"token_env"`

	// BaseURL — сервер внешней аналитики WB (значение servers из OpenAPI-спеки).
	BaseURL string `yaml:"base_url"`

	// TimeoutSeconds — таймаут одного HTTP-запроса.
	TimeoutSeconds int `yaml:"timeout_seconds"`

	// RetryAttempts — максимум попыток одного запроса (429/5xx/сеть).
	RetryAttempts int `yaml:"retry_attempts"`

	// RetryEpsilonMs — добавка к подсказке Retry-After (канон ε=110мс).
	RetryEpsilonMs int `yaml:"retry_epsilon_ms"`

	// RateLimitPerMin — мягкий темп запросов в минуту.
	RateLimitPerMin int `yaml:"rate_limit_per_min"`

	// QuotaRetryAbortSec — порог Retry-After (секунды): подсказка выше означает
	// исчерпание дневной квоты — ретраи не жечь, вернуть ErrQuotaExhausted.
	QuotaRetryAbortSec int `yaml:"quota_retry_abort_sec"`

	// WindowDays — окно среза by_date и items: [d2−(WindowDays−1), d2], d2=вчера.
	WindowDays int `yaml:"window_days"`

	// TopItems — сколько топ-товаров предмета выгружать (потолок 500).
	TopItems int `yaml:"top_items"`

	// TopKeywords — сколько топ-фраз предмета сохранять по count desc.
	// Ручка /subject/keywords отдаёт кап 5000 запросов (порядок не частотный —
	// топ выбирается локально после скачивания); топ-1000 ≈ 87–89% Σcount
	// ниши (пробы/аудит kb/47). Default 1000; потолок 5000 (кап ручки, НЕ
	// PageSizeMax — это другое ограничение).
	TopKeywords int `yaml:"top_keywords"`

	// SubjectTTLDays — частота перекачки справочника предметов.
	SubjectTTLDays int `yaml:"subject_ttl_days"`

	// SubjectOverrides решает коллизии матчинга «наш subject_name → id MPStats»
	// (одно базовое имя в разных категориях MPStats).
	SubjectOverrides map[string]int64 `yaml:"subject_overrides"`
}

// GetDefaults применяет дефолты к нулевым полям.
func (c MpStatsConfig) GetDefaults() MpStatsConfig {
	r := c
	if r.TokenEnv == "" {
		r.TokenEnv = "MPSTATS_TOKEN"
	}
	if r.BaseURL == "" {
		r.BaseURL = "https://mpstats.io/api/analytics/v1/wb"
	}
	if r.TimeoutSeconds <= 0 {
		r.TimeoutSeconds = 60
	}
	if r.RetryAttempts <= 0 {
		r.RetryAttempts = 10
	}
	if r.RetryEpsilonMs <= 0 {
		r.RetryEpsilonMs = 110
	}
	if r.RateLimitPerMin <= 0 {
		r.RateLimitPerMin = 30
	}
	if r.QuotaRetryAbortSec <= 0 {
		r.QuotaRetryAbortSec = 1800 // 30 мин: длиннее — значит дневная квота
	}
	if r.WindowDays <= 0 {
		r.WindowDays = 28
	}
	if r.TopItems <= 0 || r.TopItems > 500 {
		r.TopItems = 500
	}
	if r.TopKeywords <= 0 {
		r.TopKeywords = 1000
	}
	// Потолок 5000 — кап ручки /subject/keywords (не PageSizeMax=500!).
	if r.TopKeywords > 5000 {
		r.TopKeywords = 5000
	}
	if r.SubjectTTLDays <= 0 {
		r.SubjectTTLDays = 7
	}
	return r
}

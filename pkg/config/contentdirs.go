package config

// ContentDirsConfig — конфигурация загрузчика справочников значений WB Content
// API (download-wb-content-dirs-v2). PG-only: storage-блок — V2StorageConfig.
//
// Секрета здесь нет: токен категории «Контент» резолвится по имени env-переменной
// APIKeyEnv (прецедент content_dict.api_key_env).
type ContentDirsConfig struct {
	// APIKeyEnv — имя env-переменной с токеном категории «Контент» (секрет
	// только в .env; default WB_API_CONTENT_KEY).
	APIKeyEnv string `yaml:"api_key_env"`

	// Only — список справочников прогона (пусто = все 9): colors, kinds,
	// countries, seasons, vat, tnved_all, okpd_all, tnved_subjects, okpd_subjects.
	Only []string `yaml:"only"`

	// SubjectIDs — статический список предметов для subject-ручек. Пусто →
	// список читается из wb_content_subjects (download-wb-content-dict-v2).
	SubjectIDs []int64 `yaml:"subject_ids"`

	// RateLimits — лимиты ручек; все 9 делят ОДНО ведро Контента 100 req/min
	// через ShareRateLimit (4 ключа на ведро).
	RateLimits ContentDirsRateLimits `yaml:"rate_limits"`
}

// ContentDirsRateLimits — лимиты ведра категории «Контент».
//
// Все девять ручек (colors/kinds/countries/seasons/vat/tnved/tnved_all/okpd/
// okpd_all) делят общее ведро: 100 req/min, интервал 600 мс, всплеск 5
// (docs/wb_api_swagger/02-items.yaml — блок «Лимит запросов» каждой ручки).
// Два уровня:
//   - desired (content_*): желаемый rate (adaptive limiter обработает 429);
//   - api (content_api_*): swagger-полка (recovery floor после 429).
type ContentDirsRateLimits struct {
	Content         int `yaml:"content_rate"`      // desired rate (default 100)
	ContentBurst    int `yaml:"content_burst"`     // desired burst (default 5)
	ContentAPI      int `yaml:"content_api"`       // swagger rate (default 100)
	ContentAPIBurst int `yaml:"content_api_burst"` // swagger burst (default 5)
}

// GetDefaults возвращает дефолтные значения незаполненных полей.
func (c ContentDirsConfig) GetDefaults() ContentDirsConfig {
	result := c
	if result.APIKeyEnv == "" {
		result.APIKeyEnv = "WB_API_CONTENT_KEY"
	}
	result.RateLimits = result.RateLimits.GetDefaults()
	return result
}

// GetDefaults возвращает дефолты лимитов.
// Каскадные дефолты: api → desired, api_burst → desired_burst.
func (r ContentDirsRateLimits) GetDefaults() ContentDirsRateLimits {
	result := r

	if result.ContentAPI == 0 {
		result.ContentAPI = 100
	}
	if result.Content == 0 {
		result.Content = result.ContentAPI
	}
	if result.ContentAPIBurst == 0 {
		result.ContentAPIBurst = 5
	}
	if result.ContentBurst == 0 {
		result.ContentBurst = result.ContentAPIBurst
	}

	return result
}

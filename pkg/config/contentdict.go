package config

// ContentDictConfig — конфигурация загрузчика справочника WB Content API
// (download-wb-content-dict-v2). PG-only: storage-блок — V2StorageConfig.
//
// YAML-ключи — snake_case (канон v2-загрузчиков). Секрета здесь нет: токен
// категории «Контент» резолвится по имени env-переменной APIKeyEnv
// (прецедент cards.api_key_env).
type ContentDictConfig struct {
	// APIKeyEnv — имя env-переменной с токеном категории «Контент»
	// (секрет только в .env; default WB_API_CONTENT_KEY).
	APIKeyEnv string `yaml:"api_key_env"`

	// ParentIDs — категории частичного прогона. Пусто при пустом SubjectIDs →
	// полный прогон. Несовместим с непустым SubjectIDs (ошибка на старте Run).
	ParentIDs []int64 `yaml:"parent_ids"`

	// SubjectIDs — добор характеристик предметов. Несовместим с непустым
	// ParentIDs: категории и добор — два раздельных прогона.
	SubjectIDs []int64 `yaml:"subject_ids"`

	// AdaptiveProbeAfter — OK-запросов на swagger-полке до пробы desired rate
	// (default 10).
	AdaptiveProbeAfter int `yaml:"adaptive_probe_after"`

	// MaxBackoffSeconds — кап экспоненциального backoff (default 60).
	MaxBackoffSeconds int `yaml:"max_backoff_seconds"`

	// AllowEmptyCharcs — пустой ответ характеристик предмета не ошибка
	// (после 3 попыток): лог + счётчик. В полном прогоне снимает гейт charcs;
	// в частичном (subjects непусты, charcs пусты) требует AllowShrink.
	AllowEmptyCharcs bool `yaml:"allow_empty_charcs"`

	// AllowEmptySubjects — пустой список предметов категории не ошибка:
	// в полном прогоне снимает ОБА гейта (subjects и charcs), в частичном
	// категория исключается из scope (старые строки остаются).
	AllowEmptySubjects bool `yaml:"allow_empty_subjects"`

	// AllowShrink — разрешить сжатие scope частичного прогона (короткая
	// страница/легитимная чистка). Полному прогону не нужен — там HWM.
	AllowShrink bool `yaml:"allow_shrink"`

	// RateLimits — лимиты трёх ручек; все три делят ОДНО ведро Контента
	// 100 req/min через ShareRateLimit (4 ключа на ручку).
	RateLimits ContentDictRateLimits `yaml:"rate_limits"`
}

// ContentDictRateLimits — лимиты ручек справочника.
//
// Ручки parent/all, object/all, charcs/{id} делят общее ведро категории
// «Контент»: 100 req/min, интервал 600 мс, всплеск 5 (02-items.yaml:246-251,
// :367, :509). Два уровня:
//   - desired: желаемый rate (adaptive limiter обработает 429);
//   - api: swagger-полка (recovery floor после 429).
type ContentDictRateLimits struct {
	ParentCategories         int `yaml:"parent_categories"`           // desired rate (default 100)
	ParentCategoriesBurst    int `yaml:"parent_categories_burst"`     // desired burst (default 5)
	ParentCategoriesApi      int `yaml:"parent_categories_api"`       // swagger rate (default 100)
	ParentCategoriesApiBurst int `yaml:"parent_categories_api_burst"` // swagger burst (default 5)

	Subjects         int `yaml:"subjects"`           // desired rate (default 100)
	SubjectsBurst    int `yaml:"subjects_burst"`     // desired burst (default 5)
	SubjectsApi      int `yaml:"subjects_api"`       // swagger rate (default 100)
	SubjectsApiBurst int `yaml:"subjects_api_burst"` // swagger burst (default 5)

	Characteristics         int `yaml:"characteristics"`           // desired rate (default 100)
	CharacteristicsBurst    int `yaml:"characteristics_burst"`     // desired burst (default 5)
	CharacteristicsApi      int `yaml:"characteristics_api"`       // swagger rate (default 100)
	CharacteristicsApiBurst int `yaml:"characteristics_api_burst"` // swagger burst (default 5)
}

// GetDefaults возвращает дефолтные значения незаполненных полей.
func (c ContentDictConfig) GetDefaults() ContentDictConfig {
	result := c
	if result.APIKeyEnv == "" {
		result.APIKeyEnv = "WB_API_CONTENT_KEY"
	}
	if result.AdaptiveProbeAfter <= 0 {
		result.AdaptiveProbeAfter = 10
	}
	if result.MaxBackoffSeconds <= 0 {
		result.MaxBackoffSeconds = 60
	}
	result.RateLimits = result.RateLimits.GetDefaults()
	return result
}

// GetDefaults возвращает дефолтные значения лимитов.
// Каскадные дефолты: api → desired, api_burst → desired_burst.
func (r ContentDictRateLimits) GetDefaults() ContentDictRateLimits {
	result := r

	if result.ParentCategoriesApi == 0 {
		result.ParentCategoriesApi = 100
	}
	if result.ParentCategories == 0 {
		result.ParentCategories = result.ParentCategoriesApi
	}
	if result.ParentCategoriesApiBurst == 0 {
		result.ParentCategoriesApiBurst = 5
	}
	if result.ParentCategoriesBurst == 0 {
		result.ParentCategoriesBurst = result.ParentCategoriesApiBurst
	}

	if result.SubjectsApi == 0 {
		result.SubjectsApi = 100
	}
	if result.Subjects == 0 {
		result.Subjects = result.SubjectsApi
	}
	if result.SubjectsApiBurst == 0 {
		result.SubjectsApiBurst = 5
	}
	if result.SubjectsBurst == 0 {
		result.SubjectsBurst = result.SubjectsApiBurst
	}

	if result.CharacteristicsApi == 0 {
		result.CharacteristicsApi = 100
	}
	if result.Characteristics == 0 {
		result.Characteristics = result.CharacteristicsApi
	}
	if result.CharacteristicsApiBurst == 0 {
		result.CharacteristicsApiBurst = 5
	}
	if result.CharacteristicsBurst == 0 {
		result.CharacteristicsBurst = result.CharacteristicsApiBurst
	}

	return result
}

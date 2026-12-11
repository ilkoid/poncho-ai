package config

// FinReportsConfig — конфигурация загрузчика сырья финансовых отчётов WB
// (download-wb-fin-reports-v2). PG-only: storage-блок — V2StorageConfig.
//
// Секрета здесь нет: токен резолвится по имени env-переменной APIKeyEnv
// (прецедент contentdirs/content_dict).
type FinReportsConfig struct {
	// APIKeyEnv — имя env-переменной с токеном (секрет только в .env;
	// default WB_STAT — statistics/finance-категория).
	APIKeyEnv string `yaml:"api_key_env"`

	// Only — части прогона (пусто = все): headers, rows, acquiring, tariffs.
	Only []string `yaml:"only"`

	// Days — период в днях (заканчивается вчера, МСК). Используется, когда
	// не заданы --from/--to.
	Days int `yaml:"days"`

	// RateLimits — лимиты ручек finance/common API.
	RateLimits FinReportsRateLimits `yaml:"rate_limits"`
}

// FinReportsRateLimits — лимиты четырёх ведер API.
//
// finance-ручки (list/detailed/acquiring) — персональный лимит 1 req/min,
// burst 1 (13-finances.yaml, блоки «Лимит запросов»); tariffs/commission —
// 1 req/min, burst 2 (10-rates.yaml:70).
type FinReportsRateLimits struct {
	SalesList          int `yaml:"sales_list_rate"`
	SalesListBurst     int `yaml:"sales_list_burst"`
	SalesDetailed      int `yaml:"sales_detailed_rate"`
	SalesDetailedBurst int `yaml:"sales_detailed_burst"`
	Acquiring          int `yaml:"acquiring_rate"`
	AcquiringBurst     int `yaml:"acquiring_burst"`
	Tariffs            int `yaml:"tariffs_rate"`
	TariffsBurst       int `yaml:"tariffs_burst"`
}

// GetDefaults возвращает дефолтные значения незаполненных полей.
func (c FinReportsConfig) GetDefaults() FinReportsConfig {
	result := c
	if result.APIKeyEnv == "" {
		result.APIKeyEnv = "WB_STAT"
	}
	if result.Days <= 0 {
		result.Days = 2
	}
	result.RateLimits = result.RateLimits.GetDefaults()
	return result
}

// GetDefaults возвращает дефолты лимитов: 1/1/1/1/1/1/1/2.
func (r FinReportsRateLimits) GetDefaults() FinReportsRateLimits {
	result := r
	if result.SalesList <= 0 {
		result.SalesList = 1
	}
	if result.SalesListBurst <= 0 {
		result.SalesListBurst = 1
	}
	if result.SalesDetailed <= 0 {
		result.SalesDetailed = 1
	}
	if result.SalesDetailedBurst <= 0 {
		result.SalesDetailedBurst = 1
	}
	if result.Acquiring <= 0 {
		result.Acquiring = 1
	}
	if result.AcquiringBurst <= 0 {
		result.AcquiringBurst = 1
	}
	if result.Tariffs <= 0 {
		result.Tariffs = 1
	}
	if result.TariffsBurst <= 0 {
		result.TariffsBurst = 2
	}
	return result
}

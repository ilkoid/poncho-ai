package config

// MoneyReportsConfig — конфигурация загрузчика money-отчётов WB
// (download-wb-money-reports-v2). PG-only: storage-блок — V2StorageConfig.
//
// Секрета здесь нет: токены резолвятся по именам env-переменных
// (APIKeyEnv/BalanceAPIKeyEnv/TariffsAPIKeyEnv), значения — только в .env.
//
// Три ключа — три категории токена:
//   - APIKeyEnv         — seller-analytics (платное хранение, приёмка, замеры,
//     удержания, возвраты): категория «Аналитика»;
//   - TariffsAPIKeyEnv  — common-api (тарифы box/pallet/return): statistics-ключ;
//   - BalanceAPIKeyEnv  — finance-api (баланс): категория «Финансы», иначе 403
//     "scope is not allowed for this resource".
type MoneyReportsConfig struct {
	APIKeyEnv        string `yaml:"api_key_env"`
	TariffsAPIKeyEnv string `yaml:"tariffs_api_key_env"`
	BalanceAPIKeyEnv string `yaml:"balance_api_key_env"`

	// Only — части прогона (пусто = все): storage, acceptance, measurements,
	// deductions, returns, tariffs, balance.
	Only []string `yaml:"only"`

	// Days — период в днях (заканчивается вчера, МСК), когда не заданы
	// --from/--to. Для storage окно режется по 8 дней, приёмки — по 31.
	Days int `yaml:"days"`

	// PollIntervalSec/PollTimeoutMin — опрос статусов task-flow
	// (paid_storage/acceptance_report).
	PollIntervalSec int `yaml:"poll_interval_sec"`
	PollTimeoutMin  int `yaml:"poll_timeout_min"`

	RateLimits MoneyReportsRateLimits `yaml:"rate_limits"`
}

// MoneyReportsRateLimits — лимиты десяти ведер money-отчётов. Два уровня:
// desired (можно превышать swagger; адаптив сбросит при 429) и api
// (swagger-recovery floor). Значения — из живой разведки 2026-12-12.
type MoneyReportsRateLimits struct {
	// Платное хранение: create 1/min burst 5; status 12/min (1/5s) burst 5;
	// download 1/min burst 1.
	StorageCreate         int `yaml:"storage_create"`
	StorageCreateBurst    int `yaml:"storage_create_burst"`
	StorageCreateAPI      int `yaml:"storage_create_api"`
	StorageCreateAPIBurst int `yaml:"storage_create_api_burst"`

	StorageStatus         int `yaml:"storage_status"`
	StorageStatusBurst    int `yaml:"storage_status_burst"`
	StorageStatusAPI      int `yaml:"storage_status_api"`
	StorageStatusAPIBurst int `yaml:"storage_status_api_burst"`

	StorageDownload         int `yaml:"storage_download"`
	StorageDownloadBurst    int `yaml:"storage_download_burst"`
	StorageDownloadAPI      int `yaml:"storage_download_api"`
	StorageDownloadAPIBurst int `yaml:"storage_download_api_burst"`

	// Приёмка: create/download 1/min burst 1; status 12/min (1/5s) burst 1.
	AcceptanceCreate         int `yaml:"acceptance_create"`
	AcceptanceCreateBurst    int `yaml:"acceptance_create_burst"`
	AcceptanceCreateAPI      int `yaml:"acceptance_create_api"`
	AcceptanceCreateAPIBurst int `yaml:"acceptance_create_api_burst"`

	AcceptanceStatus         int `yaml:"acceptance_status"`
	AcceptanceStatusBurst    int `yaml:"acceptance_status_burst"`
	AcceptanceStatusAPI      int `yaml:"acceptance_status_api"`
	AcceptanceStatusAPIBurst int `yaml:"acceptance_status_api_burst"`

	AcceptanceDownload         int `yaml:"acceptance_download"`
	AcceptanceDownloadBurst    int `yaml:"acceptance_download_burst"`
	AcceptanceDownloadAPI      int `yaml:"acceptance_download_api"`
	AcceptanceDownloadAPIBurst int `yaml:"acceptance_download_api_burst"`

	// Замеры склада и удержания: по 1/min burst 1, вёдра РАЗНЫЕ.
	Measurements         int `yaml:"measurements"`
	MeasurementsBurst    int `yaml:"measurements_burst"`
	MeasurementsAPI      int `yaml:"measurements_api"`
	MeasurementsAPIBurst int `yaml:"measurements_api_burst"`

	Deductions         int `yaml:"deductions"`
	DeductionsBurst    int `yaml:"deductions_burst"`
	DeductionsAPI      int `yaml:"deductions_api"`
	DeductionsAPIBurst int `yaml:"deductions_api_burst"`

	// Возвраты: 1/min, burst 10.
	Returns         int `yaml:"returns"`
	ReturnsBurst    int `yaml:"returns_burst"`
	ReturnsAPI      int `yaml:"returns_api"`
	ReturnsAPIBurst int `yaml:"returns_api_burst"`

	// Тарифы: 60/min, burst 5 (заголовок x-ratelimit-limit = burst).
	Tariffs         int `yaml:"tariffs"`
	TariffsBurst    int `yaml:"tariffs_burst"`
	TariffsAPI      int `yaml:"tariffs_api"`
	TariffsAPIBurst int `yaml:"tariffs_api_burst"`

	// Баланс: 1/min, burst 1.
	Balance         int `yaml:"balance"`
	BalanceBurst    int `yaml:"balance_burst"`
	BalanceAPI      int `yaml:"balance_api"`
	BalanceAPIBurst int `yaml:"balance_api_burst"`
}

// GetDefaults возвращает дефолтные значения незаполненных полей.
func (c MoneyReportsConfig) GetDefaults() MoneyReportsConfig {
	result := c
	if result.APIKeyEnv == "" {
		result.APIKeyEnv = "WB_API_ANALYTICS_AND_PROMO_KEY"
	}
	if result.TariffsAPIKeyEnv == "" {
		result.TariffsAPIKeyEnv = "WB_STAT"
	}
	if result.BalanceAPIKeyEnv == "" {
		result.BalanceAPIKeyEnv = "WB_API_KEY"
	}
	if result.Days <= 0 {
		result.Days = 2
	}
	if result.PollIntervalSec <= 0 {
		result.PollIntervalSec = 5
	}
	if result.PollTimeoutMin <= 0 {
		result.PollTimeoutMin = 30
	}
	result.RateLimits = result.RateLimits.GetDefaults()
	return result
}

// GetDefaults — дефолты лимитов (живая разведка 2026-12-12).
func (r MoneyReportsRateLimits) GetDefaults() MoneyReportsRateLimits {
	out := r

	// storage create: 1/min burst 5
	limitDefaults(&out.StorageCreate, &out.StorageCreateBurst, &out.StorageCreateAPI, &out.StorageCreateAPIBurst, 1, 5)
	// storage status: 12/min (1/5s) burst 5
	limitDefaults(&out.StorageStatus, &out.StorageStatusBurst, &out.StorageStatusAPI, &out.StorageStatusAPIBurst, 12, 5)
	// storage download: 1/min burst 1
	limitDefaults(&out.StorageDownload, &out.StorageDownloadBurst, &out.StorageDownloadAPI, &out.StorageDownloadAPIBurst, 1, 1)

	// acceptance create: 1/min burst 1
	limitDefaults(&out.AcceptanceCreate, &out.AcceptanceCreateBurst, &out.AcceptanceCreateAPI, &out.AcceptanceCreateAPIBurst, 1, 1)
	// acceptance status: 12/min (1/5s) burst 1
	limitDefaults(&out.AcceptanceStatus, &out.AcceptanceStatusBurst, &out.AcceptanceStatusAPI, &out.AcceptanceStatusAPIBurst, 12, 1)
	// acceptance download: 1/min burst 1
	limitDefaults(&out.AcceptanceDownload, &out.AcceptanceDownloadBurst, &out.AcceptanceDownloadAPI, &out.AcceptanceDownloadAPIBurst, 1, 1)

	// measurements / deductions: 1/min burst 1
	limitDefaults(&out.Measurements, &out.MeasurementsBurst, &out.MeasurementsAPI, &out.MeasurementsAPIBurst, 1, 1)
	limitDefaults(&out.Deductions, &out.DeductionsBurst, &out.DeductionsAPI, &out.DeductionsAPIBurst, 1, 1)

	// returns: 1/min burst 10
	limitDefaults(&out.Returns, &out.ReturnsBurst, &out.ReturnsAPI, &out.ReturnsAPIBurst, 1, 10)

	// tariffs: 60/min burst 5
	limitDefaults(&out.Tariffs, &out.TariffsBurst, &out.TariffsAPI, &out.TariffsAPIBurst, 60, 5)

	// balance: 1/min burst 1
	limitDefaults(&out.Balance, &out.BalanceBurst, &out.BalanceAPI, &out.BalanceAPIBurst, 1, 1)

	return out
}

// limitDefaults заполняет пару desired/api: api-значения — swagger-дефолты,
// desired при отсутствии наследует api (осторожный старт).
func limitDefaults(desired, burst, api, apiBurst *int, defRate, defBurst int) {
	if *api <= 0 {
		*api = defRate
	}
	if *desired <= 0 {
		*desired = *api
	}
	if *apiBurst <= 0 {
		*apiBurst = defBurst
	}
	if *burst <= 0 {
		*burst = *apiBurst
	}
}

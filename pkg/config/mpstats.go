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
//	  phases:                   # реестр фаз и наборы прогонов (P4.1, kb/49)
//	    default: full           # набор для прогона без CLI-флага
//	    sets:
//	      catchup:      {skip: [subjects_by_date, items, sellers, keywords]}
//	      nofocus:      {skip: [subject_categories, category_daily, category_sellers]}
//	      nocategories: {skip: [categories_list, subject_categories, category_daily, category_sellers]}
//	  max_categories: 200        # кап фокус-набора по весу Σrevenue связей
//	  category_allowlist:        # доп. категории фокуса C3 поверх топа (P4.2)
//	    - "Аксессуары/Перчатки и варежки"
//	  categories_ttl_days: 7     # справочник категорий раз в неделю
//	  subject_categories_ttl_days: 7  # мост «предмет → категории» раз в неделю
//	  # --- блок D (P5): семантика поиска ---
//	  keywords_watchlist: []         # целевые слова D1 поверх seed-топов
//	  keyword_seed_top_per_subject: 3
//	  keywords_max_words: 600
//	  keyword_frequency_ttl_days: 7
//	  item_keywords_top_skus: 200
//	  item_keywords_sku_allowlist: []
//	  item_keywords_max_pages: 2
//	  item_keywords_ttl_days: 7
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

	// Phases — реестр фаз и наборы прогонов (P4.1, kb/49): Default — имя
	// набора для прогона без CLI-флага, Sets — именованные skip-наборы.
	// Nil = блока в yaml нет (полный набор; разрешён legacy-путь ниже).
	// Разрешение набора — mpstats.ResolvePhases (CLI > phases.default >
	// legacy; опечатка — fail-fast). Контракт имён — docs/mpstats_api/phase-registry.md.
	Phases *PhasesConfig `yaml:"phases"`

	// CategoriesEnabled — DEPRECATED (P4.1): заменён фазовым механизмом
	// (набор nocategories). Поле оставлено только для чтения старых yaml:
	// main.go до применения GetDefaults читает его legacy-адаптером.
	// Новым конфигам использовать mpstats.phases.
	CategoriesEnabled *bool `yaml:"categories_enabled"`

	// CategoryRollupEnabled — DEPRECATED (P4.1): заменён набором nofocus.
	// Поле оставлено только для чтения старых yaml (см. CategoriesEnabled).
	CategoryRollupEnabled *bool `yaml:"category_rollup_enabled"`

	// MaxCategories — кап фокус-набора C3 по весу Σrevenue связей моста
	// (default 200; +2 запроса/день на категорию).
	MaxCategories int `yaml:"max_categories"`

	// CategoryAllowlist — дополнительные категории фокуса C3 поверх топа
	// max_categories (P4.2): union, пути качаются обеими ручками C3 с
	// Weight=0. Дефолта НЕТ (пусто = только топ; в коде не задаём — стартовое
	// наполнение в yaml-конфигах репо). CLI --allow-category ДОБАВЛЯЕТ к
	// этому списку. Опечатка пути не фатальна: 2 запроса + warn.
	CategoryAllowlist []string `yaml:"category_allowlist"`

	// CategoriesTTLDays — частота перекачки справочника категорий (default 7).
	CategoriesTTLDays int `yaml:"categories_ttl_days"`

	// SubjectCategoriesTTLDays — частота перекачки моста «предмет → категории»
	// (default 7; полный список, история срезов).
	SubjectCategoriesTTLDays int `yaml:"subject_categories_ttl_days"`

	// --- Блок D (P5, kb/54): семантика поиска (план §5). ---

	// KeywordsWatchlist — целевые слова фазы D1 поверх автотопов предметов
	// (seed = watchlist ∪ топ-K слов снапшотов P3). Дефолта НЕТ (пусто =
	// только автотопы; seed работает и без watchlist). CLI --allow-keyword
	// ДОБАВЛЯЕТ к списку.
	KeywordsWatchlist []string `yaml:"keywords_watchlist"`

	// KeywordSeedTopPerSubject — топ-K слов предмета из свежайшего снапшота
	// mpstats_subject_keywords в seed D1 (default 3).
	KeywordSeedTopPerSubject int `yaml:"keyword_seed_top_per_subject"`

	// KeywordsMaxWords — глобальный кап слов D1 (default 600): watchlist
	// первыми, автотопы добираются round-robin по предметам (ниши не
	// выкидываются). Первый прогон = полный кап одним прогоном (~600 запросов).
	KeywordsMaxWords int `yaml:"keywords_max_words"`

	// KeywordFrequencyTTLDays — перекачка слова, если ряд старше (default 7 —
	// родной шаг метрики недельный, точки по понедельникам).
	KeywordFrequencyTTLDays int `yaml:"keyword_frequency_ttl_days"`

	// ItemKeywordsTopSKUs — кап фокус-набора D2 по Σ(for_pay) окна из
	// public.operational_sales (default 200; эвристика выбора, не метрика).
	ItemKeywordsTopSKUs int `yaml:"item_keywords_top_skus"`

	// ItemKeywordsSKUAllowlist — доп. SKU поверх топа (в конец, Weight=0).
	// Дефолта НЕТ; CLI --allow-sku ДОБАВЛЯЕТ к списку.
	ItemKeywordsSKUAllowlist []int64 `yaml:"item_keywords_sku_allowlist"`

	// ItemKeywordsMaxPages — потолок страниц по 500 на SKU (default 2 → скоуп
	// «топ-1000 слов SKU по count», документированная граница — прецедент P3).
	ItemKeywordsMaxPages int `yaml:"item_keywords_max_pages"`

	// ItemKeywordsTTLDays — перекачка SKU, если снапшот старше (default 7:
	// ответ несёт всё окно 28д по дням — недельный прогон сохраняет дневную
	// гранулярность позиций, ежедневный — 96% повторов впустую).
	ItemKeywordsTTLDays int `yaml:"item_keywords_ttl_days"`

	// SubjectOverrides решает коллизии матчинга «наш subject_name → id MPStats»
	// (одно базовое имя в разных категориях MPStats).
	SubjectOverrides map[string]int64 `yaml:"subject_overrides"`
}

// PhasesConfig — блок mpstats.phases: набор по умолчанию + именованные
// skip-наборы (P4.1). «full» зашит в резолвере и в yaml не определяется.
type PhasesConfig struct {
	// Default — имя набора для прогона без CLI-флага --phases (пусто = full).
	Default string `yaml:"default"`

	// Sets — именованные наборы: имя → список skip-фаз.
	Sets map[string]PhaseSetConfig `yaml:"sets"`
}

// MpStatsOzonConfig настраивает Ozon-ветку MPStats (этапы O1–O3, 09.12):
// download-mpstats-ozon-niche-v2. Отдельный тип, потому что дефолт BaseURL
// у MpStatsConfig захардкожен под WB (…/v1/wb) — общий тип молча увёл бы
// Ozon-ветку на WB-сервер. Транспортные поля (таймаут, ретраи, темп, квота)
// повторяют WB-конфиг; фки — Ozon-семантика (ниши вместо предметов).
//
// YAML example:
//
//	mpstats:
//	  token_env: "MPSTATS_TOKEN"
//	  base_url: "https://mpstats.io/api/analytics/v1/oz"
//	  timeout_seconds: 120      # /niche/items тяжёлая (~13-16 с)
//	  retry_attempts: 10
//	  retry_epsilon_ms: 110
//	  rate_limit_per_min: 30
//	  quota_retry_abort_sec: 1800
//	  window_days: 28           # окно среза [d2−(WindowDays−1), d2]
//	  group_by: "week"          # гранулярность by_date (day|week|month)
//	  top_items: 1000           # топ товаров ниши (2 страницы × 500)
//	  top_keywords: 1000        # топ фраз ниши по count (кап 5000)
//	  niches_ttl_days: 7        # справочник ниш раз в неделю
//	  niche_allowlist: [7530, 7545]  # фокус-набор ниш (niche_id)
//	  max_categories: 200       # кап фокус-набора категорий C3
//	  categories_ttl_days: 7    # справочник категорий раз в неделю (у моста TTL нет)
//	  category_allowlist: [«Одежда/Брюки»]  # доп. категории фокуса C3
//	  # --- блок D O5: семантика поиска ---
//	  keywords_max_words: 200
//	  keyword_seed_top_per_niche: 25
//	  keywords_watchlist: []
//	  keyword_frequency_ttl_days: 7
//	  item_keywords_top_skus: 100
//	  item_keywords_ttl_days: 7
//	  item_keywords_sku_allowlist: []
type MpStatsOzonConfig struct {
	// TokenEnv — имя env-переменной с токеном (секрет только в .env).
	TokenEnv string `yaml:"token_env"`

	// BaseURL — сервер Ozon-аналитики (значение servers из OpenAPI-спеки oz).
	BaseURL string `yaml:"base_url"`

	// TimeoutSeconds — таймаут одного HTTP-запроса (Ozon items тяжёлые → 120).
	TimeoutSeconds int `yaml:"timeout_seconds"`

	// RetryAttempts — максимум попыток одного запроса (429/5xx/сеть).
	RetryAttempts int `yaml:"retry_attempts"`

	// RetryEpsilonMs — добавка к Retry-After (канон ε=110мс).
	RetryEpsilonMs int `yaml:"retry_epsilon_ms"`

	// RateLimitPerMin — мягкий темп запросов в минуту.
	RateLimitPerMin int `yaml:"rate_limit_per_min"`

	// QuotaRetryAbortSec — порог Retry-After (сек): выше — ErrQuotaExhausted.
	QuotaRetryAbortSec int `yaml:"quota_retry_abort_sec"`

	// WindowDays — окно среза by_date и items: [d2−(WindowDays−1), d2], d2=вчера.
	WindowDays int `yaml:"window_days"`

	// GroupBy — гранулярность /niche/by_date (day|week|month; default week).
	GroupBy string `yaml:"group_by"`

	// TopItems — сколько топ-товаров ниши сохранять (default 1000 = 2×500).
	TopItems int `yaml:"top_items"`

	// TopKeywords — сколько фраз ниши сохранять (default 1000, кап 5000 =
	// кап ручки /niche/keywords; зеркало WB top_keywords).
	TopKeywords int `yaml:"top_keywords"`

	// NichesTTLDays — частота перекачки справочника ниш (default 7).
	NichesTTLDays int `yaml:"niches_ttl_days"`

	// NicheAllowlist — фокус-набор ниш (niche_id). Дефолта НЕТ: пусто =
	// только справочник, фокус задаётся владельцем (зимний ассортимент 09.12).
	NicheAllowlist []int64 `yaml:"niche_allowlist"`

	// MaxCategories — кап фокус-набора C3 по весу Σrevenue связей моста
	// категория→ниши (default 200, как у WB).
	MaxCategories int `yaml:"max_categories"`

	// CategoriesTTLDays — частота перекачки справочника категорий
	// (/category/list, default 7; TTL по updated_at). У моста
	// категория→ниши TTL НЕТ — срез пишется каждый прогон.
	CategoriesTTLDays int `yaml:"categories_ttl_days"`

	// CategoryAllowlist — дополнительные пути категорий фокуса C3 поверх топа
	// по весу моста (добавляются в конец с Weight=0 и всегда входят в область
	// моста). Дефолта нет: пусто = только предки фокуса ниш.
	CategoryAllowlist []string `yaml:"category_allowlist"`

	// --- Блок D O5 (семантика поиска): 7 ключей плана §2.6. ---

	// KeywordsMaxWords — глобальный кап слов D1 (default 200; WB 600 — кап
	// предохранитель, фактический объём = min(кап, watchlist + ниш×top_per_niche)).
	KeywordsMaxWords int `yaml:"keywords_max_words"`

	// KeywordSeedTopPerNiche — топ-K слов ниши из свежайшего снапшота
	// /niche/keywords в seed D1 (default 25; WB 3). Отсечка применяется в
	// ОБОИХ seed-путях — объём не зависит от того, качались ли ниши в прогоне.
	KeywordSeedTopPerNiche int `yaml:"keyword_seed_top_per_niche"`

	// KeywordsWatchlist — целевые слова D1 поверх автотопов (yaml ∪ CLI).
	// Дефолта нет: пусто = только автотопы ниш.
	KeywordsWatchlist []string `yaml:"keywords_watchlist"`

	// KeywordFrequencyTTLDays — перекачка слова, если ряд старше (default 7 —
	// родной недельный шаг метрики; TTL по MAX(fetched_at), не по MAX(date)).
	KeywordFrequencyTTLDays int `yaml:"keyword_frequency_ttl_days"`

	// ItemKeywordsTopSKUs — кап фокус-набора D2 по MAX(revenue) последнего
	// снапшота niche_items (default 100; WB 200; эвристика, не метрика).
	ItemKeywordsTopSKUs int `yaml:"item_keywords_top_skus"`

	// ItemKeywordsTTLDays — перекачка SKU, если снапшот старше (default 7; TTL
	// по MAX(updated_at) — маркеру съёмки, не по snapshot_date).
	ItemKeywordsTTLDays int `yaml:"item_keywords_ttl_days"`

	// ItemKeywordsSKUAllowlist — доп. SKU поверх топа (в конец, Weight=0).
	// Дефолта нет; CLI --allow-sku ДОБАВЛЯЕТ к списку.
	ItemKeywordsSKUAllowlist []int64 `yaml:"item_keywords_sku_allowlist"`

	// Phases — реестр фаз и наборы прогонов (как у WB).
	Phases *PhasesConfig `yaml:"phases"`
}

// PhaseSets конвертирует наборы yaml в карту «имя → skip-лист» для
// mpstatsozon.ResolvePhases (nil, если блока phases нет).
func (c MpStatsOzonConfig) PhaseSets() map[string][]string {
	if c.Phases == nil {
		return nil
	}
	sets := make(map[string][]string, len(c.Phases.Sets))
	for name, ps := range c.Phases.Sets {
		sets[name] = ps.Skip
	}
	return sets
}

// GetDefaults применяет дефолты к нулевым полям.
func (c MpStatsOzonConfig) GetDefaults() MpStatsOzonConfig {
	r := c
	if r.TokenEnv == "" {
		r.TokenEnv = "MPSTATS_TOKEN"
	}
	if r.BaseURL == "" {
		r.BaseURL = "https://mpstats.io/api/analytics/v1/oz"
	}
	if r.TimeoutSeconds <= 0 {
		r.TimeoutSeconds = 120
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
		r.QuotaRetryAbortSec = 1800
	}
	if r.WindowDays <= 0 {
		r.WindowDays = 28
	}
	if r.GroupBy == "" {
		r.GroupBy = "week"
	}
	if r.TopItems <= 0 {
		r.TopItems = 1000
	}
	if r.TopKeywords <= 0 {
		r.TopKeywords = 1000
	}
	// Потолок 5000 — кап ручки /niche/keywords (не PageSizeMax=500!).
	if r.TopKeywords > 5000 {
		r.TopKeywords = 5000
	}
	if r.NichesTTLDays <= 0 {
		r.NichesTTLDays = 7
	}
	if r.MaxCategories <= 0 {
		r.MaxCategories = 200
	}
	if r.CategoriesTTLDays <= 0 {
		r.CategoriesTTLDays = 7
	}
	// Блок D O5: дефолты плана §2.6; списки (watchlist/allowlist) дефолта не
	// имеют — пусто = только автотопы/топ (наполнение — решение владельца).
	if r.KeywordsMaxWords <= 0 {
		r.KeywordsMaxWords = 200
	}
	if r.KeywordSeedTopPerNiche <= 0 {
		r.KeywordSeedTopPerNiche = 25
	}
	if r.KeywordFrequencyTTLDays <= 0 {
		r.KeywordFrequencyTTLDays = 7
	}
	if r.ItemKeywordsTopSKUs <= 0 {
		r.ItemKeywordsTopSKUs = 100
	}
	if r.ItemKeywordsTTLDays <= 0 {
		r.ItemKeywordsTTLDays = 7
	}
	return r
}

// PhaseSetConfig — один именованный набор: фазы реестра, которые пропускать.
type PhaseSetConfig struct {
	Skip []string `yaml:"skip"`
}

// PhaseSets конвертирует наборы yaml в карту «имя → skip-лист» для
// mpstats.ResolvePhases (nil, если блока phases нет).
func (c MpStatsConfig) PhaseSets() map[string][]string {
	if c.Phases == nil {
		return nil
	}
	sets := make(map[string][]string, len(c.Phases.Sets))
	for name, ps := range c.Phases.Sets {
		sets[name] = ps.Skip
	}
	return sets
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
	// Фаза C (P4): default true — через указатели (yaml «не задано» = включено).
	// Поля DEPRECATED (P4.1): на дефолты влияют только сохранением «явное false
	// остаётся false» — чтение для legacy-адаптера main.go идёт ДО GetDefaults.
	if r.CategoriesEnabled == nil {
		v := true
		r.CategoriesEnabled = &v
	}
	if r.CategoryRollupEnabled == nil {
		v := true
		r.CategoryRollupEnabled = &v
	}
	if r.MaxCategories <= 0 {
		r.MaxCategories = 200
	}
	if r.CategoriesTTLDays <= 0 {
		r.CategoriesTTLDays = 7
	}
	if r.SubjectCategoriesTTLDays <= 0 {
		r.SubjectCategoriesTTLDays = 7
	}
	// Блок D (P5): дефолты из плана §5; списки (watchlist/allowlist) дефолта
	// не имеют — пусто = только автотопы/топ (наполнение — решение владельца).
	if r.KeywordSeedTopPerSubject <= 0 {
		r.KeywordSeedTopPerSubject = 3
	}
	if r.KeywordsMaxWords <= 0 {
		r.KeywordsMaxWords = 600
	}
	if r.KeywordFrequencyTTLDays <= 0 {
		r.KeywordFrequencyTTLDays = 7
	}
	if r.ItemKeywordsTopSKUs <= 0 {
		r.ItemKeywordsTopSKUs = 200
	}
	if r.ItemKeywordsMaxPages <= 0 {
		r.ItemKeywordsMaxPages = 2
	}
	if r.ItemKeywordsTTLDays <= 0 {
		r.ItemKeywordsTTLDays = 7
	}
	return r
}

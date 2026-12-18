# dev_lessons.md — заработанные факты (poncho-ai)

> Только факты, оплаченные инцидентами и живыми пробами. Правила — `AGENTS.md`
> (полный текст — CrossMind `93da1b7a-9a3b-4ea6-a89f-386a42ced3c3`),
> `ai_manifest.md`, `dev_manifest.md`; архитектура — профильные `dev_*.md`.
> Факт восстанавливается кодом/спекой — здесь не дублируется.

## 1. WB API — лимиты и ретраи

- **Analytics v3 (sales-funnel) и Seller Analytics v2 (search-report): 3 req/min** на аккаунт per-method — самый жёсткий лимит. Ведро общее на аккаунт, не на процесс.
- **Promotion v2:** list/get-minus 5 req/sec (300/min), **get-bids 5 req/sec (300/min, burst 10)** — ключевой `normquery_bids`; normquery stats 10/min (`normquery_stats`). Сверять с `docs/wb_api_swagger/08-promotion.yaml:2521-2526`; конфиги `download-all` выровнены ровно на сваггер (16.10). «2 req/sec ужесточение 11.10» — устарело.
- **Advert details v3** (с 03.12): toolID `get_advert_details_v3`, 5 req/sec burst 5, `advertIds` ≤50 за вызов (батчить в домене). Курсор v3 НЕ используем: его зашитый фильтр статусов пропускает `status=8`. Переключатель `adverts_version: v3|v2` (rollback без redeploy). Ставки `bids[{type,value}]` в копейках; `combined` → ОБА поля v2-формы.
- **Statistics API:** toolID `wb_orders` / `wb_opsales`, ключ `WB_STAT`, 1 req/min.
- **Ретраи 429:** cooldown = `X-Ratelimit-Retry` + ε=110 мс (дефолт клиента 200 мс), `retry_attempts=10` в yaml, бюджет времени на страницу 15 мин, при шторме — stormSkip. Лимиты в конфигах — ровно сваггер, не «примерно».
- **Ведро дренится внешними сервисами** (купленные интеграции с нашим ключом), активны ~08:00–24:00, не нами. Поэтому слоты промо: Mac 05:30 (тощая вселенная пар + спокойное окно), VPS2 10:00 (спокойнее ag-advert). Гатча `4deb244`: hintDriven не должен пропускать лимитер/jitter.

## 2. WB API — клиент и ключи

- **ToolID mismatch** (`SetRateLimit("tool_A")` + запрос через `tool_B`) = отдельный лимитер без adaptive state. ToolID должен совпадать в setup и в пути запроса.
- `wb.NewFromConfig()` НЕ ставит адаптивные лимиты — `SetRateLimit()` вызывать явно до первого запроса.
- **Recovery cycle:** desired → 429 backoff → api floor (после 5 OK) → probe desired (после 10 OK).
- **`doRequest()` bypass = 429 flood:** `SalesPage()`/`OrdersPage()` обязаны вести `lastRequestTime` + вызывать `adaptiveRecoverOK()`. Любой новый `*Page()` с прямым `c.httpClient.Do()` повторяет двухуровневый guard (token bucket + min interval), иначе `burst=10` расстреливает страницы.
- **Ключи раздельные:** `WB_API_KEY` (content/analytics/ad; также fallback для finance при 401 «token scope not allowed» через `SetFinanceKey`, `pkg/wb/finance_reports.go`), `WB_API_FEEDBACK_KEY` (feedbacks), `WB_STAT` (orders/opsales, стартовый токен для sales-finance), `WB_API_CONTENT_KEY` (только контент), `WB_API_ANALYTICS_AND_PROMO_KEY` (альтернатива для загрузчиков), `WB_API_MARKET_KEY` (календарь акций).
- `client.IsDemoKey()` → `demo_key` включает mock-ответы.
- **`resolveAPIKey()` обязан вызывать `os.Getenv(name)`**, а не возвращать имя переменной строкой: иначе в заголовок уходит литерал `"WB_API_KEY"`.

## 3. WB API — семантика данных

- **Три среза продаж** (не путать):

  | Срез | API | Таблица | Обновление | Ключ |
  |---|---|---|---|---|
  | Orders | `/api/v1/supplier/orders` | `orders` | 30 мин | `srid` |
  | OpSales | `/api/v1/supplier/sales` | `operational_sales` | 30 мин | `sale_id` (S/R) |
  | Financial | reportDetailByPeriod / finance detailed | `sales` | ежедневно | composite |

  `orders` — самый ранний сигнал (корзина/чекаут), `operational_sales` — предварительные продажи/возвраты, `sales` — финальная финансовая реализация.
- `sales`: колонки с `_dt` (`order_dt`, `sale_dt`, `rr_dt`), не `sale_date`. `rr_dt` смешивает date-only (finance-API) и RFC3339 — строковые сравнения подозревать.
- **1 строка `orders` = 1 заказ = 1 сборочное задание = 1 единица товара**, поля `quantity` нет; `gNumber` = ID корзины (уже размещённые транзакции). Источник: `docs/wb_api_swagger/12-reports.yaml:66,2340`.
- **Год выпуска товара** определяется по 2 и 3 символам артикула продавца: `12345678` → 2023.
- `season` в `onec_goods` — более надёжный фильтр школьного ассортимента, чем `collection`.
- **При обновлении карточки передавать ВСЕ ПОЛЯ** — не переданные обнуляются. Критично для любых write-утилит.

## 4. Карточки и фик-утилиты

- **`documents` перезаписывается целиком** (спека 11.10): «передавайте данные всех документов, которые должны остаться, включая без изменений». Решение: `card_documents` + round-trip с `id` (= «без изменений», повторная проверка не запускается). `excludeDocuments:true` — НЕ предохранитель, а подтверждение «документы не требуются», затирает documents.
- **`kizMarked` 3-value:** `*bool` в `cardupdate`; NULL = строка не перезакачана после фикса → поле опускается → WB применит default false. WB возвращает `kizMarked` в `get/cards/list`; кеш `cards.kiz_marked`.
- **Smart Merge обязателен:** сохранять все существующие характеристики, заменять только целевые, всегда re-include `brand`/`title`/`description`/`dimensions`/`sizes`.
- **Корзина (trash):** фильтр `skipped_basket`; nmId из корзины в батче → HTTP 400 на весь батч. ИЗ КОРЗИНЫ НЕ УДАЛЯЕМ.
- Перед любым card-`--apply` кеш карточек свежий: гард `max_snapshot_age_hours` (fix-card-dimensions-v1.5).
- `ilkoid/cards.yaml`: реальный ключ резолвится `cards.api_key_env` > `WB_API_KEY` > значение конфига; `db_path` переопределяется `ilkoid.sh --db` (изолированный `fixer.db`, не прод).
- `--apply` запускает только пользователь (см. AGENTS.md → WB API Safety — CrossMind `93da1b7a-9a3b-4ea6-a89f-386a42ced3c3`).

## 5. PostgreSQL / pgx

- **Полный свод SQLite↔PG гэтчей — `dev_v2_postgres.md`** (BIGINT, BOOLEAN, `pgx.ErrNoRows`, NULL-агрегаты, UPSERT, expression double parentheses). Не дублировать.
- Сверх свода: `pgx.Exec()` не парсит `CASE`/`WHERE` в многооператорном блоке — каждый такой `CREATE INDEX` отдельным `Exec()`.
- **Приоритет источников: env > YAML > default.** ~8 v2 `config.yaml` жёстко пишут `pg_host: 10.120.24.155`; локально маскируется `download-all.sh` (экспортит `PGHOST`), прямой запуск уйдёт на прод. Проверять `hostname`, `PGHOST`/`PGUSER`.
- Схема `analytical` создаётся первым запуском `validate-certificates` (`initFSASchema`); `recommendation` ещё не создана. `ANALYTICAL_RO_ROLES` (default `mcp_ro`) получает `USAGE` + `SELECT`; запись в RAW-таблицы запрещена.
- Тестовые БД — всегда `--db /tmp/test-<domain>.db`, никогда `/var/db`.

## 6. Scraper и браузерное расширение

- **`pkg/wbscraper`:** loopback-сервер (127.0.0.1:7780), реальные запросы делает расширение; сервер сам WB API не вызывает. `POST /snapshot` — **PG-only** (SQLite → 501). `ReplaceSnapshot` = `DELETE WHERE snapshot_ts` + `INSERT`, повторы идемпотентны. `card.json` декодируется в TS (`extensions/poncho-wb-parser/src/decode/content.ts`), Go пишет как есть.
- **query_id:** browser `query_id` (Dexie autoinc) ≠ server `query_id` (BIGSERIAL). `remapSnapshotQueryIDs` перерезолвит текст → server id и перемапит факты (`NoQuery`=0 → NULL).
- `server.allowed_ips` пустой = allow all; безопасно только за firewall/loopback.
- **Расширение `poncho-wb-parser`:** MV3, TS + Vite + @crxjs + Dexie + xlsx. Offscreen-документ — долгоживущий контекст и владелец записи в БД. Поток: inject → bridge → sw → offscreen → decode → db.
- **`vite.config.ts`: `sourcemap: false` обязателен** — с картами @crxjs ломает IIFE-обёртку, inject/bridge молча не стартуют (`SyntaxError: Unexpected end of input`).
- **Dedup `search_positions`:** ключ `${query_id}|${region_dest}|${nm_id}|${page}`. Без `query_id`+`region_dest` популярные nm схлопываются в «первый запрос» (регрессия `tests/write.dedup.test.ts`).
- `.gitignore`: `/db/` с якорем — без него `db/` незаметно исключал `src/db/`. `PonchoDB` schema v5.
- Старое `extensions/wb-scraper/` (plain JS, IndexedDB `wb-scraper`) ≠ новое `poncho_wb_parser`.

## 7. 1C/PIM

- Streaming JSON decode → `onec_goods`, `onec_goods_sku`, `onec_prices`, `pim_goods`.
- Mapping: `onec_prices(good_guid) → onec_goods(guid) → article → cards.vendor_code → cards.nm_id`.
- 1С несёт полные сертификатные поля: `certificate_type`, `has_certificate`, `certificate_number`, `certificate` (полный текст).
- Источники: `ONEC_API_URL`, `ONEC_PIM_URL`.

## 8. Операционка и безопасность

- **`/var/db` (`wb-sales.db`, `sku-analytics.db`) — read-only для агента, никаких записей.** `--mock` НЕ read-only: исторический `--mock` + `rewrite: true` удалил ~30 900 записей продаж. Тесты — `--db /tmp/test.db`; проверка данных — SELECT или `check-db-freshness` (`mode=ro`).
- **crontab:** перед правками `crontab -l > /tmp/crontab.bak` (без trailing slash — иначе создастся каталог и бэкап будет пуст); править только полным пересбором в temp-файл → `crontab <file>`; после — `crontab -l` и сверка. `%` экранировать `\%`; `$(date ...)` раскрывается `/bin/sh -c`.
- **`.env`:** бывает `export VAR='…'` И `VAR='…'` — читать по имени БЕЗ якоря `^export`, маскировать `sed -E 's/=.*/=<скрыт>/'`; `PGPASSWORD="$PG_PWD" psql` (не аргументом — виден в `ps`); при засвете секрета — немедленная ротация у владельца.
- **Пайплайн-локи:** `.download-all.lock` (его читают `fetch-fbs-acceptance` и др.), `.download-all-promo.lock`; протухший >4 ч удаляется.
- **Локальный ZCode:** `psql`/`pg_config`/`pg_isready` добавлены в read-only allowlist бандла (патч `~/dev/zcode-tweaks`, не в git). После обновления ZCode: `python3 ~/dev/zcode-tweaks/patch-zcode-cjs.py --check` (exit 0 = ок). Это не SQL-файрвол — дисциплина read-only на вызывающем.

# dev_money_reports.md — money-отчёты WB (платное хранение, приёмка, замеры, удержания, возвраты, тарифы, баланс)

**Дата:** 2026-12-12
**Статус:** Актуальный
**Утилита:** `cmd/data-downloaders/download-wb-money-reports-v2` → `pkg/moneyreports/`
**Домен:** read-only сырьё для сверки денег сверх отчёта реализации. PG-only.
**Разведка:** `docs/research/moneyreports-seller-analytics-probe-2026-12-12.md`,
`docs/research/moneyreports-finance-common-probe-2026-12-12.md`.

---

## 1. Карта ручек

| # | Часть (`--only`) | Метод/путь | Хост | Ключ | Лимит (живой) | Окно/пагинация |
|---|------------------|-----------|------|------|---------------|----------------|
| 1 | `storage` | `GET /api/v1/paid_storage` (create) | seller-analytics | Аналитика | 1/min, burst 5 | окно ≤8 дней |
| 1 | | `GET /api/v1/paid_storage/tasks/{id}/status` | seller-analytics | Аналитика | 1/5 с, burst 5 | опрос до done |
| 1 | | `GET /api/v1/paid_storage/tasks/{id}/download` | seller-analytics | Аналитика | 1/min, burst 1 | **поток, без пагинации** |
| 2 | `acceptance` | `GET /api/v1/acceptance_report` (create) | seller-analytics | Аналитика | 1/min, burst 1 | окно ≤31 дня |
| 2 | | `GET /api/v1/acceptance_report/tasks/{id}/status` | seller-analytics | Аналитика | 1/5 с, burst 1 | опрос до done |
| 2 | | `GET /api/v1/acceptance_report/tasks/{id}/download` | seller-analytics | Аналитика | 1/min, burst 1 | поток; **204 = нет данных** |
| 3 | `measurements` | `GET /api/analytics/v1/warehouse-measurements` | seller-analytics | Аналитика | 1/min, burst 1 | limit≤1000, offset; `dateFrom`/`dateTo` **date-time** |
| 4 | `deductions` | `GET /api/analytics/v1/deductions` | seller-analytics | Аналитика | 1/min, burst 1 | limit≤1000, offset; `dateFrom`/`dateTo` **date-time** |
| 5 | `returns` | `GET /api/analytics/v1/item-returns` | seller-analytics | Аналитика | 1/min, burst 10 | limit≤1000, offset; 204 |
| 6 | `tariffs` | `GET /api/v1/tariffs/box`, `/pallet`, `/return` | common-api | Statistics (`WB_STAT`) | 60/min, burst 5 | нет пагинации; `date` обязателен |
| 7 | `balance` | `GET /api/v1/account/balance` | finance-api | Финансы (`WB_API_KEY`) | 1/min, burst 1 | одно значение |

Вёдра лимитеров (ToolID в `pkg/wb/money_reports.go`): `paid_storage_create`,
`paid_storage_status`, `paid_storage_download`, `acceptance_report_create/status/download`,
`warehouse_measurements`, `deductions`, `item_returns`, `tariffs_box/pallet/return`,
`account_balance`. Имена — контракт CLI ↔ `pkg/wb`: `SetRateLimit` обязан
использовать ровно их, иначе клиент создаст отдельный лимитер без адаптивного
состояния. Вёдра `measurements`/`deductions`/`measurement-penalties` — разные
(проверено живьём).

Ключи — три категории токена:
- `api_key_env` (default `WB_API_ANALYTICS_AND_PROMO_KEY`) — все seller-analytics-ручки;
- `tariffs_api_key_env` (default `WB_STAT`) — common-api тарифы;
- `balance_api_key_env` (default `WB_API_KEY`) — finance-api баланс.

`WB_STAT` на балансе получает **403** `scope is not allowed for this resource`;
403 не расходует лимитер (scope-проверка до rate-limit) и не ретраится.

---

## 2. Гвозди (проверено живьём 2026-12-12)

1. **`paid_storage/download` — гигантский поток без пагинации.** 8 дней ≈
   ≥1.27 ГБ / ≥2.45 млн строк. Нельзя `json.Unmarshal` в память и нельзя
   резать по offset. Решение: `wb.GetRawStream` (тело как `io.ReadCloser`) +
   `json.Decoder` по элементам top-level массива, запись батчами 5000 в
   UNLOGGED staging через `COPY`. `http.Client.Timeout` в CLI — 30 минут
   (таймаут покрывает чтение тела).
2. **Дедуп `paid_storage` по ключу запрещён.** Кандидат
   `date+giId+nmId+chrtId+barcode+calcType` не уникален: до 13 строк на ключ,
   есть полные дубли (232 739 групп). Различие — партии/склады, которые API
   сводит в `officeId=0`/`warehouse="Склад WB РФ"`. Деньги считаются только
   `SUM(warehouse_price)` и `SUM(barcodes_count)` по разрезу
   `(date, original_date, nm_id, chrt_id, gi_id, calc_type, tariff_fix_date)`.
   Отрицательные `warehousePrice` — скидки по спецусловиям (`barcodesCount=0`),
   их нельзя отбрасывать: итог = сумма всех строк.
3. **Отчёт живёт 2 часа** (спека: acceptance/paid_storage). После `done` качать
   сразу. Повторный `create` за то же окно **не дедуплицируется** — создаёт
   новое задание. Журнал `money_report_tasks` (task_id, окно, статус,
   rows_loaded, error, downloaded_at) — основа будущего планировщика.
4. **Пустой период разными кодами:** `204` (item-returns, acceptance/paid_storage
   download) vs `200 {"data":{"reports":[],"total":0}}` (measurements,
   deductions). Guard «не затирать прошлое»: пустой поток/204 не вызывает
   replace окна; `total=0` не пишется. Для item-returns `204` — ещё и «offset
   за пределами count».
5. **`limit=1001` у warehouse-measurements не ошибка** — тихий кап до 1000.
   Клиент ориентируется на `len(reports)` и `total`, не на эхо `limit`.
6. **Лимиты жёсткие и разные:** paid_storage download / acceptance download /
   measurements / deductions — 1 запрос/мин; статусы — 1/5 с; returns — 1/мин
   при burst 10. 429 приходит с `X-RateLimit-Retry`/`X-RateLimit-Reset`
   (секунды); ждать ровно подсказку + ε (канон 10 попыток, ε=110 мс).
7. **`giId=0`** в paid_storage — сток без поставки, не ошибка; ключ с `giId=0`
   тоже дублируется.
8. **Числа:** paid_storage — обычные JSON-числа; тарифы — **все строки**;
   баланс — JSON-числа. Наивный общий декодер сломается.
9. **`tariffFixDate=""`** — пустая строка, не `null`; в агрегате хранится `''`
   (PK не может содержать NULL).
10. **Acceptance (проба 2025: 9 окон, 39 842 строки):** 7 полей ровно по
    спеке; `subjectName` может быть `""`; `total` — JSON-число и **бывает
    отрицательным**; пагинации нет. `204` определяется **по коду** (наблюдался
    204 с `content-type: application/json; charset=utf-8`). Ключ
    `incomeId+nmID+shkCreateDate+giCreateDate` НЕ уникален: 14 дублей в январе
    2025 — пары `total` +X/−X при идентичных остальных полях. С добавлением
    `total` ключ уникален (39 842/39 842). Поэтому UNIQUE по 5 полям, пары ±
    сохраняются обеими строками, отрицательные `total` не отбрасываются;
    полный дубль (5 полей) — upsert. Replace по окну-источнику
    (`source_from/source_to`) остаётся для идемпотентности прогонов.
11. **Тарифы:** обёртка `{"response":{"data":{...}}}`; три разделителя в одном
    API — запятая (`"78,2"`), точка (`palletStorageValueExpr: "12.65"`) и
    пробел-тысячи (`"1 046"`); маркер отсутствия — `"-"` (только box).
    `null` не встречался. `warehouseId` нет нигде; вселенные складов разные
    (box 26, pallet 11, return 52). В return есть синтетическая строка
    **«Базовые тарифы»** — не склад, `is_baseline=true`. `date` вне периода →
    `200` с пустым `warehouseList` (загрузчик трактует это как ошибку снапшота:
    старый не заменяется). Маркер **«не принимает»** (48 значений в return) —
    известный ответ WB, не аномалия: `Raw` сохраняется, `numeric` NULL,
    downloader пишет warning в progress.
12. **Баланс** — одно текущее значение, истории API не отдаёт. `for_withdraw`
    может быть целым `0`. Finance-ключ обязателен; запрос идёт
    `GetWithFinanceKey` (как sales-reports), а не обычным `Get`.
13. **item-returns:** ключ `srid` (shkId НЕ уникален); `completedDt`/
    `readyToReturnDt` живьём `"ГГГГ-ММ-ДД ЧЧ:ММ:СС"` (пробел, без TZ), в спеке
    с `T` — парсер принимает оба; `returnReason` живьём отсутствует.
14. **deductions:** при широком окне (2021+) в начале идут дегенеративные
    строки `nmId=0`, все строки пустые, `bonusSumm=0` — не ошибка.
    Сортировка фиксирована `dtBonus asc` ради стабильной пагинации.
15. **`originalDate != date`** в проверенном окне не встречалось, но поле
    входит в PK агрегата: при перерасчёте это отдельная строка, иначе
    потерялась бы семантика.
16. **Returns — два прохода по одному окну:** сначала `status=active`, затем
    `status=archive` (окно одинаковое, `days`, не шире). Оба набора пишутся
    upsert'ом по `srid`.
17. **Watermark measurements/deductions:** таблица пуста → `dateFrom` не
    передаётся (полный прогон с первых данных); непуста → `dateFrom =
    max(dt)/max(dt_bonus) − 7 дней` перекрытия в формате
    `YYYY-MM-DDT00:00:00Z`. `--full-archive` форсит полный
    прогон. Перекрытие дозабирает поздно пришедшие/пересчитанные строки.
18. **Дедуп create по окну:** если окно `report_type+date_from+date_to` уже
    скачано успешно (`done`, `error=''`) менее 24 ч назад, часть пропускается
    с progress-сообщением (не ошибка) — create у WB не дедуплицируется, отчёт
    живёт 2 часа.
19. **Журнал `downloaded_at`** ставится только при успешном завершении
    (`status=done` И `error=''`). При сбое пишется `status='error'` с текстом,
    `downloaded_at` остаётся NULL.
20. **200 с пустым/обрезанным телом — ошибка части**, не «пустой отчёт».
    Легитимная пустота: `204` у task-flow-ручек или `200` с `[]`/`total:0` у
    plain-ручек. `total=0` при уже собранных строках — warning «полнота не
    проверена», а не «записей нет».
21. **Staging-инвариант:** перед агрегацией окна проверяется, что в staging нет
    строк вне окна (`date NOT BETWEEN`); при нарушении часть падает, durable не
    трогается. После сбойного окна staging очищается.
22. **Live-прогон** держит session-level advisory lock на отдельном соединении
    (`WVB0RUNL`); второй прогон получает ошибку «уже идёт прогон». Это не
    транзакционный lock батчей (`WVB0MONY`). Пул live-прогона поднимает
    `statement_timeout` до 30 минут (окно storage).
23. **`dateFrom`/`dateTo` WHM/deductions — `format: date-time`, иначе 400.**
    Спека (`12-reports.yaml:934-940`, `:1025-1031` для `dateFrom`;
    `:941-948`, `:1032-1038` для `dateTo`) объявляет оба как date-time; живьём:
    `dateTo=2026-12-11` → `400 {"detail":"invalid parameter:
    dateTo","origin":"dimension-penalty"}`, а `2026-12-11T23:59:59Z` → 200;
    `dateFrom=2026-12-06` → 400 «invalid parameter: dateFrom» (ночи 15–16.12,
    issue #8), а `2026-12-06T00:00:00Z` → 200 (проба 16.12). Загрузчик передаёт
    начало/конец дня UTC (`YYYY-MM-DDT00:00:00Z` / `T23:59:59Z`). У item-returns
    / acceptance / paid_storage `dateTo` — DATE, их формат не меняется.
24. **`width/length/height` WHM — дробные, не int.** Живьём `28.5` см (на
    первых 1000 строках разведки были целые — не гарантия). Поля `float64`,
    колонки `DOUBLE PRECISION NOT NULL DEFAULT 0`; уже созданная INTEGER-схема
    мигрируется идемпотентными `ALTER TABLE ... TYPE DOUBLE PRECISION USING
    col::double precision` (каждый ALTER отдельным Exec, повтор безопасен).

---

## 3. Схема БД

### RAW (`public`)

| Таблица | Ключ | Назначение |
|---------|------|-----------|
| `money_report_tasks` | `task_id` | журнал заданий task-flow: report_type, date_from/date_to, status, created_at/updated_at/downloaded_at, rows_loaded, error |
| `acceptance_report_rows` | `id BIGSERIAL` + unique `(income_id,nm_id,shk_create_date,gi_create_date,total)` | операции приёмки; пары ± обе сохраняются, полный дубль — upsert; `source_from/source_to` — окно-источник (replace) |
| `warehouse_measurements` | `dim_id` | замеры склада: nm_id, объём, Ш×Д×В (`DOUBLE PRECISION` — бывают дробные), photo_urls TEXT[], dt |
| `deductions` | `id BIGSERIAL` + unique `(dt_bonus,nm_id,old_shk_id,new_shk_id,bonus_summ)` | подмены/невложения, photo_urls |
| `item_returns` | `srid` | возвраты: статус, тип, ПВЗ, даты (order DATE; completed/expired/ready TIMESTAMP), kiz/return_reason nullable |
| `tariff_box_snapshots` | `(snapshot_date, warehouse_name)` | 9 тарифов box × (raw TEXT + numeric DOUBLE PRECISION), geo_name, currency, dt_next_box, dt_till_max |
| `tariff_pallet_snapshots` | `(snapshot_date, warehouse_name)` | 5 тарифов pallet × raw+numeric |
| `tariff_return_snapshots` | `(snapshot_date, warehouse_name)` | 10 тарифов return × raw+numeric, `is_baseline`, три dt_next_delivery_dump* |
| `account_balance_snapshots` | `snapshot_ts` | currency, current, for_withdraw |

### ANALYTICAL (`analytical.`)

| Таблица | Ключ | Назначение |
|---------|------|-----------|
| `analytical.paid_storage_daily` | `(date, original_date, nm_id, chrt_id, gi_id, calc_type, tariff_fix_date)` | агрегат: `warehouse_price_sum`, `barcodes_count_sum`, `rows_count` |
| `paid_storage_staging` (UNLOGGED) | — | поток сырых строк до агрегации; очищается `TRUNCATE` в начале части `storage` |

`paid_storage_staging` — приватный буфер прогона, не витрина: частичные строки
прошлого сбоя не должны попасть в агрегат, поэтому старт части всегда
`TRUNCATE`. `ReplacePaidStorageWindow` в одной транзакции: проверка «staging за
окно непуст» → проверка «нет строк вне окна» (`date NOT BETWEEN`; иначе
ошибка, durable не трогается) → `DELETE` окна из durable →
`INSERT ... SELECT SUM GROUP BY` → `DELETE` окна из staging. Пустое окно —
ошибка. После сбойного окна downloader очищает staging, чтобы частичные строки
не утекли в следующее окно.

Все DDL — только `CREATE ... IF NOT EXISTS` (прод не дропает существующие
таблицы/индексы). UNIQUE acceptance-ключа создаётся `CREATE UNIQUE INDEX IF
NOT EXISTS`; старый 4-полевой индекс не дропается (в проде домен ещё не
применялся).

Даты хранятся строгими типами: `DATE` / `TIMESTAMP` / `TIMESTAMPTZ`, а не
TEXT (m1 waiver: принято, строже и валидирует данные на входе).
Advisory-ключ домена — `0x575642304D4F4E59` («WVB0MONY»), не пересекается с
finreports/contentdirs/contentdict. Чанк multi-row INSERT — 500; staging —
`COPY`.

---

## 4. Стратегии окон, инкрементов, бэкфилла

- **Ночной инкремент:** `days: 8` (окно в 8 дней, заканчивается вчера, МСК).
  `storage` режется на окна ≤8 дней (одно окно), `acceptance` — ≤31 дня (одно
  окно); `measurements`/`deductions` дополнительно сужаются watermark'ом
  (max−7 дней), `returns` идут за те же 8 дней двумя статусами.
- **Период:** `--from/--to` (YYYY-MM-DD или RFC3339) главнее `--days`;
  `--days` заканчивается вчера. Валидация периода — до первого API-вызова.
- **Бэкфилл:** `--from 2026-01-01 --to 2026-06-30 --only storage` — загрузчик
  сам нарежет на 8-дневные окна; каждое окно заменяется отдельно. Сбой окна не
  отменяет остальные: ошибка копится в `Result.Errors`, exit code 1, но
  успешные окна записаны. Повторный прогон идемпотентен (replace по окну).
- **Инкремент measurements/deductions:** пустая таблица → полный прогон
  (`dateFrom` не передаётся); непустая → `max(dt)/max(dt_bonus) − 7 дней`.
  `--full-archive` форсит полный прогон; returns — `dateFrom=2020-01-01`
  (раньше данных нет; `dateFrom` обязателен). Для storage/acceptance/tariffs/
  balance флаг не влияет.
- **Дедуп create:** окно, успешно скачанное менее 24 ч назад, пропускается
  (`HasDownloadedWindow`), чтобы не плодить задания и не жечь лимит 1/мин.
  `--full-archive` на дедуп не влияет.
- **Snapshots:** тарифы — 3 вызова в сутки на дату прогона (МСК), замена
  снапшота этой даты; баланс — одна строка на момент прогона. Пагинации нет,
  повтор безопасен (PK/upsert).
- **Порядок частей** канонический: storage → acceptance → measurements →
  deductions → returns → tariffs → balance; `--only` сохраняет этот порядок.
- **Планировщик (future):** `money_report_tasks` даёт окно → taskId → status;
  TTL 2 часа и отсутствие дедупа create требуют вести журнал. Дедуп по окну
  <24 ч уже реализован; более умный планировщик (очередь, бэкфилл-приоритеты)
  — отдельная задача.

---

## 4b. Принятые допущения (waivers)

- **W8 — acceptance stale-окна:** отчёт об операциях приёмки трактуется как
  append-only. Если WB задним числом изменит строки уже скачанного окна, загрузчик
  этого не увидит (дедуп create <24 ч и replace только по текущему окну).
  Коррекции прошлых окон — ручной reconcile: `--from/--to --only acceptance` с
  отключённым дедупом (например, окно старше 24 ч) или прямая перезапись окна.
  Дешёвого способа обнаружить stale-окно без перезапроса всех окон нет,
  поэтому кодовой починки нет.
- **m1 — типы дат:** вместо TEXT используются `DATE`/`TIMESTAMP`/`TIMESTAMPTZ`.
  Принято как более строгий вариант: невалидная дата падает на входе, а не
  живёт мусором в БД.
- **m4 — нераспознанные числа тарифов:** Raw сохраняется, numeric NULL,
  downloader пишет warning в progress (виден с `--verbose`), прогон не падает.

---

## 5. CLI и проверки

```bash
# mock: MockSource + DiscardWriter, нет API и БД
go run ./cmd/data-downloaders/download-wb-money-reports-v2 --mock

# dry-run: реальный API, DiscardWriter, БД/схема не открываются
go run ./cmd/data-downloaders/download-wb-money-reports-v2 \
  --config cmd/.configs/download-all/download-wb-money-reports-v2-PG.yaml \
  --dry-run --only tariffs,balance

# прод (только пользователь): всё, days=2
go run ./cmd/... --config cmd/.configs/download-all/download-wb-money-reports-v2-PG.yaml

# тест-БД
go run ./cmd/... --config ... --pg-database wb_data_test
```

Гарды: `--mock` не открывает ни API, ни БД; `--dry-run` не открывает БД и не
создаёт схему; live проверяет `storage.pg_database` и ambient `PGDATABASE`
(must match), затем `VerifyDatabase(current_database())`. Exit 1 при
`res.Errors > 0`.

Проверки:

```bash
go build ./... && go vet ./...
go test ./pkg/moneyreports/ ./pkg/wb/
WB_TEST_PG=1 PG_PWD=... go test ./pkg/storage/postgres/ -run 'TestPgMoneyReports' -v
golangci-lint run --new ./...
```

---

## 6. Слои и границы

- RAW — `public`: сырьё и снапшоты, без витрин.
- ANALYTICAL — `analytical.paid_storage_daily`: единственный производный
  агрегат домена (деньги по SKU/дню). Остальные ручки — сырьё/снапшоты.
- RECOMMENDATION — не создаётся (вне задачи).
- Встроен в основной ночной прогон VPS2 `download-all-v2.sh` (Phase 6c,
  после справочников, перед PG Maintenance): окно 8 дней из YAML, строго
  последовательно — общие вёдра 1 req/min; первый прогон добирает архив
  замеров/удержаний watermark'ом (~45 мин), поэтому фаза в конце ночи.
  Mac `download-all.sh` пока не вписан (решение владельца 12.12); промо-скрипты
  домен не трогает.
- Не трогает `pkg/finreports`/его таблицы, SQLite и write-ручки WB.

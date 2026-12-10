# MPStats Ozon Niche Benchmark v2 — этапы O1–O5

Рыночный бенчмарк **ниш Ozon** из внешней аналитики MPStats.io
(REST `analytics/v1/oz`). Зеркало WB-контура `download-mpstats-wb-subject-v2`,
но на Ozon-спеках: `/niche/*` вместо `/subject/*`, категорийный контур O4 —
`/category/list|niches|by_date|sellers`.

## Что пишет

Отдельная **Ozon-БД** (`ozon_data_prod`), схема `raw` (канон poncho-oz
`docs/db-layers.md`; префикс `ozon_mpstats_`):

| Таблица | Источник | Гранулярность |
|---|---|---|
| `raw.ozon_mpstats_niches` | `POST /niche/list` | справочник ниш, снимок на `snapshot_date` |
| `raw.ozon_mpstats_niche_subjects` | `GET /niche/{id}` → `wb_subjects` | мост ниша ↔ WB-предмет (`subject_id`) |
| `raw.ozon_mpstats_niche_daily` | `POST /niche/by_date` | `niche_id × period_date` (`group_by: day|week|month`; week — начало недели) |
| `raw.ozon_mpstats_niche_items` | `POST /niche/items` | топ товаров на `snapshot_date` |
| `raw.ozon_mpstats_niche_sellers` | `POST /niche/sellers` | топ-200 продавцов на `snapshot_date` |
| `raw.ozon_mpstats_niche_keywords` | `POST /niche/keywords` | топ-`top_keywords` фраз на `snapshot_date`; снапшот той же даты заменяется целиком |
| `raw.ozon_mpstats_categories` | `POST /category/list` | справочник категорий, «последний срез» + TTL; ключ — путь, числового id нет |
| `raw.ozon_mpstats_niche_categories` | `POST /category/niches` | мост категория→ниши: все ниши с долями вклада, история по `snapshot_date` |
| `raw.ozon_mpstats_category_daily` | `POST /category/by_date` | недельные бакеты категории (`coverage_days` + `window_*`, upsert не уменьшает покрытие) |
| `raw.ozon_mpstats_category_sellers` | `POST /category/sellers` | топ-200 продавцов категории на `snapshot_date` (replace области) |
| `raw.ozon_mpstats_keyword_frequency` | `GET /keywords/frequency` | ряд частотности слова: `(keyword, date)`, недельный шаг |
| `raw.ozon_mpstats_item_keywords` | `GET /items/{id}/keywords` | слова SKU на `snapshot_date` + `positions JSONB` по окну (replace области) |
| `analytics.ozon_item_keyword_position_daily` | view над `item_keywords` | позиция слова на дату: `(nm_id, snapshot_date, query, date, position)`, только ненулевые |
| `raw.ozon_mpstats_runs` | журнал прогона | полнота среза, машинно проверяемая |

## Семантика ниш

- **fbs НЕ передаётся** (решение владельца 09.12): на Ozon FBO-данные настоящие,
  `fbs=1` — норма только WB.
- Окно `[d2−(window_days−1), d2]`, `d2` = вчера (МСК); «сегодня» не передаётся.
- `by_date`: `period_date` — **начало** периода (для `group_by: week` —
  понедельник: live 11-09, 11-16, …, 12-07), **не конец**. Края окна частичные:
  окно 11-11…12-08 даёт неполные недели 11-09…11-15 и 12-07…12-08, поэтому
  `sum()` по строкам ≠ ровно сумма за окно — для точного окна `group_by: day`
  или клиппинг периодов. `sales`/`revenue` — потоки (суммировать по окну можно),
  `items`/`balance`/`avg_price`/`rating` — снапшот-на-период.
- `items`: строки — агрегаты «на `snapshot_date`», окна соседних снапшотов
  перекрываются — `sum()` по `snapshot_date` **запрещён**.
- `sellers`: ручка отдаёт только **топ-200** продавцов по `revenue` (кап ручки;
  `total` и пагинации в ответе нет — 1 запрос на нишу). `position` — ранг за
  окно; **отсутствие строки вне топа ≠ 0**, ранг вне топа не хранится.
  `seller_id=0` — собственный продавец «Озон», легальная строка (live position=17).
- Метрики строки продавца — скоуп **ниши**: `items*`/`brands*`/`balance*` —
  снапшот на `d2` (по контракту ручки/WB-прецеденту; одной пробой не
  проверяется — гипотеза), `sales*`/`revenue*` — потоки окна. Суммировать
  продавцов по нишам и по окнам **нельзя** (окна перекрываются).
  `ogrn` — 13 цифр (ЮЛ) / 15 (ИП), `''` = нет данных, не уникален;
  `seller_id` — id продавца Ozon, **не** `supplier_id` WB.
- Доля продавца: сырьё — `seller.revenue` (окно 28д) и
  `raw.ozon_mpstats_niche_daily.revenue`. **На недельных данных O1 доля —
  грубый прокси**: `period_date` — начало недели, сумма недель с началом в
  окне (`period_date BETWEEN snapshot_date-27 AND snapshot_date`) покрывает
  другое 28-дневное окно (сдвиг 5 дней); точный знаменатель требует дневной
  гранулярности `by_date` (O1.1). `summary`/топ-200 знаменателем запрещены.
- `graph*` (4 массива дневной динамики; сумма = соответствующей скалярной
  метрике) — только в `raw`. `rating`/`comments` — семантика провайдером не
  описана (гипотеза; live 0..5 / дробное среднее).
- `keywords`: ручка отдаёт **до 5000** запросов (`total`/пагинации нет —
  live-наблюдение; в спеке кап не описан), порядок `count desc`. Хранится
  только топ-`top_keywords` (default 1000, кап 5000 — тогда хранится весь
  кап), поэтому **отсутствие фразы ≠ 0**: она ниже среза или отсечена капом.
  `count`/`wb_count` — внутреннее окно MPStats на `snapshot_date` (`d2`);
  `d1` на них **не влияет**. `items_count` — товаров ниши по фразе **за окно
  вызова** `[period_start, period_end]` (зависит от `d1`). `efficiency =
  count/items_count` — метрика того же окна; хранится **каноническое значение
  из ответа** (API округляет не HALF_UP — 53/5000 строк расходятся с
  `round(count/items_count, 2)` на 0.01), локально не пересчитывать.
  `wb_count` — другая шкала, `0` валиден (~10%). `words[]` (леммы/формы,
  78% объёма ответа) **не хранится** — морфология из БД не восстанавливается.
  `sum()` по `snapshot_date` и суммирование фразы по нишам **запрещены**
  (снапшоты; шкалы/метрики привязаны к нише). Снапшоты **разных дат**
  append-only; снапшот **той же даты** заменяется целиком атомарно
  (DELETE+INSERT в одной транзакции) — строки, выпавшие из топа, не
  накапливаются, а пустой ответ снапшот не затирает. Покрытие среза:
  топ-1000 = 75.31% Σ`count` **возвращённых 5000** (не всей ниши!), топ-2000
  = 85.91% (проба 09.12, ниша 7530). Дрейф live↔спека: в примере спеки
  `/niche/keywords` есть `query_cluster` и нет `efficiency`; live — наоборот
  (`efficiency` 5000/5000, `query_cluster` нет). Источник истины — live.
- Мост `niche_subjects` не мержит домены: это связь по общему ключу
  `subject_id` (`public.cards.subject_id` в WB-базе); кросс-БД join не нужен.

## Категорийный контур O4

Четыре фазы: `categories_list` → `niche_categories` → `category_daily` +
`category_sellers` (пара окна доли не разлучается — резолвер fail-fast).

- **C1 `categories_list`** — `/category/list`, плоский справочник из 6303
  путей (проба 10.12). Числового id нет: ключ — `category_path`; переименование
  = новый путь, старый остаётся «мёртвым» (выборки только по
  `MAX(snapshot_date)`). TTL `categories_ttl_days` (default 7, по `updated_at`);
  `--refresh-categories` — принудительно. Гарды: пустой ответ / все пути
  пустые / сокращение >50% против прошлого среза — ошибка и **никакой записи**
  (частичный ответ не затирает словарь).
- **C2 `niche_categories`** — мост категория→ниши. Область = **все
  предки-префиксы путей фокуса ниш, присутствующие в справочнике** (сам путь
  ниши — всегда) **∪ `category_allowlist`** (обязательно: иначе у категории нет
  знаменателя доли). Для ниш 7530/7545 это ровно **7 путей** (проба); каждый
  allowlist-путь добавляет один. TTL у моста **нет**: срез на `d2` пишется
  каждый прогон (история — по `snapshot_date`; повторный прогон той же даты
  заменяет срез атомарно). Ручка возвращает **все ниши категории с долями
  вклада** (28…303 строки на путь — зависит от ширины), Σ`revenue` строк =
  выручка категории за окно, Σ`revenue_percent` ≈ 100. Метрики строки
  **привязаны к запрошенному path**: одна ниша в разных категориях имеет разный
  `revenue` — `sum()` по `niche_id` между категориями **запрещён** (COMMENT).
  Дубли `niche_id` и пустой ответ — ошибка прогона (срез не заменяется).
- **C3 `category_daily` + `category_sellers`** — фокус = топ
  `max_categories` (default 200) по Σ`revenue` связей моста **этого** прогона
  (иначе — последний срез из БД), `category_allowlist` добавляется в конец с
  `Weight=0`. `--limit-categories N` (смоук) обрезает и область моста, и фокус.

Недельные бакеты `category_daily` (`groupBy` жёстко `week` — связывающее
решение O4; `mpstats.group_by` сюда не протекает):

- Бакеты выровнены по **понедельникам**; значения бакета **клипаются окном
  `[d1,d2]`** (проба: ведущий бакет 20.34 млрд → 7.67 млрд при сдвиге `d1`).
  Поэтому храним `coverage_days` (1..7) и `window_d1/window_d2` (окно, давшее
  текущее значение); фактический диапазон = `[GREATEST(period_date, window_d1),
  LEAST(period_date+6, window_d2)]`.
- Upsert **не уменьшает покрытие** (`WHERE EXCLUDED.coverage_days >=
  существующего`): ежедневный скользящий `d1` не превращает сохранённую неделю
  в огрызок. Равное покрытие перезаписывается (коррекции API), меньшее —
  игнорируется. Backfill старым окном на непустой таблице молча игнорируется —
  только чистая таблица или ручной `DELETE`.
- **Знаменатель 28-дневной доли — НЕ эта таблица и НЕ `list.revenue`, а
  Σ`revenue` моста того же `(category_path, snapshot_date)`.** Накопленная
  `category_daily` намеренно хранит полные недели: Σ по окну = 27 + ISODOW(d1)
  дней (29..34), а не 28. Σ бакетов **сырого ответа** одного вызова = выручка
  окна до рубля (проверено: 54 870 779 870). `list.revenue` ×2.0–2.6 — другое
  внутреннее окно.
- `sales`/`revenue` — потоки (суммировать по окну можно), `items`/`balance`/
  `avg_price`/`rating` — снапшот-на-период. Чистый недельный ряд —
  `coverage_days = 7`; смешивать строки с разным покрытием в одну сумму нельзя.
  У 3 новейших недель `estimated=0` — оценка не готова, не ноль-метрика.

`category_sellers`: ровно **200** строк (кап сервера; `total` в конверте нет),
`summary` не хранится (агрегат топ-200, не всей категории). Запись — **replace
области** `(category_path, snapshot_date)` (DELETE+INSERT в одной транзакции):
повторный прогон той же даты не оставляет >200 строк при сдвиге топ-200.
`ogrn` пустой = нет данных (15/200), не уникален. Скоуп строки — категория
(гипотеза по контракту/WB-прецеденту, одной пробой не доказан): до
подтверждения «долю в категории» как проверенный факт не публиковать.

## Семантика поиска O5 (фазы `keyword_frequency` и `item_keywords`)

Две фазы поверх готового нишевого контура; обе — GET-ручки без AG-Grid.
Прод-дефолт `niches_keywords` включает их в **ежедневный крон** (нишевые фазы
+ D1/D2); фактическая перекачка — по TTL 7д, то есть раз в неделю (паритет с
WB: окно 28 дней, без 96% повторов). `niches_only` — тот же крон без O5;
`catchup` = C-блок O4 + D-блок O5; `full`/`full_winter` — все 10 фаз;
`keywords_only` (dev) — дешёвый смоук одних D-фаз. `--refresh-keywords`
обходит обе TTL (нужен для повторного прогона проверки).

### D1 `keyword_frequency`

- `GET /keywords/frequency?keyword=…` — **вся глубина ряда слова одним
  массивом** `{date, frequency}`; окна `d1/d2` у ручки нет. Ряд **недельный**
  (точки по понедельникам; проба 10.12: 148 точек, 2024-02-12…2026-12-07 —
  кап глубины провайдера, «вся история слова» не утверждается).
- **Seed** = `keywords_watchlist` (yaml ∪ `--allow-word`) первыми, затем
  автотопы: топ-`keyword_seed_top_per_niche` (25) слов **каждой** ниши фокуса.
  Отсечка `top_per_niche` применяется в ОБОИХ seed-путях: если
  `niche_keywords` качалась в этом прогоне — из памяти (до 1000 слов/нишу,
  функция сама ранжирует и режет), иначе — SQL `rn <= $1` по последнему
  срезу. Обход ниш — round-robin по рангам (ранг 1 всех ниш, потом ранг 2…),
  чтобы кап не выкинул нишу целиком. Слова нормализуются `lower+trim`.
- **Привязка «слово→ниша» не сохраняется**: после round-robin/дедупа это
  общий список слов, а ручка глобальна по слову (живой срез 2026-12-08:
  2000 строк 2 ниш = 1511 уникальных слов, 489 из них пересекают ниши).
  `count` из `niche_keywords` — шкала провайдера (у части слов глобальная, у
  части разная между нишами) — сравнивать между нишами нельзя, только
  ранжировать внутри ниши.
- **TTL** — по `MAX(fetched_at)`, **не** по `MAX(date)`: свежая точка может
  отставать на несколько дней (недельный шаг) — это норма. Пустой ответ не
  двигает `fetched_at` (строк нет) → слово остаётся протухшим.
- `frequency` nullable: `null ≠ 0`. Точки перезаписываются upsert-ом, выпавшие
  из ответа **не удаляются** (накопленная серия может быть длиннее ответа).
- Дрейф шага/дня недели — лог-warning (данные валидны; повод пересмотреть TTL).

### D2 `item_keywords`

- `GET /items/{id}/keywords?d1&d2` — **голый массив**
  `{query, count, total, avg_position, positions}`, без конверта и
  **без пагинации** (проба: 330 строк одним ответом). `d1/d2` передаются
  **всегда явно**: дефолтное окно ручки — 30/31 день и не совпадает с окном
  конвейера (28); пустые даты — ошибка до HTTP.
- **Фокус-SKU** = топ-`item_keywords_top_skus` (100) по `MAX(revenue)`
  последнего снапшота `niche_items` **каждой** ниши фокуса (`MAX`, не `SUM`:
  один товар в нескольких нишах) + `item_keywords_sku_allowlist`/`--allow-sku`
  в конец с `Weight=0`. Если `niche_items` качалась в этом прогоне — фокус из
  памяти, иначе из БД (пути эквивалентны). Вес — эвристика выбора, не
  хранится; revenue относится к окну вызова `[d1,d2]` (в `niche_items` окно не
  хранится) — при смене `window_days` веса срезов несопоставимы.
- **TTL** — по `MAX(updated_at)` (маркер съёмки), **не** по `snapshot_date`:
  при `--date`-бэкфилле дата снапшота уходит в прошлое и TTL по ней давал бы
  вечную протухлость.
- `positions` — массив по дням окна: число или `null`; **`null` = слова не
  было в выдаче в этот день** (sparse, `null ≠ 0`), длина = `d2−d1+1`.
  Дат в ответе нет — окно хранится в строке (`window_d1/window_d2`);
  `index 0 = d1` доказан 10.12 (сдвиг окна на день: `A[1:] == B[:-1]` у
  326/326 общих query). `positions` — **JSONB**: null-элементы хранятся без
  искажений, `positions_len` — длина массива.
- `avg_position` — **каноническое значение ответа** (`floor(mean(ненулевых))`),
  локально не пересчитывается. `count` — внутренний индекс MPStats, НЕ
  показы/дни; в ответе **не отсортирован** — `rank` (1 = лидер) наша
  сортировка `count desc` (tie `query`). `total` в пробах всегда 0 —
  семантика не описана, не интерпретировать.
- `words_total` = число строк ответа SKU; пагинации и `total` у ручки нет →
  **полноту проверить нельзя**; ровно 500/1000/2000 строк — лог-warning
  «возможно, обрезано». Отсутствие слова в срезе ≠ 0.
- Срез области `(nm_id, snapshot_date)` заменяется **целиком** (DELETE+INSERT
  в одной транзакции); пустой ответ срез не затирает; снапшоты других дат
  append-only. `sum()`/`avg()` по `snapshot_date` запрещены (окна
  перекрываются).
- **Дневного потока видимости нет**: Ozon не отдаёт `data.dates`;
  `/items/{id}/search_stats` — 8 скаляров за период, не ряд (кандидат O6).

### View `analytics.ozon_item_keyword_position_daily`

Схема — **`analytics`**: это существующий аналитический слой Ozon-БД
(`ensureOzonSchemas` создаёт `raw/analytics/recs/cfg/ops`). Схемы
`analytical` в Ozon-БД **нет** — view в ней ронял `InitSchema` (блокер аудита
B1); в WB-базе аналитический слой исторически называется `analytical`
(ср. `analytical.certificate_validity`), но это другая база.

Разворот `positions` через `jsonb_array_elements ... WITH ORDINALITY`, только
ненулевые элементы; `date = window_d1 + ord − 1` (index 0 = d1, §6.0).
Строка — `(nm_id, snapshot_date, query, date, position)`; сверка:
`count(view) = Σ NonNil(positions)` по тем же снапшотам. Сырьё остаётся JSONB
(состав элементов не контракт, null сохраняется). Грант SELECT — роли
`mcp_ro` (env `ANALYTICAL_RO_ROLES`) на `analytics.ozon_item_keyword_position_daily`.

### Отличия от WB-этапа P5

| WB | Ozon O5 |
|---|---|
| `/items/{id}/keywords` — AG-Grid, пагинация `item_keywords_max_pages` | **пагинации нет**: 1 запрос на SKU, `max_pages` в конфиге отсутствует |
| конверт `{data:{dates{}, words[]}}`, дневной поток видимости | голый массив; `data.dates` нет — таблицы `item_visibility_daily` нет |
| позиции — отдельная таблица `mpstats_item_keyword_positions` | `positions JSONB` в строке слова + view по дням |
| фокус по Σ`for_pay` из `public.operational_sales` (WB-БД) | своих продаж в Ozon-БД нет: фокус по `MAX(revenue)` `niche_items` (эвристика) |
| seed: топ-3 на предмет | seed: топ-25 на нишу, кап 200 слов (D1 ≈ 50 при 2 нишах) |
| TTL D2 по `snapshot_date` | TTL D2 по `updated_at` (бэкфилл не даёт вечной протухлости) |

### Конфиг и CLI O5

`keywords_max_words` (200), `keyword_seed_top_per_niche` (25),
`keywords_watchlist`, `keyword_frequency_ttl_days` (7),
`item_keywords_top_skus` (100), `item_keywords_ttl_days` (7),
`item_keywords_sku_allowlist`. Флаги: `--refresh-keywords`,
`--allow-word <слово>` (повторяемый), `--allow-sku <nm_id>` (повторяемый).

## Справочник ниш (TTL)

`mpstats.niches_ttl_days` (default 7): если `raw.ozon_mpstats_niches`
обновлялся после `now() − niches_ttl_days`, справочник НЕ перекачивается
(в журнале `niches_fresh=true`, `niches_loaded=0`). Флаг `--refresh-niches`
перекачивает принудительно. Полнота перекачки сверяется с `total`: недобор
(`niches_loaded < niches_total`) — ошибка прогона (exit 1), срез неполон.

## Журнал прогонов

`raw.ozon_mpstats_runs` — одна строка на прогон; `status`:
`ok` — без ошибок; `errors` — прогон дошёл, но были ошибки ниш
(`errors > 0`, exit 1); `failed` — прогон прерван (квота/сеть/отмена ctx),
текст причины в `error`. Счётчики строк: `bridge_rows`, `daily_rows`,
`item_rows`, `seller_rows`, `keyword_rows` (записанное топ-N число фраз),
а также O4: `categories_rows`, `niche_category_rows`, `category_daily_rows`,
`category_seller_rows`; O5: `keyword_words` (слов D1 перекачано; TTL-скипы
не считаются), `keyword_freq_rows` (точек ряда записано),
`item_keyword_skus`, `item_keyword_rows` (слов D2 записано),
`item_keyword_position_rows` (ненулевых позиций в записанных массивах; в
пробе 1743/9240 = 19% — покрытие среза). `category_daily_rows` — **RowsAffected** (строки,
реально затронутые в БД): на первом прогоне окна совпадает с выкачанным,
далее ≤ выкачанного (строки с меньшим покрытием отклоняются WHERE-условием).
`categories_rows = 0` при TTL-скипе справочника — это норма (второй прогон
той же даты без `--refresh-categories`).

Схема выбрана осознанно: журнал лежит в `raw` рядом с фактами (зеркало
WB-ветки `mpstats_runs` в `public`), хотя канон poncho-oz отводит журналы
под `ops`. Плюс — один контур для чтения обоих маркетплейсов; цена —
расхождение с poncho-oz. Перенос в `ops` — отдельным решением до прод-прогона.

## Квоты

Один токен на WB и Ozon. Ozon-ветка жжёт свой пул `ozon_external`
(10 000/день) — с WB-прогоном за квоту не конкурирует.
Справочник ниш (4 377) ≈ 9 страниц; 2 фокус-ниши ≈ 12 запросов
(8 O1 + 2 продавцов + 2 keywords). Категорийный блок O4 при N путях области:
1 (справочник категорий, TTL) + 3N (мост + daily + sellers). Сегодня N = 7
(предки ниш 7530/7545) → **22 запроса** (мост по 17–20 с ≈ 2 мин); при
`max_categories = 200` — 601 запрос (6% суточной квоты, ~3 ч). `catchup`-прогон
дополнительно тянет справочник ниш (~9 страниц) и 2 `NicheInfo` ≈ 33 запроса.

Блок D O5: **1 GET на слово D1** (≈50 слов при 2 нишах × 25, не зависит от
seed-пути) + **1 GET на SKU D2** (100 SKU) ≈ **150 запросов** (~5 мин при
30/мин, 1.5% суточной квоты). `catchup` ≈ 150 (D) + 22 (C) ≈ **172**; полный
`--phases full` ≈ 185 (+ нишевый блок). При TTL 7д — 150/нед, ~650/мес.
O5 включён в ежедневный крон набором `niches_keywords` (прод-yaml default
с 10.12): O4-категории остаются ручными (`catchup`), O5-фазы исполняются
каждый прогон, но перекачиваются по TTL 7д (фактически раз в неделю).

## Запуск

Все команды — **из корня репозитория `poncho-ai`** (рядом лежит `poncho-oz`;
config лежит в каталоге утилиты, поэтому путь к нему указываем явно).

```bash
cd ~/dev/poncho-ai   # корень poncho-ai

# mock: ни API, ни БД
go run ./cmd/data-downloaders/download-mpstats-ozon-niche-v2 \
  --config cmd/data-downloaders/download-mpstats-ozon-niche-v2/config.yaml --mock

# реальный API в тестовую Ozon-БД: токен из poncho-ai/.env,
# креды PG_* — из соседнего poncho-oz/.env
set -a; . ./.env; . ../poncho-oz/.env; set +a
go run ./cmd/data-downloaders/download-mpstats-ozon-niche-v2 \
  --config cmd/data-downloaders/download-mpstats-ozon-niche-v2/config.yaml

# фокус-смоук на 1 нише
go run ./cmd/data-downloaders/download-mpstats-ozon-niche-v2 \
  --config cmd/data-downloaders/download-mpstats-ozon-niche-v2/config.yaml --limit-niches 1

# принудительно перекачать справочник ниш мимо TTL
go run ./cmd/data-downloaders/download-mpstats-ozon-niche-v2 \
  --config cmd/data-downloaders/download-mpstats-ozon-niche-v2/config.yaml --refresh-niches

# O4: смоук категорийного контура (первые 2 пути моста и фокуса)
go run ./cmd/data-downloaders/download-mpstats-ozon-niche-v2 \
  --config cmd/data-downloaders/download-mpstats-ozon-niche-v2/config.yaml \
  --phases catchup --limit-categories 2 --refresh-categories

# O4: доп. категория фокуса (повторяемый флаг, добавляется к yaml)
go run ./cmd/data-downloaders/download-mpstats-ozon-niche-v2 \
  --config cmd/data-downloaders/download-mpstats-ozon-niche-v2/config.yaml \
  --allow-category "Одежда/Женская одежда"
```

Прод — `run-mpstats-ozon-niche-v2.sh` на VPS2 (креды Ozon-БД из
`poncho-oz/.env`, токен из `poncho-ai/.env`).

## Фазы

Реестр (10, зеркало WB): `niches_by_date`, `niche_items`, `niche_sellers`,
`niche_keywords`, `categories_list`, `niche_categories`, `category_daily`,
`category_sellers`, `keyword_frequency`, `item_keywords`. В O1–O3 исполняются
нишевые фазы (`niches_by_date`, `niche_items`, `niche_sellers`,
`niche_keywords`), в O4 — категорийные (`categories_list`, `niche_categories`,
`category_daily`, `category_sellers`), в O5 — семантические
(`keyword_frequency`, `item_keywords`). Зашитые наборы `catchup` и `positions`
скипают `niche_keywords`; `nofocus`/`nocategories` — исполняют (это их
заявленная семантика «всё, кроме категорий/фокуса»; зафиксировано тестом).

Набор `catchup` = **C-блок O4 + D-блок O5** (нишевые фазы скипнуты, O5-фазы
исполняются); прод-дефолт с 10.12 — `niches_keywords` (нишевые + O5), O4-блок
остаётся ручным до недели чистых прогонов. Резолвер фаз fail-fast: нескипнутая
фаза, которой нет в реестре исполнения, — ошибка до HTTP (закрывает класс
«full молча отработал 8 из 10»). `keywords_only` (dev yaml) — смоук только
D-фаз: всё остальное скипнуто.

Набор `positions` после O5 **реально исполняет D1/D2** (паритет с WB) и его
skip-список совпадает с `catchup` (оба скипают ровно четыре нишевые фазы:
`niches_by_date`, `niche_items`, `niche_sellers`, `niche_keywords`, — и
исполняют C+D). Это **осознанная эквивалентность**, а не случайное совпадение:
правишь один набор — обнови второй и тест. Прод-дефолт `niches_keywords`
тоже исполняет O5 (но без C-блока), а цену `positions`/`catchup`/`niches_keywords`
ограничивает TTL 7д (≈150 D-запросов не чаще раза в неделю на слово/SKU).

Квота и срез: `top_keywords` (default 1000) задаётся в `mpstats` обоих yaml
и флагом `--top-keywords`; топ режется по `count` локально (порядок ручки
`count desc` — live-наблюдение, не контракт спеки).

Наборы — в yaml (`mpstats.phases`): `default` + `sets`. `--phases <набор>`
из CLI; `full` зашит; опечатка — fail-fast до HTTP; пара
`category_daily`+`category_sellers` не разлучается.

## Фокус ниш

`mpstats.niche_allowlist` — список `niche_id`. Пусто = только справочник.
Текущий состав (09.12, зимний ассортимент): 7530 (жен. куртки/пуховики),
7545 (муж.). Расширяется правкой списка без изменения кода.

## Фокус категорий (O4)

`mpstats.max_categories` (default 200) — кап фокуса C3 по весу Σ`revenue`
связей моста. `mpstats.category_allowlist` — доп. пути категорий: добавляются
в конец с `Weight=0` (флагами `--allow-category <path>`, повторяемый; CLI
дополняет yaml). `--limit-categories N` — смоук: обрезает и область моста, и
фокус. Пути нормализуются (пробелы вокруг `/` схлопываются); путь вне
`/category/list` не отбрасывается — предупреждение в лог.

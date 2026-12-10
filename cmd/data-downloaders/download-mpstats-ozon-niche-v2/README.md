# MPStats Ozon Niche Benchmark v2 — этапы O1–O4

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
`category_seller_rows`. `category_daily_rows` — **RowsAffected** (строки,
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
`category_daily`, `category_sellers`); `keyword_frequency`/`item_keywords` —
O5. Зашитые наборы `catchup` и `positions` скипают `niche_keywords`;
`nofocus`/`nocategories` — исполняют (это их заявленная семантика «всё, кроме
категорий/фокуса»; зафиксировано тестом).

Набор `catchup` = **ровно C-блок O4** (все 4 категорийные фазы, нишевые
скипнуты) — после O4 он реально качает категории; прод-дефолт остаётся
`niches_only` до приёмки и первого ручного прод-прогона (включает владелец,
крон-скрипт не меняется).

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

# MPSTATS API — рабочий справочник (разведка 2026-12-04)

Источник рыночной аналитики WB/Ozon для будущего семейства загрузчиков poncho-ai.
Токен — только из `.env`: `MPSTATS_TOKEN`, `MPSTATS_MCP_BASE`, `MPSTATS_API_BASE`.

## Каналы доступа (два, один токен на оба)

1. **Классический REST** — `https://mpstats.io/api/` (+ внешняя аналитика
   `https://mpstats.io/api/analytics/v1/wb` и `.../v1/oz`). Заголовок
   `X-Mpstats-TOKEN`. Официальные OpenAPI 3.0-спеки лежат рядом:
   `analytics-wb.yaml` (182 пути), `analytics-oz.yaml` (125 путей) — канон,
   включая примеры ответов со всеми полями. Навигация по методам:
   `rest-endpoints.md`.
2. **MCP-шлюз** — stateless Streamable HTTP:
   `POST ${MPSTATS_MCP_BASE}?token=${MPSTATS_TOKEN}&tools=categories`,
   JSON-RPC 2.0 (`tools/call`). Сессия/initialize не нужны. Ответ — JSON
   (иногда SSE — брать содержимое строк `data:`); полезная нагрузка дважды
   упакована в `content[0].text`. Инвентарь инструментов: `mcp-tools.md`.

## Карта категорий MCP (12)

| Категория | Tools | Что это |
|---|---|---|
| `wb` | 19 | рыночная аналитика WB (категории, предметы, SKU, бренды, продавцы, поиск, похожие, склады, полки, сравнение периодов, AI-прогнозы) |
| `ozon` | 9 | рыночная аналитика Ozon (аналогичный набор: category/sku/brand/seller/compare + insights) |
| `lk_wb` | 33 | ЛИЧНЫЙ кабинет WB через MPSTATS (сводки, экономика, товары, остатки, лента продаж, «Рука на пульсе», теги, бренды, налоги) |
| `lk_ozon` | 6 | личный кабинет Ozon (overview, товары 109 колонок, RNP-воронка, динамика SKU) |
| `wbbidder` | 44 | реклама WB: чтение кампаний + ИЗМЕНЕНИЕ ставок/лимитов (write!) |
| `repricer` | 12 | реклайнеры цен: чтение + управление |
| `adtrack` | 17 | внешняя реклама/блогеры, свои трекинг-страницы |
| `ai_studio` | 8 | платная ИИ-генерация фото/видео |
| `studio_cards` | 20 | карточки MPSTATS Studio + A/B-тесты (read + write) |
| `account` | 3 | лимиты тарифа, бонусы, настройки действий |
| `reference` | 1 | `explain_fields` — реестр полей ответов |
| `skills` | 3 | библиотека готовых методик MPSTATS |

Загрузчикам разрешены только `wb`, `ozon`, `lk_wb`, `lk_ozon`, `account`,
`reference`. Категории `wbbidder`/`repricer`/`adtrack`/`ai_studio`/
`studio_cards` меняют ставки/цены/кампании/контент — вызывать вручную.

## Что реально доступно для загрузчиков (данные)

- **Товары категории/ниши/предмета** (`wb_category`, `ozon_category`,
  `wb_subject` + REST `POST /category/items`, `/subject/items`,
  `/niche/items`): 70+ метрик на товар — выручка (`revenue`, ₽, целые),
  продажи (`sales`, шт), оценки (`sales_estimated`), остатки
  (`balance`/`balance_fbs`), цены (final/basic/wallet/min/max/median/spp),
  комиссии (`commission_fbo`/`commission_fbs`, %), оборачиваемость
  (`turnover_days`), упущенная выручка (`lost_profit`), поисковая видимость
  (`search_visibility`, `search_words_count`), рейтинг/отзывы, история
  (`sku_first_date`), склады, габариты упаковки. Ozon-доп: `model_id`,
  `model_revenue`, `ozon_card_price`, `graph[]`.
- **Карточка SKU** (`wb_sku`, `ozon_sku` + REST `/items/{id}/...`): info/full,
  by_period, остатки по складам/размерам/цветам/регионам, продажи по складам,
  search_stats, keywords (+hourly), комментарии, faq, photos_history;
  Ozon — versions (снимки контента конкурента).
- **Сущности**: бренды/продавцы (`wb_brand`, `wb_seller` по supplier_id,
  `ozon_seller`), предметы (`wb_subjects_list` c AG-Grid фильтрами и метриками
  ниш), категории (`*_categories_search/children`), поиск (`wb_check_rates` —
  живая выдача WB до 500 позиций, 7 регионов, promoted/cpm).
- **Динамика и агрегаты**: by_date, trends, price_segmentation, compare
  периодов, geography, warehouses, AI-прогнозы/сезонность (category/subject).
- **Личные кабинеты** (`lk_*`): экономика кабинета, товары/остатки/лента,
  воронки RNP (показы/CTR/переходы/корзина/заказ — этого в WB API нет),
  расходы по статьям с/без СПП, еженедельные отчёты реализации.

## Лимиты/квоты тарифа (account_limits, живая проба)

```json
{"available":30000,"use":260,
 "available_wb_external":10000,"use_wb_external":252,
 "available_ozon_external":10000,"use_ozon_external":8}
```

30 000 запросов/день на токен, из них по 10 000 на внешнюю аналитику WB и
Ozon. REST-превышение → 429 + заголовок `Retry-After` (секунды). Проверять
`account_limits` перед массовыми прогонами.

## Готчи

- **Асинхронность 202**: тяжёлые отчёты (ЛК WB «Товары», characteristics-analysis)
  возвращают 202/`in_progress` — повторить тот же запрос позже
  (`lk_ozon_products` сам поллит и обычно отдаёт готовое за один вызов;
  `lk_wb_products` ждёт ~40 с, потом повтор через 20–60 с).
- **Пагинация**: MCP — `limit ≤ 500` + `start_row` + `next_start_row` в ответе;
  REST — AG-Grid `startRow/endRow` в body/query, окно ≤ 500, ответ эхом
  `startRow/endRow/total/data`. ЛК-инструменты — `start_row/end_row`, окно
  ≤ 100 (молча клампится с меткой `row_window_capped`).
- **Даты**: ISO `YYYY-MM-DD`; «сегодня» не передавать (сервер опустит до
  вчера); дефолт — последние 30 дней по вчера. RNP Ozon — история только 31
  день. ЛК WB compare принимает даты `ДД.ММ.ГГГГ` (как UI).
- **fbs**: всегда `fbs=1`. На WB `fbs=0` = почти пусто (WB скрыл остатки FBO
  с августа 2026, метрики считаются неверно). На Ozon FBO-данные настоящие,
  но у чистых FBS-продавцов будут нули.
- **Двойная упаковка run_tool**: `result.content[0].text` → JSON-массив
  `[{type:'text', text:'<данные>'}]` — парсить два уровня.
- **Дока**: корень `https://mpstats.io/integrations/docs/` — бот-стена (403);
  читаются `/integrations/docs/description/` (авторизация, коды) и
  `/integrations/docs/body-parameters/` (AG-Grid). Настоящая спецификация —
  Redoc UI `/integrations/analytics-wb` и `/integrations/analytics-oz`,
  сырые YAML: `/integrations/redocusaurus/plugin-redoc-1.yaml` (WB) и
  `plugin-redoc-0.yaml` (Ozon) — уже сохранены рядом.
- **Цены/деньги**: рубли, в рыночных выгрузках — числа (целые для текущих
  цен, дробные для средних/медианных); ставки рекламы — CPM в ₽ (WB часто
  скрывает ставку, `cpm=0` ≠ «нет рекламы», ориентироваться на `promoted`).
- **SKU vs itemid** (WB): `id` = nmId (артикул), `itemid` = imt_id (объединяет
  цвета одной модели) — в выгрузке термосов оба товара имели одинаковый
  `itemid`.
- **wb_shelves graph** работает только для SKU из сохранённых проектов
  отслеживания (150 слотов) — не создавать самовольно.

## REST vs MCP — что выбрать загрузчику

- Массовые выгрузки → **REST** (спека канонична, `type=csv`, без JSON-RPC
  обвязки, чистая пагинация AG-Grid, ту же квоту жгёт).
- Быстрые точечные вопросы агента → **MCP** (готовые семантики, самодокументи-
  рованные описания, `explain_fields` как справочник полей).
- Оба канала указывают на одни и те же upstream-данные: реестр полей
  показывает endpoint-маппинг MCP→REST (`wb_category` →
  `POST api/analytics/v1/wb/category/items`, `lk_wb_products` →
  `POST api/wb/get/products`).

## Файлы

- `analytics-wb.yaml` / `analytics-oz.yaml` — официальные OpenAPI-спеки (canon).
- `rest-endpoints.md` — навигация по 182+125 REST-методам, авторизация, AG-Grid.
- `mcp-tools.md` — полный инвентарь MCP по 12 категориям, схемы, живые пробы.

# Реестр фаз и наборы прогонов загрузчика MPStats

Спецификация для переноса (poncho-ai → ARM_AI на Windows). Утверждена 05.12.2026,
дизайн прошёл семантический аудит (kb/49), знаменатель доли подтверждён живыми
пробами API (kb/49 id=224). Расширена P5 (08.12.2026, фазы D — аудит kb/54).
Контракт имён фаз стабилен навсегда: имена — часть
интерфейса между yaml-конфигами, CLI, журналом `mpstats_runs` и внешними
системами (ARM_AI).

## 1. Зачем

Квота MPStats: 30 000 запросов/сутки на токен (внешняя аналитика wb_external —
10 000). Полный прогон загрузчика ≈1500+ запросов. Догон/докачка одной фазы не
должен тянуть полный прогон: повтор фазы B — это ~1000 идемпотентных запросов
впустую. Решение — реестр фаз + именованные наборы пропуска (skip) в yaml +
один CLI-флаг.

## 2. Реестр фаз (10, имена фиксированы)

| Фаза | Блок | Ручки API (wb) | Цена/прогон | Таблица |
|---|---|---|---|---|
| `subjects_by_date` | B | `subject/by_date` | 255 | `mpstats_subject_daily` |
| `items` | B | `subject/items` | 255 | `mpstats_subject_items` |
| `sellers` | B | `subject/sellers` | 255 | `mpstats_subject_sellers` |
| `keywords` | B | `subject/keywords` | 255 | `mpstats_subject_keywords` |
| `categories_list` | C1 | `/category/list` | 1 | `mpstats_categories` |
| `subject_categories` | C2 | `subject/categories` | 255 | `mpstats_subject_categories` (мост) |
| `category_daily` | C3 | `category/by_date` | 200 | `mpstats_category_daily` |
| `category_sellers` | C3 | `category/sellers` | 200 | `mpstats_category_sellers` |
| `keyword_frequency` | D1 | `/keywords/frequency` (GET) | ≤600 (TTL 7д; ~143/день сред.) | `mpstats_keyword_frequency` |
| `item_keywords` | D2 | `/items/{nmId}/keywords` | ≤2×200 (TTL 7д) | `mpstats_item_keywords` + `_positions` + `mpstats_item_visibility_daily` |

Фаза B исполняется по всем предметам вселенной (матчинг `public.cards` ↔
справочник предметов), C3 — по топ-200 категорий фокуса (мост C2, отбор по
Σrevenue связей) плюс allow-list (P4.2, см. §4). D-блок (P5, kb/54) — семантика
поиска: D1 качает ряды частотности слов seed'а (watchlist ∪ топ-K слов предметов
из снапшотов `keywords`, round-robin кап `keywords_max_words`), D2 —
запросы/позиции топ-SKU по Σ`for_pay` окна из `public.operational_sales`
(настоящее нетто, R*-возвраты отрицательные) ∪ allow-list SKU. Поле `auto` в
sparse-точках ПОЛИМОРФНО: объект = автокампания → `ad_*` заполнены; число `0` =
кампании нет → ВСЕ `ad_*` NULL (аудит kb/54 N1).

**Фаза A — НЕ фаза и не скипается никогда**: справочник предметов
(`subjects`) + матчинг карточек. ≈3 запроса, гейт свежести (TTL) уже встроен.
Полный набор фаз = все 10 исполнены. Первый прогон с D дороже среднего ×7
(≤1000 запросов на первичную выкачку при пустых таблицах, ~35–40 МБ JSON;
далее TTL 7д держит ~143 запроса/день — квота wb_external 10К/день покрывает).

## 3. Резолвер набора (псевдокод)

```
BUILTIN = { "full": skip=[], "catchup": …, "positions": …, "nofocus": …, "nocategories": … }
# canonical-четвёрка зашита в резолвере: наборы работают и в конфиге БЕЗ блока
# phases — иначе legacy-адаптер (categories_enabled=false → nocategories)
# не разрешился бы на старых конфигах (золотой кейс 5 §9). "full" зашит жёстко:
# определять его в yaml запрещено (fail-fast); yaml-набор с именем canonical
# расширяет/переопределяет его (приоритет у yaml).

function resolve_phases(cli_name, yaml_default, yaml_sets):
    # приоритет: CLI > yaml phases.default > legacy-флаги
    name = cli_name если задан явно
           иначе yaml_default если непуст
           иначе "full"

    sets = BUILTIN + yaml_sets   # при совпадении имени побеждает yaml
    если name не в sets:
        FAIL-FAST "неизвестный набор '<name>'; допустимы: <отсортированные ключи sets>"

    для каждой phase в sets[name].skip:
        если phase не в РЕЕСТРЕ_10_ФАЗ:
            FAIL-FAST "неизвестная фаза '<phase>' в наборе '<name>'; допустимы: <10 имён>"

    # F1 (P4.2): пара окна доли неразлучаема — ровно один skip из пары
    # {category_daily, category_sellers} запрещён (раньше был warn в прогонах).
    если (category_daily ∈ skip) XOR (category_sellers ∈ skip):
        FAIL-FAST "набор '<name>' разлучает пару окна доли (F1):
                   category_daily и category_sellers скипайте обе или ни одну"

    return PhaseSet{name, disabled=set(skip)}
```

`PhaseSet` с пустым/нулевым значением = полный набор (все фазы исполняются).
`Skip(phase) = phase ∈ disabled`. Опечатка в имени набора или фазы — ошибка
запуска (exit ≠ 0) ДО любого HTTP-запроса: молча «съесть» опечатку нельзя.

Гейт фазы ставится **до первого запроса фазы** (внутри циклов — до вызова
ручки для очередного предмета/категории/слова/SKU), иначе экономии квоты нет.
В фазах D гейты granularны: TTL per word (D1, по `MAX(fetched_at)` слова) и
per SKU (D2, по `MAX(snapshot_date)` SKU) — проверяются ДО запроса каждого
слова/SKU, фаза целиком не скипается.

## 4. Наборы (canonical, поставляются с конфигом)

```yaml
mpstats:
  phases:
    default: full          # что исполняет крон без флага
    sets:
      catchup:      {skip: [subjects_by_date, items, sellers, keywords, keyword_frequency, item_keywords]}          # ≈656: A + весь C-блок
      positions:    {skip: [subjects_by_date, items, sellers, keywords]}                                            # = catchup по B-скипам + ЖИВЫЕ D-фазы; снимок позиций/долей нашего продавца
      nofocus:      {skip: [subject_categories, category_daily, category_sellers, keyword_frequency, item_keywords]} # ≈1023: B + C1 (справочник категорий обновляем, rollup нет)
      nocategories: {skip: [categories_list, subject_categories, category_daily, category_sellers, keyword_frequency, item_keywords]} # ≈1023: только B
```

Смысловые различия (состав `catchup` и `positions` совпадает по B-скипам
намеренно — разные намерения, имя фиксируется в журнале прогонов):

- `catchup` — «догнать категорийный блок»: предметы уже свежие (ночной крон),
  перекачать C после сбоя/правки. Скоуп не расширился с P5: D-пара в skip.
- `positions` — «где мы»: быстрый снимок позиций и долей нашего продавца
  (799) в топ-200 категорий фокуса + знаменатель долей (category_daily). С P5
  набор РАСШИРЕН смыслом: «снимок позиций» теперь включает позицию слов наших
  SKU (фазы D живут в наборе; TTL-гейт защищает цену — при свежих снапшотах
  D-фазы бесплатны, при протухшем TTL ≈ +400..1000 запросов, N7 kb/54).
- `nofocus` / `nocategories` — наследники legacy-выключателей (см. §7);
  скоупы «B + C1» и «только B» не меняются — D-пара в skip.

Все четыре canonical-набора продублированы зашитыми в резолвере (см. §3):
блок `phases` в конфиге — документация и точка расширения, не условие работы.
**Копии обязаны совпадать 1:1** (аудит kb/54 N4): yaml-набор с именем canonical
побеждает зашитый — необновлённый yaml-набор молча потащит новые фазы в старые
скипы (или наоборот). Тест резолвера сверяет обе копии.

Цена набора — оценка при пустых/протухших таблицах; TTL-гейты внутри фаз
могут скипнуть и меньше. `full` ≈1500 B/C-запросов + D (первичная выкачка
≤1000, далее ~143/день в среднем при недельном графике прогонов).

### Фокус C3 = топ-N ∪ allow-list (P4.2)

Кроме топа `max_categories` по весу Σrevenue моста, фокус C3 расширяется
allow-list'ом — фиксированными путями, которые надо качать даже вне топа
(например, ниши нашего продавца, не набирающие вес в мосте):

```yaml
mpstats:
  max_categories: 200
  category_allowlist:
    - "Аксессуары/Перчатки и варежки"
    - "Аксессуары/Перчатки и варежки/Перчатки"
```

- CLI `--allow-category <path>` — повторяемый, значения **добавляются** к
  yaml-набору (не заменяют).
- Allow-пути, не вошедшие в топ, добавляются в конец фокуса с `Weight=0`
  (`FromAllowlist` — только для логов); качаются теми же ручками C3 в том же
  окне d1-d2 — спаренность F1 сохраняется автоматически (+2 запроса/день на
  путь).
- Дедуп — внутри allow-list'а и против топа: путь, уже попавший в топ,
  не дублируется.
- Опечатка пути — **не** ошибка: качаются 2 запроса, прогон продолжается
  (загрузчик предупреждает о путях вне словаря `/category/list` — витрины
  не отбрасываем, аудит V2 kb/48).

### Фокус фаз D: seed слов D1 и топ-SKU D2 ∪ allow-list (P5)

Симметрия allow-механизма C3 в D-блоке (kb/54):

- **D1 seed** = `keywords_watchlist` (yaml ∪ CLI `--allow-keyword`, повторяемый)
  ∪ топ-`keyword_seed_top_per_subject` слов каждого предмета из свежайшего
  снапшота `mpstats_subject_keywords`; глобальный кап `keywords_max_words`
  (600) — watchlist первыми, автотопы добираются round-robin по предметам
  (по одному лучшему слову предмета за проход — кап не выкидывает целые ниши).
- **D2 фокус** = топ `item_keywords_top_skus` (200) НАШИХ nm_id по Σ`for_pay`
  окна из `public.operational_sales` ∪ `item_keywords_sku_allowlist`
  (yaml ∪ CLI `--allow-sku`, повторяемый; в конец, Weight=0, дедуп против топа).
- `--allow-keyword`/`--allow-sku` при скипнутой соответствующей фазе —
  **warn «не применяется»** (данные не теряются молча; паттерн N2 kb/51,
  золотой кейс 11 §9).
- Скоуп D2: топ-1000 слов SKU на снапшот (`item_keywords_max_pages=2` × 500 —
  кап окна AG-Grid; `words_total` в строках фиксирует полное число слов SKU,
  доля покрытия = строк снапшота / words_total).

## 5. Инварианты (нарушать нельзя)

1. **A всегда**: справочник предметов и матчинг исполняются в каждом запуске
   (гейт свежести внутри).
2. **Fail-fast**: неизвестное имя набора/фазы — ошибка запуска со списком
   допустимых, до первого запроса.
3. **Спаренность окна доли (F1, главный риск)**: доля продавца категории =
   `seller.revenue / Σ(mpstats_category_daily.revenue)` **полной ниши за то же
   окно** `BETWEEN d2-27 AND d2`. Числитель (category_sellers) и знаменатель
   (category_daily) приходят разными ответами: при рассинхроне дат среза
   знаменатель неполный → доля завышена БЕЗ ошибки. Поэтому произвольный skip
   ровно одной из пары `category_sellers`/`category_daily` — **ошибка запуска**
   (P4.2, fail-fast в резолвере до любых запросов; раньше — «рыхлый» набор с
   warn'ом). Скипайте обе (как `nofocus`/`nocategories`) или ни одну;
   canonical-наборы пару не разлучают.
4. **TTL до запроса**: гейт свежести фазы проверяется до HTTP-запроса. В фазах
   C это гейт фазы целиком (справочник, мост); в фазах D (P5) — granularно
   per word / per SKU (§3): свежие сущности пропускаются, фаза продолжается.
5. **Идемпотентность**: повтор любой фазы безопасен (upsert по PK);
   скип — это экономия квоты, не корректность.

## 6. Доля продавца: правила (доказано пробами 05.12)

- Готовой доли в API MPStats **нет** (0 полей `share` в спеках WB/Ozon).
- `summary` ручек продавцов ≡ сумме выдачи топ-200 (совпадение до рубля на
  трёх ручках) — это НЕ знаменатель ниши, делить на него запрещено.
- Топ-200 покрывает ≈72% выручки ниши (проба «Женщинам/Верхняя одежда»:
  ниша 38,04 млрд ₽ / топ-200 27,44 млрд ₽; продавцов 5 057 vs 200).
- `position` в ответе = ранг в топ-200; при ~5К продавцов ранг вне топа
  невидим — **отсутствие строки продавца ≠ доля 0**.
- Знаменатель — только `Σ(mpstats_category_daily.revenue)` за то же окно
  (категорийный дневной тотал = полная ниша; счётчик `sellers` в той же
  строке — валидатор покрытия).

## 7. Миграция с legacy-флагов

| Старое | Новое |
|---|---|
| `categories_enabled: false` (yaml/CLI `--categories-enabled=false`) | `--phases nocategories` |
| `category_rollup_enabled: false` | `--phases nofocus` (с поправкой, см. ниже) |
| обе false | `--phases nocategories` |
| не задано / true | `--phases full` (или не указывать: `phases.default`) |

Примечание: `nofocus` скипает и мост C2 (`subject_categories`), тогда как
старый `category_rollup_enabled: false` оставлял мост свежим (качалась только
фаза C2). Точный эквивалент старого поведения — кастомный набор
`{skip: [category_daily, category_sellers]}`.

Адаптер на переходный период: legacy-флаги читаются ДО применения дефолтов
конфига (иначе «явно false» неотличим от «не задан»), применяются только если
ни CLI `--phases`, ни `phases.default` не заданы, и печатают предупреждение о
депрекации; при конфликте (legacy задан, но приоритет у `--phases`) —
предупреждение об игнорировании. В новых конфигах legacy-ключи не использовать.

## 8. Журнал прогонов `mpstats_runs`

Один прогон = одна строка (пишется в конце, в т.ч. при ошибках):

```
id BIGSERIAL PK
started_at, finished_at TIMESTAMPTZ
phase_set TEXT            -- имя набора ('full' если ничего не задано)
d1, d2 DATE               -- окно прогона
status TEXT               -- ok | errors | failed | interrupted
                          -- ok: без ошибок; errors: были ошибки строк;
                          -- failed: фатальная (квота/сеть); interrupted: отмена (ctrl-c/таймаут)
subjects, daily_rows, item_rows, seller_rows, keyword_rows,
categories, subjects_link, cat_daily, cat_sellers, aliases, errors INT
keyword_words, keyword_freq_rows INT          -- P5, фаза D1: слов / точек ряда
item_skus, item_keyword_rows,
item_keyword_pos_rows, item_visibility_rows INT  -- P5, фаза D2: SKU / слов / позиций / строк потока
duration_sec INT
phases_disabled TEXT[]    -- фазы, скипнутые набором
phases_ttl_skipped TEXT[] -- фазы, скипнутые гейтами свежести
phase_snapshots JSONB     -- P4.2: фактический срез фаз на момент записи
```

Счётчики D добавлены идемпотентным `ALTER TABLE ... ADD COLUMN IF NOT EXISTS`
(P5): NULL у строк, записанных до P5. `keyword_words=0` — фаза D1 скипнута
набором, seed пуст или все слова свежи по TTL.

`phase_snapshots` — `{фаза: 'YYYY-MM-DD'}` по `MAX(snapshot_date)` таблицы
фазы (у дневных потоков — `MAX(period_date)`; ключ `subjects` = справочник,
фаза A, по `MAX(updated_at)` МСК). С P5 в карте 13 потенциальных ключей:
9 прежних + `keyword_frequency` (`MAX(date)`), `item_keywords` /
`item_keyword_positions` (`MAX(snapshot_date)`), `item_visibility_daily`
(`MAX(date)`). Пустая таблица фазы → ключа в карте нет;
NULL в колонке — строка записана до P4.2, срезы не собраны (ошибка сбора не
роняет журнал) либо все таблицы фаз пусты (свежая БД). Ретенция: не
ограничивается, ≈1 строка/день, очистка — отдельное решение владельца.

**Ограничение метода (аудит kb/51 N1):** MAX — дата ПОСЛЕДНЕГО среза таблицы,
не гарантия полноты: дневной поток может иметь дыры дат внутри окна, а
частичная фаза (прогон оборван на середине) оставляет часть сущностей без
строк текущего среза. Значение — верхняя граница свежести таблицы, не
«всё перекачано»; полноту окна потребитель проверяет сам (число дат в окне,
покрытие сущностей).

Гранты read-only: `mcp_ro`, `arm_ai_ro` (по образцу остальных mpstats-таблиц).

## 9. Золотые тест-кейсы (перенос в ARM_AI)

| # | Вход | Ожидание |
|---|---|---|
| 1 | `--phases full` (или без флага, `default: full`) | исполнены все 10 фаз; `phases_disabled={}` |
| 2 | `--phases catchup` | B-четвёрка скипнута ДО запросов; счётчики B = 0; `phase_set='catchup'` в журнале |
| 3 | `--phases positions` | то же, что 2, но `phase_set='positions'` |
| 4 | `--phases nosuch` | exit ≠ 0, сообщение со списком допустимых имён, 0 HTTP-запросов |
| 5 | конфиг только с legacy `categories_enabled: false`, без `phases` | набор `nocategories` + предупреждение о депрекации |
| 6 | `--phases catchup` при протухшем справочнике предметов | фаза A всё равно исполнена (гейт свежести мог скипнуть сам — но не набор) |
| 7 | yaml-набор со skip `[category_sellers]` (без `category_daily`) | exit ≠ 0, ошибка «разлучает пару окна доли (F1): category_daily и category_sellers скипайте обе или ни одну», 0 HTTP-запросов (P4.2: раньше — warn) |
| 8 | `category_allowlist: ["Аксессуары/Перчатки и варежки"]` (путь вне топа) | путь добавляется в конец фокуса C3 с Weight=0, качается by_date + sellers в том же окне (+2 запроса); в `mpstats_runs` счётчики cat_daily/cat_sellers растут на путь |
| 9 | `category_allowlist` с опечаткой пути | не фатально: обе ручки C3 отвечают ошибкой по этому пути → строка ошибки (`status=errors`, не failed), warn о пути вне словаря приходит из ЛОКАЛЬНОГО `mpstats_categories` (logFocusOutsideDict), прогон продолжается |
| 10 | `--phases catchup` (P5) | D-пара (`keyword_frequency`, `item_keywords`) скипнута ДО запросов: счётчики D = 0, ни одного вызова D-ручек; skip-лист действует в ОБЕИХ копиях набора — yaml И builtin (N4 kb/54) |
| 11 | `--allow-keyword X` / `--allow-sku N` при скипнутой фазе D (P5) | warn «не применяется: D1/D2 скипнута набором» (симметрия кейса N2 kb/51), 0 запросов, прогон не падает |
| 12 | живой ответ `/items/{nmId}/keywords` с `avg_organic_position: null` и `auto: 0` (P5) | декод без ошибки: null → NULL (не 0, R4); `auto=0` → ВСЕ `ad_*` NULL (N1); обе формы auto + nullable покрыты золотой фикстурой `pkg/mpstats/testdata/itemkw-probe-golden.json` (609 объектов / 274 нуля / 66 null-average — сверка распределения ловит schema drift, R2) |

## 10. Ссылки

- План P4.1: `.zcode/plans/plan-p4-1-mpstats-phases.md` (в репо poncho-ai).
- Семантический аудит: kb-тред `poncho-ai/business-logic/49` (F1-F10).
- Пробы знаменателя: kb/49 id=224; продовая валидация прогона: kb/48 id=225.
- План P5 (фазы D): `.zcode/plans/plan-p5-mpstats-keywords.md`; аудит
  `poncho-ai/business-logic/54` (N1-N8); пробы ручек D: kb/53 id=238-240
  (сырые ответы — золотая фикстура testdata).
- Ручки и квоты: `rest-endpoints.md`, `README.md` (рядом).

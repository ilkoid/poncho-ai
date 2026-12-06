# Реестр фаз и наборы прогонов загрузчика MPStats

Спецификация для переноса (poncho-ai → ARM_AI на Windows). Утверждена 05.12.2026,
дизайн прошёл семантический аудит (kb/49), знаменатель доли подтверждён живыми
пробами API (kb/49 id=224). Контракт имён фаз стабилен навсегда: имена — часть
интерфейса между yaml-конфигами, CLI, журналом `mpstats_runs` и внешними
системами (ARM_AI).

## 1. Зачем

Квота MPStats: 30 000 запросов/сутки на токен (внешняя аналитика wb_external —
10 000). Полный прогон загрузчика ≈1500+ запросов. Догон/докачка одной фазы не
должен тянуть полный прогон: повтор фазы B — это ~1000 идемпотентных запросов
впустую. Решение — реестр фаз + именованные наборы пропуска (skip) в yaml +
один CLI-флаг.

## 2. Реестр фаз (8, имена фиксированы)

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

Фаза B исполняется по всем предметам вселенной (матчинг `public.cards` ↔
справочник предметов), C3 — по топ-200 категорий фокуса (мост C2, отбор по
Σrevenue связей).

**Фаза A — НЕ фаза и не скипается никогда**: справочник предметов
(`subjects`) + матчинг карточек. ≈3 запроса, гейт свежести (TTL) уже встроен.
Полный набор фаз = все 8 исполнены.

## 3. Резолвер набора (псевдокод)

```
BUILTIN = { "full": skip=[], "catchup": …, "positions": …, "nofocus": …, "nocategories": … }
# canonical-четвёрка зашита в резолвере: наборы работают и в конфиге БЕЗ блока
# phases — иначе legacy-адаптер (categories_enabled=false → nocategories) не
# разрешился бы на старых конфигах (золотой кейс 5 §9). "full" зашит жёстко:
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
        если phase не в РЕЕСТРЕ_8_ФАЗ:
            FAIL-FAST "неизвестная фаза '<phase>' в наборе '<name>'; допустимы: <8 имён>"

    return PhaseSet{name, disabled=set(skip)}
```

`PhaseSet` с пустым/нулевым значением = полный набор (все фазы исполняются).
`Skip(phase) = phase ∈ disabled`. Опечатка в имени набора или фазы — ошибка
запуска (exit ≠ 0) ДО любого HTTP-запроса: молча «съесть» опечатку нельзя.

Гейт фазы ставится **до первого запроса фазы** (внутри циклов — до вызова
ручки для очередного предмета/категории), иначе экономии квоты нет.

## 4. Наборы (canonical, поставляются с конфигом)

```yaml
mpstats:
  phases:
    default: full          # что исполняет крон без флага
    sets:
      catchup:      {skip: [subjects_by_date, items, sellers, keywords]}            # ≈656: A + весь C-блок
      positions:    {skip: [subjects_by_date, items, sellers, keywords]}            # = catchup по составу; снимок позиций/долей нашего продавца
      nofocus:      {skip: [subject_categories, category_daily, category_sellers]}  # ≈1023: B + C1 (справочник категорий обновляем, rollup нет)
      nocategories: {skip: [categories_list, subject_categories, category_daily, category_sellers]} # ≈1023: только B
```

Смысловые различия (состав `catchup` и `positions` совпадает намеренно —
разные намерения, имя фиксируется в журнале прогонов):

- `catchup` — «догнать категорийный блок»: предметы уже свежие (ночной крон),
  перекачать C после сбоя/правки.
- `positions` — «где мы»: быстрый снимок позиций и долей нашего продавца
  (799) в топ-200 категорий фокуса + знаменатель долей (category_daily).
- `nofocus` / `nocategories` — наследники legacy-выключателей (см. §7).

Все четыре canonical-набора продублированы зашитыми в резолвере (см. §3):
блок `phases` в конфиге — документация и точка расширения, не условие работы.

Цена набора — оценка при пустых/протухших таблицах; TTL-гейты внутри фаз
могут скипнуть и меньше.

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
   только одной из пары `category_sellers`/`category_daily` — «рыхлый» набор:
   технически возможен через yaml, но в журнал попадает и виден; canonical-наборы
   эту пару не разлучают (кроме полного отключения обеих).
4. **TTL до запроса**: гейт свежести фазы проверяется до HTTP-запроса.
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
duration_sec INT
phases_disabled TEXT[]    -- фазы, скипнутые набором
phases_ttl_skipped TEXT[] -- фазы, скипнутые гейтами свежести
```

Гранты read-only: `mcp_ro`, `arm_ai_ro` (по образцу остальных mpstats-таблиц).

## 9. Золотые тест-кейсы (перенос в ARM_AI)

| # | Вход | Ожидание |
|---|---|---|
| 1 | `--phases full` (или без флага, `default: full`) | исполнены все 8 фаз; `phases_disabled={}` |
| 2 | `--phases catchup` | B-четвёрка скипнута ДО запросов; счётчики B = 0; `phase_set='catchup'` в журнале |
| 3 | `--phases positions` | то же, что 2, но `phase_set='positions'` |
| 4 | `--phases nosuch` | exit ≠ 0, сообщение со списком допустимых имён, 0 HTTP-запросов |
| 5 | конфиг только с legacy `categories_enabled: false`, без `phases` | набор `nocategories` + предупреждение о депрекации |
| 6 | `--phases catchup` при протухшем справочнике предметов | фаза A всё равно исполнена (гейт свежести мог скипнуть сам — но не набор) |
| 7 | yaml-набор со skip `[category_sellers]` (без `category_daily`) | технически работает; в журнале видно; предупреждение о разлуке пары окна (F1) |

## 10. Ссылки

- План P4.1: `.zcode/plans/plan-p4-1-mpstats-phases.md` (в репо poncho-ai).
- Семантический аудит: kb-тред `poncho-ai/business-logic/49` (F1-F10).
- Пробы знаменателя: kb/49 id=224; продовая валидация прогона: kb/48 id=225.
- Ручки и квоты: `rest-endpoints.md`, `README.md` (рядом).

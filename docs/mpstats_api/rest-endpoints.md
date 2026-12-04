# MPSTATS REST API — справочник методов (внешняя аналитика WB / Ozon)

Источник: официальные OpenAPI 3.0-спеки MPSTATS (Redoc UI), скачаны 2026-12-04.

Полные спеки лежат рядом: `analytics-wb.yaml` (182 пути), `analytics-oz.yaml` (125 путей) —
они каноничны (параметры, примеры ответов со всеми полями); этот файл — навигация по ним.


## Каналы доступа и авторизация

- База классического REST: `https://mpstats.io/api/` (env `MPSTATS_API_BASE`).
- Внешняя аналитика v1: `https://mpstats.io/api/analytics/v1/wb` и `https://mpstats.io/api/analytics/v1/oz` (значения `servers` из спек).
- Старые пути вида `/api/wb/get/...` (пример из доки: `POST /wb/get/category?d1=..&d2=..&path=..`) остаются рабочими; новые методы — под `/api/analytics/v1/...`.
- Токен: заголовок `X-Mpstats-TOKEN: <token>` (или query `&auth-token=`). Тот же токен работает и для MCP-шлюза.
- Все ответы — JSON. Коды: 200 OK; 202 — запрос принят в обработку, повторить позже (асинхронные отчёты); 401 — авторизация; 429 — исчерпан лимит тарифа, ждать `Retry-After` (секунды); 500 — серверная ошибка (`message`).

## Параметры пагинации/сортировки/фильтрации (AG-Grid)

Методы со списками принимают (в body для POST, в query для GET; см. `/integrations/docs/body-parameters`):

```json
{"startRow": 0, "endRow": 100, "filterModel": {}, "sortModel": [{"colId": "revenue", "sort": "desc"}]}
```

- **Потолок окна: 500 строк за один вызов** (`endRow - startRow <= 500`; дефолт endRow=100). Ответ эхом возвращает `startRow/endRow` + `total` + `data[]`.
- Фильтры: текстовые (`equals/notEqual/contains/notContains/startsWith/endsWith`), числовые/даты (`equals/notEqual/lessThan/lessThanOrEqual/greaterThan/greaterThanOrEqual/inRange`), комбинированные через `operator: AND|OR` + `condition1/condition2`. Даты — строки `YYYY-MM-DD`.
- Общие query-параметры списков: `d1`, `d2` (даты периода), `fbs` (bool, учитывать FBS), `newsmode` (7|14|30 — только новинки), `currency`+`currency_rate` (пересчёт в валюту, дефолт RUB), `fields`/`filters` (выбор колонок/фильтры), `type=csv` (экспорт CSV вместо JSON).

## Тело сравнения периодов (`/compare`-методы)

Расширенный body: две пары дат (`d11/d12`, `d21/d22`) + та же AG-Grid-обвязка.


---

# Wildberries — 182 путей

Server: `https://mpstats.io/api/analytics/v1/wb`


## [brand] Бренд

| Метод | Путь | Назначение |
|---|---|---|
| `POST` | `/brand/by_date` | Показатели за период по бренду |
| `POST` | `/brand/categories` | Категории бренда |
| `POST` | `/brand/compare` | Сравнение периодов по товарам бренда |
| `POST` | `/brand/feedback/comments` | Отзывы на товары бренда |
| `GET` | `/brand/feedback/comments/graph` | Статистика по отзывам по дням на товары бренда |
| `GET` | `/brand/feedback/comments/stats` | Статистика по отзывам на товары бренда |
| `POST` | `/brand/feedback/faq` | Вопросы на товары бренда |
| `GET` | `/brand/info` | Информация о бренде |
| `POST` | `/brand/items` | Товары бренда |
| `POST` | `/brand/keywords` | Запросы по бренду |
| `POST` | `/brand/list` | Список брендов |
| `POST` | `/brand/price_segmentation` | Ценовая сегментация бренда |
| `POST` | `/brand/sellers` | Продавцы бренда |
| `POST` | `/brand/subjects` | Предметы (ниши) бренда |
| `POST` | `/brand/trends` | Тренды бренда |
| `POST` | `/brand/warehouses` | Данные по складам бренда |

## [category] Категория

| Метод | Путь | Назначение |
|---|---|---|
| `POST` | `/category/brands` | Бренды категории |
| `POST` | `/category/by_date` | Показатели за период по категории |
| `POST` | `/category/categories` | Подкатегории категории |
| `POST` | `/category/compare` | Сравнение периодов по товарам категории |
| `GET` | `/category/forecast/daily` | Прогнозы AI -  график прогноза по дням |
| `GET` | `/category/forecast/trend` | Прогнозы AI -  график тренда |
| `POST` | `/category/items` | Товары категории |
| `POST` | `/category/keywords` | Запросы по категории |
| `POST` | `/category/list` | Список категорий |
| `POST` | `/category/price_segmentation` | Ценовая сегментация категории |
| `GET` | `/category/season_effects/annual` | Анализ сезонных эффектов ниши - годовая сезонность |
| `GET` | `/category/season_effects/weekly` | Анализ сезонных эффектов ниши - график недельной сезонности |
| `POST` | `/category/sellers` | Продавцы категории |
| `POST` | `/category/subjects` | Предметы категории |
| `POST` | `/category/trends` | Тренды категории |
| `POST` | `/category/warehouses` | Данные по складам категории |

## [characteristics-analysis] Анализ характеристик SKU

| Метод | Путь | Назначение |
|---|---|---|
| `POST` | `/characteristics-analysis` | Создание отчёта по анализу характеристик SKU |
| `GET` | `/characteristics-analysis/{hash}` | Получение отчёта по анализу характеристик SKU |

## [groups] Группы (write: группы/отслеживания)

| Метод | Путь | Назначение |
|---|---|---|
| `GET` | `/groups` | Получение списка групп пользователя |
| `PUT` | `/groups` | Создание новой группы |
| `POST` | `/groups/brands` | Предметы (ниши) группы |
| `POST` | `/groups/by_date` | Показатели за период по группе |
| `POST` | `/groups/categories` | Категории группы |
| `POST` | `/groups/compare` | Сравнение периодов по товарам группы |
| `POST` | `/groups/feedback/comments` | Отзывы на товары группы |
| `GET` | `/groups/feedback/comments/graph` | Статистика по отзывам по дням на товары группы |
| `GET` | `/groups/feedback/comments/stats` | Статистика по отзывам на товары группы |
| `POST` | `/groups/feedback/faq` | Вопросы на товары группы |
| `POST` | `/groups/items` | Товары группы |
| `POST` | `/groups/keywords` | Запросы по группе |
| `POST` | `/groups/price_segmentation` | Ценовая сегментация группы |
| `POST` | `/groups/sellers` | Продавцы группы |
| `POST` | `/groups/stats` | Получение списка групп пользователя со статистикой по товарам |
| `POST` | `/groups/subjects` | Предметы (ниши) группы |
| `POST` | `/groups/trends` | Тренды группы |
| `POST` | `/groups/warehouses` | Данные по складам группы |
| `GET` | `/groups/{id}` | Получение данных по ID группы |
| `PATCH` | `/groups/{id}` | Изменение названия группы |
| `DELETE` | `/groups/{id}` | Удаление группы и её товаров |
| `PUT` | `/groups/{id}` | Добавление товаров в группу |
| `PATCH` | `/groups/{id}/archive` | Переместить группу в архив |
| `DELETE` | `/groups/{id}/items` | Удаление товаров из группы |
| `PATCH` | `/groups/{id}/main` | Выбрать группу в качестве группы по умолчанию |
| `PATCH` | `/groups/{id}/restore` | Восстановить группу из архива |

## [identical] Похожие товары

| Метод | Путь | Назначение |
|---|---|---|
| `POST` | `/identical/brands` | Бренды похожих товаров |
| `POST` | `/identical/by_date` | Показатели за период похожих товаров |
| `POST` | `/identical/categories` | Категории похожих товаров |
| `POST` | `/identical/compare` | Сравнение периодов по похожим товарам |
| `POST` | `/identical/items` | Похожие товары |
| `POST` | `/identical/keywords` | Запросы похожих товаров |
| `POST` | `/identical/price_segmentation` | Ценовая сегментация похожих товаров |
| `POST` | `/identical/sellers` | Продавцы похожих товаров |
| `POST` | `/identical/subjects` | Предметы (ниши) похожих товаров |
| `POST` | `/identical/trends` | Тренды похожих товаров |
| `POST` | `/identical/warehouses` | Данные по складам похожих товаров |

## [identical_wb] Идентичные товары WB

| Метод | Путь | Назначение |
|---|---|---|
| `POST` | `/identical_wb/brands` | Бренды похожих товаров |
| `POST` | `/identical_wb/by_date` | Показатели за период похожих товаров |
| `POST` | `/identical_wb/categories` | Категории похожих товаров |
| `POST` | `/identical_wb/compare` | Сравнение периодов по похожим товарам |
| `POST` | `/identical_wb/items` | Похожие товары |
| `POST` | `/identical_wb/keywords` | Запросы похожих товаров |
| `POST` | `/identical_wb/price_segmentation` | Ценовая сегментация похожих товаров |
| `POST` | `/identical_wb/sellers` | Продавцы похожих товаров |
| `POST` | `/identical_wb/subjects` | Предметы (ниши) похожих товаров |
| `POST` | `/identical_wb/trends` | Тренды похожих товаров |
| `POST` | `/identical_wb/warehouses` | Данные по складам похожих товаров |

## [in_similar] В похожих товарах WB

| Метод | Путь | Назначение |
|---|---|---|
| `POST` | `/in_similar/brands` | Бренды похожих товаров |
| `POST` | `/in_similar/by_date` | Показатели за период похожих товаров |
| `POST` | `/in_similar/categories` | Категории похожих товаров |
| `POST` | `/in_similar/compare` | Сравнение периодов по похожим товарам |
| `POST` | `/in_similar/items` | Похожие товары |
| `POST` | `/in_similar/keywords` | Запросы похожих товаров |
| `POST` | `/in_similar/price_segmentation` | Ценовая сегментация похожих товаров |
| `POST` | `/in_similar/sellers` | Продавцы похожих товаров |
| `POST` | `/in_similar/subjects` | Предметы (ниши) похожих товаров |
| `POST` | `/in_similar/trends` | Тренды похожих товаров |
| `POST` | `/in_similar/warehouses` | Данные по складам похожих товаров |

## [items] Товары (write: группы/отслеживания)

| Метод | Путь | Назначение |
|---|---|---|
| `POST` | `/items` | Получение списка товаров по SKU / брендам / продавцу / ключевому слову |
| `GET` | `/items/recommended` | Получение списка отслеживаний пользователя по товарам найденным в рекомендациях к другому товару |
| `PUT` | `/items/recommended` | Создание нового отслеживания по товарам найденным в рекомендациях к указанному товару |
| `GET` | `/items/recommended/limits` | Получение лимитов отслеживаний пользователя по товарам найденным в рекомендациях к другому товару |
| `GET` | `/items/recommended/{id}` | Получение данных по отслеживанию по товарам найденным в рекомендациях к другому товару |
| `PATCH` | `/items/recommended/{id}` | Обновление данных отслеживания по товарам найденным в рекомендациях к указанному товару |
| `DELETE` | `/items/recommended/{id}` | Удаление отслеживания по товарам найденным в рекомендациях к указанному товару |
| `GET` | `/items/recommended/{id}/graph` | Получение данных по дням (для построения графиков) по отслеживанию по списку товаров, которые были рекомендованы на странице товара |
| `POST` | `/items/recommended/{id}/items` | Получение списка товаров и их позиций, которые были рекомендованы на странице товара |
| `GET` | `/items/recommended/{id}/items/{sku}` | Получение истории изменения позиций и ставок по времени за день для указанного товара в отслеживании |
| `GET` | `/items/recommended/{id}/stats` | Получение сводной статистики (виджеты) по списку товаров, которые были рекомендованы на странице товара |
| `GET` | `/items/{id}` | Получение основной информации по товару |
| `GET` | `/items/{id}/balance/colors` | Наличие товара по цветам |
| `GET` | `/items/{id}/balance/sizes` | Наличие товара по размерам |
| `GET` | `/items/{id}/balance/stores` | Наличие товара по складам |
| `GET` | `/items/{id}/balance/stores_and_sizes` | Наличие товара по складам и размерам |
| `GET` | `/items/{id}/by_period` | Статистика товара за период |
| `GET` | `/items/{id}/comments` | Получение комментариев (оценок) по товару |
| `GET` | `/items/{id}/faq` | Получение вопросов и ответов по товару |
| `GET` | `/items/{id}/full` | Получение подробной информации по товару |
| `POST` | `/items/{id}/keywords` | Запросы и позиции по ключевым словам товара |
| `GET` | `/items/{id}/keywords/hourly` | Запросы и позиции по ключевому слову товара по часам за выбранный день |
| `GET` | `/items/{id}/photos_history` | Получение истории изменений фотографий |
| `POST` | `/items/{id}/recommended` | Получение списка товаров и их позиций, которые были рекомендованы на странице товара |
| `GET` | `/items/{id}/recommended/stats` | Получение сводной статистики (виджеты) по списку товаров, которые были рекомендованы на странице товара |
| `GET` | `/items/{id}/sales/heatmap` | Тепловая карта по продажам товара |
| `GET` | `/items/{id}/sales/sizes` | Статистика продаж товара за период по размерам |
| `GET` | `/items/{id}/sales/stores` | Статистика продаж товара за период по складам |
| `GET` | `/items/{id}/search_stats` | Статистика позиций, видимости и трафика товара за период |
| `GET` | `/items/{id}/sizes/by_day` | Наличие и продажи товара по размерам по дням |
| `GET` | `/items/{id}/stores` | Наличие и продажи товара по складам |
| `GET` | `/items/{id}/stores/by_day` | Наличие и продажи товара по складам по дням |

## [keywords] Поисковые запросы

| Метод | Путь | Назначение |
|---|---|---|
| `GET` | `/keywords/frequency` | Частотность поискового запроса |
| `GET` | `/keywords/ozon-frequency` | Частотность поискового запроса |
| `GET` | `/keywords/positions` | Проверка рекламной позиции по поисковому запросу |

## [search] Товары в поиске

| Метод | Путь | Назначение |
|---|---|---|
| `POST` | `/search/brands` | Бренды товаров по поисковой фразе |
| `POST` | `/search/by_date` | Показатели за период по товарам по поисковой фразе |
| `POST` | `/search/categories` | Категории товаров по поисковой фразе |
| `POST` | `/search/compare` | Сравнение периодов по товарам по поисковой фразе |
| `POST` | `/search/items` | Товары по поисковой фразе |
| `POST` | `/search/keywords` | Запросы товаров по поисковой фразе |
| `POST` | `/search/price_segmentation` | Ценовая сегментация товаров по поисковой фразе |
| `POST` | `/search/sellers` | Продавцы товаров по поисковой фразе |
| `POST` | `/search/subjects` | Предметы (ниши) товаров по поисковой фразе |
| `POST` | `/search/trends` | Тренды товаров по поисковой фразе |
| `POST` | `/search/warehouses` | Данные по складам товаров по поисковой фразе |

## [seller] Продавец

| Метод | Путь | Назначение |
|---|---|---|
| `POST` | `/seller/brands` | Бренды продавца |
| `POST` | `/seller/by_date` | Показатели за период по продавцу |
| `POST` | `/seller/categories` | Категории продавца |
| `POST` | `/seller/compare` | Сравнение периодов по товарам продавца |
| `POST` | `/seller/feedback/comments` | Отзывы на товары продавца |
| `GET` | `/seller/feedback/comments/graph` | Статистика по отзывам по дням на товары продавца |
| `GET` | `/seller/feedback/comments/stats` | Статистика по отзывам на товары продавца |
| `POST` | `/seller/feedback/faq` | Вопросы на товары продавца |
| `POST` | `/seller/items` | Товары продавца |
| `POST` | `/seller/keywords` | Запросы по продавцу |
| `POST` | `/seller/list` | Список продавцов |
| `POST` | `/seller/price_segmentation` | Ценовая сегментация продавца |
| `POST` | `/seller/subjects` | Предметы (ниши) продавца |
| `POST` | `/seller/trends` | Тренды продавца |
| `POST` | `/seller/warehouses` | Данные по складам продавца |
| `GET` | `/seller/{id}` | Информация о продавце |

## [similar] Похожие товары WB

| Метод | Путь | Назначение |
|---|---|---|
| `POST` | `/similar/brands` | Бренды похожих товаров |
| `POST` | `/similar/by_date` | Показатели за период похожих товаров |
| `POST` | `/similar/categories` | Категории похожих товаров |
| `POST` | `/similar/compare` | Сравнение периодов по похожим товарам |
| `POST` | `/similar/items` | Похожие товары |
| `POST` | `/similar/keywords` | Запросы похожих товаров |
| `POST` | `/similar/price_segmentation` | Ценовая сегментация похожих товаров |
| `POST` | `/similar/sellers` | Продавцы похожих товаров |
| `POST` | `/similar/subjects` | Предметы (ниши) похожих товаров |
| `POST` | `/similar/trends` | Тренды похожих товаров |
| `POST` | `/similar/warehouses` | Данные по складам похожих товаров |

## [subject] Предмет (Ниша)

| Метод | Путь | Назначение |
|---|---|---|
| `POST` | `/subject/brands` | Бренды предмета (ниши) |
| `POST` | `/subject/by_date` | Показатели за период по предмету (нише) |
| `POST` | `/subject/categories` | Категории предмета (ниши) |
| `POST` | `/subject/compare` | Сравнение периодов по товарам предмета (ниши) |
| `GET` | `/subject/forecast/daily` | Прогнозы AI -  график прогноза по дням |
| `GET` | `/subject/forecast/trend` | Прогнозы AI -  график тренда |
| `GET` | `/subject/geography` | География предмета (ниши) |
| `POST` | `/subject/items` | Товары предмета (ниши) |
| `POST` | `/subject/keywords` | Запросы по предмету (нише) |
| `POST` | `/subject/list` | Список предметов (выбор ниши) |
| `POST` | `/subject/price_segmentation` | Ценовая сегментация предмета (ниши) |
| `GET` | `/subject/season_effects/annual` | Анализ сезонных эффектов ниши - годовая сезонность |
| `GET` | `/subject/season_effects/weekly` | Анализ сезонных эффектов ниши - график недельной сезонности |
| `POST` | `/subject/sellers` | Продавцы предмета (ниши) |
| `GET` | `/subject/similar` | Похожие предметы предмета (ниши) |
| `GET` | `/subject/spp/daily` | Анализ СПП -  данные по дням |
| `GET` | `/subject/spp/price_segmentation` | Анализ СПП -  ценовая сегментация в разрезе FBO/FBS |
| `GET` | `/subject/spp/price_segmentation_combined` | Анализ СПП -  сводная ценовая сегментация |
| `GET` | `/subject/spp/stats` | Анализ СПП -  статистика за период |
| `POST` | `/subject/trends` | Тренды предмета (ниши) |
| `POST` | `/subject/warehouses` | Данные по складам предмета (ниши) |
| `GET` | `/subject/{id}` | Информация о предмете (нише) |
| `GET` | `/subject/{id}/competitors` | Быстрорастущие бренды / продавцы / товары предмета (ниши) |

---

# Ozon — 125 путей

Server: `https://mpstats.io/api/analytics/v1/oz`


## [brand] Бренд

| Метод | Путь | Назначение |
|---|---|---|
| `POST` | `/brand/by_date` | Показатели за период по бренду |
| `POST` | `/brand/categories` | Категории бренда |
| `POST` | `/brand/compare` | Сравнение периодов по товарам бренда |
| `POST` | `/brand/feedback/comments` | Отзывы на товары бренда |
| `GET` | `/brand/feedback/comments/ai_recommendations` | AI рекомендации по отзывам на товары бренда |
| `GET` | `/brand/feedback/comments/graph` | Статистика по отзывам по дням на товары бренда |
| `GET` | `/brand/feedback/comments/stats` | Статистика по отзывам на товары бренда |
| `GET` | `/brand/geography` | География бренда |
| `GET` | `/brand/info` | Информация о бренде |
| `POST` | `/brand/items` | Товары бренда |
| `POST` | `/brand/keywords` | Запросы по бренду |
| `POST` | `/brand/list` | Список брендов |
| `POST` | `/brand/niches` | Предметы (ниши) бренда |
| `POST` | `/brand/price_segmentation` | Ценовая сегментация бренда |
| `POST` | `/brand/sellers` | Продавцы бренда |
| `POST` | `/brand/trends` | Тренды бренда |

## [category] Категория

| Метод | Путь | Назначение |
|---|---|---|
| `POST` | `/category/brands` | Бренды категории |
| `POST` | `/category/by_date` | Показатели за период по категории |
| `POST` | `/category/categories` | Подкатегории категории |
| `POST` | `/category/compare` | Сравнение периодов по товарам категории |
| `POST` | `/category/items` | Товары категории |
| `POST` | `/category/keywords` | Запросы по категории |
| `POST` | `/category/list` | Список категорий |
| `POST` | `/category/niches` | Предметы категории |
| `POST` | `/category/price_segmentation` | Ценовая сегментация категории |
| `POST` | `/category/sellers` | Продавцы категории |
| `POST` | `/category/trends` | Тренды категории |

## [groups] Группы (write: группы/отслеживания)

| Метод | Путь | Назначение |
|---|---|---|
| `GET` | `/groups` | Получение списка групп пользователя |
| `PUT` | `/groups` | Создание новой группы |
| `POST` | `/groups/brands` | Бренды группы |
| `POST` | `/groups/by_date` | Показатели за период по группе |
| `POST` | `/groups/categories` | Категории группы |
| `POST` | `/groups/compare` | Сравнение периодов по товарам группы |
| `POST` | `/groups/feedback/comments` | Отзывы на товары группы |
| `GET` | `/groups/feedback/comments/ai_recommendations` | AI рекомендации по отзывам на товары группы |
| `GET` | `/groups/feedback/comments/graph` | Статистика по отзывам по дням на товары группы |
| `GET` | `/groups/feedback/comments/stats` | Статистика по отзывам на товары группы |
| `GET` | `/groups/geography` | География товаров группы |
| `POST` | `/groups/items` | Товары группы |
| `POST` | `/groups/keywords` | Запросы по группе |
| `POST` | `/groups/niches` | Предметы (ниши) группы |
| `POST` | `/groups/price_segmentation` | Ценовая сегментация группы |
| `POST` | `/groups/sellers` | Продавцы группы |
| `POST` | `/groups/stats` | Получение списка групп пользователя со статистикой по товарам |
| `POST` | `/groups/trends` | Тренды группы |
| `GET` | `/groups/{id}` | Получение данных по ID группы |
| `PATCH` | `/groups/{id}` | Изменение названия группы |
| `DELETE` | `/groups/{id}` | Удаление группы и её товаров |
| `PUT` | `/groups/{id}` | Добавление товаров в группу |
| `PATCH` | `/groups/{id}/archive` | Переместить группу в архив |
| `DELETE` | `/groups/{id}/items` | Удаление товаров из группы |
| `PATCH` | `/groups/{id}/main` | Выбрать группу в качестве группы по умолчанию |
| `PATCH` | `/groups/{id}/restore` | Восстановить группу из архива |

## [identical] Похожие товары

| Метод | Путь | Назначение |
|---|---|---|
| `POST` | `/identical/brands` | Бренды похожих товаров |
| `POST` | `/identical/by_date` | Показатели за период похожих товаров |
| `POST` | `/identical/categories` | Категории похожих товаров |
| `POST` | `/identical/compare` | Сравнение периодов по похожим товарам |
| `POST` | `/identical/items` | Похожие товары |
| `POST` | `/identical/keywords` | Запросы похожих товаров |
| `POST` | `/identical/niches` | Предметы (ниши) похожих товаров |
| `POST` | `/identical/price_segmentation` | Ценовая сегментация похожих товаров |
| `POST` | `/identical/sellers` | Продавцы похожих товаров |
| `POST` | `/identical/trends` | Тренды похожих товаров |

## [items] Товары

| Метод | Путь | Назначение |
|---|---|---|
| `POST` | `/items` | Получение списка товаров по SKU / брендам / продавцу / ключевому слову |
| `GET` | `/items/{id}/balance` | Наличие товара по складам |
| `GET` | `/items/{id}/by_day` | Статистика товара за день |
| `GET` | `/items/{id}/by_period` | Статистика товара за период |
| `GET` | `/items/{id}/categories` | Позиции товара в категориях |
| `GET` | `/items/{id}/comments` | Получение комментариев (оценок) по товару |
| `GET` | `/items/{id}/comments/ai_recommendations` | AI рекомендации по отзывам на товар |
| `GET` | `/items/{id}/full` | Получение подробной информации по товару |
| `GET` | `/items/{id}/keywords` | Запросы и позиции по ключевым словам товара |
| `GET` | `/items/{id}/models` | Получение списка товаров склейки |
| `GET` | `/items/{id}/sales` | Статистика продаж товара за период по складам |
| `GET` | `/items/{id}/search_stats` | Статистика позиций, видимости и трафика товара за период |
| `GET` | `/items/{id}/stores` | Данные по продажам и остаткам товара за период по складам |
| `GET` | `/items/{id}/versions` | Данные по версиям товара |
| `GET` | `/items/{id}/versions/compare` | Параметры версии товара |
| `GET` | `/items/{id}/versions/{hash}` | Параметры версии товара |

## [keywords] Поисковые запросы

| Метод | Путь | Назначение |
|---|---|---|
| `GET` | `/keywords/frequency` | Частотность поискового запроса |
| `GET` | `/keywords/info` | Сводка по поисковому запросу |
| `GET` | `/keywords/serp` | История выдачи по поисковому запросу |
| `GET` | `/keywords/similar` | Похожие поисковые запросы |
| `GET` | `/keywords/wb-frequency` | Частотность поискового запроса |

## [niche] Ниша

| Метод | Путь | Назначение |
|---|---|---|
| `POST` | `/niche/brands` | Бренды предмета (ниши) |
| `POST` | `/niche/by_date` | Показатели за период по предмету (нише) |
| `POST` | `/niche/categories` | Категории предмета (ниши) |
| `POST` | `/niche/compare` | Сравнение периодов по товарам ниши |
| `GET` | `/niche/geography` | География предмета (ниши) |
| `POST` | `/niche/items` | Товары предмета (ниши) |
| `POST` | `/niche/keywords` | Запросы по предмету (нише) |
| `POST` | `/niche/list` | Список ниш (выбор ниши) |
| `POST` | `/niche/price_segmentation` | Ценовая сегментация предмета (ниши) |
| `POST` | `/niche/sellers` | Продавцы предмета (ниши) |
| `GET` | `/niche/similar` | Похожие ниши предмета (ниши) |
| `GET` | `/niche/summary/brands` | Сводный отчёт ниши - топ брендов предмета (ниши) |
| `GET` | `/niche/summary/by_date` | Сводный отчёт ниши - показатели за период по предмету (нише) |
| `GET` | `/niche/summary/competitors` | Сводный отчёт ниши - быстрорастущие товары |
| `GET` | `/niche/summary/geography` | Сводный отчёт ниши - география предмета (ниши) |
| `GET` | `/niche/summary/keywords` | Сводный отчёт ниши - запросы по предмету (нише) |
| `GET` | `/niche/summary/price_segmentation` | Сводный отчёт ниши - ценовая сегментация предмета (ниши) |
| `GET` | `/niche/summary/sellers` | Сводный отчёт ниши - топ продавцов предмета (ниши) |
| `GET` | `/niche/summary/similar` | Похожие ниши предмета (ниши) |
| `GET` | `/niche/summary/stats` | Сводный отчёт ниши - основные показатели (для виджетов) |
| `GET` | `/niche/summary/trends` | Сводный отчёт ниши - Тренды предмета (ниши) |
| `POST` | `/niche/trends` | Тренды предмета (ниши) |
| `GET` | `/niche/{id}` | Информация о нише |
| `GET` | `/niche/{id}/competitors` | Быстрорастущие бренды / продавцы / товары ниши |

## [seller] Продавец

| Метод | Путь | Назначение |
|---|---|---|
| `POST` | `/seller/brands` | Бренды продавца |
| `POST` | `/seller/by_date` | Показатели за период по продавцу |
| `POST` | `/seller/categories` | Категории продавца |
| `POST` | `/seller/compare` | Сравнение периодов по товарам продавца |
| `POST` | `/seller/feedback/comments` | Отзывы на товары продавца |
| `GET` | `/seller/feedback/comments/ai_recommendations` | AI рекомендации по отзывам на товары продавца |
| `GET` | `/seller/feedback/comments/graph` | Статистика по отзывам по дням на товары продавца |
| `GET` | `/seller/feedback/comments/stats` | Статистика по отзывам на товары продавца |
| `GET` | `/seller/geography` | География продавца |
| `POST` | `/seller/items` | Товары продавца |
| `POST` | `/seller/keywords` | Запросы по продавцу |
| `POST` | `/seller/list` | Список продавцов |
| `POST` | `/seller/niches` | Предметы (ниши) продавца |
| `POST` | `/seller/price_segmentation` | Ценовая сегментация продавца |
| `GET` | `/seller/summary/by_date` | Сводный отчёт продавца - динамика по дням, неделям или месяцам |
| `GET` | `/seller/summary/items` | Сводный отчёт продавца - товарная аналитика (топ-5 товаров и брендов по заказам) |
| `GET` | `/seller/summary/niches` | Сводный отчёт продавца - топ-5 ниш по сумме заказов |
| `GET` | `/seller/summary/price_segmentation` | Сводный отчёт продавца - ценовая сегментация |
| `GET` | `/seller/summary/stats` | Сводный отчёт продавца - основные показатели (для виджетов) |
| `POST` | `/seller/trends` | Тренды продавца |
| `GET` | `/seller/{id}` | Информация о продавце |

---

## Готчи

- Часть методов (характеристики-анализ, асинхронные отчёты) возвращают `202` — повторить тот же запрос позже; для `/characteristics-analysis` — создать POST-ом, затем GET по `hash`.
- Группы (`/groups`) и отслеживания рекомендательных полок (`/items/recommended`) — это write-поверхности (PUT/PATCH/DELETE) в личном аккаунте MPSTATS: загрузчикам не нужны, менять не трогать.
- `type=csv` в query — экспорт CSV; полезно для больших выгрузок без JSON-парсинга.
- Спеки не декларируют `securitySchemes` — авторизация только в общей доке (`X-Mpstats-TOKEN`).
- Дневные квоты тарифа: см. MCP `account_limits` (у текущего токена 30000/день, из них 10000 WB + 10000 Ozon external).
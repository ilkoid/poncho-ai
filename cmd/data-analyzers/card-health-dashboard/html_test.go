// html_test.go — сборка самодостаточного HTML: токены заменены, payload
// экранирован от преждевременного </script>, контрольные цифры сводки.
package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func testPayload() *payload {
	rows := []SnapshotRow{slowRow(1, 3), slowRow(2, 5), slowRow(3, 7)}
	rows[0].Priority = "P1"
	v := int64(2500000)
	rows[0].StockValueWB = &v
	rows[0].StockAvail = "nonLiquid"
	rows[0].CancelsTotal = 3
	rows[0].SizesAvailPct = sf(62.5)
	st := 5
	rows[0].LastSupplyStatus = &st
	sd := "2026-11-20"
	rows[0].LastSupplyDate = &sd
	pw := 5817.57
	rows[0].PriceWB = &pw
	disc := 44
	rows[0].DiscountPct = &disc
	pchg := true
	rows[0].PriceChanged14d = &pchg
	oeval := true
	rows[0].OekReval14d = &oeval
	rows[1].Priority = "P3"
	rows[2].TitleWB = "Кроссовки </script> инъекция"
	return buildPayload(rows, "2026-11-29", "wb_data_test", testCfg())
}

func TestExportHTML(t *testing.T) {
	p := testPayload()
	path := filepath.Join(t.TempDir(), "card-health-test.html")
	size, err := exportHTML(p, path, testCfg())
	if err != nil {
		t.Fatalf("exportHTML: %v", err)
	}
	if size <= 0 {
		t.Fatalf("размер %d", size)
	}
	raw, err := os.ReadFile(path) //nolint:gosec // путь — из t.TempDir(), не внешний ввод
	if err != nil {
		t.Fatalf("чтение: %v", err)
	}
	s := string(raw)

	// Все токены заменены.
	for _, tok := range []string{tokPayload, tokApp, tokStyle, tokGlossary, tokAvail, tokSummary, tokStock, tokDisclaimer, tokMethod} {
		if strings.Contains(s, tok) {
			t.Fatalf("токен %s не заменён", tok)
		}
	}

	// Payload внутри script#payload не роняет </script> инъекцией из данных:
	// ровно два закрывающих тега (payload + app); «</» из данных в файл не
	// попадает — json.Marshal экранирует < как \u003c, ReplaceAll </ → <\/
	// добавляет второй слой.
	if n := strings.Count(s, "</script>"); n != 2 {
		t.Fatalf("</script> встречается %d раз (ожидалось 2: payload + app)", n)
	}
	if strings.Contains(s, "</script> инъекция") || !strings.Contains(s, "Кроссовки") {
		t.Fatal("сырая «</script>»-инъекция из данных не должна попадать в файл")
	}

	// Контрольные цифры сводки (по тестовым строкам).
	for _, want := range []string{
		"Всего в вотчлисте", "Приоритет P1", "Дней без заказов 7+ (эскалация)",
		"Медиана (P50)", "Сумма вотчлиста",
	} {
		if !strings.Contains(s, want) {
			t.Fatalf("в сводке нет строки %q", want)
		}
	}

	// Оценка WB: официальное название дословно + атрибуция.
	for _, want := range []string{"Неликвид", "Баланс", "Дефицит", "официальные, из документации API Wildberries"} {
		if !strings.Contains(s, want) {
			t.Fatalf("в блоке «Оценка WB» нет %q", want)
		}
	}

	// Глоссарий: колонки активного набора описаны.
	for _, want := range []string{"Дней без заказов", "Отзывов (группа)", "н/д ≠ 0"} {
		if !strings.Contains(s, want) {
			t.Fatalf("в глоссарии нет строки %q", want)
		}
	}
	// Глоссарий 01.12: ценовые оговорки — цена ПРОДАВЦА vs витринные слои площадки.
	for _, want := range []string{"цена ПРОДАВЦА из Seller API", "×0,79", "×0,97 клуб", "верхнюю границу"} {
		if !strings.Contains(s, want) {
			t.Fatalf("в глоссарии нет ценовой оговорки 01.12 %q", want)
		}
	}

	// slow-only: вырожденные колонки спрятаны И из таблицы, И из глоссария.
	for _, banned := range []string{"Выкуп %", "Темп зак/д", "Риск распродажи", "Вопросов"} {
		if strings.Contains(s, banned) {
			t.Fatalf("вырожденная колонка %q попала в slow-only дашборд", banned)
		}
	}
	// v2.0: новые колонки не вырождены для slow start — остаются (сводка соседа, п.2).
	for _, want := range []string{"Отменённых", "Размеров всего", "Доступно разм. %", "Посл. поставка", "Статус поставки", "Позиция в поиске"} {
		if !strings.Contains(s, want) {
			t.Fatalf("новая колонка v2.0 %q отсутствует в slow-only дашборде", want)
		}
	}
	// v2.1+v2.2: ценовой контекст — все колонки не вырождены, остаются в slow-only.
	for _, want := range []string{"Цена WB", "Цена Клуб WB", "Скидка %", "Цена ОЭК", "Цена WB менялась 14д", "Переоценка ОЭК 14д"} {
		if !strings.Contains(s, want) {
			t.Fatalf("ценовая колонка v2.1/v2.2 %q отсутствует в slow-only дашборде", want)
		}
	}
	// v2.2: заголовок v2.1 «Переоценка 14д» переименован (терминология 30.11).
	if strings.Contains(s, "Переоценка 14д") {
		t.Fatal("старый заголовок «Переоценка 14д» не должен встречаться после v2.2")
	}
}

func TestExportHTMLFullModeColumns(t *testing.T) {
	rows := []SnapshotRow{slowRow(1, 3)}
	stall := slowRow(2, 5)
	stall.Signal = signalStall
	rows = append(rows, stall)
	p := buildPayload(rows, "2026-11-29", "wb_data_test", testCfg())
	path := filepath.Join(t.TempDir(), "full.html")
	if _, err := exportHTML(p, path, testCfg()); err != nil {
		t.Fatalf("exportHTML: %v", err)
	}
	raw, err := os.ReadFile(path) //nolint:gosec // путь — из t.TempDir(), не внешний ввод
	if err != nil {
		t.Fatalf("чтение: %v", err)
	}
	for _, want := range []string{"Выкуп %", "Темп зак/д", "Запас дней", "Вопросов", "Остановка продаж"} {
		if !strings.Contains(string(raw), want) {
			t.Fatalf("в полном режиме нет колонки/строки %q", want)
		}
	}
	// Убранные v2.0 колонки не возвращаются даже в полном режиме.
	for _, banned := range []string{"Последний заказ", "Дней воронки", "Длина назв.", "Длина опис.", "Фото шт.", "Видео", "Характ. шт.", "Значимый ост.", "Размеров 1С", "Склад 1С", "Ряд WB/1С"} {
		if strings.Contains(string(raw), banned) {
			t.Fatalf("колонка v1.x %q не должна рендериться в v2.0", banned)
		}
	}
}

func TestFmtIntRu(t *testing.T) {
	cases := map[int]string{0: "0", 999: "999", 1000: "1\u2009000", 1570: "1\u2009570", -4200: "-4\u2009200"}
	for in, want := range cases {
		if got := fmtIntRu(in); got != want {
			t.Fatalf("fmtIntRu(%d) = %q, ожидалось %q", in, got, want)
		}
	}
}

func TestFmtRub(t *testing.T) {
	if got := fmtRub(1000000); got != "1 000 000 ₽" {
		t.Fatalf("fmtRub: %q", got)
	}
}

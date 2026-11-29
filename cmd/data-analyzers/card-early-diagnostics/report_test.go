// report_test.go — регрессии рендера xlsx (без БД; временный файл в t.TempDir).
package main

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xuri/excelize/v2"
)

// TestEscalationSheetColumnAlignment — заголовок и значение каждой колонки листа
// «7+ дней» обязаны стоять в одной колонке. Регрессия аудита 09.11 (P1): шапка
// писалась по исходному индексу reportColumns (дырка на пропущенной «Фото»),
// данные — по плотному счётчику, значения уезжали на колонку влево.
func TestEscalationSheetColumnAlignment(t *testing.T) {
	cfg := defaultConfig()
	const today = "2026-11-09"
	rows := mockRows(cfg, today)
	sortRows(rows)

	path := filepath.Join(t.TempDir(), "escalation.xlsx")
	if err := exportXLSX(rows, path, cfg, nil, false, today, "testrev"); err != nil {
		t.Fatalf("exportXLSX: %v", err)
	}
	f, err := excelize.OpenFile(path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer f.Close()

	const sheet = "7+ дней"
	// Ожидаемые заголовки — плотный список без фото-колонок.
	want := make([]string, 0, len(reportColumns))
	for _, c := range reportColumns {
		if c.header == "Фото" || c.header == "Ссылка на фото" {
			continue
		}
		want = append(want, c.header)
	}
	esc := make([]Row, 0)
	for _, r := range rows {
		if r.FullDays >= 7 {
			esc = append(esc, r)
		}
	}
	if len(esc) == 0 {
		t.Fatal("моки должны давать строки 7+ дней")
	}

	for j, h := range want {
		col := j + 1
		gotHeader, _ := f.GetCellValue(sheet, cellName(col, 4))
		if gotHeader != h {
			t.Errorf("col %d: заголовок = %q, want %q", col, gotHeader, h)
			continue
		}
		// Значение первой строки листа — из value() колонки с этим заголовком
		// (№ — порядковый номер, для первой строки 1).
		var exp any
		for _, c := range reportColumns {
			if c.header == h {
				exp = c.value(&esc[0])
				if h == "№" {
					exp = 1
				}
			}
		}
		gotVal, _ := f.GetCellValue(sheet, cellName(col, 5))
		if gotVal != anyToString(exp) {
			t.Errorf("col %d (%s): значение = %q, want %q", col, h, gotVal, anyToString(exp))
		}
	}
}

// TestReportColumnsSlowStartMode — набор колонок по режиму (семаудит kb/24):
// slow-start-only убирает ровно вырожденные колонки, сохраняя порядок мастера;
// дефолт = мастер бит-в-бит (совместимость); глоссарий покрывает активный набор.
func TestReportColumnsSlowStartMode(t *testing.T) {
	full := activeReportColumns(defaultConfig())
	if len(full) != len(reportColumns) {
		t.Fatalf("дефолт: activeReportColumns = %d колонок, want %d (мастер)", len(full), len(reportColumns))
	}

	slow := defaultConfig()
	slow.Watch.Signals = []string{SignalSlowStart}
	cols := activeReportColumns(slow)

	excluded := map[string]bool{
		"Сигнал": true, "Выкуп %": true, "Заказов 14д": true,
		"Темп зак/д": true, "Запас дней": true, "Риск распродажи": true, "Вопросов": true,
	}
	if want := len(reportColumns) - len(excluded); len(cols) != want {
		t.Errorf("slow-only: %d колонок, want %d", len(cols), want)
	}
	for _, c := range cols {
		if excluded[c.header] {
			t.Errorf("колонка %q должна быть исключена в slow-start-only", c.header)
		}
		if _, ok := glossary[c.header]; !ok {
			t.Errorf("колонка %q: нет записи в glossary.go", c.header)
		}
	}
	// Ядро ОЭК-диагностики на месте; отзывы остаются групповыми (вердикт С3).
	for _, h := range []string{
		"Дней без заказов", "Откр→Корз %", "Корз→Зак %", "Достоверн.",
		"Рейтинг 0-10", "Отзывов (группа)", "Доступно разм. %",
		"Посл. поставка", "Отменённых",
		"Держит ₽ WB", "Остаток ₽ розн.", "Приоритет", "Главная гипотеза",
	} {
		found := false
		for _, c := range cols {
			if c.header == h {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("slow-only: колонка %q обязана остаться", h)
		}
	}
	// Порядок сохранён: активный набор — подпоследовательность мастера.
	idx := 0
	for _, c := range reportColumns {
		if idx < len(cols) && c.header == cols[idx].header {
			idx++
		}
	}
	if idx != len(cols) {
		t.Errorf("slow-only: порядок колонок расходится с мастером (%d/%d)", idx, len(cols))
	}

	// Сквозной рендер: шапка «Вотчлиста» идёт по активному набору (проводка cols
	// через exportXLSX), а не по мастеру.
	const today = "2026-11-09"
	rows := mockRows(slow, today)
	sortRows(rows)
	path := filepath.Join(t.TempDir(), "slow-start.xlsx")
	if err := exportXLSX(rows, path, slow, nil, false, today, "testrev"); err != nil {
		t.Fatalf("exportXLSX (slow-only): %v", err)
	}
	f, err := excelize.OpenFile(path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer f.Close()
	for i, c := range cols {
		got, _ := f.GetCellValue("Вотчлист", cellName(i+1, 1))
		if got != c.header {
			t.Errorf("Вотчлист col %d: заголовок = %q, want %q", i+1, got, c.header)
		}
	}
	got, _ := f.GetCellValue("Вотчлист", cellName(len(cols)+1, 1))
	if got != "" {
		t.Errorf("Вотчлист col %d: лишняя колонка %q после активного набора", len(cols)+1, got)
	}
}

// TestGlossaryCoversAllColumns — семантическое ядро: каждая колонка отчёта
// обязана иметь глоссарий (смысл + сырьё). Новая колонка без описания роняет
// тест раньше, чем уедет в рассылку.
func TestGlossaryCoversAllColumns(t *testing.T) {
	if len(glossary) == 0 {
		t.Fatal("глоссарий пуст")
	}
	for _, c := range reportColumns {
		g, ok := glossary[c.header]
		if !ok {
			t.Errorf("колонка %q: нет записи в glossary.go", c.header)
			continue
		}
		if g.meaning == "" || g.source == "" {
			t.Errorf("колонка %q: смысл/сырьё пустые", c.header)
		}
	}
	// Обратное направление: глоссарий без мёртвых записей.
	for h := range glossary {
		found := false
		for _, c := range reportColumns {
			if c.header == h {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("глоссарий %q: колонки в отчёте нет (мёртвая запись)", h)
		}
	}
}

func cellName(col, row int) string {
	name, _ := excelize.CoordinatesToCellName(col, row)
	return name
}

// anyToString — как excelize хранит значение ячейки (nil → пусто).
func anyToString(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	default:
		return fmt.Sprint(x)
	}
}

// TestAvailabilityRu — русские ярлыки «Доступности» (классификация WB,
// сваггер 11-analytics.yaml availabilityFilters); неизвестный код не маскируется.
func TestAvailabilityRu(t *testing.T) {
	cases := map[string]string{
		"nonLiquid":    "залежался (неликвид)",
		"balanced":     "баланс (норма)",
		"deficient":    "дефицит (мало товара)",
		"nonActual":    "неактуальный (не сезон)",
		"actual":       "актуальный (продаётся)",
		"invalidData":  "не рассчитано",
		"":             "",
		"somethingNew": "somethingNew",
	}
	for in, want := range cases {
		if got := availabilityRu(in); got != want {
			t.Errorf("availabilityRu(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestAvailabilitySheet — лист «Оценка WB» существует и несёт официальные
// названия категорий WB дословно (не наши пересказы).
func TestAvailabilitySheet(t *testing.T) {
	cfg := defaultConfig()
	rows := mockRows(cfg, "2026-11-09")
	path := filepath.Join(t.TempDir(), "avail.xlsx")
	if err := exportXLSX(rows, path, cfg, nil, false, "2026-11-09", "testrev"); err != nil {
		t.Fatalf("exportXLSX: %v", err)
	}
	f, err := excelize.OpenFile(path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer f.Close()
	const sheet = "Оценка WB"
	if _, err := f.GetSheetIndex(sheet); err != nil {
		t.Fatalf("листа «%s» нет в файле", sheet)
	}
	// Официальные ярлыки WB — по одному на строку данных.
	want := map[string]bool{"Неликвид": false, "Баланс": false, "Дефицит": false,
		"Актуальный": false, "Неактуальный": false, "Не рассчитано": false}
	for row := 7; row < 7+len(availabilityCategories); row++ {
		v, _ := f.GetCellValue(sheet, cellName(2, row))
		if _, ok := want[v]; ok {
			want[v] = true
		}
	}
	for label, seen := range want {
		if !seen {
			t.Errorf("официальный ярлык WB %q отсутствует на листе «Оценка WB»", label)
		}
	}
	// Политика подачи: заголовок листа обязан называть источник — WB, не агент.
	a2, _ := f.GetCellValue(sheet, "A2")
	if !strings.Contains(a2, "Wildberries") {
		t.Errorf("A2 должен указывать источник (Wildberries): %q", a2)
	}
}

// TestGlossaryRelatedTerms — блок «Смежные термины» присутствует и несёт
// атрибуцию «чей термин» (политика подачи: гендир видит происхождение).
func TestGlossaryRelatedTerms(t *testing.T) {
	cfg := defaultConfig()
	rows := mockRows(cfg, "2026-11-10")
	path := filepath.Join(t.TempDir(), "terms.xlsx")
	if err := exportXLSX(rows, path, cfg, nil, false, "2026-11-10", "testrev"); err != nil {
		t.Fatalf("exportXLSX: %v", err)
	}
	f, err := excelize.OpenFile(path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer f.Close()
	const sheet = "Глоссарий"
	found := false
	for row := 1; row < 200; row++ {
		a, _ := f.GetCellValue(sheet, cellName(1, row))
		if strings.Contains(a, "Slow movers") {
			b, _ := f.GetCellValue(sheet, cellName(2, row))
			if !strings.Contains(b, "не WB и не наш") {
				t.Errorf("атрибуция термина Slow movers потерялась: %q", b)
			}
			found = true
		}
	}
	if !found {
		t.Error("термин Slow movers отсутствует в блоке смежных терминов «Глоссария»")
	}
}

// TestInsertPlaceholdersMatchColumns — регресс $N-нумерации insertRowSQL
// (готча v1: добавление колонки сбивает счёт выражений VALUES vs колонок,
// tx откатывается на первом же прогоне). Колонки INSERT, плейсхолдеры VALUES
// и updated_at (inline TO_CHAR) обязаны сходиться без дыр в нумерации.
func TestInsertPlaceholdersMatchColumns(t *testing.T) {
	const head = "INSERT INTO analytical.card_health_daily ("
	const valMark = ") VALUES ("

	hi := strings.Index(insertRowSQL, head)
	vi := strings.Index(insertRowSQL, valMark)
	if hi < 0 || vi < 0 || vi < hi {
		t.Fatal("insertRowSQL: не найдены секции колонок/VALUES")
	}
	colsPart := insertRowSQL[hi+len(head) : vi]
	valsPart := insertRowSQL[vi+len(valMark):]
	// Отрезаем inline-хвост updated_at (TO_CHAR без плейсхолдера).
	if idx := strings.Index(valsPart, "TO_CHAR"); idx >= 0 {
		valsPart = valsPart[:idx]
	}

	var cols []string
	for _, c := range strings.Split(colsPart, ",") {
		c = strings.TrimSpace(c)
		if c != "" {
			cols = append(cols, c)
		}
	}
	// updated_at — единственная колонка без плейсхолдера (inline TO_CHAR).
	var placeholders []int
	seen := map[int]bool{}
	for _, f := range strings.FieldsFunc(valsPart, func(r rune) bool { return r == '$' || r == ',' || r == ')' || r == '\n' || r == ' ' || r == '\t' }) {
		if f == "" {
			continue
		}
		n := 0
		ok := true
		for _, ch := range f {
			if ch < '0' || ch > '9' {
				ok = false
				break
			}
			n = n*10 + int(ch-'0')
		}
		if !ok {
			t.Fatalf("VALUES содержит нечисловой токен после $: %q", f)
		}
		if seen[n] {
			t.Errorf("плейсхолдер $%d повторяется", n)
		}
		seen[n] = true
		placeholders = append(placeholders, n)
	}
	if want := len(cols) - 1; len(placeholders) != want {
		t.Errorf("плейсхолдеров %d, а колонок %d (ожидалось %d): UPDATED_AT-инлайн или счёт сломан",
			len(placeholders), len(cols), want)
	}
	for i := 1; i <= len(placeholders); i++ {
		if !seen[i] {
			t.Errorf("дыра в нумерации: $%d отсутствует", i)
		}
	}
	if !strings.Contains(insertRowSQL, "TO_CHAR(NOW()") {
		t.Error("updated_at должен оставаться inline (TO_CHAR) без плейсхолдера")
	}
}

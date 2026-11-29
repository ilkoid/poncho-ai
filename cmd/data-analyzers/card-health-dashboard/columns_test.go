// columns_test.go — инварианты набора колонок: глоссарий покрывает все
// заголовки мастера, slow-only исключает ровно вырожденные колонки.
package main

import "testing"

func TestGlossaryCoversAllColumns(t *testing.T) {
	if missing := glossaryCoversColumns(masterDashCols); len(missing) > 0 {
		t.Fatalf("глоссарий не покрывает колонки: %v", missing)
	}
	if missing := glossaryCoversColumns(tooltipFields); len(missing) > 0 {
		t.Fatalf("глоссарий не покрывает поля подсказки: %v", missing)
	}
}

func TestActiveDashColsFull(t *testing.T) {
	got := activeDashCols(false)
	if len(got) != len(masterDashCols) {
		t.Fatalf("полный набор = %d колонок, мастер = %d", len(got), len(masterDashCols))
	}
}

func TestActiveDashColsSlowOnly(t *testing.T) {
	got := activeDashCols(true)
	want := 7 // Сигнал, Выкуп %, Заказов 14д, Темп зак/д, Запас дней, Риск распродажи, Вопросов
	if len(masterDashCols)-len(got) != want {
		t.Fatalf("slow-only исключил %d колонок, ожидалось %d", len(masterDashCols)-len(got), want)
	}
	for _, c := range got {
		if slowStartExcludedKeys[c.Key] {
			t.Fatalf("вырожденная колонка %q осталась в slow-only наборе", c.Header)
		}
	}
	// Вырожденный набор совпадает с заголовками источника (slowStartExcludedHeaders).
	excluded := map[string]bool{
		"Сигнал": true, "Выкуп %": true, "Заказов 14д": true, "Темп зак/д": true,
		"Запас дней": true, "Риск распродажи": true, "Вопросов": true,
	}
	seen := map[string]bool{}
	for _, c := range masterDashCols {
		if slowStartExcludedKeys[c.Key] {
			if !excluded[c.Header] {
				t.Fatalf("колонка %q исключена в дашборде, но не вырождена у источника", c.Header)
			}
			seen[c.Header] = true
		}
	}
	for h := range excluded {
		if !seen[h] {
			t.Fatalf("источник исключает %q, дашборд — нет", h)
		}
	}
}

func TestDashColsKeysUnique(t *testing.T) {
	seen := map[string]bool{}
	for _, c := range masterDashCols {
		if seen[c.Key] {
			t.Fatalf("дубль ключа %q", c.Key)
		}
		seen[c.Key] = true
	}
}

package mpstatsozon

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

// TestKeywordFrequency_Decode — GET /keywords/frequency: path/method/параметр,
// нормализация слова, null ≠ 0 в frequency, Raw заполнен.
func TestKeywordFrequency_Decode(t *testing.T) {
	var gotMethod, gotQuery string
	src := newTestSource(t, func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		if r.URL.Path != "/keywords/frequency" {
			t.Errorf("path = %q, want /keywords/frequency", r.URL.Path)
		}
		gotQuery = r.URL.Query().Get("keyword")
		if strings.Contains(r.URL.RawQuery, "fbs=") {
			t.Errorf("fbs НЕ должен передаваться на Ozon: %s", r.URL.RawQuery)
		}
		_, _ = w.Write([]byte(`[
			{"date":"2026-12-07","frequency":259421},
			{"date":"2026-11-30","frequency":null}]`))
	})
	rows, err := src.KeywordFrequency(context.Background(), "  Куртка ")
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if gotMethod != http.MethodGet {
		t.Errorf("method = %s, want GET", gotMethod)
	}
	if gotQuery != "куртка" {
		t.Errorf("keyword = %q, want нормализованный «куртка»", gotQuery)
	}
	if len(rows) != 2 {
		t.Fatalf("rows=%d, want 2", len(rows))
	}
	if rows[0].Keyword != "куртка" || rows[0].Date != "2026-12-07" {
		t.Errorf("row0: %+v", rows[0])
	}
	if !rows[0].Frequency.IsSet() || rows[0].Frequency.Float() != 259421 {
		t.Errorf("frequency row0: %+v", rows[0].Frequency)
	}
	if rows[1].Frequency.IsSet() {
		t.Errorf("null frequency должен остаться не заданным, got %+v", rows[1].Frequency)
	}
	if len(rows[0].Raw) == 0 || !strings.Contains(string(rows[0].Raw), "259421") {
		t.Errorf("Raw не заполнен: %q", rows[0].Raw)
	}
}

// TestKeywordFrequency_ContractDrift — null-ответ и неразобранная дата —
// ошибки (пустой ключ PK молча пропал бы на записи); [] — валидное «нет данных».
func TestKeywordFrequency_ContractDrift(t *testing.T) {
	src := newTestSource(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`null`))
	})
	if _, err := src.KeywordFrequency(context.Background(), "куртка"); err == nil {
		t.Error("ответ null должен быть ошибкой (ответ не массив)")
	}

	src = newTestSource(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`[{"date":"07.12.2026","frequency":1}]`))
	})
	if _, err := src.KeywordFrequency(context.Background(), "куртка"); err == nil {
		t.Error("неразобранная дата должна быть ошибкой")
	}

	src = newTestSource(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`[]`))
	})
	rows, err := src.KeywordFrequency(context.Background(), "куртка")
	if err != nil || len(rows) != 0 {
		t.Errorf("пустой массив — валидное «нет данных»: rows=%d err=%v", len(rows), err)
	}

	if _, err := src.KeywordFrequency(context.Background(), "   "); err == nil {
		t.Error("пустой keyword должен быть ошибкой до HTTP")
	}
}

// TestItemKeywords_Decode — GET /items/{id}/keywords?d1&d2: path из id,
// явные d1/d2, без fbs; null в positions сохраняется, служебные поля
// заполнены, Raw есть.
func TestItemKeywords_Decode(t *testing.T) {
	var gotPath, gotD1, gotD2 string
	src := newTestSource(t, func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotD1 = r.URL.Query().Get("d1")
		gotD2 = r.URL.Query().Get("d2")
		if strings.Contains(r.URL.RawQuery, "fbs=") {
			t.Errorf("fbs НЕ должен передаваться на Ozon: %s", r.URL.RawQuery)
		}
		_, _ = w.Write([]byte(`[
			{"query":"куртка зимняя","count":25,"total":0,"avg_position":2,"positions":[null,2,3]},
			{"query":"пуховик","count":38,"total":0,"avg_position":1,"positions":[1,1,1]}]`))
	})
	rows, err := src.ItemKeywords(context.Background(), 5421314738, "2026-11-11", "2026-12-08")
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if gotPath != "/items/5421314738/keywords" {
		t.Errorf("path = %q", gotPath)
	}
	if gotD1 != "2026-11-11" || gotD2 != "2026-12-08" {
		t.Errorf("d1/d2 = %q/%q, want явные даты окна", gotD1, gotD2)
	}
	if len(rows) != 2 {
		t.Fatalf("rows=%d, want 2", len(rows))
	}
	r := rows[0]
	if r.NMID != 5421314738 || r.SnapshotDate != "2026-12-08" ||
		r.WindowD1 != "2026-11-11" || r.WindowD2 != "2026-12-08" {
		t.Errorf("служебные поля не заполнены: %+v", r)
	}
	if r.Query != "куртка зимняя" || r.Count.Float() != 25 || r.Total.Float() != 0 {
		t.Errorf("row decode: %+v", r)
	}
	if r.Positions.Len() != 3 || r.Positions.NonNil() != 2 || r.Positions[0] != nil {
		t.Errorf("positions: len=%d nonNil=%d %v (null ≠ 0)", r.Positions.Len(), r.Positions.NonNil(), r.Positions)
	}
	if len(r.Raw) == 0 || !strings.Contains(string(r.Raw), "positions") {
		t.Errorf("Raw пуст: %q", r.Raw)
	}
}

// TestItemKeywords_Validation — пустые/неразобранные d1/d2 и nmID <= 0 —
// ошибки до HTTP; null-ответ — контрактный дрейф; [] — валидно.
func TestItemKeywords_Validation(t *testing.T) {
	// Хендлер не должен вызваться ни разу для невалидных аргументов.
	src := newTestSource(t, func(_ http.ResponseWriter, r *http.Request) {
		t.Errorf("HTTP-вызов при невалидных аргументах: %s", r.URL)
	})
	ctx := context.Background()
	if _, err := src.ItemKeywords(ctx, 0, "2026-11-11", "2026-12-08"); err == nil {
		t.Error("nmID <= 0 должен быть ошибкой")
	}
	if _, err := src.ItemKeywords(ctx, 1, "", "2026-12-08"); err == nil {
		t.Error("пустой d1 должен быть ошибкой (дефолтное окно ручки не годится)")
	}
	if _, err := src.ItemKeywords(ctx, 1, "2026-11-11", ""); err == nil {
		t.Error("пустой d2 должен быть ошибкой")
	}
	if _, err := src.ItemKeywords(ctx, 1, "11.11.2026", "2026-12-08"); err == nil {
		t.Error("неразобранный d1 должен быть ошибкой")
	}

	src = newTestSource(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`null`))
	})
	if _, err := src.ItemKeywords(context.Background(), 1, "2026-11-11", "2026-12-08"); err == nil {
		t.Error("ответ null должен быть ошибкой (ответ не массив)")
	}

	src = newTestSource(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`[]`))
	})
	rows, err := src.ItemKeywords(context.Background(), 1, "2026-11-11", "2026-12-08")
	if err != nil || len(rows) != 0 {
		t.Errorf("пустой массив — валидное «нет слов»: rows=%d err=%v", len(rows), err)
	}
}

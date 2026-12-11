package wb

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestGetTariffsCommission_Decode: GET /api/v1/tariffs/commission с locale=ru;
// поля Fee (10-rates.yaml:759) — числа, но flexFloat принимает и строки.
func TestGetTariffsCommission_Decode(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("method = %s, want GET", r.Method)
		}
		if r.URL.Path != tariffsCommissionPath {
			t.Errorf("path = %s, want %s", r.URL.Path, tariffsCommissionPath)
		}
		if got := r.URL.Query().Get("locale"); got != "ru" {
			t.Errorf("locale = %q, want ru", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"report": [{
				"parentID": 1,
				"parentName": "Одежда",
				"subjectID": 69,
				"subjectName": "Блузки",
				"kgvpBooking": 15.5,
				"kgvpMarketplace": "18",
				"kgvpPickup": 12,
				"kgvpSupplier": 10.5,
				"kgvpSupplierExpress": 22,
				"paidStorageKgvp": 25.75
			}]
		}`))
	}))
	defer srv.Close()

	c := New("WB_STAT")
	c.SetHTTPClient(srv.Client())

	out, err := c.GetTariffsCommission(context.Background(), srv.URL, 60000, 10, "ru")
	if err != nil {
		t.Fatalf("GetTariffsCommission: %v", err)
	}
	if len(out.Report) != 1 {
		t.Fatalf("report rows = %d, want 1", len(out.Report))
	}
	item := out.Report[0]
	if item.ParentID != 1 || item.SubjectID != 69 || item.SubjectName != "Блузки" {
		t.Errorf("ids = %+v", item)
	}
	if !floatEq(float64(item.KgvpBooking), 15.5) ||
		!floatEq(float64(item.KgvpMarketplace), 18) ||
		!floatEq(float64(item.KgvpSupplierExpress), 22) ||
		!floatEq(float64(item.PaidStorageKgvp), 25.75) {
		t.Errorf("commissions = %+v", item)
	}
}

// TestGetTariffsCommission_NoContent: 204 — пустой результат, nil-ошибка.
func TestGetTariffsCommission_NoContent(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	c := New("WB_STAT")
	c.SetHTTPClient(srv.Client())

	out, err := c.GetTariffsCommission(context.Background(), srv.URL, 60000, 10, "")
	if err != nil {
		t.Fatalf("GetTariffsCommission: %v", err)
	}
	if out == nil || len(out.Report) != 0 {
		t.Fatalf("out = %+v, want empty report", out)
	}
}

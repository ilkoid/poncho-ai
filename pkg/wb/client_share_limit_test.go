package wb

import (
	"context"
	"testing"

	"golang.org/x/time/rate"
)

// TestShareRateLimit_AliasesResolveToCanonical — ручки, объединённые
// ShareRateLimit, обязаны бить в ОДИН limiter и один адаптив: три раздельных
// ведра дали бы 3× лимит (429-шторм). Проверяем разрешение алиаса и то, что
// getOrCreateLimiter не создаёт отдельный лимитер для alias-ручки.
func TestShareRateLimit_AliasesResolveToCanonical(t *testing.T) {
	c := New("test_key")
	c.SetRateLimit("canonical", 100, 5, 100, 5)
	c.ShareRateLimit("canonical", "alias1", "alias2")

	canonical, ok := c.limiters["canonical"]
	if !ok {
		t.Fatal("canonical limiter не зарегистрирован")
	}
	for _, alias := range []string{"alias1", "alias2"} {
		if got := c.resolveToolID(alias); got != "canonical" {
			t.Errorf("resolveToolID(%q) = %q, want canonical", alias, got)
		}
		if got := c.getOrCreateLimiter(alias, 999, 99); got != canonical {
			t.Errorf("getOrCreateLimiter(%q) вернул не общий лимитер", alias)
		}
	}
}

// TestShareRateLimit_429OnAliasDropsCanonicalToAPIFloor — 429 на alias-ручке
// снижает ОБЩИЙ limiter до api floor канонического toolID (адаптив общий),
// а не отдельное ведро алиаса.
func TestShareRateLimit_429OnAliasDropsCanonicalToAPIFloor(t *testing.T) {
	mockHTTP := newMockHTTP("0")
	c := New("test_key")
	c.SetHTTPClient(mockHTTP)
	c.SetRateLimit("canonical", 6000, 100, 3000, 100)
	c.ShareRateLimit("canonical", "alias")

	var result []map[string]any
	err := c.Get(context.Background(), "alias", "https://api.example.com", testFallbackRate, testFallbackBurst, "/test", nil, &result)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := mockHTTP.requestCount(); got != 2 {
		t.Errorf("request count = %d, want 2 (429 + retry)", got)
	}
	got := c.limiters["canonical"].Limit()
	want := rate.Limit(float64(testAPIRate) / 60.0)
	if got != want {
		t.Errorf("canonical limit = %v, want %v (api floor после 429 на alias)", got, want)
	}
}

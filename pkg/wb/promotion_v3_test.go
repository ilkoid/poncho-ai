package wb

import (
	"context"
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
)

// Фикстуры — обрезанные одиночные объекты из живых ответов WB (разведка
// 03.12, /tmp/api-scout-2026-12-03/): 5 пар v2+v3 с одним advertId + один
// v3-объект с ended=null. Ключей внутри нет — это API-ответы.

func loadFixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatalf("read fixture %s: %v", name, err)
	}
	return data
}

// pairsV2V3 — пары фикстур (v2-объект, v3-объект) одной кампании:
// manual/search, manual/recommendations, mixed (два типа ставок),
// unified (combined), отменённая status=8 (started=null, ended=дата).
var pairsV2V3 = []struct{ v2, v3 string }{
	{"v2_manual_search.json", "v3_manual_search.json"},
	{"v2_manual_reco.json", "v3_manual_reco.json"},
	{"v2_mixed.json", "v3_mixed.json"},
	{"v2_unified.json", "v3_unified.json"},
	{"v2_canceled.json", "v3_canceled.json"},
}

// TestMapV3AdvertEquivalence — главный инвариант миграции: unmarshal v2-объекта
// в AdvertDetail тождественен unmarshal v3-объекта в V3Advert → mapV3Advert
// по ВСЕМ полям AdvertDetail. Ставки сравниваются байт-в-байт (копейки),
// ended(null) → v2-сентинел deleted, started(null) → "".
func TestMapV3AdvertEquivalence(t *testing.T) {
	for _, p := range pairsV2V3 {
		t.Run(p.v3, func(t *testing.T) {
			var want AdvertDetail
			if err := json.Unmarshal(loadFixture(t, p.v2), &want); err != nil {
				t.Fatalf("unmarshal v2: %v", err)
			}
			var raw V3Advert
			if err := json.Unmarshal(loadFixture(t, p.v3), &raw); err != nil {
				t.Fatalf("unmarshal v3: %v", err)
			}
			got := mapV3Advert(raw)
			if !reflect.DeepEqual(got, want) {
				t.Errorf("mapV3Advert = %+v\nwant (v2)   = %+v", got, want)
			}
		})
	}
}

// TestMapV3AdvertCamelCaseParse — парсинг camelCase-ключей v3 (advertId,
// paymentType, nmId, canChangeNms) и bid-массива по типам.
func TestMapV3AdvertCamelCaseParse(t *testing.T) {
	var raw V3Advert
	if err := json.Unmarshal(loadFixture(t, "v3_manual_search.json"), &raw); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if raw.AdvertID != 42477433 {
		t.Errorf("advertId = %d, want 42477433", raw.AdvertID)
	}
	if raw.Settings.PaymentType != "cpm" {
		t.Errorf("paymentType = %q, want cpm", raw.Settings.PaymentType)
	}
	if len(raw.Nms) != 1 || raw.Nms[0].NmID != 1484337636 {
		t.Fatalf("nms = %+v, want один nmId=1484337636", raw.Nms)
	}
	if len(raw.Nms[0].Bids) != 1 || raw.Nms[0].Bids[0].Type != "search" || raw.Nms[0].Bids[0].Value != 33600 {
		t.Errorf("bids = %+v, want [{search 33600}] (копейки)", raw.Nms[0].Bids)
	}
	if !raw.Restrictions.CanChangeNms {
		t.Error("restrictions.canChangeNms = false, want true")
	}
	if raw.Timestamps.Started == nil || *raw.Timestamps.Started != "2026-12-03T17:57:34.187567+03:00" {
		t.Errorf("started = %v, want микросекунды passthrough", raw.Timestamps.Started)
	}
}

// TestMapV3AdvertEndedNullSentinel — ended:null (кампания не удалена) →
// v2-сентинел "2100-01-01T00:00:00+03:00": байтовая совместимость UPDATE
// существующих репозиториев (они сравнивают/пишут v2-строку).
func TestMapV3AdvertEndedNullSentinel(t *testing.T) {
	var raw V3Advert
	if err := json.Unmarshal(loadFixture(t, "v3_ended_null.json"), &raw); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if raw.Timestamps.Ended != nil {
		t.Fatalf("fixture ended = %v, want null", raw.Timestamps.Ended)
	}
	got := mapV3Advert(raw)
	if got.Timestamps.Deleted != v2DeletedSentinel {
		t.Errorf("deleted = %q, want сентинел %q", got.Timestamps.Deleted, v2DeletedSentinel)
	}
}

// TestMapV3AdvertStartedNullEmptyString — started:null (неотправленная) → ""
// — так же парсит v2 в Go-string поле.
func TestMapV3AdvertStartedNullEmptyString(t *testing.T) {
	var raw V3Advert
	if err := json.Unmarshal(loadFixture(t, "v3_canceled.json"), &raw); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if raw.Timestamps.Started != nil {
		t.Fatalf("fixture started = %v, want null", raw.Timestamps.Started)
	}
	got := mapV3Advert(raw)
	if got.Timestamps.Started != "" {
		t.Errorf("started = %q, want \"\"", got.Timestamps.Started)
	}
	// Отменённая кампания: ended=дата отмены прокидывается в deleted как есть.
	if got.Timestamps.Deleted != "2025-11-01T16:11:55.577609+03:00" {
		t.Errorf("deleted = %q, want дату отмены", got.Timestamps.Deleted)
	}
}

// TestMapV3AdvertStatus8Accepted — живой status=8 (отменена) вне enum спеки
// v3: парсится и маппится как int без валидации.
func TestMapV3AdvertStatus8Accepted(t *testing.T) {
	var raw V3Advert
	if err := json.Unmarshal(loadFixture(t, "v3_canceled.json"), &raw); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if got := mapV3Advert(raw).Status; got != 8 {
		t.Errorf("status = %d, want 8 (живой статус вне enum спеки)", got)
	}
}

// TestMapV3AdvertUnifiedBidDuplicated — unified: bids[{type:"combined"}] →
// ОБА поля ставки равны Value; placements:["combined"] → {true,true}.
func TestMapV3AdvertUnifiedBidDuplicated(t *testing.T) {
	var raw V3Advert
	if err := json.Unmarshal(loadFixture(t, "v3_unified.json"), &raw); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	got := mapV3Advert(raw)
	if got.BidType != "unified" {
		t.Errorf("bidType = %q, want unified", got.BidType)
	}
	if !got.Settings.Placements.Search || !got.Settings.Placements.Recommendations {
		t.Errorf("placements = %+v, want {true true} из [combined]", got.Settings.Placements)
	}
	b := got.NmSettings[0].BidsKopecks
	if b.Search != 14700 || b.Recommendations != 14700 {
		t.Errorf("bids = %+v, want оба поля 14700 (v2 дублирует combined-ставку)", b)
	}
}

// TestMapV3AdvertAbsentBidTypeZero — отсутствующий тип ставки → 0
// (как в v2: bids_kopecks.recommendations=0 при search-only кампании).
func TestMapV3AdvertAbsentBidTypeZero(t *testing.T) {
	var raw V3Advert
	if err := json.Unmarshal(loadFixture(t, "v3_manual_search.json"), &raw); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	got := mapV3Advert(raw)
	b := got.NmSettings[0].BidsKopecks
	if b.Search != 33600 || b.Recommendations != 0 {
		t.Errorf("bids = %+v, want {search:33600 recommendations:0} (отсутствующий тип = 0)", b)
	}
	if got.Settings.Placements.Search != true || got.Settings.Placements.Recommendations != false {
		t.Errorf("placements = %+v, want {true false}", got.Settings.Placements)
	}
}

// TestGetV3AdvertsByIDsBatchGuard — контракт: >50 ID за вызов → ошибка
// (батчинг — ответственность вызывающего). Guard срабатывает до HTTP.
func TestGetV3AdvertsByIDsBatchGuard(t *testing.T) {
	c := &Client{}
	ids := make([]int, 51)
	for i := range ids {
		ids[i] = 100000 + i
	}
	_, err := c.GetV3AdvertsByIDs(context.Background(), ids)
	if err == nil {
		t.Fatal("err = nil, want ошибка при 51 ID")
	}
	if !strings.Contains(err.Error(), "50") {
		t.Errorf("err = %v, want упоминание лимита 50", err)
	}
}

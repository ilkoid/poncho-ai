package contentdirs

import (
	"context"
	"fmt"

	"github.com/ilkoid/poncho-ai/pkg/config"
	"github.com/ilkoid/poncho-ai/pkg/wb"
)

// WBSource — тонкий адаптер *wb.Client → Source: только вызовы Content API и
// конвертация wb.* → доменные строки.
//
// Все девять ручек делят ОДНО ведро категории «Контент» (100 req/min, burst 5);
// лимитер настраивается в CLI через SetRateLimit + ShareRateLimit, здесь
// передаются desired-значения ведра.
type WBSource struct {
	client  *wb.Client
	baseURL string
	rl      config.ContentDirsRateLimits
}

var _ Source = (*WBSource)(nil)

// NewWBSource создаёт источник поверх готового клиента WB.
// Пустой baseURL подставляется wb.CardsBaseURL: NewFromConfig не заполняет
// base_url для пользовательских вызовов, а клиент отвергает пустой baseURL.
func NewWBSource(client *wb.Client, baseURL string, rl config.ContentDirsRateLimits) *WBSource {
	if baseURL == "" {
		baseURL = wb.CardsBaseURL
	}
	return &WBSource{client: client, baseURL: baseURL, rl: rl}
}

// Colors отдаёт справочник цветов.
func (s *WBSource) Colors(ctx context.Context) ([]Color, error) {
	items, err := s.client.GetColors(ctx, s.baseURL, s.rl.Content, s.rl.ContentBurst)
	if err != nil {
		return nil, fmt.Errorf("directory/colors: %w", err)
	}
	rows := make([]Color, 0, len(items))
	for _, it := range items {
		rows = append(rows, Color{Name: it.Name, ParentName: it.ParentName})
	}
	return rows, nil
}

// Kinds отдаёт справочник полов/видов (directory/kinds, в wb-клиенте — Genders).
func (s *WBSource) Kinds(ctx context.Context) ([]string, error) {
	items, err := s.client.GetGenders(ctx, s.baseURL, s.rl.Content, s.rl.ContentBurst)
	if err != nil {
		return nil, fmt.Errorf("directory/kinds: %w", err)
	}
	return items, nil
}

// Countries отдаёт справочник стран производства.
func (s *WBSource) Countries(ctx context.Context) ([]Country, error) {
	items, err := s.client.GetCountries(ctx, s.baseURL, s.rl.Content, s.rl.ContentBurst)
	if err != nil {
		return nil, fmt.Errorf("directory/countries: %w", err)
	}
	rows := make([]Country, 0, len(items))
	for _, it := range items {
		rows = append(rows, Country{ID: int64(it.ID), Name: it.Name, FullName: it.FullName})
	}
	return rows, nil
}

// Seasons отдаёт справочник сезонов.
func (s *WBSource) Seasons(ctx context.Context) ([]string, error) {
	items, err := s.client.GetSeasons(ctx, s.baseURL, s.rl.Content, s.rl.ContentBurst)
	if err != nil {
		return nil, fmt.Errorf("directory/seasons: %w", err)
	}
	return items, nil
}

// Vats отдаёт справочник ставок НДС.
func (s *WBSource) Vats(ctx context.Context) ([]string, error) {
	items, err := s.client.GetVats(ctx, s.baseURL, s.rl.Content, s.rl.ContentBurst)
	if err != nil {
		return nil, fmt.Errorf("directory/vat: %w", err)
	}
	return items, nil
}

// TNVEDAll отдаёт полный справочник кодов ТН ВЭД (без isKiz — его нет в этой ручке).
func (s *WBSource) TNVEDAll(ctx context.Context) ([]TNVEDCode, error) {
	items, err := s.client.GetTnvedAll(ctx, s.baseURL, s.rl.Content, s.rl.ContentBurst, "")
	if err != nil {
		return nil, fmt.Errorf("directory/tnved/all: %w", err)
	}
	rows := make([]TNVEDCode, 0, len(items))
	for _, it := range items {
		rows = append(rows, TNVEDCode{Code: it.Tnved, Description: it.Description})
	}
	return rows, nil
}

// OKPDAll отдаёт полный справочник кодов ОКПД2.
func (s *WBSource) OKPDAll(ctx context.Context) ([]OKPDCode, error) {
	items, err := s.client.GetOkpdAll(ctx, s.baseURL, s.rl.Content, s.rl.ContentBurst, "")
	if err != nil {
		return nil, fmt.Errorf("directory/okpd/all: %w", err)
	}
	rows := make([]OKPDCode, 0, len(items))
	for _, it := range items {
		rows = append(rows, OKPDCode{Code: it.Okpd2, Description: it.Description})
	}
	return rows, nil
}

// SubjectTNVED отдаёт коды ТН ВЭД предмета вместе с isKiz.
func (s *WBSource) SubjectTNVED(ctx context.Context, subjectID int64) ([]SubjectTNVED, error) {
	items, err := s.client.GetTnved(ctx, s.baseURL, s.rl.Content, s.rl.ContentBurst, int(subjectID), "")
	if err != nil {
		return nil, fmt.Errorf("directory/tnved subjectID=%d: %w", subjectID, err)
	}
	rows := make([]SubjectTNVED, 0, len(items))
	for _, it := range items {
		rows = append(rows, SubjectTNVED{SubjectID: subjectID, Code: it.Tnved, IsKiz: it.IsKiz})
	}
	return rows, nil
}

// SubjectOKPD отдаёт коды ОКПД2 предмета.
func (s *WBSource) SubjectOKPD(ctx context.Context, subjectID int64) ([]SubjectOKPD, error) {
	items, err := s.client.GetOkpd(ctx, s.baseURL, s.rl.Content, s.rl.ContentBurst, int(subjectID), "")
	if err != nil {
		return nil, fmt.Errorf("directory/okpd subjectId=%d: %w", subjectID, err)
	}
	rows := make([]SubjectOKPD, 0, len(items))
	for _, it := range items {
		rows = append(rows, SubjectOKPD{SubjectID: subjectID, Code: it.Okpd2})
	}
	return rows, nil
}

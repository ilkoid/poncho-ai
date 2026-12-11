package contentdict

import (
	"context"
	"fmt"

	"github.com/ilkoid/poncho-ai/pkg/config"
	"github.com/ilkoid/poncho-ai/pkg/wb"
)

// WBSource — тонкий адаптер *wb.Client → Source: только вызовы Content API и
// конвертация wb.* → доменные строки (int64, BIGINT-совместимо).
type WBSource struct {
	client  *wb.Client
	baseURL string
	rl      config.ContentDictRateLimits
}

var _ Source = (*WBSource)(nil)

// NewWBSource создаёт источник поверх готового клиента WB.
// Пустой baseURL подставляется wb.CardsBaseURL: NewFromConfig не заполняет
// base_url для пользовательских вызовов, а клиент отвергает пустой baseURL.
func NewWBSource(client *wb.Client, baseURL string, rl config.ContentDictRateLimits) *WBSource {
	if baseURL == "" {
		baseURL = wb.CardsBaseURL
	}
	return &WBSource{client: client, baseURL: baseURL, rl: rl}
}

// ParentCategories отдаёт все родительские категории.
func (s *WBSource) ParentCategories(ctx context.Context) ([]ParentCategoryRow, error) {
	items, err := s.client.GetParentCategories(ctx, s.baseURL,
		s.rl.ParentCategories, s.rl.ParentCategoriesBurst)
	if err != nil {
		return nil, fmt.Errorf("parent/all: %w", err)
	}
	rows := make([]ParentCategoryRow, 0, len(items))
	for _, p := range items {
		rows = append(rows, ParentCategoryRow{
			ParentID:  int64(p.ID),
			Name:      p.Name,
			IsVisible: p.IsVisible,
		})
	}
	return rows, nil
}

// Subjects отдаёт все предметы категории (offset-пагинация limit≤1000,
// стоп по короткой странице — GetAllSubjectsLazy).
func (s *WBSource) Subjects(ctx context.Context, parentID int64) ([]SubjectRow, error) {
	items, err := s.client.GetAllSubjectsLazy(ctx, s.baseURL,
		s.rl.Subjects, s.rl.SubjectsBurst, int(parentID))
	if err != nil {
		return nil, fmt.Errorf("object/all parentID=%d: %w", parentID, err)
	}
	rows := make([]SubjectRow, 0, len(items))
	for _, it := range items {
		rows = append(rows, SubjectRow{
			SubjectID:   int64(it.SubjectID),
			ParentID:    int64(it.ParentID),
			SubjectName: it.SubjectName,
			ParentName:  it.ParentName,
		})
	}
	return rows, nil
}

// Characteristics отдаёт характеристики предмета.
func (s *WBSource) Characteristics(ctx context.Context, subjectID int64) ([]CharacteristicRow, error) {
	items, err := s.client.GetCharacteristics(ctx, s.baseURL,
		s.rl.Characteristics, s.rl.CharacteristicsBurst, int(subjectID))
	if err != nil {
		return nil, fmt.Errorf("charcs/%d: %w", subjectID, err)
	}
	rows := make([]CharacteristicRow, 0, len(items))
	for _, it := range items {
		rows = append(rows, CharacteristicRow{
			SubjectID:       int64(it.SubjectID),
			CharcID:         int64(it.CharcID),
			Name:            it.Name,
			Required:        it.Required,
			UnitName:        it.UnitName,
			MaxCount:        it.MaxCount,
			CharcType:       it.CharcType,
			Popular:         it.Popular,
			HasFilter:       it.HasFilter,
			IsVariable:      it.IsVariable,
			ExistNamedField: it.ExistNamedField,
		})
	}
	return rows, nil
}

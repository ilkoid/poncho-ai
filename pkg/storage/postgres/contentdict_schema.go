package postgres

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"
)

// ============================================================================
// Схема словаря WB Content API (RAW-слой, schema public, source-префикс
// wb_content_ — ср. wb_warehouses/wb_transit_tariffs).
//
// Все WB-ID — BIGINT, булевы — нативный BOOLEAN. updated_at — маркер записи:
// DDL-дефолт now(), в INSERT-префиксы НЕ входит (DDL = префикс + 1).
//
// FK ON DELETE CASCADE характеристик на предметы закрывает prune характеристик
// предметов, удаляемых в области замены; stale-набор ПЕРЕЕХАВШЕГО предмета
// чистит явный DELETE в той же tx (contentdict_repo.go).
//
// Единый advisory-ключ всех писателей словаря — 0x57564230434F4E54 («WBCONT»,
// decimal 6293290304351981140), см. contentDictAdvisoryLockSQL.
// ============================================================================

// contentDictParentsDDL — родительские категории (одна строка = категория).
const contentDictParentsDDL = `
CREATE TABLE IF NOT EXISTS wb_content_parent_categories (
    parent_id    BIGINT PRIMARY KEY,
    name         TEXT NOT NULL DEFAULT '',
    is_visible   BOOLEAN NOT NULL DEFAULT FALSE,
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT now()
)`

// contentDictSubjectsDDL — предметы (PK subject_id, индекс по parent_id для
// scoped DELETE частичного прогона).
const contentDictSubjectsDDL = `
CREATE TABLE IF NOT EXISTS wb_content_subjects (
    subject_id   BIGINT PRIMARY KEY,
    parent_id    BIGINT NOT NULL,
    subject_name TEXT NOT NULL DEFAULT '',
    parent_name  TEXT NOT NULL DEFAULT '',
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT now()
)`

// contentDictSubjectsParentIdxDDL — индекс области DELETE/Upsert по категории.
const contentDictSubjectsParentIdxDDL = `
CREATE INDEX IF NOT EXISTS wb_content_subjects_parent_idx
    ON wb_content_subjects (parent_id)`

// contentDictCharacteristicsDDL — характеристики предмета
// (одна строка = характеристика; PK (subject_id, charc_id)).
const contentDictCharacteristicsDDL = `
CREATE TABLE IF NOT EXISTS wb_content_characteristics (
    subject_id        BIGINT NOT NULL REFERENCES wb_content_subjects(subject_id) ON DELETE CASCADE,
    charc_id          BIGINT NOT NULL,
    name              TEXT NOT NULL DEFAULT '',
    required          BOOLEAN NOT NULL DEFAULT FALSE,
    unit_name         TEXT NOT NULL DEFAULT '',
    max_count         INTEGER NOT NULL DEFAULT 0,
    popular           BOOLEAN NOT NULL DEFAULT FALSE,
    charc_type        INTEGER NOT NULL DEFAULT 0,
    has_filter        BOOLEAN NOT NULL DEFAULT FALSE,
    is_variable       BOOLEAN NOT NULL DEFAULT FALSE,
    exist_named_field BOOLEAN NOT NULL DEFAULT FALSE,
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (subject_id, charc_id)
)`

// contentDictMetaDDL — персистентные high-water mark'и последнего полного
// снимка (ключи: parent_categories_high_water, subjects_high_water,
// characteristics_high_water).
const contentDictMetaDDL = `
CREATE TABLE IF NOT EXISTS wb_content_meta (
    key        TEXT PRIMARY KEY,
    int_value  BIGINT NOT NULL DEFAULT 0,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
)`

// contentDictSchemaStatements — DDL по ОДНОМУ statement на Exec (pgx не парсит
// многооператорные блоки с FK/индексами надёжно).
var contentDictSchemaStatements = []struct {
	name string
	sql  string
}{
	{"parent_categories", contentDictParentsDDL},
	{"subjects", contentDictSubjectsDDL},
	{"subjects_parent_idx", contentDictSubjectsParentIdxDDL},
	{"characteristics", contentDictCharacteristicsDDL},
	{"meta", contentDictMetaDDL},
}

// initContentDictSchema создаёт таблицы словаря в PostgreSQL.
func initContentDictSchema(ctx context.Context, pool *pgxpool.Pool) error {
	for _, st := range contentDictSchemaStatements {
		if _, err := pool.Exec(ctx, st.sql); err != nil {
			return fmt.Errorf("contentdict schema (%s): %w", st.name, err)
		}
	}
	return nil
}

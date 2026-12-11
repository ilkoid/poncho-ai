package postgres

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"
)

// ============================================================================
// Схема справочников значений WB Content API (RAW-слой, schema public,
// source-префикс wb_content_dir_).
//
// Коды — TEXT (ТН ВЭД: ведущие нули значимы, '0101210000'; ОКПД2: точки,
// '61.06.90.300'). WB-ID — BIGINT, булевы — нативный BOOLEAN. loaded_at —
// маркер записи: DDL-дефолт now(), в INSERT-префиксы НЕ входит.
//
// FK на wb_content_subjects НЕТ: домены независимы, порядок загрузки не должен
// ломать запись.
//
// Единый advisory-ключ всех писателей — 0x5756423044495253 («WVB0DIRS»,
// decimal 6293290304368366163), не пересекается с contentdict
// (0x57564230434F4E54 «WVB0CONT»). Каждый DDL — отдельным Exec.
// ============================================================================

const contentDirsColorsDDL = `
CREATE TABLE IF NOT EXISTS wb_content_dir_colors (
    name        TEXT PRIMARY KEY,
    parent_name TEXT NOT NULL DEFAULT '',
    loaded_at   TIMESTAMPTZ NOT NULL DEFAULT now()
)`

const contentDirsKindsDDL = `
CREATE TABLE IF NOT EXISTS wb_content_dir_kinds (
    kind      TEXT PRIMARY KEY,
    loaded_at TIMESTAMPTZ NOT NULL DEFAULT now()
)`

const contentDirsCountriesDDL = `
CREATE TABLE IF NOT EXISTS wb_content_dir_countries (
    country_id BIGINT PRIMARY KEY,
    name       TEXT NOT NULL DEFAULT '',
    full_name  TEXT NOT NULL DEFAULT '',
    loaded_at  TIMESTAMPTZ NOT NULL DEFAULT now()
)`

const contentDirsSeasonsDDL = `
CREATE TABLE IF NOT EXISTS wb_content_dir_seasons (
    season    TEXT PRIMARY KEY,
    loaded_at TIMESTAMPTZ NOT NULL DEFAULT now()
)`

const contentDirsVatDDL = `
CREATE TABLE IF NOT EXISTS wb_content_dir_vat (
    rate      TEXT PRIMARY KEY,
    loaded_at TIMESTAMPTZ NOT NULL DEFAULT now()
)`

const contentDirsTNVEDDDL = `
CREATE TABLE IF NOT EXISTS wb_content_dir_tnved (
    tnved       TEXT PRIMARY KEY,
    description TEXT NOT NULL DEFAULT '',
    loaded_at   TIMESTAMPTZ NOT NULL DEFAULT now()
)`

const contentDirsOKPDDDL = `
CREATE TABLE IF NOT EXISTS wb_content_dir_okpd (
    okpd2       TEXT PRIMARY KEY,
    description TEXT NOT NULL DEFAULT '',
    loaded_at   TIMESTAMPTZ NOT NULL DEFAULT now()
)`

const contentDirsSubjectTNVEDDDL = `
CREATE TABLE IF NOT EXISTS wb_content_dir_subject_tnved (
    subject_id BIGINT NOT NULL,
    tnved      TEXT NOT NULL,
    is_kiz     BOOLEAN NOT NULL DEFAULT FALSE,
    loaded_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (subject_id, tnved)
)`

const contentDirsSubjectTNVEDSubjectIdxDDL = `
CREATE INDEX IF NOT EXISTS wb_content_dir_subject_tnved_subject_idx
    ON wb_content_dir_subject_tnved (subject_id)`

const contentDirsSubjectTNVEDCodeIdxDDL = `
CREATE INDEX IF NOT EXISTS wb_content_dir_subject_tnved_tnved_idx
    ON wb_content_dir_subject_tnved (tnved)`

const contentDirsSubjectOKPDDDL = `
CREATE TABLE IF NOT EXISTS wb_content_dir_subject_okpd (
    subject_id BIGINT NOT NULL,
    okpd2      TEXT NOT NULL,
    loaded_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (subject_id, okpd2)
)`

const contentDirsSubjectOKPDSubjectIdxDDL = `
CREATE INDEX IF NOT EXISTS wb_content_dir_subject_okpd_subject_idx
    ON wb_content_dir_subject_okpd (subject_id)`

const contentDirsSubjectOKPDCodeIdxDDL = `
CREATE INDEX IF NOT EXISTS wb_content_dir_subject_okpd_okpd_idx
    ON wb_content_dir_subject_okpd (okpd2)`

// contentDirsSchemaStatements — DDL по ОДНОМУ statement на Exec (pgx не парсит
// многооператорные блоки с индексами надёжно).
var contentDirsSchemaStatements = []struct {
	name string
	sql  string
}{
	{"colors", contentDirsColorsDDL},
	{"kinds", contentDirsKindsDDL},
	{"countries", contentDirsCountriesDDL},
	{"seasons", contentDirsSeasonsDDL},
	{"vat", contentDirsVatDDL},
	{"tnved", contentDirsTNVEDDDL},
	{"okpd", contentDirsOKPDDDL},
	{"subject_tnved", contentDirsSubjectTNVEDDDL},
	{"subject_tnved_subject_idx", contentDirsSubjectTNVEDSubjectIdxDDL},
	{"subject_tnved_code_idx", contentDirsSubjectTNVEDCodeIdxDDL},
	{"subject_okpd", contentDirsSubjectOKPDDDL},
	{"subject_okpd_subject_idx", contentDirsSubjectOKPDSubjectIdxDDL},
	{"subject_okpd_code_idx", contentDirsSubjectOKPDCodeIdxDDL},
}

// initContentDirsSchema создаёт 9 таблиц справочников + 4 индекса в PostgreSQL.
func initContentDirsSchema(ctx context.Context, pool *pgxpool.Pool) error {
	for _, st := range contentDirsSchemaStatements {
		if _, err := pool.Exec(ctx, st.sql); err != nil {
			return fmt.Errorf("contentdirs schema (%s): %w", st.name, err)
		}
	}
	return nil
}

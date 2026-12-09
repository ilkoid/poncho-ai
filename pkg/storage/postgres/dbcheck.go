package postgres

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"
)

// VerifyDatabase проверяет, что пул подключён к ожидаемой базе.
//
// want — НАМЕРЕНИЕ вызывающего: база из config.yaml (yaml pg_database) или
// флага --pg-database, а НЕ резолвнутое значение V2StorageConfig.PgDatabase.
// GetDefaults/GetEffectiveDSN применяют env PGDATABASE последним и молча
// подменяют базу (пустое pg_database дефолтится в wb_data_prod), поэтому
// сравнивать надо фактическую current_database() с намерением. Вызывать
// СРАЗУ после подключения и ДО InitSchema (в т.ч. при --dry-run).
func VerifyDatabase(ctx context.Context, pool *pgxpool.Pool, want string) error {
	if want == "" {
		return nil
	}
	var got string
	if err := pool.QueryRow(ctx, `SELECT current_database()`).Scan(&got); err != nil {
		return fmt.Errorf("current_database: %w", err)
	}
	if got != want {
		return fmt.Errorf("подключено к базе %q, ожидается %q — проверьте env PGDATABASE (перекрывает pg_database/--pg-database)", got, want)
	}
	return nil
}

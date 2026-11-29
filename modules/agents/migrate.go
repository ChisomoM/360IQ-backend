package agents

// migrate.go (Q1): tables for runs and steps, and River's own schema.

import (
	"context"
	"fmt"

	"backend/models"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivermigrate"
	"gorm.io/gorm"
)

// Migrate creates agent_runs and agent_steps and runs River's migrations. db
// is the migration connection. dsn is the migration role's PostgreSQL URL for
// River's migrator; empty means the DSN db was opened with. Run it before
// db.GrantAppRole so the app role gets privileges on River's tables.
func Migrate(ctx context.Context, db *gorm.DB, dsn string) error {
	if err := db.AutoMigrate(&models.AgentRun{}, &models.AgentStep{}); err != nil {
		return fmt.Errorf("agents: migrate runs and steps: %w", err)
	}
	if dsn == "" {
		var err error
		if dsn, err = qDSNFromGorm(db); err != nil {
			return err
		}
	}
	pcfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return fmt.Errorf("agents: parse migration DSN: %w", err)
	}
	pcfg.MaxConns = 2
	pool, err := pgxpool.NewWithConfig(ctx, pcfg)
	if err != nil {
		return fmt.Errorf("agents: open migration pool: %w", err)
	}
	defer pool.Close()
	m, err := rivermigrate.New(riverpgxv5.New(pool), nil)
	if err != nil {
		return fmt.Errorf("agents: river migrator: %w", err)
	}
	if _, err := m.Migrate(ctx, rivermigrate.DirectionUp, nil); err != nil {
		return fmt.Errorf("agents: river migrations: %w", err)
	}
	return nil
}

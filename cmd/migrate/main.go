package main

import (
	"fmt"
	"log"

	"github.com/paper-format-checker/backend/internal/config"
	"github.com/paper-format-checker/backend/internal/database"
)

type migrateDeps struct {
	loadConfig       func(string) (*config.Config, error)
	initDatabase     func(*config.Config) error
	resetOrders      func() error
	performMigration func() error
}

func defaultMigrateDeps() migrateDeps {
	return migrateDeps{
		loadConfig:       config.LoadConfig,
		initDatabase:     database.InitDatabase,
		resetOrders:      database.ResetOrdersMemberLevel,
		performMigration: database.PerformMigration,
	}
}

func runMigrateCLI(configPath string, deps migrateDeps) error {
	cfg, err := deps.loadConfig(configPath)
	if err != nil {
		return fmt.Errorf("failed to load configuration: %w", err)
	}
	if err := deps.initDatabase(cfg); err != nil {
		return fmt.Errorf("failed to initialize database: %w", err)
	}
	if err := deps.resetOrders(); err != nil {
		return fmt.Errorf("failed to reset member_level_id: %w", err)
	}
	if err := deps.performMigration(); err != nil {
		return fmt.Errorf("failed to perform database migration: %w", err)
	}
	return nil
}

func main() {
	log.Println("Starting database migration...")
	if err := runMigrateCLI(".env", defaultMigrateDeps()); err != nil {
		log.Fatalf("%v", err)
	}
	log.Println("Database migration completed successfully!")
}

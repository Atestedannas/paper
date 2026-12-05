package main

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/paper-format-checker/backend/internal/config"
)

func TestRunMigrateCLIExecutesAllStepsInOrder(t *testing.T) {
	var calls []string
	expectedCfg := &config.Config{}

	err := runMigrateCLI(".env.test", migrateDeps{
		loadConfig: func(path string) (*config.Config, error) {
			calls = append(calls, "load:"+path)
			return expectedCfg, nil
		},
		initDatabase: func(cfg *config.Config) error {
			if cfg != expectedCfg {
				t.Fatalf("initDatabase received unexpected config pointer")
			}
			calls = append(calls, "initDB")
			return nil
		},
		resetOrders: func() error {
			calls = append(calls, "resetOrders")
			return nil
		},
		performMigration: func() error {
			calls = append(calls, "performMigration")
			return nil
		},
	})
	if err != nil {
		t.Fatalf("runMigrateCLI unexpected err: %v", err)
	}
	want := []string{"load:.env.test", "initDB", "resetOrders", "performMigration"}
	if !reflect.DeepEqual(calls, want) {
		t.Fatalf("call order = %v, want %v", calls, want)
	}
}

func TestRunMigrateCLIAbortsOnStepFailure(t *testing.T) {
	sentinel := errors.New("boom")
	cases := []struct {
		name     string
		deps     migrateDeps
		wantFrag string
	}{
		{
			name: "loadConfig fails",
			deps: migrateDeps{
				loadConfig: func(string) (*config.Config, error) { return nil, sentinel },
				initDatabase: func(*config.Config) error {
					t.Fatal("initDatabase must not run when loadConfig fails")
					return nil
				},
				resetOrders:      func() error { return nil },
				performMigration: func() error { return nil },
			},
			wantFrag: "failed to load configuration",
		},
		{
			name: "initDatabase fails",
			deps: migrateDeps{
				loadConfig:   func(string) (*config.Config, error) { return &config.Config{}, nil },
				initDatabase: func(*config.Config) error { return sentinel },
				resetOrders: func() error {
					t.Fatal("resetOrders must not run when initDatabase fails")
					return nil
				},
				performMigration: func() error { return nil },
			},
			wantFrag: "failed to initialize database",
		},
		{
			name: "resetOrders fails",
			deps: migrateDeps{
				loadConfig:   func(string) (*config.Config, error) { return &config.Config{}, nil },
				initDatabase: func(*config.Config) error { return nil },
				resetOrders:  func() error { return sentinel },
				performMigration: func() error {
					t.Fatal("performMigration must not run when resetOrders fails")
					return nil
				},
			},
			wantFrag: "failed to reset member_level_id",
		},
		{
			name: "performMigration fails",
			deps: migrateDeps{
				loadConfig:       func(string) (*config.Config, error) { return &config.Config{}, nil },
				initDatabase:     func(*config.Config) error { return nil },
				resetOrders:      func() error { return nil },
				performMigration: func() error { return sentinel },
			},
			wantFrag: "failed to perform database migration",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := runMigrateCLI(".env", tc.deps)
			if err == nil || !errors.Is(err, sentinel) || !strings.Contains(err.Error(), tc.wantFrag) {
				t.Fatalf("err = %v, want %q wrapping sentinel", err, tc.wantFrag)
			}
		})
	}
}

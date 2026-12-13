package storage

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/runkora/kora/backend/internal/platform/config"
)

func TestLoadPostgresConfig_RequiresConnectionSettings(t *testing.T) {
	tests := map[string]PostgresConfig{
		"host":     {Database: "kora", User: "kora"},
		"database": {Host: "db", User: "kora"},
		"user":     {Host: "db", Database: "kora"},
	}
	for missing, cfg := range tests {
		t.Run(missing, func(t *testing.T) {
			t.Setenv("DB_PASSWORD", "secret")
			if err := loadPostgresConfig(&cfg); err == nil {
				t.Errorf("missing %s: expected an error", missing)
			}
		})
	}
}

func TestLoadPostgresConfig_ReadsPasswordFromEnv(t *testing.T) {
	t.Setenv("DB_PASSWORD", "secret")
	cfg := PostgresConfig{Host: "db", Database: "kora", User: "kora"}
	if err := loadPostgresConfig(&cfg); err != nil || cfg.Password != "secret" {
		t.Fatalf("loadPostgresConfig() = %v, password %q", err, cfg.Password)
	}
	t.Setenv("DB_PASSWORD", "")
	if err := loadPostgresConfig(&cfg); err == nil {
		t.Error("an empty DB_PASSWORD must fail")
	}
}

func TestLoadRedisConfig(t *testing.T) {
	t.Setenv("REDIS_PASSWORD", "secret")
	if err := loadRedisConfig(&RedisConfig{}); err == nil {
		t.Error("a missing redis.host must fail")
	}
	cfg := RedisConfig{Host: "redis"}
	if err := loadRedisConfig(&cfg); err != nil || cfg.Password != "secret" {
		t.Fatalf("loadRedisConfig() = %v, password %q", err, cfg.Password)
	}
}

func TestLocalConfig_PointsAtComposeServices(t *testing.T) {
	t.Setenv("APP_ENV", "local")
	t.Setenv("DB_PASSWORD", "secret")
	t.Setenv("REDIS_PASSWORD", "secret")
	cfg, err := LoadStorageConfig()
	if err != nil {
		t.Fatalf("LoadStorageConfig() error: %v", err)
	}
	if cfg.Postgres.Host != "localhost" || cfg.Redis.Host != "localhost" || cfg.Postgres.SSLMode != "disable" {
		t.Errorf("local storage config = %+v", cfg)
	}
}

func productionPoolConfig(t *testing.T) *pgxpool.Config {
	t.Helper()
	cfg, err := config.Load[StorageConfig]("internal/platform/storage", "production")
	if err != nil {
		t.Fatal(err)
	}
	db := cfg.Postgres
	db.Host, db.User, db.Database = "localhost", "test", "test"
	pool, err := db.BuildPoolConfig()
	if err != nil {
		t.Fatal(err)
	}
	return pool
}

func TestProductionPostgresPoolDefaults(t *testing.T) {
	pool := productionPoolConfig(t)
	if pool.MinConns != 1 || pool.MaxConns != 25 || pool.MaxConnIdleTime != 30*time.Minute {
		t.Fatalf("production pool min=%d max=%d idle=%v, want 1, 25, 30m", pool.MinConns, pool.MaxConns, pool.MaxConnIdleTime)
	}
}

func TestPostgres_ProductionPoolGrowsAndReconnects(t *testing.T) {
	dsn := os.Getenv("KORA_TEST_DB_URL")
	if dsn == "" {
		t.Skip("set KORA_TEST_DB_URL to run storage Postgres tests")
	}
	target, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	cfg := productionPoolConfig(t)
	cfg.ConnConfig = target.ConnConfig
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	// Wait for the warm connection before the first request races pool startup.
	for pool.Stat().IdleConns() == 0 {
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(10 * time.Millisecond):
		}
	}
	if got := pool.Stat().TotalConns(); got != 1 {
		t.Fatalf("warm connections = %d, want 1", got)
	}
	// A session owner must not prevent a second request from using the pool.
	held, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	err = pool.Ping(ctx)
	held.Release()
	if err != nil {
		t.Fatal(err)
	}
	pool.Reset()
	if err := pool.Ping(ctx); err != nil {
		t.Fatalf("ping after reset: %v", err)
	}
}

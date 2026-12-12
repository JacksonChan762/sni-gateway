package db

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"os"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"sni-gateway/internal/accesscontrol"
	"sni-gateway/internal/models"
)

var DB *gorm.DB

type PoolConfig struct {
	Open, Idle                    int
	IdleTime, Lifetime, Statement time.Duration
}

func LoadPoolConfig() (PoolConfig, error) {
	c := PoolConfig{16, 4, 5 * time.Minute, time.Hour, 60 * time.Second}
	for name, target := range map[string]*int{"DB_MAX_OPEN_CONNS": &c.Open, "DB_MAX_IDLE_CONNS": &c.Idle} {
		if raw := os.Getenv(name); raw != "" {
			value, err := strconv.Atoi(raw)
			if err != nil || value < 0 {
				return c, fmt.Errorf("invalid %s", name)
			}
			*target = value
		}
	}
	if c.Open < 1 {
		return c, fmt.Errorf("DB_MAX_OPEN_CONNS must be positive")
	}
	if c.Idle > c.Open {
		c.Idle = c.Open
	}
	for name, target := range map[string]*time.Duration{"DB_CONN_MAX_IDLE_TIME": &c.IdleTime, "DB_CONN_MAX_LIFETIME": &c.Lifetime, "DB_STATEMENT_TIMEOUT": &c.Statement} {
		if raw := os.Getenv(name); raw != "" {
			value, err := time.ParseDuration(raw)
			if err != nil || value < time.Millisecond {
				return c, fmt.Errorf("invalid %s", name)
			}
			*target = value
		}
	}
	if c.Statement.Milliseconds() > 2147483647 {
		return c, fmt.Errorf("DB_STATEMENT_TIMEOUT is too large")
	}
	return c, nil
}

func (c PoolConfig) open(dsn string, maintenance bool) (*sql.DB, error) {
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("invalid PostgreSQL configuration")
	}
	if !maintenance {
		if _, set := cfg.RuntimeParams["statement_timeout"]; !set || os.Getenv("DB_STATEMENT_TIMEOUT") != "" {
			cfg.RuntimeParams["statement_timeout"] = strconv.FormatInt(c.Statement.Milliseconds(), 10)
		}
	} else {
		c.Open = 1
	}
	pool := stdlib.OpenDB(*cfg)
	pool.SetMaxOpenConns(c.Open)
	pool.SetMaxIdleConns(c.Idle)
	pool.SetConnMaxIdleTime(c.IdleTime)
	pool.SetConnMaxLifetime(c.Lifetime)
	return pool, nil
}

func connect(pool *sql.DB) (*gorm.DB, error) {
	return gorm.Open(postgres.New(postgres.Config{Conn: pool}), &gorm.Config{
		Logger: logger.New(log.Default(), logger.Config{LogLevel: logger.Warn, ParameterizedQueries: true}),
	})
}

func Init(dsn string) error {
	c, err := LoadPoolConfig()
	if err != nil {
		return err
	}
	pool, err := c.open(dsn, true)
	if err != nil {
		return err
	}
	defer pool.Close()
	migrator, err := connect(pool)
	if err != nil {
		return err
	}
	log.Println("Database connected. Running migrations...")
	if err := migrator.AutoMigrate(&models.Exit{}, &models.RuleFolder{}, &models.Rule{}, &models.Subscription{}, &models.PublishHistory{}, &models.ExitRuntimeEvent{}, &accesscontrol.PolicyRecord{}); err != nil {
		return err
	}
	pool, err = c.open(dsn, false)
	if err != nil {
		return err
	}
	database, err := connect(pool)
	if err != nil {
		pool.Close()
		return err
	}
	DB = database
	log.Println("Migrations complete.")
	return nil
}

// A concurrent index build can legitimately take longer than API queries.
func IndexInBackground(ctx context.Context, dsn string) error {
	c, err := LoadPoolConfig()
	if err != nil {
		return err
	}
	pool, err := c.open(dsn, true)
	if err != nil {
		return err
	}
	defer pool.Close()
	database, err := connect(pool)
	if err != nil {
		return err
	}
	return EnsureRuleIndexes(ctx, database)
}

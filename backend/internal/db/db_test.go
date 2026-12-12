package db

import (
	"os"
	"testing"
)

func TestPoolOptions(t *testing.T) {
	t.Setenv("DB_MAX_OPEN_CONNS", "2")
	t.Setenv("DB_MAX_IDLE_CONNS", "4")
	t.Setenv("DB_STATEMENT_TIMEOUT", "3s")
	opts, err := LoadPoolConfig()
	if err != nil || opts.Idle != 2 {
		t.Fatal(opts, err)
	}
	t.Setenv("DB_STATEMENT_TIMEOUT", "bad")
	if _, err := LoadPoolConfig(); err == nil {
		t.Fatal("accepted invalid timeout")
	}
	dsn := os.Getenv("SNI_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires disposable PostgreSQL")
	}
	pool, err := opts.open(dsn, false)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	var ms int
	if err := pool.QueryRow("SELECT setting::int FROM pg_settings WHERE name='statement_timeout'").Scan(&ms); err != nil || ms != 3000 || pool.Stats().MaxOpenConnections != 2 {
		t.Fatal(err, ms)
	}
}

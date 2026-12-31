// Package testdb connects store tests to a real MySQL. Each test gets its own
// throwaway database (kanta_test_<random>), so tests can run in parallel and
// never touch dev data. Tests skip when KANTA_TEST_MYSQL_DSN is unset or
// MySQL doesn't answer.
//
// KANTA_TEST_MYSQL_DSN names no database, e.g.
// kanta:kanta@tcp(127.0.0.1:3306)/?charset=utf8mb4&parseTime=True&loc=UTC
// and its user needs privileges on `kanta\_test%`.* (see deploy/mysql-init).
package testdb

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"os"
	"testing"
	"time"

	mysqldriver "github.com/go-sql-driver/mysql"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Open returns a connection to a new, empty test database.
func Open(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("KANTA_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("KANTA_TEST_MYSQL_DSN is not set")
	}
	cfg, err := mysqldriver.ParseDSN(dsn)
	if err != nil {
		t.Fatalf("KANTA_TEST_MYSQL_DSN: %v", err)
	}
	cfg.DBName = ""

	admin, err := gorm.Open(mysql.Open(cfg.FormatDSN()), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Skipf("MySQL unreachable: %v", err)
	}
	adminSQL, _ := admin.DB()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := adminSQL.PingContext(ctx); err != nil {
		t.Skipf("MySQL unreachable: %v", err)
	}

	b := make([]byte, 6)
	_, _ = rand.Read(b)
	name := "kanta_test_" + hex.EncodeToString(b)
	if err := admin.Exec("CREATE DATABASE `" + name + "` CHARACTER SET utf8mb4").Error; err != nil {
		t.Fatalf("creating test database: %v", err)
	}

	cfg.DBName = name
	db, err := gorm.Open(mysql.Open(cfg.FormatDSN()), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
		_ = admin.Exec("DROP DATABASE `" + name + "`").Error
		_ = adminSQL.Close()
	})
	return db
}

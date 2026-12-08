package store

import (
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

func TestPoolConfigForSupabasePoolers(t *testing.T) {
	session, err := poolConfig("postgres://u:p@aws-0-eu.pooler.supabase.com:5432/postgres")
	if err != nil {
		t.Fatal(err)
	}
	if session.ConnConfig.DefaultQueryExecMode == pgx.QueryExecModeSimpleProtocol {
		t.Error("the session pooler supports prepared statements; the simple protocol is not needed")
	}
	if session.MaxConns != 5 {
		t.Errorf("MaxConns = %d, want a small pool of 5", session.MaxConns)
	}

	tx, err := poolConfig("postgres://u:p@aws-0-eu.pooler.supabase.com:6543/postgres")
	if err != nil {
		t.Fatal(err)
	}
	if tx.ConnConfig.DefaultQueryExecMode != pgx.QueryExecModeSimpleProtocol {
		t.Error("the transaction pooler (6543) does not support prepared statements: the simple protocol is required")
	}

	own, _ := poolConfig("postgres://u:p@localhost:5433/db?pool_max_conns=12")
	if own.MaxConns != 12 {
		t.Errorf("a pool size in the URL must win, got %d", own.MaxConns)
	}
}

func TestBadDatabaseURLErrorDoesNotRevealThePassword(t *testing.T) {
	_, err := poolConfig("postgres://user:S3CRETPASS@host:notaport/db")
	if err == nil {
		t.Fatal("expected an error")
	}
	if strings.Contains(err.Error(), "S3CRETPASS") {
		t.Errorf("error reveals the password: %v", err)
	}
}

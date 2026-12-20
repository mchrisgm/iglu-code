package store

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"
)

func TestDBUsesTheContextTransaction(t *testing.T) {
	pool := openTestPool(t)
	ctx := context.Background()
	db := Route(pool)
	if _, err := db.Exec(ctx, "CREATE TABLE routed (n int)"); err != nil {
		t.Fatal(err)
	}
	count := func(ctx context.Context) (n int) {
		t.Helper()
		if err := db.QueryRow(ctx, "SELECT count(*) FROM routed").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	inTx := WithTx(ctx, tx)
	if InTx(ctx) || !InTx(inTx) {
		t.Fatal("InTx does not tell the two contexts apart")
	}
	if _, err := db.Exec(inTx, "INSERT INTO routed VALUES (1)"); err != nil {
		t.Fatal(err)
	}
	// A service's own transaction becomes a savepoint: rolling it back undoes
	// only its part, committing it commits nothing outside the transaction.
	err = pgx.BeginFunc(inTx, db, func(inner pgx.Tx) error {
		_, err := inner.Exec(inTx, "INSERT INTO routed VALUES (2)")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	inner, err := db.Begin(inTx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := inner.Exec(inTx, "INSERT INTO routed VALUES (3)"); err != nil {
		t.Fatal(err)
	}
	if err := inner.Rollback(inTx); err != nil {
		t.Fatal(err)
	}
	if got := count(inTx); got != 2 {
		t.Errorf("inside the transaction: %d rows, want 2", got)
	}
	if got := count(ctx); got != 0 {
		t.Errorf("outside the open transaction: %d rows, want 0", got)
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if got := count(ctx); got != 0 {
		t.Errorf("after rollback: %d rows, want 0", got)
	}
}

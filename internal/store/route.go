package store

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// DB is the pool, except under a context made by WithTx: there every call
// goes to that transaction, and Begin opens a savepoint in it. A service
// that keeps a DB in place of the pool can so be run inside a caller's
// transaction, which change approval (spec §13.1) uses to try a change and
// roll it back, and to apply an approved one in one piece.
type DB struct{ pool *pgxpool.Pool }

// Route returns a DB on pool.
func Route(pool *pgxpool.Pool) *DB { return &DB{pool: pool} }

type txKey struct{}

// WithTx returns a context under which every DB uses tx.
func WithTx(ctx context.Context, tx pgx.Tx) context.Context {
	return context.WithValue(ctx, txKey{}, tx)
}

// Apart returns ctx without the transaction WithTx gave it, for what has to
// stay even when that transaction is undone.
func Apart(ctx context.Context) context.Context { return context.WithValue(ctx, txKey{}, nil) }

// InTx reports whether ctx carries a transaction from WithTx. State kept
// outside the database must not follow a change made under one: it may yet
// be rolled back.
func InTx(ctx context.Context) bool {
	_, ok := ctx.Value(txKey{}).(pgx.Tx)
	return ok
}

func (d *DB) on(ctx context.Context) DBTX {
	if tx, ok := ctx.Value(txKey{}).(pgx.Tx); ok {
		return tx
	}
	return d.pool
}

// Exec implements DBTX.
func (d *DB) Exec(ctx context.Context, sql string, args ...interface{}) (pgconn.CommandTag, error) {
	return d.on(ctx).Exec(ctx, sql, args...)
}

// Query implements DBTX.
func (d *DB) Query(ctx context.Context, sql string, args ...interface{}) (pgx.Rows, error) {
	return d.on(ctx).Query(ctx, sql, args...)
}

// QueryRow implements DBTX.
func (d *DB) QueryRow(ctx context.Context, sql string, args ...interface{}) pgx.Row {
	return d.on(ctx).QueryRow(ctx, sql, args...)
}

// Begin starts a transaction on the pool, or a savepoint in the context's
// transaction.
func (d *DB) Begin(ctx context.Context) (pgx.Tx, error) {
	if tx, ok := ctx.Value(txKey{}).(pgx.Tx); ok {
		return tx.Begin(ctx)
	}
	return d.pool.Begin(ctx)
}

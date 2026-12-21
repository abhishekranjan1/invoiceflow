package db

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// fakeTx records how it ended; the embedded nil interface covers methods no test calls.
type fakeTx struct {
	pgx.Tx
	committed, rolledBack bool
	commitErr             error
}

func (f *fakeTx) Commit(context.Context) error   { f.committed = true; return f.commitErr }
func (f *fakeTx) Rollback(context.Context) error { f.rolledBack = true; return nil }
func (f *fakeTx) Exec(context.Context, string, ...any) (pgconn.CommandTag, error) {
	return pgconn.CommandTag{}, nil
}

type fakeBeginner struct {
	tx    *fakeTx
	begun int
	err   error
}

func (b *fakeBeginner) Begin(context.Context) (pgx.Tx, error) {
	b.begun++
	if b.err != nil {
		return nil, b.err
	}
	return b.tx, nil
}

func TestWithTxCommits(t *testing.T) {
	b := &fakeBeginner{tx: &fakeTx{}}
	err := NewTxManager(b).WithTx(context.Background(), func(ctx context.Context) error {
		tx, ok := TxFromContext(ctx)
		if !ok || tx != pgx.Tx(b.tx) {
			t.Fatal("transaction not in context")
		}
		return nil
	})
	if err != nil || !b.tx.committed || b.tx.rolledBack {
		t.Fatalf("err=%v committed=%v rolledBack=%v", err, b.tx.committed, b.tx.rolledBack)
	}
}

func TestWithTxRollsBackOnError(t *testing.T) {
	b := &fakeBeginner{tx: &fakeTx{}}
	boom := errors.New("boom")
	err := NewTxManager(b).WithTx(context.Background(), func(context.Context) error { return boom })
	if !errors.Is(err, boom) || b.tx.committed || !b.tx.rolledBack {
		t.Fatalf("err=%v committed=%v rolledBack=%v", err, b.tx.committed, b.tx.rolledBack)
	}
}

func TestWithTxRollsBackOnPanic(t *testing.T) {
	b := &fakeBeginner{tx: &fakeTx{}}
	defer func() {
		if recover() == nil {
			t.Fatal("panic was swallowed")
		}
		if b.tx.committed || !b.tx.rolledBack {
			t.Fatalf("committed=%v rolledBack=%v", b.tx.committed, b.tx.rolledBack)
		}
	}()
	_ = NewTxManager(b).WithTx(context.Background(), func(context.Context) error { panic("x") })
}

func TestWithTxCommitAndBeginErrors(t *testing.T) {
	boom := errors.New("boom")
	b := &fakeBeginner{tx: &fakeTx{commitErr: boom}}
	if err := NewTxManager(b).WithTx(context.Background(), func(context.Context) error { return nil }); !errors.Is(err, boom) {
		t.Fatalf("commit error lost: %v", err)
	}
	b = &fakeBeginner{err: boom}
	called := false
	err := NewTxManager(b).WithTx(context.Background(), func(context.Context) error { called = true; return nil })
	if !errors.Is(err, boom) || called {
		t.Fatalf("err=%v called=%v", err, called)
	}
}

func TestNestedWithTxJoinsOuter(t *testing.T) {
	b := &fakeBeginner{tx: &fakeTx{}}
	m := NewTxManager(b)
	err := m.WithTx(context.Background(), func(ctx context.Context) error {
		return m.WithTx(ctx, func(context.Context) error { return nil })
	})
	if err != nil || b.begun != 1 || !b.tx.committed {
		t.Fatalf("err=%v begun=%d committed=%v", err, b.begun, b.tx.committed)
	}
}

type marker struct{ Querier }

func TestQuerierFromContext(t *testing.T) {
	pool := &marker{}
	if QuerierFromContext(context.Background(), pool) != Querier(pool) {
		t.Fatal("no tx: want fallback")
	}
	tx := &fakeTx{}
	ctx := ContextWithTx(context.Background(), tx)
	if QuerierFromContext(ctx, pool) != Querier(tx) {
		t.Fatal("tx in context: want the tx")
	}
}

func TestPoolConfig(t *testing.T) {
	pc, err := poolConfig(Config{URL: "postgres://u:p@localhost:5432/d", MaxConns: 7, MinConns: 2})
	if err != nil {
		t.Fatal(err)
	}
	if pc.MaxConns != 7 || pc.MinConns != 2 || pc.ConnConfig.ConnectTimeout.Seconds() != 5 {
		t.Fatalf("max=%d min=%d timeout=%v", pc.MaxConns, pc.MinConns, pc.ConnConfig.ConnectTimeout)
	}
	pc, _ = poolConfig(Config{URL: "postgres://u:p@localhost/d"})
	if pc.MaxConns != DefaultMaxConns || DefaultMaxConns != 10 {
		t.Fatalf("default max = %d", pc.MaxConns)
	}
	_, err = poolConfig(Config{URL: "postgres://u:s3cret@bad host/d"})
	if err == nil || strings.Contains(err.Error(), "s3cret") {
		t.Fatalf("want an error that hides the password, got %v", err)
	}
}

type fakePing struct{ err error }

func (f fakePing) Ping(context.Context) error { return f.err }

func TestPinger(t *testing.T) {
	if p := NewPinger(fakePing{}); p.Name() != "database" || p.Check(context.Background()) != nil {
		t.Fatal("healthy pool should pass")
	}
	if NewPinger(fakePing{errors.New("down")}).Check(context.Background()) == nil {
		t.Fatal("down pool should fail")
	}
}

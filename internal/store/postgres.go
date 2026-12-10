package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/estateangela/geo-velocity-guard/internal/rule"
	"github.com/estateangela/geo-velocity-guard/migrations"
)

// Postgres is the production Store.
type Postgres struct{ pool *pgxpool.Pool }

func NewPostgres(ctx context.Context, dsn string) (*Postgres, error) {
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return nil, err
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	return &Postgres{pool: pool}, nil
}

func (p *Postgres) Migrate(ctx context.Context) error {
	_, err := p.pool.Exec(ctx, migrations.Init)
	return err
}

func (p *Postgres) Close() { p.pool.Close() }

func (p *Postgres) Ping(ctx context.Context) error { return p.pool.Ping(ctx) }

func (p *Postgres) InTx(ctx context.Context, fn func(Tx) error) error {
	return pgx.BeginFunc(ctx, p.pool, func(tx pgx.Tx) error { return fn(pgTx{tx}) })
}

func (p *Postgres) Status(ctx context.Context, userID string) (UserStatus, error) {
	var u UserStatus
	err := p.pool.QueryRow(ctx,
		`SELECT user_id, list, updated_at, released_at FROM user_status WHERE user_id = $1`, userID).
		Scan(&u.UserID, &u.List, &u.UpdatedAt, &u.ReleasedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return u, ErrNotFound
	}
	return u, err
}

func (p *Postgres) Logs(ctx context.Context, userID string, limit int) ([]StatusLog, error) {
	rows, err := p.pool.Query(ctx, `
		SELECT user_id, from_list, to_list, operator, memo, created_at
		FROM status_logs WHERE user_id = $1 ORDER BY created_at DESC, id DESC LIMIT $2`, userID, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (StatusLog, error) {
		var l StatusLog
		err := r.Scan(&l.UserID, &l.From, &l.To, &l.Operator, &l.Memo, &l.At)
		return l, err
	})
}

type pgTx struct{ tx pgx.Tx }

func (t pgTx) LockUser(ctx context.Context, userID string, now time.Time) (UserStatus, error) {
	// Create-if-missing first so there is always a row to lock; otherwise two
	// first-time requests would both see "no row" and race.
	if _, err := t.tx.Exec(ctx,
		`INSERT INTO user_status (user_id, updated_at) VALUES ($1, $2) ON CONFLICT DO NOTHING`, userID, now); err != nil {
		return UserStatus{}, err
	}
	var u UserStatus
	err := t.tx.QueryRow(ctx,
		`SELECT user_id, list, updated_at, released_at FROM user_status WHERE user_id = $1 FOR UPDATE`, userID).
		Scan(&u.UserID, &u.List, &u.UpdatedAt, &u.ReleasedAt)
	return u, err
}

func (t pgTx) ActivitiesSince(ctx context.Context, userID string, since time.Time) ([]rule.Activity, error) {
	rows, err := t.tx.Query(ctx,
		`SELECT country, created_at FROM activities WHERE user_id = $1 AND created_at >= $2 ORDER BY created_at`,
		userID, since)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (rule.Activity, error) {
		var a rule.Activity
		err := r.Scan(&a.Country, &a.At)
		return a, err
	})
}

func (t pgTx) InsertActivity(ctx context.Context, a Activity) error {
	_, err := t.tx.Exec(ctx,
		`INSERT INTO activities (user_id, kind, ip, country, created_at) VALUES ($1, $2, $3, $4, $5)`,
		a.UserID, a.Kind, a.IP, a.Country, a.At)
	return err
}

func (t pgTx) SetList(ctx context.Context, userID string, to List, operator, memo string, at time.Time) error {
	var from List
	if err := t.tx.QueryRow(ctx, `SELECT list FROM user_status WHERE user_id = $1`, userID).Scan(&from); err != nil {
		return err
	}
	var released any
	if to == Normal && operator != SystemOperator {
		released = at
	}
	if _, err := t.tx.Exec(ctx, `
		UPDATE user_status SET list = $2, updated_at = $3, released_at = COALESCE($4, released_at)
		WHERE user_id = $1`, userID, to, at, released); err != nil {
		return err
	}
	_, err := t.tx.Exec(ctx, `
		INSERT INTO status_logs (user_id, from_list, to_list, operator, memo, created_at)
		VALUES ($1, $2, $3, $4, $5, $6)`, userID, from, to, operator, memo, at)
	return err
}

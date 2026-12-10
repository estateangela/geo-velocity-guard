// Package store defines persistence for activities and user list status.
package store

import (
	"context"
	"errors"
	"net/netip"
	"time"

	"github.com/estateangela/geo-velocity-guard/internal/rule"
)

// List is a user's risk list.
type List string

const (
	Normal List = "NORMAL"
	Gray   List = "GRAY"
	Black  List = "BLACK"
)

// SystemOperator marks changes made by the rule engine. Releases by the
// system do not reset the rule window; releases by humans do.
const SystemOperator = "system"

// ErrNotFound is returned for unknown users.
var ErrNotFound = errors.New("not found")

type Activity struct {
	UserID  string
	Kind    string
	IP      netip.Addr
	Country string
	At      time.Time
}

type UserStatus struct {
	UserID     string     `json:"user_id"`
	List       List       `json:"list"`
	UpdatedAt  time.Time  `json:"updated_at"`
	ReleasedAt *time.Time `json:"released_at,omitempty"`
}

type StatusLog struct {
	UserID   string    `json:"user_id"`
	From     List      `json:"from"`
	To       List      `json:"to"`
	Operator string    `json:"operator"`
	Memo     string    `json:"memo"`
	At       time.Time `json:"at"`
}

// Tx is the set of operations that run under the per-user lock.
type Tx interface {
	// LockUser locks (creating if needed) the user's status row until the
	// transaction ends. Concurrent evaluations for one user serialize here.
	LockUser(ctx context.Context, userID string, now time.Time) (UserStatus, error)
	ActivitiesSince(ctx context.Context, userID string, since time.Time) ([]rule.Activity, error)
	InsertActivity(ctx context.Context, a Activity) error
	SetList(ctx context.Context, userID string, to List, operator, memo string, at time.Time) error
}

type Store interface {
	InTx(ctx context.Context, fn func(Tx) error) error
	Status(ctx context.Context, userID string) (UserStatus, error)
	Logs(ctx context.Context, userID string, limit int) ([]StatusLog, error)
	Ping(ctx context.Context) error
}

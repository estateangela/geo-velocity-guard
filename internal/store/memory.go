package store

import (
	"context"
	"sort"
	"sync"
	"time"

	"github.com/estateangela/geo-velocity-guard/internal/rule"
)

// Memory is an in-process Store for unit tests and local demos. A single
// mutex stands in for the per-user row lock.
type Memory struct {
	mu         sync.Mutex
	users      map[string]*UserStatus
	activities []Activity
	logs       []StatusLog
}

func NewMemory() *Memory { return &Memory{users: map[string]*UserStatus{}} }

func (m *Memory) InTx(_ context.Context, fn func(Tx) error) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	// Snapshot for rollback.
	users := map[string]UserStatus{}
	for k, v := range m.users {
		users[k] = *v
	}
	nAct, nLog := len(m.activities), len(m.logs)
	if err := fn(memTx{m}); err != nil {
		m.users = map[string]*UserStatus{}
		for k, v := range users {
			v := v
			m.users[k] = &v
		}
		m.activities, m.logs = m.activities[:nAct], m.logs[:nLog]
		return err
	}
	return nil
}

func (m *Memory) Status(_ context.Context, userID string) (UserStatus, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	u, ok := m.users[userID]
	if !ok {
		return UserStatus{}, ErrNotFound
	}
	return *u, nil
}

func (m *Memory) Logs(_ context.Context, userID string, limit int) ([]StatusLog, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []StatusLog
	for i := len(m.logs) - 1; i >= 0 && len(out) < limit; i-- {
		if m.logs[i].UserID == userID {
			out = append(out, m.logs[i])
		}
	}
	return out, nil
}

func (m *Memory) Ping(context.Context) error { return nil }

type memTx struct{ m *Memory }

func (t memTx) LockUser(_ context.Context, userID string, now time.Time) (UserStatus, error) {
	u, ok := t.m.users[userID]
	if !ok {
		u = &UserStatus{UserID: userID, List: Normal, UpdatedAt: now}
		t.m.users[userID] = u
	}
	return *u, nil
}

func (t memTx) ActivitiesSince(_ context.Context, userID string, since time.Time) ([]rule.Activity, error) {
	var out []rule.Activity
	for _, a := range t.m.activities {
		if a.UserID == userID && !a.At.Before(since) {
			out = append(out, rule.Activity{Country: a.Country, At: a.At})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].At.Before(out[j].At) })
	return out, nil
}

func (t memTx) InsertActivity(_ context.Context, a Activity) error {
	t.m.activities = append(t.m.activities, a)
	return nil
}

func (t memTx) SetList(_ context.Context, userID string, to List, operator, memo string, at time.Time) error {
	u := t.m.users[userID]
	t.m.logs = append(t.m.logs, StatusLog{UserID: userID, From: u.List, To: to, Operator: operator, Memo: memo, At: at})
	u.List, u.UpdatedAt = to, at
	if to == Normal && operator != SystemOperator {
		at := at
		u.ReleasedAt = &at
	}
	return nil
}

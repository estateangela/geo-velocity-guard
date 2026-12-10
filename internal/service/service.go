// Package service wires the rule, geo lookup and store together.
package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"time"

	"github.com/estateangela/geo-velocity-guard/internal/geo"
	"github.com/estateangela/geo-velocity-guard/internal/metrics"
	"github.com/estateangela/geo-velocity-guard/internal/rule"
	"github.com/estateangela/geo-velocity-guard/internal/store"
)

// Kinds of activity that count toward the rule. Scheduled/system actions
// (e.g. recurring buys) must not be reported here.
var Kinds = map[string]bool{"LOGIN": true, "BUY": true, "SELL": true, "WITHDRAW": true}

const Memo = "multiple countries within a short window"

const (
	MetricActivities   = "gvg_activities_total"
	MetricGraylisted   = "gvg_graylisted_total"
	MetricGeoFailures  = "gvg_geo_lookup_failures_total"
	MetricRuleFailures = "gvg_rule_failures_total"
)

var ErrBadKind = errors.New("unknown activity kind")

type Service struct {
	Store   store.Store
	Geo     geo.Resolver
	Rule    rule.Config
	Metrics *metrics.Registry
	Log     *slog.Logger
	Now     func() time.Time
}

func New(s store.Store, g geo.Resolver, r rule.Config, m *metrics.Registry, l *slog.Logger) *Service {
	m.Describe(MetricActivities, "Activities recorded.")
	m.Describe(MetricGraylisted, "Users moved to the gray list by the rule.")
	m.Describe(MetricGeoFailures, "Geo lookups that errored; the activity is recorded without a country.")
	m.Describe(MetricRuleFailures, "Rule evaluations that failed; the user action is not blocked.")
	return &Service{Store: s, Geo: g, Rule: r, Metrics: m, Log: l, Now: func() time.Time { return time.Now().UTC() }}
}

type Result struct {
	IP          string     `json:"ip"`
	Country     string     `json:"country"`
	Countries   []string   `json:"countries_in_window"`
	WindowStart time.Time  `json:"window_start"`
	List        store.List `json:"list"`
	Graylisted  bool       `json:"graylisted_now"`
}

// Record stores an activity and applies the rule atomically per user.
func (s *Service) Record(ctx context.Context, userID, kind string, ip netip.Addr) (Result, error) {
	if !Kinds[kind] {
		return Result{}, fmt.Errorf("%w: %q", ErrBadKind, kind)
	}
	now := s.Now()
	country, err := s.Geo.Country(ctx, ip)
	if err != nil {
		// Fail open but loudly: the action proceeds, the outage is counted
		// and logged so it can alert instead of silently weakening the rule.
		s.Metrics.Inc(MetricGeoFailures)
		s.Log.Warn("geo lookup failed", "user_id", userID, "err", err)
		country = ""
	}

	var res Result
	err = s.Store.InTx(ctx, func(tx store.Tx) error {
		u, err := tx.LockUser(ctx, userID, now)
		if err != nil {
			return err
		}
		start := s.Rule.WindowStart(now, u.ReleasedAt)
		hist, err := tx.ActivitiesSince(ctx, userID, start)
		if err != nil {
			return err
		}
		d := s.Rule.Evaluate(rule.Input{Now: now, Current: country, History: hist, LastRelease: u.ReleasedAt})
		if err := tx.InsertActivity(ctx, store.Activity{UserID: userID, Kind: kind, IP: ip, Country: country, At: now}); err != nil {
			return err
		}
		res = Result{IP: ip.String(), Country: country, Countries: d.Countries, WindowStart: d.WindowStart, List: u.List}
		if d.Trigger && u.List == store.Normal {
			if err := tx.SetList(ctx, userID, store.Gray, store.SystemOperator, Memo, now); err != nil {
				return err
			}
			res.List, res.Graylisted = store.Gray, true
		}
		return nil
	})
	if err != nil {
		s.Metrics.Inc(MetricRuleFailures)
		return Result{}, err
	}
	s.Metrics.Inc(MetricActivities)
	if res.Graylisted {
		s.Metrics.Inc(MetricGraylisted)
		s.Log.Info("user graylisted", "user_id", userID, "countries", res.Countries)
	}
	return res, nil
}

// SetList is the operator action (e.g. release back to NORMAL).
func (s *Service) SetList(ctx context.Context, userID string, to store.List, operator, memo string) error {
	if operator == "" || operator == store.SystemOperator {
		return errors.New("operator is required and cannot be \"system\"")
	}
	switch to {
	case store.Normal, store.Gray, store.Black:
	default:
		return fmt.Errorf("unknown list %q", to)
	}
	now := s.Now()
	return s.Store.InTx(ctx, func(tx store.Tx) error {
		u, err := tx.LockUser(ctx, userID, now)
		if err != nil {
			return err
		}
		if u.List == to {
			return nil
		}
		return tx.SetList(ctx, userID, to, operator, memo, now)
	})
}

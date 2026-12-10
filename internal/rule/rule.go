// Package rule implements the geo-velocity decision as a pure function so the
// boundary conditions can be tested without a database or a clock.
package rule

import "time"

// Config controls the rule.
type Config struct {
	Window    time.Duration // look-back window, e.g. 12h
	Threshold int           // distinct countries that trigger, e.g. 3
}

// Default is 3 distinct countries within 12 hours.
var Default = Config{Window: 12 * time.Hour, Threshold: 3}

// Activity is one recorded action. Country "" means unknown and is ignored.
type Activity struct {
	Country string
	At      time.Time
}

// Input is everything the rule needs to decide.
type Input struct {
	Now         time.Time
	Current     string     // country of the action being evaluated
	History     []Activity // prior activities, any order
	LastRelease *time.Time // when an operator last removed the user from the list
}

// Decision is the result of an evaluation.
type Decision struct {
	Trigger     bool
	Countries   []string  // distinct countries counted, in first-seen order
	WindowStart time.Time // effective start of the window
}

// WindowStart is Now-Window, moved forward to the last manual release so a
// user cleared by an operator is not re-listed for the same activity.
func (c Config) WindowStart(now time.Time, lastRelease *time.Time) time.Time {
	start := now.Add(-c.Window)
	if lastRelease != nil && lastRelease.After(start) {
		start = *lastRelease
	}
	return start
}

// Evaluate applies the rule. Activities exactly at WindowStart are counted.
func (c Config) Evaluate(in Input) Decision {
	start := c.WindowStart(in.Now, in.LastRelease)
	seen := map[string]bool{}
	countries := []string{}
	add := func(cc string) {
		if cc != "" && !seen[cc] {
			seen[cc] = true
			countries = append(countries, cc)
		}
	}
	for _, a := range in.History {
		if !a.At.Before(start) && !a.At.After(in.Now) {
			add(a.Country)
		}
	}
	add(in.Current)
	return Decision{
		Trigger:     len(countries) >= c.Threshold,
		Countries:   countries,
		WindowStart: start,
	}
}

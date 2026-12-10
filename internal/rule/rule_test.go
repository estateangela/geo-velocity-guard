package rule

import (
	"testing"
	"time"
)

var now = time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)

func ago(d time.Duration) time.Time { return now.Add(-d) }

func TestEvaluate(t *testing.T) {
	cases := []struct {
		name    string
		current string
		history []Activity
		release *time.Time
		want    bool
	}{
		{"three countries inside window", "JP", []Activity{{"TW", ago(11 * time.Hour)}, {"US", ago(time.Hour)}}, nil, true},
		{"two countries only", "TW", []Activity{{"TW", ago(time.Hour)}, {"US", ago(time.Hour)}}, nil, false},
		{"same country many IPs", "TW", []Activity{{"TW", ago(time.Hour)}, {"TW", ago(2 * time.Hour)}}, nil, false},
		{"oldest one 10 minutes outside window", "JP", []Activity{{"TW", ago(12*time.Hour + 10*time.Minute)}, {"US", ago(time.Hour)}}, nil, false},
		{"oldest one at 11h50m", "JP", []Activity{{"TW", ago(11*time.Hour + 50*time.Minute)}, {"US", ago(time.Hour)}}, nil, true},
		{"exactly at window start counts", "JP", []Activity{{"TW", ago(12 * time.Hour)}, {"US", ago(time.Hour)}}, nil, true},
		{"unknown country ignored", "", []Activity{{"TW", ago(time.Hour)}, {"US", ago(time.Hour)}}, nil, false},
		{"current action is the third", "KR", []Activity{{"TW", ago(time.Hour)}, {"US", ago(time.Hour)}}, nil, true},
		{"release resets window", "JP", []Activity{{"TW", ago(3 * time.Hour)}, {"US", ago(time.Hour)}}, ptr(ago(2 * time.Hour)), false},
		{"release older than window has no effect", "JP", []Activity{{"TW", ago(3 * time.Hour)}, {"US", ago(time.Hour)}}, ptr(ago(20 * time.Hour)), true},
		{"future-dated row ignored", "JP", []Activity{{"TW", now.Add(time.Hour)}, {"US", ago(time.Hour)}}, nil, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := Default.Evaluate(Input{Now: now, Current: c.current, History: c.history, LastRelease: c.release})
			if d.Trigger != c.want {
				t.Fatalf("trigger=%v want %v (countries %v)", d.Trigger, c.want, d.Countries)
			}
		})
	}
}

// A timestamp stored without a zone and read back in the wrong zone shifts by
// the UTC offset. For UTC+8 that moves an 11h-old row to 19h old (or 3h),
// flipping the decision. Keep everything in UTC instants.
func TestTimezoneMisreadFlipsDecision(t *testing.T) {
	taipei := time.FixedZone("UTC+8", 8*3600)
	stored := ago(11 * time.Hour)
	misread := time.Date(stored.Year(), stored.Month(), stored.Day(), stored.Hour(), stored.Minute(), 0, 0, taipei)
	hist := func(at time.Time) []Activity { return []Activity{{"TW", at}, {"US", ago(time.Hour)}} }

	if !Default.Evaluate(Input{Now: now, Current: "JP", History: hist(stored)}).Trigger {
		t.Fatal("correct instant should trigger")
	}
	if Default.Evaluate(Input{Now: now, Current: "JP", History: hist(misread)}).Trigger {
		t.Fatal("misread instant should fall outside the window — this is the bug the test guards against")
	}
}

func ptr(t time.Time) *time.Time { return &t }

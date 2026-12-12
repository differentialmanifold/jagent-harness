package schedule

import (
	"testing"
	"time"
)

func TestCronNext(t *testing.T) {
	zone := time.FixedZone("server", 8*3600)
	friday := time.Date(2026, 12, 11, 9, 30, 0, 0, zone)
	spec := Spec{Title: "Check", Prompt: "Review changes"}
	for expression, want := range map[string]string{
		"30 9 * * MON-FRI":  "2026-12-14 09:30",
		"*/15 9-17 * * 1-5": "2026-12-11 09:45",
		"0 3 1,15 * *":      "2026-12-15 03:00",
		"0 0 29 FEB *":      "2028-02-29 00:00",
		"0 3 * * *":         "2026-12-12 03:00",
	} {
		spec.Cron = expression
		got, err := spec.Next(friday)
		if err != nil || got.Location() != zone || got.Format("2006-01-02 15:04") != want {
			t.Errorf("%q: got %v, %v; want %s", expression, got, err, want)
		}
	}
	for _, bad := range []string{"", "03:00", "@daily", "@every 5m", "* * * * * *", "60 * * * *", "*/0 * * * *", "0 0 31 FEB *", "TZ=UTC 0 9 * * *", "0,,3 9 * * *"} {
		spec.Cron = bad
		if _, err := spec.Next(friday); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

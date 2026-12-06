package domain

import (
	"errors"
	"testing"
	"time"
)

func TestInvalidIsAValidationError(t *testing.T) {
	var v *ValidationError
	err := Invalid("bad")
	if !errors.As(err, &v) || v.Msg != "bad" || err.Error() != "bad" {
		t.Fatalf("got %#v", err)
	}
}

func TestAssessRuns(t *testing.T) {
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	done := now.Add(-time.Hour)
	runs := []RunStatus{
		{StoreID: "a", Kind: "prices", StartedAt: done, FinishedAt: &done, OK: 10, Errors: 5}, // healthy
		{StoreID: "b", Kind: "prices", StartedAt: done, FinishedAt: &done},                    // nothing to do: healthy
		{StoreID: "c", Kind: "index", StartedAt: done},                                        // still running
		{StoreID: "d", Kind: "index", StartedAt: now.Add(-48 * time.Hour), FinishedAt: &done}, // stale index
		{StoreID: "e", Kind: "index", StartedAt: done, FinishedAt: &done, OK: 1, Errors: 2},   // mostly failed
	}
	if !AssessRuns(runs, now) {
		t.Fatal("index runs must not affect overall health")
	}
	want := []bool{true, true, false, false, false}
	for i, r := range runs {
		if r.Healthy != want[i] {
			t.Errorf("%s: healthy = %v", r.StoreID, r.Healthy)
		}
	}
	runs = append(runs, RunStatus{StoreID: "f", Kind: "prices", StartedAt: now.Add(-37 * time.Hour), FinishedAt: &done})
	if AssessRuns(runs, now) {
		t.Fatal("a stale price run makes the scrapers unhealthy")
	}
}

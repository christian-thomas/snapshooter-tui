package tui

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/christian-thomas/snapshooter-tui/internal/api"
)

func healthJob(name string, status string, created string) api.Job {
	schedule := `[{"id":5820,"status":"active","frequency_mode":"hour","frequency":24,"retention":{"daily":7}}]`
	return api.Job{Name: name, LatestBackupStatus: status, LastRanAt: created, RawSchedule: json.RawMessage(schedule)}
}

func TestHealthPutsProblemsFirst(test *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	jobs := []api.Job{
		healthJob("fine", "completed", "2026-12-22T00:00:00.000000Z"),
		healthJob("new", "", ""),
		healthJob("stale", "completed", "2026-12-19T00:00:00.000000Z"),
		healthJob("broken", "failed", "2026-12-22T00:00:00.000000Z"),
		{Name: "paused", LatestBackupStatus: "completed", LastRanAt: "2024-03-01T00:00:00.000000Z", RawSchedule: json.RawMessage(`[{"status":"paused","frequency":24,"frequency_mode":"hour"}]`)},
	}
	sorted, pick := healthPicker(jobs, now)
	order := ""
	for _, job := range sorted {
		order += job.Name + ","
	}
	if order != "broken,stale,new,fine,paused," {
		test.Errorf("order: %s", order)
	}
	if pick.title != "Job health: 2 of 5 need attention" || pick.items[0].detail != "FAILED  last ran 2026-12-22 00:00" || pick.items[1].detail != "OVERDUE  last ran 2026-12-19 00:00" {
		test.Errorf("title %q, details %q / %q", pick.title, pick.items[0].detail, pick.items[1].detail)
	}
}

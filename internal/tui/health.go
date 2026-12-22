package tui

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/christian-thomas/snapshooter-tui/internal/api"
)

// health ranks a job by how much attention it needs (lowest first) and describes its state.
func health(job api.Job, now time.Time) (int, string) {
	if job.LastRanAt == "" {
		return 2, "never run"
	}
	when := "last ran " + shortTime(job.LastRanAt)
	switch job.LatestBackupStatus {
	case "failed", "completed_with_errors":
		return 0, strings.ToUpper(strings.ReplaceAll(job.LatestBackupStatus, "_", " ")) + "  " + when
	case "pending", "running":
		return 3, job.LatestBackupStatus + "  " + when
	}
	interval := job.Interval()
	if interval == 0 {
		return 4, "no active schedule  " + when
	}
	ran, err := time.Parse(time.RFC3339Nano, job.LastRanAt)
	// Two missed runs plus an hour of slack, so a backup that is merely slow is not flagged.
	if err == nil && now.Sub(ran) > 2*interval+time.Hour {
		return 1, "OVERDUE  " + when
	}
	return 4, "ok  " + when
}

func healthPicker(jobs []api.Job, now time.Time) ([]api.Job, picker) {
	sorted := append([]api.Job{}, jobs...)
	sort.SliceStable(sorted, func(first int, second int) bool {
		firstRank, _ := health(sorted[first], now)
		secondRank, _ := health(sorted[second], now)
		return firstRank < secondRank
	})
	items := make([]pickItem, len(sorted))
	problems := 0
	for index, job := range sorted {
		rank, detail := health(job, now)
		if rank < 2 {
			problems++
		}
		items[index] = pickItem{label: job.Name, detail: detail}
	}
	title := fmt.Sprintf("Job health: %d of %d need attention", problems, len(sorted))
	return sorted, newPicker(title, items)
}

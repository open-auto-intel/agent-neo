// Package schedule provides cron-style scheduled skill execution.
// "Every Monday at 9am, check SSL certs." "Every midnight, verify backups."
package schedule

import (
	"context"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/open-auto-intel/agent-neo/internal/skills"
)

// Job is a scheduled skill execution.
type Job struct {
	Name     string            `yaml:"name"`
	Skill    string            `yaml:"skill"`    // skill to invoke
	Args     map[string]string `yaml:"args"`     // skill arguments
	Schedule string            `yaml:"schedule"` // cron-like: "daily:09:00", "hourly", "weekly:monday:09:00"
	Enabled  bool              `yaml:"enabled"`
	LastRun  time.Time
	LastErr  string
}

// Scheduler manages scheduled jobs.
type Scheduler struct {
	jobs     []Job
	registry *skills.Registry
}

// NewScheduler creates a scheduler.
func NewScheduler(registry *skills.Registry, jobs []Job) *Scheduler {
	return &Scheduler{jobs: jobs, registry: registry}
}

// RunDue checks all jobs and runs those that are due.
func (s *Scheduler) RunDue(ctx context.Context) {
	now := time.Now()
	for i := range s.jobs {
		job := &s.jobs[i]
		if !job.Enabled {
			continue
		}
		if !isDue(job, now) {
			continue
		}

		skill, err := s.registry.Get(job.Skill)
		if err != nil {
			log.Printf("[schedule] skill %s not found for job %s", job.Skill, job.Name)
			continue
		}

		log.Printf("[schedule] running job: %s (skill: %s)", job.Name, job.Skill)
		result, err := skill.Execute(ctx, job.Args)
		job.LastRun = now

		if err != nil {
			job.LastErr = err.Error()
			log.Printf("[schedule] job %s failed: %v", job.Name, err)
		} else if !result.Success {
			job.LastErr = result.Output
			log.Printf("[schedule] job %s: %s", job.Name, result.Output)
		} else {
			job.LastErr = ""
			log.Printf("[schedule] job %s completed", job.Name)
		}
	}
}

// Status returns the state of all scheduled jobs.
func (s *Scheduler) Status() []JobStatus {
	var statuses []JobStatus
	for _, j := range s.jobs {
		statuses = append(statuses, JobStatus{
			Name:     j.Name,
			Skill:    j.Skill,
			Schedule: j.Schedule,
			Enabled:  j.Enabled,
			LastRun:  j.LastRun,
			LastErr:  j.LastErr,
		})
	}
	return statuses
}

type JobStatus struct {
	Name     string    `json:"name"`
	Skill    string    `json:"skill"`
	Schedule string    `json:"schedule"`
	Enabled  bool      `json:"enabled"`
	LastRun  time.Time `json:"last_run"`
	LastErr  string    `json:"last_err,omitempty"`
}

func isDue(job *Job, now time.Time) bool {
	sched := strings.ToLower(job.Schedule)

	switch {
	case sched == "hourly":
		return now.Sub(job.LastRun) >= time.Hour

	case sched == "daily" || strings.HasPrefix(sched, "daily:"):
		if now.Sub(job.LastRun) < 23*time.Hour {
			return false
		}
		if strings.Contains(sched, ":") {
			targetHour, targetMin := parseTime(sched)
			return now.Hour() == targetHour && now.Minute() >= targetMin
		}
		return true

	case strings.HasPrefix(sched, "weekly:"):
		if now.Sub(job.LastRun) < 6*24*time.Hour {
			return false
		}
		parts := strings.Split(sched, ":")
		if len(parts) >= 2 {
			targetDay := parseDay(parts[1])
			if now.Weekday() != targetDay {
				return false
			}
		}
		if len(parts) >= 4 {
			targetHour, targetMin := parseTimeParts(parts[2], parts[3])
			return now.Hour() == targetHour && now.Minute() >= targetMin
		}
		return true

	case strings.HasPrefix(sched, "every:"):
		// "every:30m", "every:6h"
		durStr := strings.TrimPrefix(sched, "every:")
		dur, err := time.ParseDuration(durStr)
		if err != nil {
			return false
		}
		return now.Sub(job.LastRun) >= dur
	}

	return false
}

func parseTime(sched string) (int, int) {
	parts := strings.Split(sched, ":")
	if len(parts) >= 3 {
		return parseTimeParts(parts[1], parts[2])
	}
	return 0, 0
}

func parseTimeParts(hourStr, minStr string) (int, int) {
	var h, m int
	fmt.Sscanf(hourStr, "%d", &h)
	fmt.Sscanf(minStr, "%d", &m)
	return h, m
}

func parseDay(s string) time.Weekday {
	switch strings.ToLower(s) {
	case "monday", "mon":
		return time.Monday
	case "tuesday", "tue":
		return time.Tuesday
	case "wednesday", "wed":
		return time.Wednesday
	case "thursday", "thu":
		return time.Thursday
	case "friday", "fri":
		return time.Friday
	case "saturday", "sat":
		return time.Saturday
	case "sunday", "sun":
		return time.Sunday
	}
	return time.Monday
}

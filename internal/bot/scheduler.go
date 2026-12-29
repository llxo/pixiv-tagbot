package bot

import (
	"fmt"
	"sync"
	"time"

	"pixiv-tagbot/internal/config"
)

type intervalJob struct {
	name     string
	interval time.Duration
	start    time.Time
}

// intervalScheduler runs each job repeatedly on its own fixed interval.
type intervalScheduler struct {
	stopOnce sync.Once
	stopCh   chan struct{}
	entries  []intervalJob
}

func newIntervalScheduler(entries []intervalJob, run func(string)) *intervalScheduler {
	s := &intervalScheduler{
		stopCh:  make(chan struct{}),
		entries: entries,
	}
	for _, job := range entries {
		go func(job intervalJob) {
			timer := time.NewTimer(time.Until(nextScheduledRun(job.start, time.Now(), job.interval)))
			defer timer.Stop()
			for {
				select {
				case <-s.stopCh:
					return
				case <-timer.C:
				}
				select {
				case <-s.stopCh:
					return
				default:
				}
				run(job.name)
				timer.Reset(time.Until(nextScheduledRun(job.start, time.Now(), job.interval)))
			}
		}(job)
	}
	return s
}

// nextScheduledRun returns the next trigger strictly after now for an interval
// schedule anchored at start.
func nextScheduledRun(start, now time.Time, interval time.Duration) time.Time {
	if start.IsZero() {
		start = now
	}
	if start.After(now) {
		return start
	}
	elapsed := now.Sub(start)
	return start.Add((elapsed/interval + 1) * interval)
}

func (s *intervalScheduler) Stop() {
	if s == nil {
		return
	}
	s.stopOnce.Do(func() { close(s.stopCh) })
}

// StartScheduler starts interval scheduling for all presets that define a schedule.
func (s *Service) StartScheduler() error {
	s.schedMu.Lock()
	defer s.schedMu.Unlock()
	s.schedStarted = true
	return s.rebuildSchedulerLocked()
}

// StopScheduler stops all scheduled jobs.
func (s *Service) StopScheduler() {
	s.schedMu.Lock()
	defer s.schedMu.Unlock()
	s.schedStarted = false
	if s.sched != nil {
		s.sched.Stop()
		s.sched = nil
	}
}

func (s *Service) rebuildSchedulerIfStarted() error {
	s.schedMu.Lock()
	defer s.schedMu.Unlock()
	if !s.schedStarted {
		return nil
	}
	return s.rebuildSchedulerLocked()
}

func (s *Service) rebuildSchedulerLocked() error {
	if s.sched != nil {
		s.sched.Stop()
		s.sched = nil
	}
	cfg := s.currentConfig()
	jobs := make([]intervalJob, 0)
	now := s.now()
	legacy := 0
	for _, p := range cfg.PresetList() {
		if p.Schedule == "" {
			continue
		}
		interval, err := config.ParseSchedule(p.Schedule)
		if err != nil {
			return fmt.Errorf("register schedule for preset %q: %w", p.Name, err)
		}
		start := p.ScheduleStart
		if start.IsZero() {
			// 旧配置没有保存设置时刻：锚点按顺序错开 1 分钟，下一次仍间隔一段完整周期，避免同时并发。
			start = now.Add(-time.Duration(legacy) * time.Minute)
			legacy++
		}
		jobs = append(jobs, intervalJob{name: p.Name, interval: interval, start: start})
	}
	s.sched = newIntervalScheduler(jobs, s.runScheduledPreset)
	return nil
}

func (s *Service) scheduledStarts() map[string]time.Time {
	s.schedMu.Lock()
	defer s.schedMu.Unlock()
	starts := make(map[string]time.Time)
	if s.sched != nil {
		for _, job := range s.sched.entries {
			starts[job.name] = job.start
		}
	}
	return starts
}

// NextScheduledCount returns how many scheduled jobs are currently registered (for tests).
func (s *Service) NextScheduledCount() int {
	s.schedMu.Lock()
	defer s.schedMu.Unlock()
	if s.sched == nil {
		return 0
	}
	return len(s.sched.entries)
}

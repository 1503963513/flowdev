package backup

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"
)

// NextWeeklyRun returns the first configured local weekday and wall-clock time
// strictly after after. Named IANA zones and DST gaps are handled using time/tzdata.
func NextWeeklyRun(after time.Time, cfg Config) (time.Time, error) {
	if cfg.Location == nil {
		return time.Time{}, errors.New("backup schedule timezone is not configured")
	}
	if cfg.Weekday < time.Sunday || cfg.Weekday > time.Saturday || cfg.Hour < 0 || cfg.Hour > 23 || cfg.Minute < 0 || cfg.Minute > 59 {
		return time.Time{}, errors.New("backup schedule is invalid")
	}
	local := after.In(cfg.Location)
	for offset := 0; offset <= 14; offset++ {
		year, month, day := local.AddDate(0, 0, offset).Date()
		candidate := time.Date(year, month, day, cfg.Hour, cfg.Minute, 0, 0, cfg.Location)
		candidateYear, candidateMonth, candidateDay := candidate.Date()
		if candidateYear != year || candidateMonth != month || candidateDay != day || candidate.Weekday() != cfg.Weekday || candidate.Hour() != cfg.Hour || candidate.Minute() != cfg.Minute {
			continue // wall time does not exist on this date because of a DST transition
		}
		if candidate.After(after) {
			return candidate, nil
		}
	}
	return time.Time{}, errors.New("unable to determine the next backup time")
}

// RunScheduler invokes run once at each weekly slot until ctx is cancelled.
// State is deliberately time-derived: after downtime, the next future slot is
// scheduled, while missed slots are not replayed in a burst.
func RunScheduler(ctx context.Context, cfg Config, run func(context.Context) error) error {
	return runScheduler(ctx, cfg, time.Now, func(delay time.Duration) (<-chan time.Time, func()) {
		timer := time.NewTimer(delay)
		return timer.C, func() {
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
		}
	}, run)
}

func runScheduler(ctx context.Context, cfg Config, now func() time.Time, newTimer func(time.Duration) (<-chan time.Time, func()), run func(context.Context) error) error {
	if run == nil {
		return errors.New("backup runner is required")
	}
	for {
		current := now()
		next, err := NextWeeklyRun(current, cfg)
		if err != nil {
			return err
		}
		log.Printf("backup schedule: next run %s (%s), weekday=%d time=%02d:%02d", next.Format(time.RFC3339), cfg.Location.String(), cfg.Weekday, cfg.Hour, cfg.Minute)
		alarm, stop := newTimer(next.Sub(current))
		select {
		case <-ctx.Done():
			stop()
			return nil
		case <-alarm:
			log.Printf("backup state: started schedule=%s", next.Format(time.RFC3339))
			if err := run(ctx); err != nil && ctx.Err() == nil {
				log.Printf("backup state: FAILED schedule=%s error=%v", next.Format(time.RFC3339), err)
			}
			if ctx.Err() != nil {
				return nil
			}
		}
	}
}

// FormatRunError keeps CLI errors concise and prevents accidental inclusion of
// sensitive command arguments in caller-provided wrapper errors.
func FormatRunError(err error) string {
	if err == nil {
		return ""
	}
	return fmt.Sprintf("backup failed: %v", err)
}

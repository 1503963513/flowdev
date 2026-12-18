package backup

import (
	"context"
	"testing"
	"time"
)

func TestSchedulerInvokesRunnerWhenWeeklyTimerFires(t *testing.T) {
	zone, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	cfg := Config{Location: zone, Weekday: time.Sunday, Hour: 2, Minute: 0}
	now := time.Date(2026, 12, 18, 4, 0, 0, 0, time.UTC) // Friday 12:00 in Shanghai
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	alarms := make(chan chan time.Time, 1)
	delays := make(chan time.Duration, 1)
	runnerCalled := make(chan struct{}, 1)
	done := make(chan error, 1)
	go func() {
		done <- runScheduler(ctx, cfg, func() time.Time { return now }, func(delay time.Duration) (<-chan time.Time, func()) {
			alarm := make(chan time.Time, 1)
			alarms <- alarm
			delays <- delay
			return alarm, func() {}
		}, func(context.Context) error {
			runnerCalled <- struct{}{}
			cancel() // observe cancellation after the scheduled job returns
			return nil
		})
	}()
	alarm := <-alarms
	delay := <-delays
	wantDelay := time.Duration(38 * time.Hour) // until Sunday 02:00 Shanghai
	if delay != wantDelay {
		t.Fatalf("timer delay=%s want=%s", delay, wantDelay)
	}
	alarm <- now.Add(wantDelay)
	select {
	case <-runnerCalled:
	case <-time.After(time.Second):
		t.Fatal("scheduled runner was not invoked")
	}
	select {
	case err = <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("scheduler did not stop after context cancellation")
	}
}

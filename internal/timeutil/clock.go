package timeutil

import (
	"sync"
	"time"
)

type Clock interface {
	Now() time.Time
}

type RealClock struct{}

func NormalizeUTC(value time.Time) time.Time { return value }

func (RealClock) Now() time.Time {
	return time.Now().UTC()
}

type ManualClock struct {
	mu  sync.RWMutex
	now time.Time
}

func NewManualClock(now time.Time) *ManualClock {
	return &ManualClock{now: now.UTC()}
}

func (c *ManualClock) Now() time.Time {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.now
}

func (c *ManualClock) Set(now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = now.UTC()
}

func (c *ManualClock) Advance(duration time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(duration)
}

func DeadlineBeforeLocalTime(now time.Time, location *time.Location, hour, minute int, lead time.Duration) time.Time {
	local := now.In(location)
	target := time.Date(local.Year(), local.Month(), local.Day(), hour, minute, 0, 0, location)
	if !target.After(local) {
		target = target.AddDate(0, 0, 1)
	}
	return target.Add(-lead).UTC()
}

// Package speedlimit implements per-user and per-inbound traffic shaping for
// the BlackPN fork of 3X-UI. Limits are injected through the top-level
// "rateLimits" section of the Xray JSON config and enforced by the dispatcher.
package speedlimit

import (
	"context"
	"sync"
	"sync/atomic"
	"time"
)

// LimitPair is a pair of bandwidth caps in megabits per second. Zero or a
// negative value means unlimited in that direction.
type LimitPair struct {
	UpMbps   int `json:"upMbps,omitempty"`
	DownMbps int `json:"downMbps,omitempty"`
}

// Config mirrors the top-level "rateLimits" JSON section.
type Config struct {
	Users    map[string]LimitPair `json:"users,omitempty"`
	Inbounds map[string]LimitPair `json:"inbounds,omitempty"`
}

// Limiter is a token-bucket shaper in bytes per second shared by every
// connection that resolves to the same key.
type Limiter struct {
	mu     sync.Mutex
	rate   float64
	burst  float64
	tokens float64
	last   time.Time
}

func newLimiter(bytesPerSecond float64) *Limiter {
	// Allow a 100ms burst so interactive traffic is not chopped into
	// stop-and-go chunks while the long-term rate stays capped.
	burst := bytesPerSecond / 10
	if burst < 1024 {
		burst = 1024
	}
	if burst > 256*1024 {
		burst = 256 * 1024
	}
	return &Limiter{
		rate:   bytesPerSecond,
		burst:  burst,
		tokens: burst,
		last:   time.Now(),
	}
}

// reserve deducts n bytes from the bucket and returns how long the caller must
// wait before sending them.
func (l *Limiter) reserve(n int) time.Duration {
	if l == nil || n <= 0 || l.rate <= 0 {
		return 0
	}
	now := time.Now()
	l.mu.Lock()
	if elapsed := now.Sub(l.last).Seconds(); elapsed > 0 {
		l.tokens += elapsed * l.rate
		if l.tokens > l.burst {
			l.tokens = l.burst
		}
		l.last = now
	}
	l.tokens -= float64(n)
	var wait time.Duration
	if l.tokens < 0 {
		wait = time.Duration(-l.tokens / l.rate * float64(time.Second))
	}
	l.mu.Unlock()
	return wait
}

// Wait blocks until n bytes may be sent, or until the context is done or the
// connection is interrupted through done.
func (l *Limiter) Wait(ctx context.Context, done <-chan struct{}, n int) error {
	wait := l.reserve(n)
	if wait <= 0 {
		return nil
	}
	if wait <= 2*time.Millisecond {
		time.Sleep(wait)
		return waitCanceled(ctx, done)
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-done:
		return waitCanceled(ctx, done)
	}
}

func waitCanceled(ctx context.Context, done <-chan struct{}) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case <-done:
		return context.Canceled
	default:
		return nil
	}
}

// Manager resolves and caches limiters for one loaded configuration.
type Manager struct {
	config   Config
	mu       sync.Mutex
	limiters map[string]*Limiter
}

var active atomic.Pointer[Manager]

// Configure installs the parsed rateLimits section for this process. Nil or an
// empty config disables shaping.
func Configure(cfg *Config) {
	if cfg == nil || (len(cfg.Users) == 0 && len(cfg.Inbounds) == 0) {
		active.Store(nil)
		return
	}
	m := &Manager{
		config: Config{
			Users:    make(map[string]LimitPair, len(cfg.Users)),
			Inbounds: make(map[string]LimitPair, len(cfg.Inbounds)),
		},
		limiters: make(map[string]*Limiter),
	}
	for key, pair := range cfg.Users {
		if pair.UpMbps > 0 || pair.DownMbps > 0 {
			m.config.Users[key] = pair
		}
	}
	for key, pair := range cfg.Inbounds {
		if pair.UpMbps > 0 || pair.DownMbps > 0 {
			m.config.Inbounds[key] = pair
		}
	}
	if len(m.config.Users) == 0 && len(m.config.Inbounds) == 0 {
		active.Store(nil)
		return
	}
	active.Store(m)
}

func stricter(a, b int) int {
	if a <= 0 {
		return b
	}
	if b <= 0 {
		return a
	}
	if a < b {
		return a
	}
	return b
}

// Effective combines a client limit and an inbound limit. When both apply, the
// lower cap wins in each direction independently.
func (m *Manager) Effective(email, tag string) LimitPair {
	var pair LimitPair
	if m == nil {
		return pair
	}
	if email != "" {
		if user, ok := m.config.Users[email]; ok {
			pair.UpMbps = user.UpMbps
			pair.DownMbps = user.DownMbps
		}
	}
	if tag != "" {
		if inbound, ok := m.config.Inbounds[tag]; ok {
			pair.UpMbps = stricter(pair.UpMbps, inbound.UpMbps)
			pair.DownMbps = stricter(pair.DownMbps, inbound.DownMbps)
		}
	}
	if pair.UpMbps < 0 {
		pair.UpMbps = 0
	}
	if pair.DownMbps < 0 {
		pair.DownMbps = 0
	}
	return pair
}

const bytesPerMegabit = 125000 // 1 Mbps = 1,000,000 bits/s = 125,000 bytes/s

func (m *Manager) limitersFor(email, tag string) (*Limiter, *Limiter) {
	if m == nil {
		return nil, nil
	}
	pair := m.Effective(email, tag)
	if pair.UpMbps <= 0 && pair.DownMbps <= 0 {
		return nil, nil
	}
	key := email + "\x00" + tag
	m.mu.Lock()
	defer m.mu.Unlock()
	limiter := func(direction byte, mbps int) *Limiter {
		if mbps <= 0 {
			return nil
		}
		k := string(direction) + key
		l := m.limiters[k]
		if l == nil {
			l = newLimiter(float64(mbps) * bytesPerMegabit)
			m.limiters[k] = l
		}
		return l
	}
	return limiter('u', pair.UpMbps), limiter('d', pair.DownMbps)
}

// LimitersFor returns the shared uplink and downlink limiters for a
// connection. A nil limiter means unlimited. Buckets are keyed by user email
// and inbound tag so every connection of that user shares one cap.
func LimitersFor(email, tag string) (*Limiter, *Limiter) {
	m := active.Load()
	if m == nil {
		return nil, nil
	}
	return m.limitersFor(email, tag)
}

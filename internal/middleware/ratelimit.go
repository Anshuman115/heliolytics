package middleware

import (
	"container/list"
	"errors"
	"math"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"
)

var ErrProxyHeader = errors.New("middleware: invalid proxy header")

const (
	MaxIPKeys     = 10000
	MaxDeviceKeys = 1000
)

const invalidPeerKey = "invalid"

type IPPolicy struct {
	TrustProxy bool
	Trusted    []netip.Prefix
}

// ClientKey returns the client address. A trusted proxy appends the address it
// saw to X-Forwarded-For, so only the last entry is not under client control.
func (p IPPolicy) ClientKey(r *http.Request) (string, error) {
	peer, err := socketPeer(r.RemoteAddr)
	if err != nil {
		return invalidPeerKey, nil
	}
	if !p.TrustProxy || !p.trusted(peer) {
		return peer.String(), nil
	}
	values := r.Header.Values("X-Forwarded-For")
	if len(values) == 0 {
		return peer.String(), nil
	}
	last := values[len(values)-1]
	last = strings.TrimSpace(last[strings.LastIndexByte(last, ',')+1:])
	address, err := netip.ParseAddr(last)
	if err != nil || address.Zone() != "" {
		return "", ErrProxyHeader
	}
	return address.Unmap().String(), nil
}

// Admit applies a per-client limit. It answers the request itself when it
// returns false.
func (p IPPolicy) Admit(w http.ResponseWriter, r *http.Request, limit *Limiter) bool {
	outcome := OutcomeFrom(r)
	client, err := p.ClientKey(r)
	if err != nil {
		outcome.Reject(w, ReasonProxyHeader, Fail(http.StatusBadRequest, CodeInvalidProxyHeader))
		return false
	}
	outcome.SetClient(client)
	if allowed, retry := limit.Allow(client); !allowed {
		outcome.SetReason(ReasonRateLimitedIP)
		WriteRetryAfter(w, retry)
		return false
	}
	return true
}

func (p IPPolicy) trusted(peer netip.Addr) bool {
	for _, prefix := range p.Trusted {
		if prefix.Contains(peer) {
			return true
		}
	}
	return false
}

func socketPeer(remoteAddr string) (netip.Addr, error) {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		return netip.Addr{}, err
	}
	address, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Addr{}, err
	}
	if address.Zone() != "" {
		return netip.Addr{}, errors.New("middleware: scoped peer address")
	}
	return address.Unmap(), nil
}

type Limiter struct {
	mu        sync.Mutex
	burst     float64
	perSecond float64
	maxKeys   int
	clock     func() time.Time
	entries   map[string]*limiterEntry
	order     *list.List
}

type limiterEntry struct {
	tokens float64
	last   time.Time
	elem   *list.Element
}

// NewLimiter allows count requests per key in each window.
func NewLimiter(count int, window time.Duration, maxKeys int, clock func() time.Time) *Limiter {
	if clock == nil {
		clock = time.Now
	}
	return &Limiter{
		burst:     float64(count),
		perSecond: float64(count) / window.Seconds(),
		maxKeys:   maxKeys,
		clock:     clock,
		entries:   make(map[string]*limiterEntry),
		order:     list.New(),
	}
}

func (l *Limiter) Allow(key string) (bool, int) {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.clock()
	entry, seen := l.entries[key]
	if !seen {
		entry = &limiterEntry{tokens: l.burst, last: now}
		entry.elem = l.order.PushFront(key)
		l.entries[key] = entry
		if len(l.entries) > l.maxKeys {
			l.evictOldest()
		}
	} else {
		if elapsed := now.Sub(entry.last).Seconds(); elapsed > 0 {
			entry.tokens = math.Min(l.burst, entry.tokens+elapsed*l.perSecond)
			entry.last = now
		}
		l.order.MoveToFront(entry.elem)
	}
	if entry.tokens >= 1 {
		entry.tokens--
		return true, 0
	}
	return false, int(math.Ceil((1 - entry.tokens) / l.perSecond))
}

func (l *Limiter) evictOldest() {
	oldest := l.order.Back()
	if oldest == nil {
		return
	}
	if key, ok := oldest.Value.(string); ok {
		delete(l.entries, key)
	}
	l.order.Remove(oldest)
}

type Semaphore struct {
	mu       sync.Mutex
	free     int
	capacity int
}

func NewSemaphore(slots int) *Semaphore {
	return &Semaphore{free: slots, capacity: slots}
}

func (s *Semaphore) Acquire() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.free == 0 {
		return false
	}
	s.free--
	return true
}

func (s *Semaphore) Release() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.free < s.capacity {
		s.free++
	}
}

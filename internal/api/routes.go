package api

import (
	"context"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/Anshuman115/heliolytics/internal/config"
	"github.com/Anshuman115/heliolytics/internal/ingest"
	"github.com/Anshuman115/heliolytics/internal/middleware"
	"github.com/Anshuman115/heliolytics/internal/store"
)

type IngestFunc func(ctx context.Context, meta store.SessionMeta, catalog []byte, blobs map[string][]byte) (ingest.Result, error)

type ProfileFunc func(ctx context.Context, patch store.ProfilePatch) error

const (
	// The signed multipart envelope counts toward the body cap. Only an upload of
	// exactly session, catalog and one 0x07 part may exceed maxIngestBody, up to
	// maxIngestLargeBody; ingestHandler.prepare enforces that. The route guard
	// reads up to maxIngestLargeBody, so it is the only place the cap is wider.
	maxIngestBody      int64 = 16 << 20
	maxIngestPart      int64 = maxIngestBody
	maxIngestLargeBody int64 = 32 << 20
	maxIngestLargePart int64 = maxIngestLargeBody
	maxProfileBody     int64 = 64 << 10
)

// Day limits are inclusive.
const (
	maxDailyRangeDays  = 366
	maxSampleRangeDays = 31
	defaultRangeDays   = 30
)

type routeEntry struct {
	protected bool
	maxBody   int64
	prepare   middleware.PrepareFunc
	handler   http.Handler
}

// router resolves the exact escaped path and method before any auth or body
// work. It never redirects and never canonicalizes a path.
type router struct {
	routes map[string]map[string]routeEntry
	allow  map[string]string
}

func (rt *router) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	outcome := middleware.OutcomeFrom(r)
	path := r.URL.EscapedPath()
	byMethod, known := rt.routes[path]
	if !known {
		outcome.SetReason(middleware.ReasonNotFound)
		middleware.WriteCode(w, http.StatusNotFound, middleware.CodeNotFound)
		return
	}
	entry, ok := byMethod[r.Method]
	if !ok {
		outcome.SetReason(middleware.ReasonMethodNotAllowed)
		w.Header().Set("Allow", rt.allow[path])
		middleware.WriteCode(w, http.StatusMethodNotAllowed, middleware.CodeMethodNotAllowed)
		return
	}
	outcome.SetRoute(path)
	entry.handler.ServeHTTP(w, r)
}

func NewMux(st *store.Store, cfg config.Config, ingestFn IngestFunc, profileFn ProfileFunc) http.Handler {
	if st == nil || ingestFn == nil || profileFn == nil {
		panic("api.NewMux: nil dependency")
	}
	return newMux(st, cfg, ingestFn, profileFn, st)
}

func newMux(st *store.Store, cfg config.Config, ingestFn IngestFunc, profileFn ProfileFunc, nonces middleware.NonceStore) http.Handler {
	cfg = withDefaults(cfg)
	now := time.Now

	metrics := &metricsHandler{st: st, now: now}
	upload := &ingestHandler{run: ingestFn}
	profile := &profileHandler{st: st, update: profileFn, now: now}
	goals := &goalsHandler{st: st, now: now}
	stepsDay := &stepsHandler{st: st, now: now}
	version := &versionHandler{commit: optionalString(cfg.Commit), builtAt: optionalString(cfg.BuiltAt)}

	routes := map[string]map[string]routeEntry{
		"/health":  {http.MethodGet: {handler: http.HandlerFunc(serveHealth)}},
		"/version": {http.MethodGet: {handler: http.HandlerFunc(version.serve)}},

		"/api/daily-metrics":   {http.MethodGet: {protected: true, handler: http.HandlerFunc(metrics.days)}},
		"/api/sleep":           {http.MethodGet: {protected: true, handler: http.HandlerFunc(metrics.sleep)}},
		"/api/activities":      {http.MethodGet: {protected: true, handler: http.HandlerFunc(metrics.activities)}},
		"/api/battery-history": {http.MethodGet: {protected: true, handler: http.HandlerFunc(metrics.batteryHistory)}},

		"/api/metrics/hr":          {http.MethodGet: {protected: true, handler: http.HandlerFunc(metrics.hr)}},
		"/api/metrics/temperature": {http.MethodGet: {protected: true, handler: http.HandlerFunc(metrics.temperature)}},
		"/api/metrics/series":      {http.MethodGet: {protected: true, handler: http.HandlerFunc(metrics.series)}},
		"/api/metrics/coverage":    {http.MethodGet: {protected: true, handler: http.HandlerFunc(metrics.coverage)}},

		"/api/profile": {
			http.MethodGet: {protected: true, handler: http.HandlerFunc(profile.get)},
			http.MethodPut: {protected: true, maxBody: maxProfileBody, prepare: profile.prepare, handler: http.HandlerFunc(profile.put)},
		},
		"/api/hr-zones": {
			http.MethodGet: {protected: true, handler: http.HandlerFunc(profile.hrZones)},
		},
		"/api/goals": {
			http.MethodGet: {protected: true, handler: http.HandlerFunc(goals.get)},
			http.MethodPut: {protected: true, maxBody: maxGoalsBody, prepare: prepareGoals, handler: http.HandlerFunc(goals.put)},
		},
		"/api/steps": {
			http.MethodGet: {protected: true, handler: http.HandlerFunc(stepsDay.get)},
		},
		"/api/wear-segments": {
			http.MethodGet: {protected: true, handler: http.HandlerFunc(metrics.wearSegments)},
		},
		"/api/ingest": {
			http.MethodPost: {protected: true, maxBody: maxIngestLargeBody, prepare: upload.prepare, handler: http.HandlerFunc(upload.serve)},
		},
	}

	guard := middleware.NewGuard(middleware.Guard{
		Keys:     cfg.Keys,
		Policy:   middleware.IPPolicy{TrustProxy: cfg.TrustProxy, Trusted: cfg.TrustedProxyCIDRs},
		IPLimit:  middleware.NewLimiter(cfg.RateLimitPerMin, middleware.MaxIPKeys, now),
		KeyLimit: middleware.NewLimiter(cfg.RateLimitPerKeyPerMin, len(cfg.Keys.Kids()), now),
		Slots:    middleware.NewSemaphore(cfg.MaxConcurrentBodyReads),
		Nonces:   nonces,
		Clock:    now,
	})

	allow := make(map[string]string, len(routes))
	for path, byMethod := range routes {
		methods := make([]string, 0, len(byMethod))
		for method, entry := range byMethod {
			methods = append(methods, method)
			if entry.protected {
				entry.handler = guard.Protect(entry.maxBody, entry.prepare, entry.handler)
				byMethod[method] = entry
			}
		}
		sort.Strings(methods)
		allow[path] = strings.Join(methods, ", ")
	}

	var handler http.Handler = &router{routes: routes, allow: allow}
	handler = middleware.Recover(nil)(handler)
	handler = middleware.Timeout(cfg.RequestTimeout, handler)
	return middleware.RequestLog(nil)(handler)
}

func withDefaults(cfg config.Config) config.Config {
	d := config.Defaults()
	if cfg.RateLimitPerMin <= 0 {
		cfg.RateLimitPerMin = d.RateLimitPerMin
	}
	if cfg.RateLimitPerKeyPerMin <= 0 {
		cfg.RateLimitPerKeyPerMin = d.RateLimitPerKeyPerMin
	}
	if cfg.RequestTimeout <= 0 {
		cfg.RequestTimeout = d.RequestTimeout
	}
	if cfg.MaxConcurrentBodyReads <= 0 {
		cfg.MaxConcurrentBodyReads = d.MaxConcurrentBodyReads
	}
	return cfg
}

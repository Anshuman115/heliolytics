package api

import (
	"context"
	"log"
	"maps"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/Anshuman115/heliolytics/internal/ai"
	"github.com/Anshuman115/heliolytics/internal/auth"
	"github.com/Anshuman115/heliolytics/internal/briefs"
	"github.com/Anshuman115/heliolytics/internal/chatgpt"
	"github.com/Anshuman115/heliolytics/internal/config"
	"github.com/Anshuman115/heliolytics/internal/ingest"
	"github.com/Anshuman115/heliolytics/internal/middleware"
	"github.com/Anshuman115/heliolytics/internal/secret"
	"github.com/Anshuman115/heliolytics/internal/store"
)

type IngestFunc func(ctx context.Context, meta store.SessionMeta, catalog []byte, blobs map[string][]byte) (ingest.Result, error)

type ProfileFunc func(ctx context.Context, patch store.ProfilePatch) error

const (
	// The multipart envelope counts toward the body cap. Only an upload of
	// session, catalog and one 0x07 part may exceed maxIngestBody, up to
	// maxIngestLargeBody; ingestHandler.prepare enforces that.
	maxIngestBody      int64 = 16 << 20
	maxIngestLargeBody int64 = 32 << 20
	maxProfileBody     int64 = 64 << 10
)

const (
	loginLimit          = 10
	loginWindow         = 15 * time.Minute
	maxConcurrentLogins = 2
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
	anyClient bool
	only      auth.Client
	quickBody bool
	charset   bool
	handler   http.Handler
}

type routeSegment struct {
	literal string
	param   string
}

type routePattern struct {
	key      string
	segments []routeSegment
	byMethod map[string]routeEntry
}

// router resolves the escaped path and method before any auth or body work. It
// never redirects and never canonicalizes a path.
type router struct {
	literals map[string]map[string]routeEntry
	patterns []routePattern
	allow    map[string]string
}

func newRouter(routes map[string]map[string]routeEntry) *router {
	rt := &router{
		literals: make(map[string]map[string]routeEntry, len(routes)),
		allow:    make(map[string]string, len(routes)),
	}
	for key, byMethod := range routes {
		methods := make([]string, 0, len(byMethod))
		for method := range byMethod {
			methods = append(methods, method)
		}
		sort.Strings(methods)
		rt.allow[key] = strings.Join(methods, ", ")

		pattern, parameterized := compilePattern(key)
		if !parameterized {
			rt.literals[key] = byMethod
			continue
		}
		pattern.byMethod = byMethod
		rt.patterns = append(rt.patterns, pattern)
	}
	sort.Slice(rt.patterns, func(i, j int) bool {
		return moreSpecific(rt.patterns[i], rt.patterns[j])
	})
	return rt
}

func compilePattern(key string) (routePattern, bool) {
	parts := strings.Split(key, "/")
	pattern := routePattern{key: key, segments: make([]routeSegment, len(parts))}
	parameterized := false
	for i, part := range parts {
		if len(part) > 2 && part[0] == '{' && part[len(part)-1] == '}' {
			pattern.segments[i] = routeSegment{param: part[1 : len(part)-1]}
			parameterized = true
			continue
		}
		pattern.segments[i] = routeSegment{literal: part}
	}
	return pattern, parameterized
}

func moreSpecific(a, b routePattern) bool {
	for i := 0; i < len(a.segments) && i < len(b.segments); i++ {
		aLiteral := a.segments[i].param == ""
		bLiteral := b.segments[i].param == ""
		if aLiteral != bLiteral {
			return aLiteral
		}
	}
	if len(a.segments) != len(b.segments) {
		return len(a.segments) > len(b.segments)
	}
	return a.key < b.key
}

func matchPattern(pattern routePattern, path string) (map[string]string, bool) {
	var params map[string]string
	remaining := path
	last := len(pattern.segments) - 1
	for i, segment := range pattern.segments {
		slash := strings.IndexByte(remaining, '/')
		var part string
		if i == last {
			if slash >= 0 {
				return nil, false
			}
			part = remaining
			remaining = ""
		} else {
			if slash < 0 {
				return nil, false
			}
			part = remaining[:slash]
			remaining = remaining[slash+1:]
		}
		if segment.param == "" {
			if part != segment.literal {
				return nil, false
			}
			continue
		}
		if part == "" {
			return nil, false
		}
		if params == nil {
			params = make(map[string]string, 1)
		}
		params[segment.param] = part
	}
	if remaining != "" {
		return nil, false
	}
	return params, true
}

func (rt *router) resolve(path string) (string, map[string]routeEntry, map[string]string, bool) {
	if byMethod, ok := rt.literals[path]; ok {
		return path, byMethod, nil, true
	}
	for _, pattern := range rt.patterns {
		params, ok := matchPattern(pattern, path)
		if ok {
			return pattern.key, pattern.byMethod, params, true
		}
	}
	return "", nil, nil, false
}

func (rt *router) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	outcome := middleware.OutcomeFrom(r)
	key, byMethod, params, known := rt.resolve(r.URL.EscapedPath())
	if !known {
		outcome.SetReason(middleware.ReasonNotFound)
		middleware.WriteCode(w, http.StatusNotFound, middleware.CodeNotFound)
		return
	}
	entry, ok := byMethod[r.Method]
	if !ok {
		outcome.SetReason(middleware.ReasonMethodNotAllowed)
		w.Header().Set("Allow", rt.allow[key])
		middleware.WriteCode(w, http.StatusMethodNotAllowed, middleware.CodeMethodNotAllowed)
		return
	}
	for name, value := range params {
		r.SetPathValue(name, value)
	}
	outcome.SetRoute(key)
	entry.handler.ServeHTTP(w, r)
}

func pathParam(r *http.Request, name string) string {
	return r.PathValue(name)
}

// Mux serves every route. Run does the work that goes on between requests.
type Mux struct {
	http.Handler
	routes     map[string]map[string]routeEntry
	briefs     *briefs.Writer
	ai         *aiHandler
	background *background
}

// Run blocks until ctx ends and its work has stopped.
func (m *Mux) Run(ctx context.Context) {
	// Answers and open streams end at once, not after a brief that is being written.
	release := context.AfterFunc(ctx, m.background.stop)
	defer release()
	// The next chat request tries this again.
	if err := m.ai.settle(ctx); err != nil && ctx.Err() == nil {
		log.Printf("ai interrupted answers error=%s", ai.ErrorKind(err))
	}
	m.briefs.Run(ctx)
	m.background.stop()
	m.background.wait()
}

func NewMux(st *store.Store, cfg config.Config, ingestFn IngestFunc, profileFn ProfileFunc) *Mux {
	if st == nil || ingestFn == nil || profileFn == nil {
		panic("api.NewMux: nil dependency")
	}
	return newMux(st, cfg, ingestFn, profileFn, st)
}

func newMux(st *store.Store, cfg config.Config, ingestFn IngestFunc, profileFn ProfileFunc, devices middleware.DeviceStore) *Mux {
	now := time.Now

	metrics := &metricsHandler{st: st, now: now}
	profile := &profileHandler{st: st, update: profileFn, now: now}
	goals := &goalsHandler{st: st, now: now}
	checkIns := &checkInsHandler{st: st, now: now}
	workouts := &workoutsHandler{st: st}
	sleepPlan := &sleepPlanHandler{st: st, now: now}
	stepsDay := &stepsHandler{st: st, now: now}
	yourNormal := &yourNormalHandler{st: st, now: now}
	notes := &notesHandler{st: st, now: now, metrics: metrics, normal: yourNormal, steps: stepsDay, sleepPlan: sleepPlan}
	journal := &journalHandler{st: st, now: now}
	secrets, err := secret.New(cfg.DBURL)
	if err != nil {
		// store.New has already parsed the same address.
		panic("api.NewMux: DATABASE_URL: " + err.Error())
	}
	signIn := &chatgptHandler{client: chatgpt.New(st, secrets, now)}
	background := newBackground()
	tools := append(newAITools(metrics, yourNormal, forAsk), journalTools(st, forAsk)...)
	mcpTools := append(newAITools(metrics, yourNormal, forMCP), journalTools(st, forMCP)...)
	assistant := newAIHandler(st, tools, secrets, signIn.client, now, background)
	briefWriter := briefs.New(st, assistant, &briefFacts{st: st, metrics: metrics, normal: yourNormal}, now)
	assistant.passed = briefWriter.Resume
	dayBriefs := &briefsHandler{writer: briefWriter, now: now}
	upload := &ingestHandler{run: afterUpload(ingestFn, briefWriter.Kick)}
	version := versionResponse{Product: "heliolytics", Version: optionalString(cfg.Version), APIVersion: apiVersion,
		Commit: optionalString(cfg.Commit), BuiltAt: optionalString(cfg.BuiltAt)}
	policy := middleware.IPPolicy{TrustProxy: cfg.TrustProxy, Trusted: cfg.TrustedProxyCIDRs}
	login := &loginHandler{
		st:     st,
		policy: policy,
		limit:  middleware.NewLimiter(loginLimit, loginWindow, middleware.MaxIPKeys, now),
		slots:  middleware.NewSemaphore(maxConcurrentLogins),
	}

	routes := map[string]map[string]routeEntry{
		"/health":  {http.MethodGet: {handler: http.HandlerFunc(serveHealth)}},
		"/version": {http.MethodGet: {handler: http.HandlerFunc(version.serve)}},

		"/api/auth/login":  {http.MethodPost: {handler: http.HandlerFunc(login.login)}},
		"/api/auth/logout": {http.MethodPost: {protected: true, anyClient: true, handler: http.HandlerFunc(login.logout)}},

		"/api/daily-metrics": {http.MethodGet: {protected: true, handler: http.HandlerFunc(metrics.days)}},
		"/api/sleep":         {http.MethodGet: {protected: true, handler: http.HandlerFunc(metrics.sleep)}},
		"/api/sleep/deleted": {http.MethodGet: {protected: true, handler: http.HandlerFunc(metrics.deletedSleep)}},
		"/api/sleep/{id}": {
			http.MethodGet:    {protected: true, handler: http.HandlerFunc(metrics.sleepSession)},
			http.MethodPatch:  {protected: true, maxBody: maxSleepEditBody, prepare: prepareSleepEdit, handler: http.HandlerFunc(metrics.patchSleep)},
			http.MethodDelete: {protected: true, handler: http.HandlerFunc(metrics.deleteSleep)},
		},
		"/api/sleep/{id}/restore": {
			http.MethodPost: {protected: true, handler: http.HandlerFunc(metrics.restoreSleep)},
		},
		"/api/sleep/{date}/score": {
			http.MethodGet: {protected: true, handler: http.HandlerFunc(metrics.sleepScore)},
		},
		"/api/nights/{date}/vitals": {
			http.MethodGet: {protected: true, handler: http.HandlerFunc(metrics.nightVitals)},
		},
		"/api/activities": {
			http.MethodGet:  {protected: true, handler: http.HandlerFunc(metrics.activities)},
			http.MethodPost: {protected: true, maxBody: maxActivityEditBody, prepare: prepareManualWorkout, handler: http.HandlerFunc(metrics.createActivity)},
		},
		"/api/activities/{id}": {
			http.MethodGet:    {protected: true, handler: http.HandlerFunc(metrics.activityDetail)},
			http.MethodPatch:  {protected: true, maxBody: maxActivityEditBody, prepare: prepareActivityEdit, handler: http.HandlerFunc(metrics.patchActivity)},
			http.MethodDelete: {protected: true, handler: http.HandlerFunc(metrics.deleteActivity)},
		},
		"/api/activities/{id}/route": {
			http.MethodGet: {protected: true, handler: http.HandlerFunc(metrics.activityRoute)},
		},
		"/api/activities/{id}/route.gpx": {
			http.MethodGet: {protected: true, handler: http.HandlerFunc(metrics.activityRouteGPX)},
		},
		"/api/activities/{id}/restore": {
			http.MethodPost: {protected: true, handler: http.HandlerFunc(metrics.restoreActivity)},
		},
		"/api/activities/{id}/keep": {
			http.MethodPost: {protected: true, handler: http.HandlerFunc(metrics.keepActivity)},
		},
		"/api/workout-suggestions": {
			http.MethodGet: {protected: true, handler: http.HandlerFunc(metrics.workoutSuggestions)},
		},
		"/api/workout-suggestions/{id}/dismiss": {
			http.MethodPost: {protected: true, handler: http.HandlerFunc(metrics.dismissWorkoutSuggestion)},
		},
		"/api/recovery-time":   {http.MethodGet: {protected: true, handler: http.HandlerFunc(metrics.recoveryTime)}},
		"/api/week-summary":    {http.MethodGet: {protected: true, handler: http.HandlerFunc(metrics.weekSummary)}},
		"/api/battery-history": {http.MethodGet: {protected: true, handler: http.HandlerFunc(metrics.batteryHistory)}},

		"/api/metrics/hr":          {http.MethodGet: {protected: true, handler: http.HandlerFunc(metrics.hr)}},
		"/api/metrics/temperature": {http.MethodGet: {protected: true, handler: http.HandlerFunc(metrics.temperature)}},
		"/api/metrics/series":      {http.MethodGet: {protected: true, handler: http.HandlerFunc(metrics.series)}},
		"/api/metrics/coverage":    {http.MethodGet: {protected: true, handler: http.HandlerFunc(metrics.coverage)}},
		"/api/metrics/{metricId}/trend": {
			http.MethodGet: {protected: true, handler: http.HandlerFunc(metrics.yearTrend)},
		},
		"/api/compare": {http.MethodGet: {protected: true, handler: http.HandlerFunc(metrics.compare)}},

		"/api/profile": {
			http.MethodGet: {protected: true, handler: http.HandlerFunc(profile.get)},
			http.MethodPut: {protected: true, maxBody: maxProfileBody, prepare: profile.prepare, handler: http.HandlerFunc(profile.put)},
		},
		"/api/hr-zones": {
			http.MethodGet: {protected: true, handler: http.HandlerFunc(profile.hrZones)},
			http.MethodPut: {protected: true, maxBody: maxProfileBody, prepare: prepareHRZones, handler: http.HandlerFunc(profile.putHrZones)},
		},
		"/api/goals": {
			http.MethodGet: {protected: true, handler: http.HandlerFunc(goals.get)},
			http.MethodPut: {protected: true, maxBody: maxGoalsBody, prepare: prepareGoals, handler: http.HandlerFunc(goals.put)},
		},
		"/api/steps": {
			http.MethodGet: {protected: true, handler: http.HandlerFunc(stepsDay.get)},
		},
		"/api/floors": {
			http.MethodGet: {protected: true, handler: http.HandlerFunc(metrics.floors)},
		},
		"/api/on-your-feet": {
			http.MethodGet: {protected: true, handler: http.HandlerFunc(metrics.onYourFeet)},
		},
		"/api/distance": {
			http.MethodGet: {protected: true, handler: http.HandlerFunc(metrics.distance)},
		},
		"/api/bests": {
			http.MethodGet: {protected: true, handler: http.HandlerFunc(metrics.bests)},
		},
		"/api/your-normal": {
			http.MethodGet: {protected: true, handler: http.HandlerFunc(yourNormal.get)},
		},
		"/api/breathing": {
			http.MethodGet: {protected: true, handler: http.HandlerFunc(metrics.breathing)},
		},
		"/api/check-ins": {
			http.MethodGet: {protected: true, handler: http.HandlerFunc(checkIns.get)},
		},
		"/api/check-ins/{date}": {
			http.MethodPut: {protected: true, maxBody: maxCheckInBody, prepare: prepareCheckIn, handler: http.HandlerFunc(checkIns.put)},
		},
		"/api/journal": {
			http.MethodGet: {protected: true, handler: http.HandlerFunc(journal.get)},
		},
		"/api/journal/{date}": {
			http.MethodPut: {protected: true, maxBody: maxJournalBody, quickBody: true, prepare: journal.preparePut, handler: http.HandlerFunc(journal.put)},
		},
		"/api/journal/effects": {
			http.MethodGet: {protected: true, handler: http.HandlerFunc(journal.effects)},
		},
		"/api/briefs": {
			http.MethodGet: {protected: true, only: auth.ClientApp, handler: http.HandlerFunc(dayBriefs.get)},
		},
		"/api/workouts/{clientId}": {
			http.MethodPut: {protected: true, maxBody: maxWorkoutBody, prepare: prepareWorkout, handler: http.HandlerFunc(workouts.put)},
		},
		"/api/notes": {
			http.MethodGet: {protected: true, handler: http.HandlerFunc(notes.get)},
		},
		"/api/sleep-plan": {
			http.MethodGet: {protected: true, handler: http.HandlerFunc(sleepPlan.get)},
			http.MethodPut: {protected: true, maxBody: maxSleepPlanBody, prepare: prepareSleepPlan, handler: http.HandlerFunc(sleepPlan.put)},
		},
		"/api/morning-summary": {
			http.MethodGet: {protected: true, handler: http.HandlerFunc(sleepPlan.morningSummary)},
		},
		"/api/wear-segments": {
			http.MethodGet: {protected: true, handler: http.HandlerFunc(metrics.wearSegments)},
		},
		"/api/regularity": {
			http.MethodGet: {protected: true, handler: http.HandlerFunc(metrics.regularity)},
		},
		"/api/vo2max": {
			http.MethodGet: {protected: true, handler: http.HandlerFunc(metrics.vo2max)},
		},
		"/api/habit-age": {
			http.MethodGet: {protected: true, handler: http.HandlerFunc(metrics.habitAge)},
		},
		"/api/ai/settings": {
			http.MethodGet:    {protected: true, only: auth.ClientApp, handler: http.HandlerFunc(assistant.getSettings)},
			http.MethodPut:    {protected: true, only: auth.ClientApp, maxBody: maxAIBody, quickBody: true, prepare: prepareAISettings, handler: http.HandlerFunc(assistant.putSettings)},
			http.MethodPatch:  {protected: true, only: auth.ClientApp, maxBody: maxAIBody, quickBody: true, prepare: prepareAISwitches, handler: http.HandlerFunc(assistant.patchSettings)},
			http.MethodDelete: {protected: true, only: auth.ClientApp, handler: http.HandlerFunc(assistant.deleteSettings)},
		},
		"/api/ai/test": {
			http.MethodPost: {protected: true, only: auth.ClientApp, handler: http.HandlerFunc(assistant.testSettings)},
		},
		"/api/ai/models": {
			http.MethodPost: {protected: true, only: auth.ClientApp, maxBody: maxAIBody, quickBody: true, prepare: prepareAIModels, handler: http.HandlerFunc(assistant.serviceModels)},
		},
		"/api/ai/chats": {
			http.MethodGet:    {protected: true, only: auth.ClientApp, handler: assistant.onceSettled(assistant.listChats)},
			http.MethodPost:   {protected: true, only: auth.ClientApp, maxBody: maxAIBody, quickBody: true, prepare: prepareAIQuestion, handler: assistant.onceSettled(assistant.askNew)},
			http.MethodDelete: {protected: true, only: auth.ClientApp, handler: assistant.onceSettled(assistant.deleteAllChats)},
		},
		"/api/ai/chats/{id}": {
			http.MethodGet:    {protected: true, only: auth.ClientApp, handler: assistant.onceSettled(assistant.getChat)},
			http.MethodDelete: {protected: true, only: auth.ClientApp, handler: assistant.onceSettled(assistant.deleteChat)},
		},
		"/api/ai/chats/{id}/messages": {
			http.MethodPost: {protected: true, only: auth.ClientApp, maxBody: maxAIBody, quickBody: true, prepare: prepareAIQuestion, handler: assistant.onceSettled(assistant.askMore)},
		},
		"/api/ai/messages/{id}/stop": {
			http.MethodPost: {protected: true, only: auth.ClientApp, handler: assistant.onceSettled(assistant.stop)},
		},
		"/api/ai/messages/{id}/retry": {
			http.MethodPost: {protected: true, only: auth.ClientApp, handler: assistant.onceSettled(assistant.retry)},
		},
		"/api/ai/messages/{id}/stream": {
			http.MethodGet: {protected: true, only: auth.ClientApp, handler: assistant.onceSettled(assistant.stream)},
		},
		"/api/ingest": {
			http.MethodPost: {protected: true, maxBody: maxIngestLargeBody, prepare: upload.prepare, handler: http.HandlerFunc(upload.serve)},
		},
		"/mcp": {
			http.MethodPost: {protected: true, only: auth.ClientMCP, maxBody: maxMCPBody, quickBody: true, charset: true,
				prepare: prepareMCP, handler: newMCPHandler(mcpTools, cfg.Version)},
		},
	}
	maps.Copy(routes, signIn.routes())

	guard := middleware.NewGuard(middleware.Guard{
		Devices:     devices,
		Policy:      policy,
		IPLimit:     middleware.NewLimiter(cfg.RateLimitPerMin, time.Minute, middleware.MaxIPKeys, now),
		DeviceLimit: middleware.NewLimiter(cfg.RateLimitPerDevicePerMin, time.Minute, middleware.MaxDeviceKeys, now),
		Slots:       middleware.NewSemaphore(cfg.MaxConcurrentBodyReads),
	})

	for _, byMethod := range routes {
		for method, entry := range byMethod {
			if entry.protected {
				entry.handler = guard.Protect(middleware.Rule{
					MaxBody: entry.maxBody, Prepare: entry.prepare, AnyClient: entry.anyClient,
					Only: entry.only, QuickBody: entry.quickBody, Charset: entry.charset,
				}, entry.handler)
				byMethod[method] = entry
			}
		}
	}

	var handler http.Handler = newRouter(routes)
	handler = middleware.Recover(nil)(handler)
	handler = middleware.Timeout(cfg.RequestTimeout, handler)
	handler = middleware.CORS(cfg.DashboardOrigins, handler)
	return &Mux{
		Handler: middleware.RequestLog(nil)(secureHeaders(handler)),
		routes:  routes, briefs: briefWriter, ai: assistant, background: background,
	}
}

// secureHeaders keeps health data out of shared caches and browsers on HTTPS.
func secureHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header := w.Header()
		header.Set("Cache-Control", "no-store")
		header.Set("Strict-Transport-Security", "max-age=31536000")
		header.Set("X-Content-Type-Options", "nosniff")
		next.ServeHTTP(w, r)
	})
}

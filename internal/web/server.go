// Package web serves the command center's HTML interface.
package web

import (
	"context"
	"embed"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"mime"
	"net/http"

	"github.com/dragonginger10/spacetraders-command-center/internal/actions"
	"github.com/dragonginger10/spacetraders-command-center/internal/automation"
	"github.com/dragonginger10/spacetraders-command-center/internal/bus"
	"github.com/dragonginger10/spacetraders-command-center/internal/config"
	"github.com/dragonginger10/spacetraders-command-center/internal/control"
	"github.com/dragonginger10/spacetraders-command-center/internal/engine"
	"github.com/dragonginger10/spacetraders-command-center/internal/fleet"
	"github.com/dragonginger10/spacetraders-command-center/internal/game"
	"github.com/dragonginger10/spacetraders-command-center/internal/history"
	"github.com/dragonginger10/spacetraders-command-center/internal/reset"
	"github.com/dragonginger10/spacetraders-command-center/internal/store"
	"github.com/dragonginger10/spacetraders-command-center/internal/tokens"
	"github.com/dragonginger10/spacetraders-command-center/internal/tunables"
	"github.com/dragonginger10/spacetraders-command-center/internal/version"
	"github.com/dragonginger10/spacetraders-command-center/internal/world"
)

//go:embed templates/*.html
var templateFS embed.FS

//go:embed static
var staticFS embed.FS

const genericError = "SpaceTraders could not be reached. Try again in a moment."

// Deps are the services the web server needs.
type Deps struct {
	Config    config.Config
	Onboarder *game.Onboarder
	Tokens    *tokens.Store
	Store     *store.Store
	Engine    engine.Engine
	Logger    *slog.Logger
	// State, Bus and History feed the live dashboard.
	State   *fleet.State
	Bus     *bus.Bus
	History *history.History
	// Actions, World and Control serve the ship page.
	// Departures is the live departure feed; nil means no stream.
	Departures DepartureFeed
	Actions    *actions.Service
	World      *world.World
	Control    *control.Control
	// Automation and Tunables serve the runner state line, the Fleet's Will
	// settings and Bind the Unbound. Either may be nil.
	Automation *automation.Engine
	Tunables   *tunables.Store
	// Herald sends the Settings test push. May be nil.
	Herald Herald
	// Reset reports a refused agent token for the banner on every page. May be nil.
	Reset *reset.Watcher
	// Closing is closed when the HTTP server begins shutting down; long-lived
	// streams end on it. May be nil.
	Closing <-chan struct{}
}

type server struct {
	Deps
	pages map[string]*template.Template
	// partials renders the fragments sent over SSE.
	partials *template.Template
}

// view is the data every page template receives.
type view struct {
	Title string
	User  string
	// Version is the running release, shown under the user.
	Version string
	// Nav names the current nav item: "sanctum", "pacts", "bazaar", "orrery",
	// "chronicle", "annals", "settings", or "" for none.
	Nav string
	// Paused shows the pause banner under the header.
	Paused bool
	// Refused shows the refused-token banner: SpaceTraders refused the stored
	// agent token.
	Refused bool
	Data    any
}

// navLink is one header nav item.
type navLink struct {
	Href, Name string
	Current    bool
}

func navItem(current, key, href, name string) navLink {
	return navLink{Href: href, Name: name, Current: current == key}
}

// Go's built-in MIME table lacks woff2; the host's may too.
func init() {
	if err := mime.AddExtensionType(".woff2", "font/woff2"); err != nil {
		panic(fmt.Sprintf("web: register woff2 type: %v", err))
	}
}

// New builds the HTTP handler. It panics if the embedded templates do not parse.
func New(d Deps) http.Handler {
	if d.Engine == nil {
		d.Engine = engine.Noop{}
	}
	s := &server{Deps: d, pages: map[string]*template.Template{}}
	funcs := templateFuncs()
	for _, p := range []string{"setup", "overview", "settings", "contracts", "log", "ship", "history", "markets", "good", "route", "map", "shipyards", "shiptype", "changelog", "factions", "faction", "galaxy", "galaxymap", "agents", "departures"} {
		t, err := template.New(p).Funcs(funcs).ParseFS(templateFS, "templates/layout.html", "templates/partials.html", "templates/"+p+".html")
		if err != nil {
			panic(fmt.Sprintf("web: parse template %s: %v", p, err))
		}
		s.pages[p] = t
	}
	var err error
	s.partials, err = template.New("partials").Funcs(funcs).ParseFS(templateFS, "templates/partials.html")
	if err != nil {
		panic(fmt.Sprintf("web: parse partials: %v", err))
	}
	static, err := fs.Sub(staticFS, "static")
	if err != nil {
		panic(fmt.Sprintf("web: static files: %v", err))
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServerFS(static)))
	mux.HandleFunc("GET /{$}", s.overview)
	mux.HandleFunc("GET /contracts", s.contracts)
	mux.HandleFunc("POST /contracts/{id}/accept", s.contractAct(func(ctx context.Context, id string) (actions.Result, error) {
		return s.Actions.Accept(ctx, id)
	}))
	mux.HandleFunc("POST /contracts/{id}/fulfill", s.contractAct(func(ctx context.Context, id string) (actions.Result, error) {
		return s.Actions.Fulfill(ctx, id)
	}))
	mux.HandleFunc("GET /markets", s.markets)
	mux.HandleFunc("GET /markets/{waypoint}/{good}", s.good)
	mux.HandleFunc("GET /routes/{good}/{from}/{to}", s.route)
	mux.HandleFunc("GET /shipyards", s.shipyards)
	mux.HandleFunc("GET /shipyards/{type}", s.shiptype)
	mux.HandleFunc("GET /agents", s.agents)
	mux.HandleFunc("GET /departures", s.departuresPage)
	mux.HandleFunc("GET /departures/stream", s.departureStream)
	mux.HandleFunc("GET /factions", s.factions)
	mux.HandleFunc("GET /factions/{symbol}", s.faction)
	mux.HandleFunc("GET /galaxy", s.galaxy)
	mux.HandleFunc("GET /galaxy/map", s.galaxyMap)
	mux.HandleFunc("GET /galaxy/system/{symbol}", s.galaxySystem)
	mux.HandleFunc("GET /map", s.orrery)
	mux.HandleFunc("GET /log", s.logPage)
	mux.HandleFunc("GET /log/rows", s.logRows)
	mux.HandleFunc("GET /history", s.historyPage)
	mux.HandleFunc("GET /ships/{symbol}", s.shipPage)
	mux.HandleFunc("GET /ships/{symbol}/panels", s.shipPanelsOOB)
	mux.HandleFunc("POST /ships/{symbol}/mode", s.shipMode)
	mux.HandleFunc("POST /ships/{symbol}/role", s.shipRole)
	mux.HandleFunc("POST /ships/{symbol}/act/{action}", s.shipAct)
	mux.HandleFunc("POST /fleet/pause", s.fleetPause(true))
	mux.HandleFunc("POST /fleet/resume", s.fleetPause(false))
	mux.HandleFunc("POST /fleet/assign", s.fleetAssign)
	mux.HandleFunc("GET /events", s.events)
	mux.HandleFunc("GET /setup", s.setupGet)
	mux.HandleFunc("POST /setup", s.setupPost)
	mux.HandleFunc("GET /settings", s.settingsGet)
	mux.HandleFunc("GET /changelog", s.changelogPage)
	mux.HandleFunc("POST /settings/tokens", s.settingsTokens)
	mux.HandleFunc("POST /settings/xmpp", s.settingsXMPP)
	mux.HandleFunc("POST /settings/xmpp/test", s.settingsXMPPTest)
	mux.HandleFunc("POST /settings/defaults", s.settingsDefaults)
	mux.HandleFunc("POST /settings/automation", s.settingsAutomation)
	mux.HandleFunc("POST /settings/wipe", s.settingsWipe)

	return noFraming(s.recoverer(s.requireAuth(s.sameOrigin(mux))))
}

// noFraming forbids other sites from framing any page (clickjacking).
func noFraming(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Content-Security-Policy", "frame-ancestors 'none'")
		next.ServeHTTP(w, r)
	})
}

// render writes a page. Template errors are logged without request data.
func (s *server) render(w http.ResponseWriter, r *http.Request, page, title, nav string, data any) {
	s.renderStatus(w, r, http.StatusOK, page, title, nav, data)
}

// renderStatus writes a page with the given status code.
func (s *server) renderStatus(w http.ResponseWriter, r *http.Request, code int, page, title, nav string, data any) {
	buf := new(bufferedWriter)
	v := view{Title: title, User: s.user(r), Version: version.Version, Nav: nav, Paused: s.paused(r.Context()), Refused: s.refused(r.Context()), Data: data}
	if err := s.pages[page].ExecuteTemplate(buf, "layout", v); err != nil {
		s.Logger.Error("render failed", "page", page, "err", err)
		http.Error(w, "Something went wrong.", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(code)
	_, _ = w.Write(buf.b)
}

type bufferedWriter struct{ b []byte }

func (b *bufferedWriter) Write(p []byte) (int, error) { b.b = append(b.b, p...); return len(p), nil }

// ready is the setup gate: it redirects to /setup and reports false when
// onboarding has not finished.
func (s *server) ready(w http.ResponseWriter, r *http.Request) bool {
	ready, err := s.Tokens.Ready(r.Context())
	if err != nil {
		s.Logger.Error("setup check failed", "err", err)
		http.Error(w, "Something went wrong.", http.StatusInternalServerError)
		return false
	}
	if ready {
		return true
	}
	http.Redirect(w, r, "/setup", http.StatusSeeOther)
	return false
}

func (s *server) recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				// Log only the type: a panic value could carry request data.
				s.Logger.Error("handler panic", "path", r.URL.Path, "type", fmt.Sprintf("%T", v))
				http.Error(w, "Something went wrong.", http.StatusInternalServerError)
			}
		}()
		next.ServeHTTP(w, r)
	})
}

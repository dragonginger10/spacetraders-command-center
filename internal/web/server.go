// Package web serves the command center's HTML interface.
package web

import (
	"embed"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"mime"
	"net/http"
	"time"

	"github.com/dragonginger10/spacetraders-command-center/internal/bus"
	"github.com/dragonginger10/spacetraders-command-center/internal/config"
	"github.com/dragonginger10/spacetraders-command-center/internal/engine"
	"github.com/dragonginger10/spacetraders-command-center/internal/fleet"
	"github.com/dragonginger10/spacetraders-command-center/internal/game"
	"github.com/dragonginger10/spacetraders-command-center/internal/history"
	"github.com/dragonginger10/spacetraders-command-center/internal/stapi"
	"github.com/dragonginger10/spacetraders-command-center/internal/store"
	"github.com/dragonginger10/spacetraders-command-center/internal/tokens"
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
	// Client is used for the overview's live agent read. It must send through the dispatcher.
	Client *stapi.ClientWithResponses
	Tokens *tokens.Store
	Store  *store.Store
	Engine engine.Engine
	Logger *slog.Logger
	// State, Bus and History feed the live dashboard.
	State   *fleet.State
	Bus     *bus.Bus
	History *history.History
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
	// Nav names the current nav item: "sanctum", "pacts", "chronicle",
	// "settings", or "" for none.
	Nav  string
	Data any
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
	for _, p := range []string{"setup", "overview", "settings"} {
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
	mux.HandleFunc("GET /events", s.events)
	mux.HandleFunc("GET /setup", s.setupGet)
	mux.HandleFunc("POST /setup", s.setupPost)
	mux.HandleFunc("GET /settings", s.settingsGet)
	mux.HandleFunc("POST /settings/tokens", s.settingsTokens)
	mux.HandleFunc("POST /settings/defaults", s.settingsDefaults)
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
	buf := new(bufferedWriter)
	v := view{Title: title, User: s.user(r), Nav: nav, Data: data}
	if err := s.pages[page].ExecuteTemplate(buf, "layout", v); err != nil {
		s.Logger.Error("render failed", "page", page, "err", err)
		http.Error(w, "Something went wrong.", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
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

func commas(n int64) string {
	neg := n < 0
	if neg {
		n = -n
	}
	s := fmt.Sprintf("%d", n)
	var out []byte
	for i, c := range []byte(s) {
		if i > 0 && (len(s)-i)%3 == 0 {
			out = append(out, ',')
		}
		out = append(out, c)
	}
	if neg {
		return "-" + string(out)
	}
	return string(out)
}

const liveTimeout = 10 * time.Second

package web

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/dragonginger10/spacetraders-command-center/internal/game"
)

type setupData struct {
	Locked bool
	// Undecryptable means saved tokens exist that the current key cannot open.
	Undecryptable bool
	KeyFile       string
	Errors        map[string]string
	General       string
	Callsign      string
	Faction       string
	Factions      []string
}

func (s *server) setupPage(r *http.Request, callsign, faction string) setupData {
	ctx := r.Context()
	if callsign == "" {
		callsign, _ = s.Store.Q.GetSetting(ctx, "default_callsign")
	}
	if faction == "" {
		faction, _ = s.Store.Q.GetSetting(ctx, "default_faction")
	}
	if faction == "" {
		faction = "COSMIC"
	}
	return setupData{
		Locked: s.Tokens.Locked(), Undecryptable: s.Tokens.Undecryptable(ctx), KeyFile: s.Config.KeyFile, Errors: map[string]string{},
		Callsign: callsign, Faction: faction, Factions: game.Factions,
	}
}

func (s *server) setupGet(w http.ResponseWriter, r *http.Request) {
	ready, err := s.Tokens.Ready(r.Context())
	if err != nil {
		s.Logger.Error("setup check failed", "err", err)
		http.Error(w, "Something went wrong.", http.StatusInternalServerError)
		return
	}
	if ready {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	s.render(w, r, "setup", "Bind Your Sigil", "", s.setupPage(r, "", ""))
}

func (s *server) setupPost(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Bad form.", http.StatusBadRequest)
		return
	}
	data := s.setupPage(r, r.PostFormValue("callsign"), r.PostFormValue("faction"))
	if data.Locked {
		s.render(w, r, "setup", "Bind Your Sigil", "", data)
		return
	}
	ctx, cancel := detached(r)
	defer cancel()
	_, err := s.Onboarder.Onboard(ctx, game.OnboardInput{
		AccountToken: r.PostFormValue("account_token"),
		AgentToken:   r.PostFormValue("agent_token"),
		Callsign:     r.PostFormValue("callsign"),
		Faction:      r.PostFormValue("faction"),
	})
	var fe *game.FormError
	switch {
	case err == nil:
		s.startEngine(r)
		http.Redirect(w, r, "/", http.StatusSeeOther)
	case errors.Is(err, game.ErrAlreadyOnboarded):
		http.Redirect(w, r, "/", http.StatusSeeOther)
	case errors.As(err, &fe):
		data.Errors[fe.Field] = fe.Message
		s.render(w, r, "setup", "Bind Your Sigil", "", data)
	default:
		s.Logger.Error("setup failed", "err", err)
		data.General = genericError
		s.render(w, r, "setup", "Bind Your Sigil", "", data)
	}
}

func (s *server) startEngine(r *http.Request) {
	if err := s.Engine.Start(context.WithoutCancel(r.Context())); err != nil {
		s.Logger.Error("engine start failed", "err", err)
	}
}

// onboardTimeout bounds token-changing work that runs detached from the request.
const onboardTimeout = 60 * time.Second

// detached returns a context that ignores the request's cancellation. Once
// /register has reached SpaceTraders the new agent token must be stored even if
// the browser goes away, or it is lost for good.
func detached(r *http.Request) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(r.Context()), onboardTimeout)
}

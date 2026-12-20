package web

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/dragonginger10/spacetraders-command-center/internal/game"
	"github.com/dragonginger10/spacetraders-command-center/internal/tokens"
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
	// ResetFailed is the plain message of a failed re-registration after a reset.
	ResetFailed string
	// ResetWaiting means a reset is still registering again, retrying while
	// the server does not answer.
	ResetWaiting bool
	// HasAccount means an account token is stored, so the field may stay blank.
	HasAccount bool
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
	resetFailed, _ := s.Store.Q.GetSetting(ctx, game.SettingResetFailed)
	pending, _ := s.Store.Q.GetSetting(ctx, game.SettingResetPending)
	_, accErr := s.Tokens.Get(ctx, tokens.Account)
	return setupData{
		Locked: s.Tokens.Locked(), Undecryptable: s.Tokens.Undecryptable(ctx), KeyFile: s.Config.KeyFile, Errors: map[string]string{},
		Callsign: callsign, Faction: faction, Factions: game.Factions,
		ResetFailed: resetFailed, ResetWaiting: pending == "1" && resetFailed == "",
		HasAccount: accErr == nil,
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
		s.clearResetFlags(ctx)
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

// clearResetFlags drops the notices a failed reset left once setup succeeds.
func (s *server) clearResetFlags(ctx context.Context) {
	for _, k := range []string{game.SettingResetFailed, game.SettingResetPending} {
		if err := s.Store.Q.DeleteSetting(ctx, k); err != nil {
			s.Logger.Warn("clear setting failed", "key", k, "err", err)
		}
	}
}

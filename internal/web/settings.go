package web

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/dragonginger10/spacetraders-command-center/internal/dispatch"
	"github.com/dragonginger10/spacetraders-command-center/internal/game"
	"github.com/dragonginger10/spacetraders-command-center/internal/store/db"
)

type settingsData struct {
	Callsign string
	// DefaultCallsign and DefaultFaction prefill the defaults form.
	DefaultCallsign, DefaultFaction string
	Factions                        []string
	Errors                          map[string]string
	Done                            map[string]string
	General                         string
	// Will is the Fleet's Will form; nil means load it from the store.
	Will *willView
	// WillMissing replaces the form when there are no tunables to edit.
	WillMissing string
	// Bind is the Bind the Unbound result.
	Bind resultView
	// Herald is The Heralds section's status.
	Herald heraldView
	// Account is the Account section; nil when there is no game cache.
	Account *accountView
}

type accountView struct {
	Email, Created, Error string
}

const accountFailed = "Could not read your account."

// accountView fetches the Account section.
func (s *server) accountView(ctx context.Context) *accountView {
	a, err := s.World.Account(dispatch.WithPriority(ctx, dispatch.Manual))
	if err != nil {
		s.Logger.Warn("settings: read account failed", "err", err)
		return &accountView{Error: accountFailed}
	}
	v := &accountView{Email: a.Email, Created: a.CreatedAt}
	if t, err := time.Parse(time.RFC3339, a.CreatedAt); err == nil {
		v.Created = t.UTC().Format("2 January 2006")
	}
	return v
}

func newSettingsData() settingsData {
	return settingsData{Errors: map[string]string{}, Done: map[string]string{}}
}

func (s *server) renderSettings(w http.ResponseWriter, r *http.Request, d settingsData) {
	if row, err := s.Store.Q.GetAgent(r.Context()); err == nil {
		d.Callsign = row.Symbol
	}
	ctx := r.Context()
	d.Factions = game.Factions
	if s.World != nil {
		d.Account = s.accountView(ctx)
	}
	if d.DefaultCallsign == "" {
		d.DefaultCallsign, _ = s.Store.Q.GetSetting(ctx, "default_callsign")
	}
	if d.DefaultFaction == "" {
		d.DefaultFaction, _ = s.Store.Q.GetSetting(ctx, "default_faction")
	}
	if d.DefaultFaction == "" {
		d.DefaultFaction = game.Factions[0]
	}
	switch {
	case s.Tunables == nil:
		d.Will, d.WillMissing = nil, msgWillMissing
	case d.Will == nil:
		d.Will = s.loadWill(ctx)
	}
	d.Herald = s.heraldView(ctx)
	s.render(w, r, "settings", "Settings", "settings", d)
}

func (s *server) settingsGet(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r) {
		return
	}
	s.renderSettings(w, r, newSettingsData())
}

// settingsTokens replaces the account and/or agent token. Empty fields are skipped.
func (s *server) settingsTokens(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r) {
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Bad form.", http.StatusBadRequest)
		return
	}
	ctx, cancel := detached(r)
	defer cancel()
	d := newSettingsData()
	account, agent := r.PostFormValue("account_token"), r.PostFormValue("agent_token")
	if account == "" && agent == "" {
		d.General = "Paste a token to replace."
	}
	if account != "" {
		s.apply(ctx, &d, "account_token", "Account token replaced.", func(ctx context.Context) error {
			return s.Onboarder.ReplaceAccountToken(ctx, account)
		})
	}
	if agent != "" {
		var before string
		if row, err := s.Store.Q.GetAgent(ctx); err == nil {
			before = row.Symbol
		}
		s.apply(ctx, &d, "agent_token", "Agent token replaced.", func(ctx context.Context) error {
			info, err := s.Onboarder.ReplaceAgentToken(ctx, agent)
			if err == nil && info.Symbol != before {
				s.restartFresh(ctx)
			}
			return err
		})
	}
	s.renderSettings(w, r, d)
}

// restartFresh stops the engine, drops the old agent's cached state, and
// starts the engine again for the new agent.
func (s *server) restartFresh(ctx context.Context) {
	if err := s.Engine.Stop(ctx); err != nil {
		s.Logger.Error("engine stop failed", "err", err)
		return
	}
	s.State.Reset()
	if err := s.Engine.Start(context.WithoutCancel(ctx)); err != nil {
		s.Logger.Error("engine start failed", "err", err)
	}
}

// settingsDefaults saves the callsign and faction that prefill setup.
func (s *server) settingsDefaults(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w, r) {
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Bad form.", http.StatusBadRequest)
		return
	}
	d := newSettingsData()
	d.DefaultCallsign, d.DefaultFaction = r.PostFormValue("callsign"), r.PostFormValue("faction")
	callsign, faction, ferr := game.ValidateDefaults(d.DefaultCallsign, d.DefaultFaction)
	if ferr != nil {
		d.Errors[ferr.Field] = ferr.Message
		s.renderSettings(w, r, d)
		return
	}
	ctx := r.Context()
	for k, v := range map[string]string{"default_callsign": callsign, "default_faction": faction} {
		if err := s.Store.Q.PutSetting(ctx, db.PutSettingParams{Key: k, Value: v}); err != nil {
			s.Logger.Error("save default failed", "key", k, "err", err)
			d.General = "Something went wrong."
			s.renderSettings(w, r, d)
			return
		}
	}
	d.DefaultCallsign, d.DefaultFaction = callsign, faction
	d.Done["defaults"] = "Defaults saved."
	s.renderSettings(w, r, d)
}

func (s *server) apply(ctx context.Context, d *settingsData, field, okMsg string, fn func(context.Context) error) {
	err := fn(ctx)
	var fe *game.FormError
	switch {
	case err == nil:
		d.Done[field] = okMsg
	case errors.As(err, &fe):
		d.Errors[fe.Field] = fe.Message
	default:
		s.Logger.Error("replace token failed", "field", field, "err", err)
		d.Errors[field] = genericError
	}
}

// settingsWipe stops the engine, deletes the tokens and agent row, and returns
// to setup. It needs the confirm box ticked.
func (s *server) settingsWipe(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Bad form.", http.StatusBadRequest)
		return
	}
	if r.PostFormValue("confirm") != "yes" {
		d := newSettingsData()
		d.Errors["confirm"] = "Tick the box to confirm."
		s.renderSettings(w, r, d)
		return
	}
	ctx := context.WithoutCancel(r.Context())
	// Stop first so nothing runs against tokens that are about to vanish.
	if err := s.Engine.Stop(ctx); err != nil {
		s.Logger.Error("engine stop failed", "err", err)
	} else {
		// Drop the old agent's cache so a new registration starts clean.
		s.State.Reset()
	}
	if err := s.Onboarder.Wipe(ctx); err != nil {
		s.Logger.Error("wipe failed", "err", err)
		http.Error(w, "Could not wipe the stored tokens.", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, "/setup", http.StatusSeeOther)
}

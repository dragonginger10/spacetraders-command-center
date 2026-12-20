// Package game holds SpaceTraders domain services built on the API client.
package game

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/dragonginger10/spacetraders-command-center/internal/dispatch"
	"github.com/dragonginger10/spacetraders-command-center/internal/secret"
	"github.com/dragonginger10/spacetraders-command-center/internal/stapi"
	"github.com/dragonginger10/spacetraders-command-center/internal/store"
	"github.com/dragonginger10/spacetraders-command-center/internal/store/db"
	"github.com/dragonginger10/spacetraders-command-center/internal/tokens"
)

// Settings that record reset and token trouble.
const (
	// SettingRefusedFlag marks a refused stored agent token.
	SettingRefusedFlag = "agent_token_refused"
	// SettingResetFailed holds the plain message of a failed re-registration
	// after a server reset.
	SettingResetFailed = "reset_failed"
	// SettingResetPending marks a reset whose data was cleared but whose new
	// agent is not registered yet.
	SettingResetPending = "reset_pending"
)

const (
	defaultFaction     = "COSMIC"
	codeSymbolTaken    = 4111
	rejectedAgentToken = "That agent token was rejected by SpaceTraders."
)

// OnboardInput is the raw setup form.
type OnboardInput struct {
	AccountToken, AgentToken string
	Callsign, Faction        string
}

// AgentInfo describes the onboarded agent.
type AgentInfo struct {
	Symbol, Faction, Headquarters string
	Credits                       int64
}

// ErrAlreadyOnboarded is returned by Onboard when an agent token is already stored.
var ErrAlreadyOnboarded = errors.New("setup is already complete")

// FormError is a user-fixable problem tied to a form field. Its message never
// contains token text.
type FormError struct {
	Field   string
	Message string
}

func (e *FormError) Error() string { return e.Field + ": " + e.Message }

// Onboarder registers or adopts an agent and stores its tokens.
type Onboarder struct {
	c   *stapi.ClientWithResponses
	t   *tokens.Store
	s   *store.Store
	log *slog.Logger
	mu  sync.Mutex
}

// NewOnboarder returns an Onboarder.
func NewOnboarder(c *stapi.ClientWithResponses, t *tokens.Store, s *store.Store, log *slog.Logger) *Onboarder {
	return &Onboarder{c: c, t: t, s: s, log: log}
}

// Onboard validates the form, registers a new agent or adopts the one behind
// AgentToken, and stores tokens, the agent row and default settings. Calls are
// serialized so a double-submitted form registers at most once.
func (o *Onboarder) Onboard(ctx context.Context, in OnboardInput) (AgentInfo, error) {
	o.mu.Lock()
	defer o.mu.Unlock()

	// A concurrent or repeated submit finds setup already done.
	ready, err := o.t.Ready(ctx)
	if err != nil {
		return AgentInfo{}, fmt.Errorf("check setup: %w", err)
	}
	if ready {
		return AgentInfo{}, ErrAlreadyOnboarded
	}

	account, err := o.accountToken(ctx, in.AccountToken)
	if err != nil {
		return AgentInfo{}, err
	}
	var agentTok secret.Secret
	if strings.TrimSpace(in.AgentToken) != "" {
		if agentTok, err = tokens.Normalize(in.AgentToken); err != nil {
			return AgentInfo{}, malformed("agent_token")
		}
	}
	callsign, faction, ferr := ValidateDefaults(in.Callsign, in.Faction)
	if ferr != nil {
		return AgentInfo{}, ferr
	}

	resetDate, err := o.resetDate(ctx)
	if err != nil {
		return AgentInfo{}, err
	}

	var info AgentInfo
	registered := agentTok == ""
	if !registered {
		if info, err = o.fetchAgent(ctx, agentTok); err != nil {
			return AgentInfo{}, err
		}
	} else {
		if info, agentTok, err = o.register(ctx, account, callsign, faction); err != nil {
			return AgentInfo{}, err
		}
	}

	// The agent token goes first: after a fresh /register it exists nowhere else.
	if err := o.t.Put(ctx, tokens.Agent, agentTok); err != nil {
		if registered {
			o.log.Error("agent registered but token could not be stored", "agent", info.Symbol, "err", err)
		}
		return AgentInfo{}, fmt.Errorf("save agent token: %w", err)
	}
	if err := o.t.Put(ctx, tokens.Account, account); err != nil {
		return AgentInfo{}, fmt.Errorf("save account token: %w", err)
	}
	if err := o.putAgent(ctx, info, resetDate, time.Now().UTC()); err != nil {
		return AgentInfo{}, err
	}
	for k, v := range map[string]string{"default_callsign": callsign, "default_faction": faction} {
		if err := o.s.Q.PutSetting(ctx, db.PutSettingParams{Key: k, Value: v}); err != nil {
			return AgentInfo{}, fmt.Errorf("save setting %s: %w", k, err)
		}
	}
	return info, nil
}

// Reregister registers a new agent with the stored account token after a server
// reset, using the default callsign and faction. An empty default callsign falls
// back to fallbackCallsign, an empty default faction to COSMIC. It stores the
// agent token, then the agent row with the server's current reset date, and
// clears the refused-token flag. A refused registration is a *FormError. If an
// agent token is already stored, as when JP finished /setup while a retry
// waited, it registers nothing and returns ErrAlreadyOnboarded.
func (o *Onboarder) Reregister(ctx context.Context, fallbackCallsign string) (AgentInfo, error) {
	o.mu.Lock()
	defer o.mu.Unlock()

	ready, err := o.t.Ready(ctx)
	if err != nil {
		return AgentInfo{}, fmt.Errorf("check setup: %w", err)
	}
	if ready {
		return AgentInfo{}, ErrAlreadyOnboarded
	}
	account, err := o.t.Get(ctx, tokens.Account)
	if errors.Is(err, tokens.ErrNotFound) {
		return AgentInfo{}, &FormError{Field: "account_token", Message: "No account token is stored."}
	}
	if err != nil {
		return AgentInfo{}, fmt.Errorf("read account token: %w", err)
	}
	callsign, _ := o.s.Q.GetSetting(ctx, "default_callsign")
	if strings.TrimSpace(callsign) == "" {
		callsign = fallbackCallsign
	}
	faction, _ := o.s.Q.GetSetting(ctx, "default_faction")
	callsign, faction, ferr := ValidateDefaults(callsign, faction)
	if ferr != nil {
		return AgentInfo{}, ferr
	}
	// Read the reset date first so a failure here cannot lose a fresh token.
	resetDate, err := o.resetDate(ctx)
	if err != nil {
		return AgentInfo{}, err
	}
	info, agentTok, err := o.register(ctx, account, callsign, faction)
	if err != nil {
		return AgentInfo{}, err
	}
	if err := o.t.Put(ctx, tokens.Agent, agentTok); err != nil {
		o.log.Error("agent registered but token could not be stored", "agent", info.Symbol, "err", err)
		return AgentInfo{}, fmt.Errorf("save agent token: %w", err)
	}
	if err := o.putAgent(ctx, info, resetDate, time.Now().UTC()); err != nil {
		return AgentInfo{}, err
	}
	o.clearSetting(ctx, SettingRefusedFlag)
	return info, nil
}

// Factions lists the factions an agent can register with.
var Factions = []string{"COSMIC", "VOID", "GALACTIC", "QUANTUM", "DOMINION"}

// ValidateDefaults normalizes and checks a callsign and faction. An empty
// faction becomes the default. It returns a *FormError naming the bad field.
func ValidateDefaults(callsign, faction string) (string, string, *FormError) {
	callsign = strings.ToUpper(strings.TrimSpace(callsign))
	if n := utf8.RuneCountInString(callsign); n < 3 || n > 14 {
		return "", "", &FormError{Field: "callsign", Message: "Callsign must be 3 to 14 characters."}
	}
	faction = strings.ToUpper(strings.TrimSpace(faction))
	if faction == "" {
		faction = defaultFaction
	}
	if !slices.Contains(Factions, faction) {
		return "", "", &FormError{Field: "faction", Message: "Choose a faction from the list."}
	}
	return callsign, faction, nil
}

// ReplaceAgentToken validates a new agent token against the API and, if
// accepted, stores it and refreshes the agent row.
func (o *Onboarder) ReplaceAgentToken(ctx context.Context, raw string) (AgentInfo, error) {
	o.mu.Lock()
	defer o.mu.Unlock()

	tok, err := tokens.Normalize(raw)
	if err != nil {
		if strings.TrimSpace(raw) == "" {
			return AgentInfo{}, &FormError{Field: "agent_token", Message: "Paste your agent token."}
		}
		return AgentInfo{}, malformed("agent_token")
	}
	info, err := o.fetchAgent(ctx, tok)
	if err != nil {
		return AgentInfo{}, err
	}
	resetDate, err := o.resetDate(ctx)
	if err != nil {
		return AgentInfo{}, err
	}
	if err := o.t.Put(ctx, tokens.Agent, tok); err != nil {
		return AgentInfo{}, fmt.Errorf("save agent token: %w", err)
	}
	registered := time.Now().UTC()
	if row, err := o.s.Q.GetAgent(ctx); err == nil && row.Symbol == info.Symbol {
		registered = row.RegisteredAt
	}
	if err := o.putAgent(ctx, info, resetDate, registered); err != nil {
		return AgentInfo{}, err
	}
	o.clearSetting(ctx, SettingRefusedFlag)
	return info, nil
}

// ReplaceAccountToken stores a new account token. It makes no API call:
// account tokens can only be tested by registering, which creates an agent.
func (o *Onboarder) ReplaceAccountToken(ctx context.Context, raw string) error {
	o.mu.Lock()
	defer o.mu.Unlock()

	tok, err := tokens.Normalize(raw)
	if err != nil {
		if strings.TrimSpace(raw) == "" {
			return &FormError{Field: "account_token", Message: "Paste your account token."}
		}
		return malformed("account_token")
	}
	if err := o.t.Put(ctx, tokens.Account, tok); err != nil {
		return fmt.Errorf("save account token: %w", err)
	}
	return nil
}

// accountToken normalizes the pasted account token. A blank field falls back to
// the stored account token, which survives a server reset.
func (o *Onboarder) accountToken(ctx context.Context, raw string) (secret.Secret, error) {
	tok, err := tokens.Normalize(raw)
	if err == nil {
		return tok, nil
	}
	if strings.TrimSpace(raw) != "" {
		return "", malformed("account_token")
	}
	stored, gerr := o.t.Get(ctx, tokens.Account)
	if gerr == nil {
		return stored, nil
	}
	return "", &FormError{Field: "account_token", Message: "Paste your account token."}
}

// clearSetting deletes a setting; failure is logged because the setting is only
// a notice.
func (o *Onboarder) clearSetting(ctx context.Context, key string) {
	if err := o.s.Q.DeleteSetting(ctx, key); err != nil {
		o.log.Warn("clear setting failed", "key", key, "err", err)
	}
}

func malformed(field string) *FormError {
	return &FormError{Field: field, Message: "That token contains spaces or line breaks. Paste just the token."}
}

func (o *Onboarder) resetDate(ctx context.Context) (string, error) {
	resp, err := o.c.GetStatusWithResponse(dispatch.WithPriority(ctx, dispatch.Manual))
	if err != nil {
		return "", fmt.Errorf("get server status: %w", err)
	}
	if resp.JSON200 == nil {
		return "", fmt.Errorf("get server status: unexpected status %d", resp.StatusCode())
	}
	return resp.JSON200.ResetDate, nil
}

func (o *Onboarder) fetchAgent(ctx context.Context, tok secret.Secret) (AgentInfo, error) {
	ctx = dispatch.WithPriority(dispatch.WithToken(ctx, tok), dispatch.Manual)
	resp, err := o.c.GetMyAgentWithResponse(ctx)
	if err != nil {
		return AgentInfo{}, fmt.Errorf("check agent token: %w", err)
	}
	if resp.StatusCode() == http.StatusUnauthorized {
		return AgentInfo{}, &FormError{Field: "agent_token", Message: rejectedAgentToken}
	}
	if resp.JSON200 == nil {
		return AgentInfo{}, fmt.Errorf("check agent token: unexpected status %d", resp.StatusCode())
	}
	d := resp.JSON200.Data
	return AgentInfo{Symbol: d.Symbol, Faction: d.StartingFaction, Headquarters: d.Headquarters, Credits: d.Credits}, nil
}

func (o *Onboarder) register(ctx context.Context, account secret.Secret, callsign, faction string) (AgentInfo, secret.Secret, error) {
	ctx = dispatch.WithPriority(dispatch.WithToken(ctx, account), dispatch.Manual)
	resp, err := o.c.RegisterWithResponse(ctx, stapi.RegisterJSONRequestBody{
		Symbol:  callsign,
		Faction: stapi.RegisterJSONBodyFaction(faction),
	})
	if err != nil {
		return AgentInfo{}, "", fmt.Errorf("register agent: %w", err)
	}
	if resp.JSON201 != nil {
		d := resp.JSON201.Data
		a := d.Agent
		return AgentInfo{Symbol: a.Symbol, Faction: a.StartingFaction, Headquarters: a.Headquarters, Credits: a.Credits},
			secret.Secret(d.Token), nil
	}
	msg, code := apiError(resp.Body)
	// A server error says nothing about the form: it is transient.
	if msg == "" || resp.StatusCode() >= http.StatusInternalServerError {
		return AgentInfo{}, "", fmt.Errorf("register agent: unexpected status %d", resp.StatusCode())
	}
	field := "account_token"
	if code == codeSymbolTaken {
		field = "callsign"
	}
	return AgentInfo{}, "", &FormError{Field: field, Message: msg}
}

func (o *Onboarder) putAgent(ctx context.Context, info AgentInfo, resetDate string, registered time.Time) error {
	err := o.s.Q.PutAgent(ctx, db.PutAgentParams{
		Symbol: info.Symbol, Faction: info.Faction, Headquarters: info.Headquarters,
		ResetDate: resetDate, RegisteredAt: registered,
	})
	if err != nil {
		return fmt.Errorf("save agent: %w", err)
	}
	return nil
}

// apiError extracts message and code from {"error":{"message","code"}}.
func apiError(body []byte) (string, int) {
	var e struct {
		Error struct {
			Message string `json:"message"`
			Code    int    `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &e); err != nil {
		return "", 0
	}
	return e.Error.Message, e.Error.Code
}

// Wipe deletes both tokens and the agent row. It is serialized with Onboard
// and the token replacements.
func (o *Onboarder) Wipe(ctx context.Context) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if err := o.t.Wipe(ctx); err != nil {
		return fmt.Errorf("wipe: %w", err)
	}
	return nil
}

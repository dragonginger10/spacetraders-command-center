package world

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/dragonginger10/spacetraders-command-center/internal/stapi"
)

// reputationTTL is how long the agent's reputation is served from memory.
const reputationTTL = 5 * time.Minute

// FactionTrait is one trait of a faction.
type FactionTrait struct {
	Symbol, Name, Description string
}

// Faction is one faction of the game.
type Faction struct {
	Symbol, Name, Description, Headquarters string
	Traits                                  []FactionTrait
	Recruiting                              bool
}

// Factions returns every faction, fetching all pages the first time and
// serving them from memory until restart.
func (w *World) Factions(ctx context.Context) ([]Faction, error) {
	defer w.locks.lock("factions")()
	if w.factions != nil {
		return slices.Clone(w.factions), nil
	}
	all := []Faction{}
	for page := 1; ; page++ {
		p, limit := page, pageLimit
		resp, err := w.o.Client.GetFactionsWithResponse(ctx, &stapi.GetFactionsParams{Page: &p, Limit: &limit})
		if err != nil {
			return nil, fmt.Errorf("fetch factions: %w", err)
		}
		if err := check(resp.StatusCode(), resp.Body); err != nil {
			return nil, err
		}
		got, total, err := decodeFactionPage(resp.Body)
		if err != nil {
			return nil, err
		}
		all = append(all, got...)
		if len(got) == 0 || len(all) >= total {
			break
		}
	}
	w.factions = all
	return slices.Clone(all), nil
}

// Reputation returns the agent's reputation by faction symbol, cached for
// reputationTTL.
func (w *World) Reputation(ctx context.Context) (map[string]int, error) {
	defer w.locks.lock("reputation")()
	if w.reputation != nil && w.o.Clock.Now().Before(w.reputationAt.Add(reputationTTL)) {
		return maps.Clone(w.reputation), nil
	}
	all := map[string]int{}
	seen := 0
	for page := 1; ; page++ {
		p, limit := page, pageLimit
		resp, err := w.o.Client.GetMyFactionsWithResponse(ctx, &stapi.GetMyFactionsParams{Page: &p, Limit: &limit})
		if err != nil {
			return nil, fmt.Errorf("fetch reputation: %w", err)
		}
		if err := check(resp.StatusCode(), resp.Body); err != nil {
			return nil, err
		}
		var body struct {
			Data []struct {
				Symbol     string `json:"symbol"`
				Reputation int    `json:"reputation"`
			} `json:"data"`
			Meta struct {
				Total int `json:"total"`
			} `json:"meta"`
		}
		if err := decode(resp.Body, &body, "reputation"); err != nil {
			return nil, err
		}
		for _, f := range body.Data {
			all[f.Symbol] = f.Reputation
		}
		seen += len(body.Data)
		if len(body.Data) == 0 || seen >= body.Meta.Total {
			break
		}
	}
	w.reputation, w.reputationAt = all, w.o.Clock.Now()
	return maps.Clone(all), nil
}

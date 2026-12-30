package world

import (
	"context"
	"fmt"

	"github.com/dragonginger10/spacetraders-command-center/internal/stapi"
)

// AgentsPerPage is how many players one page of Agents holds.
const AgentsPerPage = pageLimit

// PublicAgent is one player of the game.
type PublicAgent struct {
	Symbol       string `json:"symbol"`
	Headquarters string `json:"headquarters"`
	Faction      string `json:"startingFaction"`
	Credits      int64  `json:"credits"`
	Ships        int    `json:"shipCount"`
}

// Account is the account's public details. It deliberately has no token.
type Account struct {
	Email     string `json:"email"`
	CreatedAt string `json:"createdAt"`
}

// Agents returns one page of players and the number of players.
func (w *World) Agents(ctx context.Context, page int) ([]PublicAgent, int, error) {
	limit := AgentsPerPage
	resp, err := w.o.Client.GetAgentsWithResponse(ctx, &stapi.GetAgentsParams{Page: &page, Limit: &limit})
	if err != nil {
		return nil, 0, fmt.Errorf("fetch agents: %w", err)
	}
	if err := check(resp.StatusCode(), resp.Body); err != nil {
		return nil, 0, err
	}
	var body struct {
		Data []PublicAgent `json:"data"`
		Meta struct {
			Total int `json:"total"`
		} `json:"meta"`
	}
	if err := decode(resp.Body, &body, "agents"); err != nil {
		return nil, 0, err
	}
	return body.Data, body.Meta.Total, nil
}

// Account returns the account's email and creation date.
func (w *World) Account(ctx context.Context) (Account, error) {
	resp, err := w.o.Client.GetMyAccountWithResponse(ctx)
	if err != nil {
		return Account{}, fmt.Errorf("fetch account: %w", err)
	}
	if err := check(resp.StatusCode(), resp.Body); err != nil {
		return Account{}, err
	}
	var body struct {
		Data struct {
			Account Account `json:"account"`
		} `json:"data"`
	}
	if err := decode(resp.Body, &body, "account"); err != nil {
		return Account{}, err
	}
	return body.Data.Account, nil
}

package world

import (
	"context"
	"errors"
	"fmt"
)

// SupplyChain maps each export to the imports it needs. It is fetched once and
// kept in memory until restart. Callers must not change it.
func (w *World) SupplyChain(ctx context.Context) (map[string][]string, error) {
	defer w.locks.lock("supply-chain")()
	if w.supplyChain != nil {
		return w.supplyChain, nil
	}
	resp, err := w.o.Client.GetSupplyChainWithResponse(ctx)
	if err != nil {
		return nil, fmt.Errorf("fetch supply chain: %w", err)
	}
	if err := check(resp.StatusCode(), resp.Body); err != nil {
		return nil, err
	}
	var body struct {
		Data struct {
			ExportToImportMap map[string][]string `json:"exportToImportMap"`
		} `json:"data"`
	}
	if err := decode(resp.Body, &body, "supply chain"); err != nil {
		return nil, err
	}
	if body.Data.ExportToImportMap == nil {
		return nil, errors.New("supply chain: the response has no map")
	}
	w.supplyChain = body.Data.ExportToImportMap
	return w.supplyChain, nil
}

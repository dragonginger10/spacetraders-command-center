package actions

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/dragonginger10/spacetraders-command-center/internal/fleet"
	"github.com/dragonginger10/spacetraders-command-center/internal/format"
	"github.com/dragonginger10/spacetraders-command-center/internal/stapi"
	"github.com/dragonginger10/spacetraders-command-center/internal/world"
)

// The API's error codes for a survey that cannot be used any more:
// signature verification failed, expired, exhausted.
const (
	codeSurveyUnverified = 4220
	codeSurveyExpired    = 4221
	codeSurveyExhausted  = 4224
)

// ScanRow is one result of a scan. Kind is the system type, waypoint type
// or ship role; Detail is the faction, or else the registration name.
// Strings come from other players: the web layer must escape them.
type ScanRow struct{ Symbol, Kind, Detail string }

// gather is the shared flow of Extract and Siphon.
func (s *Service) gather(ctx context.Context, ship, verb string, do send) (Result, error) {
	a, err := s.shipAction(ctx, ship, do)
	if err != nil {
		return Result{}, err
	}
	y := fleet.Yield{}
	if a.Yield != nil {
		y = *a.Yield
	}
	msg := fmt.Sprintf("%s %s %s %s.", ship, verb, format.Commas(int64(y.Units)), y.Good)
	return s.done(ctx, "action", ship, msg, nil), nil
}

// Extract mines the waypoint. A non-empty survey is the signature of a
// stored survey of the ship's waypoint to mine with.
func (s *Service) Extract(ctx context.Context, ship, survey string) (Result, error) {
	if survey == "" {
		return s.gather(ctx, ship, "extracted", func(ctx context.Context) (*http.Response, error) {
			return s.o.Client.ExtractResources(ctx, ship, stapi.ExtractResourcesJSONRequestBody{})
		})
	}
	sh, ok := s.o.State.Ship(ship)
	if !ok {
		return Result{}, &Error{Message: msgUnknownShip}
	}
	stored, err := s.o.World.Surveys(ctx, sh.Nav.Waypoint)
	if err != nil {
		return Result{}, fmt.Errorf("find survey: %w", err)
	}
	var raw json.RawMessage
	for _, sv := range stored {
		if sv.Signature == survey {
			raw = sv.Raw
		}
	}
	if raw == nil {
		return Result{}, &Error{Message: "No such survey."}
	}
	res, err := s.gather(ctx, ship, "extracted", func(ctx context.Context) (*http.Response, error) {
		return s.o.Client.ExtractResourcesWithSurveyWithBody(ctx, ship, "application/json", bytes.NewReader(raw))
	})
	var ae *Error
	if errors.As(err, &ae) && (ae.code == codeSurveyUnverified || ae.code == codeSurveyExpired || ae.code == codeSurveyExhausted) {
		if derr := s.o.World.DropSurvey(context.WithoutCancel(ctx), survey); derr != nil {
			s.o.Logger.Error("drop survey", "signature", survey, "err", derr)
		}
	}
	return res, err
}

// Siphon draws gas from the waypoint.
func (s *Service) Siphon(ctx context.Context, ship string) (Result, error) {
	return s.gather(ctx, ship, "siphoned", func(ctx context.Context) (*http.Response, error) {
		return s.o.Client.SiphonResources(ctx, ship)
	})
}

// Survey surveys the waypoint and stores the surveys. Detail is the
// []world.Survey it found.
func (s *Service) Survey(ctx context.Context, ship string) (Result, error) {
	a, err := s.shipAction(ctx, ship, func(ctx context.Context) (*http.Response, error) {
		return s.o.Client.CreateSurvey(ctx, ship)
	})
	if err != nil {
		return Result{}, err
	}
	wp := s.waypointOf(ship, a)
	found := []world.Survey{}
	if len(a.Surveys) > 0 {
		var err error
		if found, err = s.o.World.AddSurveys(context.WithoutCancel(ctx), a.Surveys, wp); err != nil {
			s.o.Logger.Error("store surveys", "ship", ship, "err", err)
		}
	}
	msg := fmt.Sprintf("%s surveyed %s: %s surveys.", ship, wp, format.Commas(int64(len(found))))
	return s.done(ctx, "action", ship, msg, found), nil
}

// Chart charts the waypoint where the ship is and stores it as charted.
func (s *Service) Chart(ctx context.Context, ship string) (Result, error) {
	a, err := s.shipAction(ctx, ship, func(ctx context.Context) (*http.Response, error) {
		return s.o.Client.CreateChart(ctx, ship)
	})
	if err != nil {
		return Result{}, err
	}
	wp := s.waypointOf(ship, a)
	if len(a.Waypoint) > 0 {
		var w struct {
			Symbol string `json:"symbol"`
			System string `json:"systemSymbol"`
			Type   string `json:"type"`
			X, Y   int
			Traits []struct {
				Symbol string `json:"symbol"`
			} `json:"traits"`
		}
		if err := json.Unmarshal(a.Waypoint, &w); err != nil {
			s.o.Logger.Error("decode charted waypoint", "ship", ship, "err", err)
		} else {
			out := world.Waypoint{Symbol: w.Symbol, System: w.System, Type: w.Type, X: w.X, Y: w.Y, Charted: true}
			for _, t := range w.Traits {
				out.Traits = append(out.Traits, t.Symbol)
			}
			wp = w.Symbol
			if err := s.o.World.PutWaypoint(context.WithoutCancel(ctx), out); err != nil {
				s.o.Logger.Error("store charted waypoint", "waypoint", wp, "err", err)
			}
		}
	}
	return s.done(ctx, "action", ship, fmt.Sprintf("%s charted %s.", ship, wp), nil), nil
}

// Scan scans for kind: systems, waypoints or ships. Detail is the
// []ScanRow found.
func (s *Service) Scan(ctx context.Context, ship, kind string) (Result, error) {
	var do send
	switch kind {
	case "systems":
		do = func(ctx context.Context) (*http.Response, error) { return s.o.Client.CreateShipSystemScan(ctx, ship) }
	case "waypoints":
		do = func(ctx context.Context) (*http.Response, error) { return s.o.Client.CreateShipWaypointScan(ctx, ship) }
	case "ships":
		do = func(ctx context.Context) (*http.Response, error) { return s.o.Client.CreateShipShipScan(ctx, ship) }
	default:
		return Result{}, &Error{Message: "Unknown scan."}
	}
	a, err := s.shipAction(ctx, ship, do)
	if err != nil {
		return Result{}, err
	}
	raw := map[string]json.RawMessage{"systems": a.ScanSystems, "waypoints": a.ScanWaypoints, "ships": a.ScanShips}[kind]
	rows, err := scanRows(kind, raw)
	if err != nil {
		s.o.Logger.Error("decode scan", "ship", ship, "kind", kind, "err", err)
	}
	msg := fmt.Sprintf("%s scanned for %s: %s found.", ship, kind, format.Commas(int64(len(rows))))
	return s.done(ctx, "action", ship, msg, rows), nil
}

// scanRows decodes a scan's results.
func scanRows(kind string, raw json.RawMessage) ([]ScanRow, error) {
	rows := []ScanRow{}
	if len(raw) == 0 {
		return rows, nil
	}
	var items []struct {
		Symbol       string                   `json:"symbol"`
		Type         string                   `json:"type"`
		Faction      *struct{ Symbol string } `json:"faction"`
		Registration *struct {
			Name          string `json:"name"`
			FactionSymbol string `json:"factionSymbol"`
			Role          string `json:"role"`
		} `json:"registration"`
	}
	if err := json.Unmarshal(raw, &items); err != nil {
		return rows, fmt.Errorf("scan results: %w", err)
	}
	for _, it := range items {
		r := ScanRow{Symbol: it.Symbol, Kind: it.Type}
		if it.Faction != nil {
			r.Detail = it.Faction.Symbol
		}
		if reg := it.Registration; reg != nil {
			r.Kind, r.Detail = reg.Role, reg.Name
			if reg.FactionSymbol != "" {
				r.Detail = reg.FactionSymbol
			}
		}
		rows = append(rows, r)
	}
	return rows, nil
}

package world

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

type wireWaypoint struct {
	Symbol              string `json:"symbol"`
	System              string `json:"systemSymbol"`
	Type                string `json:"type"`
	X                   int    `json:"x"`
	Y                   int    `json:"y"`
	IsUnderConstruction bool   `json:"isUnderConstruction"`
	Traits              []struct {
		Symbol string `json:"symbol"`
	} `json:"traits"`
}

func (w wireWaypoint) waypoint() Waypoint {
	out := Waypoint{
		Symbol: w.Symbol, System: w.System, Type: w.Type, X: w.X, Y: w.Y,
		Charted: true, IsUnderConstruction: w.IsUnderConstruction,
	}
	for _, t := range w.Traits {
		if t.Symbol == "UNCHARTED" {
			out.Charted = false
		}
		out.Traits = append(out.Traits, t.Symbol)
	}
	return out
}

func decode(body []byte, v any, what string) error {
	if err := json.Unmarshal(body, v); err != nil {
		return fmt.Errorf("decode %s: %w", what, err)
	}
	return nil
}

// decodeWaypointPage decodes one page of a system's waypoints and the total.
func decodeWaypointPage(body []byte) ([]Waypoint, int, error) {
	var w struct {
		Data []wireWaypoint `json:"data"`
		Meta struct {
			Total int `json:"total"`
		} `json:"meta"`
	}
	if err := decode(body, &w, "waypoints"); err != nil {
		return nil, 0, err
	}
	out := make([]Waypoint, len(w.Data))
	for i, d := range w.Data {
		out[i] = d.waypoint()
	}
	return out, w.Meta.Total, nil
}

type symbolOnly struct {
	Symbol string `json:"symbol"`
}

// decodedMarket is a market response: the goods it lists, and, when a ship
// was present, their prices.
type decodedMarket struct {
	Goods  []Good // Priced is set only when the response carried tradeGoods
	Priced bool
}

func decodeMarket(body []byte) (decodedMarket, error) {
	var w struct {
		Data struct {
			Imports    []symbolOnly `json:"imports"`
			Exports    []symbolOnly `json:"exports"`
			Exchange   []symbolOnly `json:"exchange"`
			TradeGoods []struct {
				Symbol   string `json:"symbol"`
				Type     string `json:"type"`
				Volume   int64  `json:"tradeVolume"`
				Supply   string `json:"supply"`
				Activity string `json:"activity"`
				Purchase int64  `json:"purchasePrice"`
				Sell     int64  `json:"sellPrice"`
			} `json:"tradeGoods"`
		} `json:"data"`
	}
	if err := decode(body, &w, "market"); err != nil {
		return decodedMarket{}, err
	}
	d := w.Data
	if len(d.TradeGoods) > 0 {
		out := decodedMarket{Priced: true}
		for _, g := range d.TradeGoods {
			out.Goods = append(out.Goods, Good{
				Symbol: g.Symbol, Kind: g.Type, Purchase: g.Purchase, Sell: g.Sell,
				Volume: g.Volume, Supply: g.Supply, Activity: g.Activity, Priced: true,
			})
		}
		return out, nil
	}
	var out decodedMarket
	for kind, list := range map[string][]symbolOnly{"IMPORT": d.Imports, "EXPORT": d.Exports, "EXCHANGE": d.Exchange} {
		for _, g := range list {
			out.Goods = append(out.Goods, Good{Symbol: g.Symbol, Kind: kind})
		}
	}
	return out, nil
}

type decodedShipyard struct {
	Offers []Offer
	Priced bool
}

func decodeShipyard(body []byte) (decodedShipyard, error) {
	var w struct {
		Data struct {
			ShipTypes []struct {
				Type string `json:"type"`
			} `json:"shipTypes"`
			Ships []struct {
				Type     string `json:"type"`
				Name     string `json:"name"`
				Supply   string `json:"supply"`
				Activity string `json:"activity"`
				Price    int64  `json:"purchasePrice"`
				ShipSpec
			} `json:"ships"`
		} `json:"data"`
	}
	if err := decode(body, &w, "shipyard"); err != nil {
		return decodedShipyard{}, err
	}
	if len(w.Data.Ships) > 0 {
		out := decodedShipyard{Priced: true}
		for _, s := range w.Data.Ships {
			spec := s.ShipSpec
			out.Offers = append(out.Offers, Offer{
				Type: s.Type, Name: s.Name, Supply: s.Supply, Activity: s.Activity,
				Price: s.Price, Priced: true, Spec: &spec,
			})
		}
		return out, nil
	}
	var out decodedShipyard
	for _, s := range w.Data.ShipTypes {
		out.Offers = append(out.Offers, Offer{Type: s.Type, Name: niceName(s.Type)})
	}
	return out, nil
}

// niceName turns SHIP_MINING_DRONE into Mining Drone.
func niceName(sym string) string {
	words := strings.Split(strings.TrimPrefix(sym, "SHIP_"), "_")
	for i, w := range words {
		if w != "" {
			words[i] = w[:1] + strings.ToLower(w[1:])
		}
	}
	return strings.Join(words, " ")
}

func decodeJumpGate(body []byte) ([]string, error) {
	var w struct {
		Data struct {
			Connections []string `json:"connections"`
		} `json:"data"`
	}
	if err := decode(body, &w, "jump gate"); err != nil {
		return nil, err
	}
	return w.Data.Connections, nil
}

func decodeConstruction(body []byte, waypoint string) (Construction, error) {
	var w struct {
		Data struct {
			Symbol     string `json:"symbol"`
			IsComplete bool   `json:"isComplete"`
			Materials  []struct {
				TradeSymbol string `json:"tradeSymbol"`
				Required    int    `json:"required"`
				Fulfilled   int    `json:"fulfilled"`
			} `json:"materials"`
		} `json:"data"`
	}
	if err := decode(body, &w, "construction"); err != nil {
		return Construction{}, err
	}
	c := Construction{Waypoint: w.Data.Symbol, IsComplete: w.Data.IsComplete}
	if c.Waypoint == "" {
		c.Waypoint = waypoint
	}
	for _, m := range w.Data.Materials {
		c.Materials = append(c.Materials, Material{
			Symbol: m.TradeSymbol, Required: m.Required, Fulfilled: m.Fulfilled,
		})
	}
	return c, nil
}

type wireSurvey struct {
	Signature string       `json:"signature"`
	Waypoint  string       `json:"symbol"`
	Deposits  []symbolOnly `json:"deposits"`
	Expires   time.Time    `json:"expiration"`
	Size      string       `json:"size"`
}

// decodeSurveys decodes the surveys array of a survey response, keeping each
// survey's own JSON as Raw (the API wants it back when extracting).
func decodeSurveys(raw json.RawMessage, waypoint string) ([]Survey, error) {
	var items []json.RawMessage
	if err := decode(raw, &items, "surveys"); err != nil {
		return nil, err
	}
	out := make([]Survey, 0, len(items))
	for _, item := range items {
		var s wireSurvey
		if err := decode(item, &s, "survey"); err != nil {
			return nil, err
		}
		if s.Signature == "" {
			return nil, fmt.Errorf("decode survey: missing signature")
		}
		sv := Survey{
			Signature: s.Signature, Waypoint: waypoint, Size: s.Size,
			Expires: s.Expires.UTC().Truncate(time.Second), Raw: append(json.RawMessage(nil), item...),
		}
		if sv.Waypoint == "" {
			sv.Waypoint = s.Waypoint
		}
		for _, d := range s.Deposits {
			sv.Deposits = append(sv.Deposits, d.Symbol)
		}
		out = append(out, sv)
	}
	return out, nil
}

// decodeFactionPage decodes one page of factions and the total.
func decodeFactionPage(body []byte) ([]Faction, int, error) {
	var w struct {
		Data []struct {
			Symbol       string         `json:"symbol"`
			Name         string         `json:"name"`
			Description  string         `json:"description"`
			Headquarters string         `json:"headquarters"`
			IsRecruiting bool           `json:"isRecruiting"`
			Traits       []FactionTrait `json:"traits"`
		} `json:"data"`
		Meta struct {
			Total int `json:"total"`
		} `json:"meta"`
	}
	if err := decode(body, &w, "factions"); err != nil {
		return nil, 0, err
	}
	out := make([]Faction, len(w.Data))
	for i, d := range w.Data {
		out[i] = Faction{
			Symbol: d.Symbol, Name: d.Name, Description: d.Description,
			Headquarters: d.Headquarters, Traits: d.Traits, Recruiting: d.IsRecruiting,
		}
	}
	return out, w.Meta.Total, nil
}

// decodeSystemPage decodes one page of systems and the total.
func decodeSystemPage(body []byte) ([]System, int, error) {
	var w struct {
		Data []struct {
			Symbol    string `json:"symbol"`
			Name      string `json:"name"`
			Type      string `json:"type"`
			X         int    `json:"x"`
			Y         int    `json:"y"`
			Waypoints []struct {
				Symbol string `json:"symbol"`
				Type   string `json:"type"`
			} `json:"waypoints"`
		} `json:"data"`
		Meta struct {
			Total int `json:"total"`
		} `json:"meta"`
	}
	if err := decode(body, &w, "systems"); err != nil {
		return nil, 0, err
	}
	out := make([]System, len(w.Data))
	for i, d := range w.Data {
		out[i] = System{Symbol: d.Symbol, Name: d.Name, Type: d.Type, X: d.X, Y: d.Y}
		for _, wp := range d.Waypoints {
			out[i].Waypoints = append(out[i].Waypoints, SystemWaypoint{Symbol: wp.Symbol, Type: wp.Type})
		}
	}
	return out, w.Meta.Total, nil
}

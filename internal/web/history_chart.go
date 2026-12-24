package web

import (
	"encoding/json"
	"html/template"
)

// chartView is one history chart: the id of its data and the data itself.
type chartView struct {
	ID, Title string
	Data      template.JS
}

// chartData marshals the series. encoding/json escapes <, > and &, so the
// result is safe inside a script tag.
func chartData(labels, colors []string, points [][]*int64) template.JS {
	if labels == nil {
		labels = []string{}
	}
	if colors == nil {
		colors = []string{}
	}
	if points == nil {
		points = [][]*int64{}
	}
	data := struct {
		Labels []string   `json:"labels"`
		Colors []string   `json:"colors"`
		Points [][]*int64 `json:"points"`
	}{labels, colors, points}
	b, err := json.Marshal(data)
	if err != nil {
		return "{}"
	}
	return template.JS(b) //nolint:gosec // json.Marshal escapes HTML characters in script data
}

func newChart(id, title string, labels, colors []string, points [][]*int64) chartView {
	return chartView{ID: id, Title: title, Data: chartData(labels, colors, points)}
}

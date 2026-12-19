package actions_test

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dragonginger10/spacetraders-command-center/internal/actions"
	"github.com/dragonginger10/spacetraders-command-center/internal/control"
	"github.com/dragonginger10/spacetraders-command-center/internal/fakest"
	"github.com/dragonginger10/spacetraders-command-center/internal/world"
)

const (
	c3 = "X1-TEST-C3"
	d4 = "X1-TEST-D4"
)

func minerAt(waypoint string, mounts ...string) fakest.Ship {
	return fakest.Ship{
		Status: "IN_ORBIT", Waypoint: waypoint, CargoMax: 40, FuelCurrent: 400, FuelMax: 400,
		Mounts: mounts,
	}
}

func TestExtractCooldownAndCargo(t *testing.T) {
	e := newEnv(t, minerAt(c3, "MOUNT_MINING_LASER_I"))
	res, err := e.svc.Extract(e.ctx, ship1, "")
	require.NoError(t, err)
	assert.Equal(t, "EXISTING-1 extracted 5 IRON_ORE.", res.Message)

	sh := e.ship(t)
	require.NotNil(t, sh.Cooldown)
	assert.Equal(t, 70, sh.Cooldown.Remaining)
	require.Len(t, sh.Items, 1)
	assert.Equal(t, 5, sh.Items[0].Units)
	assert.Equal(t, 5, sh.Cargo.Current)
	assert.Equal(t, control.ModeManual, e.mode(t))

	got := e.entries(t, "action")
	require.Len(t, got, 1)
	assert.Equal(t, res.Message, got[0].Message)

	// The game refuses a second extraction during the cooldown.
	_, err = e.svc.Extract(e.ctx, ship1, "")
	assert.Equal(t, "Ship is on cooldown for 70 more seconds.", actionError(t, err))
	assert.Equal(t, 5, e.ship(t).Cargo.Current)
}

func TestExtractFullHold(t *testing.T) {
	s := minerAt(c3, "MOUNT_MINING_LASER_I")
	s.CargoMax, s.Items = 5, []fakest.Item{{Symbol: "IRON_ORE", Units: 5}}
	e := newEnv(t, s)
	_, err := e.svc.Extract(e.ctx, ship1, "")
	assert.Equal(t, "Ship cargo is full.", actionError(t, err))
	assert.Empty(t, e.entries(t, "action"))
}

func (e *env) survey(t *testing.T) []world.Survey {
	t.Helper()
	res, err := e.svc.Survey(e.ctx, ship1)
	require.NoError(t, err)
	found, ok := res.Detail.([]world.Survey)
	require.True(t, ok)
	return found
}

func TestSurveyStored(t *testing.T) {
	e := newEnv(t, minerAt(c3, "MOUNT_SURVEYOR_I"))
	res, err := e.svc.Survey(e.ctx, ship1)
	require.NoError(t, err)
	assert.Equal(t, "EXISTING-1 surveyed X1-TEST-C3: 2 surveys.", res.Message)
	found := res.Detail.([]world.Survey)
	require.Len(t, found, 2)
	assert.Equal(t, []string{"IRON_ORE"}, found[0].Deposits)
	assert.Equal(t, c3, found[0].Waypoint)
	assert.Equal(t, t0.Add(15*time.Minute), found[0].Expires)

	stored, err := e.world.Surveys(e.ctx, c3)
	require.NoError(t, err)
	assert.Len(t, stored, 2)
	require.NotNil(t, e.ship(t).Cooldown)
	assert.Equal(t, 60, e.ship(t).Cooldown.Remaining)
}

func TestExtractWithSurvey(t *testing.T) {
	e := newEnv(t, minerAt(c3, "MOUNT_SURVEYOR_I", "MOUNT_MINING_LASER_I"))
	found := e.survey(t)
	e.clk.Advance(2 * time.Minute) // the survey cooldown ends

	res, err := e.svc.Extract(e.ctx, ship1, found[0].Signature)
	require.NoError(t, err)
	assert.Equal(t, "EXISTING-1 extracted 5 IRON_ORE.", res.Message)
	paths := e.requests()
	assert.Equal(t, "/my/ships/EXISTING-1/extract/survey", paths[len(paths)-1].Path)
	stored, err := e.world.Surveys(e.ctx, c3)
	require.NoError(t, err)
	assert.Len(t, stored, 2, "a usable survey stays")
}

func TestExhaustedSurveyDropped(t *testing.T) {
	e := newEnv(t, minerAt(c3, "MOUNT_SURVEYOR_I", "MOUNT_MINING_LASER_I"))
	found := e.survey(t)
	e.clk.Advance(2 * time.Minute)
	e.srv.ExhaustSurvey(found[0].Signature)

	_, err := e.svc.Extract(e.ctx, ship1, found[0].Signature)
	assert.Equal(t, "Survey "+found[0].Signature+" has been exhausted.", actionError(t, err))
	stored, err := e.world.Surveys(e.ctx, c3)
	require.NoError(t, err)
	require.Len(t, stored, 1)
	assert.NotEqual(t, found[0].Signature, stored[0].Signature)
	assert.Len(t, e.entries(t, "action"), 1, "only the survey was recorded")
}

func TestExtractUnknownSurvey(t *testing.T) {
	e := newEnv(t, minerAt(c3, "MOUNT_MINING_LASER_I"))
	_, err := e.svc.Extract(e.ctx, ship1, "NOPE")
	assert.Equal(t, "No such survey.", actionError(t, err))
	assert.Empty(t, e.requests())
	assert.Equal(t, control.ModeAuto, e.mode(t))
}

func TestExtractExpiredSurveyIsUnknown(t *testing.T) {
	e := newEnv(t, minerAt(c3, "MOUNT_SURVEYOR_I", "MOUNT_MINING_LASER_I"))
	found := e.survey(t)
	e.clk.Advance(16 * time.Minute)
	before := len(e.requests())
	_, err := e.svc.Extract(e.ctx, ship1, found[0].Signature)
	assert.Equal(t, "No such survey.", actionError(t, err))
	assert.Len(t, e.requests(), before)
}

func TestSiphon(t *testing.T) {
	e := newEnv(t, minerAt(d4, "MOUNT_GAS_SIPHON_I"))
	res, err := e.svc.Siphon(e.ctx, ship1)
	require.NoError(t, err)
	assert.Equal(t, "EXISTING-1 siphoned 4 HYDROCARBON.", res.Message)
	sh := e.ship(t)
	require.Len(t, sh.Items, 1)
	assert.Equal(t, "HYDROCARBON", sh.Items[0].Symbol)
	assert.Equal(t, 4, sh.Items[0].Units)
	require.NotNil(t, sh.Cooldown)
}

func TestChartUpdatesWaypoint(t *testing.T) {
	e := newEnv(t, minerAt(d4))
	e.srv.PutWaypoint(fakest.Waypoint{Symbol: d4, Type: "GAS_GIANT", X: 60, Y: -80, Traits: []string{"UNCHARTED", "VIBRANT_AURORAS"}})
	require.NoError(t, e.world.PutWaypoint(e.ctx, world.Waypoint{
		Symbol: d4, System: "X1-TEST", Type: "GAS_GIANT", X: 60, Y: -80, Traits: []string{"UNCHARTED"},
	}))

	res, err := e.svc.Chart(e.ctx, ship1)
	require.NoError(t, err)
	assert.Equal(t, "EXISTING-1 charted X1-TEST-D4.", res.Message)

	wp, ok, err := e.world.Waypoint(e.ctx, d4)
	require.NoError(t, err)
	require.True(t, ok)
	assert.True(t, wp.Charted)
	assert.Equal(t, []string{"VIBRANT_AURORAS"}, wp.Traits)
	_, ok = e.state.Agent()
	assert.True(t, ok)

	// A charted waypoint cannot be charted again.
	_, err = e.svc.Chart(e.ctx, ship1)
	assert.Equal(t, "Waypoint X1-TEST-D4 is already charted.", actionError(t, err))
}

func TestScanRows(t *testing.T) {
	e := newEnv(t, minerAt(c3, "MOUNT_SENSOR_ARRAY_I"))

	res, err := e.svc.Scan(e.ctx, ship1, "ships")
	require.NoError(t, err)
	assert.Equal(t, "EXISTING-1 scanned for ships: 2 found.", res.Message)
	assert.Equal(t, []actions.ScanRow{
		{Symbol: "BADGER-3", Kind: "HAULER", Detail: "COSMIC"},
		{Symbol: "<b>RIVAL</b>-1", Kind: "PATROL", Detail: "VOID<script>"},
	}, res.Detail, "other players' strings pass through as data")
	require.NotNil(t, e.ship(t).Cooldown)

	e.clk.Advance(2 * time.Minute)
	res, err = e.svc.Scan(e.ctx, ship1, "waypoints")
	require.NoError(t, err)
	assert.Equal(t, "EXISTING-1 scanned for waypoints: 2 found.", res.Message)
	assert.Equal(t, actions.ScanRow{Symbol: "X1-TEST-B2", Kind: "MOON", Detail: "COSMIC"}, res.Detail.([]actions.ScanRow)[0])

	e.clk.Advance(2 * time.Minute)
	res, err = e.svc.Scan(e.ctx, ship1, "systems")
	require.NoError(t, err)
	assert.Equal(t, "EXISTING-1 scanned for systems: 2 found.", res.Message)
	assert.Equal(t, actions.ScanRow{Symbol: "X1-NEAR", Kind: "RED_STAR"}, res.Detail.([]actions.ScanRow)[0])
	assert.Len(t, e.entries(t, "action"), 3)
}

func TestScanKindValidated(t *testing.T) {
	e := newEnv(t, minerAt(c3, "MOUNT_SENSOR_ARRAY_I"))
	_, err := e.svc.Scan(e.ctx, ship1, "planets")
	assert.Equal(t, "Unknown scan.", actionError(t, err))
	assert.Empty(t, e.requests())
	assert.Equal(t, control.ModeAuto, e.mode(t))
}

func TestUnverifiedSurveyDropped(t *testing.T) {
	e := newEnv(t, minerAt(c3, "MOUNT_SURVEYOR_I", "MOUNT_MINING_LASER_I"))
	found := e.survey(t)
	var logs strings.Builder
	refuse := `{"error":{"message":"Survey signature verification failed.","code":4220}}`
	_, err := e.answering(t, http.StatusBadRequest, refuse, &logs).Extract(e.ctx, ship1, found[0].Signature)
	assert.Equal(t, "Survey signature verification failed.", actionError(t, err))
	stored, err := e.world.Surveys(e.ctx, c3)
	require.NoError(t, err)
	require.Len(t, stored, 1)
	assert.NotEqual(t, found[0].Signature, stored[0].Signature)
}

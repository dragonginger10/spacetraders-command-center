package automation

import (
	"testing"
	"time"

	"github.com/dragonginger10/spacetraders-command-center/internal/control"
	"github.com/dragonginger10/spacetraders-command-center/internal/fleet"
	"github.com/stretchr/testify/assert"
)

func TestSurveyorSurveysTheMiningSite(t *testing.T) {
	mounted := mounts("MOUNT_SURVEYOR_I")

	want(t, Plan(control.RoleSurveyor, snap(ship(at(B2), mounted))), OpNavigate, C3)
	want(t, Plan(control.RoleSurveyor, snap(ship(at(C3), mounted))), OpSurvey, C3)
	want(t, Plan(control.RoleSurveyor, snap(ship(at(C3), docked(), mounted))), OpOrbit, C3)

	cooling := ship(at(C3), mounted)
	s := snap(cooling)
	s.Ship.Cooldown = &fleet.Cooldown{Expires: s.Now.Add(time.Minute)}
	want(t, Plan(control.RoleSurveyor, s), OpWait, C3)

	assert.Equal(t, "No surveyor is mounted.", Plan(control.RoleSurveyor, snap(ship(at(C3)))).Detail)
}

func TestChooseRoleSurveyor(t *testing.T) {
	tune := snap(ship()).Tune
	role := func() string {
		return chooseRole(ship(mounts("MOUNT_SURVEYOR_I")), tune, true, map[string]int{}, map[string]int{})
	}
	assert.Equal(t, control.RoleSurveyor, role())

	// Where it may not be assigned, a surveyor is left unbound, not a Probe.
	tune.AssignRoles = []string{control.RoleProbe, control.RoleTrader}
	assert.Equal(t, control.RoleNone, role())
}

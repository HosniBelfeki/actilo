package gate

import (
	"context"
	"testing"

	"github.com/HosniBelfeki/actilo/internal/driver"
	"github.com/HosniBelfeki/actilo/internal/dsl"
	"github.com/HosniBelfeki/actilo/internal/safety"
)

// A driver that cannot read the screen must not let a click on an unknown spot
// through. The displays and tools these drivers need do not exist here, so both
// fail to read.
func TestUnreadScreensNeedApproval(t *testing.T) {
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path=/nonexistent")
	t.Setenv("PATH", t.TempDir())
	cmd, err := dsl.ParseLine("click 500,500")
	if err != nil {
		t.Fatal(err)
	}
	for name, drv := range map[string]driver.DesktopDriver{
		"linux": driver.NewX11Driver(":7"),
		"macos": driver.NewMacDriver(),
	} {
		elems, readErr := drv.Elements(context.Background(), true)
		res := CheckRead(context.Background(), safety.DefaultPolicy(false), nil, cmd, elems, readErr)
		if !res.NeedsConfirm || res.RuleID != "controls_unread" {
			t.Errorf("%s: decision = %+v (read error: %v), want an approval", name, res.Decision, readErr)
		}
	}
}

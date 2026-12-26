//go:build windows

package driver

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"testing"
	"time"
)

// TestUIAHelperProcess is not a test. The tests below start it in place of the
// real helper, with the time it needs for its first answer.
func TestUIAHelperProcess(t *testing.T) {
	wait, err := time.ParseDuration(os.Getenv("ACTILO_TEST_UIA_WAIT"))
	if err != nil {
		t.Skip("only runs as a helper")
	}
	for in := bufio.NewScanner(os.Stdin); in.Scan(); wait = 0 {
		time.Sleep(wait)
		fmt.Println(`{"state":"` + os.Getenv("ACTILO_TEST_UIA_STATE") + `","elements":[{"id":1,"role":"Button","label":"Send","x":500,"y":500,"width":100,"height":40}]}`)
	}
	os.Exit(0)
}

func slowBridge(t *testing.T, wait, limit time.Duration) *uiaBridge {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	u := &uiaBridge{limit: limit, command: func() (*exec.Cmd, error) {
		cmd := exec.Command(exe, "-test.run=^TestUIAHelperProcess$")
		cmd.Env = append(os.Environ(), "ACTILO_TEST_UIA_WAIT="+wait.String())
		return cmd, nil
	}}
	t.Cleanup(func() {
		u.mu.Lock()
		defer u.mu.Unlock()
		u.resetLocked()
	})
	return u
}

func TestControlsAreReadFromASlowHelper(t *testing.T) {
	u := slowBridge(t, 600*time.Millisecond, 10*time.Second)
	for range 2 {
		elems, err := u.Elements(context.Background(), true)
		if err != nil || len(elems) != 1 || elems[0].Label != "Send" {
			t.Fatalf("elements = %v, error = %v", elems, err)
		}
	}
}

func TestControlsThatDoNotAnswerAreReported(t *testing.T) {
	u := slowBridge(t, time.Minute, 200*time.Millisecond)
	if _, err := u.Elements(context.Background(), true); !errors.Is(err, ErrControlsUnread) {
		t.Errorf("error = %v, want ErrControlsUnread", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	u.limit = time.Minute
	if _, err := u.Elements(ctx, true); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("error = %v, want the end of the context", err)
	}
	if u.cmd != nil {
		t.Error("the helper still runs, so its late answer would be taken for the next one")
	}
}

func TestPartialControlsAreReported(t *testing.T) {
	for state, want := range map[string]error{"ok": nil, "partial": ErrControlsPartial, "failed": ErrControlsUnread} {
		t.Setenv("ACTILO_TEST_UIA_STATE", state)
		elems, err := slowBridge(t, 0, 10*time.Second).Elements(context.Background(), true)
		if !errors.Is(err, want) || len(elems) != 1 {
			t.Errorf("%s: %d elements, error = %v, want %v", state, len(elems), err, want)
		}
	}
}

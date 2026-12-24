package driver

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf16"
)

func TestTypeTextSendsAllText(t *testing.T) {
	const text = "Héllo, مرحبا 👋"
	for _, size := range []int{1, 5, 100} {
		var got []uint16
		if err := typeText(context.Background(), text, size, 0, func(u []uint16) error { got = append(got, u...); return nil }); err != nil {
			t.Fatal(err)
		}
		if s := string(utf16.Decode(got)); s != text {
			t.Fatalf("typed %q in pieces of %d, want %q", s, size, text)
		}
	}
}

func TestTypeTextStopsOnCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sent := 0
	err := typeText(ctx, strings.Repeat("a", 1000), 1, 0, func([]uint16) error {
		if sent++; sent == 5 {
			cancel()
		}
		return nil
	})
	if !errors.Is(err, context.Canceled) || sent != 5 {
		t.Fatalf("sent %d characters with error %v, want 5 and context.Canceled", sent, err)
	}
}

func TestTypeTextKeepsEmojiWhole(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var got []uint16
	err := typeText(ctx, "👋👋", 1, 0, func(u []uint16) error {
		got = append(got, u...)
		cancel()
		return nil
	})
	if !errors.Is(err, context.Canceled) || string(utf16.Decode(got)) != "👋" {
		t.Fatalf("typed %q with error %v, want one whole emoji and context.Canceled", string(utf16.Decode(got)), err)
	}
}

func TestTypeTextStopsOnSendError(t *testing.T) {
	fail := errors.New("app closed")
	sent := 0
	err := typeText(context.Background(), "abc", 1, 0, func([]uint16) error { sent++; return fail })
	if !errors.Is(err, fail) || sent != 1 {
		t.Fatalf("sent %d characters with error %v, want 1 and the send error", sent, err)
	}
}

func TestPressRepeatedlyStopsAndReleases(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	downs, ups := 0, 0
	err := pressRepeatedly(ctx, 100, 0, 0, func() {
		if downs++; downs == 3 {
			cancel()
		}
	}, func() { ups++ })
	if !errors.Is(err, context.Canceled) || downs != 3 || ups != 3 {
		t.Fatalf("%d presses and %d releases with error %v, want 3, 3 and context.Canceled", downs, ups, err)
	}

	downs, ups = 0, 0
	if err := pressRepeatedly(context.Background(), 4, 0, 0, func() { downs++ }, func() { ups++ }); err != nil || downs != 4 || ups != 4 {
		t.Fatalf("%d presses and %d releases with error %v, want 4, 4 and no error", downs, ups, err)
	}
}

func TestSleepCtxEndsEarlyOnCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(20*time.Millisecond, cancel)
	start := time.Now()
	if err := sleepCtx(ctx, time.Minute); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want context.Canceled", err)
	}
	if d := time.Since(start); d > 10*time.Second {
		t.Fatalf("waited %v after cancel", d)
	}
}

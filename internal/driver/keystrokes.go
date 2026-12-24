package driver

import (
	"context"
	"time"
	"unicode/utf16"
)

// Drivers that send one keystroke at a time pace them with these loops, so
// Stop and a mouse takeover end the typing instead of waiting for the text.

// typeText sends text in pieces of up to size characters, pausing after each.
// A character outside the basic plane, such as an emoji, is never split. It
// stops at the first error from send, or as soon as ctx is cancelled.
func typeText(ctx context.Context, text string, size int, pause time.Duration, send func(units []uint16) error) error {
	runes := []rune(text)
	for len(runes) > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		n := min(size, len(runes))
		if err := send(utf16.Encode(runes[:n])); err != nil {
			return err
		}
		runes = runes[n:]
		// The next piece checks ctx, so a cancelled pause just ends early.
		_ = sleepCtx(ctx, pause)
	}
	return nil
}

// pressRepeatedly presses and releases a chord count times. It stops between
// presses when ctx is cancelled, and always releases what it pressed.
func pressRepeatedly(ctx context.Context, count int, hold, gap time.Duration, down, up func()) error {
	for i := 0; i < count; i++ {
		if i > 0 {
			if err := sleepCtx(ctx, gap); err != nil {
				return err
			}
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		down()
		_ = sleepCtx(ctx, hold)
		up()
	}
	return nil
}

// sleepCtx waits for d, or returns ctx's error as soon as it is cancelled.
func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

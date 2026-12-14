//go:build !windows

package desktop

import (
	"context"
	"errors"
)

func start(context.Context, Options) (Surfaces, error) {
	return nil, errors.New("the native desktop UI is only available on Windows")
}

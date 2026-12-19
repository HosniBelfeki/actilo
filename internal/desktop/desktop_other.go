//go:build !windows

package desktop

import (
	"context"
	"errors"
)

func start(context.Context, Options) (Surfaces, error) {
	return nil, errors.New("the native pill window is built for Windows here")
}

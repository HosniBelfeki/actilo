//go:build !linux

package driver

import "context"

type atspiReader struct{}

func (*atspiReader) read(context.Context) ([]atspiNode, error) { return nil, ErrControlsUnread }

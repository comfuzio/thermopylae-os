//go:build !linux

package traffic

import (
	"context"
	"errors"
)

func (c *Counter) Watch(context.Context, func() Home) error {
	return errors.New("only on Linux")
}

//go:build !linux

package screen

import (
	"errors"
	"os"
)

func Run(*os.File, string, string, func() error) (string, error) {
	return "", errors.New("only Linux has this console")
}

//go:build !linux

package bench

import (
	"errors"
	"os"
)

func clone(_, _ *os.File) error     { return errors.ErrUnsupported }
func allocated(_ os.FileInfo) int64 { return 0 }
func filesystem(_ string) string    { return "unknown" }

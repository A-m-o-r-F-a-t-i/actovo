//go:build !windows && !darwin

package main

import (
	"errors"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/updateengine"
)

func newPlatformDriver(string) (updateengine.Driver, error) {
	return nil, errors.New("update arbiter is not supported on this platform")
}

func expectedSourceArbiter(updateengine.Transaction) string { return "" }

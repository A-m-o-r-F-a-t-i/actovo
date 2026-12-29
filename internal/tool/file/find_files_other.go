//go:build !windows

package file

import "context"

func searchWindowsFilenameIndex(context.Context, string, string, int, func(string) bool) bool {
	return false
}

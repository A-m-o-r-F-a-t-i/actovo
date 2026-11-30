//go:build windows

package atomicfile

import (
	"os"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/fs/securepath"
)

func secureWrittenFile(path string, _ os.FileMode) error {
	return securepath.EnsurePrivate(path)
}

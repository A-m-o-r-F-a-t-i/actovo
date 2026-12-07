//go:build windows

package main

import (
	"path/filepath"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/updateengine"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/updateplatform"
)

func newPlatformDriver(root string) (updateengine.Driver, error) {
	return updateplatform.NewWindowsDriver(root)
}

func expectedSourceArbiter(transaction updateengine.Transaction) string {
	if transaction.Windows == nil || transaction.Windows.SourceGeneration == "" {
		return ""
	}
	return filepath.Join(transaction.Windows.SourceGeneration, updateengine.GenerationArbiterName)
}

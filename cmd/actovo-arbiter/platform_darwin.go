//go:build darwin

package main

import (
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/updateengine"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/updateplatform"
)

func newPlatformDriver(root string) (updateengine.Driver, error) {
	return updateplatform.NewDarwinDriver(root)
}

func expectedSourceArbiter(transaction updateengine.Transaction) string {
	if transaction.MacOS == nil {
		return ""
	}
	return transaction.MacOS.SourceArbiterPath
}

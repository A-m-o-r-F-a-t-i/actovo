package main

/*
#cgo LDFLAGS: -framework Cocoa
void actovoStartMenuBar(void);
void actovoStopMenuBar(void);
*/
import "C"

import (
	"context"
	"sync/atomic"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

var menuBarApp atomic.Pointer[App]

func startMenuBar(app *App) {
	menuBarApp.Store(app)
	C.actovoStartMenuBar()
}

func stopMenuBar() {
	menuBarApp.Store(nil)
	C.actovoStopMenuBar()
}

//export actovoMenuBarAction
func actovoMenuBarAction(action C.int) {
	app := menuBarApp.Load()
	if app == nil {
		return
	}
	go func() {
		var err error
		switch action {
		case 1:
			ctx, cancel := context.WithTimeout(app.ctx, 2*time.Second)
			defer cancel()
			err = app.core.EnableReadOnly(ctx)
		case 2:
			app.showWindow()
		case 3:
			err = app.OpenCompanionWindow()
		case 4:
			runtime.Quit(app.ctx)
		}
		if err != nil && menuBarApp.Load() == app {
			app.showWindow()
			_, _ = runtime.MessageDialog(app.ctx, runtime.MessageDialogOptions{
				Type: runtime.ErrorDialog, Title: "ACTOVO", Message: err.Error(),
			})
		}
	}()
}

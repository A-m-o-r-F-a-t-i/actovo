package main

import (
	"embed"
	"log"
	"os"
	goruntime "runtime"
	"strings"

	"github.com/A-m-o-r-F-a-t-i/actovo-desktop/bridge"
	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/mac"
	"github.com/wailsapp/wails/v2/pkg/options/windows"
)

//go:embed all:frontend/dist
var assets embed.FS

func main() {
	if exitCode, handled := bridge.MaybeRunTaskAdmin(os.Args[1:]); handled {
		os.Exit(exitCode)
	}

	startHidden := false
	statusWindow := false
	for _, arg := range os.Args[1:] {
		switch strings.ToLower(arg) {
		case "--background":
			startHidden = true
		case "--status-window":
			statusWindow = true
		}
	}

	app := NewApp()
	app.statusWindow = statusWindow

	window := &options.App{
		Title:             "ACTOVO",
		Width:             1280,
		Height:            820,
		MinWidth:          960,
		MinHeight:         640,
		Frameless:         true,
		HideWindowOnClose: (goruntime.GOOS == "darwin" || goruntime.GOOS == "windows") && !statusWindow,
		StartHidden:       startHidden,
		BackgroundColour:  &options.RGBA{R: 24, G: 24, B: 24, A: 255},
		AssetServer: &assetserver.Options{
			Assets: assets,
		},
		SingleInstanceLock: &options.SingleInstanceLock{
			UniqueId: "io.github.amorfati.actovo.desktop",
			OnSecondInstanceLaunch: func(options.SecondInstanceData) {
				app.showWindow()
			},
		},
		OnStartup:  app.startup,
		OnShutdown: app.shutdown,
		Bind: []interface{}{
			app,
		},
		Windows: &windows.Options{
			Theme:                windows.Dark,
			WebviewIsTransparent: false,
			WindowIsTranslucent:  false,
		},
		Mac: &mac.Options{
			TitleBar:             mac.TitleBarHiddenInset(),
			WebviewIsTransparent: false,
			WindowIsTranslucent:  false,
		},
	}
	if statusWindow {
		window.Title = "ACTOVO 状态"
		window.Width, window.Height = 500, 56
		window.MinWidth, window.MinHeight = 500, 56
		window.DisableResize = true
		window.StartHidden = false
		window.AlwaysOnTop = true
		window.SingleInstanceLock.UniqueId += ".status"
	}
	if err := wails.Run(window); err != nil {
		log.Fatal(err)
	}
}

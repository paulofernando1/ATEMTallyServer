package main

import (
	"embed"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	goruntime "runtime"

	"atemtallyserver/internal/config"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/linux"
	"github.com/wailsapp/wails/v2/pkg/options/mac"
	"github.com/wailsapp/wails/v2/pkg/options/windows"
)

//go:embed all:frontend
var frontendFS embed.FS

//go:embed Tally.png
var appIconPNG []byte

func main() {
	cfgPath := config.ResolveConfigPath()
	cfg, importedFromV1, err := config.LoadOrImport(cfgPath)
	if err != nil {
		log.Printf("Config load warning (%s): %v", cfgPath, err)
		cfg = config.DefaultConfig()
	}

	app := NewApp(cfgPath, cfg, importedFromV1)

	assets, err := fs.Sub(frontendFS, "frontend")
	if err != nil {
		log.Fatal(err)
	}

	startState := options.Normal
	if cfg.SaveWindow {
		switch cfg.WindowState {
		case "maximized":
			startState = options.Maximised
		case "minimized":
			startState = options.Minimised
		}
	}

	isLight := cfg.ThemeMode == "Light"
	bgColor := options.NewRGB(9, 9, 11) // #09090b Dark Canvas
	winTheme := windows.Dark
	macAppearance := mac.NSAppearanceNameDarkAqua
	if isLight {
		bgColor = options.NewRGB(244, 244, 245) // #f4f4f5 Light Canvas
		winTheme = windows.Light
		macAppearance = mac.NSAppearanceNameAqua
	} else if cfg.ThemeMode == "System" {
		winTheme = windows.SystemDefault
		macAppearance = mac.DefaultAppearance
	}

	// Keep WebView2 user data in %LOCALAPPDATA% (outside Google Drive synced directory)
	userDataPath := ""
	if localAppData := os.Getenv("LOCALAPPDATA"); localAppData != "" {
		userDataPath = filepath.Join(localAppData, "TallyServerPro", "WebView2")
	}

	err = wails.Run(&options.App{
		Title:            "Tally Server Pro",
		Width:            cfg.WindowW,
		Height:           cfg.WindowH,
		MinWidth:         960,
		MinHeight:        620,
		Frameless:        goruntime.GOOS != "darwin",
		CSSDragProperty:  "--wails-draggable",
		CSSDragValue:     "drag",
		WindowStartState: startState,
		BackgroundColour: bgColor,
		AssetServer: &assetserver.Options{
			Assets: assets,
		},
		OnStartup:     app.startup,
		OnDomReady:    app.domReady,
		OnBeforeClose: app.beforeClose,
		OnShutdown:    app.shutdown,
		Bind: []interface{}{
			app,
		},
		Windows: &windows.Options{
			WebviewIsTransparent:              false,
			WindowIsTranslucent:               false,
			DisableFramelessWindowDecorations: false,
			BackdropType:                      windows.Auto,
			Theme:                             winTheme,
			WebviewUserDataPath:               userDataPath,
			WindowClassName:                   appWindowClassName,
			CustomTheme: &windows.ThemeSettings{
				DarkModeTitleBar:           windows.RGB(18, 18, 20),
				DarkModeTitleBarInactive:   windows.RGB(18, 18, 20),
				DarkModeTitleText:          windows.RGB(244, 244, 245),
				DarkModeTitleTextInactive:  windows.RGB(161, 161, 170),
				DarkModeBorder:             windows.RGB(39, 39, 42),
				DarkModeBorderInactive:     windows.RGB(39, 39, 42),
				LightModeTitleBar:          windows.RGB(228, 228, 231),
				LightModeTitleBarInactive:  windows.RGB(228, 228, 231),
				LightModeTitleText:         windows.RGB(9, 9, 11),
				LightModeTitleTextInactive: windows.RGB(82, 82, 91),
				LightModeBorder:            windows.RGB(203, 213, 225),
				LightModeBorderInactive:    windows.RGB(203, 213, 225),
			},
		},
		Mac: &mac.Options{
			TitleBar:                     mac.TitleBarHiddenInset(),
			Appearance:                   macAppearance,
			DisableEscapeExitsFullscreen: true,
			About: &mac.AboutInfo{
				Title:   "Tally Server Pro",
				Message: "Broadcast Tally Signaling Hub\n" + AppVersion,
				Icon:    appIconPNG,
			},
		},
		Linux: &linux.Options{
			Icon:             appIconPNG,
			WebviewGpuPolicy: linux.WebviewGpuPolicyOnDemand,
			ProgramName:      "TallyServerPro",
		},
	})
	if err != nil {
		log.Fatal(err)
	}
}

package main

import (
	"embed"
	"fmt"
	"os"
	"path/filepath"

	"rawrequest/internal/app"
	"rawrequest/internal/cli"
	mcpserver "rawrequest/internal/mcp"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/mac"
)

//go:embed all:frontend/dist
var assets embed.FS

//go:embed examples/*
var examplesFS embed.FS

func main() {
	// Check for CLI mode
	if opts := cli.Parse(os.Args); opts != nil {
		suppressGUI()
		opts.SecretResolver = initSecretResolver()
		if opts.Command == cli.CommandMCP {
			if err := startMCPServer(opts); err != nil {
				fmt.Fprintf(os.Stderr, "MCP server error: %v\n", err)
				os.Exit(1)
			}
			os.Exit(0)
		}
		if opts.Command == cli.CommandService {
			if err := app.StartServiceServer(opts); err != nil {
				fmt.Fprintf(os.Stderr, "Service error: %v\n", err)
				os.Exit(1)
			}
			os.Exit(0)
		}
		exitCode := cli.Run(opts, app.Version)
		os.Exit(exitCode)
	}

	// GUI mode - Create an instance of the app structure
	a := app.NewApp(examplesFS)

	// Create application with options
	err := wails.Run(&options.App{
		Title:       "RawRequest",
		Width:       1024,
		Height:      768,
		MinWidth:    400,
		MinHeight:   300,
		StartHidden: true, // Start hidden to prevent white flash before styling loads
		Mac: &mac.Options{
			DisableZoom: false,
			TitleBar:    mac.TitleBarDefault(),
		},
		AssetServer: &assetserver.Options{
			Assets: assets,
		},
		BackgroundColour: &options.RGBA{R: 9, G: 9, B: 11, A: 1}, // zinc-950
		OnStartup:        a.Startup,
		OnDomReady:       a.OnDomReady,
		OnBeforeClose:    a.OnBeforeClose,
		OnShutdown:       a.Shutdown,
		Bind: []interface{}{
			a,
		},
	})

	if err != nil {
		println("Error:", err.Error())
	}
}

func initSecretResolver() cli.SecretResolver {
	configDir, err := os.UserConfigDir()
	if err != nil {
		configDir = filepath.Join(os.Getenv("HOME"), ".config")
	}
	vaultDir := filepath.Join(configDir, "rawrequest", "secrets")

	vault, err := app.NewSecretVault(vaultDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Warning: secret vault unavailable: %v\n", err)
		return nil
	}
	return vault
}

func startMCPServer(opts *cli.Options) error {
	return mcpserver.Serve(mcpserver.Options{
		DefaultEnv:        opts.Environment,
		SecretResolver:    opts.SecretResolver,
		Version:           app.Version,
		Workspace:         opts.Workspace,
		AllowHosts:        opts.AllowHosts,
		AllowSecretStores: opts.AllowSecretStores,
	})
}

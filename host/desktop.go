package main

import (
	_ "embed"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"syscall"

	"fyne.io/systray"
)

//go:embed icons/tray.ico
var trayICO []byte

//go:embed icons/tray.png
var trayPNG []byte

func runTray(app *App) {
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	go func() { <-stop; systray.Quit() }()

	systray.Run(func() {
		if runtime.GOOS == "windows" {
			systray.SetIcon(trayICO)
		} else {
			systray.SetIcon(trayPNG)
		}
		systray.SetTooltip("Playloft is hosting your media")
		open := systray.AddMenuItem("Open Playloft", "Show the library")
		systray.AddSeparator()
		quit := systray.AddMenuItem("Stop Hosting & Quit", "Other devices will lose access until you start Playloft again")
		show := func() { openWindow(app.launchURL()) }
		systray.SetOnTapped(show)
		go func() {
			for {
				select {
				case <-open.ClickedCh:
					show()
				case <-quit.ClickedCh:
					systray.Quit()
					return
				}
			}
		}()
	}, nil)
}

// openWindow shows the interface in a window of its own when a Chromium-based
// browser is installed (Windows always has Edge), or else in the default browser.
func openWindow(url string) {
	var candidates []string
	if runtime.GOOS == "windows" {
		for _, root := range []string{os.Getenv("ProgramFiles(x86)"), os.Getenv("ProgramFiles"), os.Getenv("LocalAppData")} {
			candidates = append(candidates,
				filepath.Join(root, "Microsoft", "Edge", "Application", "msedge.exe"),
				filepath.Join(root, "Google", "Chrome", "Application", "chrome.exe"))
		}
	} else {
		candidates = []string{"google-chrome", "chromium", "chromium-browser", "microsoft-edge", "brave-browser"}
	}
	for _, c := range candidates {
		p, err := exec.LookPath(c)
		if err != nil {
			continue
		}
		if start(p, "--app="+url, "--window-size=1200,820") == nil {
			return
		}
	}
	var err error
	if runtime.GOOS == "windows" {
		err = start("rundll32", "url.dll,FileProtocolHandler", url)
	} else {
		err = start("xdg-open", url)
	}
	if err != nil {
		log.Printf("cannot open a window (%v). Open this in your browser instead: %s", err, url)
	}
}

func start(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
}

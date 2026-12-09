//go:build windows

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/ebenderooock/loom/internal/kernel/config"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"golang.org/x/sys/windows/svc"
)

const trayRunKey = `Software\Microsoft\Windows\CurrentVersion\Run`

func cmdTray(ctx context.Context, args []string) (retErr error) {
	fs := flag.NewFlagSet("tray", flag.ContinueOnError)
	noOpen := fs.Bool("no-open", false, "do not open the browser on startup")
	enableStartup := fs.Bool("enable-startup", false, "enable startup at sign-in for this user, then exit")
	disableStartup := fs.Bool("disable-startup", false, "disable startup at sign-in for this user, then exit")
	quit := fs.Bool("quit", false, "stop this user's running tray instance")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 || (*enableStartup && *disableStartup) ||
		(*quit && (*enableStartup || *disableStartup)) {
		return fmt.Errorf("tray requires no positional arguments and at most one startup/quit action")
	}
	defer func() {
		if retErr != nil {
			showTrayError(retErr)
		}
	}()
	isService, err := svc.IsWindowsService()
	if err != nil {
		return fmt.Errorf("detect Windows service: %w", err)
	}
	if isService || windows.GetCurrentProcessToken().IsElevated() {
		return fmt.Errorf("tray mode must run as your ordinary signed-in user, not as a service or administrator")
	}
	var session uint32
	if err := windows.ProcessIdToSessionId(windows.GetCurrentProcessId(), &session); err != nil {
		return fmt.Errorf("inspect desktop session: %w", err)
	}
	if session == 0 {
		return fmt.Errorf("tray mode requires an interactive signed-in desktop session")
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return fmt.Errorf("read tray user identity: %w", err)
	}
	class := "LoomTray-" + user.User.Sid.String()
	if *quit {
		return stopTrayWindow(class)
	}
	if *enableStartup || *disableStartup {
		return setTrayStartup(*enableStartup)
	}
	if err := refuseTrayService(); err != nil {
		return err
	}
	root, err := windows.KnownFolderPath(windows.FOLDERID_LocalAppData, 0)
	if err != nil {
		return fmt.Errorf("locate per-user data: %w", err)
	}
	name, err := windows.UTF16PtrFromString(`Local\` + class)
	if err != nil {
		return err
	}
	mutex, err := windows.CreateMutex(nil, false, name)
	if mutex != 0 {
		defer windows.CloseHandle(mutex)
	}
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		if *noOpen {
			return nil
		}
		return postTrayAction(class, trayOpenMessage)
	}
	if err != nil {
		return fmt.Errorf("create tray instance lock: %w", err)
	}
	configPath, logPath, err := prepareTrayConfig(filepath.Join(root, "Loom"))
	if err != nil {
		return err
	}
	cfg, err := config.Load(configPath)
	if err != nil {
		return fmt.Errorf("load tray configuration: %w", err)
	}
	baseURL, err := trayHTTPURL(cfg.HTTP.Addr, cfg.HTTP.URLBase)
	if err != nil {
		return err
	}

	hideOwnTrayConsole()
	workerCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	finished := make(chan struct{})
	var workerErr error
	go func() {
		defer close(finished)
		workerErr = runServiceWorker(workerCtx, configPath, logPath)
	}()
	if !*noOpen {
		go func() {
			if err := openTrayWhenReady(workerCtx, baseURL); err != nil && workerCtx.Err() == nil {
				showTrayError(err)
			}
		}()
	}
	uiErr := runTrayWindow(workerCtx, class, baseURL, filepath.Dir(logPath), finished, cancel)
	cancel()
	<-finished
	return errors.Join(uiErr, workerErr)
}

func refuseTrayService() error {
	manager, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return fmt.Errorf("inspect installed service: %w", err)
	}
	defer windows.CloseServiceHandle(manager)
	name, err := windows.UTF16PtrFromString("Loom")
	if err != nil {
		return err
	}
	service, err := windows.OpenService(manager, name, windows.SERVICE_QUERY_STATUS)
	if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("inspect Loom service: %w", err)
	}
	defer windows.CloseServiceHandle(service)
	return fmt.Errorf("Loom is installed as a Windows service; use its installer to switch to tray mode")
}

func trayStartupCommand() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	return syscall.EscapeArg(exe) + " tray --no-open", nil
}

func trayStartupEnabled() (bool, error) {
	key, err := registry.OpenKey(registry.CURRENT_USER, trayRunKey, registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer key.Close()
	value, _, err := key.GetStringValue("Loom")
	if errors.Is(err, registry.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	expected, err := trayStartupCommand()
	if err != nil {
		return false, err
	}
	if !strings.EqualFold(value, expected) {
		return false, fmt.Errorf("a different Loom startup command is registered; review it in Windows Startup settings")
	}
	return true, nil
}

func setTrayStartup(enabled bool) error {
	if _, err := trayStartupEnabled(); err != nil {
		return fmt.Errorf("inspect current-user startup: %w", err)
	}
	key, _, err := registry.CreateKey(registry.CURRENT_USER, trayRunKey, registry.SET_VALUE)
	if err != nil {
		return fmt.Errorf("open current-user startup: %w", err)
	}
	defer key.Close()
	if !enabled {
		if err := key.DeleteValue("Loom"); err != nil && !errors.Is(err, registry.ErrNotExist) {
			return fmt.Errorf("disable tray startup: %w", err)
		}
		return nil
	}
	command, err := trayStartupCommand()
	if err != nil {
		return err
	}
	if err := key.SetStringValue("Loom", command); err != nil {
		return fmt.Errorf("enable tray startup: %w", err)
	}
	return nil
}

func openTrayWhenReady(ctx context.Context, baseURL string) error {
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	client := &http.Client{Timeout: 3 * time.Second}
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"readyz", nil)
		if err != nil {
			return err
		}
		response, err := client.Do(request)
		if err == nil {
			response.Body.Close()
			if response.StatusCode == http.StatusOK {
				return openTrayTarget(baseURL)
			}
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("Loom did not become ready; use the tray menu to open its logs: %w", ctx.Err())
		case <-ticker.C:
		}
	}
}

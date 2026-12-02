package piatelier

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"
)

const notifyTimeout = 5 * time.Second

type CompletionNotification struct {
	ProjectName        string
	SessionName        string
	CompletedToolCount int
	FailedToolCount    int
}

type NotifyExecFunc func(ctx context.Context, name string, args []string, extraEnv []string) error

// CompletionNotifier sends best-effort OS notifications on macOS and Windows
// when a turn settles or input is requested.
type CompletionNotifier struct {
	mu              sync.Mutex
	platform        string
	isEnabled       func() bool
	execFn          NotifyExecFunc
	settledNotified bool
	inputRequests   map[string]bool
}

func NewCompletionNotifier(isEnabled func() bool, platform string, execFn NotifyExecFunc) *CompletionNotifier {
	if platform == "" {
		platform = runtime.GOOS
	}
	if execFn == nil {
		execFn = defaultNotifyExec
	}
	return &CompletionNotifier{
		platform:      platform,
		isEnabled:     isEnabled,
		execFn:        execFn,
		inputRequests: make(map[string]bool),
	}
}

func (n *CompletionNotifier) RunStarted() {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.settledNotified = false
	clear(n.inputRequests)
}

func (n *CompletionNotifier) Reset() {
	n.RunStarted()
}

func (n *CompletionNotifier) TurnSettled(info CompletionNotification) {
	n.mu.Lock()
	if n.settledNotified {
		n.mu.Unlock()
		return
	}
	n.settledNotified = true
	enabled := n.isEnabled != nil && n.isEnabled()
	n.mu.Unlock()
	if !enabled {
		return
	}
	n.deliver("turn-settled", info)
}

func (n *CompletionNotifier) InputRequested(toolCallID string, info CompletionNotification) {
	id := SanitizeInline(toolCallID)
	if id == "" {
		return
	}
	n.mu.Lock()
	if n.inputRequests[id] {
		n.mu.Unlock()
		return
	}
	n.inputRequests[id] = true
	enabled := n.isEnabled != nil && n.isEnabled()
	n.mu.Unlock()
	if !enabled {
		return
	}
	n.deliver("input-requested", info)
}

func (n *CompletionNotifier) deliver(kind string, info CompletionNotification) {
	title := formatNotificationTitle(info)
	body := formatNotificationBody(kind, info)
	ctx, cancel := context.WithTimeout(context.Background(), notifyTimeout)
	go func() {
		defer cancel()
		switch n.platform {
		case "darwin":
			args := []string{
				"-e", "on run argv",
				"-e", "display notification (item 2 of argv) with title (item 1 of argv)",
				"-e", "end run",
				"--", title, body,
			}
			_ = n.execFn(ctx, "osascript", args, nil)
		case "windows":
			script := strings.Join([]string{
				"$ErrorActionPreference = 'Stop'",
				"[Windows.UI.Notifications.ToastNotificationManager, Windows.UI.Notifications, ContentType = WindowsRuntime] > $null",
				"[Windows.UI.Notifications.ToastNotification, Windows.UI.Notifications, ContentType = WindowsRuntime] > $null",
				"$template = [Windows.UI.Notifications.ToastTemplateType]::ToastText02",
				"$xml = [Windows.UI.Notifications.ToastNotificationManager]::GetTemplateContent($template)",
				"$texts = $xml.GetElementsByTagName('text')",
				"$texts.Item(0).AppendChild($xml.CreateTextNode($env:PI_ATELIER_NOTIFICATION_TITLE)) > $null",
				"$texts.Item(1).AppendChild($xml.CreateTextNode($env:PI_ATELIER_NOTIFICATION_BODY)) > $null",
				"$toast = [Windows.UI.Notifications.ToastNotification]::new($xml)",
				"[Windows.UI.Notifications.ToastNotificationManager]::CreateToastNotifier('Pi Atelier').Show($toast)",
			}, "; ")
			extra := []string{
				"PI_ATELIER_NOTIFICATION_TITLE=" + title,
				"PI_ATELIER_NOTIFICATION_BODY=" + body,
			}
			_ = n.execFn(ctx, "powershell.exe", []string{"-NoProfile", "-NonInteractive", "-WindowStyle", "Hidden", "-Command", script}, extra)
		}
	}()
}

func formatNotificationTitle(info CompletionNotification) string {
	project := TruncateRunes(SanitizeInline(info.ProjectName), 80)
	if project != "" {
		return "Pi Atelier · " + project
	}
	return "Pi Atelier"
}

func formatNotificationBody(kind string, info CompletionNotification) string {
	parts := []string{"Turn settled"}
	if kind == "input-requested" {
		parts[0] = "Input requested"
	}
	if s := TruncateRunes(SanitizeInline(info.SessionName), 100); s != "" {
		parts = append(parts, s)
	}
	if kind == "turn-settled" {
		if info.CompletedToolCount > 0 {
			parts = append(parts, fmt.Sprintf("%d done", info.CompletedToolCount))
		}
		if info.FailedToolCount > 0 {
			parts = append(parts, fmt.Sprintf("%d failed", info.FailedToolCount))
		}
	}
	return strings.Join(parts, " · ")
}

func defaultNotifyExec(ctx context.Context, name string, args []string, extraEnv []string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	if len(extraEnv) > 0 {
		cmd.Env = append(os.Environ(), extraEnv...)
	}
	return cmd.Run()
}

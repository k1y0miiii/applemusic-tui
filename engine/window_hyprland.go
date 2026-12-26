package engine

// Wayland forbids clients from positioning their own windows, and Hyprland
// ignores minimize, so the CDP offscreen/minimize strategy cannot hide the
// browser there. Instead the whole window is moved to a hidden special
// workspace via hyprctl; audio keeps playing because occlusion throttling is
// disabled at launch.

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/chromedp/chromedp"
)

// hyprctl can write the actual error to stdout and return status 7.
// Keep one line of diagnostics for the terminal, never the clients list.
func runHyprctl(ctx context.Context, args ...string) ([]byte, error) {
	out, err := exec.CommandContext(ctx, "hyprctl", args...).Output()
	if err == nil {
		return out, nil
	}
	detail := strings.TrimSpace(string(out))
	if exit, ok := err.(*exec.ExitError); ok && detail == "" {
		detail = strings.TrimSpace(string(exit.Stderr))
	}
	if detail != "" && !strings.HasPrefix(detail, "[") && !strings.HasPrefix(detail, "{") {
		line, _, _ := strings.Cut(detail, "\n")
		return nil, fmt.Errorf("hyprctl %s: %.180s (%w)", args[0], line, err)
	}
	return nil, fmt.Errorf("hyprctl %s: %w", args[0], err)
}

var hyprctlRun = func(ctx context.Context, args ...string) error {
	_, err := runHyprctl(ctx, args...)
	return err
}

var hyprctlOutput = runHyprctl

var hyprctlAvailable = func() bool {
	_, err := exec.LookPath("hyprctl")
	return err == nil
}

type hyprlandWindowController struct{ pid int }

// hide moves the window to the hidden special workspace. hyprctl's exit code
// alone cannot tell us it worked: without the Lua config manager (e.g.
// Hyprland 0.55) `eval` replies "eval is only supported with the lua config
// manager" yet still exits 0, and the Lua script itself
// exits 0 when the window isn't mapped yet. So success is judged by where the
// window actually ended up (via `hyprctl clients -j`), retrying both forms
// until it's parked or ctx runs out.
func (h hyprlandWindowController) hide(ctx context.Context) error {
	for {
		evalErr := hyprctlRun(ctx, "eval", hyprlandHideScript(h.pid))
		ok, known := h.parked(ctx)
		if !known {
			// Can't verify placement; fall back to the old exit-code check
			// so startup still works if `clients -j` is ever unavailable.
			if evalErr == nil {
				return nil
			}
			return hyprctlRun(ctx, "dispatch", "movetoworkspacesilent",
				fmt.Sprintf("special:amtui,pid:%d", h.pid))
		}
		if ok {
			return nil
		}

		_ = hyprctlRun(ctx, "dispatch", "movetoworkspacesilent",
			fmt.Sprintf("special:amtui,pid:%d", h.pid))
		if ok, _ := h.parked(ctx); ok {
			return nil
		}

		select {
		case <-ctx.Done():
			return fmt.Errorf("browser window (pid %d) not moved to special:amtui: %w", h.pid, ctx.Err())
		case <-time.After(100 * time.Millisecond):
		}
	}
}

type hyprlandWorkspace struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

// Check the actual destination. Some versions accept an unsupported command
// with exit code zero, so a successful process alone is not enough.
func (h hyprlandWindowController) onWorkspace(ctx context.Context, target hyprlandWorkspace) (bool, error) {
	out, err := hyprctlOutput(ctx, "clients", "-j")
	if err != nil {
		return false, err
	}
	var clients []struct {
		Pid       int               `json:"pid"`
		Workspace hyprlandWorkspace `json:"workspace"`
	}
	if err := json.Unmarshal(out, &clients); err != nil {
		return false, fmt.Errorf("hyprctl clients: %w", err)
	}
	found := false
	for _, c := range clients {
		if c.Pid != h.pid {
			continue
		}
		found = true
		if target.ID > 0 {
			if c.Workspace.ID != target.ID {
				return false, nil
			}
		} else if c.Workspace.Name != target.Name {
			return false, nil
		}
	}
	return found, nil
}

func (h hyprlandWindowController) parked(ctx context.Context) (ok bool, known bool) {
	ok, err := h.onWorkspace(ctx, hyprlandWorkspace{Name: "special:amtui"})
	return ok, err == nil
}

// hyprlandHideScript moves the window owning pid to the hidden special
// workspace without following it. hl.get_window resolves the pid selector;
// a missing window is left alone rather than moving whatever is focused.
func hyprlandHideScript(pid int) string {
	return fmt.Sprintf(`local w = hl.get_window("pid:%d")
if not w then return end
hl.dispatch(hl.dsp.window.move({ window = w, workspace = "special:amtui", follow = false }))`, pid)
}

// The Lua config manager parses legacy "dispatch movetoworkspace" as
// Lua and rejects it. Resolve both objects in Hyprland, without interpolating
// a user-controlled workspace name into the script.
func hyprlandShowScript(pid int) string {
	return fmt.Sprintf(`local w = hl.get_window("pid:%d")
local ws = hl.get_active_workspace()
if not w or not ws then return end
hl.dispatch(hl.dsp.window.move({ window = w, workspace = ws, follow = true }))`, pid)
}

func (h hyprlandWindowController) show(ctx context.Context) error {
	out, err := hyprctlOutput(ctx, "activeworkspace", "-j")
	if err != nil {
		return err
	}
	var workspace hyprlandWorkspace
	if err := json.Unmarshal(out, &workspace); err != nil {
		return fmt.Errorf("hyprctl activeworkspace: %w", err)
	}
	target := fmt.Sprint(workspace.ID)
	if workspace.ID <= 0 {
		if workspace.Name == "" {
			return fmt.Errorf("no active workspace")
		}
		target = "name:" + workspace.Name
	}
	luaErr := hyprctlRun(ctx, "eval", hyprlandShowScript(h.pid))
	if moved, verifyErr := h.onWorkspace(ctx, workspace); moved {
		return nil
	} else if verifyErr != nil && luaErr == nil {
		return verifyErr
	}
	// Older Hyprland versions only support the original dispatch syntax.
	legacyErr := hyprctlRun(ctx, "dispatch", "movetoworkspace", fmt.Sprintf("%s,pid:%d", target, h.pid))
	moved, verifyErr := h.onWorkspace(ctx, workspace)
	if moved {
		return nil
	}
	if luaErr != nil && legacyErr != nil {
		return fmt.Errorf("%w / %v", luaErr, legacyErr)
	}
	if legacyErr != nil {
		return legacyErr
	}
	if verifyErr != nil {
		return verifyErr
	}
	return fmt.Errorf("browser window did not move to workspace %s", target)
}

func (h hyprlandWindowController) parkOffscreen(ctx context.Context) error {
	return h.hide(ctx)
}

func (h hyprlandWindowController) minimize(ctx context.Context) error {
	return h.hide(ctx)
}

// ponytail: no bring-back on Hyprland — hidden windows keep rendering, so
// playback starts fine in the special workspace; restoring would flash the
// browser over the TUI. Add movetoworkspace recovery if hidden stalls appear.
func (h hyprlandWindowController) ensurePlayable(ctx context.Context) error {
	return nil
}

func browserPID(ctx context.Context) int {
	if c := chromedp.FromContext(ctx); c != nil && c.Browser != nil {
		if p := c.Browser.Process(); p != nil {
			return p.Pid
		}
	}
	return 0
}

func newWindowController(pid int) windowController {
	if pid > 0 && os.Getenv("HYPRLAND_INSTANCE_SIGNATURE") != "" && hyprctlAvailable() {
		return hyprlandWindowController{pid: pid}
	}
	return defaultWindowController()
}

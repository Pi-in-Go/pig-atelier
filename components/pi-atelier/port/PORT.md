# Pi Atelier Go Port Map

- **Upstream:** [michaelmjhhhh/pi-atelier](https://github.com/michaelmjhhhh/pi-atelier)
- **Pinned commit:** `36367c82149e92093e7d2b987f65893e89bc19f2` (v0.23.0+, MIT)
- **Target runtime:** PiG 1.0.0 (`github.com/Pi-in-Go/PiG/extensions/sdk v0.9.6`) with fused extension realization and a native D91 Go frontend slot member.

## Module Mapping

| Upstream TypeScript module | Go counterpart | Status | Notes |
| --- | --- | --- | --- |
| `extensions/index.ts` | `components/pi-atelier/extensions/pi-atelier/extension.go` | Ported | Lifecycle hooks (`session_start`, `session_tree`, `agent_start`, `turn_start`, `before_provider_request`, `message_update`, `message_end`, `tool_execution_start`, `tool_execution_end`, `tool_result`, `turn_end`, `agent_settled`, `session_shutdown`), `/atelier` command tree, control center & settings menus, and JSON state publishing. |
| `src/config.ts`, `src/display.ts`, `src/types.ts` | `components/pi-atelier/extensions/pi-atelier/config.go` | Ported | Persistent `pi-atelier.json` via `sdk.AgentDir()`, user vs trusted project layering, user-only key enforcement, presets (`editorial` with `performance` enabled by default per commit `6ebcd0279c`, `minimal`, `classic`), `hiddenFooterFields`, sidebar width/style/anchor/reserved rows, and atomic saves. |
| `src/text.ts`, `src/metrics.ts`, `src/display-path.ts` | `components/pi-atelier/extensions/pi-atelier/text.go` | Ported | Inline ANSI/control sanitization with a plain-ASCII fast path, rune truncation, compact token/duration/TTFT/TPS/cost formatters. |
| `src/run-activity.ts`, `src/activity.ts` | `components/pi-atelier/extensions/pi-atelier/run_activity.go` | Ported | Run phase tracking, live/recent tool summaries, 200ms streamed token-estimate sampling after the 500ms TPS window, monotonic revision, TTFT/TPS calculation, and 3-second completion glow window. |
| `src/workspace-pulse.ts` | `components/pi-atelier/extensions/pi-atelier/workspace_pulse.go` | Ported | Read-only `git status --porcelain=v2 --branch` / `git diff --numstat` inspection with knownRoot reuse, `# branch.oid` diff baselines, `--no-optional-locks`, conflict detection, and sorted per-file diff stats. |
| `src/todos.ts` | `components/pi-atelier/extensions/pi-atelier/todos.go` | Ported | Classic `todo` (`todos`) and task-list (`tasks`) detail normalization plus branch reconstruction. |
| `src/session-recap.ts` | `components/pi-atelier/extensions/pi-atelier/session_recap.go` | Ported | `pi-atelier:goal` and `pi-atelier:recap` custom session entry persistence, `/atelier goal` handling, active-TODO status precedence, and assistant reply fallback extraction. |
| `src/completion-notifier.ts` | `components/pi-atelier/extensions/pi-atelier/completion_notifier.go` | Ported | Deduplicated macOS (`osascript`) and Windows (`powershell.exe` toast) notifications on turn settlement and input requests. |
| `src/palette.ts` | `piglets/pig-atelier/frontend/sanitize_palette.go` | Ported | Upstream truecolor role palette, tint blending, ANSI width/truncation helpers, and full C0/C1/ESC/tab/CR terminal sanitization. |
| `src/footer.ts`, `src/sidebar.ts`, `src/split-pane.ts` | `piglets/pig-atelier/frontend/layout.go` | Ported | Responsive status rail, framed/minimal sidebar panels (Session, Activity with reserved tool rows and 3s glow, TODOs, Context bar, Workspace pulse), top/bottom anchor, manual min-width and auto hysteresis. |
| `src/editor.ts`, `src/menu.ts`, `src/settings-workspace.ts`, `src/overlay-lifecycle.ts`, `src/shortcuts.ts` | `piglets/pig-atelier/frontend/frontend.go` + `extension.go` | Ported (host-native) | D91 frontend renders editor, selectors, settings, overlays, and F6 shortcut; control center and settings pages run through PiG's native `ctx.Select` dialog surface. |
| `src/state.ts`, `src/bounded-file.ts` | `extension.go` + `config.go` | Ported | Consolidated into `Runtime` state and atomic config IO. |
| `src/sidebar-panels.ts` (third-party event bus contributions) | Deferred | Deferred | Built-in panel layout (`session`, `agent`, `activity`, `alerts`, `todos`, `context`, `prefill`, `workspace`, `usage`, `subagents`, `tools`) is persisted and normalized; dynamic cross-extension `pi-atelier:sidebar-panels` event-bus contributions are deferred. |
| `src/session-recap-runner.ts`, `src/session-summarizer.ts` | Deferred | Deferred | Session goal and recap entries are stored, reconstructed across branches, and rendered; background LLM summarization requests after `agent_settled` are deferred so the port makes zero unsolicited model calls. |
| `src/prefill.ts` | Deferred | Deferred | Config keys (`prefillEnabled`, `prefillViews`, `prefillProviders`) are preserved in `pi-atelier.json`; live `return_progress` request injection and `provider_stream_event` prefill bar rendering are deferred. |
| `src/subagent-usage.ts`, `src/subagent-usage-view.ts`, `src/subagent-cost-chart.ts`, `src/subagent-cost-history.ts`, `src/subagent-cost-image.ts` | Deferred | Deferred | `/atelier usage` reports session tool counts; Kitty/PNG subagent cost chart rendering is deferred. |
| `src/image-compositor.ts` | Deferred | Deferred | Terminal-specific inline PNG image compositing is not ported in the text-cell D91 frontend. |

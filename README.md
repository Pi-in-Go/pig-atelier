# pig-atelier

A clean Go port of [michaelmjhhhh/pi-atelier](https://github.com/michaelmjhhhh/pi-atelier) (commit `6ebcd0279c`, v0.22.0+, MIT) for [PiG v0.9.0](https://github.com/MichaelKinsy/PiG), packaged as a standalone component and a fused D91 Piglet.

## Structure

- `components/pi-atelier/` - Go PiG extension (`github.com/MichaelKinsy/PiG/extensions/sdk v0.9.0`) managing persistent `pi-atelier.json` config (via `sdk.AgentDir()`), live run/tool activity tracking, TTFT/TPS response speed metrics, read-only Git workspace pulse, TODO normalization, session goal/recap entries, macOS/Windows completion notifications, and `/atelier` commands.
- `piglets/pig-atelier/` - Fused Piglet manifest (`piglet.yaml`) and native D91 Go frontend rendering Atelier's responsive status rail (with response speed shown by default) and live right-hand activity sidebar.
- `components/pi-atelier/port/PORT.md` - Module-by-module port map covering ported and deferred upstream surfaces.

## Commands

```text
/atelier                              open the Pi Atelier Control Center (or press F6)
/atelier settings [general|rail|sidebar|recap]
/atelier display                      open Status rail settings
/atelier preset <editorial|minimal|classic>
/atelier sidebar [auto|manual|on|off|tools|width <28-72>|anchor <top|bottom>|style <framed|minimal>]
/atelier goal <text>                  set the session goal (empty clears; "auto" marks regenerate)
/atelier usage                        show tool activity summary
/atelier enable|disable               enable or disable Pi Atelier
```

## Development

```sh
gofmt -l components piglets
go -C components/pi-atelier/extensions/pi-atelier test -count=1 -race ./...
go -C piglets/pig-atelier/frontend test -count=1 -race ./...
```

## License

MIT. See [LICENSE](LICENSE), [components/pi-atelier/CREDITS.md](components/pi-atelier/CREDITS.md), and [piglets/pig-atelier/CREDITS.md](piglets/pig-atelier/CREDITS.md).

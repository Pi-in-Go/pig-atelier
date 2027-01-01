<p align="center">
  <img src="https://raw.githubusercontent.com/Pi-in-Go/pig-atelier/main/assets/card.webp" alt="pig-atelier — PiG Piglet" width="100%">
</p>

<h1 align="center">pig-atelier</h1>

<p align="center">
  Go port of pi-atelier for PiG with a responsive status rail and live activity sidebar.
</p>

<p align="center">
  <a href="https://github.com/Pi-in-Go/pig-atelier/actions/workflows/ci.yml"><img src="https://github.com/Pi-in-Go/pig-atelier/actions/workflows/ci.yml/badge.svg?branch=main" alt="CI"></a>
  <img src="https://img.shields.io/badge/Go-1.26+-00ADD8" alt="Go: 1.26+">
  <a href="LICENSE"><img src="https://img.shields.io/badge/License-MIT-blue" alt="License: MIT"></a>
  <br>
  <a href="https://github.com/michaelmjhhhh/pi-atelier"><img src="https://img.shields.io/badge/Upstream-pi--atelier%20v0.23.0+-8A2BE2" alt="Upstream: pi-atelier v0.23.0+"></a>
  <a href="https://pi-in-go.dev"><img src="https://img.shields.io/badge/PiG-1.0.0-25c99b" alt="PiG: 1.0.0"></a>
</p>

---

`pig-atelier` ports [michaelmjhhhh/pi-atelier](https://github.com/michaelmjhhhh/pi-atelier) v0.23.0 (commit `36367c8214`, MIT) to [PiG](https://github.com/Pi-in-Go/PiG) 1.0.0 (SDK `v0.9.6`) as a standalone extension package and fused Piglet binary.

## Build and run

Requires Go 1.26+ and a matching `pig` binary.

```sh
mkdir -p dist/staged/piglets/pig-atelier/packages
cp -R piglets/pig-atelier/. dist/staged/piglets/pig-atelier/
cp -R components/pi-atelier dist/staged/piglets/pig-atelier/packages/pi-atelier
sed 's|local:\.\./\.\./components/pi-atelier|local:./packages/pi-atelier|g' \
  piglets/pig-atelier/piglet.yaml > dist/staged/piglets/pig-atelier/piglet.yaml

pig piglet validate dist/staged/piglets/pig-atelier/piglet.yaml
pig piglet build dist/staged/piglets/pig-atelier/piglet.yaml --format binary --out ./pig-atelier
./pig-atelier
```

## Commands

| Command | Purpose |
| --- | --- |
| `/atelier` (or `F6`) | Open the Pi Atelier Control Center |
| `/atelier settings [general\|rail\|sidebar\|recap]` | Configure rail, sidebar, and recap options |
| `/atelier display` | Open status rail settings |
| `/atelier preset <editorial\|minimal\|classic>` | Switch visual preset |
| `/atelier sidebar [auto\|manual\|on\|off\|tools\|width <28-72>\|anchor <top\|bottom>\|style <framed\|minimal>]` | Control the activity sidebar |
| `/atelier goal <text>` | Set or clear the session goal |
| `/atelier usage` | Show tool activity summary |
| `/atelier enable\|disable` | Toggle Pi Atelier |

## Layout

```text
components/pi-atelier/        Go extension (config, metrics, git pulse, notifications, /atelier)
piglets/pig-atelier/          Piglet manifest, terminal frontend, PARITY.md, proof/
piglets/pig-atelier-batteries/ Extended Piglet composition
```

## Test

```sh
go -C components/pi-atelier/extensions/pi-atelier test -count=1 ./...
go -C piglets/pig-atelier/frontend test -count=1 ./...
```

## Upstream and license

Unofficial Go port of [michaelmjhhhh/pi-atelier](https://github.com/michaelmjhhhh/pi-atelier). Licensed under [MIT](LICENSE); see [`components/pi-atelier/CREDITS.md`](components/pi-atelier/CREDITS.md) and [`components/pi-atelier/provenance.json`](components/pi-atelier/provenance.json).

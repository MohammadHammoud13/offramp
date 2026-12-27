# Split Tunnel

Choose which Windows apps skip your VPN. Listed apps use your normal internet, and everything else stays on the VPN.

It is a command-line program for now. A window with a checklist comes next.

## What you need

- Windows 10 or 11, 64-bit
- Go 1.27.5 or newer
- `wintun.dll` (amd64) from [wintun.net](https://www.wintun.net), placed next to `splittunnel.exe`
- A running VPN. Only Proton VPN, with its kill switch off, has been tested

## Build

```powershell
go build -o splittunnel.exe .
```

## Choose the apps

Create `config.json` next to `splittunnel.exe`. List the full path of each app that should skip the VPN:

```json
{"direct": ["C:\\Program Files\\Mozilla Firefox\\firefox.exe"]}
```

Without this file, every app uses the VPN. Restart the engine after a change.

## Run

Connect the VPN, then open a terminal as administrator:

```powershell
.\splittunnel.exe run
```

Press Ctrl+C to stop. The adapter, routes and firewall rules are temporary and go away with the program.

To log every connection, including the addresses visited:

```powershell
.\splittunnel.exe run --verbose
```

To see which apps are online and which way each one goes (no administrator needed):

```powershell
.\splittunnel.exe apps
```

## How it works

1. A virtual network adapter (Wintun) takes all IPv4 internet traffic.
2. For each connection, the engine asks Windows which app owns it.
3. It opens a new connection on the VPN adapter or the normal one, then copies data both ways.
4. A temporary firewall rule lets the engine out when the VPN blocks traffic outside its tunnel.

If the VPN drops, VPN apps lose their connection. They are never moved to the normal internet.

## Limits

- Name lookups (DNS) use the VPN for every app. While the VPN is down, apps outside it cannot look up new names.
- IPv6 internet traffic is blocked while the engine runs.
- Proton VPN's own programs always skip the VPN so that it can reconnect.
- If an update moves an app to a new path, the app goes back to the VPN.

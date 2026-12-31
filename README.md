# Offramp

Choose which Windows apps skip your VPN. A checked app is **direct**: it uses your normal internet, outside the VPN. Every other app stays on the VPN. Nothing is checked at first.

Offramp is a window with a checklist. The same engine also runs as a command line program, `splittunnel`. Both need administrator rights.

**Status:** tested on one Windows 11 PC with Proton VPN only, with its kill switch off.

## What you need

- Windows 10 or 11, 64-bit
- A running VPN
- The Microsoft Edge WebView2 runtime for the window (Windows 11 has it)

## Use

Download the zip from the [Releases page](https://github.com/MohammadHammoud13/offramp/releases) and unpack it. Keep `wintun.dll` in the same folder as `offramp.exe`. Connect the VPN, start `offramp.exe` and accept the administrator prompt.

- The gear button at the top right opens **Settings**, and the back arrow returns to the apps. Warnings show on both.
- Check an app to connect it directly. Its open connections are closed, so it reconnects the new way.
- The list shows online apps and checked apps. **Add app** picks an `.exe` that is not listed.
- **Sort by** orders the list by **Name** or **Data used**.
- The window shows speed and data used for **VPN** and **Direct**. Data used starts at zero with each start.
- Closing the window keeps Offramp running in the tray. Click the tray icon to open the pop-up, then **Open Offramp** or **Quit**. If the window is already open, the click brings it to the front. **Quit** stops the engine.
- Right-click the tray icon for a menu: open Offramp, show the direct apps, turn the taskbar speed on or off, or quit. While the VPN is lost or stuck and your normal internet works, it also has the **Let VPN apps connect directly** switch. The menu does not repeat the warning below.
- In **Settings**, **Show speed on the taskbar** adds a small meter. It hides while an app is full screen.
- In **Settings**, **Start with Windows** starts Offramp hidden in the tray when you sign in, without an administrator prompt. It works only when Offramp is in `C:\Program Files\Offramp`. Turning it on also locks that folder, so that normal programs cannot change it. Until the VPN connects, apps that are not checked have no internet. Turn it off before you move or delete Offramp.

### VPN apps

Programs in a VPN folder connect to internet addresses directly, so that the VPN can connect and reconnect. They are not in the app list. Proton VPN's folder is there at first. In **Settings**, under **VPN apps**, you choose your VPN's program (`.exe`) with **Add VPN**, and **Remove** takes it off. Offramp then uses the folder of that program, because most VPNs have more than one program. If the program is in a subfolder, such as one named after a version, choose the one in the VPN's main folder if there is one, or the entry can stop working after an update.

You can add several, if you have more than one VPN. The engine still uses one connected VPN at a time. Add only VPN folders: everything in them skips the VPN. If you remove a folder, that VPN may lose its connection.

A drive or share root is refused. So are the Windows folder and anything in it, and `Program Files`, `Program Files (x86)`, `ProgramData`, `Program Files\WindowsApps`, `Users`, your user folder, `AppData\Local`, `AppData\Roaming` and every folder that holds one of these. Folders inside them are fine, except inside Windows.

### If the VPN is lost or stuck

Offramp sends a Windows notification and, if your normal internet works, shows the switch **Let VPN apps connect directly**.

> **Warning:** with this switch on, your VPN apps use your normal internet. Sites can see your real address, and your normal name server sees the names your apps look up.

The switch is off at every start. It stays on when the VPN comes back, until you turn it off.

## Command line

```powershell
.\splittunnel.exe run
.\splittunnel.exe run --verbose
.\splittunnel.exe apps
```

`run` starts the engine (as administrator). Press Ctrl+C to stop. `--verbose` also logs the addresses visited. `apps` lists online apps and which way each one goes, without administrator rights.

The command line has no VPN switch. Only one engine can run at a time, window or command line.

## config.json

It sits next to the program. The window writes it for you. To edit it by hand, quit Offramp first, or your edit can be lost.

```json
{
  "direct": ["C:\\Program Files\\Mozilla Firefox\\firefox.exe"],
  "vpnFolders": ["C:\\Program Files\\Proton\\VPN"],
  "hideMeter": false
}
```

`direct` holds full paths of the apps that skip the VPN. `vpnFolders` holds full paths of the VPN folders. Without the key, it is Proton VPN's folder; `[]` means none. `hideMeter` turns the taskbar meter off. Other keys are rejected. The command line reads the file only when it starts.

## Build from source

You need Go 1.27.5 or newer and `wintun.dll` (amd64) from [wintun.net](https://www.wintun.net), placed next to the program you build.

Command line, in the repository root:

```powershell
go build -o splittunnel.exe .
```

Window:

```powershell
cd window
go build -tags production -trimpath -buildvcs=false -ldflags "-w -s -H windowsgui" -o offramp.exe .
```

## How it works

1. A virtual network adapter (Wintun) takes IPv4 internet traffic.
2. For each connection, the engine asks Windows which app owns it.
3. It opens a new connection on the VPN adapter or the normal one, then copies data both ways.
4. Temporary firewall rules let the engine out and block IPv6.

The adapter, routes and firewall rules go away when the program stops.

If the VPN drops, VPN apps lose their connection. They move to the normal internet only if you turn the switch on.

While the VPN is quiet, the engine checks it by opening a connection to `1.1.1.1:443` and `8.8.8.8:443`. While the VPN is lost or stuck, it checks your normal internet the same way.

## Name lookups

| Situation | What happens |
|---|---|
| VPN working, switch off | Lookups go through the VPN as usual, also for checked apps that use the Windows DNS service |
| VPN lost or stuck, switch off | Offramp does not move lookups. They may fail, so even checked apps may fail to open new sites. Windows may still reach another adapter's name server by itself |
| Switch on | Lookups go to your normal adapter's name server, including those meant for the VPN's name server |

## Limits

- IPv6 internet traffic is blocked while the engine runs.
- Programs in a VPN folder connect to internet addresses directly, even with the switch off.
- Changing a checkbox breaks that app's running downloads and calls.
- If an update moves an app to a new path, the app goes back to the VPN.
- With the switch on, a checked app that reaches the VPN's name server on a port other than 53 will fail.
- Keep the program in a folder that other programs cannot write to without administrator rights. It runs as administrator and loads `wintun.dll` from there.
- `offramp.log` is written next to `offramp.exe`. The log of the previous run is kept as `offramp.old.log`. They hold app file names, which way each connection went, errors and the VPN adapter's name. They do not hold the addresses visited. Check them before you share them.

## License

Offramp is source available, not open source. It is under the [PolyForm Noncommercial License 1.0.0](LICENSE.md).

- It is free for the noncommercial purposes that the license names.
- Any commercial use needs written permission first. Ask by email at mo7ammad.a.hammoud@gmail.com.
- You may give your own version your own name and logo, but you must credit Offramp by keeping the `Required Notice:` lines in [LICENSE.md](LICENSE.md).
- Third-party software is listed in [THIRD-PARTY-LICENSES.txt](THIRD-PARTY-LICENSES.txt).
- `wintun.dll` has its own license.

## Contributing

By sending code, you confirm that you wrote it or have the right to send it. You keep your copyright, and you allow Mohammad Hammoud to use it and to license it to others under any terms, including paid licenses.

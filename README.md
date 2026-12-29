# PlexTray

A lightweight, native system tray app for **Windows** and **Linux** (single pure-Go binary, zero cgo, no runtime dependencies) that shows the health of your Plex Media Server at a glance.

## Screenshots

| Live Status Widget | Settings |
| :---: | :---: |
| <img src="docs/screenshots/widget-dashboard.png" alt="PlexTray live status widget" width="380"> | <img src="docs/screenshots/widget-settings.png" alt="PlexTray settings view" width="380"> |

## What it shows

- **Remote access**: whether your server can be reached from outside your network (green = accessible,
  amber = local only / port mapping failed, red = offline or unreachable), plus the public address when available.
- **Active streams**: how many people are watching, with per-stream details: title, user, player,
  playing/paused, resolution, bandwidth, LAN/WAN, and **Direct Play / Direct Stream / Transcode**.
- **Resource usage**: host and Plex CPU %, RAM %, and current LAN/WAN bandwidth (Mbps).

The tray icon itself is a status indicator: a Plex-gold chevron with a coloured dot in the corner for remote
access state. Hover over it to see a tooltip summary (server, remote state, streams, CPU, RAM, bandwidth).

## Using it

| Action | Result |
| --- | --- |
| **Left-click** the tray icon | Opens or closes the widget bar with live status, streams and usage meters. Hover over any button (~1s) for a tooltip label. *(On GNOME with AppIndicator, clicking opens the live tray menu with status + "Open Widget".)* |
| **Right-click** the tray icon | Quick menu: *Open Widget*, *Refresh Now*, *Open Plex Web*, *Settings...*, *Run at Startup*, *Quit*. |

> **Windows tip:** Windows may hide new tray icons in the `^` overflow area. Drag the PlexTray icon onto the taskbar to keep it visible.
>
> **Linux tip:** Works via Freedesktop **StatusNotifierItem** (`org.kde.StatusNotifierWatcher`) + **DBusMenu** on KDE Plasma, XFCE, Cinnamon, MATE, Waybar (Sway/Hyprland), and GNOME (with the *AppIndicator and KStatusNotifierItem Support* extension, preinstalled on Ubuntu). Clicking **Open Widget** launches a compact frameless dark window in Chrome/Chromium/Brave/Edge/Vivaldi (or falls back to `xdg-open`). You can also pass `--widget`, `--settings`, `--status`, or `--status --json` on Linux.

### First run / Settings

On first start PlexTray looks for a Plex Media Server installed on the same PC and, if it finds one, configures
itself automatically. If it can't, or you want to monitor a server on another machine, open **Settings...**
from the right-click menu:

- **Server URL**: e.g. `http://127.0.0.1:32400` (local) or `http://192.168.1.50:32400` (another PC/NAS).
  `http://` is added for you if you leave it out.
- **Plex Token (X-Plex-Token)**: needed to read server status (see below).
- **Refresh Interval (seconds)**: how often to poll the server (3 to 300, default 10).
- **Allow self-signed HTTPS certificates**: turn this on only if you use an `https://` URL with a self-signed certificate.
- **Run at Windows Startup**: start PlexTray automatically when you sign in.

Buttons:

- **Auto-Detect Local**: reads the server URL and token of a Plex Media Server installed on *this* machine (from the Windows Registry on Windows, or `Preferences.xml` on Linux).
- **Test Connection**: checks the values in the form without saving them and shows the server name, version and remote-access state (or the error).
- **Save**: stores the settings and refreshes immediately. **Cancel** closes the window without changes.

Keyboard: `Tab` moves between fields, `Enter` saves, `Esc` cancels.

## Finding your X-Plex-Token

**Easiest:** if Plex Media Server runs on the same PC, click **Auto-Detect Local** in Settings.

**Manually (any server):**

1. Sign in to Plex Web (`https://app.plex.tv` or `http://<server>:32400/web`).
2. Open any movie or episode, click the **⋯** menu, choose **Get Info**, then **View XML**.
3. A new tab opens. Its URL ends with `...&X-Plex-Token=XXXXXXXXXXXXXXXXXXXX`. Copy the value after
   `X-Plex-Token=` and paste it into Settings.

Treat the token like a password: it gives full access to your Plex account's servers.

## Where settings are stored

- **Windows**: `config.json` in the same folder as `PlexTray.exe`
- **Linux**: `~/.config/plextray/config.json` (respecting `$XDG_CONFIG_HOME`), or a portable `config.json` beside the `plextray` binary if one already exists

Example `config.json`:

```json
{
  "server_url": "http://127.0.0.1:32400",
  "token": "your-x-plex-token",
  "poll_interval_sec": 10,
  "insecure_skip_verify": false
}
```

You can edit it by hand while PlexTray is closed. Delete it to reset everything (auto-detect runs again on the next start).
Because the token is stored in plain text, keep the file private (`0600`).

## Running at Startup

- **Windows**: *"Run at Windows Startup"* adds or removes a per-user Registry entry (no admin rights needed):
  ```
  HKEY_CURRENT_USER\Software\Microsoft\Windows\CurrentVersion\Run
      PlexTray = "C:\path\to\PlexTray.exe"
  ```
  If you move `PlexTray.exe`, toggle the option off and on again.
- **Linux**: *"Run at Startup"* creates or removes `~/.config/autostart/plextray.desktop` (XDG Autostart, respecting `$XDG_CONFIG_HOME`).

Only one copy of PlexTray runs at a time on both platforms. Starting it again opens the widget of the running instance.

## Project structure

```text
cmd/plextray/          Entry points (Windows, Linux, fallback)
internal/
  config/              JSON config load/save/normalize and XDG/portable path logic
  plex/                Plex Media Server API client, redirect-safe HTTP, metrics & stream parsing
  icon/                Shared 32x32 4x4-supersampled Plex tray icon renderer (RGBA/BGRA/ARGB)
  platform/            Local Plex auto-detection, startup registration, safe browser launch
  ui/
    windows/           Native Win32 tray icon, dark popup widget bar, and Settings dialog
    linux/             StatusNotifierItem + DBusMenu tray and loopback dark widget server
```

## Building from source

You need [Go](https://go.dev/dl/) 1.26+. No cgo or C/GTK headers are required. From the project folder:

```bash
# Linux (native)
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -o plextray ./cmd/plextray
# or use the helper script:
./build.sh linux    # or ./build.sh all
```

```bash
# Windows (cross-compile from Linux / macOS / WSL)
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -ldflags="-H windowsgui" -o PlexTray.exe ./cmd/plextray
```

```powershell
# Windows PowerShell (or run .\build.ps1)
$env:GOOS="windows"; $env:GOARCH="amd64"; $env:CGO_ENABLED="0"
go build -ldflags="-H windowsgui" -o PlexTray.exe ./cmd/plextray
```

`-H windowsgui` builds a Windows GUI app (no console window). Keeping Go symbol info (omitting `-s -w`) avoids Windows Defender false-positive heuristics on unsigned Go GUI binaries.
Run unit tests with `CGO_ENABLED=0 go test ./...`.

## Troubleshooting

| Message | Fix |
| --- | --- |
| `Connection refused (is Plex running?)` | Plex Media Server isn't running, or the URL/port is wrong. |
| `unauthorized (check X-Plex-Token)` | The token is wrong or expired. Get it again (see above). |
| `Connection timed out` / `Host not found` | Check the IP/hostname and that your firewall allows port 32400. |
| `TLS certificate error` | Use `http://`, or enable *Allow self-signed HTTPS certificates*. |
| Remote shows *Local only* | Plex Remote Access is off or port forwarding failed. See Plex Web → Settings → Remote Access. |
| CPU/RAM not shown | Some Plex versions or platforms don't report resource statistics. |

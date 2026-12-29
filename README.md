# PlexTray

A tiny, native Windows tray app (single `.exe`, no installer, no runtime, no dependencies) that shows the
health of your Plex Media Server at a glance.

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
| **Left-click** the tray icon | Opens or closes the widget bar with live status, streams and usage meters. Click anywhere else to dismiss it. Hover over any button (~1s) for a tooltip label. |
| **Right-click** the tray icon | Quick menu: *Open Widget*, *Refresh Now*, *Open Plex Web*, *Settings...*, *Run at Windows Startup*, *Quit*. |

> Tip: Windows may hide new tray icons in the `^` overflow area. Drag the PlexTray icon onto the taskbar
> to keep it visible.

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

- **Auto-Detect Local**: reads the server URL and token of a Plex Media Server installed on *this* PC (from the Windows Registry).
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

Settings are saved as `config.json` **in the same folder as `PlexTray.exe`**, for example:

```json
{
  "server_url": "http://127.0.0.1:32400",
  "token": "your-x-plex-token",
  "poll_interval_sec": 10,
  "insecure_skip_verify": false
}
```

You can edit it by hand while PlexTray is closed. Delete it to reset everything (auto-detect runs again on the next start).
Because the token is stored in plain text, keep the folder private.

## Windows Startup

"Run at Windows Startup" (in the right-click menu or in Settings) adds or removes this per-user registry value.
No admin rights are needed:

```
HKEY_CURRENT_USER\Software\Microsoft\Windows\CurrentVersion\Run
    PlexTray = "C:\path\to\PlexTray.exe"
```

The value points to wherever the `.exe` was when you enabled it. **If you move `PlexTray.exe`, toggle the
option off and on again.** You can also manage it in *Task Manager → Startup apps* or *Settings → Apps → Startup*.

Only one copy of PlexTray runs at a time. Starting it again just opens the widget of the copy that is already running.

## Building from source

You need [Go](https://go.dev/dl/) 1.26+. There is no cgo and nothing else to install. From the project folder:

```bash
# Linux / macOS / WSL
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -ldflags="-H windowsgui" -o PlexTray.exe .
```

```powershell
# Windows PowerShell
$env:GOOS="windows"; $env:GOARCH="amd64"; $env:CGO_ENABLED="0"
go build -ldflags="-H windowsgui" -o PlexTray.exe .
```

`-H windowsgui` builds a GUI app (no console window). Keeping Go symbol info (omitting `-s -w`) avoids Windows Defender false-positive heuristics on unsigned Go GUI binaries.
Run the core unit tests with `go test ./...`.

## Troubleshooting

| Message | Fix |
| --- | --- |
| `Connection refused (is Plex running?)` | Plex Media Server isn't running, or the URL/port is wrong. |
| `unauthorized (check X-Plex-Token)` | The token is wrong or expired. Get it again (see above). |
| `Connection timed out` / `Host not found` | Check the IP/hostname and that your firewall allows port 32400. |
| `TLS certificate error` | Use `http://`, or enable *Allow self-signed HTTPS certificates*. |
| Remote shows *Local only* | Plex Remote Access is off or port forwarding failed. See Plex Web → Settings → Remote Access. |
| CPU/RAM not shown | Some Plex versions or platforms don't report resource statistics. |

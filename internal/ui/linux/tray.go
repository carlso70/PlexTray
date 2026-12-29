//go:build linux

package linuxui

import (
	"github.com/carlso70/PlexTray/internal/icon"
	"github.com/carlso70/PlexTray/internal/platform"
	"github.com/carlso70/PlexTray/internal/plex"

	"fmt"
	"os"
	"strings"
	"sync"

	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/introspect"
	"github.com/godbus/dbus/v5/prop"
)

const (
	sniObjectPath  = dbus.ObjectPath("/StatusNotifierItem")
	menuObjectPath = dbus.ObjectPath("/MenuBar")
	sniInterface   = "org.kde.StatusNotifierItem"
	sniWatcherName = "org.kde.StatusNotifierWatcher"
	sniWatcherPath = dbus.ObjectPath("/StatusNotifierWatcher")
	menuInterface  = "com.canonical.dbusmenu"
)

// Menu item IDs for DBusMenu.
const (
	menuIDRoot       int32 = 0
	menuIDOpenWidget int32 = 100
	menuIDRefresh    int32 = 101
	menuIDOpenPlex   int32 = 102
	menuIDSettings   int32 = 103
	menuIDStartup    int32 = 104
	menuIDQuit       int32 = 105
)

type sniIconPixmap struct {
	Width  int32
	Height int32
	Pixels []byte
}

type sniToolTip struct {
	IconName    string
	IconPixmap  []sniIconPixmap
	Title       string
	Description string
}

type dbusMenuItem struct {
	ID         int32
	Properties map[string]dbus.Variant
	Children   []dbus.Variant
}

// LinuxTray hosts a Freedesktop/KDE StatusNotifierItem + Canonical DBusMenu.
type LinuxTray struct {
	app        *LinuxApp
	conn       *dbus.Conn
	props      *prop.Properties
	busName    string
	menu       *linuxDBusMenu
	closeOnce  sync.Once
	stopSignal chan struct{}
}

type sniService struct {
	tray *LinuxTray
}

func (s *sniService) Activate(x, y int32) *dbus.Error {
	s.tray.app.OpenWidget(false)
	return nil
}

func (s *sniService) SecondaryActivate(x, y int32) *dbus.Error {
	s.tray.app.TriggerRefresh()
	return nil
}

func (s *sniService) ContextMenu(x, y int32) *dbus.Error {
	s.tray.app.OpenWidget(false)
	return nil
}

func (s *sniService) Scroll(delta int32, orientation string) *dbus.Error {
	return nil
}

type linuxDBusMenu struct {
	tray *LinuxTray
	mu   sync.Mutex
	rev  uint32
}

func (m *linuxDBusMenu) GetLayout(parentID int32, recursionDepth int32, propertyNames []string) (uint32, dbusMenuItem, *dbus.Error) {
	m.mu.Lock()
	rev := m.rev
	m.mu.Unlock()

	root := m.buildTree()
	if parentID == menuIDRoot {
		return rev, root, nil
	}
	return rev, dbusMenuItem{
		ID:         parentID,
		Properties: map[string]dbus.Variant{},
		Children:   []dbus.Variant{},
	}, nil
}

func (m *linuxDBusMenu) GetGroupProperties(ids []int32, propertyNames []string) ([]struct {
	ID         int32
	Properties map[string]dbus.Variant
}, *dbus.Error) {
	type pair struct {
		ID         int32
		Properties map[string]dbus.Variant
	}
	tree := m.buildTree()
	byID := make(map[int32]map[string]dbus.Variant)
	for _, ch := range tree.Children {
		if item, ok := ch.Value().(dbusMenuItem); ok {
			byID[item.ID] = item.Properties
		}
	}
	out := make([]struct {
		ID         int32
		Properties map[string]dbus.Variant
	}, 0, len(ids))
	for _, id := range ids {
		if props, ok := byID[id]; ok {
			out = append(out, pair{ID: id, Properties: props})
		}
	}
	return out, nil
}

func (m *linuxDBusMenu) GetProperty(id int32, name string) (dbus.Variant, *dbus.Error) {
	return dbus.MakeVariant(""), nil
}

func (m *linuxDBusMenu) Event(id int32, eventID string, data dbus.Variant, timestamp uint32) *dbus.Error {
	if eventID != "clicked" {
		return nil
	}
	switch id {
	case menuIDOpenWidget:
		m.tray.app.OpenWidget(false)
	case menuIDRefresh:
		m.tray.app.TriggerRefresh()
	case menuIDOpenPlex:
		m.tray.app.OpenPlexWeb()
	case menuIDSettings:
		m.tray.app.OpenWidget(true)
	case menuIDStartup:
		_ = platform.SetStartupEnabled(!platform.IsStartupEnabled())
		m.notifyUpdated()
	case menuIDQuit:
		m.tray.app.Quit()
	}
	return nil
}

func (m *linuxDBusMenu) EventGroup(events []struct {
	ID        int32
	EventID   string
	Data      dbus.Variant
	Timestamp uint32
}) ([]int32, *dbus.Error) {
	for _, ev := range events {
		_ = m.Event(ev.ID, ev.EventID, ev.Data, ev.Timestamp)
	}
	return nil, nil
}

func (m *linuxDBusMenu) AboutToShow(id int32) (bool, *dbus.Error) {
	return true, nil
}

func (m *linuxDBusMenu) AboutToShowGroup(ids []int32) ([]int32, []int32, *dbus.Error) {
	return ids, nil, nil
}

func (m *linuxDBusMenu) notifyUpdated() {
	m.mu.Lock()
	m.rev++
	rev := m.rev
	m.mu.Unlock()
	if m.tray != nil && m.tray.conn != nil {
		_ = m.tray.conn.Emit(menuObjectPath, menuInterface+".LayoutUpdated", rev, menuIDRoot)
	}
}

func menuInfoItem(id int32, label string) dbus.Variant {
	return dbus.MakeVariant(dbusMenuItem{
		ID: id,
		Properties: map[string]dbus.Variant{
			"label":   dbus.MakeVariant(label),
			"enabled": dbus.MakeVariant(false),
			"visible": dbus.MakeVariant(true),
		},
		Children: []dbus.Variant{},
	})
}

func menuActionItem(id int32, label string) dbus.Variant {
	return dbus.MakeVariant(dbusMenuItem{
		ID: id,
		Properties: map[string]dbus.Variant{
			"label":   dbus.MakeVariant(label),
			"enabled": dbus.MakeVariant(true),
			"visible": dbus.MakeVariant(true),
		},
		Children: []dbus.Variant{},
	})
}

func menuCheckItem(id int32, label string, checked bool) dbus.Variant {
	state := int32(0)
	if checked {
		state = 1
	}
	return dbus.MakeVariant(dbusMenuItem{
		ID: id,
		Properties: map[string]dbus.Variant{
			"label":        dbus.MakeVariant(label),
			"enabled":      dbus.MakeVariant(true),
			"visible":      dbus.MakeVariant(true),
			"toggle-type":  dbus.MakeVariant("checkmark"),
			"toggle-state": dbus.MakeVariant(state),
		},
		Children: []dbus.Variant{},
	})
}

func menuSeparator(id int32) dbus.Variant {
	return dbus.MakeVariant(dbusMenuItem{
		ID: id,
		Properties: map[string]dbus.Variant{
			"type":    dbus.MakeVariant("separator"),
			"visible": dbus.MakeVariant(true),
		},
		Children: []dbus.Variant{},
	})
}

func (m *linuxDBusMenu) buildTree() dbusMenuItem {
	st, refreshing := m.tray.app.GetStatus()
	children := make([]dbus.Variant, 0, 18)
	var nextInfo int32 = 1000
	addInfo := func(text string) {
		children = append(children, menuInfoItem(nextInfo, text))
		nextInfo++
	}
	addSep := func() {
		children = append(children, menuSeparator(nextInfo))
		nextInfo++
	}

	serverName := st.ServerName
	if serverName == "" {
		serverName = "Plex Media Server"
	}
	if !st.Configured {
		addInfo("PlexTray — Setup required")
	} else if !st.Online {
		state := "Offline"
		if st.FetchedAt.IsZero() {
			state = "Connecting..."
		}
		addInfo(fmt.Sprintf("%s — %s", serverName, state))
		if st.Error != "" {
			addInfo(st.Error)
		}
	} else {
		header := serverName
		if st.Version != "" {
			header += " (" + st.Version + ")"
		}
		if refreshing {
			header += " · Refreshing..."
		}
		addInfo(header)

		remoteLabel := "Local Only"
		if st.RemoteState == plex.RemoteAccessible {
			remoteLabel = "Accessible"
		}
		if st.RemoteDetail != "" {
			addInfo(fmt.Sprintf("Remote: %s (%s)", remoteLabel, st.RemoteDetail))
		} else {
			addInfo("Remote: " + remoteLabel)
		}

		streamLine := fmt.Sprintf("Streams: %d", st.ActiveStreams)
		if st.ActiveStreams > 0 {
			direct := st.DirectPlayCount + st.DirectStreamCnt
			var parts []string
			if direct > 0 {
				parts = append(parts, fmt.Sprintf("%d Direct", direct))
			}
			if st.TranscodeCount > 0 {
				parts = append(parts, fmt.Sprintf("%d Transcode", st.TranscodeCount))
			}
			if len(parts) > 0 {
				streamLine += " (" + strings.Join(parts, ", ") + ")"
			}
		}
		addInfo(streamLine)

		if st.HasResourceStats {
			addInfo(fmt.Sprintf("Usage: CPU %.0f%% · RAM %.0f%% · %.1f Mbps",
				st.HostCPUPct, st.HostMemPct, st.TotalBandwidthMbps()))
		} else {
			addInfo(fmt.Sprintf("Bandwidth: %.1f Mbps (WAN %.1f · LAN %.1f)",
				st.TotalBandwidthMbps(), st.BandwidthWANMbps, st.BandwidthLANMbps))
		}

		if len(st.Streams) > 0 {
			addSep()
			shown := len(st.Streams)
			if shown > 4 {
				shown = 4
			}
			for i := 0; i < shown; i++ {
				s := st.Streams[i]
				title := s.Title
				if len(title) > 36 {
					title = title[:33] + "..."
				}
				addInfo(fmt.Sprintf("▶ %s — %s (%s)", title, s.User, s.Decision))
			}
			if len(st.Streams) > shown {
				addInfo(fmt.Sprintf("+%d more active streams", len(st.Streams)-shown))
			}
		}
	}

	addSep()
	children = append(children,
		menuActionItem(menuIDOpenWidget, "Open Widget"),
		menuActionItem(menuIDRefresh, "Refresh Now"),
		menuActionItem(menuIDOpenPlex, "Open Plex Web"),
	)
	addSep()
	children = append(children,
		menuActionItem(menuIDSettings, "Settings..."),
		menuCheckItem(menuIDStartup, "Run at Startup", platform.IsStartupEnabled()),
	)
	addSep()
	children = append(children, menuActionItem(menuIDQuit, "Quit"))

	return dbusMenuItem{
		ID: menuIDRoot,
		Properties: map[string]dbus.Variant{
			"children-display": dbus.MakeVariant("submenu"),
		},
		Children: children,
	}
}

// NewLinuxTray connects to the session D-Bus and exports StatusNotifierItem + DBusMenu.
func NewLinuxTray(app *LinuxApp) (*LinuxTray, error) {
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return nil, err
	}

	busName := fmt.Sprintf("org.kde.StatusNotifierItem-%d-1", os.Getpid())
	reply, err := conn.RequestName(busName, dbus.NameFlagDoNotQueue)
	if err != nil || reply != dbus.RequestNameReplyPrimaryOwner {
		_ = conn.Close()
		if err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("failed to acquire D-Bus name %s", busName)
	}

	t := &LinuxTray{
		app:        app,
		conn:       conn,
		busName:    busName,
		stopSignal: make(chan struct{}),
	}
	t.menu = &linuxDBusMenu{tray: t, rev: 1}

	st, _ := app.GetStatus()
	icon := sniIconPixmap{
		Width:  icon.Size,
		Height: icon.Size,
		Pixels: icon.ToARGB(icon.RenderRGBA(st.RemoteState, st.ActiveStreams)),
	}
	tt := buildSNIToolTip(st)

	sniPropsSpec := map[string]map[string]*prop.Prop{
		sniInterface: {
			"Category":   {Value: "ApplicationStatus", Writable: false, Emit: prop.EmitTrue},
			"Id":         {Value: "plextray", Writable: false, Emit: prop.EmitTrue},
			"Title":      {Value: "PlexTray", Writable: false, Emit: prop.EmitTrue},
			"Status":     {Value: "Active", Writable: false, Emit: prop.EmitTrue},
			"WindowId":   {Value: int32(0), Writable: false, Emit: prop.EmitFalse},
			"IconName":   {Value: "", Writable: false, Emit: prop.EmitTrue},
			"IconPixmap": {Value: []sniIconPixmap{icon}, Writable: false, Emit: prop.EmitTrue},
			"ToolTip":    {Value: tt, Writable: false, Emit: prop.EmitTrue},
			"ItemIsMenu": {Value: false, Writable: false, Emit: prop.EmitFalse},
			"Menu":       {Value: menuObjectPath, Writable: false, Emit: prop.EmitFalse},
		},
	}

	props, err := prop.Export(conn, sniObjectPath, sniPropsSpec)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	t.props = props

	if err := conn.Export(&sniService{tray: t}, sniObjectPath, sniInterface); err != nil {
		_ = conn.Close()
		return nil, err
	}
	if err := conn.Export(introspect.NewIntrospectable(&introspect.Node{
		Name: string(sniObjectPath),
		Interfaces: []introspect.Interface{
			introspect.IntrospectData,
			prop.IntrospectData,
			{
				Name:       sniInterface,
				Methods:    introspect.Methods(&sniService{}),
				Properties: props.Introspection(sniInterface),
				Signals: []introspect.Signal{
					{Name: "NewTitle"},
					{Name: "NewIcon"},
					{Name: "NewToolTip"},
					{Name: "NewStatus", Args: []introspect.Arg{{Name: "status", Type: "s"}}},
				},
			},
		},
	}), sniObjectPath, "org.freedesktop.DBus.Introspectable"); err != nil {
		_ = conn.Close()
		return nil, err
	}

	menuPropsSpec := map[string]map[string]*prop.Prop{
		menuInterface: {
			"Version":       {Value: uint32(3), Writable: false, Emit: prop.EmitFalse},
			"TextDirection": {Value: "ltr", Writable: false, Emit: prop.EmitFalse},
			"Status":        {Value: "normal", Writable: false, Emit: prop.EmitFalse},
			"IconThemePath": {Value: []string{}, Writable: false, Emit: prop.EmitFalse},
		},
	}
	menuProps, err := prop.Export(conn, menuObjectPath, menuPropsSpec)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	if err := conn.Export(t.menu, menuObjectPath, menuInterface); err != nil {
		_ = conn.Close()
		return nil, err
	}
	if err := conn.Export(introspect.NewIntrospectable(&introspect.Node{
		Name: string(menuObjectPath),
		Interfaces: []introspect.Interface{
			introspect.IntrospectData,
			prop.IntrospectData,
			{
				Name:       menuInterface,
				Methods:    introspect.Methods(t.menu),
				Properties: menuProps.Introspection(menuInterface),
				Signals: []introspect.Signal{
					{Name: "LayoutUpdated", Args: []introspect.Arg{
						{Name: "revision", Type: "u"},
						{Name: "parent", Type: "i"},
					}},
				},
			},
		},
	}), menuObjectPath, "org.freedesktop.DBus.Introspectable"); err != nil {
		_ = conn.Close()
		return nil, err
	}

	t.registerWithWatcher()
	go t.watchTrayHostRestarts()

	return t, nil
}

func (t *LinuxTray) registerWithWatcher() {
	if t.conn == nil {
		return
	}
	obj := t.conn.Object(sniWatcherName, sniWatcherPath)
	_ = obj.Call(sniWatcherName+".RegisterStatusNotifierItem", 0, t.busName).Err
}

func (t *LinuxTray) watchTrayHostRestarts() {
	_ = t.conn.AddMatchSignal(
		dbus.WithMatchInterface("org.freedesktop.DBus"),
		dbus.WithMatchMember("NameOwnerChanged"),
		dbus.WithMatchArg(0, sniWatcherName),
	)
	sigCh := make(chan *dbus.Signal, 4)
	t.conn.Signal(sigCh)
	defer t.conn.RemoveSignal(sigCh)

	for {
		select {
		case <-t.stopSignal:
			return
		case sig, ok := <-sigCh:
			if !ok {
				return
			}
			if sig != nil && len(sig.Body) >= 3 {
				if newOwner, ok := sig.Body[2].(string); ok && newOwner != "" {
					t.registerWithWatcher()
				}
			}
		}
	}
}

// Update refreshes the StatusNotifierItem icon, tooltip, and DBusMenu layout.
func (t *LinuxTray) Update(st plex.ServerStatus) {
	if t == nil || t.conn == nil || t.props == nil {
		return
	}
	icon := sniIconPixmap{
		Width:  icon.Size,
		Height: icon.Size,
		Pixels: icon.ToARGB(icon.RenderRGBA(st.RemoteState, st.ActiveStreams)),
	}
	tt := buildSNIToolTip(st)
	t.props.SetMust(sniInterface, "IconPixmap", []sniIconPixmap{icon})
	t.props.SetMust(sniInterface, "ToolTip", tt)
	_ = t.conn.Emit(sniObjectPath, sniInterface+".NewIcon")
	_ = t.conn.Emit(sniObjectPath, sniInterface+".NewToolTip")
	t.menu.notifyUpdated()
}

func (t *LinuxTray) Close() {
	if t == nil {
		return
	}
	t.closeOnce.Do(func() {
		close(t.stopSignal)
		if t.conn != nil {
			_ = t.conn.Close()
		}
	})
}

func buildSNIToolTip(st plex.ServerStatus) sniToolTip {
	title := "PlexTray"
	if st.ServerName != "" {
		title = "PlexTray — " + st.ServerName
	}
	var desc string
	switch {
	case !st.Configured:
		desc = "Not configured — click to open Settings"
	case !st.Online:
		if st.FetchedAt.IsZero() {
			desc = "Connecting to Plex..."
		} else if st.Error != "" {
			desc = "Offline: " + st.Error
		} else {
			desc = "Offline"
		}
	default:
		remote := "Local Only"
		if st.RemoteState == plex.RemoteAccessible {
			remote = "Accessible"
		}
		line1 := fmt.Sprintf("Remote: %s · Streams: %d", remote, st.ActiveStreams)
		if st.HasResourceStats {
			desc = fmt.Sprintf("%s\nCPU: %.0f%% · RAM: %.0f%% · %.1f Mbps",
				line1, st.HostCPUPct, st.HostMemPct, st.TotalBandwidthMbps())
		} else {
			desc = fmt.Sprintf("%s\nBandwidth: %.1f Mbps", line1, st.TotalBandwidthMbps())
		}
	}
	return sniToolTip{
		Title:       title,
		Description: desc,
	}
}

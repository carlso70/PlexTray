package main

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

// RemoteState represents Plex remote accessibility.
type RemoteState int

const (
	RemoteUnknown RemoteState = iota
	RemoteAccessible
	RemoteLocalOnly
	RemoteOffline
)

// StreamInfo summarizes a single active Plex playback session.
type StreamInfo struct {
	Title         string
	Subtitle      string
	User          string
	Player        string
	State         string // playing, paused, buffering
	Decision      string // Direct Play, Direct Stream, Transcode
	Resolution    string
	BandwidthMbps float64
	Location      string // lan or wan
}

// ServerStatus is a complete snapshot of the Plex server state.
type ServerStatus struct {
	FetchedAt        time.Time
	Configured       bool
	Online           bool
	Error            string
	ServerName       string
	Version          string
	Platform         string
	RemoteState      RemoteState
	RemoteDetail     string
	PublicAddress    string
	PublicPort       int
	ActiveStreams    int
	DirectPlayCount  int
	DirectStreamCnt  int
	TranscodeCount   int
	Streams          []StreamInfo
	HasResourceStats bool
	HostCPUPct       float64
	PlexCPUPct       float64
	HostMemPct       float64
	PlexMemPct       float64
	BandwidthLANMbps float64
	BandwidthWANMbps float64
	BandwidthSource  string // "live" or "sessions"
}

func (s ServerStatus) TotalBandwidthMbps() float64 {
	return s.BandwidthLANMbps + s.BandwidthWANMbps
}

// PlexClient talks to a Plex Media Server HTTP API.
type PlexClient struct {
	httpClient *http.Client
	serverURL  string
	token      string
}

func NewPlexClient(cfg Config) *PlexClient {
	cfg.Normalize()
	tr := &http.Transport{
		TLSClientConfig: &tls.Config{
			InsecureSkipVerify: cfg.InsecureSkipVerify,
		},
		MaxIdleConns:    8,
		IdleConnTimeout: 30 * time.Second,
	}
	return &PlexClient{
		httpClient: &http.Client{
			Transport: tr,
			Timeout:   6 * time.Second,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= 5 {
					return fmt.Errorf("too many redirects")
				}
				orig := via[0].URL
				// Block cross-host redirects and HTTPS->HTTP downgrades so X-Plex-Token is never leaked.
				if !strings.EqualFold(req.URL.Host, orig.Host) {
					req.Header.Del("X-Plex-Token")
					return fmt.Errorf("refusing cross-host redirect to %s", req.URL.Host)
				}
				if strings.EqualFold(orig.Scheme, "https") && !strings.EqualFold(req.URL.Scheme, "https") {
					req.Header.Del("X-Plex-Token")
					return fmt.Errorf("refusing HTTPS to HTTP redirect")
				}
				return nil
			},
		},
		serverURL: cfg.ServerURL,
		token:     cfg.Token,
	}
}

func (c *PlexClient) getJSON(ctx context.Context, path string, out any) (int, error) {
	url := c.serverURL + path
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-Plex-Product", "PlexTray")
	req.Header.Set("X-Plex-Version", "1.0.0")
	req.Header.Set("X-Plex-Client-Identifier", "plextray-windows-widget")
	if c.token != "" {
		req.Header.Set("X-Plex-Token", c.token)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return resp.StatusCode, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if resp.StatusCode == http.StatusUnauthorized {
			return resp.StatusCode, fmt.Errorf("unauthorized (check X-Plex-Token)")
		}
		return resp.StatusCode, fmt.Errorf("HTTP %d from Plex", resp.StatusCode)
	}
	if err := json.Unmarshal(body, out); err != nil {
		return resp.StatusCode, fmt.Errorf("unexpected response format: %w", err)
	}
	return resp.StatusCode, nil
}

// JSON response schemas from Plex Media Server.

type plexRootResp struct {
	MediaContainer struct {
		FriendlyName       string `json:"friendlyName"`
		Version            string `json:"version"`
		Platform           string `json:"platform"`
		MyPlex             bool   `json:"myPlex"`
		MyPlexMappingState string `json:"myPlexMappingState"`
		MyPlexSigninState  string `json:"myPlexSigninState"`
	} `json:"MediaContainer"`
}

type plexMyPlexAccountResp struct {
	MyPlex *struct {
		PublicAddress string `json:"publicAddress"`
		PublicPort    int    `json:"publicPort"`
		MappingState  string `json:"mappingState"`
		MappingError  string `json:"mappingError"`
		Username      string `json:"username"`
	} `json:"MyPlex"`
	MediaContainer *struct {
		PublicAddress string `json:"publicAddress"`
		PublicPort    int    `json:"publicPort"`
		MappingState  string `json:"mappingState"`
		MappingError  string `json:"mappingError"`
	} `json:"MediaContainer"`
}

type plexSessionsResp struct {
	MediaContainer struct {
		Size     int `json:"size"`
		Metadata []struct {
			Title            string `json:"title"`
			GrandparentTitle string `json:"grandparentTitle"`
			ParentTitle      string `json:"parentTitle"`
			Type             string `json:"type"`
			User             struct {
				Title string `json:"title"`
			} `json:"User"`
			Player struct {
				Title   string `json:"title"`
				Product string `json:"product"`
				State   string `json:"state"`
				Local   bool   `json:"local"`
			} `json:"Player"`
			Session struct {
				ID        string `json:"id"`
				Bandwidth int64  `json:"bandwidth"` // Kbps
				Location  string `json:"location"`  // "lan" or "wan"
			} `json:"Session"`
			TranscodeSession *struct {
				VideoDecision string  `json:"videoDecision"`
				AudioDecision string  `json:"audioDecision"`
				Throttled     bool    `json:"throttled"`
				Speed         float64 `json:"speed"`
			} `json:"TranscodeSession"`
			Media []struct {
				VideoResolution string `json:"videoResolution"`
				Bitrate         int64  `json:"bitrate"`
				Part            []struct {
					Decision string `json:"decision"`
				} `json:"Part"`
			} `json:"Media"`
		} `json:"Metadata"`
	} `json:"MediaContainer"`
}

type plexResourcesResp struct {
	MediaContainer struct {
		StatisticsResources []struct {
			At                       int64   `json:"at"`
			HostCPUUtilization       float64 `json:"hostCpuUtilization"`
			ProcessCPUUtilization    float64 `json:"processCpuUtilization"`
			HostMemoryUtilization    float64 `json:"hostMemoryUtilization"`
			ProcessMemoryUtilization float64 `json:"processMemoryUtilization"`
		} `json:"StatisticsResources"`
	} `json:"MediaContainer"`
}

type plexBandwidthResp struct {
	MediaContainer struct {
		StatisticsBandwidth []struct {
			AccountID int64 `json:"accountID"`
			DeviceID  int64 `json:"deviceID"`
			Timespan  int   `json:"timespan"`
			At        int64 `json:"at"`
			LAN       bool  `json:"lan"`
			Bytes     int64 `json:"bytes"`
		} `json:"StatisticsBandwidth"`
	} `json:"MediaContainer"`
}

// FetchStatus queries all relevant Plex endpoints concurrently and returns a unified snapshot.
func (c *PlexClient) FetchStatus(ctx context.Context) ServerStatus {
	st := ServerStatus{
		FetchedAt:  time.Now(),
		Configured: c.token != "",
		ServerName: "Plex Media Server",
	}

	if c.token == "" {
		st.RemoteState = RemoteOffline
		st.Error = "No Plex token configured — open Settings"
		return st
	}

	// Step 1: Query root endpoint first to verify connectivity & auth quickly.
	var root plexRootResp
	if _, err := c.getJSON(ctx, "/", &root); err != nil {
		st.Online = false
		st.RemoteState = RemoteOffline
		st.Error = cleanNetError(err)
		return st
	}

	st.Online = true
	if root.MediaContainer.FriendlyName != "" {
		st.ServerName = root.MediaContainer.FriendlyName
	}
	st.Version = shortPlexVersion(root.MediaContainer.Version)
	st.Platform = root.MediaContainer.Platform

	// Step 2: Fetch remote access, active sessions, CPU/RAM resources, and bandwidth concurrently.
	var (
		wg         sync.WaitGroup
		acctResp   plexMyPlexAccountResp
		acctErr    error
		sessResp   plexSessionsResp
		sessErr    error
		resResp    plexResourcesResp
		resErr     error
		bwResp     plexBandwidthResp
		bwErr      error
	)

	wg.Add(4)
	go func() {
		defer wg.Done()
		_, acctErr = c.getJSON(ctx, "/myplex/account", &acctResp)
	}()
	go func() {
		defer wg.Done()
		_, sessErr = c.getJSON(ctx, "/status/sessions", &sessResp)
	}()
	go func() {
		defer wg.Done()
		_, resErr = c.getJSON(ctx, "/statistics/resources?timespan=6", &resResp)
	}()
	go func() {
		defer wg.Done()
		_, bwErr = c.getJSON(ctx, "/statistics/bandwidth?timespan=6", &bwResp)
	}()
	wg.Wait()

	// Remote accessibility determination.
	mappingState := strings.ToLower(strings.TrimSpace(root.MediaContainer.MyPlexMappingState))
	var mappingErr string
	if acctErr == nil {
		if acctResp.MyPlex != nil {
			if acctResp.MyPlex.MappingState != "" {
				mappingState = strings.ToLower(strings.TrimSpace(acctResp.MyPlex.MappingState))
			}
			mappingErr = strings.TrimSpace(acctResp.MyPlex.MappingError)
			st.PublicAddress = strings.TrimSpace(acctResp.MyPlex.PublicAddress)
			st.PublicPort = acctResp.MyPlex.PublicPort
		} else if acctResp.MediaContainer != nil {
			if acctResp.MediaContainer.MappingState != "" {
				mappingState = strings.ToLower(strings.TrimSpace(acctResp.MediaContainer.MappingState))
			}
			mappingErr = strings.TrimSpace(acctResp.MediaContainer.MappingError)
			st.PublicAddress = strings.TrimSpace(acctResp.MediaContainer.PublicAddress)
			st.PublicPort = acctResp.MediaContainer.PublicPort
		}
	}

	switch mappingState {
	case "mapped":
		st.RemoteState = RemoteAccessible
		if st.PublicAddress != "" && st.PublicPort > 0 {
			st.RemoteDetail = fmt.Sprintf("%s:%d", st.PublicAddress, st.PublicPort)
		} else if st.PublicAddress != "" {
			st.RemoteDetail = st.PublicAddress
		} else {
			st.RemoteDetail = "Fully accessible outside network"
		}
	case "failed":
		st.RemoteState = RemoteLocalOnly
		if mappingErr != "" {
			st.RemoteDetail = "Not reachable: " + mappingErr
		} else {
			st.RemoteDetail = "Port mapping failed (local only)"
		}
	default:
		st.RemoteState = RemoteLocalOnly
		if !root.MediaContainer.MyPlex {
			st.RemoteDetail = "Remote access disabled"
		} else {
			st.RemoteDetail = "Local network only"
		}
	}

	// Active streams parsing.
	var sessLANMbps, sessWANMbps float64
	if sessErr == nil {
		items := sessResp.MediaContainer.Metadata
		st.ActiveStreams = len(items)
		if st.ActiveStreams == 0 && sessResp.MediaContainer.Size > 0 {
			st.ActiveStreams = sessResp.MediaContainer.Size
		}
		st.Streams = make([]StreamInfo, 0, len(items))
		for _, m := range items {
			title := m.Title
			if m.GrandparentTitle != "" {
				title = m.GrandparentTitle + " — " + m.Title
			}
			user := m.User.Title
			if user == "" {
				user = "Unknown User"
			}
			player := m.Player.Product
			if player == "" {
				player = m.Player.Title
			}

			decision := "Direct Play"
			if m.TranscodeSession != nil {
				vd := strings.ToLower(m.TranscodeSession.VideoDecision)
				ad := strings.ToLower(m.TranscodeSession.AudioDecision)
				if vd == "transcode" || ad == "transcode" {
					decision = "Transcode"
					st.TranscodeCount++
				} else {
					decision = "Direct Stream"
					st.DirectStreamCnt++
				}
			} else {
				st.DirectPlayCount++
			}

			res := ""
			if len(m.Media) > 0 && m.Media[0].VideoResolution != "" {
				res = formatResolution(m.Media[0].VideoResolution)
			}

			bwMbps := float64(m.Session.Bandwidth) / 1000.0
			if bwMbps <= 0 && len(m.Media) > 0 && m.Media[0].Bitrate > 0 {
				bwMbps = float64(m.Media[0].Bitrate) / 1000.0
			}

			loc := strings.ToLower(m.Session.Location)
			if loc == "" {
				if m.Player.Local {
					loc = "lan"
				} else {
					loc = "wan"
				}
			}
			if loc == "lan" {
				sessLANMbps += bwMbps
			} else {
				sessWANMbps += bwMbps
			}

			st.Streams = append(st.Streams, StreamInfo{
				Title:         title,
				User:          user,
				Player:        player,
				State:         strings.ToLower(m.Player.State),
				Decision:      decision,
				Resolution:    res,
				BandwidthMbps: bwMbps,
				Location:      loc,
			})
		}
	}

	// Resource usage (CPU & RAM): pick latest sample by `at`.
	if resErr == nil && len(resResp.MediaContainer.StatisticsResources) > 0 {
		latest := resResp.MediaContainer.StatisticsResources[0]
		for _, r := range resResp.MediaContainer.StatisticsResources[1:] {
			if r.At >= latest.At {
				latest = r
			}
		}
		st.HasResourceStats = true
		st.HostCPUPct = clampPct(latest.HostCPUUtilization)
		st.PlexCPUPct = clampPct(latest.ProcessCPUUtilization)
		st.HostMemPct = clampPct(latest.HostMemoryUtilization)
		st.PlexMemPct = clampPct(latest.ProcessMemoryUtilization)
	}

	// Bandwidth metrics: sum bytes in the most recent 5-second bucket (timespan=6).
	usedLiveBW := false
	if bwErr == nil && len(bwResp.MediaContainer.StatisticsBandwidth) > 0 {
		var maxAt int64
		for _, b := range bwResp.MediaContainer.StatisticsBandwidth {
			if b.At > maxAt {
				maxAt = b.At
			}
		}
		// Only treat live bucket as active if it is reasonably fresh (within 90s of now)
		// or if server clock differs slightly, still accept latest bucket when positive.
		var lanBytes, wanBytes int64
		nowUnix := time.Now().Unix()
		fresh := maxAt > 0 && (nowUnix-maxAt) <= 90 && (maxAt-nowUnix) <= 90
		if fresh {
			for _, b := range bwResp.MediaContainer.StatisticsBandwidth {
				if b.At == maxAt {
					if b.LAN {
						lanBytes += b.Bytes
					} else {
						wanBytes += b.Bytes
					}
				}
			}
			// timespan=6 buckets represent 5-second intervals.
			st.BandwidthLANMbps = float64(lanBytes*8) / 5.0 / 1_000_000.0
			st.BandwidthWANMbps = float64(wanBytes*8) / 5.0 / 1_000_000.0
			st.BandwidthSource = "live"
			usedLiveBW = true
		}
	}

	// If live stats had no recent traffic but streams are active, fall back to session bandwidth.
	if (!usedLiveBW || st.TotalBandwidthMbps() < 0.01) && (sessLANMbps+sessWANMbps) > 0 {
		st.BandwidthLANMbps = sessLANMbps
		st.BandwidthWANMbps = sessWANMbps
		st.BandwidthSource = "sessions"
	}

	return st
}

func clampPct(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return v
}

func shortPlexVersion(v string) string {
	v = strings.TrimSpace(v)
	if idx := strings.Index(v, "-"); idx > 0 {
		return "v" + v[:idx]
	}
	if v == "" {
		return ""
	}
	return "v" + v
}

func formatResolution(res string) string {
	r := strings.ToLower(strings.TrimSpace(res))
	switch r {
	case "4k":
		return "4K"
	case "1080", "720", "480", "576":
		return r + "p"
	case "sd":
		return "SD"
	default:
		return strings.ToUpper(r)
	}
}

func cleanNetError(err error) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	switch {
	case strings.Contains(msg, "connection refused") || strings.Contains(msg, "actively refused"):
		return "Connection refused (is Plex running?)"
	case strings.Contains(msg, "Client.Timeout") || strings.Contains(msg, "deadline exceeded"):
		return "Connection timed out"
	case strings.Contains(msg, "no such host"):
		return "Host not found"
	case strings.Contains(msg, "x509:") || strings.Contains(msg, "certificate"):
		return "TLS certificate error (try enabling self-signed HTTPS)"
	default:
		if len(msg) > 72 {
			return msg[:69] + "..."
		}
		return msg
	}
}

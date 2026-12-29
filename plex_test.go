package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"
)

func TestPlexClientFetchStatusOnlineRemoteAndStreams(t *testing.T) {
	now := time.Now().Unix()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Plex-Token") != "secret-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"MediaContainer": map[string]any{
					"friendlyName":       "LivingRoomPlex",
					"version":            "1.41.2.9200-abc123",
					"platform":           "Windows",
					"myPlex":             true,
					"myPlexMappingState": "mapped",
				},
			})
		case "/myplex/account":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"MyPlex": map[string]any{
					"publicAddress": "203.0.113.50",
					"publicPort":    32400,
					"mappingState":  "mapped",
					"mappingError":  "",
				},
			})
		case "/status/sessions":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"MediaContainer": map[string]any{
					"size": 2,
					"Metadata": []map[string]any{
						{
							"title": "Dune: Part Two",
							"type":  "movie",
							"User":  map[string]any{"title": "alice"},
							"Player": map[string]any{
								"product": "Plex for Apple TV",
								"state":   "playing",
								"local":   true,
							},
							"Session": map[string]any{
								"bandwidth": 22500,
								"location":  "lan",
							},
							"Media": []map[string]any{
								{"videoResolution": "4k", "bitrate": 22000},
							},
						},
						{
							"title":            "Pilot",
							"grandparentTitle": "Severance",
							"type":             "episode",
							"User":             map[string]any{"title": "alex"},
							"Player": map[string]any{
								"product": "Plex Web",
								"state":   "playing",
								"local":   false,
							},
							"Session": map[string]any{
								"bandwidth": 8000,
								"location":  "wan",
							},
							"TranscodeSession": map[string]any{
								"videoDecision": "transcode",
								"audioDecision": "copy",
							},
							"Media": []map[string]any{
								{"videoResolution": "1080", "bitrate": 8000},
							},
						},
					},
				},
			})
		case "/statistics/resources":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"MediaContainer": map[string]any{
					"StatisticsResources": []map[string]any{
						{
							"at":                       now - 10,
							"hostCpuUtilization":       10.0,
							"processCpuUtilization":    2.0,
							"hostMemoryUtilization":    40.0,
							"processMemoryUtilization": 3.0,
						},
						{
							"at":                       now - 2,
							"hostCpuUtilization":       34.5,
							"processCpuUtilization":    18.2,
							"hostMemoryUtilization":    61.4,
							"processMemoryUtilization": 5.1,
						},
					},
				},
			})
		case "/statistics/bandwidth":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"MediaContainer": map[string]any{
					"StatisticsBandwidth": []map[string]any{
						{"at": now - 2, "lan": true, "bytes": 12500000},  // 20 Mbps over 5s
						{"at": now - 2, "lan": false, "bytes": 6250000},  // 10 Mbps over 5s
						{"at": now - 12, "lan": false, "bytes": 1000000}, // older bucket ignored
					},
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	client := NewPlexClient(Config{ServerURL: srv.URL, Token: "secret-token"})
	st := client.FetchStatus(context.Background())

	if !st.Online {
		t.Fatalf("expected Online=true, got err=%q", st.Error)
	}
	if st.ServerName != "LivingRoomPlex" {
		t.Errorf("ServerName=%q, want LivingRoomPlex", st.ServerName)
	}
	if st.Version != "v1.41.2.9200" {
		t.Errorf("Version=%q, want v1.41.2.9200", st.Version)
	}
	if st.RemoteState != RemoteAccessible {
		t.Errorf("RemoteState=%v, want RemoteAccessible", st.RemoteState)
	}
	if st.RemoteDetail != "203.0.113.50:32400" {
		t.Errorf("RemoteDetail=%q, want 203.0.113.50:32400", st.RemoteDetail)
	}
	if st.ActiveStreams != 2 || st.DirectPlayCount != 1 || st.TranscodeCount != 1 {
		t.Errorf("streams=(%d, dp=%d, tc=%d), want (2, 1, 1)", st.ActiveStreams, st.DirectPlayCount, st.TranscodeCount)
	}
	if !st.HasResourceStats || st.HostCPUPct != 34.5 || st.PlexCPUPct != 18.2 || st.HostMemPct != 61.4 {
		t.Errorf("unexpected resource stats: %+v", st)
	}
	if st.BandwidthLANMbps != 20.0 || st.BandwidthWANMbps != 10.0 {
		t.Errorf("bandwidth=(LAN %.2f, WAN %.2f), want (20.00, 10.00)", st.BandwidthLANMbps, st.BandwidthWANMbps)
	}
	if len(st.Streams) != 2 || st.Streams[1].Title != "Severance — Pilot" || st.Streams[1].Resolution != "1080p" {
		t.Errorf("unexpected parsed streams: %+v", st.Streams)
	}
}

func TestPlexClientLocalOnlyAndUnauthorized(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Plex-Token") != "valid" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"MediaContainer": map[string]any{
					"friendlyName":       "LocalPlex",
					"myPlex":             true,
					"myPlexMappingState": "failed",
				},
			})
		case "/myplex/account":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"MyPlex": map[string]any{
					"mappingState": "failed",
					"mappingError": "double-nat",
				},
			})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"MediaContainer": map[string]any{}})
		}
	}))
	defer srv.Close()

	// Bad token -> offline with auth error
	bad := NewPlexClient(Config{ServerURL: srv.URL, Token: "wrong"})
	stBad := bad.FetchStatus(context.Background())
	if stBad.Online || stBad.RemoteState != RemoteOffline {
		t.Fatalf("expected offline on 401, got %+v", stBad)
	}

	// Valid token -> online, local only
	good := NewPlexClient(Config{ServerURL: srv.URL, Token: "valid"})
	stGood := good.FetchStatus(context.Background())
	if !stGood.Online || stGood.RemoteState != RemoteLocalOnly {
		t.Fatalf("expected online + RemoteLocalOnly, got %+v", stGood)
	}
	if stGood.RemoteDetail != "Not reachable: double-nat" {
		t.Errorf("RemoteDetail=%q", stGood.RemoteDetail)
	}
}

func TestConfigSaveAndLoad(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.json")
	cfg := Config{
		ServerURL:          "192.168.1.50:32400/",
		Token:              "  abc123  ",
		PollIntervalSec:    15,
		InsecureSkipVerify: true,
	}
	if err := SaveConfig(p, cfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}
	loaded, exists, err := LoadConfig(p)
	if err != nil || !exists {
		t.Fatalf("LoadConfig: exists=%v err=%v", exists, err)
	}
	if loaded.ServerURL != "http://192.168.1.50:32400" || loaded.Token != "abc123" || loaded.PollIntervalSec != 15 || !loaded.InsecureSkipVerify {
		t.Errorf("unexpected loaded config: %+v", loaded)
	}
}

func TestPlexClientBlocksCrossHostRedirectTokenLeak(t *testing.T) {
	leaked := false
	evil := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Plex-Token") != "" {
			leaked = true
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer evil.Close()

	plexSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, evil.URL+"/steal", http.StatusFound)
	}))
	defer plexSrv.Close()

	client := NewPlexClient(Config{ServerURL: plexSrv.URL, Token: "secret-token"})
	st := client.FetchStatus(context.Background())
	if st.Online {
		t.Fatalf("expected Online=false on cross-host redirect")
	}
	if leaked {
		t.Fatalf("X-Plex-Token was leaked to cross-host redirect target")
	}
}

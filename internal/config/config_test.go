package config

import (
	"path/filepath"
	"testing"
)

func TestSaveAndLoad(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.json")
	cfg := Config{
		ServerURL:          "192.168.1.50:32400/",
		Token:              "  abc123  ",
		PollIntervalSec:    15,
		InsecureSkipVerify: true,
	}
	if err := Save(p, cfg); err != nil {
		t.Fatalf("Save: %v", err)
	}
	loaded, exists, err := Load(p)
	if err != nil || !exists {
		t.Fatalf("Load: exists=%v err=%v", exists, err)
	}
	if loaded.ServerURL != "http://192.168.1.50:32400" || loaded.Token != "abc123" || loaded.PollIntervalSec != 15 || !loaded.InsecureSkipVerify {
		t.Errorf("unexpected loaded config: %+v", loaded)
	}
}

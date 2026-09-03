package launcher

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
)

// Config is the launcher's persisted state. Lives at
// $XDG_CONFIG_HOME/mxl-launcher/config.json (typically ~/.config/...).
// First run: discover the install via findGame and persist defaults so PLAY
// works out of the box; the settings UI lets the user correct it later.
type Config struct {
	WinePrefix      string `json:"wine_prefix"`      // wine prefix dir
	DiabloIIDir     string `json:"diablo_ii_dir"`    // base Diablo II install
	MedianXLDir     string `json:"median_xl_dir"`    // Median XL mod folder
	VideoDriver     string `json:"video_driver"`     // e.g. "3dfx" -> launched as -3dfx
	Fullscreen      bool   `json:"fullscreen"`       // add -fullscreen true
	NativeWayland   bool   `json:"native_wayland"`   // blank DISPLAY for wine -> Wayland driver
	VirtualDesktop  bool   `json:"virtual_desktop"`  // wine virtual desktop at monitor resolution
	PreferredMirror string `json:"preferred_mirror"` // ""/"auto" or a mirror code
	Channel         string `json:"channel"`          // launcher.ChannelPublic (default) or ChannelBeta
	MXLVersion      string `json:"mxl_version"`      // tag of the installed mod ("2.13.5", "BETA-2.14.8", …)
}

func configPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "mxl-launcher", "config.json"), nil
}

func LoadConfig(ctx context.Context) (*Config, error) {
	p, err := configPath()
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(p)
	if err != nil {
		if !os.IsNotExist(err) {
			return nil, err
		}
		// First run: persist discovered defaults (or empty if not found).
		c := defaultConfig(ctx)
		if c.MedianXLDir != "" {
			_ = SaveConfig(&c)
		}
		return &c, nil
	}
	var c Config
	if err := json.Unmarshal(data, &c); err != nil {
		return nil, err
	}
	// Heal configs written before tilde paths were expanded at the input
	// boundary: a literal "~" defeats every os.Stat downstream.
	c.WinePrefix = ExpandHome(c.WinePrefix)
	c.DiabloIIDir = ExpandHome(c.DiabloIIDir)
	c.MedianXLDir = ExpandHome(c.MedianXLDir)
	// Backfill any missing fields from discovery.
	d := defaultConfig(ctx)
	if c.WinePrefix == "" {
		c.WinePrefix = d.WinePrefix
	}
	if c.DiabloIIDir == "" {
		c.DiabloIIDir = d.DiabloIIDir
	}
	if c.MedianXLDir == "" {
		c.MedianXLDir = d.MedianXLDir
	}
	if c.VideoDriver == "" {
		c.VideoDriver = d.VideoDriver
	}
	if c.Channel != ChannelBeta {
		c.Channel = ChannelPublic
	}
	return &c, nil
}

// SaveConfig writes the config atomically: it marshals to a temp file in the
// config directory, syncs it, then renames over the live file. A crash or full
// disk mid-save therefore leaves either the old or the new file — never a
// truncated mix that LoadConfig would reject and fall back to defaults.
func SaveConfig(c *Config) error {
	p, err := configPath()
	if err != nil {
		return err
	}
	dir := filepath.Dir(p)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".config-*.json")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	succeeded := false
	defer func() {
		if !succeeded {
			tmp.Close()
			os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	// CreateTemp opens 0600; keep the historical 0644.
	if err := tmp.Chmod(0o644); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, p); err != nil {
		return err
	}
	succeeded = true
	return nil
}

func defaultConfig(ctx context.Context) Config {
	prefixes := DetectPrefixes()
	c := Config{VideoDriver: "3dfx", Channel: ChannelPublic}
	if len(prefixes) > 0 {
		c.WinePrefix = prefixes[0]
		if d2, err := FindDiabloII(ctx, c.WinePrefix); err == nil {
			c.DiabloIIDir = d2
			c.MedianXLDir = FindMedianXL(d2)
		}
	}
	return c
}

// gameExe returns the Windows path to median-xl's Game.exe resolved through
// the prefix's winepath (C:\... if in the prefix, Z:\... if elsewhere on disk).
func (c *Config) gameExe(ctx context.Context) (string, error) {
	return linuxToWindows(ctx, osRunner{}, c.WinePrefix, filepath.Join(c.MedianXLDir, "Game.exe"))
}

// gameDir is the linux working directory for the wine process.
func (c *Config) gameDir() string { return c.MedianXLDir }

func (c *Config) launchArgs() []string {
	args := []string{"-" + c.VideoDriver}
	if c.Fullscreen {
		args = append(args, "-fullscreen", "true")
	}
	return args
}

// Describe returns a short summary for the settings popup.
func (c *Config) Describe() []string {
	mk := func(s string) string {
		if s == "" {
			return "(not configured)"
		}
		return s
	}
	return []string{
		"Prefix:    " + mk(c.WinePrefix),
		"Diablo II: " + mk(c.DiabloIIDir),
		"Median XL: " + mk(c.MedianXLDir),
		"Driver:    -" + c.VideoDriver,
	}
}

package launcher

import (
	"os"
	"slices"
	"testing"
)

func TestLaunchGameRequiresInstallation(t *testing.T) {
	if err := LaunchGame(t.Context(), nil, &Config{}); err == nil {
		t.Fatal("launch accepted an empty installation path")
	}
}

// TestBuildLaunchSpec pins the pure wine-command assembly: the exe leads the
// args (followed by driver and optional fullscreen flags), WINEPREFIX is
// always set and DISPLAY is blanked only for native Wayland, the median-xl
// folder is the working directory, and game output stays wired to the
// launcher's streams.
func TestBuildLaunchSpec(t *testing.T) {
	const exe = `Z:\games\d2\median-xl\Game.exe`

	tests := []struct {
		name     string
		cfg      Config
		wantArgs []string
		wantEnv  []string
		wantDir  string
	}{
		{
			name: "windowed launch over x11",
			cfg: Config{
				WinePrefix:    "/home/iso/.wine",
				MedianXLDir:   "/home/iso/games/d2/median-xl",
				VideoDriver:   "3dfx",
				NativeWayland: false,
			},
			wantArgs: []string{exe, "-3dfx"},
			wantEnv:  []string{"WINEPREFIX=/home/iso/.wine"},
			wantDir:  "/home/iso/games/d2/median-xl",
		},
		{
			name: "fullscreen launch over x11",
			cfg: Config{
				WinePrefix:    "/home/iso/.wine",
				MedianXLDir:   "/home/iso/games/d2/median-xl",
				VideoDriver:   "3dfx",
				Fullscreen:    true,
				NativeWayland: false,
			},
			wantArgs: []string{exe, "-3dfx", "-fullscreen", "true"},
			wantEnv:  []string{"WINEPREFIX=/home/iso/.wine"},
			wantDir:  "/home/iso/games/d2/median-xl",
		},
		{
			name: "windowed native wayland blanks display",
			cfg: Config{
				WinePrefix:    "/home/iso/.wine",
				MedianXLDir:   "/home/iso/games/d2/median-xl",
				VideoDriver:   "3dfx",
				NativeWayland: true,
			},
			wantArgs: []string{exe, "-3dfx"},
			// DISPLAY last: exec lets later entries override os.Environ's.
			wantEnv: []string{"WINEPREFIX=/home/iso/.wine", "DISPLAY="},
			wantDir: "/home/iso/games/d2/median-xl",
		},
		{
			name: "fullscreen native wayland",
			cfg: Config{
				WinePrefix:    "/home/iso/.wine",
				MedianXLDir:   "/home/iso/games/d2/median-xl",
				VideoDriver:   "3dfx",
				Fullscreen:    true,
				NativeWayland: true,
			},
			wantArgs: []string{exe, "-3dfx", "-fullscreen", "true"},
			wantEnv:  []string{"WINEPREFIX=/home/iso/.wine", "DISPLAY="},
			wantDir:  "/home/iso/games/d2/median-xl",
		},
		{
			name: "driver flag derives from config",
			cfg: Config{
				WinePrefix:    "/home/iso/.wine",
				MedianXLDir:   "/home/iso/games/d2/median-xl",
				VideoDriver:   "d2d",
				NativeWayland: false,
			},
			wantArgs: []string{exe, "-d2d"},
			wantEnv:  []string{"WINEPREFIX=/home/iso/.wine"},
			wantDir:  "/home/iso/games/d2/median-xl",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			spec := buildLaunchSpec(&tt.cfg, exe)
			if spec.Name != "wine" {
				t.Errorf("command name = %q, want wine", spec.Name)
			}
			if !slices.Equal(spec.Args, tt.wantArgs) {
				t.Errorf("args = %v, want %v", spec.Args, tt.wantArgs)
			}
			if !slices.Equal(spec.Env, tt.wantEnv) {
				t.Errorf("env = %v, want %v", spec.Env, tt.wantEnv)
			}
			if spec.Dir != tt.wantDir {
				t.Errorf("dir = %q, want %q", spec.Dir, tt.wantDir)
			}
			if spec.Stdout != os.Stdout || spec.Stderr != os.Stderr {
				t.Errorf("stdout/stderr = %v/%v, want the launcher's os.Stdout/os.Stderr", spec.Stdout, spec.Stderr)
			}
		})
	}
}

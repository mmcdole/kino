package player

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// playerDef defines a platform-specific player command and playback arguments.
type playerDef struct {
	Binary        string
	SeekFlag      string   // Use %d for seconds placeholder, e.g., "--start=%d" or "-ss %d"
	ResumeArgs    []string // Additional auto-detection arguments used only when resuming
	URLBeforeSeek bool     // PotPlayer expects the media URL before switches
	ProgramPaths  []string // Conventional paths relative to Windows Program Files roots
	// IPCFlag makes the player listen for JSON IPC on a socket (%s), as mpv
	// does; empty for players without it.
	IPCFlag string
	// NoHLS marks a player that cannot open fragmented-MP4 HLS streams.
	NoHLS bool
}

// resolvedPlayer keeps the player identity separate from the executable path.
type resolvedPlayer struct {
	Definition playerDef
	Executable string
}

// Platform-specific player lists, ordered by priority (first match wins).
// Linux and Windows VLC need a separate instance to honor resume offsets;
// macOS VLC does not support --no-one-instance.
var linuxPlayers = []playerDef{
	{Binary: "mpv", SeekFlag: "--start=%d", IPCFlag: "--input-ipc-server=%s"},
	{Binary: "vlc", SeekFlag: "--start-time=%d", ResumeArgs: []string{"--no-one-instance"}},
	{Binary: "celluloid", SeekFlag: "--mpv-start=%d", IPCFlag: "--mpv-input-ipc-server=%s"},
	{Binary: "haruna", SeekFlag: "--start=%d"},
	{Binary: "smplayer", SeekFlag: "-ss %d"},
	{Binary: "mplayer", SeekFlag: "-ss %d"},
}

var darwinPlayers = []playerDef{
	{Binary: "iina", SeekFlag: "--mpv-start=%d", IPCFlag: "--mpv-input-ipc-server=%s"},
	{Binary: "mpv", SeekFlag: "--start=%d", IPCFlag: "--input-ipc-server=%s"},
	{Binary: "vlc", SeekFlag: "--start-time=%d"},
}

// Windows players, used both by native Windows and WSL interop. Under WSL they
// are checked after the native Linux list so an intentional WSLg install wins.
var windowsPlayers = []playerDef{
	{
		Binary:        "PotPlayerMini64.exe",
		SeekFlag:      "/seek=%d",
		URLBeforeSeek: true,
		NoHLS:         true,
		ProgramPaths:  []string{"DAUM/PotPlayer/PotPlayerMini64.exe"},
	},
	{
		Binary:        "PotPlayerMini.exe",
		SeekFlag:      "/seek=%d",
		URLBeforeSeek: true,
		NoHLS:         true,
		ProgramPaths:  []string{"DAUM/PotPlayer/PotPlayerMini.exe"},
	},
	{Binary: "mpv.exe", SeekFlag: "--start=%d", ProgramPaths: []string{"mpv/mpv.exe"}},
	{Binary: "vlc.exe", SeekFlag: "--start-time=%d", ResumeArgs: []string{"--no-one-instance"}, ProgramPaths: []string{"VideoLAN/VLC/vlc.exe"}},
}

// isWSL reports whether we are running inside Windows Subsystem for Linux.
func isWSL() bool {
	if os.Getenv("WSL_DISTRO_NAME") != "" || os.Getenv("WSL_INTEROP") != "" {
		return true
	}
	data, err := os.ReadFile("/proc/sys/kernel/osrelease")
	return err == nil && strings.Contains(strings.ToLower(string(data)), "microsoft")
}

// detectPlayer returns the first available player on PATH or in standard
// Windows Program Files locations.
func detectPlayer() (resolvedPlayer, bool) {
	underWSL := runtime.GOOS == "linux" && isWSL()
	var candidates []playerDef
	checkProgramFiles := false

	switch runtime.GOOS {
	case "darwin":
		candidates = darwinPlayers
	case "linux":
		candidates = linuxPlayers
		if underWSL {
			candidates = append(append([]playerDef{}, linuxPlayers...), windowsPlayers...)
			checkProgramFiles = true
		}
	case "windows":
		candidates = windowsPlayers
		checkProgramFiles = true
	default:
		return resolvedPlayer{}, false
	}

	for _, p := range candidates {
		if path, err := exec.LookPath(p.Binary); err == nil && path != "" {
			return resolvedPlayer{Definition: p, Executable: path}, true
		}
	}

	if checkProgramFiles {
		roots := windowsProgramFilesRoots(underWSL)
		for _, p := range windowsPlayers {
			if exe, ok := findInProgramFiles(p, roots); ok {
				return resolvedPlayer{Definition: p, Executable: exe}, true
			}
		}
	}

	return resolvedPlayer{}, false
}

var wslProgramFilesRoots = []string{"/mnt/c/Program Files", "/mnt/c/Program Files (x86)"}

func windowsProgramFilesRoots(underWSL bool) []string {
	if underWSL {
		return wslProgramFilesRoots
	}
	var roots []string
	for _, env := range []string{"ProgramFiles", "ProgramFiles(x86)"} {
		if dir := strings.TrimSpace(os.Getenv(env)); dir != "" {
			roots = append(roots, dir)
		}
	}
	return roots
}

func findInProgramFiles(p playerDef, roots []string) (string, bool) {
	for _, root := range roots {
		for _, rel := range p.ProgramPaths {
			candidate := filepath.Join(root, filepath.FromSlash(rel))
			if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
				return candidate, true
			}
		}
	}
	return "", false
}

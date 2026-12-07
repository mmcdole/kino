package player

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func fakeBinary(t *testing.T, dir, name string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func forceWSL(t *testing.T) {
	t.Helper()
	t.Setenv("WSL_DISTRO_NAME", "Ubuntu")
}

func TestDetectPlayerWSLFindsExe(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("linux-only")
	}
	dir := t.TempDir()
	fakeBinary(t, dir, "mpv.exe")
	t.Setenv("PATH", dir)
	forceWSL(t)

	p, found := detectPlayer()
	if !found || p.Definition.Binary != "mpv.exe" || p.Definition.SeekFlag != "--start=%d" {
		t.Fatalf("detected = (%+v, %v), want mpv.exe", p, found)
	}
}

func TestDetectPlayerWSLPotPlayerFirst(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("linux-only")
	}
	dir := t.TempDir()
	fakeBinary(t, dir, "mpv.exe")
	fakeBinary(t, dir, "PotPlayerMini64.exe")
	t.Setenv("PATH", dir)
	forceWSL(t)

	p, found := detectPlayer()
	if !found || p.Definition.Binary != "PotPlayerMini64.exe" || p.Definition.SeekFlag != "/seek=%d" {
		t.Fatalf("expected PotPlayer to win, got (%+v, %v)", p, found)
	}
}

func TestDetectPlayerWSLPrefersLinuxPlayer(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("linux-only")
	}
	dir := t.TempDir()
	fakeBinary(t, dir, "mpv")
	fakeBinary(t, dir, "mpv.exe")
	t.Setenv("PATH", dir)
	forceWSL(t)

	p, found := detectPlayer()
	if !found || p.Definition.Binary != "mpv" {
		t.Fatalf("expected native mpv to win, got (%+v, %v)", p, found)
	}
}

func TestFindInProgramFiles(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "DAUM", "PotPlayer", "PotPlayerMini64.exe")
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("exe"), 0o755); err != nil {
		t.Fatal(err)
	}

	got, ok := findInProgramFiles(windowsPlayers[0], []string{root})
	if !ok || got != target {
		t.Fatalf("findInProgramFiles = (%q, %v), want (%q, true)", got, ok, target)
	}
}

func TestPlayerArgs(t *testing.T) {
	t.Run("PotPlayer URL precedes seek switch", func(t *testing.T) {
		got, _ := detectedArgs(windowsPlayers[0], windowsPlayers[0].Binary, launchSpec{url: "http://media", offset: 42 * time.Second})
		want := []string{"http://media", "/seek=42"}
		if strings.Join(got, "\x00") != strings.Join(want, "\x00") {
			t.Fatalf("args = %#v, want %#v", got, want)
		}
	})

	t.Run("configured PotPlayer keeps all switches after URL", func(t *testing.T) {
		got, _ := buildArgs(windowsPlayers[0], windowsPlayers[0].Binary, launchSpec{url: "http://media", offset: 42 * time.Second}, []string{"/new"}, windowsPlayers[0].SeekFlag, windowsPlayers[0].URLBeforeSeek)
		want := []string{"http://media", "/new", "/seek=42"}
		if strings.Join(got, "\x00") != strings.Join(want, "\x00") {
			t.Fatalf("args = %#v, want %#v", got, want)
		}
	})

	for _, platform := range []struct {
		name             string
		players          []playerDef
		separateInstance bool
	}{
		{"macOS", darwinPlayers, false},
		{"Linux", linuxPlayers, true},
		{"Windows", windowsPlayers, true},
	} {
		t.Run(platform.name+" VLC resume", func(t *testing.T) {
			for _, player := range platform.players {
				if player.Binary != "vlc" && player.Binary != "vlc.exe" {
					continue
				}
				want := []string{"--start-time=921", "http://media"}
				if platform.separateInstance {
					want = append([]string{"--no-one-instance"}, want...)
				}
				got, _ := detectedArgs(player, player.Binary, launchSpec{url: "http://media", offset: 921 * time.Second})
				if strings.Join(got, "\x00") != strings.Join(want, "\x00") {
					t.Fatalf("resume args = %#v, want %#v", got, want)
				}
				if got, _ := detectedArgs(player, player.Binary, launchSpec{url: "http://media"}); len(got) != 1 || got[0] != "http://media" {
					t.Fatalf("play from start args = %#v, want only the URL", got)
				}
			}
		})
	}
}

func TestMediaArgs(t *testing.T) {
	mpv := linuxPlayers[0]
	vlc := linuxPlayers[1]
	one := launchSpec{url: "http://a", offset: 90 * time.Second, ipc: "/run/kino.sock"}
	for _, tc := range []struct {
		name   string
		player playerDef
		exe    string
		spec   launchSpec
		want   []string
		ipc    bool
	}{
		{"mpv listens on the socket", mpv, "/usr/bin/mpv", one,
			[]string{"--start=90", "--input-ipc-server=/run/kino.sock", "http://a"}, true},
		{"a Windows mpv from WSL can't reach a unix socket", mpv, "/mnt/c/mpv/mpv.exe", one,
			[]string{"--start=90", "http://a"}, false},
		{"VLC has no IPC", vlc, "/usr/bin/vlc", one,
			[]string{"--no-one-instance", "--start-time=90", "http://a"}, false},
		{"a session without a socket asks for none", mpv, "/usr/bin/mpv", launchSpec{url: "http://a"},
			[]string{"http://a"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ipc := detectedArgs(tc.player, tc.exe, tc.spec)
			if strings.Join(got, "\x00") != strings.Join(tc.want, "\x00") || ipc != tc.ipc {
				t.Fatalf("args = %#v (ipc %t), want %#v (ipc %t)", got, ipc, tc.want, tc.ipc)
			}
		})
	}
}

func TestFormatSeekArgs(t *testing.T) {
	tests := []struct {
		name string
		flag string
		want []string
	}{
		{name: "placeholder", flag: "--start=%d", want: []string{"--start=42"}},
		{name: "legacy equals", flag: "--start=", want: []string{"--start=42"}},
		{name: "separate value", flag: "-ss", want: []string{"-ss", "42"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := formatSeekArgs(test.flag, 42)
			if strings.Join(got, "\x00") != strings.Join(test.want, "\x00") {
				t.Fatalf("formatSeekArgs(%q) = %#v, want %#v", test.flag, got, test.want)
			}
		})
	}
}

func TestLookupSeekFlagForAbsoluteWindowsPath(t *testing.T) {
	player, _ := lookupPlayerDef(`/mnt/c/Program Files/VideoLAN/VLC/vlc.exe`)
	if got := player.SeekFlag; got != "--start-time=%d" {
		t.Fatalf("seek flag = %q, want --start-time=%%d", got)
	}
}

func TestLookupPlayerDefPrefersCurrentOS(t *testing.T) {
	darwinVLC, ok := lookupPlayerDefForOS("vlc", "darwin")
	if !ok || len(darwinVLC.ResumeArgs) != 0 {
		t.Fatalf("darwin vlc = %+v (ok=%t), expected no Linux --no-one-instance", darwinVLC, ok)
	}
	linuxVLC, ok := lookupPlayerDefForOS("vlc", "linux")
	if !ok || len(linuxVLC.ResumeArgs) == 0 {
		t.Fatalf("linux vlc = %+v (ok=%t), expected --no-one-instance", linuxVLC, ok)
	}
}

func TestParseSessionStatusPreservesAuthFailure(t *testing.T) {
	if err := parseSessionStatus("ok"); err != nil {
		t.Fatalf("ok: %v", err)
	}
	err := parseSessionStatus("auth-error session expired")
	if !strings.Contains(err.Error(), "session expired") {
		t.Fatalf("auth-error message lost: %v", err)
	}
	if err := parseSessionStatus("error boom"); err == nil || err.Error() != "boom" {
		t.Fatalf("error: %v", err)
	}
}

// PotPlayer cannot open fragmented-MP4 HLS; an unknown player keeps HLS.
func TestPlaysHLS(t *testing.T) {
	for command, want := range map[string]bool{
		`/mnt/c/Program Files/DAUM/PotPlayer/PotPlayerMini64.exe`: false,
		"mpv":        true,
		"someplayer": true,
	} {
		l := newLauncher(command, nil, "", nil)
		if got := l.playsHLS(); got != want {
			t.Errorf("playsHLS(%q) = %t, want %t", command, got, want)
		}
	}
}

// Credential query parameters and Kivo play IDs must never reach the log file.
func TestRedactTokens(t *testing.T) {
	in := []string{
		"--start=30",
		"http://server:8096/Videos/1/stream.mkv?Static=true&api_key=SECRET1",
		"http://server:32400/library/parts/2/file.mkv?X-Plex-Token=SECRET2&other=1",
		"http://server:8096/Videos/3/stream.mkv?Static=true&ApiKey=SECRET3&api_key=SECRET4",
		"http://server/x?myapikey=keep",
		"http://kivo:8484/api/v1/plays/SECRET5/files/0",
	}
	out := redactTokens(in)
	joined := strings.Join(out, " ")
	if strings.Contains(joined, "SECRET") {
		t.Fatalf("token leaked: %q", joined)
	}
	if !strings.Contains(joined, "api_key=REDACTED") || !strings.Contains(joined, "X-Plex-Token=REDACTED") || !strings.Contains(joined, "ApiKey=REDACTED") {
		t.Fatalf("redaction markers missing: %q", joined)
	}
	if out[4] != in[4] {
		t.Fatalf("non-credential param redacted: %q", out[4])
	}
	if out[0] != "--start=30" {
		t.Fatalf("non-URL arg mangled: %q", out[0])
	}
	if in[1] == out[1] {
		t.Fatal("input not redacted")
	}
}

// With no player installed, start returns an actionable error.
func TestNoPlayerReturnsActionableError(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	t.Setenv("ProgramFiles", t.TempDir())
	t.Setenv("ProgramFiles(x86)", t.TempDir())
	origWSL := wslProgramFilesRoots
	wslProgramFilesRoots = []string{t.TempDir()}
	t.Cleanup(func() { wslProgramFilesRoots = origWSL })

	l := newLauncher("", nil, "", nil)
	_, err := l.start(context.Background(), launchSpec{url: "http://example.invalid/stream"})
	if err == nil || !strings.Contains(err.Error(), "player.command") {
		t.Fatalf("expected actionable error, got: %v", err)
	}
}

func TestCanceledLaunchDoesNotStartPlayer(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	l := newLauncher("nonexistent-player", nil, "", nil)
	if err := l.launch(ctx, "http://media", 0); err != context.Canceled {
		t.Fatalf("canceled launch attempted to start a player: %v", err)
	}
}

func TestInstalledMacOSVLCAcceptsResumeArguments(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS VLC argument compatibility")
	}
	binary, err := exec.LookPath("vlc")
	if err != nil {
		t.Skip("VLC is not installed on PATH")
	}
	for _, player := range darwinPlayers {
		if player.Binary != "vlc" {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		args, _ := detectedArgs(player, binary, launchSpec{url: "--version", offset: 921 * time.Second})
		output, err := exec.CommandContext(ctx, binary, args...).CombinedOutput()
		if err != nil {
			t.Fatalf("VLC rejected resume arguments: %v\n%s", err, output)
		}
	}
}

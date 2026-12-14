package player

import (
	"context"
	"fmt"
	"log/slog"
	"os/exec"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// launcher launches media URLs in an external player.
type launcher struct {
	command  string   // configured player command, empty to auto-detect
	args     []string // additional arguments for the player
	seekFlag string   // user-configured seek flag (e.g., "--start=%d"), overrides table lookup
	logger   *slog.Logger
}

// launchSpec is what one launch opens.
type launchSpec struct {
	url    string
	offset time.Duration
	ipc    string // unix socket for the player to listen on, when it can
}

// playerProcess tracks a launched player when the OS exposes its process.
type playerProcess struct {
	cmd *exec.Cmd // nil when the player's lifetime can't be followed (e.g. macOS open -a)
	ipc bool      // whether the player was told to listen on the spec's socket
}

func newLauncher(command string, args []string, seekFlag string, logger *slog.Logger) *launcher {
	if logger == nil {
		logger = slog.Default()
	}
	return &launcher{
		command:  command,
		args:     args,
		seekFlag: seekFlag,
		logger:   logger,
	}
}

// launch opens a media URL in the configured or auto-detected player.
// The player outlives the call; nothing waits on it.
func (l *launcher) launch(ctx context.Context, url string, startOffset time.Duration) error {
	p, err := l.start(ctx, launchSpec{url: url, offset: startOffset})
	if err != nil {
		return err
	}
	p.release()
	return nil
}

// playsHLS reports whether the player start would launch can open HLS. An
// unknown player is assumed to.
func (l *launcher) playsHLS() bool {
	if l.command != "" {
		def, _ := lookupPlayerDef(l.command)
		return !def.NoHLS
	}
	p, found := detectPlayer()
	return !found || !p.Definition.NoHLS
}

// start launches the configured or auto-detected player.
func (l *launcher) start(ctx context.Context, spec launchSpec) (playerProcess, error) {
	if err := ctx.Err(); err != nil {
		return playerProcess{}, err
	}
	if l.command != "" {
		l.logger.Info("using configured player", "command", l.command)
		return l.launchConfigured(spec)
	}
	p, found := detectPlayer()
	if !found {
		return playerProcess{}, fmt.Errorf("no media player found — install mpv (or vlc), or set player.command in config.yaml")
	}
	l.logger.Info("auto-detected player", "binary", p.Definition.Binary, "executable", p.Executable)
	args, ipc := detectedArgs(p.Definition, p.Executable, spec)
	return l.startCmd(p.Executable, args, ipc)
}

func (l *launcher) startCmd(executable string, args []string, ipc bool) (playerProcess, error) {
	l.logger.Debug("executing player", "executable", executable, "args", redactTokens(args))
	cmd := exec.Command(executable, args...)
	if err := cmd.Start(); err != nil {
		return playerProcess{}, err
	}
	return playerProcess{cmd: cmd, ipc: ipc}, nil
}

func detectedArgs(def playerDef, executable string, spec launchSpec) ([]string, bool) {
	var extra []string
	if int(spec.offset.Seconds()) > 0 {
		extra = def.ResumeArgs
	}
	return buildArgs(def, executable, spec, extra, def.SeekFlag, def.URLBeforeSeek)
}

func buildArgs(def playerDef, executable string, spec launchSpec, extraArgs []string, seekFlag string, urlBeforeSeek bool) ([]string, bool) {
	var mediaArgs []string
	ipc := spec.ipc != "" && def.IPCFlag != "" && !strings.HasSuffix(strings.ToLower(executable), ".exe")
	if ipc {
		mediaArgs = append(mediaArgs, fmt.Sprintf(def.IPCFlag, spec.ipc))
	}
	mediaArgs = append(mediaArgs, spec.url)
	seekArgs := formatSeekArgs(seekFlag, int(spec.offset.Seconds()))
	if urlBeforeSeek {
		args := append(append([]string{}, mediaArgs...), extraArgs...)
		return append(args, seekArgs...), ipc
	}
	args := append([]string{}, extraArgs...)
	args = append(args, seekArgs...)
	return append(args, mediaArgs...), ipc
}

func formatSeekArgs(flag string, offsetSecs int) []string {
	flag = strings.TrimSpace(flag)
	if flag == "" || offsetSecs <= 0 {
		return nil
	}
	offset := strconv.Itoa(offsetSecs)
	switch {
	case strings.Contains(flag, "%d"):
		flag = strings.ReplaceAll(flag, "%d", offset)
	case strings.HasSuffix(flag, "="):
		// Backward-compatible with the originally documented "--start=" form.
		flag += offset
	default:
		flag += " " + offset
	}
	return strings.Fields(flag)
}

func (l *launcher) launchConfigured(spec launchSpec) (playerProcess, error) {
	def, known := lookupPlayerDef(l.command)
	// On macOS, fall back to 'open -a' when command is an app bundle name not
	// on PATH. open exits immediately and does not expose a child process or
	// reliable IPC lifetime, so leave IPC off for that path.
	useMacOSOpen := false
	if runtime.GOOS == "darwin" {
		if _, err := exec.LookPath(l.command); err != nil {
			useMacOSOpen = true
			spec.ipc = ""
		}
	}

	seekFlag := l.seekFlag
	if seekFlag == "" {
		seekFlag = def.SeekFlag
	}
	if offsetSecs := int(spec.offset.Seconds()); offsetSecs > 0 && seekFlag == "" {
		l.logger.Warn("cannot set start offset - unknown player, configure start_flag in config",
			"command", l.command, "offset", offsetSecs)
	}

	args, ipc := buildArgs(def, l.command, spec, l.args, seekFlag, known && def.URLBeforeSeek)
	if useMacOSOpen {
		return playerProcess{}, l.launchMacOSApp(l.command, args)
	}
	return l.startCmd(l.command, args, ipc)
}

func lookupPlayerDef(binary string) (playerDef, bool) {
	return lookupPlayerDefForOS(binary, runtime.GOOS)
}

func lookupPlayerDefForOS(binary, goos string) (playerDef, bool) {
	wanted := executableName(binary)
	var tables [][]playerDef
	switch goos {
	case "darwin":
		tables = [][]playerDef{darwinPlayers, linuxPlayers, windowsPlayers}
	case "windows":
		tables = [][]playerDef{windowsPlayers, linuxPlayers, darwinPlayers}
	default:
		tables = [][]playerDef{linuxPlayers, darwinPlayers, windowsPlayers}
	}
	for _, table := range tables {
		for _, p := range table {
			if strings.EqualFold(executableName(p.Binary), wanted) {
				return p, true
			}
		}
	}
	return playerDef{}, false
}

func executableName(command string) string {
	command = strings.Trim(strings.TrimSpace(command), `"`)
	command = strings.ReplaceAll(command, `\`, "/")
	if index := strings.LastIndex(command, "/"); index >= 0 {
		return command[index+1:]
	}
	return command
}

func (l *launcher) launchMacOSApp(appName string, playerArgs []string) error {
	cmdArgs := []string{"-a", appName}
	if len(playerArgs) > 0 {
		cmdArgs = append(cmdArgs, "--args")
		cmdArgs = append(cmdArgs, playerArgs...)
	}
	l.logger.Debug("using macOS 'open -a'", "app", appName, "args", redactTokens(cmdArgs))
	cmd := exec.Command("open", cmdArgs...)
	if err := cmd.Start(); err != nil {
		return err
	}
	playerProcess{cmd: cmd}.release() // open exits at once; the app is not its child
	return nil
}

func (r playerProcess) wait() bool {
	if r.cmd == nil {
		return false
	}
	_ = r.cmd.Wait()
	return true
}

func (r playerProcess) release() {
	if r.cmd != nil {
		go func() { _ = r.cmd.Wait() }()
	}
}

// tokenParamRe matches credential query parameters in stream URLs.
var tokenParamRe = regexp.MustCompile(`(?i)([?&](?:api_key|apikey|X-Plex-Token)=)[^&\s"']+`)

// playPathRe matches the play ID in a Kivo media URL, which is its credential.
var playPathRe = regexp.MustCompile(`(/plays/)[^/\s"']+`)

// redactTokens masks credentials in stream URLs before anything containing
// one reaches the log file.
func redactTokens(args []string) []string {
	out := make([]string, len(args))
	for i, a := range args {
		a = tokenParamRe.ReplaceAllString(a, "${1}REDACTED")
		out[i] = playPathRe.ReplaceAllString(a, "${1}REDACTED")
	}
	return out
}

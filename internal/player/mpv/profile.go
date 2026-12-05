package mpv

import (
	"bytes"
	"image"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/Pouya-Amiri/Faro/internal/player/discovery"
)

type Profile string

const (
	ProfileMPV     Profile = "mpv"
	ProfileMPVNet  Profile = "mpv.net"
	ProfileIINA    Profile = "iina"
	ProfileMemento Profile = "memento"
	// ProfileFaroPlayer is Faro Player, a GTK player built on libmpv that
	// speaks mpv's IPC. Faro resolves YouTube for it as for mpv, and it adds
	// native features: chat over the video, the room's queue in a sidebar,
	// and a friend's download progress on the seek bar.
	ProfileFaroPlayer Profile = "faro-player"
)

type Config struct {
	Profile    Profile
	Executable string
	ExtraArgs  []string
}

func (c Config) executable() (string, error) {
	if c.Executable != "" {
		return preferWindowsExecutable(c.Profile, c.Executable), nil
	}
	return discovery.Find(string(c.Profile))
}

func preferWindowsExecutable(profile Profile, executable string) string {
	if runtime.GOOS != "windows" || profile != ProfileMPV && profile != ProfileMPVNet {
		return executable
	}
	if filepath.Ext(executable) == "" {
		if resolved, err := exec.LookPath(executable + ".exe"); err == nil {
			return resolved
		}
		return executable
	}
	if !strings.EqualFold(filepath.Ext(executable), ".com") {
		return executable
	}
	sibling := strings.TrimSuffix(executable, filepath.Ext(executable)) + ".exe"
	if info, err := os.Stat(sibling); err == nil && !info.IsDir() {
		return sibling
	}
	return executable
}

func (c Config) arguments(ipcPath, initialSource string) []string {
	// User options come first so Faro's lifecycle and IPC requirements cannot
	// be accidentally overridden by saved Extra Arguments.
	args := safeExtraArguments(c.ExtraArgs)
	if c.Profile == ProfileFaroPlayer {
		// A dedicated, controlled window; it is idle until Faro opens media.
		args = append(args, "--input-ipc-server="+ipcPath)
		if initialSource != "" {
			args = append(args, initialSource)
		}
		return args
	}
	if c.Profile == ProfileIINA {
		args = iinaArguments(args)
		args = append(args,
			// iina-cli otherwise exits immediately after launching the app. Faro
			// owns this dedicated instance and needs the wrapper to track it.
			"--keep-running",
			"--no-stdin",
			"--mpv-input-ipc-server="+ipcPath,
			"--mpv-idle=yes",
			// The placeholder image stays up until Faro opens media.
			"--mpv-image-display-duration=inf",
		)
		if initialSource != "" {
			args = append(args, initialSource)
		}
		// IINA creates its mpv core, and with it the IPC server, only when it
		// opens something, and it shows its player window only for media it
		// opened itself. It closes that window for good whenever the core goes
		// idle, after which media plays without a window. So IINA is started
		// with a placeholder image, which Faro keeps queued after every file
		// it opens (see MPV.openSource) and reports as nothing loaded.
		return append(args, iinaPlaceholder(ipcPath))
	} else {
		args = append(args,
			"--idle=yes",
			"--force-window=yes",
			"--input-ipc-server="+ipcPath,
			"--no-terminal",
		)
		if c.Profile == ProfileMPVNet {
			args = append(args,
				// mpv.net defaults to one shared process. A dedicated process is
				// required so Faro owns the unique IPC pipe it created above.
				"--process-instance=multi",
				"--auto-load-folder=no",
			)
		}
	}
	if initialSource != "" {
		args = append(args, initialSource)
	}
	return args
}

// iinaPlaceholder is the path of the image IINA shows while Faro has no
// media open. It lives beside the IPC socket, in a directory private to one
// player instance and removed with it.
func iinaPlaceholder(ipcPath string) string {
	return filepath.Join(filepath.Dir(ipcPath), "Faro.png")
}

// writeIINAPlaceholder writes a black 1280x720 image, which also gives IINA's
// window a sensible size before the first media opens.
func writeIINAPlaceholder(path string) error {
	var data bytes.Buffer
	if err := png.Encode(&data, image.NewGray(image.Rect(0, 0, 1280, 720))); err != nil {
		return err
	}
	return os.WriteFile(path, data.Bytes(), 0o600)
}

// iinaCLIOptions are iina-cli's own flags; everything else must reach IINA's
// mpv core as --mpv-<option>.
var iinaCLIOptions = map[string]bool{
	"--separate-windows": true, "-w": true, "--stdin": true, "--no-stdin": true,
	"--keep-running": true, "--music-mode": true, "--pip": true, "--help": true, "-h": true,
}

// iinaArguments rewrites mpv-style Extra Arguments for iina-cli, which only
// accepts mpv options with an --mpv- prefix and not in their --no- form:
// --fs becomes --mpv-fs and --no-border becomes --mpv-border=no.
func iinaArguments(values []string) []string {
	result := make([]string, 0, len(values))
	for _, value := range values {
		key := strings.ToLower(strings.SplitN(value, "=", 2)[0])
		switch {
		case !strings.HasPrefix(value, "--") || iinaCLIOptions[key] || strings.HasPrefix(key, "--mpv-"):
			result = append(result, value)
		case strings.HasPrefix(value, "--no-") && !strings.Contains(value, "="):
			result = append(result, "--mpv-"+strings.TrimPrefix(value, "--no-")+"=no")
		default:
			result = append(result, "--mpv-"+strings.TrimPrefix(value, "--"))
		}
	}
	return result
}

func safeExtraArguments(values []string) []string {
	result := make([]string, 0, len(values))
	for index := 0; index < len(values); index++ {
		value := values[index]
		key := strings.ToLower(strings.SplitN(value, "=", 2)[0])
		switch key {
		case "--input-ipc-server", "--mpv-input-ipc-server", "--process-instance", "--idle", "--mpv-idle":
			// The space-separated forms consume the next argument as their value.
			if value == key && index+1 < len(values) {
				index++
			}
			continue
		case "--no-idle":
			continue
		}
		result = append(result, value)
	}
	return result
}

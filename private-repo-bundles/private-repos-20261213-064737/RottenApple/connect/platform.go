package connect

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
)

var linkChars = regexp.MustCompile(`^[a-z]+://[A-Za-z0-9._~:/?#\[\]@!$&'()*+,;=%-]+$`)

// OpenLink hands a service link to the operating system. Only the registered service schemes are
// opened, the text is limited to URL characters and it is passed as one argument, never to a shell.
func OpenLink(link string) error {
	ok := false
	for _, s := range Services {
		if strings.HasPrefix(link, s.Scheme+"://connect?") {
			ok = true
		}
	}
	if !ok || len(link) > 2048 || !linkChars.MatchString(link) {
		return errors.New("connect: refusing to open that link")
	}
	switch runtime.GOOS {
	case "darwin":
		return exec.Command("/usr/bin/open", link).Start()
	case "windows":
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", link).Start()
	default:
		return exec.Command("xdg-open", link).Start()
	}
}

// SystemInstalled is the best-effort check for a service app that was not installed through the
// launcher. It looks for the app where the platform keeps such things. It has only been run on Linux
// (docs/STATUS.md): the macOS and Windows branches are untested.
func SystemInstalled(s Service) bool {
	switch runtime.GOOS {
	case "darwin":
		home, _ := os.UserHomeDir()
		name := s.Display + ".app"
		for _, d := range []string{"/Applications", filepath.Join(home, "Applications")} {
			if st, err := os.Stat(filepath.Join(d, name)); err == nil && st.IsDir() {
				return true
			}
		}
		return false
	case "windows":
		return exec.Command("reg", "query", `HKCU\Software\Classes\`+s.Scheme, "/ve").Run() == nil ||
			exec.Command("reg", "query", `HKLM\Software\Classes\`+s.Scheme, "/ve").Run() == nil
	default:
		out, err := exec.Command("xdg-mime", "query", "default", "x-scheme-handler/"+s.Scheme).Output()
		return err == nil && strings.TrimSpace(string(out)) != ""
	}
}

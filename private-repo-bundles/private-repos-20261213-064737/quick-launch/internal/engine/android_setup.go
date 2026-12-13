package engine

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// Android command-line tools release used by `android setup` (Google's download, per OS).
const cmdlineToolsBuild = "11076708"

// AndroidSDKPackages are what QuickLaunch needs from the SDK.
var AndroidSDKPackages = []string{"platform-tools", "platforms;android-35", "build-tools;35.0.0"}

// AndroidSetup installs the SDK command-line tools into <home>/android-sdk (when no SDK exists) and the
// packages above. Google's SDK licences must be accepted explicitly (acceptLicenses). Needs a JDK.
func (e *Engine) AndroidSetup(acceptLicenses bool, log io.Writer) (*AndroidToolchain, error) {
	if !acceptLicenses {
		return nil, errors.New("installing the Android SDK means accepting Google's Android SDK licence terms (https://developer.android.com/studio/terms); run again with --accept-licenses if you agree")
	}
	tc := e.FindAndroidToolchain()
	if tc.Java == "" {
		return nil, errors.New("the Android SDK manager needs Java: install a JDK 17+ (e.g. Temurin) and set JAVA_HOME")
	}
	sdk := tc.SDK
	if sdk == "" {
		sdk = filepath.Join(e.Home, "android-sdk")
	}
	sm := filepath.Join(sdk, "cmdline-tools", "latest", "bin", exeName("sdkmanager"))
	if runtime.GOOS == "windows" {
		sm = strings.TrimSuffix(sm, ".exe") + ".bat"
	}
	if !exists(sm) {
		osn := map[string]string{"darwin": "mac", "windows": "win", "linux": "linux"}[runtime.GOOS]
		u := fmt.Sprintf("https://dl.google.com/android/repository/commandlinetools-%s-%s_latest.zip", osn, cmdlineToolsBuild)
		fmt.Fprintf(log, "downloading %s\n", u)
		if err := downloadUnzip(u, filepath.Join(sdk, "cmdline-tools")); err != nil {
			return nil, err
		}
		os.RemoveAll(filepath.Join(sdk, "cmdline-tools", "latest"))
		if err := os.Rename(filepath.Join(sdk, "cmdline-tools", "cmdline-tools"), filepath.Join(sdk, "cmdline-tools", "latest")); err != nil {
			return nil, err
		}
	}
	lic := exec.Command(sm, "--sdk_root="+sdk, "--licenses")
	lic.Stdin = strings.NewReader(strings.Repeat("y\n", 20)) // the user said --accept-licenses
	lic.Stdout, lic.Stderr = log, log
	if err := lic.Run(); err != nil {
		return nil, fmt.Errorf("sdkmanager --licenses: %v", err)
	}
	cmd := exec.Command(sm, append([]string{"--sdk_root=" + sdk}, AndroidSDKPackages...)...)
	cmd.Stdout, cmd.Stderr = log, log
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("sdkmanager: %v", err)
	}
	os.Setenv("ANDROID_HOME", sdk)
	return e.FindAndroidToolchain(), nil
}

func downloadUnzip(u, dir string) error {
	resp, err := http.Get(u)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("download %s: HTTP %d", u, resp.StatusCode)
	}
	tmp, err := os.CreateTemp("", "ql-dl-*.zip")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := io.Copy(tmp, resp.Body); err != nil {
		tmp.Close()
		return err
	}
	tmp.Close()
	z, err := zip.OpenReader(tmp.Name())
	if err != nil {
		return err
	}
	defer z.Close()
	for _, f := range z.File {
		p := filepath.Join(dir, filepath.FromSlash(f.Name))
		if !strings.HasPrefix(p, filepath.Clean(dir)+string(os.PathSeparator)) {
			return fmt.Errorf("bad path in archive: %s", f.Name)
		}
		if f.FileInfo().IsDir() {
			os.MkdirAll(p, 0o755)
			continue
		}
		os.MkdirAll(filepath.Dir(p), 0o755)
		rc, err := f.Open()
		if err != nil {
			return err
		}
		mode := f.Mode().Perm() | 0o600
		if strings.Contains(f.Name, "/bin/") {
			mode |= 0o755
		}
		w, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, mode)
		if err != nil {
			rc.Close()
			return err
		}
		_, err = io.Copy(w, rc)
		rc.Close()
		w.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

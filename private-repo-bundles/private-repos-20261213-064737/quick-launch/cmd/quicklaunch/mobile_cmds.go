package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"

	"quicklaunch/internal/engine"
)

// quicklaunch android doctor | setup --accept-licenses | key create|import|show | verify APK
func cmdAndroid(e *engine.Engine, args []string) error {
	if len(args) == 0 {
		args = []string{"doctor"}
	}
	switch args[0] {
	case "doctor":
		tc := e.FindAndroidToolchain()
		out(tc, func() {
			show := func(n, v string) {
				if v == "" {
					v = "-"
				}
				fmt.Printf("  %-12s %s\n", n, v)
			}
			show("SDK", tc.SDK)
			show("build-tools", tc.BuildTools)
			show("platform", tc.AndroidJar)
			show("java", tc.Java)
			show("keytool", tc.Keytool)
			show("gradle", tc.Gradle)
			show("flutter", tc.Flutter)
			show("godot", tc.Godot)
			show("unity", tc.Unity)
			if k, err := e.AndroidKey(); err == nil {
				fmt.Printf("  %-12s %s (%s), certificate SHA-256 %s\n", "signing key", k.Alias, k.Subject, k.CertSHA256)
			} else {
				fmt.Printf("  %-12s none (`quicklaunch android key create`)\n", "signing key")
			}
			for _, m := range tc.Missing {
				fmt.Println("  missing:", m)
			}
			if len(tc.Missing) == 0 {
				fmt.Println("  ready: plain projects build directly (aapt2, javac, d8); Gradle/Flutter/Godot/Unity projects use their own tool when it is installed")
			}
		})
		return nil
	case "setup":
		fs := flag.NewFlagSet("android setup", flag.ContinueOnError)
		accept := fs.Bool("accept-licenses", false, "accept Google's Android SDK licence terms (https://developer.android.com/studio/terms)")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		tc, err := e.AndroidSetup(*accept, os.Stderr)
		if err != nil {
			return err
		}
		fmt.Printf("Android SDK ready in %s (build-tools %s)\n", tc.SDK, tc.BuildTools)
		if len(tc.Missing) > 0 {
			fmt.Println("still missing:", strings.Join(tc.Missing, "; "))
		}
		return nil
	case "key":
		sub := "show"
		if len(args) > 1 {
			sub = args[1]
		}
		switch sub {
		case "show":
			k, err := e.AndroidKey()
			if err != nil {
				return err
			}
			out(k, func() {
				fmt.Printf("alias %s, %s, certificate SHA-256 %s (keystore and password in the secret store)\n", k.Alias, k.Subject, k.CertSHA256)
			})
			return nil
		case "create":
			fs := flag.NewFlagSet("android key create", flag.ContinueOnError)
			alias := fs.String("alias", "quicklaunch", "key alias")
			dname := fs.String("dname", "", `certificate subject, e.g. "CN=Josh Franklinn, O=GrimVirus, C=US"`)
			if err := fs.Parse(args[2:]); err != nil {
				return err
			}
			k, err := e.CreateAndroidKey(*alias, *dname)
			if err != nil {
				return err
			}
			fmt.Printf("created Android signing key %s (RSA 4096, ~27 years), certificate SHA-256 %s\nThe keystore and its random password are in the secret store; back them up with `quicklaunch secrets get android.keystore` (base64 PKCS12) — apps can only be updated with the same key.\n", k.Alias, k.CertSHA256)
			return nil
		case "import":
			fs := flag.NewFlagSet("android key import", flag.ContinueOnError)
			alias := fs.String("alias", "", "alias of the key inside the keystore")
			if err := fs.Parse(reorder(args[2:])); err != nil {
				return err
			}
			if fs.NArg() != 1 || *alias == "" {
				return errors.New("android key import FILE --alias A   (keystore password on stdin or a hidden prompt)")
			}
			pw, err := readSecret("", "Keystore password")
			if err != nil {
				return err
			}
			k, err := e.ImportAndroidKey(fs.Arg(0), *alias, string(pw))
			for i := range pw {
				pw[i] = 0
			}
			if err != nil {
				return err
			}
			fmt.Printf("imported Android signing key %s, certificate SHA-256 %s; you can now delete %s\n", k.Alias, k.CertSHA256, fs.Arg(0))
			return nil
		}
		return fmt.Errorf("android key show|create|import")
	case "verify":
		if len(args) != 2 {
			return errors.New("android verify APK")
		}
		s, err := engine.VerifyAPK(e.FindAndroidToolchain(), args[1])
		if err != nil {
			return err
		}
		out(s, func() {
			fmt.Printf("signed (%s), certificate SHA-256 %s\n", strings.Join(s.Schemes, ","), s.CertSHA256)
		})
		return nil
	}
	return fmt.Errorf("unknown android command %q (doctor, setup, key, verify)", args[0])
}

// quicklaunch ios doctor | remote
func cmdIOS(args []string) error {
	if len(args) == 0 {
		args = []string{"doctor"}
	}
	switch args[0] {
	case "doctor":
		if engine.HostOS() != "macos" {
			fmt.Println("iOS builds need Xcode, which runs only on a Mac. Run QuickLaunch on a Mac, or see `quicklaunch ios remote`.")
		} else if r, err := engine.InspectIOS("."); err == nil && r.Xcodebuild != "" {
			fmt.Println("xcodebuild:", r.Xcodebuild)
		} else {
			fmt.Println("xcodebuild not found: install Xcode and run `sudo xcode-select -s /Applications/Xcode.app`")
		}
		fmt.Println(engine.IOSNotice)
		return nil
	case "remote":
		fmt.Println(`Remote Mac worker (design only, not available yet; docs/PLATFORMS.md#ios-mac-only):
  a Mac you own runs "quicklaunch worker serve"; QuickLaunch on Windows/Linux pairs with it
  (one-time code + mutual TLS), sends the project, and gets back the signed .ipa and .rarxai.
  Signing stays on the Mac (its keychain and provisioning profiles).`)
		return nil
	}
	return fmt.Errorf("unknown ios command %q (doctor, remote)", args[0])
}

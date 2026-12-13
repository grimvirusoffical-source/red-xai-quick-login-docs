package main

import (
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"rottenapple/keystore"
	"rottenapple/quicklaunch"
)

// ql sign, ql key, ql doctor. Private keys are read from a local key file or the keystore and are
// never printed; ql only ever prints the public key and its short id.

type keySource struct {
	keyFile, keystoreName, backend, dir string
}

func (k *keySource) flags(fs *flag.FlagSet) {
	fs.StringVar(&k.keyFile, "key", "", "signing key file (hex, mode 600)")
	fs.StringVar(&k.keystoreName, "keystore-key", "", "name of the signing key in the keystore")
	fs.StringVar(&k.backend, "keystore", "auto", "keystore backend: auto, file or keychain (macOS Keychain is untested)")
	fs.StringVar(&k.dir, "keystore-dir", "", "directory for the file keystore (default: your config directory)")
}

func (k *keySource) store() (keystore.Store, error) { return keystore.Open(k.backend, k.dir) }

func (k *keySource) load() (ed25519.PrivateKey, error) {
	switch {
	case k.keyFile != "" && k.keystoreName != "":
		return nil, errors.New("give --key or --keystore-key, not both")
	case k.keyFile != "":
		return quicklaunch.LoadSigningKeyFile(k.keyFile)
	case k.keystoreName != "":
		st, err := k.store()
		if err != nil {
			return nil, err
		}
		b, err := st.Get(k.keystoreName)
		if err != nil {
			return nil, fmt.Errorf("keystore %s: %w", st.Backend(), err)
		}
		defer wipe(b)
		return quicklaunch.ParseSigningKey(b)
	}
	return nil, errors.New("give a signing key: --key FILE or --keystore-key NAME")
}

func wipe(b []byte) {
	for i := range b {
		b[i] = 0
	}
}

func cmdSign(args []string) error {
	fs := flag.NewFlagSet("sign", flag.ContinueOnError)
	var ks keySource
	ks.flags(fs)
	out := fs.String("out", "", "signature file to write (default: MANIFEST.sig)")
	force := fs.Bool("force", false, "overwrite an existing signature file")
	check := fs.Bool("check", false, "verify instead of sign")
	sigF := fs.String("sig", "", "with --check: the signature file (default: MANIFEST.sig)")
	pub := fs.String("pub", "", "with --check: the public key to trust, in hex")
	path, err := parseFlags(fs, args)
	if err != nil {
		return err
	}
	if path == "" {
		return errors.New("sign needs a MANIFEST file")
	}
	manifest, err := readSmall(path, quicklaunch.MaxManifestFile)
	if err != nil {
		return err
	}
	if *check {
		return signCheck(path, manifest, *sigF, *pub)
	}
	key, err := ks.load()
	if err != nil {
		return err
	}
	defer wipe(key)
	sig, err := quicklaunch.SignManifest(manifest, key)
	if err != nil {
		return err
	}
	dst := *out
	if dst == "" {
		dst = path + ".sig"
	}
	flags := os.O_WRONLY | os.O_CREATE | os.O_EXCL
	if *force {
		flags = os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	}
	f, err := os.OpenFile(dst, flags, 0o644)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return fmt.Errorf("%s already exists (use --force to replace it)", dst)
		}
		return err
	}
	if _, err := f.Write(sig.Encode()); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	fmt.Printf("signed %s with key %s -> %s\n", path, sig.KeyID, dst)
	return nil
}

func signCheck(path string, manifest []byte, sigPath, pubHex string) error {
	if sigPath == "" {
		sigPath = path + ".sig"
	}
	raw, err := readSmall(sigPath, 4096)
	if err != nil {
		return err
	}
	sig, err := quicklaunch.ParseManifestSig(raw)
	if err != nil {
		return err
	}
	var trusted ed25519.PublicKey
	if pubHex != "" {
		b, err := hex.DecodeString(strings.TrimSpace(pubHex))
		if err != nil || len(b) != ed25519.PublicKeySize {
			return errors.New("--pub must be a 32-byte public key in hex")
		}
		trusted = b
	}
	v, err := quicklaunch.VerifyManifestSig(manifest, sig, trusted)
	if err != nil {
		return err
	}
	if v.Trusted {
		fmt.Printf("OK: %s was signed by the key you trust (%s)\n", path, v.KeyID)
	} else {
		fmt.Printf("valid, but NOT trusted: the signature is consistent with key %s, which you did not pin with --pub; anyone can make such a signature\n", v.KeyID)
	}
	return nil
}

func readSmall(path string, max int64) ([]byte, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() || fi.Size() > max {
		return nil, fmt.Errorf("%s must be a regular file of at most %d bytes", path, max)
	}
	return os.ReadFile(path)
}

func cmdKey(args []string) error {
	if len(args) == 0 {
		return errors.New("key needs a subcommand: import, remove or pub")
	}
	sub, rest := args[0], args[1:]
	fs := flag.NewFlagSet("key "+sub, flag.ContinueOnError)
	var ks keySource
	ks.flags(fs)
	name := fs.String("name", "", "keystore entry name")
	switch sub {
	case "import":
		path, err := parseFlags(fs, rest)
		if err != nil {
			return err
		}
		if path == "" || *name == "" {
			return errors.New("key import needs a key FILE and --name")
		}
		key, err := quicklaunch.LoadSigningKeyFile(path)
		if err != nil {
			return err
		}
		defer wipe(key)
		st, err := ks.store()
		if err != nil {
			return err
		}
		if _, err := st.Get(*name); err == nil {
			return fmt.Errorf("keystore entry %q already exists; remove it first", *name)
		} else if !errors.Is(err, keystore.ErrNotFound) {
			return err
		}
		hexKey := []byte(hex.EncodeToString(key))
		defer wipe(hexKey)
		if err := st.Set(*name, hexKey); err != nil {
			return err
		}
		fmt.Printf("stored key %s as %q in the %s keystore.\nThe original file %s is still on disk: delete it yourself once you have checked `ql doctor` (ql will not delete a key for you).\n",
			quicklaunch.KeyID(key.Public().(ed25519.PublicKey)), *name, st.Backend(), path)
		if st.Backend() == "file" {
			fmt.Println("note: the file keystore is not encrypted; it only relies on file permissions.")
		}
		return nil
	case "remove":
		if _, err := parseFlags(fs, rest); err != nil {
			return err
		}
		if *name == "" {
			return errors.New("key remove needs --name")
		}
		st, err := ks.store()
		if err != nil {
			return err
		}
		if err := st.Delete(*name); err != nil {
			return err
		}
		fmt.Printf("removed %q from the %s keystore\n", *name, st.Backend())
		return nil
	case "pub":
		if *name != "" {
			ks.keystoreName = *name
		}
		if _, err := parseFlags(fs, rest); err != nil {
			return err
		}
		if *name != "" {
			ks.keystoreName = *name
		}
		key, err := ks.load()
		if err != nil {
			return err
		}
		defer wipe(key)
		pub := key.Public().(ed25519.PublicKey)
		fmt.Printf("key id: %s\npublic key: %s\n", quicklaunch.KeyID(pub), hex.EncodeToString(pub))
		return nil
	}
	return fmt.Errorf("unknown key subcommand %q", sub)
}

func cmdDoctor(args []string) error {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	var ks keySource
	ks.flags(fs)
	url := fs.String("url", "", "ra-core URL (default: RA_URL)")
	asJSON := fs.Bool("json", false, "machine-readable output")
	if _, err := parseFlags(fs, args); err != nil {
		return err
	}
	if *url == "" {
		*url = os.Getenv("RA_URL")
	}
	in := quicklaunch.DoctorInput{URL: *url, KeyFile: ks.keyFile, KeyName: ks.keystoreName, LookPath: exec.LookPath}
	// doctor changes nothing: opening the file keystore creates its directory, so only open a
	// keystore when asked to look at one
	if ks.keystoreName != "" || ks.dir != "" || ks.backend != "auto" {
		st, err := ks.store()
		if err != nil {
			fmt.Fprintf(os.Stderr, "ql: keystore: %v\n", err)
			return errors.New("doctor found a problem")
		}
		in.Keystore = st
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	rep := quicklaunch.Doctor(ctx, in)
	if *asJSON {
		if err := printJSON(rep); err != nil {
			return err
		}
	} else {
		for _, c := range rep.Checks {
			fmt.Printf("%-5s %-24s %s\n", strings.ToUpper(c.Status), c.Name, c.Detail)
		}
	}
	if !rep.OK() {
		return errors.New("doctor found a problem")
	}
	return nil
}

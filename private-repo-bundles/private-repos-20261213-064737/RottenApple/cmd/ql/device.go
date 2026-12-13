package main

import (
	"context"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"rottenapple/devicekey"
	"rottenapple/keystore"
)

// ql device: the registered-Mac key that signs uploads (SPEC §7.5). The private key stays in the keystore
// and is never printed; only the kind, fingerprint and public key are. Register the public key on the Dev
// page (it needs a signed-in session with a fresh 2FA code, never an API key).

const defaultDeviceKeyName = "ql-device"

type deviceSource struct {
	name, backend, dir string
	none               bool
}

func (d *deviceSource) flags(fs *flag.FlagSet) {
	fs.StringVar(&d.name, "device-key", defaultDeviceKeyName, "name of the device key in the keystore")
	fs.StringVar(&d.backend, "keystore", "auto", "keystore backend: auto, file or keychain")
	fs.StringVar(&d.dir, "keystore-dir", "", "directory for the file keystore (default: your config directory)")
}

func (d *deviceSource) store() (keystore.Store, error) { return keystore.Open(d.backend, d.dir) }

// load returns the device key, or nil if none is stored under the name.
func (d *deviceSource) load() (devicekey.Signer, error) {
	if d.none {
		return nil, nil
	}
	st, err := d.store()
	if err != nil {
		return nil, err
	}
	b, err := st.Get(d.name)
	if err != nil {
		if errors.Is(err, keystore.ErrNotFound) {
			return nil, nil
		}
		return nil, fmt.Errorf("keystore %s: %w", st.Backend(), err)
	}
	defer wipe(b)
	k, err := devicekey.DecodeSoftware(b)
	if err != nil {
		return nil, err
	}
	return k, nil
}

func printDevice(k devicekey.Signer) {
	fmt.Printf("device key: %s\nkind: %s\npublic key: %s\n", devicekey.Fingerprint(k.Kind(), k.PublicKey()), k.Kind(), hex.EncodeToString(k.PublicKey()))
}

func cmdDevice(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: ql device init|import|show|remove [--device-key NAME]")
	}
	sub, args := args[0], args[1:]
	fs := flag.NewFlagSet("device "+sub, flag.ContinueOnError)
	var d deviceSource
	d.flags(fs)
	enclave := fs.Bool("secure-enclave", false, "use the Mac's Secure Enclave (NOT BUILT: always refused for now)")
	force := fs.Bool("force", false, "replace an existing device key")
	if _, err := parseFlags(fs, args); err != nil {
		return err
	}
	switch sub {
	case "init", "import":
		if *enclave {
			if _, err := devicekey.NewSecureEnclave(d.name); err != nil {
				return err
			}
		}
		st, err := d.store()
		if err != nil {
			return err
		}
		if !*force {
			if b, err := st.Get(d.name); err == nil {
				wipe(b)
				return fmt.Errorf("a device key named %q already exists (use --force to replace it; the old one must then be removed on the Dev page)", d.name)
			}
		}
		var k devicekey.Software
		if sub == "init" {
			k, err = devicekey.NewSoftware()
		} else {
			raw, rerr := io.ReadAll(io.LimitReader(os.Stdin, 4096))
			if rerr != nil {
				return rerr
			}
			k, err = devicekey.DecodeSoftware(raw)
			wipe(raw)
		}
		if err != nil {
			return err
		}
		enc := devicekey.EncodeSoftware(k)
		defer wipe(enc)
		if err := st.Set(d.name, enc); err != nil {
			return err
		}
		printDevice(k)
		fmt.Printf("stored in the %s keystore as %q. Register it on the Dev page (Devices) with the public key above; then ql upload signs with it.\n", st.Backend(), d.name)
		return nil
	case "show":
		k, err := d.load()
		if err != nil {
			return err
		}
		if k == nil {
			return fmt.Errorf("no device key named %q; run ql device init", d.name)
		}
		printDevice(k)
		return nil
	case "remove":
		st, err := d.store()
		if err != nil {
			return err
		}
		return st.Delete(d.name)
	}
	return fmt.Errorf("unknown device command %q", sub)
}

// cmdTestHours shows a build's recorded test hours and review path (docs/QUICKLAUNCH_API.md).
func cmdTestHours(args []string) error {
	fs := flag.NewFlagSet("test-hours", flag.ContinueOnError)
	url := fs.String("url", "", "ra-core URL")
	asJSON := fs.Bool("json", false, "print JSON")
	pos, err := parseFlags(fs, args)
	if err != nil {
		return err
	}
	id, err := strconv.ParseInt(pos, 10, 64)
	if err != nil || id <= 0 {
		return errors.New("test-hours needs a build id (ql upload prints it)")
	}
	c, err := newClient(*url)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	e, err := c.ReviewEligibility(ctx, id)
	if err != nil {
		return err
	}
	if *asJSON {
		return printJSON(e)
	}
	fmt.Printf("build %d: %.1f of %.0f test hours from %d tester(s), %d session(s)\n", e.Build, e.Hours, e.RequiredHours, e.Accounts, e.Sessions)
	switch {
	case e.Eligible && e.Path == "mega":
		fmt.Printf("ready for review (path: mega — free weekly expedited review, %d-hour decision; %d left this week)\n", e.ExpeditedSLAHours, e.MegaFreeExpediteLeft)
	case e.Eligible:
		fmt.Printf("ready for review (path: %s)\n", e.Path)
	default:
		fmt.Printf("not ready for review yet: keep testing, buy the $%d review (%d-hour decision) or the $%d expedited review (%d-hour decision), or get the Mega license\n",
			e.PaidReviewCents/100, e.SLAHours, e.ExpeditedCents/100, e.ExpeditedSLAHours)
	}
	if e.Mega && e.MegaFreeExpediteLeft == 0 {
		fmt.Println("note: your Mega free weekly expedited review is used up; another review this week is a paid one")
	}
	if len(e.Options) > 0 {
		fmt.Printf("options: %s\n", strings.Join(e.Options, ", "))
	}
	return nil
}

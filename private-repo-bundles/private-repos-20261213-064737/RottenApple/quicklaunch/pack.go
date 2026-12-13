package quicklaunch

import (
	"crypto/ed25519"
	"fmt"
	"time"

	"rottenapple/rarxai"
)

// PackInput describes one packing run.
type PackInput struct {
	Bundle string // the .app directory
	Out    string
	Opts   ManifestOptions
	Key    ed25519.PrivateKey
	Chain  []rarxai.Cert
	Tool   string
	Now    time.Time // zero = now
}

// PackBundle inspects a bundle, builds its manifest and writes a signed .rarxai. It refuses a
// bundle with blocking findings or one that uses services it does not declare.
func PackBundle(in PackInput) (*Report, *rarxai.Built, error) {
	rep, err := Inspect(in.Bundle, InspectOptions{})
	if err != nil {
		return nil, nil, err
	}
	if !rep.OK() {
		return rep, nil, fmt.Errorf("the bundle has %d blocking problem(s)", len(rep.Errors()))
	}
	if in.Opts.Tool == "" {
		in.Opts.Tool = in.Tool
	}
	m, prefix, err := ManifestFor(rep, in.Bundle, in.Opts)
	if err != nil {
		return rep, nil, err
	}
	b, err := rarxai.Pack(rarxai.PackOptions{SrcDir: in.Bundle, Prefix: prefix, Manifest: m, Key: in.Key, Chain: in.Chain, Out: in.Out, Tool: in.Tool, Now: in.Now})
	return rep, b, err
}

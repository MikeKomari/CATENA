// Command catena-verify checks a Catena NDJSON export on your own machine:
// it recomputes every hash from genesis and checks saved checkpoints against
// the result (ADR 0011). It needs no database and no network.
//
//	catena-verify -export events.ndjson [-checkpoint cp.json ...] [-public-key BASE64]
//
// Exit codes: 0 everything passed, 1 something failed, 2 bad usage or input.
package main

import (
	"crypto/ed25519"
	"encoding/base64"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/mikekomari/catena-audit/internal/checkpoint"
	"github.com/mikekomari/catena-audit/internal/offline"
)

type multi []string

func (m *multi) String() string     { return strings.Join(*m, ",") }
func (m *multi) Set(v string) error { *m = append(*m, v); return nil }

// say writes to the terminal; a failed write there has nowhere to be reported.
func say(w io.Writer, format string, a ...any) { _, _ = fmt.Fprintf(w, format, a...) }

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("catena-verify", flag.ContinueOnError)
	fs.SetOutput(stderr)
	exportPath := fs.String("export", "", "NDJSON export from the dashboard (format=ndjson); - reads stdin")
	pubB64 := fs.String("public-key", "", "checkpoint public key, base64 (from the dashboard's Checkpoints page)")
	var cpPaths multi
	fs.Var(&cpPaths, "checkpoint", "checkpoint JSON file (one, an array, or a saved list page); repeatable")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *exportPath == "" {
		say(stderr, "catena-verify: -export is required\n")
		fs.Usage()
		return 2
	}

	var cps []checkpoint.Checkpoint
	for _, p := range cpPaths {
		data, err := os.ReadFile(p) //nolint:gosec // reading the user's own files is the point
		if err != nil {
			say(stderr, "catena-verify: %v\n", err)
			return 2
		}
		list, err := offline.ReadCheckpoints(data)
		if err != nil {
			say(stderr, "catena-verify: %s: not a checkpoint file: %v\n", p, err)
			return 2
		}
		cps = append(cps, list...)
	}
	var pub ed25519.PublicKey
	if len(cps) > 0 {
		if *pubB64 == "" {
			say(stderr, "catena-verify: -public-key is required with -checkpoint\n")
			return 2
		}
		raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(*pubB64))
		if err != nil || len(raw) != ed25519.PublicKeySize {
			say(stderr, "catena-verify: -public-key must be a base64 32-byte Ed25519 key\n")
			return 2
		}
		pub = raw
	}

	in := io.Reader(os.Stdin)
	if *exportPath != "-" {
		f, err := os.Open(*exportPath)
		if err != nil {
			say(stderr, "catena-verify: %v\n", err)
			return 2
		}
		defer func() { _ = f.Close() }()
		in = f
	}
	rep, err := offline.Verify(in, cps, pub)
	if err != nil {
		say(stderr, "catena-verify: %v\n", err)
		return 2
	}

	c := rep.Chain
	if c.OK {
		say(stdout, "chain ok: %d events, environment %s, head seq %d hash %s\n", c.Checked, c.EnvironmentID, c.HeadSeq, c.HeadHash)
	} else {
		say(stdout, "chain BROKEN at seq %d: %s (%d events verified before it)\n", c.BrokenSeq, c.Reason, c.Checked)
	}
	for _, r := range rep.Checkpoints {
		if r.OK {
			say(stdout, "checkpoint seq %d ok\n", r.Seq)
		} else {
			say(stdout, "checkpoint seq %d FAILED: %s\n", r.Seq, r.Reason)
		}
	}
	if !rep.OK() {
		return 1
	}
	if len(cpPaths) == 0 {
		say(stdout, "note: no -checkpoint given, so this only shows the export is self-consistent; "+
			"a rewrite that recomputed every hash would also pass\n")
	}
	return 0
}

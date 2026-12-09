// Command rewrite-chain plays the attacker in `make rewrite-demo`: it reads an
// NDJSON export on stdin, changes the actor of one event and recomputes every
// later hash, then prints the SQL a database superuser would run to make the
// stored chain consistent again. Server-side verify then reports ok; only an
// offline check against a checkpoint kept elsewhere catches it (ADR 0011).
// Demo use only.
package main

import (
	"bufio"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/mikekomari/catena-audit/internal/chain"
)

func main() {
	seq := flag.Int64("seq", 3, "seq of the event to rewrite")
	actor := flag.String("actor", "mallory", "new actor id for that event")
	flag.Parse()
	if err := run(*seq, *actor); err != nil {
		fmt.Fprintln(os.Stderr, "rewrite-chain:", err)
		os.Exit(1)
	}
}

func run(target int64, actor string) error {
	in := bufio.NewScanner(os.Stdin)
	in.Buffer(make([]byte, 1<<20), 1<<20)
	out := bufio.NewWriter(os.Stdout)
	w := func(format string, a ...any) { _, _ = fmt.Fprintf(out, format, a...) }
	var prev []byte
	var env string
	found := false
	w("BEGIN;\nALTER TABLE events DISABLE TRIGGER events_no_update_delete;\n")
	for in.Scan() {
		var e chain.EventJSON
		if err := json.Unmarshal(in.Bytes(), &e); err != nil {
			return fmt.Errorf("line: %w", err)
		}
		if e.Seq < target {
			continue
		}
		st, err := e.Stored()
		if err != nil {
			return err
		}
		if e.Seq == target {
			st.Actor.ID = actor
			prev = st.PrevHash
			found = true
		}
		hash, err := chain.HashRecord(prev, st.Record)
		if err != nil {
			return err
		}
		env = st.EnvironmentID.String()
		w("UPDATE events SET actor_id = %s, prev_hash = '\\x%x', hash = '\\x%x' WHERE environment_id = '%s' AND seq = %d;\n",
			quote(st.Actor.ID), prev, hash, env, st.Seq)
		prev = hash
	}
	if err := in.Err(); err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("seq %d not in the export", target)
	}
	w("ALTER TABLE events ENABLE TRIGGER events_no_update_delete;\n")
	w("UPDATE chain_heads SET head_hash = '\\x%s' WHERE environment_id = '%s';\nCOMMIT;\n", hex.EncodeToString(prev), env)
	return out.Flush()
}

func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

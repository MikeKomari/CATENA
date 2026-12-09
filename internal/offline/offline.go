// Package offline verifies an NDJSON export against saved checkpoints on a
// machine other than the server (ADR 0011). It needs no database and no
// network: only the export file, the checkpoint files and the public key.
package offline

import (
	"bufio"
	"bytes"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/google/uuid"

	"github.com/mikekomari/catena-audit/internal/chain"
	"github.com/mikekomari/catena-audit/internal/checkpoint"
)

// MaxLine is the longest NDJSON line accepted: an event is at most a few KB.
const MaxLine = 1 << 20

// ChainResult is the outcome of recomputing the export's chain.
type ChainResult struct {
	OK            bool
	EnvironmentID uuid.UUID
	Checked       int64
	HeadSeq       int64
	HeadHash      string
	// Set when OK is false.
	BrokenSeq int64
	Reason    string
}

// CheckpointResult is the outcome for one checkpoint.
type CheckpointResult struct {
	Seq    int64
	OK     bool
	Reason string
}

// Report is everything Verify found.
type Report struct {
	Chain       ChainResult
	Checkpoints []CheckpointResult
}

// OK reports whether the chain and every checkpoint passed.
func (r Report) OK() bool {
	if !r.Chain.OK {
		return false
	}
	for _, c := range r.Checkpoints {
		if !c.OK {
			return false
		}
	}
	return true
}

// Verify recomputes every hash in export (NDJSON, oldest first, starting at
// seq 1) and checks each checkpoint: a valid signature by pub, the same
// environment, and the export's hash at that seq equal to the checkpoint's.
// A checkpoint is only checked against events the chain verified.
func Verify(export io.Reader, cps []checkpoint.Checkpoint, pub ed25519.PublicKey) (Report, error) {
	want := map[int64]string{}
	for _, c := range cps {
		want[c.Seq] = ""
	}
	hashes := map[int64]string{} // export hash at each checkpointed seq
	var envID uuid.UUID

	res := ChainResult{}
	prev := chain.Genesis
	var last int64
	sc := bufio.NewScanner(export)
	sc.Buffer(make([]byte, 64<<10), MaxLine)
	line := 0
	for sc.Scan() {
		line++
		raw := bytes.TrimSpace(sc.Bytes())
		if len(raw) == 0 {
			continue
		}
		fail := func(reason string) {
			res.BrokenSeq, res.Reason = last+1, reason
		}
		var ej chain.EventJSON
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&ej); err != nil {
			return Report{}, fmt.Errorf("line %d: not an event: %w", line, err)
		}
		st, err := ej.Stored()
		if err != nil {
			return Report{}, fmt.Errorf("line %d: %w", line, err)
		}
		if last == 0 {
			envID = st.EnvironmentID
		}
		switch {
		case st.EnvironmentID != envID:
			fail("mixed_environments")
		case st.Seq != last+1:
			fail(chain.ReasonGap)
		case !bytes.Equal(st.PrevHash, prev):
			fail(chain.ReasonPrevHashMismatch)
		}
		if res.Reason == "" {
			h, err := chain.HashRecord(prev, st.Record)
			if err != nil || !bytes.Equal(h, st.Hash) {
				fail(chain.ReasonHashMismatch)
			}
		}
		if res.Reason != "" {
			break
		}
		prev, last = st.Hash, st.Seq
		res.Checked++
		if _, ok := want[st.Seq]; ok {
			hashes[st.Seq] = hex.EncodeToString(st.Hash)
		}
	}
	if err := sc.Err(); err != nil {
		return Report{}, fmt.Errorf("read export: %w", err)
	}
	if res.Checked == 0 && res.Reason == "" {
		return Report{}, errors.New("the export has no events")
	}
	res.EnvironmentID, res.HeadSeq, res.HeadHash = envID, last, hex.EncodeToString(prev)
	res.OK = res.Reason == ""

	rep := Report{Chain: res}
	for _, c := range cps {
		rep.Checkpoints = append(rep.Checkpoints, checkOne(c, pub, envID, hashes, last))
	}
	return rep, nil
}

func checkOne(c checkpoint.Checkpoint, pub ed25519.PublicKey, envID uuid.UUID, hashes map[int64]string, verifiedTo int64) CheckpointResult {
	r := CheckpointResult{Seq: c.Seq}
	if err := checkpoint.Check(c, pub); err != nil {
		r.Reason = "bad_signature: " + err.Error()
		return r
	}
	if c.EnvironmentID != envID {
		r.Reason = "other_environment"
		return r
	}
	if c.Seq > verifiedTo {
		r.Reason = "not_in_verified_export"
		return r
	}
	if hashes[c.Seq] != c.HeadHash {
		r.Reason = "hash_mismatch"
		return r
	}
	r.OK = true
	return r
}

// ReadCheckpoints reads one checkpoint, a JSON array of them, or the API's
// list response ({"data": [...]}).
func ReadCheckpoints(data []byte) ([]checkpoint.Checkpoint, error) {
	data = bytes.TrimSpace(data)
	var list []checkpoint.Checkpoint
	switch {
	case len(data) > 0 && data[0] == '[':
		if err := json.Unmarshal(data, &list); err != nil {
			return nil, err
		}
	default:
		var wrapped struct {
			Data []checkpoint.Checkpoint `json:"data"`
		}
		if err := json.Unmarshal(data, &wrapped); err == nil && wrapped.Data != nil {
			return wrapped.Data, nil
		}
		var one checkpoint.Checkpoint
		if err := json.Unmarshal(data, &one); err != nil {
			return nil, err
		}
		list = []checkpoint.Checkpoint{one}
	}
	return list, nil
}

// ReadCheckpointDir reads every *.json checkpoint file under dir, such as a
// clone of the repository checkpoints are published to (ADR 0012). The .git
// folder is skipped.
func ReadCheckpointDir(dir string) ([]checkpoint.Checkpoint, error) {
	var out []checkpoint.Checkpoint
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".json") {
			return nil
		}
		data, err := os.ReadFile(path) //nolint:gosec // reading the user's own files is the point
		if err != nil {
			return err
		}
		list, err := ReadCheckpoints(data)
		if err != nil {
			return fmt.Errorf("%s: not a checkpoint file: %w", path, err)
		}
		out = append(out, list...)
		return nil
	})
	return out, err
}

// PeekEnvironment reads the environment id from the first event of an
// export and returns a reader that still yields the whole export.
func PeekEnvironment(export io.Reader) (uuid.UUID, io.Reader, error) {
	br := bufio.NewReaderSize(export, 64<<10)
	first, err := br.ReadBytes('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return uuid.Nil, nil, fmt.Errorf("read export: %w", err)
	}
	var head struct {
		EnvironmentID uuid.UUID `json:"environment_id"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(first), &head); err != nil {
		return uuid.Nil, nil, fmt.Errorf("line 1: not an event: %w", err)
	}
	return head.EnvironmentID, io.MultiReader(bytes.NewReader(first), br), nil
}

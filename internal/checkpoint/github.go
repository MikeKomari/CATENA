package checkpoint

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// ErrConflict means the destination already holds different content at the
// path: someone else wrote a checkpoint or key there. Nothing is overwritten.
var ErrConflict = errors.New("a different file already exists at the destination")

// Publisher copies checkpoints off the VM (ADR 0012).
type Publisher interface {
	// Target names the destination; it keys checkpoint_publications.
	Target() string
	PublishKey(ctx context.Context, keyID string, pub ed25519.PublicKey) (string, error)
	Publish(ctx context.Context, cp Checkpoint) (string, error)
}

// GitHub commits files to one repository through the contents API.
type GitHub struct {
	APIURL string // https://api.github.com
	Repo   string // owner/name
	Branch string
	Token  string // fine-grained, Contents read and write; never logged
	Client *http.Client
}

// String hides the token from accidental logging.
func (g *GitHub) String() string { return "github:" + g.Repo + "@" + g.Branch }

// Target implements Publisher.
func (g *GitHub) Target() string { return g.String() }

// CheckpointPath is where a checkpoint is stored in the repository.
func CheckpointPath(cp Checkpoint) string {
	return fmt.Sprintf("checkpoints/%s/%012d-%s.json", cp.EnvironmentID, cp.Seq, cp.KeyID)
}

// FileBytes is the exact content written for a checkpoint.
func FileBytes(cp Checkpoint) ([]byte, error) {
	b, err := json.MarshalIndent(cp, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

// PublishKey implements Publisher.
func (g *GitHub) PublishKey(ctx context.Context, keyID string, pub ed25519.PublicKey) (string, error) {
	body := []byte(base64.StdEncoding.EncodeToString(pub) + "\n")
	return g.put(ctx, "keys/"+keyID+".pub", body, "Catena public key "+keyID)
}

// Publish implements Publisher.
func (g *GitHub) Publish(ctx context.Context, cp Checkpoint) (string, error) {
	body, err := FileBytes(cp)
	if err != nil {
		return "", err
	}
	return g.put(ctx, CheckpointPath(cp), body,
		fmt.Sprintf("Catena checkpoint %s seq %d", cp.EnvironmentID, cp.Seq))
}

func (g *GitHub) client() *http.Client {
	if g.Client != nil {
		return g.Client
	}
	return &http.Client{Timeout: 15 * time.Second}
}

func (g *GitHub) contentsURL(path string) string {
	return strings.TrimRight(g.APIURL, "/") + "/repos/" + g.Repo + "/contents/" + path
}

func (g *GitHub) request(ctx context.Context, method, target string, body any) (*http.Response, error) {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, target, rd)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+g.Token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "catena-audit")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return g.client().Do(req)
}

// put creates path with content. A file that already exists with the same
// bytes counts as published; different bytes return ErrConflict.
func (g *GitHub) put(ctx context.Context, path string, content []byte, message string) (string, error) {
	location := g.String() + ":" + path
	resp, err := g.request(ctx, http.MethodPut, g.contentsURL(path), map[string]string{
		"message": message, "branch": g.Branch,
		"content": base64.StdEncoding.EncodeToString(content),
	})
	if err != nil {
		return "", fmt.Errorf("github put %s: %w", path, err)
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	_ = resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusCreated, http.StatusOK:
		return location, nil
	case http.StatusUnprocessableEntity, http.StatusConflict:
		// GitHub answers 422 when the file exists and no sha was given.
		same, err := g.sameContent(ctx, path, content)
		if err != nil {
			return "", err
		}
		if !same {
			return "", fmt.Errorf("%s: %w", path, ErrConflict)
		}
		return location, nil
	default:
		return "", fmt.Errorf("github put %s: HTTP %d", path, resp.StatusCode)
	}
}

func (g *GitHub) sameContent(ctx context.Context, path string, want []byte) (bool, error) {
	resp, err := g.request(ctx, http.MethodGet, g.contentsURL(path)+"?ref="+url.QueryEscape(g.Branch), nil)
	if err != nil {
		return false, fmt.Errorf("github get %s: %w", path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return false, fmt.Errorf("github get %s: HTTP %d", path, resp.StatusCode)
	}
	var file struct {
		Content  string `json:"content"`
		Encoding string `json:"encoding"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&file); err != nil {
		return false, fmt.Errorf("github get %s: %w", path, err)
	}
	if file.Encoding != "base64" {
		return false, fmt.Errorf("github get %s: unexpected encoding %q", path, file.Encoding)
	}
	got, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(file.Content, "\n", ""))
	if err != nil {
		return false, fmt.Errorf("github get %s: %w", path, err)
	}
	return bytes.Equal(got, want), nil
}

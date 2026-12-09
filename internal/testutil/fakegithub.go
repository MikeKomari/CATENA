package testutil

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// FakeGitHub is an in-memory stand-in for the GitHub contents API: PUT
// creates a file (422 if it exists and no sha is given), GET returns it
// base64 encoded with line breaks, as GitHub does.
type FakeGitHub struct {
	*httptest.Server
	mu    sync.Mutex
	Files map[string][]byte // "owner/name@branch:path" -> content
	Puts  int
	Fail  int // status to answer every request with; 0 = behave
	Token string
	Authz []string // Authorization headers seen
}

// NewFakeGitHub starts a fake that expects the given token.
func NewFakeGitHub(t *testing.T, token string) *FakeGitHub {
	t.Helper()
	f := &FakeGitHub{Files: map[string][]byte{}, Token: token}
	f.Server = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.Close)
	return f
}

// File returns a stored file's content.
func (f *FakeGitHub) File(repo, branch, path string) ([]byte, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	b, ok := f.Files[repo+"@"+branch+":"+path]
	return b, ok
}

// Count returns the number of stored files.
func (f *FakeGitHub) Count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.Files)
}

// SetFail makes every request answer with status (0 restores normal behaviour).
func (f *FakeGitHub) SetFail(status int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Fail = status
}

func (f *FakeGitHub) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Authz = append(f.Authz, r.Header.Get("Authorization"))
	if f.Fail != 0 {
		w.WriteHeader(f.Fail)
		return
	}
	if r.Header.Get("Authorization") != "Bearer "+f.Token {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	rest, ok := strings.CutPrefix(r.URL.Path, "/repos/")
	parts := strings.SplitN(rest, "/contents/", 2)
	if !ok || len(parts) != 2 {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	repo, path := parts[0], parts[1]
	switch r.Method {
	case http.MethodPut:
		var body struct{ Message, Content, Branch, Sha string }
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Message == "" || body.Branch == "" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		content, err := base64.StdEncoding.DecodeString(body.Content)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		key := repo + "@" + body.Branch + ":" + path
		f.Puts++
		if _, exists := f.Files[key]; exists && body.Sha == "" {
			w.WriteHeader(http.StatusUnprocessableEntity)
			_, _ = w.Write([]byte(`{"message":"Invalid request.\n\n\"sha\" wasn't supplied."}`))
			return
		}
		f.Files[key] = content
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{}`))
	case http.MethodGet:
		content, exists := f.Files[repo+"@"+r.URL.Query().Get("ref")+":"+path]
		if !exists {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		enc := base64.StdEncoding.EncodeToString(content)
		var lines []string
		for len(enc) > 60 {
			lines, enc = append(lines, enc[:60]), enc[60:]
		}
		lines = append(lines, enc)
		_ = json.NewEncoder(w).Encode(map[string]string{"encoding": "base64", "content": strings.Join(lines, "\n") + "\n"})
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

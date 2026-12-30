package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
)

func call(t *testing.T, h func(context.Context, mcp.CallToolRequest) (*mcp.CallToolResult, error), args map[string]any) (string, bool) {
	t.Helper()
	var req mcp.CallToolRequest
	req.Params.Arguments = args
	res, err := h(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	return res.Content[0].(mcp.TextContent).Text, res.IsError
}

func TestGuard(t *testing.T) {
	h := handler("127.0.0.1:0", "secret")
	for _, tc := range []struct {
		name, auth, origin string
		want               int
	}{
		{"no token", "", "", http.StatusUnauthorized},
		{"wrong token", "Bearer nope", "", http.StatusUnauthorized},
		{"good token", "Bearer secret", "", http.StatusOK},
		{"browser", "Bearer secret", "https://evil.example", http.StatusForbidden},
	} {
		r := httptest.NewRequest("GET", "/healthz", nil)
		if tc.auth != "" {
			r.Header.Set("Authorization", tc.auth)
		}
		if tc.origin != "" {
			r.Header.Set("Origin", tc.origin)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.want {
			t.Errorf("%s: got %d want %d", tc.name, w.Code, tc.want)
		}
	}
}

func TestBash(t *testing.T) {
	if out, bad := call(t, runBash, map[string]any{"cmd": "echo hi"}); bad || out != "hi\n" {
		t.Errorf("echo: %q %v", out, bad)
	}
	if _, bad := call(t, runBash, map[string]any{"cmd": "exit 3"}); !bad {
		t.Error("non-zero exit not flagged")
	}
	start := time.Now()
	if _, bad := call(t, runBash, map[string]any{"cmd": "sleep 30 & wait", "timeout": 0.5}); !bad {
		t.Error("timeout not flagged")
	}
	if time.Since(start) > 10*time.Second {
		t.Error("timeout did not kill the process group")
	}
	out, _ := call(t, runBash, map[string]any{"cmd": "echo FIRST; head -c 500000 /dev/zero | tr '\\0' x; echo LAST"})
	if len(out) > maxOutput+100 || !strings.HasPrefix(out, "FIRST") || !strings.HasSuffix(out, "LAST\n") {
		t.Errorf("truncation wrong: len %d", len(out))
	}
}

func TestFiles(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sub", "f")
	if out, bad := call(t, writeFile, map[string]any{"path": path, "content": "abcdef"}); bad {
		t.Fatal(out)
	}
	if err := os.Chmod(path, 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	call(t, writeFile, map[string]any{"path": link, "content": "ghijkl"})
	info, _ := os.Stat(path)
	if info.Mode().Perm() != 0o700 {
		t.Errorf("mode not kept: %v", info.Mode())
	}
	if li, _ := os.Lstat(link); li.Mode()&os.ModeSymlink == 0 {
		t.Error("symlink was replaced")
	}
	out, _ := call(t, readFile, map[string]any{"path": path, "offset": 1, "limit": 2})
	if !strings.HasPrefix(out, "hi\n[truncated: continue with offset=3]") {
		t.Errorf("paged read: %q", out)
	}
	if _, bad := call(t, readFile, map[string]any{"path": dir}); !bad {
		t.Error("directory read not rejected")
	}
}

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

const (
	defaultTimeout = 120 * time.Second
	maxTimeout     = time.Hour
	maxOutput      = 100 << 10
	maxRead        = 256 << 10
)

// capped keeps the first and last halves of a stream so long output keeps both
// the command's opening lines and its final error.
type capped struct {
	head, tail []byte
	dropped    int
}

func (c *capped) Write(p []byte) (int, error) {
	n := len(p)
	const half = maxOutput / 2
	if room := half - len(c.head); room > 0 {
		k := min(room, len(p))
		c.head = append(c.head, p[:k]...)
		p = p[k:]
	}
	c.tail = append(c.tail, p...)
	if over := len(c.tail) - half; over > 0 {
		c.dropped += over
		c.tail = append(c.tail[:0], c.tail[over:]...)
	}
	return n, nil
}

func (c *capped) String() string {
	if c.dropped == 0 {
		return string(c.head) + string(c.tail)
	}
	return fmt.Sprintf("%s\n[... %d bytes truncated ...]\n%s", c.head, c.dropped, c.tail)
}

func runBash(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	script, err := req.RequireString("cmd")
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	timeout := defaultTimeout
	if secs := req.GetFloat("timeout", 0); secs > 0 {
		timeout = min(time.Duration(secs*float64(time.Second)), maxTimeout)
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	out := &capped{}
	cmd := exec.CommandContext(ctx, "bash", "-c", script)
	cmd.Dir = req.GetString("cwd", "")
	cmd.Stdout, cmd.Stderr = out, out
	// Kill the whole process group, not just bash.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	// A backgrounded child can hold the pipes open after bash exits.
	cmd.WaitDelay = 2 * time.Second

	log.Printf("bash: %.200q", script)
	err = cmd.Run()
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return mcp.NewToolResultError(fmt.Sprintf("error: timed out after %s\n%s", timeout, out)), nil
	case err != nil && !errors.Is(err, exec.ErrWaitDelay):
		return mcp.NewToolResultError(fmt.Sprintf("error: %v\n%s", err, out)), nil
	}
	return mcp.NewToolResultText(out.String()), nil
}

func readFile(_ context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	path, err := req.RequireString("path")
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	offset := int64(req.GetInt("offset", 0))
	limit := int64(req.GetInt("limit", maxRead))
	if offset < 0 || limit <= 0 {
		return mcp.NewToolResultError("offset must be >= 0 and limit > 0"), nil
	}
	limit = min(limit, maxRead)

	info, err := os.Stat(path)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	// Reading a FIFO would block forever.
	if !info.Mode().IsRegular() {
		return mcp.NewToolResultError(path + " is not a regular file"), nil
	}
	f, err := os.Open(path)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	defer f.Close()
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	if int64(len(data)) > limit {
		return mcp.NewToolResultText(fmt.Sprintf("%s\n[truncated: continue with offset=%d]", data[:limit], offset+limit)), nil
	}
	return mcp.NewToolResultText(string(data)), nil
}

// atomicWrite replaces path in one rename, keeping the existing file's mode and
// writing through symlinks.
func atomicWrite(path string, content []byte) error {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = resolved
	}
	mode := fs.FileMode(0o644)
	info, err := os.Stat(path)
	if err == nil {
		if !info.Mode().IsRegular() {
			return fmt.Errorf("%s is not a regular file", path)
		}
		mode = info.Mode().Perm()
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".mcp-agent-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	if _, err := tmp.Write(content); err != nil {
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		return err
	}
	if info != nil {
		if st, ok := info.Sys().(*syscall.Stat_t); ok {
			_ = tmp.Chown(int(st.Uid), int(st.Gid))
		}
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func writeFile(_ context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	path, err := req.RequireString("path")
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	content, err := req.RequireString("content")
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	log.Printf("write_file: %q (%d bytes)", path, len(content))
	if err := atomicWrite(path, []byte(content)); err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	return mcp.NewToolResultText("ok"), nil
}

func addTools(s *server.MCPServer) {
	s.AddTool(mcp.NewTool("bash",
		mcp.WithDescription("Run a shell command on this host. Output over 100 KiB is truncated in the middle."),
		mcp.WithString("cmd", mcp.Required(), mcp.Description("Shell command to execute")),
		mcp.WithString("cwd", mcp.Description("Working directory")),
		mcp.WithNumber("timeout", mcp.Description("Seconds before the command is killed (default 120, max 3600)")),
	), runBash)

	s.AddTool(mcp.NewTool("read_file",
		mcp.WithDescription("Read a file on this host, up to 256 KiB per call"),
		mcp.WithString("path", mcp.Required(), mcp.Description("Absolute file path")),
		mcp.WithNumber("offset", mcp.Description("Byte offset to start at")),
		mcp.WithNumber("limit", mcp.Description("Maximum bytes to return")),
	), readFile)

	s.AddTool(mcp.NewTool("write_file",
		mcp.WithDescription("Atomically write a file on this host, creating parent directories and keeping an existing file's mode"),
		mcp.WithString("path", mcp.Required(), mcp.Description("Absolute file path")),
		mcp.WithString("content", mcp.Required(), mcp.Description("File content")),
	), writeFile)
}

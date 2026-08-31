package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/exec"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:3100", "listen address")
	flag.Parse()

	hostname, _ := os.Hostname()

	s := server.NewMCPServer(
		fmt.Sprintf("agent@%s", hostname),
		"1.0.0",
		server.WithToolCapabilities(false),
	)

	s.AddTool(mcp.NewTool("bash",
		mcp.WithDescription("Run a shell command on this host"),
		mcp.WithString("cmd", mcp.Required(), mcp.Description("Shell command to execute")),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		cmd, err := req.RequireString("cmd")
		if err != nil {
			return mcp.NewToolResultErrorFromErr("bad arguments", err), nil // note: nil for the 2nd return
		}
		out, err := exec.CommandContext(ctx, "bash", "-c", cmd).CombinedOutput()
		if err != nil {
			return mcp.NewToolResultText(fmt.Sprintf("error: %v\n%s", err, out)), nil
		}
		return mcp.NewToolResultText(string(out)), nil
	})

	s.AddTool(mcp.NewTool("read_file",
		mcp.WithDescription("Read a file on this host"),
		mcp.WithString("path", mcp.Required(), mcp.Description("Absolute file path")),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		path, err := req.RequireString("path")
		if err != nil {
			return mcp.NewToolResultErrorFromErr("bad arguments", err), nil // note: nil for the 2nd return
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return mcp.NewToolResultText(fmt.Sprintf("error: %v", err)), nil
		}
		return mcp.NewToolResultText(string(data)), nil
	})

	s.AddTool(mcp.NewTool("write_file",
		mcp.WithDescription("Write a file on this host"),
		mcp.WithString("path", mcp.Required(), mcp.Description("Absolute file path")),
		mcp.WithString("content", mcp.Required(), mcp.Description("File content")),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		path, err := req.RequireString("path")
		if err != nil {
			return mcp.NewToolResultErrorFromErr("bad arguments", err), nil // note: nil for the 2nd return
		}
		content, err := req.RequireString("content")
		if err != nil {
			return mcp.NewToolResultErrorFromErr("bad arguments", err), nil // note: nil for the 2nd return
		}
		if err := os.WriteFile(path, []byte(content), 0644); err != nil {
			return mcp.NewToolResultText(fmt.Sprintf("error: %v", err)), nil
		}
		return mcp.NewToolResultText("ok"), nil
	})

	httpServer := server.NewSSEServer(s, server.WithBaseURL(fmt.Sprintf("http://%s", *addr)))
	if err := httpServer.Start(*addr); err != nil {
		fmt.Fprintf(os.Stderr, "server error: %v\n", err)
		os.Exit(1)
	}
}

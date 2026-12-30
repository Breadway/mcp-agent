package main

import (
	"context"
	"crypto/subtle"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/mark3labs/mcp-go/server"
)

const version = "2.0.0"

func newMCPServer() *server.MCPServer {
	hostname, _ := os.Hostname()
	s := server.NewMCPServer("agent@"+hostname, version,
		server.WithToolCapabilities(false),
		server.WithRecovery(),
	)
	addTools(s)
	return s
}

// guard rejects browser requests, and requires the bearer token when one is set.
// MCP clients never send Origin, so refusing it blocks cross-site and DNS
// rebinding attacks from web pages on machines that can reach this port.
func guard(token string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Origin") != "" {
			http.Error(w, "browser requests are not allowed", http.StatusForbidden)
			return
		}
		if token != "" {
			got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
			if !ok || subtle.ConstantTimeCompare([]byte(got), []byte(token)) != 1 {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// handler serves Streamable HTTP on /mcp and keeps legacy SSE for older clients.
func handler(addr, token string) http.Handler {
	s := newMCPServer()
	sse := server.NewSSEServer(s, server.WithBaseURL("http://"+addr))

	mux := http.NewServeMux()
	mux.Handle("/mcp", server.NewStreamableHTTPServer(s, server.WithStateLess(true)))
	mux.Handle("/sse", sse.SSEHandler())
	mux.Handle("/message", sse.MessageHandler())
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintln(w, "ok")
	})
	return guard(token, mux)
}

func main() {
	addr := flag.String("addr", "127.0.0.1:3100", "listen address")
	tokenFile := flag.String("token-file", "", "file holding the bearer token (or set MCP_AGENT_TOKEN)")
	flag.Parse()

	token := os.Getenv("MCP_AGENT_TOKEN")
	if *tokenFile != "" {
		b, err := os.ReadFile(*tokenFile)
		if err != nil {
			log.Fatalf("read token file: %v", err)
		}
		if token = strings.TrimSpace(string(b)); token == "" {
			log.Fatalf("token file %s is empty", *tokenFile)
		}
	}
	// Commands run by the bash tool must not inherit the token.
	os.Unsetenv("MCP_AGENT_TOKEN")
	if token == "" {
		log.Print("warning: no token set, anyone who can reach this port can run commands")
	}

	srv := &http.Server{Addr: *addr, Handler: handler(*addr, token), ReadHeaderTimeout: 10 * time.Second}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := srv.Shutdown(sctx); err != nil {
			srv.Close()
		}
	}()

	log.Printf("mcp-agent %s listening on %s (/mcp, /sse)", version, *addr)
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}

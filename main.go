package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/Adsryen/tplink-switch-mcp/internal/mcpserver"
)

var version = "0.1.0-dev"

func main() {
	log.SetFlags(0)
	log.SetOutput(os.Stderr)

	var httpAddr string
	showVersion := flag.Bool("version", false, "print version and exit")
	flag.StringVar(&httpAddr, "http", "", "serve Streamable HTTP MCP at this address (e.g. 127.0.0.1:8766); default is stdio")
	flag.Parse()

	if *showVersion {
		fmt.Println(version)
		return
	}

	cfg, err := mcpserver.ConfigFromEnv()
	if err != nil {
		log.Fatalf("tplink-switch-mcp: %v", err)
	}
	srv, err := mcpserver.New(cfg, version)
	if err != nil {
		log.Fatalf("tplink-switch-mcp: %v", err)
	}
	log.Printf("tplink-switch-mcp %s: switch=%s:%d writes=%v", version, cfg.Host, cfg.Port, cfg.AllowWrite)

	if httpAddr == "" {
		if err := srv.ServeStdio(); err != nil {
			log.Fatalf("tplink-switch-mcp: stdio: %v", err)
		}
		return
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	log.Printf("tplink-switch-mcp: MCP endpoint http://%s/mcp", httpAddr)
	if err := srv.ServeHTTP(ctx, httpAddr); err != nil {
		log.Fatalf("tplink-switch-mcp: http: %v", err)
	}
}

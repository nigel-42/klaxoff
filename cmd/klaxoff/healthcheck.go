package main

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"time"

	"github.com/nigel-42/klaxoff/internal/config"
)

const healthcheckTimeout = 2 * time.Second

func runHealthcheck(args []string, lookupEnv func(string) (string, bool), environ []string, stderr io.Writer) int {
	cfg, _, err := config.LoadEnviron(args, lookupEnv, environ)
	if err != nil {
		fmt.Fprintf(stderr, "klaxoff: %v\n", err)
		return 1
	}
	if !cfg.APIEnabled() {
		fmt.Fprintf(stderr, "klaxoff: admin API is disabled (api_listen is empty)\n")
		return 1
	}

	addr, err := healthDialAddr(cfg.APIListen)
	if err != nil {
		fmt.Fprintf(stderr, "klaxoff: %v\n", err)
		return 1
	}

	client := &http.Client{Timeout: healthcheckTimeout}
	resp, err := client.Get("http://" + addr + "/core/health")
	if err != nil {
		fmt.Fprintf(stderr, "klaxoff: healthcheck GET http://%s/core/health: %v\n", addr, err)
		return 1
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		fmt.Fprintf(stderr, "klaxoff: healthcheck GET http://%s/core/health: status %d\n", addr, resp.StatusCode)
		return 1
	}
	return 0
}

// healthDialAddr rewrites wildcard listen hosts to loopback so a local probe
// can reach an API bound on 0.0.0.0, ::, or an empty host such as :8082.
func healthDialAddr(listen string) (string, error) {
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return "", fmt.Errorf("invalid api_listen %q: %w", listen, err)
	}
	switch host {
	case "", "0.0.0.0":
		host = "127.0.0.1"
	case "::":
		host = "::1"
	}
	return net.JoinHostPort(host, port), nil
}

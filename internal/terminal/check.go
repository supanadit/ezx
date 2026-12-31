package terminal

import (
	"context"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/supanadit/ezx/domain"
)

// ProbeChecker runs a single readiness/health check. Satisfied by the OS
// probe adapter in app/main.go.
type ProbeChecker interface {
	Check(ctx context.Context, probe domain.Probe) (bool, error)
}

// CheckHandler wires the `ezx check` subcommands for shell-less container
// HEALTHCHECK probes (HTTP and TCP).
type CheckHandler struct {
	checker ProbeChecker
}

// NewCheckHandler registers the `check` subcommand tree on rootCmd.
func NewCheckHandler(rootCmd *cobra.Command, checker ProbeChecker) {
	h := &CheckHandler{checker: checker}
	cmd := &cobra.Command{
		Use:   "check",
		Short: "Run a one-shot health probe (for shell-less container HEALTHCHECK)",
	}
	cmd.AddCommand(h.httpCmd(), h.tcpCmd())
	rootCmd.AddCommand(cmd)
}

func (h *CheckHandler) httpCmd() *cobra.Command {
	var (
		method       string
		expectStatus int
		expectBody   string
		timeout      time.Duration
	)
	cmd := &cobra.Command{
		Use:          "http <url-or-path>",
		Short:        "Check an HTTP endpoint (leading '/' resolves against EZX_HEALTH_ADDR)",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			target := resolveHTTPTarget(args[0], os.Getenv("EZX_HEALTH_ADDR"))
			ok, err := h.checker.Check(cmd.Context(), domain.Probe{
				Type: domain.ProbeTypeHTTP,
				HTTP: domain.HTTPProbe{
					URL:          target,
					Method:       method,
					ExpectStatus: expectStatus,
					ExpectBody:   expectBody,
				},
				Timeout:     timeout,
				MaxAttempts: 1,
			})
			if err != nil {
				return err
			}
			if !ok {
				return fmt.Errorf("http check failed for %s", target)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&method, "method", "GET", "HTTP request method")
	cmd.Flags().IntVar(&expectStatus, "expect-status", 0, "Required HTTP status code (0 = any 2xx)")
	cmd.Flags().StringVar(&expectBody, "expect-body", "", "Substring required in response body")
	cmd.Flags().DurationVar(&timeout, "timeout", 5*time.Second, "Request timeout")
	return cmd
}

func (h *CheckHandler) tcpCmd() *cobra.Command {
	var timeout time.Duration
	cmd := &cobra.Command{
		Use:          "tcp <host:port>",
		Short:        "Check a TCP endpoint",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			host, portStr, err := net.SplitHostPort(args[0])
			if err != nil {
				return fmt.Errorf("invalid tcp target %q: %w", args[0], err)
			}
			port, err := strconv.Atoi(portStr)
			if err != nil || port <= 0 || port > 65535 {
				return fmt.Errorf("invalid tcp port %q", portStr)
			}
			ok, err := h.checker.Check(cmd.Context(), domain.Probe{
				Type:        domain.ProbeTypeTCP,
				TCP:         domain.TCPProbe{Host: host, Port: port},
				Timeout:     timeout,
				MaxAttempts: 1,
			})
			if err != nil {
				return err
			}
			if !ok {
				return fmt.Errorf("tcp check failed for %s", args[0])
			}
			return nil
		},
	}
	cmd.Flags().DurationVar(&timeout, "timeout", 5*time.Second, "Dial timeout")
	return cmd
}

// resolveHTTPTarget expands a leading '/' path against healthAddr (defaulting
// to 127.0.0.1:8080 when unset, and normalizing ":port" or "0.0.0.0:port" to
// loopback so in-container HEALTHCHECK always reaches the local server).
func resolveHTTPTarget(raw, healthAddr string) string {
	if !strings.HasPrefix(raw, "/") {
		return raw
	}
	addr := strings.TrimSpace(healthAddr)
	if addr == "" {
		addr = "127.0.0.1:8080"
	} else if strings.HasPrefix(addr, ":") {
		addr = "127.0.0.1" + addr
	} else if host, port, err := net.SplitHostPort(addr); err == nil && (host == "" || host == "0.0.0.0" || host == "::") {
		addr = net.JoinHostPort("127.0.0.1", port)
	}
	return "http://" + addr + raw
}

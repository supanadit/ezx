// Package net performs HTTP requests and downloads for the application. It
// wraps the httpclient library so callers depend on one use case.
package net

import (
	"context"
	"time"

	"github.com/supanadit/ezx/pkg/httpclient"
)

// Service performs outbound HTTP work. Context cancellation interrupts
// in-flight requests.
type Service struct {
	ctx context.Context
}

// NewService returns a Service whose requests are bound to ctx.
func NewService(ctx context.Context) *Service { return &Service{ctx: ctx} }

// Request performs a single HTTP request and returns the response.
func (s *Service) Request(opts httpclient.HTTPOptions) (*httpclient.HTTPResult, error) {
	if opts.Timeout <= 0 {
		opts.Timeout = 30 * time.Second
	}
	return httpclient.HTTPRequest(s.ctx, opts)
}

// Download fetches url into dest, streaming to disk.
func (s *Service) Download(url, dest string, opts httpclient.DownloadOptions) (int64, string, error) {
	return httpclient.Download(s.ctx, url, dest, opts)
}

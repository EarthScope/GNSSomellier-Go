// Package app assembles the layers into a ready-to-use client.
//
// This is the one place that knows how spec loading, catalog resolution,
// workspace registration, transport pooling, planning, discovery and fetching
// fit together — the equivalent of GNSSClient.from_defaults, kept small enough
// to read in one sitting.
package app

import (
	"context"
	"fmt"
	"time"

	"github.com/EarthScope/gnssommelier/internal/bundle"
	"github.com/EarthScope/gnssommelier/internal/catalog"
	"github.com/EarthScope/gnssommelier/internal/discover"
	"github.com/EarthScope/gnssommelier/internal/fetch"
	"github.com/EarthScope/gnssommelier/internal/plan"
	"github.com/EarthScope/gnssommelier/internal/transport"
	"github.com/EarthScope/gnssommelier/internal/workspace"
)

// Config configures a Client.
type Config struct {
	// BaseDir is the workspace root. Empty means search-only: no downloads and
	// no local-first resolution.
	BaseDir string
	// Alias names the workspace root. Defaults to "local".
	Alias string
	// PerHost caps concurrent operations per server. Keep to 2-4 for CDDIS,
	// which throttles anonymous FTPS; 6-8 is fine for COD, WUM and GFZ.
	PerHost int
	// Total caps concurrent operations across all servers.
	Total int
	// Timeout bounds a single listing or transfer.
	Timeout time.Duration
	// CacheTTL is how long a directory listing stays fresh.
	CacheTTL time.Duration
	// Retries is the number of extra attempts after a retryable failure.
	Retries int
	// SpecDir overrides spec discovery.
	SpecDir string
}

// Client is a configured GNSS product client.
type Client struct {
	Catalog   *catalog.Catalog
	Workspace *workspace.Workspace
	Planner   *plan.Planner
	Finder    *discover.Finder
	Fetcher   *fetch.Fetcher
	Pool      *transport.Pool

	specs *bundle.Specs
}

// New builds a Client from the bundled specifications.
func New(cfg Config) (*Client, error) {
	var (
		specs *bundle.Specs
		err   error
	)
	if cfg.SpecDir != "" {
		var paths bundle.Paths
		paths, err = bundle.FindIn(cfg.SpecDir)
		if err != nil {
			return nil, err
		}
		specs, err = bundle.LoadFrom(paths)
	} else {
		specs, err = bundle.Load()
	}
	if err != nil {
		return nil, err
	}

	cat, err := catalog.Build(specs.Options())
	if err != nil {
		return nil, err
	}

	ws := workspace.New()
	if cfg.BaseDir != "" {
		alias := cfg.Alias
		if alias == "" {
			alias = "local"
		}
		if err := ws.Register(alias, cfg.BaseDir, specs.Local, cat); err != nil {
			return nil, err
		}
	}

	pool := transport.NewPool(transport.Options{
		PerHost:  cfg.PerHost,
		Total:    cfg.Total,
		Timeout:  cfg.Timeout,
		CacheTTL: cfg.CacheTTL,
		Retries:  cfg.Retries,
	})

	p := plan.New(cat)
	if len(ws.Aliases()) > 0 {
		p = p.WithLocals(ws)
	}

	return &Client{
		Catalog:   cat,
		Workspace: ws,
		Planner:   p,
		Finder:    discover.New(p, pool),
		Fetcher:   fetch.New(pool, ws),
		Pool:      pool,
		specs:     specs,
	}, nil
}

// SpecDir reports where the specifications were loaded from.
func (c *Client) SpecDir() string { return c.specs.Paths.Root }

// Close releases pooled connections.
func (c *Client) Close() error { return c.Pool.Close() }

// Search runs one query.
func (c *Client) Search(ctx context.Context, q discover.Query) (discover.Report, error) {
	return c.Finder.Search(ctx, q)
}

// SearchRange runs the same query for every date from start to end inclusive,
// stepping by step, and merges the reports.
//
// Dates are searched concurrently. The transport pool bounds the resulting
// network concurrency, so a wide range does not translate into a burst of
// connections per center — the Python implementation nests a date-level thread
// pool inside a directory-level one with no shared budget.
func (c *Client) SearchRange(ctx context.Context, q discover.Query, start, end time.Time, step time.Duration) (discover.Report, error) {
	if end.Before(start) {
		return discover.Report{}, fmt.Errorf("end %s is before start %s",
			end.Format(time.DateOnly), start.Format(time.DateOnly))
	}
	if step <= 0 {
		step = 24 * time.Hour
	}

	var dates []time.Time
	for d := start; !d.After(end); d = d.Add(step) {
		dates = append(dates, d)
	}

	type slot struct {
		rep discover.Report
		err error
	}
	slots := make([]slot, len(dates))

	sem := make(chan struct{}, 8)
	done := make(chan int, len(dates))
	for i, d := range dates {
		go func(i int, d time.Time) {
			sem <- struct{}{}
			defer func() { <-sem }()
			dq := q
			dq.Date = d
			slots[i].rep, slots[i].err = c.Finder.Search(ctx, dq)
			done <- i
		}(i, d)
	}
	for range dates {
		<-done
	}

	var out discover.Report
	for i, s := range slots {
		if s.err != nil {
			// One unreachable day must not discard the rest of the range;
			// record it as a failure and carry on.
			out.Failures = append(out.Failures, discover.Failure{
				Dir: dates[i].Format(time.DateOnly), Err: s.err,
			})
			continue
		}
		out.Results = append(out.Results, s.rep.Results...)
		out.Failures = append(out.Failures, s.rep.Failures...)
		out.Listed += s.rep.Listed
	}
	discover.Rank(out.Results, q.Prefer)
	return out, nil
}

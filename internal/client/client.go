// Package client assembles the layers into a ready-to-use client.
//
// This is the one place that knows how spec loading, catalog resolution,
// workspace registration, transport pooling, planning, discovery and fetching
// fit together — the equivalent of GNSSClient.from_defaults, kept small enough
// to read in one sitting.
package client

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/EarthScope/GNSSomellier-Go/internal/bundle"
	"github.com/EarthScope/GNSSomellier-Go/internal/catalog"
	"github.com/EarthScope/GNSSomellier-Go/internal/discover"
	"github.com/EarthScope/GNSSomellier-Go/internal/fetch"
	"github.com/EarthScope/GNSSomellier-Go/internal/health"
	"github.com/EarthScope/GNSSomellier-Go/internal/plan"
	"github.com/EarthScope/GNSSomellier-Go/internal/transport"
	"github.com/EarthScope/GNSSomellier-Go/internal/workspace"
	"golang.org/x/sync/errgroup"
)

// Config configures a Client.
type Config struct {
	// BaseDir is the workspace root. Empty means search-only: no downloads and
	// no local-first resolution.
	BaseDir string
	// Alias names the workspace root. Defaults to "local".
	Alias string
	// Transport configures connection limits, timeouts and retries. Its zero
	// value selects the defaults documented on transport.Options.
	Transport transport.Options
	// StagingBytes caps the total size of downloads staged at once; zero
	// selects fetch.DefaultStagingBytes. Size it below the task's ephemeral
	// storage.
	StagingBytes int64
	// SpecDir overrides spec discovery.
	SpecDir string
	// HealthFile is where unreachable hosts are remembered between runs.
	// Empty keeps them in memory for this run only.
	HealthFile string
	// HedgeDelay is how long a mirror may go unanswered before the next is
	// started alongside it. Zero selects discover.DefaultHedgeDelay; negative
	// never hedges.
	HedgeDelay time.Duration
}

// Client is a configured GNSS product client.
type Client struct {
	Catalog   *catalog.Catalog
	Workspace *workspace.Workspace
	Planner   *plan.Planner
	Finder    *discover.Finder
	Fetcher   *fetch.Fetcher
	Pool      *transport.Pool

	specs  *bundle.Specs
	health *health.Store
}

// New builds a Client from the bundled specifications.
func New(cfg Config) (*Client, error) {
	var (
		specs *bundle.Specs
		err   error
	)
	if cfg.SpecDir != "" {
		specs, err = bundle.LoadDir(cfg.SpecDir)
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

	pool := transport.NewPool(cfg.Transport)
	store := health.Open(cfg.HealthFile)

	p := plan.New(cat)
	if len(ws.Aliases()) > 0 {
		p = p.WithLocals(ws)
	}

	return &Client{
		Catalog:   cat,
		Workspace: ws,
		Planner:   p,
		Finder:    discover.New(p, discover.PoolLister(pool), discover.Options{HedgeDelay: cfg.HedgeDelay, Health: store}),
		Fetcher:   fetch.New(pool, ws, cfg.StagingBytes),
		Pool:      pool,
		specs:     specs,
		health:    store,
	}, nil
}

// References reports whether any variant of product has field in its filename
// template. The resolver uses it to skip a preference cascade over a field the
// product does not have, which would repeat the same search once per value.
func (c *Client) References(product, field string) bool {
	for _, v := range c.Catalog.Variants(product) {
		if slices.Contains(v.Filename.Fields(), field) {
			return true
		}
	}
	return false
}

// SpecDir reports where the specifications were loaded from.
func (c *Client) SpecDir() string { return c.specs.Root }

// Close releases pooled connections and saves the host health record. A save
// failure is returned but the record is advisory, so callers may only log it.
func (c *Client) Close() error { return errors.Join(c.Pool.Close(), c.health.Save()) }

// Search runs one query.
func (c *Client) Search(ctx context.Context, q discover.Query) (discover.Report, error) {
	return c.Finder.Search(ctx, q)
}

// SearchRange runs the same query for every date from start to end inclusive,
// stepping by step, and merges the reports.
//
// At most eight dates are searched at once. That bounds goroutines and memory;
// network politeness is the transport's per-host limit, however many dates are
// in flight. Cancellation stops launching further dates, and in-flight searches
// end through their context.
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

	reps := make([]discover.Report, len(dates))
	errs := make([]error, len(dates))
	var g errgroup.Group
	g.SetLimit(8)
	for i, d := range dates {
		if ctx.Err() != nil {
			break
		}
		g.Go(func() error {
			dq := q
			dq.Date = d
			reps[i], errs[i] = c.Finder.Search(ctx, dq)
			return nil
		})
	}
	_ = g.Wait()
	if ctx.Err() != nil {
		return discover.Report{}, context.Cause(ctx)
	}

	var out discover.Report
	for i := range dates {
		if errs[i] != nil {
			// One failed day must not discard the rest of the range.
			out.Failures = append(out.Failures, discover.Failure{
				Dir: dates[i].Format(time.DateOnly), Err: errs[i],
			})
			continue
		}
		out.Results = append(out.Results, reps[i].Results...)
		out.Failures = append(out.Failures, reps[i].Failures...)
		out.Listed += reps[i].Listed
	}
	discover.Rank(out.Results, q.Prefer)
	return out, nil
}

// Package resolve makes a fetch set complete for a range of dates, and is the
// unit of work the scheduled job runs.
//
// The concurrency structure, outermost first:
//
//	Run         walks the range in blocks, one block at a time, on the claim
//	            context. Stopping claiming (shutdown, run deadline) stops here.
//	block       claimed with a lease; dates inside it run concurrently on the
//	            work context, beside a heartbeat goroutine that renews the
//	            lease and cancels the block with ErrLeaseLost if it is taken.
//	date        manifest fast path; otherwise every dependency concurrently.
//	dependency  workspace first, then the preference cascade, then fetch.
//
// Goroutines return their results into indexed slices and nothing is shared
// between them except through those slices and the leaf services (transport,
// fetch), which own their own limits. No limit here counts network operations:
// per-host slots do that in the transport, and staging bytes in fetch.
//
// Blocks are aligned to the GPS week, so block identity is the same whatever
// range a task was asked for, and identical tasks started over overlapping
// ranges divide the work between them through the leases rather than through
// any assignment of shard numbers.
package resolve

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"slices"
	"time"

	"github.com/EarthScope/GNSSomellier-Go/internal/discover"
	"github.com/EarthScope/GNSSomellier-Go/internal/fetch"
	"github.com/EarthScope/GNSSomellier-Go/internal/lease"
	"github.com/EarthScope/GNSSomellier-Go/internal/manifest"
	"github.com/EarthScope/GNSSomellier-Go/internal/plan"
	"golang.org/x/sync/errgroup"
)

// ErrLeaseLost is the cause of a block cancelled because its lease was
// re-granted to another task.
var ErrLeaseLost = errors.New("lease lost to another task")

// Searcher finds candidate files. Implemented by discover.Finder.
type Searcher interface {
	Search(ctx context.Context, q discover.Query) (discover.Report, error)
}

// Fetcher brings a file into the workspace. Implemented by fetch.Fetcher.
type Fetcher interface {
	One(ctx context.Context, r discover.Result, sink string) fetch.Outcome
}

// Manifests records completed dates. Implemented by manifest.Dir.
type Manifests interface {
	Load(set string, date time.Time) (*manifest.Manifest, error)
	Save(set string, date time.Time, m *manifest.Manifest) error
}

// Config wires a Resolver.
type Config struct {
	Set       *Set
	Sink      string // workspace alias downloads land in
	Search    Searcher
	Fetch     Fetcher
	Leases    lease.Store
	Manifests Manifests

	// References reports whether a product's filename contains a field. The
	// cascade only walks a preference whose field the product actually has;
	// otherwise every step would repeat the same search. Nil means "always".
	References func(product, field string) bool

	// DryRun finds every dependency and reports where it would come from, but
	// downloads nothing and records no manifest. It still takes block leases,
	// so concurrent dry runs divide a range the same way real runs do.
	DryRun bool

	// Owner identifies this task in leases.
	Owner string
	// DatesInFlight bounds dates resolved concurrently within a block.
	// Default 4.
	DatesInFlight int
	// BlockDays is the block length. Default 7, aligned to the GPS week.
	BlockDays int
	// LeaseTTL is how long a block lease lasts without renewal; the heartbeat
	// renews at a third of it. Default 30 minutes.
	LeaseTTL time.Duration

	Log *slog.Logger
	// startBlock picks the first block to attempt; random by default, so
	// identical tasks over the same range start apart.
	startBlock func(n int) int
}

// Resolver runs fetch sets over date ranges.
type Resolver struct{ cfg Config }

// New validates cfg and returns a Resolver.
func New(cfg Config) (*Resolver, error) {
	switch {
	case cfg.Set == nil:
		return nil, errors.New("resolve: no fetch set")
	case cfg.Search == nil, cfg.Fetch == nil:
		return nil, errors.New("resolve: search and fetch are required")
	case cfg.Leases == nil, cfg.Manifests == nil:
		return nil, errors.New("resolve: lease and manifest stores are required")
	case cfg.Sink == "":
		return nil, errors.New("resolve: no sink workspace")
	}
	if cfg.DatesInFlight <= 0 {
		cfg.DatesInFlight = 4
	}
	if cfg.BlockDays <= 0 {
		cfg.BlockDays = 7
	}
	if cfg.LeaseTTL <= 0 {
		cfg.LeaseTTL = 30 * time.Minute
	}
	if cfg.Log == nil {
		cfg.Log = slog.New(slog.DiscardHandler)
	}
	if cfg.References == nil {
		cfg.References = func(string, string) bool { return true }
	}
	if cfg.startBlock == nil {
		cfg.startBlock = func(n int) int { return rand.IntN(n) }
	}
	return &Resolver{cfg: cfg}, nil
}

// Run resolves every date from start to end inclusive.
//
// claim governs starting new blocks; work governs blocks already started.
// Cancelling claim (shutdown, run deadline) lets in-flight blocks finish while
// starting no more; cancelling work stops everything. The report accounts for
// every requested date.
func (r *Resolver) Run(claim, work context.Context, start, end time.Time) Report {
	dates := days(start, end)
	blocks := blocksOf(dates, r.cfg.BlockDays)
	results := make(map[time.Time]DateResult, len(dates))
	var rep Report

	first := 0
	if len(blocks) > 1 {
		first = r.cfg.startBlock(len(blocks))
	}
	for i := range blocks {
		b := blocks[(first+i)%len(blocks)]
		if claim.Err() != nil {
			rep.Stopped = context.Cause(claim)
			break
		}
		out, err := r.runBlock(claim, work, b)
		switch {
		case errors.Is(err, lease.ErrHeld):
			rep.BlocksHeld++
		case err != nil:
			rep.Errors = append(rep.Errors, err)
		default:
			rep.BlocksClaimed++
		}
		for _, d := range out {
			results[d.Date] = d
		}
	}

	for _, d := range dates {
		res, ok := results[d]
		if !ok {
			res = DateResult{Date: d, Status: NotStarted, Err: rep.Stopped}
		}
		rep.Dates = append(rep.Dates, res)
	}
	return rep
}

// block is a run of consecutive dates sharing one lease.
type block struct {
	id    int
	dates []time.Time
}

func (r *Resolver) leaseKey(b block) string {
	return fmt.Sprintf("%s/block-%dd-%06d", r.cfg.Set.Name, r.cfg.BlockDays, b.id)
}

// runBlock claims a block and resolves its dates. It returns one result per
// date; the error reports why the block was not worked.
func (r *Resolver) runBlock(claim, work context.Context, b block) ([]DateResult, error) {
	key := r.leaseKey(b)
	l, err := r.cfg.Leases.Acquire(claim, key, r.cfg.Owner, r.cfg.LeaseTTL)
	if err != nil {
		status := Failed
		switch {
		case errors.Is(err, lease.ErrHeld):
			status = Held
		case claim.Err() != nil:
			status, err = NotStarted, context.Cause(claim)
		}
		out := make([]DateResult, len(b.dates))
		for i, d := range b.dates {
			out[i] = DateResult{Date: d, Status: status, Err: err}
		}
		return out, err
	}
	log := r.cfg.Log.With("block", key)
	log.Debug("claimed block", "dates", len(b.dates))

	blockCtx, cancelBlock := context.WithCancelCause(work)
	defer cancelBlock(nil)

	hbCtx, stopHeartbeat := context.WithCancel(blockCtx)
	hbDone := make(chan struct{})
	go func() {
		defer close(hbDone)
		r.heartbeat(hbCtx, l, cancelBlock, log)
	}()

	out := make([]DateResult, len(b.dates))
	var g errgroup.Group
	g.SetLimit(r.cfg.DatesInFlight)
	for i, d := range b.dates {
		g.Go(func() error {
			out[i] = r.runDate(blockCtx, d)
			return nil
		})
	}
	_ = g.Wait()
	stopHeartbeat()
	<-hbDone

	// Release even when work was cancelled, so another task can take the
	// unfinished dates now rather than after the TTL. Cleanup runs on a
	// context that survives that cancellation, with its own short deadline.
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(blockCtx), 10*time.Second)
	defer cancel()
	if err := l.Release(cleanup); err != nil {
		log.Warn("lease release failed", "err", err)
	}
	return out, nil
}

// heartbeat renews the block's lease until ctx ends. If the lease is lost, or
// cannot be renewed before it lapses, the block is cancelled with ErrLeaseLost
// so that no manifest is written for dates another task now owns.
func (r *Resolver) heartbeat(ctx context.Context, l lease.Lease, cancel context.CancelCauseFunc, log *slog.Logger) {
	t := time.NewTicker(max(r.cfg.LeaseTTL/3, time.Millisecond))
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		err := l.Renew(ctx)
		switch {
		case err == nil:
		case errors.Is(err, lease.ErrLost):
			log.Warn("lease lost; abandoning block", "err", err)
			cancel(fmt.Errorf("%w: %w", ErrLeaseLost, err))
			return
		case time.Now().After(l.Expires()):
			log.Warn("lease lapsed after failed renewals", "err", err)
			cancel(fmt.Errorf("%w: lapsed: %w", ErrLeaseLost, err))
			return
		default:
			log.Warn("lease renewal failed; will retry", "err", err)
		}
	}
}

// runDate makes one date complete.
func (r *Resolver) runDate(ctx context.Context, date time.Time) DateResult {
	set := r.cfg.Set
	log := r.cfg.Log.With("date", date.Format(time.DateOnly))

	if m, err := r.cfg.Manifests.Load(set.Name, date); err != nil {
		log.Warn("unreadable manifest; re-resolving", "err", err)
	} else if m != nil {
		if ok, why := m.Valid(set.Digest); ok {
			return DateResult{Date: date, Status: AlreadyComplete}
		} else {
			log.Info("manifest no longer valid; re-resolving", "reason", why)
		}
	}

	deps := set.Spec.Deps
	items := make([]ItemResult, len(deps))
	var g errgroup.Group
	for i := range deps {
		g.Go(func() error {
			items[i] = r.resolveDep(ctx, i, date)
			return nil
		})
	}
	_ = g.Wait()

	res := DateResult{Date: date, Items: items}
	if ctx.Err() != nil {
		res.Status, res.Err = Cancelled, context.Cause(ctx)
		return res
	}
	res.Status = summarize(items)
	if res.Status != Complete {
		return res
	}
	if r.cfg.DryRun {
		res.Status = Resolved
		return res
	}

	// Last check before recording: a block whose lease was lost must not
	// record dates another task now owns.
	if ctx.Err() != nil {
		res.Status, res.Err = Cancelled, context.Cause(ctx)
		return res
	}
	m := &manifest.Manifest{Set: set.Name, SetDigest: set.Digest, Date: date.Format(time.DateOnly)}
	for _, it := range items {
		if it.Path == "" {
			continue // optional and absent
		}
		m.Items = append(m.Items, manifest.Item{
			Product: it.Product, Path: it.Path, Size: it.Size,
			Source: it.URI, Values: it.Values,
		})
	}
	if err := r.cfg.Manifests.Save(set.Name, date, m); err != nil {
		res.Status, res.Err = Failed, fmt.Errorf("save manifest: %w", err)
	}
	return res
}

// summarize derives a date's status from its required items. A failure to
// fetch outranks unreachability, which outranks plain absence: each is a more
// actionable explanation than the next.
func summarize(items []ItemResult) Status {
	worst := Complete
	rank := map[Status]int{Complete: 0, Missing: 1, Unreachable: 2, Failed: 3}
	for _, it := range items {
		if !it.Required {
			continue
		}
		var s Status
		switch it.Status {
		case ItemMissing:
			s = Missing
		case ItemUnreachable:
			s = Unreachable
		case ItemFailed:
			s = Failed
		default:
			continue
		}
		if rank[s] > rank[worst] {
			worst = s
		}
	}
	return worst
}

// resolveDep finds and fetches one dependency for one date.
func (r *Resolver) resolveDep(ctx context.Context, idx int, date time.Time) ItemResult {
	dep := r.cfg.Set.Spec.Deps[idx]
	product := string(dep.Product)
	item := ItemResult{Product: product, Required: dep.IsRequired()}

	base := discover.Query{
		Request: plan.Request{Product: product, Date: date, Where: constraints(dep.Constraints)},
		Prefer:  preferences(r.cfg.Set.Spec.Preferences),
	}

	// Workspace first: no remote call for anything already stored.
	local := base
	local.SkipRemote = true
	if rep, err := r.cfg.Search.Search(ctx, local); err == nil {
		for _, res := range rep.Results {
			if res.Local {
				item.Status, item.Source = ItemLocal, "workspace"
				item.Path, item.URI, item.Values = res.URI(), res.URI(), res.Values
				item.Size = res.Size
				return item
			}
		}
	}

	var unreachable int
	var lastErr error
	for _, q := range r.cascade(product, base) {
		q.SkipLocal = true
		rep, err := r.cfg.Search.Search(ctx, q)
		if err != nil {
			if ctx.Err() != nil {
				item.Status, item.Err = ItemFailed, context.Cause(ctx)
				return item
			}
			lastErr = err
			continue
		}
		unreachable += len(rep.Failures)
		if len(rep.Results) == 0 {
			continue
		}
		res := rep.Results[0]
		if r.cfg.DryRun {
			item.Status, item.Source = ItemRemote, "remote"
			item.URI, item.Values, item.Size = res.URI(), res.Values, res.Size
			return item
		}
		out := r.cfg.Fetch.One(ctx, res, r.cfg.Sink)
		item.Source, item.URI, item.Values = "remote", res.URI(), res.Values
		if !out.OK() {
			item.Status, item.Err = ItemFailed, out.Err
			return item
		}
		item.Status, item.Path, item.Bytes = ItemFetched, out.Path, out.Bytes
		item.Size = statSize(out.Path, res.Size)
		return item
	}

	switch {
	case lastErr != nil:
		item.Status, item.Err = ItemFailed, lastErr
	case unreachable > 0:
		item.Status = ItemUnreachable
	default:
		item.Status = ItemMissing
	}
	return item
}

// cascade returns the searches to try in order, stopping at the first that
// finds anything.
//
// Only the first preference cascades, because it is the one that decides which
// servers are contacted: AAA=COD searches only centers serving CODE products.
// Later preferences (TTT) choose among files in directories already listed and
// just rank. Preferences rank rather than exclude, so the cascade ends with the
// unrestricted search for products outside the preference list.
func (r *Resolver) cascade(product string, base discover.Query) []discover.Query {
	if len(base.Prefer) == 0 || !r.cfg.References(product, base.Prefer[0].Field) {
		return []discover.Query{base}
	}
	first, rest := base.Prefer[0], base.Prefer[1:]
	allowed := base.Where[first.Field]

	var out []discover.Query
	for _, v := range first.Order {
		if len(allowed) > 0 && !slices.Contains(allowed, v) {
			continue
		}
		q := base
		q.Where = cloneWhere(base.Where)
		q.Where[first.Field] = []string{v}
		q.Prefer = rest
		out = append(out, q)
	}
	return append(out, base)
}

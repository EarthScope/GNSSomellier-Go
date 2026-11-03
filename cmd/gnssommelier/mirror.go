package main

import (
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/EarthScope/GNSSomellier-Go/internal/app"
	"github.com/EarthScope/GNSSomellier-Go/internal/flight"
	"github.com/EarthScope/GNSSomellier-Go/internal/lease"
	"github.com/EarthScope/GNSSomellier-Go/internal/manifest"
	"github.com/EarthScope/GNSSomellier-Go/internal/resolve"
)

// Exit codes for mirror, most severe first. A scheduler alarms on any non-zero.
const (
	exitOK          = 0
	exitMissing     = 1 // required products not published yet; every source answered
	exitUnreachable = 2 // sources or transfers failed; may succeed on retry
	exitConfig      = 3 // configuration, lease or storage error
	exitIncomplete  = 4 // run deadline reached with dates left unattempted
)

func cmdMirror(args []string) error {
	fs := flag.NewFlagSet("mirror", flag.ExitOnError)
	var (
		common        commonFlags
		setPath       = fs.String("set", "", "fetch set YAML (required)")
		date          = fs.String("date", "", "single UTC date, YYYY-MM-DD")
		start         = fs.String("start", "", "first UTC date of a range")
		end           = fs.String("end", "", "last UTC date of a range, inclusive")
		lag           = fs.Int("lag", -1, "resolve the date N days before today (UTC); for schedules")
		alias         = fs.String("sink", "local", "workspace alias to mirror into")
		maxRuntime    = fs.Duration("max-runtime", 0, "stop claiming new dates after this long (0: no limit)")
		grace         = fs.Duration("grace", 90*time.Second, "time in-flight dates get to finish after shutdown or the run deadline")
		datesInFlight = fs.Int("dates-in-flight", 4, "dates resolved concurrently within a block")
		leaseTTL      = fs.Duration("lease-ttl", 30*time.Minute, "block lease lifetime without renewal")
		stagingBytes  = fs.Int64("staging-bytes", 0, "max bytes of downloads staged at once (0: 2 GiB)")
		verbose       = fs.Bool("v", false, "debug logging")
		dryRun        = fs.Bool("dry-run", false, "find every product and report its source; download nothing")
		asJSON        = fs.Bool("json", false, "write the full per-date report as JSON instead of a table")
	)
	common.bind(fs)
	fs.Usage = func() {
		fmt.Fprintf(fs.Output(),
			"usage: gnssommelier mirror -set FILE -base-dir DIR (-lag N | -date D | -start A -end B) [flags]\n\n"+
				"Keeps a fetch set complete for each date: finds every product, downloads what\n"+
				"is missing, and records a manifest so a repeat run does nothing. Identical\n"+
				"tasks over the same range share it out through leases.\n\n"+
				"examples:\n"+
				"  gnssommelier mirror -set igs-rapid.yaml -base-dir /data/gnss -lag 1\n"+
				"  gnssommelier mirror -set igs-final.yaml -base-dir /data/gnss -start 2024-01-01 -end 2024-12-31\n\nflags:\n")
		fs.PrintDefaults()
	}
	fs.Parse(args)

	// A batch run revisits the same yearly and weekly directories for many
	// dates; keep listings for the whole run unless told otherwise.
	cacheSet := false
	fs.Visit(func(f *flag.Flag) { cacheSet = cacheSet || f.Name == "cache-ttl" })
	if !cacheSet {
		common.tr.CacheTTL = flight.Forever
	}

	fail := func(err error) error { return &exitError{code: exitConfig, err: err} }
	if *setPath == "" {
		fs.Usage()
		return fail(errors.New("-set is required"))
	}
	if common.baseDir == "" {
		return fail(errors.New("-base-dir is required"))
	}
	first, last, err := dateRange(*date, *start, *end, *lag)
	if err != nil {
		return fail(err)
	}

	logLevel := slog.LevelInfo
	if *verbose {
		logLevel = slog.LevelDebug
	}
	log := slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: logLevel}))

	set, err := resolve.LoadSet(*setPath)
	if err != nil {
		return fail(err)
	}
	cfg := common.config()
	cfg.Alias = *alias
	cfg.StagingBytes = *stagingBytes
	client, err := app.New(cfg)
	if err != nil {
		return fail(err)
	}
	defer closeClient(client, log)

	root, ok := client.Workspace.Root(*alias)
	if !ok {
		return fail(fmt.Errorf("no workspace %q", *alias))
	}
	if strings.Contains(root.Base, "://") {
		return fail(fmt.Errorf("%s: leases and manifests need a local or mounted directory; object-store state is not implemented", root.Base))
	}
	leases, err := lease.NewDir(filepath.Join(root.Base, "leases"))
	if err != nil {
		return fail(err)
	}

	r, err := resolve.New(resolve.Config{
		Set:           set,
		Sink:          *alias,
		Search:        client.Finder,
		Fetch:         client.Fetcher,
		Leases:        leases,
		Manifests:     manifest.NewDir(root.Base),
		References:    client.References,
		Owner:         owner(),
		DatesInFlight: *datesInFlight,
		DryRun:        *dryRun,
		LeaseTTL:      *leaseTTL,
		Log:           log,
	})
	if err != nil {
		return fail(err)
	}

	lc, release := withSignals(*maxRuntime, *grace)
	defer release()

	began := time.Now()
	log.Info("mirror started", "set", set.Name, "start", first.Format(time.DateOnly),
		"end", last.Format(time.DateOnly), "base", root.Base)
	rep := r.Run(lc.Claim, lc.Work, first, last)

	if *asJSON {
		if err := writeJSON(os.Stdout, mirrorJSON(rep)); err != nil {
			return fail(err)
		}
	} else {
		printMirror(rep)
	}
	logSummary(log, rep, client, time.Since(began))
	return mirrorExit(rep)
}

// dateRange turns the mutually exclusive date flags into [first, last].
func dateRange(date, start, end string, lag int) (time.Time, time.Time, error) {
	given := 0
	for _, set := range []bool{date != "", start != "" || end != "", lag >= 0} {
		if set {
			given++
		}
	}
	if given != 1 {
		return time.Time{}, time.Time{}, errors.New("give exactly one of -lag, -date, or -start with -end")
	}
	switch {
	case lag >= 0:
		d := time.Now().UTC().AddDate(0, 0, -lag)
		d = time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, time.UTC)
		return d, d, nil
	case date != "":
		d, err := parseDate(date)
		return d, d, err
	}
	if start == "" || end == "" {
		return time.Time{}, time.Time{}, errors.New("-start and -end go together")
	}
	a, err := parseDate(start)
	if err != nil {
		return time.Time{}, time.Time{}, err
	}
	b, err := parseDate(end)
	if err != nil {
		return time.Time{}, time.Time{}, err
	}
	if b.Before(a) {
		return time.Time{}, time.Time{}, fmt.Errorf("-end %s is before -start %s", end, start)
	}
	return a, b, nil
}

// owner identifies this task in leases: host, process, and a random suffix so
// two tasks on one host never collide.
func owner() string {
	host, _ := os.Hostname()
	return fmt.Sprintf("%s-%d-%04x", host, os.Getpid(), rand.IntN(1<<16))
}

// mirrorExit maps a report to the most severe applicable exit code.
//
// Dates held by another task, or cancelled because another task took over their
// lease, are that task's to finish and are not failures here. Neither is a clean
// shutdown: the dates it left are picked up by the next run.
func mirrorExit(rep resolve.Report) error {
	switch {
	case len(rep.Errors) > 0:
		return &exitError{code: exitConfig, err: errors.Join(rep.Errors...)}
	case rep.Count(resolve.Unreachable)+rep.Count(resolve.Failed) > 0:
		return &exitError{code: exitUnreachable, err: fmt.Errorf("%d date(s) unreachable, %d failed",
			rep.Count(resolve.Unreachable), rep.Count(resolve.Failed))}
	case rep.Count(resolve.Missing) > 0:
		return &exitError{code: exitMissing, err: fmt.Errorf("%d date(s) missing required products",
			rep.Count(resolve.Missing))}
	case errors.Is(rep.Stopped, app.ErrRunDeadline):
		left := rep.Count(resolve.NotStarted) + rep.Count(resolve.Cancelled)
		if left > 0 {
			return &exitError{code: exitIncomplete, err: fmt.Errorf("run deadline reached with %d date(s) left", left)}
		}
	}
	return nil
}

// mirrorJSON is the machine-readable report: every date, and for each
// dependency where it came from.
func mirrorJSON(rep resolve.Report) any {
	type item struct {
		Product string `json:"product"`
		Status  string `json:"status"`
		Source  string `json:"source,omitempty"`
		URI     string `json:"uri,omitempty"`
		Path    string `json:"path,omitempty"`
		Size    int64  `json:"size,omitempty"`
		Bytes   int64  `json:"bytes,omitempty"`
		Err     string `json:"error,omitempty"`
	}
	type date struct {
		Date   string `json:"date"`
		Status string `json:"status"`
		Err    string `json:"error,omitempty"`
		Items  []item `json:"items"`
	}
	errText := func(err error) string {
		if err == nil {
			return ""
		}
		return err.Error()
	}
	out := struct {
		Dates   []date `json:"dates"`
		Stopped string `json:"stopped,omitempty"`
	}{Stopped: errText(rep.Stopped), Dates: []date{}}
	for _, d := range rep.Dates {
		jd := date{Date: d.Date.Format(time.DateOnly), Status: string(d.Status), Err: errText(d.Err), Items: []item{}}
		for _, it := range d.Items {
			jd.Items = append(jd.Items, item{
				Product: it.Product, Status: string(it.Status), Source: it.Source,
				URI: it.URI, Path: it.Path, Size: it.Size, Bytes: it.Bytes, Err: errText(it.Err),
			})
		}
		out.Dates = append(out.Dates, jd)
	}
	return out
}

func printMirror(rep resolve.Report) {
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "DATE\tSTATUS\tDETAIL")
	for _, d := range rep.Dates {
		fmt.Fprintf(w, "%s\t%s\t%s\n", d.Date.Format(time.DateOnly), d.Status, dateDetail(d))
	}
	w.Flush()
}

func dateDetail(d resolve.DateResult) string {
	var parts []string
	for _, it := range d.Items {
		switch it.Status {
		case resolve.ItemMissing, resolve.ItemUnreachable, resolve.ItemFailed:
			s := it.Product + " " + string(it.Status)
			if it.Err != nil {
				s += ": " + it.Err.Error()
			}
			parts = append(parts, s)
		}
	}
	if len(parts) == 0 && d.Err != nil {
		return d.Err.Error()
	}
	return strings.Join(parts, "; ")
}

// logSummary emits one structured record per run: what happened to every date,
// what was transferred, and how each host behaved. It is the line to alarm and
// chart on.
func logSummary(log *slog.Logger, rep resolve.Report, client *app.Client, elapsed time.Duration) {
	statuses := []resolve.Status{
		resolve.Complete, resolve.AlreadyComplete, resolve.Resolved, resolve.Missing, resolve.Unreachable,
		resolve.Failed, resolve.Held, resolve.Cancelled, resolve.NotStarted,
	}
	counts := make([]any, 0, 2*len(statuses))
	for _, s := range statuses {
		counts = append(counts, string(s), rep.Count(s))
	}

	var hosts []any
	for _, h := range client.Pool.Stats() {
		if h.Dials == 0 && h.DialFailures == 0 && h.Reuses == 0 {
			continue
		}
		hosts = append(hosts, slog.Group(h.Addr,
			"dials", h.Dials, "dial_failures", h.DialFailures, "reuses", h.Reuses,
			"listings", h.Listings,
			"retries", h.Retries, "stalls", h.Stalls, "aborts", h.Aborts,
			"checkout_wait_ms", h.CheckoutWait.Milliseconds(), "bytes", h.Bytes,
			"circuit_open", h.CircuitOpen))
	}

	attrs := []any{
		"elapsed_s", elapsed.Seconds(),
		"dates", len(rep.Dates),
		slog.Group("status", counts...),
		"blocks_claimed", rep.BlocksClaimed,
		"blocks_held", rep.BlocksHeld,
		"bytes", rep.Bytes(),
	}
	if rep.Stopped != nil {
		attrs = append(attrs, "stopped", rep.Stopped.Error())
	}
	if len(hosts) > 0 {
		attrs = append(attrs, slog.Group("hosts", hosts...))
	}
	log.Info("mirror finished", attrs...)
}

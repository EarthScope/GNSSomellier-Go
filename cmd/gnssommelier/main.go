// Command gnssommelier searches for, inspects and downloads IGS analysis
// center products.
//
// It is the Go counterpart of the typer-based gpm-cli. Subcommands are wired
// with the standard library flag package rather than a CLI framework: the
// surface is small, and a single static binary with no third-party CLI
// dependency starts in ~5 ms against the Python entry point's ~1 s import.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/EarthScope/GNSSomellier-Go/internal/app"
	"github.com/EarthScope/GNSSomellier-Go/internal/discover"
	"github.com/EarthScope/GNSSomellier-Go/internal/plan"
	"github.com/EarthScope/GNSSomellier-Go/internal/transport"
)

const usage = `gnssommelier — IGS product discovery and download

usage: gnssommelier <command> [flags]

commands:
  search     find products across analysis centers
  download   find products and fetch them into a workspace
  mirror     keep a fetch set complete for a date or range (the scheduled job)
  centers    list configured analysis centers
  products   list known product types
  classify   parse a product filename into its metadata
  catalog    show resolved catalog statistics

run "gnssommelier <command> -h" for command flags
`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}

	cmd := os.Args[1]
	args := os.Args[2:]

	// Interactive commands stop on the first Ctrl-C (zero grace); staging means
	// a cancelled transfer leaves nothing behind. mirror builds its own
	// lifecycle with a grace period.
	interactive := func(run func(context.Context, []string) error) error {
		lc, release := withSignals(0, 0)
		defer release()
		return run(lc.Work, args)
	}

	var err error
	switch cmd {
	case "search":
		err = interactive(cmdSearch)
	case "download":
		err = interactive(cmdDownload)
	case "mirror":
		err = cmdMirror(args)
	case "centers":
		err = cmdCenters(args)
	case "products":
		err = cmdProducts(args)
	case "classify":
		err = cmdClassify(args)
	case "catalog":
		err = cmdCatalog(args)
	case "-h", "--help", "help":
		fmt.Print(usage)
		return
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n%s", cmd, usage)
		os.Exit(2)
	}

	if err != nil {
		var ee *exitError
		switch {
		case errors.As(err, &ee):
			fmt.Fprintf(os.Stderr, "error: %v\n", ee.err)
			os.Exit(ee.code)
		case errors.Is(err, app.ErrShutdown), errors.Is(err, context.Canceled):
			fmt.Fprintln(os.Stderr, "cancelled")
			os.Exit(130)
		}
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

// ---------------------------------------------------------------------------
// Shared flags
// ---------------------------------------------------------------------------

type commonFlags struct {
	baseDir string
	specDir string
	tr      transport.Options

	hedgeDelay time.Duration
	healthFile string
}

func (c *commonFlags) bind(fs *flag.FlagSet) {
	fs.StringVar(&c.baseDir, "base-dir", os.Getenv("GNSSOMMELIER_BASE_DIR"),
		"workspace root; enables local-first search and downloads")
	fs.StringVar(&c.specDir, "spec-dir", "", "override specification directory")
	fs.IntVar(&c.tr.MaxConns, "per-host", 4,
		"max connections per server (2-4 for CDDIS; 6-8 tolerated by COD, WUM, GFZ)")
	fs.DurationVar(&c.tr.DialTimeout, "dial-timeout", 20*time.Second, "connect, TLS and login timeout")
	fs.DurationVar(&c.tr.MetaTimeout, "meta-timeout", 30*time.Second, "timeout for one listing or stat")
	fs.DurationVar(&c.tr.StallTimeout, "stall-timeout", 60*time.Second,
		"abandon a download after this long with no data (no total download limit)")
	fs.DurationVar(&c.tr.CacheTTL, "cache-ttl", 5*time.Minute,
		"directory listing cache lifetime; -1ns keeps listings for the whole run")
	fs.DurationVar(&c.hedgeDelay, "hedge-delay", discover.DefaultHedgeDelay,
		"start the next mirror if one has not answered after this long (negative: never)")
	fs.StringVar(&c.healthFile, "health-file", defaultHealthFile(),
		"remember unreachable servers between runs here (empty: don't)")
}

// defaultHealthFile is hosts.json in the user cache directory, or "" (no
// persistence) when the platform has none.
func defaultHealthFile() string {
	dir, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "gnssommelier", "hosts.json")
}

func (c *commonFlags) config() app.Config {
	return app.Config{
		BaseDir: c.baseDir, SpecDir: c.specDir, Transport: c.tr,
		HedgeDelay: c.hedgeDelay, HealthFile: c.healthFile,
	}
}

// parseArgs parses flags while accepting positional arguments in any position.
//
// The standard flag package stops at the first non-flag token, so
// "search ORBIT -date 2025-01-15" would leave the flags unparsed. The Python
// CLI takes the product first, so leading positionals are lifted out before
// parsing and recombined afterwards.
func parseArgs(fs *flag.FlagSet, args []string) []string {
	lead := 0
	for lead < len(args) && !strings.HasPrefix(args[lead], "-") {
		lead++
	}
	positional := append([]string{}, args[:lead]...)
	fs.Parse(args[lead:])
	return append(positional, fs.Args()...)
}

// repeatable collects a flag given more than once.
type repeatable []string

func (r *repeatable) String() string { return strings.Join(*r, ",") }
func (r *repeatable) Set(v string) error {
	*r = append(*r, v)
	return nil
}

// parseKV reads KEY=VALUE pairs, allowing a comma-separated value list so that
// -where TTT=FIN,RAP means "either".
func parseKV(pairs []string) (map[string][]string, error) {
	if len(pairs) == 0 {
		return nil, nil
	}
	out := map[string][]string{}
	for _, p := range pairs {
		k, v, ok := strings.Cut(p, "=")
		if !ok || k == "" {
			return nil, fmt.Errorf("expected KEY=VALUE, got %q", p)
		}
		for _, one := range strings.Split(v, ",") {
			if one = strings.TrimSpace(one); one != "" {
				out[strings.TrimSpace(k)] = append(out[strings.TrimSpace(k)], one)
			}
		}
	}
	return out, nil
}

// parsePrefer reads FIELD=V1,V2,... into an ordered preference cascade.
func parsePrefer(pairs []string) ([]discover.Preference, error) {
	var out []discover.Preference
	for _, p := range pairs {
		k, v, ok := strings.Cut(p, "=")
		if !ok || k == "" {
			return nil, fmt.Errorf("expected FIELD=V1,V2, got %q", p)
		}
		var order []string
		for _, one := range strings.Split(v, ",") {
			if one = strings.TrimSpace(one); one != "" {
				order = append(order, one)
			}
		}
		out = append(out, discover.Preference{Field: strings.TrimSpace(k), Order: order})
	}
	return out, nil
}

func parseDate(s string) (time.Time, error) {
	t, err := time.ParseInLocation(time.DateOnly, s, time.UTC)
	if err != nil {
		return time.Time{}, fmt.Errorf("invalid date %q, want YYYY-MM-DD", s)
	}
	return t, nil
}

// ---------------------------------------------------------------------------
// search
// ---------------------------------------------------------------------------

func cmdSearch(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("search", flag.ExitOnError)
	var (
		common  commonFlags
		date    = fs.String("date", "", "UTC date, YYYY-MM-DD (required)")
		to      = fs.String("to", "", "end date for a range search, inclusive")
		where   repeatable
		prefer  repeatable
		centers repeatable
		local   = fs.Bool("local-only", false, "search the workspace only, no network")
		remote  = fs.Bool("remote-only", false, "skip the workspace")
		asJSON  = fs.Bool("json", false, "emit JSON instead of a table")
		limit   = fs.Int("limit", 0, "show at most n results (0 = all)")
	)
	common.bind(fs)
	fs.Var(&where, "where", "constrain a field: KEY=VALUE or KEY=V1,V2 (repeatable)")
	fs.Var(&prefer, "prefer", "rank by a field: FIELD=V1,V2 (repeatable)")
	fs.Var(&centers, "center", "restrict to a center id (repeatable)")
	fs.Usage = func() {
		fmt.Fprintf(fs.Output(),
			"usage: gnssommelier search <PRODUCT> -date YYYY-MM-DD [flags]\n\n"+
				"example:\n"+
				"  gnssommelier search ORBIT -date 2025-01-15 -where TTT=FIN -prefer AAA=COD,WUM\n\nflags:\n")
		fs.PrintDefaults()
	}
	rest := parseArgs(fs, args)

	if len(rest) != 1 {
		fs.Usage()
		return errors.New("exactly one product name is required")
	}
	if *date == "" {
		return errors.New("-date is required")
	}
	product := strings.ToUpper(rest[0])

	start, err := parseDate(*date)
	if err != nil {
		return err
	}
	constraints, err := parseKV(where)
	if err != nil {
		return err
	}
	prefs, err := parsePrefer(prefer)
	if err != nil {
		return err
	}

	client, err := app.New(common.config())
	if err != nil {
		return err
	}
	defer closeClient(client, slog.Default())

	q := discover.Query{
		Request: plan.Request{
			Product:    product,
			Date:       start,
			Where:      constraints,
			Centers:    centers,
			SkipLocal:  *remote,
			SkipRemote: *local,
		},
		Prefer: prefs,
	}

	began := time.Now()
	var rep discover.Report
	if *to != "" {
		end, err := parseDate(*to)
		if err != nil {
			return err
		}
		rep, err = client.SearchRange(ctx, q, start, end, 24*time.Hour)
		if err != nil {
			return err
		}
	} else {
		rep, err = client.Search(ctx, q)
		if err != nil {
			return err
		}
	}

	results := rep.Results
	if *limit > 0 && len(results) > *limit {
		results = results[:*limit]
	}

	if *asJSON {
		return emitJSON(results, rep)
	}
	printResults(results, rep, time.Since(began))

	// An empty result set is only "not found" when every source answered.
	// Distinguishing this from a failed search is why Report carries failures.
	if len(rep.Results) == 0 {
		if rep.Absent() {
			return errors.New("no products found")
		}
		return fmt.Errorf("no products found, and %d source(s) could not be reached", len(rep.Failures))
	}
	return nil
}

// ---------------------------------------------------------------------------
// download
// ---------------------------------------------------------------------------

func cmdDownload(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("download", flag.ExitOnError)
	var (
		common  commonFlags
		date    = fs.String("date", "", "UTC date, YYYY-MM-DD (required)")
		where   repeatable
		prefer  repeatable
		centers repeatable
		sink    = fs.String("sink", "local", "workspace alias to download into")
		limit   = fs.Int("limit", 1, "download at most n results (0 = all)")
		dryRun  = fs.Bool("dry-run", false, "report what would be fetched")
	)
	common.bind(fs)
	fs.Var(&where, "where", "constrain a field: KEY=VALUE or KEY=V1,V2 (repeatable)")
	fs.Var(&prefer, "prefer", "rank by a field: FIELD=V1,V2 (repeatable)")
	fs.Var(&centers, "center", "restrict to a center id (repeatable)")
	fs.Usage = func() {
		fmt.Fprintf(fs.Output(),
			"usage: gnssommelier download <PRODUCT> -date YYYY-MM-DD -base-dir DIR [flags]\n\n"+
				"example:\n"+
				"  gnssommelier download ORBIT -date 2025-01-15 -where TTT=FIN -base-dir /data/gnss\n\nflags:\n")
		fs.PrintDefaults()
	}
	rest := parseArgs(fs, args)

	if len(rest) != 1 {
		fs.Usage()
		return errors.New("exactly one product name is required")
	}
	if *date == "" {
		return errors.New("-date is required")
	}
	if common.baseDir == "" {
		return errors.New("-base-dir is required to download")
	}

	day, err := parseDate(*date)
	if err != nil {
		return err
	}
	constraints, err := parseKV(where)
	if err != nil {
		return err
	}
	prefs, err := parsePrefer(prefer)
	if err != nil {
		return err
	}

	client, err := app.New(common.config())
	if err != nil {
		return err
	}
	defer closeClient(client, slog.Default())

	rep, err := client.Search(ctx, discover.Query{
		Request: plan.Request{
			Product: strings.ToUpper(rest[0]),
			Date:    day,
			Where:   constraints,
			Centers: centers,
		},
		Prefer: prefs,
	})
	if err != nil {
		return err
	}
	if len(rep.Results) == 0 {
		printFailures(rep)
		return errors.New("no products found")
	}

	picked := rep.Results
	if *limit > 0 && len(picked) > *limit {
		picked = picked[:*limit]
	}

	if *dryRun {
		fmt.Printf("would fetch %d file(s) into %s:\n", len(picked), common.baseDir)
		for _, r := range picked {
			fmt.Printf("  %s  %s\n", r.Filename, r.URI())
		}
		return nil
	}

	outs, err := client.Fetcher.All(ctx, picked, *sink)
	if err != nil {
		return err
	}

	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "STATUS\tSIZE\tFILE")
	var failed int
	for _, o := range outs {
		if !o.OK() {
			failed++
			fmt.Fprintf(w, "%s\t-\t%s\n", o.Status, o.Result.Filename)
			continue
		}
		fmt.Fprintf(w, "%s\t%s\t%s\n", o.Status, human(o.Bytes), o.Path)
	}
	w.Flush()

	for _, o := range outs {
		if o.Err != nil {
			fmt.Fprintf(os.Stderr, "  %s: %v\n", o.Result.Filename, o.Err)
		}
	}
	if failed > 0 {
		return fmt.Errorf("%d of %d transfers failed", failed, len(outs))
	}
	return nil
}

// ---------------------------------------------------------------------------
// centers, products, classify, catalog
// ---------------------------------------------------------------------------

func cmdCenters(args []string) error {
	fs := flag.NewFlagSet("centers", flag.ExitOnError)
	var common commonFlags
	common.bind(fs)
	fs.Parse(args)

	client, err := app.New(common.config())
	if err != nil {
		return err
	}
	defer closeClient(client, slog.Default())

	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "ID\tPROTOCOL\tHOSTNAME\tPRODUCTS\tNAME")
	for _, id := range client.Catalog.CenterIDs() {
		c, _ := client.Catalog.Center(id)
		var protos, hosts []string
		for _, s := range c.Servers {
			protos = append(protos, s.Protocol)
			hosts = append(hosts, s.Hostname)
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%d\t%s\n",
			c.ID, strings.Join(dedup(protos), ","), strings.Join(dedup(hosts), ","),
			len(c.Products), truncate(c.Name, 44))
	}
	return w.Flush()
}

func cmdProducts(args []string) error {
	fs := flag.NewFlagSet("products", flag.ExitOnError)
	var common commonFlags
	common.bind(fs)
	fs.Parse(args)

	client, err := app.New(common.config())
	if err != nil {
		return err
	}
	defer closeClient(client, slog.Default())

	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "PRODUCT\tVARIANTS\tCENTERS\tFILENAME TEMPLATE")
	for _, id := range client.Catalog.ProductIDs() {
		vars := client.Catalog.Variants(id)
		seen := map[string]bool{}
		for _, o := range client.Catalog.Offerings(id) {
			seen[o.Center] = true
		}
		tmplStr := ""
		if len(vars) > 0 {
			tmplStr = vars[0].Filename.Raw()
		}
		fmt.Fprintf(w, "%s\t%d\t%d\t%s\n", id, len(vars), len(seen), tmplStr)
	}
	return w.Flush()
}

func cmdClassify(args []string) error {
	fs := flag.NewFlagSet("classify", flag.ExitOnError)
	var common commonFlags
	common.bind(fs)
	fs.Usage = func() {
		fmt.Fprintf(fs.Output(),
			"usage: gnssommelier classify <FILENAME>...\n\n"+
				"example:\n"+
				"  gnssommelier classify WUM0MGXRAP_20250150000_01D_05M_ORB.SP3\n\nflags:\n")
		fs.PrintDefaults()
	}
	names := parseArgs(fs, args)
	if len(names) == 0 {
		fs.Usage()
		return errors.New("at least one filename is required")
	}

	client, err := app.New(common.config())
	if err != nil {
		return err
	}
	defer closeClient(client, slog.Default())

	var unmatched int
	for _, name := range names {
		m, ok := client.Catalog.Classify(name, nil)
		if !ok {
			unmatched++
			fmt.Printf("%s\n  no matching product template\n", name)
			continue
		}
		fmt.Printf("%s\n  product %s  format %s/%s/%s\n",
			name, m.Product.ID, m.Product.Format, m.Product.Version, m.Product.Variant)
		keys := make([]string, 0, len(m.Values))
		for k := range m.Values {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		var parts []string
		for _, k := range keys {
			parts = append(parts, k+"="+m.Values[k])
		}
		fmt.Printf("  %s\n", strings.Join(parts, "  "))
	}
	if unmatched > 0 {
		return fmt.Errorf("%d filename(s) did not match any product", unmatched)
	}
	return nil
}

func cmdCatalog(args []string) error {
	fs := flag.NewFlagSet("catalog", flag.ExitOnError)
	var common commonFlags
	common.bind(fs)
	fs.Parse(args)

	began := time.Now()
	client, err := app.New(common.config())
	if err != nil {
		return err
	}
	defer closeClient(client, slog.Default())
	elapsed := time.Since(began)

	s := client.Catalog.Stats()
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintf(w, "spec directory\t%s\n", client.SpecDir())
	fmt.Fprintf(w, "load + resolve\t%s\n", elapsed.Round(time.Microsecond))
	fmt.Fprintf(w, "fields\t%d\n", s.Fields)
	fmt.Fprintf(w, "products\t%d\n", s.Products)
	fmt.Fprintf(w, "product variants\t%d\n", s.Variants)
	fmt.Fprintf(w, "centers\t%d\n", s.Centers)
	fmt.Fprintf(w, "servers\t%d\n", s.Servers)
	fmt.Fprintf(w, "offerings held\t%d\n", s.Offerings)
	fmt.Fprintf(w, "pin combinations\t%d\t(expanded lazily at plan time)\n", s.Combinations)
	for _, r := range client.Workspace.Roots() {
		fmt.Fprintf(w, "workspace %s\t%s\t(%d products)\n", r.Alias, r.Base, len(r.Products()))
	}
	return w.Flush()
}

// ---------------------------------------------------------------------------
// Output helpers
// ---------------------------------------------------------------------------

func printResults(rs []discover.Result, rep discover.Report, elapsed time.Duration) {
	if len(rs) > 0 {
		w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		fmt.Fprintln(w, "CENTER\tQUALITY\tWHERE\tSIZE\tFILENAME")
		for _, r := range rs {
			where := "remote"
			if r.Local {
				where = "local"
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n",
				dash(r.AnalysisCenter()), dash(r.Timeliness()), where,
				human(r.Size), r.Filename)
		}
		w.Flush()
	}
	printFailures(rep)
	fmt.Printf("\n%d result(s) from %d directory listing(s) in %s\n",
		len(rep.Results), rep.Listed, elapsed.Round(time.Millisecond))
}

func printFailures(rep discover.Report) {
	if len(rep.Failures) == 0 {
		return
	}
	fmt.Fprintf(os.Stderr, "\n%d source(s) could not be reached:\n", len(rep.Failures))
	shown := rep.Failures
	if len(shown) > 8 {
		shown = shown[:8]
	}
	for _, f := range shown {
		fmt.Fprintf(os.Stderr, "  %s\n", f)
	}
	if n := len(rep.Failures) - len(shown); n > 0 {
		fmt.Fprintf(os.Stderr, "  ... and %d more\n", n)
	}
}

func emitJSON(rs []discover.Result, rep discover.Report) error {
	type entry struct {
		Product  string            `json:"product"`
		Center   string            `json:"center"`
		Quality  string            `json:"quality"`
		Filename string            `json:"filename"`
		URI      string            `json:"uri"`
		Local    bool              `json:"local"`
		Size     int64             `json:"size"`
		Values   map[string]string `json:"parameters"`
	}
	out := struct {
		Results  []entry  `json:"results"`
		Listed   int      `json:"directories_listed"`
		Failures []string `json:"failures"`
	}{Listed: rep.Listed, Failures: []string{}}

	for _, r := range rs {
		out.Results = append(out.Results, entry{
			Product: r.Product, Center: r.AnalysisCenter(), Quality: r.Timeliness(),
			Filename: r.Filename, URI: r.URI(), Local: r.Local,
			Size: r.Size, Values: r.Values,
		})
	}
	for _, f := range rep.Failures {
		out.Failures = append(out.Failures, f.Error())
	}
	return writeJSON(os.Stdout, out)
}

func dash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n-1] + "…"
}

func dedup(xs []string) []string {
	seen := map[string]bool{}
	out := xs[:0]
	for _, x := range xs {
		if x == "" || seen[x] {
			continue
		}
		seen[x] = true
		out = append(out, x)
	}
	return out
}

// human formats a byte count. A negative size means the server did not report
// one, which is common for HTTP index listings.
func human(n int64) string {
	if n < 0 {
		return "?"
	}
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%dB", n)
	}
	v, exp := float64(n), 0
	for v >= unit && exp < 4 {
		v /= unit
		exp++
	}
	return fmt.Sprintf("%.1f%c", v, "KMGT"[exp-1])
}

// closeClient closes c and logs, rather than returns, any error. Close only
// releases pooled connections and saves the advisory host health record, so a
// failure there must be visible but must not change the command's exit code.
func closeClient(c *app.Client, log *slog.Logger) {
	if err := c.Close(); err != nil {
		log.Warn("closing client", "err", err)
	}
}

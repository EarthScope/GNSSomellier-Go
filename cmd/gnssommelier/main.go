// Command gnssommelier searches for, inspects and downloads GNSS products.
//
// It is a thin shell over pkg/app: each subcommand builds a fluent query or a
// dependency resolution, runs it, and prints the result. Subcommands are wired
// with the standard library flag package; the surface is small, and a single
// static binary with no CLI framework starts in a few milliseconds.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"github.com/EarthScope/GNSSomellier-Go/pkg/defaults"
	"os"
	"os/signal"
	"sort"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/EarthScope/GNSSomellier-Go/pkg/adapters/network"
	"github.com/EarthScope/GNSSomellier-Go/pkg/app"
	"github.com/EarthScope/GNSSomellier-Go/pkg/model/catalog"
	"github.com/EarthScope/GNSSomellier-Go/pkg/model/query"
	"github.com/EarthScope/GNSSomellier-Go/pkg/model/specifications"
	"github.com/EarthScope/GNSSomellier-Go/pkg/services/fetch"
	"github.com/EarthScope/GNSSomellier-Go/pkg/services/resolve"
	"github.com/EarthScope/GNSSomellier-Go/pkg/services/search"
)

const usage = `gnssommelier — GNSS product discovery and download

usage: gnssommelier <command> [flags]

commands:
  search     find products across analysis centers
  download   find products and fetch them into a local directory
  resolve    make a dependency complete for a date or range
  centers    list configured analysis centers
  products   list known product types
  classify   parse a product filename into its metadata
  catalog    show catalog statistics

run "gnssommelier <command> -h" for command flags
`

// Exit codes. A scheduler can tell "not published yet" from "try again".
const (
	exitMissing     = 1 // nothing found, or required products missing; every source answered
	exitUnreachable = 2 // some sources could not be reached, or a transfer failed
	exitConfig      = 3 // bad arguments, specs or local storage
)

// exitError carries the exit code for an error.
type exitError struct {
	code int
	err  error
}

func (e *exitError) Error() string { return e.err.Error() }

func config(err error) error { return &exitError{exitConfig, err} }

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(exitConfig)
	}
	// The first Ctrl-C or SIGTERM cancels the work. A cancelled transfer
	// leaves nothing behind: downloads are staged and renamed into place.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	cmd, args := os.Args[1], os.Args[2:]
	var err error
	switch cmd {
	case "search":
		err = cmdSearch(ctx, args, false)
	case "download":
		err = cmdSearch(ctx, args, true)
	case "resolve":
		err = cmdResolve(ctx, args)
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
		os.Exit(exitConfig)
	}
	if err == nil {
		return
	}
	if ctx.Err() != nil {
		fmt.Fprintln(os.Stderr, "cancelled")
		os.Exit(130)
	}
	fmt.Fprintf(os.Stderr, "error: %v\n", err)
	var ee *exitError
	if errors.As(err, &ee) {
		os.Exit(ee.code)
	}
	os.Exit(exitMissing)
}

// ---------------------------------------------------------------------------
// Shared flags
// ---------------------------------------------------------------------------

type commonFlags struct {
	baseDir    string
	specDir    string
	specs      repeatable
	net        network.Options
	hedgeDelay time.Duration
}

func (c *commonFlags) bind(fs *flag.FlagSet) {
	fs.StringVar(&c.baseDir, "base-dir", os.Getenv("GNSSOMMELIER_BASE_DIR"),
		"local directory for products; enables local-first search and downloads")
	fs.StringVar(&c.specDir, "spec-dir", "", "use this specification directory in place of the built-in one")
	fs.Var(&c.specs, "specs", "add a spec tree on top of the built-in (or -spec-dir) specs; repeatable")
	fs.DurationVar(&c.net.DialTimeout, "dial-timeout", 20*time.Second, "connect, TLS and login timeout")
	fs.DurationVar(&c.net.MetaTimeout, "meta-timeout", 30*time.Second, "timeout for one listing or stat")
	fs.DurationVar(&c.net.StallTimeout, "stall-timeout", 60*time.Second,
		"abandon a download after this long with no data (no total download limit)")
	fs.DurationVar(&c.hedgeDelay, "hedge-delay", search.DefaultHedgeDelay,
		"ask the next mirror if one has not answered after this long (negative: never)")
	fs.StringVar(&c.net.HealthFile, "health-file", defaults.HealthFile(),
		"remember unreachable servers between runs here (empty: don't)")
}

// catalog compiles the specifications the flags name: the built-in ones (or
// $GNSSOMMELIER_SPECS, or -spec-dir), with each -specs tree layered on top.
func (c *commonFlags) catalog() (*catalog.Catalog, error) {
	base := c.specDir
	if base == "" {
		base = os.Getenv(defaults.SpecsEnv)
	}
	if base != "" && len(c.specs) == 0 {
		return defaults.LoadCatalog(base)
	}
	if base == "" && len(c.specs) == 0 {
		return defaults.Catalog()
	}
	var src catalog.Sources
	var err error
	if base == "" {
		src, err = defaults.Sources()
	} else {
		err = src.AddTreeFS(os.DirFS(base), base)
	}
	if err != nil {
		return nil, err
	}
	for _, dir := range c.specs {
		if err := src.AddTreeFS(os.DirFS(dir), dir); err != nil {
			return nil, fmt.Errorf("specs %s: %w", dir, err)
		}
	}
	return catalog.Compile(src)
}

// app builds the App the flags describe.
func (c *commonFlags) app() (*app.App, error) {
	cat, err := c.catalog()
	if err != nil {
		return nil, config(err)
	}
	a, err := app.New(cat, app.Options{BaseDir: c.baseDir, Network: c.net, HedgeDelay: c.hedgeDelay})
	if err != nil {
		return nil, config(err)
	}
	return a, nil
}

// closeApp closes a and reports a failure to save the health record, which is
// advisory and must not fail the command.
func closeApp(a *app.App) {
	if err := a.Close(); err != nil {
		fmt.Fprintf(os.Stderr, "warning: %v\n", err)
	}
}

// parseArgs parses flags while accepting positional arguments before them.
// The flag package stops at the first non-flag token, so "search ORBIT -date
// 2025-01-15" would otherwise leave the flags unparsed.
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

// parseKV reads one KEY=V1,V2 pair.
func parseKV(pair string) (string, []string, error) {
	k, v, ok := strings.Cut(pair, "=")
	k = strings.TrimSpace(k)
	if !ok || k == "" {
		return "", nil, fmt.Errorf("expected KEY=VALUE, got %q", pair)
	}
	var values []string
	for _, one := range strings.Split(v, ",") {
		if one = strings.TrimSpace(one); one != "" {
			values = append(values, one)
		}
	}
	return k, values, nil
}

func parseDate(s string) (time.Time, error) {
	t, err := time.ParseInLocation(time.DateOnly, s, time.UTC)
	if err != nil {
		return time.Time{}, fmt.Errorf("invalid date %q, want YYYY-MM-DD", s)
	}
	return t, nil
}

// dates reads -date and -to. to is the zero time when -to was not given.
func dates(date, to string) (start, end time.Time, err error) {
	if date == "" {
		return start, end, errors.New("-date is required")
	}
	if start, err = parseDate(date); err != nil {
		return start, end, err
	}
	if to != "" {
		end, err = parseDate(to)
	}
	return start, end, err
}

// ---------------------------------------------------------------------------
// search and download
// ---------------------------------------------------------------------------

func cmdSearch(ctx context.Context, args []string, download bool) error {
	name := "search"
	if download {
		name = "download"
	}
	fs := flag.NewFlagSet(name, flag.ExitOnError)
	var (
		common  commonFlags
		date    = fs.String("date", "", "UTC date, YYYY-MM-DD (required)")
		to      = fs.String("to", "", "end date for a range, inclusive")
		where   repeatable
		prefer  repeatable
		centers repeatable
		local   = fs.Bool("local-only", false, "look in the local directory only, no network")
		remote  = fs.Bool("remote-only", false, "ignore the local directory")
		asJSON  = fs.Bool("json", false, "emit JSON instead of a table")
		limit   = fs.Int("limit", 0, "use at most n results (0 = all)")
	)
	common.bind(fs)
	fs.Var(&where, "where", "constrain a parameter: NAME=VALUE or NAME=V1,V2, e.g. prodquality=FINAL or TTT=FIN (repeatable)")
	fs.Var(&prefer, "prefer", "rank by a field: FIELD=V1,V2 (repeatable)")
	fs.Var(&centers, "center", "restrict to a center id (repeatable)")
	fs.Usage = func() {
		fmt.Fprintf(fs.Output(),
			"usage: gnssommelier %s <PRODUCT> -date YYYY-MM-DD [flags]\n\n"+
				"example:\n"+
				"  gnssommelier %s ORBIT -date 2025-01-15 -where prodquality=FINAL -prefer AAA=COD,WUM\n\nflags:\n", name, name)
		fs.PrintDefaults()
	}
	rest := parseArgs(fs, args)
	if len(rest) != 1 {
		fs.Usage()
		return config(errors.New("exactly one product name is required"))
	}
	start, end, err := dates(*date, *to)
	if err != nil {
		return config(err)
	}
	if download && common.baseDir == "" {
		return config(errors.New("-base-dir (or GNSSOMMELIER_BASE_DIR) is required to download"))
	}

	a, err := common.app()
	if err != nil {
		return err
	}
	defer closeApp(a)

	q := a.Query().ForProduct(strings.ToUpper(rest[0])).Sources(centers...).Limit(*limit)
	if end.IsZero() {
		q = q.On(start)
	} else {
		q = q.OnRange(start, end)
	}
	for _, pair := range where {
		k, vs, err := parseKV(pair)
		if err != nil {
			return config(err)
		}
		q = q.Where(k, vs...)
	}
	for _, pair := range prefer {
		k, vs, err := parseKV(pair)
		if err != nil {
			return config(err)
		}
		q = q.Prefer(k, vs...)
	}
	scope := app.Everywhere
	switch {
	case *local && *remote:
		return config(errors.New("-local-only and -remote-only cannot both be set"))
	case *local:
		scope = app.LocalOnly
	case *remote:
		scope = app.RemoteOnly
	}

	began := time.Now()
	var rep search.Report
	var outs []fetch.Outcome
	if download {
		outs, rep, err = q.Download(ctx, scope)
	} else {
		rep, err = q.Search(ctx, scope)
	}
	if err != nil && len(outs) == 0 {
		return config(err)
	}
	results := rep.Results
	if *limit > 0 && len(results) > *limit {
		results = results[:*limit]
	}

	switch {
	case *asJSON && download:
		writeJSON(os.Stdout, jsonOutcomes(outs, rep))
	case *asJSON:
		writeJSON(os.Stdout, jsonResults(results, rep))
	case download:
		printOutcomes(outs)
	default:
		printResults(results)
	}
	if !*asJSON {
		printFailures(rep, time.Since(began))
	}

	// An empty result is only "not found" when every source answered.
	if len(rep.Results) == 0 {
		if rep.Absent() {
			return errors.New("no products found")
		}
		return &exitError{exitUnreachable,
			fmt.Errorf("no products found, and %d source(s) could not be reached", len(rep.Failures))}
	}
	failed := 0
	for _, o := range outs {
		if !o.OK() {
			failed++
		}
	}
	if failed > 0 {
		return &exitError{exitUnreachable, fmt.Errorf("%d download(s) failed", failed)}
	}
	return nil
}

func printResults(rs []search.Result) {
	if len(rs) == 0 {
		return
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "SOURCE\tCENTER\tQUALITY\tSIZE\tFILENAME")
	for _, r := range rs {
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", r.Source, dash(r.AnalysisCenter()), dash(r.Timeliness()), human(r.Size), r.Filename)
	}
	w.Flush()
}

func printOutcomes(outs []fetch.Outcome) {
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "STATUS\tBYTES\tPATH")
	for _, o := range outs {
		where := o.Path
		if o.Err != nil {
			where = o.Result.Filename + ": " + o.Err.Error()
		}
		fmt.Fprintf(w, "%s\t%s\t%s\n", o.Status, human(o.Bytes), where)
	}
	w.Flush()
}

func printFailures(rep search.Report, elapsed time.Duration) {
	for _, f := range rep.Failures {
		fmt.Fprintf(os.Stderr, "warning: %v\n", f)
	}
	fmt.Fprintf(os.Stderr, "%d result(s), %d director%s listed, %s\n",
		len(rep.Results), rep.Listed, map[bool]string{true: "y", false: "ies"}[rep.Listed == 1], elapsed.Round(time.Millisecond))
}

func jsonResults(rs []search.Result, rep search.Report) map[string]any {
	items := make([]map[string]any, 0, len(rs))
	for _, r := range rs {
		items = append(items, map[string]any{
			"product": r.Product, "source": r.Source, "uri": r.URI(), "filename": r.Filename,
			"size": r.Size, "local": r.Local(), "values": r.Values,
		})
	}
	return map[string]any{"results": items, "failures": jsonFailures(rep), "listed": rep.Listed}
}

func jsonOutcomes(outs []fetch.Outcome, rep search.Report) map[string]any {
	items := make([]map[string]any, 0, len(outs))
	for _, o := range outs {
		item := map[string]any{"status": o.Status, "path": o.Path, "bytes": o.Bytes, "uri": o.Result.URI()}
		if o.Err != nil {
			item["error"] = o.Err.Error()
		}
		items = append(items, item)
	}
	return map[string]any{"downloads": items, "failures": jsonFailures(rep)}
}

func jsonFailures(rep search.Report) []string {
	out := make([]string, 0, len(rep.Failures))
	for _, f := range rep.Failures {
		out = append(out, f.Error())
	}
	return out
}

// ---------------------------------------------------------------------------
// resolve
// ---------------------------------------------------------------------------

// dependency loads the dependency arg names: a YAML file, or one of the
// built-in dependencies by name.
func dependency(arg string) (*specifications.Dependency, error) {
	if _, err := os.Stat(arg); err == nil {
		return specifications.LoadDependency(arg)
	}
	builtin, err := defaults.Dependencies()
	if err != nil {
		return nil, err
	}
	var names []string
	for _, dep := range builtin {
		if dep.Name == arg {
			return dep, nil
		}
		names = append(names, dep.Name)
	}
	return nil, fmt.Errorf("%s: not a file, and not a built-in dependency (%s)", arg, strings.Join(names, ", "))
}

func cmdResolve(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("resolve", flag.ExitOnError)
	var (
		common commonFlags
		date   = fs.String("date", "", "UTC date, YYYY-MM-DD (required)")
		to     = fs.String("to", "", "end date for a range, inclusive")
		local  = fs.Bool("local-only", false, "look in the local directory only, no network")
		dry    = fs.Bool("dry-run", false, "report where each product would come from; download nothing")
		asJSON = fs.Bool("json", false, "emit JSON instead of a table")
	)
	common.bind(fs)
	fs.Usage = func() {
		fmt.Fprintf(fs.Output(),
			"usage: gnssommelier resolve <DEPENDENCY.yaml | NAME> -date YYYY-MM-DD [flags]\n\n"+
				"Makes every product a dependency file lists present in -base-dir. Products\n"+
				"already there are found there; only the missing ones are searched for and\n"+
				"downloaded, so running it again costs no network.\n\n"+
				"example:\n"+
				"  gnssommelier resolve gipsyx-final -date 2025-01-15 -base-dir /data/gnss\n\nflags:\n")
		fs.PrintDefaults()
	}
	rest := parseArgs(fs, args)
	if len(rest) != 1 {
		fs.Usage()
		return config(errors.New("exactly one dependency file is required"))
	}
	start, end, err := dates(*date, *to)
	if err != nil {
		return config(err)
	}
	if end.IsZero() {
		end = start
	}
	if common.baseDir == "" && !*dry {
		return config(errors.New("-base-dir (or GNSSOMMELIER_BASE_DIR) is required unless -dry-run"))
	}

	a, err := common.app()
	if err != nil {
		return err
	}
	defer closeApp(a)

	dep, err := dependency(rest[0])
	if err != nil {
		return config(err)
	}
	if err := a.AddDependency(dep); err != nil {
		return config(err)
	}
	results, err := a.Dependency(dep.Name).OnRange(start, end).
		ResolveRange(ctx, resolve.Options{LocalOnly: *local, DryRun: *dry})
	if results == nil {
		return config(err)
	}
	if *asJSON {
		writeJSON(os.Stdout, jsonResolved(results))
	} else {
		printResolved(results)
	}
	if err == nil {
		return nil
	}
	// Missing everywhere means "not published yet"; anything else may
	// succeed on a retry.
	for _, res := range results {
		for _, it := range res.Items {
			if !it.OK() && it.Requirement.IsRequired() && it.Status != resolve.Missing {
				return &exitError{exitUnreachable, err}
			}
		}
	}
	return err
}

func printResolved(results []resolve.Result) {
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "DATE\tSTATUS\tPRODUCT\tWHERE")
	for _, res := range results {
		for _, it := range res.Items {
			where := it.Path
			switch {
			case it.Err != nil:
				where = it.Err.Error()
			case where == "":
				where = it.URI
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", res.Date.Format(time.DateOnly), it.Status, requirementLabel(it), where)
		}
	}
	w.Flush()
}

// requirementLabel names a requirement by its product and constraints.
func requirementLabel(it resolve.Item) string {
	keys := make([]string, 0, len(it.Requirement.Constraints))
	for k := range it.Requirement.Constraints {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	s := string(it.Requirement.Product)
	for _, k := range keys {
		s += " " + k + "=" + string(it.Requirement.Constraints[k])
	}
	if !it.Requirement.IsRequired() {
		s += " (optional)"
	}
	return s
}

func jsonResolved(results []resolve.Result) []map[string]any {
	out := make([]map[string]any, 0, len(results))
	for _, res := range results {
		items := make([]map[string]any, 0, len(res.Items))
		for _, it := range res.Items {
			item := map[string]any{
				"product": it.Requirement.Product, "constraints": it.Requirement.Constraints,
				"required": it.Requirement.IsRequired(), "status": it.Status,
				"path": it.Path, "uri": it.URI, "source": it.Source, "bytes": it.Bytes,
			}
			if it.Err != nil {
				item["error"] = it.Err.Error()
			}
			items = append(items, item)
		}
		out = append(out, map[string]any{
			"spec": res.Dependency, "date": res.Date.Format(time.DateOnly), "complete": res.Complete(), "items": items,
		})
	}
	return out
}

// ---------------------------------------------------------------------------
// centers, products, classify, catalog
// ---------------------------------------------------------------------------

func cmdCenters(args []string) error {
	fs := flag.NewFlagSet("centers", flag.ExitOnError)
	var common commonFlags
	common.bind(fs)
	fs.Parse(args)
	cat, err := common.catalog()
	if err != nil {
		return config(err)
	}

	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "ID\tPROTOCOL\tSERVER\tCONNS\tPRODUCTS\tNAME")
	for _, c := range cat.Centers() {
		products := map[string]bool{}
		for _, o := range c.Offerings() {
			products[o.Product.ID()] = true
		}
		servers := c.Servers()
		if len(servers) == 0 {
			fmt.Fprintf(w, "%s\t-\t-\t-\t%d\t%s\n", c.ID(), len(products), truncate(c.Name(), 44))
		}
		for i, s := range servers {
			id, n, name := c.ID(), fmt.Sprint(len(products)), truncate(c.Name(), 44)
			if i > 0 {
				id, n, name = "", "", ""
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%d\t%s\t%s\n", id, s.Protocol, s.URL(), s.MaxConns, n, name)
		}
	}
	return w.Flush()
}

func cmdProducts(args []string) error {
	fs := flag.NewFlagSet("products", flag.ExitOnError)
	var common commonFlags
	common.bind(fs)
	fs.Parse(args)
	cat, err := common.catalog()
	if err != nil {
		return config(err)
	}

	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "PRODUCT\tVARIANTS\tCENTERS\tFILENAME")
	for _, id := range cat.Products() {
		variants := cat.Product(id)
		centers := map[string]bool{}
		for _, o := range cat.Offerings("", id) {
			centers[o.Center()] = true
		}
		filename := ""
		if len(variants) > 0 {
			filename = variants[0].Filename().Raw()
		}
		fmt.Fprintf(w, "%s\t%d\t%d\t%s\n", id, len(variants), len(centers), filename)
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
		return config(errors.New("at least one filename is required"))
	}
	cat, err := common.catalog()
	if err != nil {
		return config(err)
	}
	classifier, err := query.NewClassifier(cat)
	if err != nil {
		return config(err)
	}

	unmatched := 0
	for _, name := range names {
		m, ok := classifier.Classify(name, nil)
		if !ok {
			unmatched++
			fmt.Printf("%s\n  no matching product template\n", name)
			continue
		}
		fmt.Printf("%s\n  product %s  variant %s\n", name, m.Product.ID(), m.Product.Key())
		keys := make([]string, 0, len(m.Values))
		for k := range m.Values {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		parts := make([]string, 0, len(keys))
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
	cat, err := common.catalog()
	if err != nil {
		return config(err)
	}
	elapsed := time.Since(began)

	variants, servers, offerings, combinations := 0, 0, 0, 0
	for _, id := range cat.Products() {
		variants += len(cat.Product(id))
	}
	for _, c := range cat.Centers() {
		servers += len(c.Servers())
		for _, o := range c.Offerings() {
			offerings++
			combinations += len(o.Combinations())
		}
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintf(w, "load + compile\t%s\n", elapsed.Round(time.Microsecond))
	fmt.Fprintf(w, "fields\t%d\n", cat.Parameters().Len())
	fmt.Fprintf(w, "products\t%d\n", len(cat.Products()))
	fmt.Fprintf(w, "product variants\t%d\n", variants)
	fmt.Fprintf(w, "centers\t%d\n", len(cat.Centers()))
	fmt.Fprintf(w, "servers\t%d\n", servers)
	fmt.Fprintf(w, "offerings\t%d\n", offerings)
	fmt.Fprintf(w, "pin combinations\t%d\n", combinations)
	for _, name := range cat.Layouts().Names() {
		fmt.Fprintf(w, "layout\t%s\n", name)
	}
	if common.baseDir != "" {
		fmt.Fprintf(w, "local directory\t%s\n", common.baseDir)
	}
	return w.Flush()
}

// ---------------------------------------------------------------------------
// Output helpers
// ---------------------------------------------------------------------------

func dash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// human formats a byte count; a negative size is unknown.
func human(n int64) string {
	switch {
	case n < 0:
		return "-"
	case n < 1<<10:
		return fmt.Sprintf("%d B", n)
	case n < 1<<20:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	case n < 1<<30:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	}
	return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
}

func truncate(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

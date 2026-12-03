package network

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"sort"
	"testing"
	"time"

	"github.com/EarthScope/GNSSomellier-Go/pkg/model/catalog"
)

// Live tests contact real IGS servers. They validate what fakes cannot: that
// FTPS data connections work through the custom dial func (the library stops
// TLS-wrapping data connections itself once one is supplied), and that Abort
// interrupts a real transfer. Run with GNSSOMMELIER_LIVE=1. They are read-only.
//
// GPS week 2349 (2025-01-12 to 2025-01-18) is old enough that its products are
// final and will not change.
const liveWeekDir = "2349"

func live(t *testing.T) {
	t.Helper()
	if os.Getenv("GNSSOMMELIER_LIVE") == "" {
		t.Skip("set GNSSOMMELIER_LIVE=1 to contact real servers")
	}
}

type liveCase struct {
	name string
	srv  catalog.Server
	dir  string
}

var liveCases = []liveCase{
	{"CDDIS FTPS", catalog.Server{Protocol: catalog.FTPS, Host: "gdc.cddis.eosdis.nasa.gov", MaxConns: 2}, "gnss/products/" + liveWeekDir + "/"},
	{"IGN plain FTP", catalog.Server{Protocol: catalog.FTP, Host: "igs.ign.fr", MaxConns: 2}, "pub/igs/products/" + liveWeekDir + "/"},
}

// statsOf returns the stats of the one server a live test used.
func statsOf(t *testing.T, c *Manager) ServerStats {
	t.Helper()
	all := c.Stats()
	if len(all) != 1 {
		t.Fatalf("stats for %d servers, want 1", len(all))
	}
	return all[0]
}

// smallestFile returns the smallest non-empty regular file in a listing.
func smallestFile(t *testing.T, entries []Entry) Entry {
	t.Helper()
	files := make([]Entry, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir && e.Size > 0 {
			files = append(files, e)
		}
	}
	if len(files) == 0 {
		t.Fatal("no non-empty files in listing")
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Size < files[j].Size })
	return files[0]
}

func TestLiveListAndFetch(t *testing.T) {
	live(t)
	for _, tc := range liveCases {
		t.Run(tc.name, func(t *testing.T) {
			c := New(Options{})
			defer c.Close()

			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()

			entries, err := c.List(ctx, tc.srv, tc.dir, "")
			if err != nil {
				t.Fatalf("list: %v", err)
			}
			f := smallestFile(t, entries)
			t.Logf("%d entries; fetching %s (%d bytes)", len(entries), f.Name, f.Size)

			// A transfer exercises the data connection, which for FTPS is
			// TLS-wrapped by our dial func rather than by the library.
			var buf bytes.Buffer
			n, err := c.Fetch(ctx, tc.srv, tc.dir+f.Name, &buf)
			if err != nil {
				t.Fatalf("fetch: %v", err)
			}
			if n != f.Size || int64(buf.Len()) != f.Size {
				t.Errorf("got %d bytes (buffer %d), listing said %d", n, buf.Len(), f.Size)
			}

			// A second listing must reuse the connection rather than dial.
			if _, err := c.List(ctx, tc.srv, tc.dir+"../", ""); err != nil && !errors.Is(err, ErrNotFound) {
				t.Logf("second listing: %v", err)
			}
			s := statsOf(t, c)
			t.Logf("stats: %+v", s)
			if s.Dials != 1 {
				t.Errorf("dials = %d over sequential operations, want 1", s.Dials)
			}
		})
	}
}

// Abort must interrupt a real, in-progress transfer promptly. Before this
// design, FTP operations ignored their context and a stalled RETR blocked until
// TCP gave up.
func TestLiveAbortMidTransfer(t *testing.T) {
	live(t)
	tc := liveCases[1]
	c := New(Options{})
	defer c.Close()

	entries, err := c.List(t.Context(), tc.srv, tc.dir, "")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	var largest Entry
	for _, e := range entries {
		if !e.IsDir && e.Size > largest.Size {
			largest = e
		}
	}
	t.Logf("fetching %s (%d bytes), cancelling after first data", largest.Name, largest.Size)

	ctx, cancel := context.WithCancel(t.Context())
	w := &cancelAfterFirstWrite{cancel: cancel}
	start := time.Now()
	_, err = c.Fetch(ctx, tc.srv, tc.dir+largest.Name, w)
	elapsed := time.Since(start)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want Canceled", err)
	}
	if elapsed > 20*time.Second {
		t.Errorf("cancellation took %v", elapsed)
	}
	sinceCancel := time.Since(w.at)
	t.Logf("returned %v after cancel (%d bytes received first)", sinceCancel, w.n)
	if sinceCancel > 2*time.Second {
		t.Errorf("returned %v after cancel, want prompt", sinceCancel)
	}

	// The aborted connection is discarded; the host still works.
	if _, err := c.List(t.Context(), tc.srv, tc.dir+"../", ""); err != nil {
		t.Errorf("listing after abort: %v", err)
	}
	if s := statsOf(t, c); s.Aborts < 1 {
		t.Errorf("aborts = %d, want >= 1", s.Aborts)
	}
}

type cancelAfterFirstWrite struct {
	cancel context.CancelFunc
	n      int64
	at     time.Time
}

func (c *cancelAfterFirstWrite) Write(b []byte) (int, error) {
	if c.n == 0 {
		c.at = time.Now()
		c.cancel()
	}
	c.n += int64(len(b))
	return len(b), nil
}

var _ io.Writer = (*cancelAfterFirstWrite)(nil)

// JPL publishes its native GipsyX products over anonymous HTTPS. The 2025-01-15
// Final set is old enough that it will not change.
func TestLiveJPLGNSSFinal(t *testing.T) {
	live(t)
	c := New(Options{})
	defer c.Close()
	// The shared HTTP client keeps connections alive past Close; drop them so
	// the package's goroutine-leak check passes.
	defer sharedHTTPClient.CloseIdleConnections()
	jpl := catalog.Server{Protocol: catalog.HTTPS, Host: "sideshow.jpl.nasa.gov", MaxConns: 2}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()

	entries, err := c.List(ctx, jpl, "pub/JPL_GNSS_Products/Final/2025/", "")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	for _, e := range entries {
		if e.Name == "2025-01-15.tdp.gz" {
			return
		}
	}
	t.Errorf("2025-01-15.tdp.gz not among %d entries", len(entries))
}

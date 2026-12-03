package catalog_test

import (
	"testing"

	pc "github.com/EarthScope/GNSSomellier-Go/pkg/model/catalog"
)

func TestFormatPos(t *testing.T) {
	c, err := pc.Compile(gatingSources())
	if err != nil {
		t.Fatal(err)
	}
	f, ok := c.Formats().Get("FMT/1/default")
	if !ok {
		t.Fatal("format missing")
	}
	if got := f.Pos(); got != at("format.yaml", 3) {
		t.Errorf("Pos = %v", got)
	}
}

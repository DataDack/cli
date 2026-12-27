package brand

import (
	"os"
	"strings"
	"testing"
)

// GoReleaser cannot read a Go constant, so its copy is checked here.
func TestReleaseConfigUsesTheSameName(t *testing.T) {
	raw, err := os.ReadFile("../../.goreleaser.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "- BINARY="+Binary+"\n") {
		t.Errorf(".goreleaser.yaml: set BINARY=%s", Binary)
	}
	if !strings.Contains(string(raw), "- OLD_BINARY="+OldBinary+"\n") {
		t.Errorf(".goreleaser.yaml: set OLD_BINARY=%s", OldBinary)
	}
}

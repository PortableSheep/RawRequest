package cli

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var updateCorpus = flag.Bool("update", false, "rewrite testdata/http-corpus/*.json")

// TestParserCorpus pins the .http grammar. The frontend parser runs the same
// files in parse-http-file.corpus.spec.ts.
func TestParserCorpus(t *testing.T) {
	files, err := filepath.Glob("../../testdata/http-corpus/*.http")
	if err != nil || len(files) == 0 {
		t.Fatalf("no corpus files found: %v", err)
	}
	for _, file := range files {
		t.Run(filepath.Base(file), func(t *testing.T) {
			src, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			parsed := ParseHttpFile(string(src))
			var got bytes.Buffer
			enc := json.NewEncoder(&got)
			enc.SetEscapeHTML(false)
			enc.SetIndent("", "  ")
			if err := enc.Encode(map[string]any{
				"requests":     parsed.Requests,
				"environments": parsed.Environments,
				"variables":    parsed.Variables,
				"groups":       parsed.Groups,
				"displayName":  parsed.DisplayName,
			}); err != nil {
				t.Fatal(err)
			}
			golden := strings.TrimSuffix(file, ".http") + ".json"
			if *updateCorpus {
				if err := os.WriteFile(golden, got.Bytes(), 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			want, err := os.ReadFile(golden)
			if err != nil {
				t.Fatal(err)
			}
			if got.String() != string(want) {
				t.Errorf("parse result differs from %s\ngot:\n%s", golden, got.String())
			}
		})
	}
}

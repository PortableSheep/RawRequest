package templating

import (
	"regexp"
	"strings"
	"testing"
)

func TestLookupResponse(t *testing.T) {
	store := map[string]map[string]interface{}{
		"request1": {"status": 201, "headers": map[string]string{"x-id": "h"}, "body": `{"n":12345678901234567890,"items":[{"id":"a"}],"o":{"k":null}}`},
		"text":     {"status": 200, "headers": map[string]string{}, "body": "plain"},
	}
	for expr, want := range map[string]string{
		"request1.response.status":           "201",
		"request1.response.headers.X-Id":     "h",
		"request1.response.body.items.0.id":  "a",
		"request1.response.body.items[0].id": "a",
		"request1.response.body.n":           "12345678901234567890",
		"request1.response.body.items":       `[{"id":"a"}]`,
		"text.response.body":                 "plain",
	} {
		if got, ok := LookupResponse(expr, store); !ok || got != want {
			t.Errorf("%s = %q, %v", expr, got, ok)
		}
	}
	for _, expr := range []string{"request1.response.body.items.5.id", "request1.response.body.x", "request1.response.headers.no", "nobody.response.status", "text.response.body.a", "text"} {
		if got, ok := LookupResponse(expr, store); ok {
			t.Errorf("%s should be unresolved, got %q", expr, got)
		}
	}
}

func TestResolveDynamic(t *testing.T) {
	got := ResolveDynamic("{{$uuid}} {{$timestamp}} {{$nope}} {{plain}}")
	if !regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12} \d{10} `).MatchString(got) {
		t.Fatalf("got %q", got)
	}
	if missing := Unresolved(got); len(missing) != 2 || !strings.Contains(strings.Join(missing, " "), "plain") {
		t.Fatalf("missing = %v", missing)
	}
	if a, b := ResolveDynamic("{{$uuid}}"), ResolveDynamic("{{$uuid}}"); a == b {
		t.Fatal("generated values should differ")
	}
}

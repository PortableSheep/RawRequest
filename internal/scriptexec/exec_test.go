package scriptexec

import (
	"fmt"
	"strings"
	"testing"
	"time"

	sr "rawrequest/internal/scriptruntime"
)

type logEntry struct {
	level   string
	source  string
	message string
}

func TestExecute_SetVarAndConsoleLog(t *testing.T) {
	vars := map[string]string{}
	ctx := &sr.ExecutionContext{
		Request: map[string]interface{}{
			"method": "GET",
			"url":    "http://example.com",
		},
	}
	logs := make([]logEntry, 0, 4)

	Execute("setVar('token','abc'); console.log('hello', 2)", ctx, "pre", Dependencies{
		VariablesSnapshot: func() map[string]string { return vars },
		SetVar: func(key, value string) {
			vars[key] = value
		},
		AppendLog: func(level, source, message string) {
			logs = append(logs, logEntry{level: level, source: source, message: message})
		},
	})

	if vars["token"] != "abc" {
		t.Fatalf("vars[token]=%q want %q", vars["token"], "abc")
	}
	if len(logs) != 1 {
		t.Fatalf("logs=%d want 1", len(logs))
	}
	if logs[0].level != "info" {
		t.Fatalf("level=%q want info", logs[0].level)
	}
	if !strings.HasPrefix(logs[0].source, "pre:") {
		t.Fatalf("source=%q want prefix pre:", logs[0].source)
	}
	if logs[0].message != "hello 2" {
		t.Fatalf("message=%q want %q", logs[0].message, "hello 2")
	}
}

func TestExecute_DelayUsesInjectedSleep(t *testing.T) {
	ctx := &sr.ExecutionContext{}
	var slept time.Duration
	var called int

	Execute("delay(7)", ctx, "pre", Dependencies{
		VariablesSnapshot: func() map[string]string { return map[string]string{} },
		Sleep: func(d time.Duration) {
			slept = d
			called++
		},
	})

	if called != 1 {
		t.Fatalf("sleep called %d times want 1", called)
	}
	if slept != 7*time.Millisecond {
		t.Fatalf("slept=%v want %v", slept, 7*time.Millisecond)
	}
}

func TestExecute_RuntimeErrorLogged(t *testing.T) {
	ctx := &sr.ExecutionContext{}
	var got logEntry
	count := 0

	Execute("throw new Error('bad')", ctx, "pre", Dependencies{
		VariablesSnapshot: func() map[string]string { return map[string]string{} },
		AppendLog: func(level, source, message string) {
			got = logEntry{level: level, source: source, message: message}
			count++
		},
	})

	if count != 1 {
		t.Fatalf("logs=%d want 1", count)
	}
	if got.level != "error" {
		t.Fatalf("level=%q want error", got.level)
	}
	if !strings.Contains(got.message, "runtime error:") {
		t.Fatalf("message=%q missing runtime error", got.message)
	}
}

func TestExecute_AssertRecordsAndLogs(t *testing.T) {
	ctx := &sr.ExecutionContext{}
	logs := make([]logEntry, 0, 2)

	Execute("assert(true, 'ok'); assert(false, 'nope')", ctx, "pre", Dependencies{
		VariablesSnapshot: func() map[string]string { return map[string]string{} },
		AppendLog: func(level, source, message string) {
			logs = append(logs, logEntry{level: level, source: source, message: message})
		},
	})

	if len(logs) != 2 {
		t.Fatalf("logs=%d want 2: %+v", len(logs), logs)
	}
	if logs[0].level != "info" || logs[0].message != "✓ ok" {
		t.Fatalf("logs[0]=%+v", logs[0])
	}
	if logs[1].level != "error" || logs[1].message != "✗ nope" {
		t.Fatalf("logs[1]=%+v", logs[1])
	}

	if len(ctx.Assertions) != 2 {
		t.Fatalf("assertions=%d want 2", len(ctx.Assertions))
	}
	if !ctx.Assertions[0].Passed || ctx.Assertions[0].Message != "ok" {
		t.Fatalf("assertion[0]=%+v", ctx.Assertions[0])
	}
	if ctx.Assertions[1].Passed || ctx.Assertions[1].Message != "nope" {
		t.Fatalf("assertion[1]=%+v", ctx.Assertions[1])
	}
}

func TestExecute_FailedAssertDoesNotAbortScript(t *testing.T) {
	ctx := &sr.ExecutionContext{}
	vars := map[string]string{}

	Execute("assert(false, 'first'); setVar('after', 'yes'); assert(true, 'second')", ctx, "post", Dependencies{
		VariablesSnapshot: func() map[string]string { return map[string]string{} },
		SetVar:            func(k, v string) { vars[k] = v },
	})

	if len(ctx.Assertions) != 2 || ctx.Assertions[0].Passed || !ctx.Assertions[1].Passed {
		t.Fatalf("assertions=%+v", ctx.Assertions)
	}
	if vars["after"] != "yes" {
		t.Fatalf("setVar after failed assert did not run: %+v", vars)
	}
}

func TestExecute_RuntimeErrorRecordsFailedAssertion(t *testing.T) {
	ctx := &sr.ExecutionContext{}

	Execute("assert(true, 'ok'); response.missing.field", ctx, "post", Dependencies{})

	if len(ctx.Assertions) != 2 {
		t.Fatalf("assertions=%+v", ctx.Assertions)
	}
	got := ctx.Assertions[1]
	if got.Passed || !strings.HasPrefix(got.Message, "Script error: runtime error") || got.Stage != "post" {
		t.Fatalf("assertion[1]=%+v", got)
	}
}

func TestExecute_ResponseIsDefinedInPreScripts(t *testing.T) {
	ctx := &sr.ExecutionContext{
		Request: map[string]interface{}{
			"method": "GET",
			"url":    "http://example.com",
		},
	}
	count := 0
	Execute("if (typeof response === 'undefined') { throw new Error('missing') }; if (response !== null) { throw new Error('expected null') }", ctx, "pre", Dependencies{
		VariablesSnapshot: func() map[string]string { return map[string]string{} },
		AppendLog: func(level, source, message string) {
			count++
		},
	})

	if count != 0 {
		t.Fatalf("unexpected error logs: %d", count)
	}
}

func TestExecute_ResponseIsAvailableInPostScripts(t *testing.T) {
	ctx := &sr.ExecutionContext{
		Request: map[string]interface{}{
			"method": "GET",
			"url":    "http://example.com",
		},
		Response: map[string]interface{}{
			"status": 200,
		},
	}
	count := 0
	Execute("if (response.status !== 200) { throw new Error('bad status') }", ctx, "post", Dependencies{
		VariablesSnapshot: func() map[string]string { return map[string]string{} },
		AppendLog: func(level, source, message string) {
			count++
		},
	})

	if count != 0 {
		t.Fatalf("unexpected error logs: %d", count)
	}
}

func results(t *testing.T, script string, deps Dependencies) string {
	t.Helper()
	ctx := &sr.ExecutionContext{Request: map[string]interface{}{}, Response: map[string]interface{}{"status": 200}}
	Execute(script, ctx, "post", deps)
	var out []string
	for _, a := range ctx.Assertions {
		out = append(out, fmt.Sprintf("%v %s", a.Passed, a.Message))
	}
	return strings.Join(out, "\n")
}

func TestAsyncTestsWaitForTheirResult(t *testing.T) {
	for script, want := range map[string]string{
		`test('ok', async () => { await null; expect(1).to.equal(1); })`:                   "true ok",
		`test('bad', async () => { await null; expect(1).to.equal(2); })`:                  "false bad: expected 1 to equal 2",
		`test('never', () => new Promise(() => {}))`:                                       "false never: the test did not finish",
		`pm.test('cb', done => { Promise.resolve().then(() => done()); })`:                 "true cb",
		`pm.test('cb fails', done => { done(new Error('no')); done(); })`:                  "false cb fails: no",
		`pm.test('cb forgotten', done => {})`:                                              "false cb forgotten: the test did not finish",
		`test('sync', () => { expect(1).to.equal(1); }); test('two', () => { throw 'x' })`: "true sync\nfalse two: x",
	} {
		if got := results(t, script, Dependencies{}); got != want {
			t.Errorf("%s\n got %q\nwant %q", script, got, want)
		}
	}
}

func TestBase64UsesBytes(t *testing.T) {
	script := `
		assert(btoa('é') === '6Q==', 'encode');
		assert(atob('6Q==') === 'é' && atob('6Q') === 'é' && atob(' 6 Q==\n') === 'é', 'decode');
		var all = ''; for (var i = 0; i < 256; i++) all += String.fromCharCode(i);
		assert(atob(btoa(all)) === all, 'round trip');
		['€', '😀'].forEach(function (s) { try { btoa(s); assert(false, s); } catch (e) { assert(/Latin1/.test(e.message), 'refused'); } });
		['a', '6Q=', '*'].forEach(function (s) { try { atob(s); assert(false, 'accepted ' + s); } catch (e) {} });`
	if got := results(t, script, Dependencies{}); strings.Contains(got, "false") || strings.Count(got, "true") != 5 {
		t.Error(got)
	}
}

func TestDelayDoesNotRefillTheTimeBudget(t *testing.T) {
	started := time.Now()
	got := results(t, `for (var i = 0; i < 40; i++) { delay(1); var end = Date.now() + 50; while (Date.now() < end) {} }`, Dependencies{Timeout: 200 * time.Millisecond})
	if !strings.Contains(got, "script stopped after") || time.Since(started) > time.Second {
		t.Errorf("ran %s: %q", time.Since(started), got)
	}
	// Waiting itself stays free.
	if got := results(t, `delay(300); assert(true, 'done')`, Dependencies{Timeout: 200 * time.Millisecond}); got != "true done" {
		t.Error(got)
	}
}

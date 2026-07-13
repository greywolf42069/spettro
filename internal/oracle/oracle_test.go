package oracle

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"spettro/internal/provider"
)

func TestNormalizeNote(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{"Stop.", "stop"},
		{"*Stop*", "stop"},
		{"  stop  ", "stop"},
		{"No issue; continue.", "no issue continue"},
		{"Check for nil pointer dereference in getUser()", "check for nil pointer dereference in getuser"},
		{"  ", ""},
		{"LGTM", "lgtm"},
		{"Café déjà vu", "café déjà vu"},
		{"修复 空 指针", "修复 空 指针"},
	}
	for _, tc := range tests {
		if got := normalizeNote(tc.input); got != tc.want {
			t.Errorf("normalizeNote(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}
}

func TestNormalizeNoteCollapsesMixedPunctuation(t *testing.T) {
	got := normalizeNote("  Check---the___race!!! now\nplease  ")
	if got != "check the race now please" {
		t.Fatalf("normalizeNote collapsed punctuation = %q", got)
	}
}

func TestNormalizeNoteKeepsDigits(t *testing.T) {
	if got := normalizeNote("line 42 and v2"); got != "line 42 and v2" {
		t.Fatalf("normalizeNote digits = %q", got)
	}
}

func TestIsContentFree(t *testing.T) {
	noise := []string{
		"stop", "done", "ok", "lgtm", "no issues",
		"nothing to add", "all good", "looks fine",
	}
	for _, n := range noise {
		if !isContentFree(n) {
			t.Errorf("isContentFree(%q) = false, want true", n)
		}
	}
	signal := []string{
		"check for nil pointer in getUser()",
		"parallelism is unbounded here",
		"missing error handling on line 42",
	}
	for _, s := range signal {
		if isContentFree(s) {
			t.Errorf("isContentFree(%q) = true, want false", s)
		}
	}
}

func TestContentFreeAfterNormalization(t *testing.T) {
	if !isContentFree(normalizeNote("No issues; continue.")) {
		t.Fatal("normalized no-issues phrase should be content-free")
	}
}

func TestRankSeverity(t *testing.T) {
	if rankSeverity(SeverityNit) >= rankSeverity(SeverityConcern) {
		t.Error("nit should be lower than concern")
	}
	if rankSeverity(SeverityConcern) >= rankSeverity(SeverityBlocker) {
		t.Error("concern should be lower than blocker")
	}
	if rankSeverity(Severity("bogus")) != 0 {
		t.Error("unknown severity should rank as 0")
	}
}

func TestValidSeverity(t *testing.T) {
	for _, sev := range []Severity{SeverityNit, SeverityConcern, SeverityBlocker} {
		if !validSeverity(sev) {
			t.Fatalf("%q should be valid", sev)
		}
	}
	for _, sev := range []Severity{"", "warning", "critical"} {
		if validSeverity(sev) {
			t.Fatalf("%q should be invalid", sev)
		}
	}
}

func TestEmissionGuardDuplicateAndEscalation(t *testing.T) {
	o := New(Config{}, nil)
	o.mu.Lock()
	defer o.mu.Unlock()
	if !o.emitLocked("check for nil pointer", SeverityConcern) {
		t.Error("first emit should pass")
	}
	if o.emitLocked("Check for nil pointer.", SeverityConcern) {
		t.Error("duplicate at same severity should be suppressed")
	}
	if o.emitLocked("check for nil pointer", SeverityNit) {
		t.Error("duplicate at lower severity should be suppressed")
	}
	if !o.emitLocked("check for nil pointer", SeverityBlocker) {
		t.Error("escalation from concern to blocker should pass")
	}
}

func TestEmissionGuardDifferentNotesBothPass(t *testing.T) {
	o := New(Config{}, nil)
	o.mu.Lock()
	defer o.mu.Unlock()
	if !o.emitLocked("check nil pointer", SeverityConcern) || !o.emitLocked("add verification", SeverityConcern) {
		t.Fatal("different concrete notes should both pass")
	}
}

func TestEmissionGuardRejectsEmptyNoiseAndInvalidSeverity(t *testing.T) {
	o := New(Config{}, nil)
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.emitLocked("   ", SeverityConcern) {
		t.Error("blank advice should be suppressed")
	}
	if o.emitLocked("Done.", SeverityConcern) {
		t.Error("content-free advice should be suppressed")
	}
	if o.emitLocked("real issue", Severity("warning")) {
		t.Error("invalid severity should be suppressed")
	}
}

func TestEmissionGuardNitDoesNotSetImmuneWindow(t *testing.T) {
	o := New(Config{}, nil)
	o.turnCount = 7
	o.mu.Lock()
	if !o.emitLocked("consider simplifying helper", SeverityNit) {
		t.Fatal("nit should emit")
	}
	got := o.immuneUntil
	o.mu.Unlock()
	if got != 0 {
		t.Fatalf("nit should not set immune window, got %d", got)
	}
}

func TestEmissionGuardSetsImmuneWindow(t *testing.T) {
	o := New(Config{}, nil)
	o.turnCount = 10
	o.mu.Lock()
	if !o.emitLocked("this can break writes", SeverityConcern) {
		t.Fatal("concern should emit")
	}
	got := o.immuneUntil
	o.mu.Unlock()
	if got != 13 {
		t.Fatalf("immuneUntil = %d, want 13", got)
	}
}

func TestSetEnabledOffResetsGuardState(t *testing.T) {
	o := New(Config{Enabled: true, Provider: "p", Model: "m"}, nil)
	o.mu.Lock()
	o.turnCount = 9
	o.immuneUntil = 12
	o.delivered["x"] = SeverityConcern
	o.mu.Unlock()
	o.SetEnabled(false)
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.turnCount != 0 || o.immuneUntil != 0 || len(o.delivered) != 0 {
		t.Fatalf("SetEnabled(false) did not reset state: turn=%d immune=%d delivered=%d", o.turnCount, o.immuneUntil, len(o.delivered))
	}
}

func TestSetEnabledOnDoesNotResetGuardState(t *testing.T) {
	o := New(Config{}, nil)
	o.mu.Lock()
	o.delivered["x"] = SeverityConcern
	o.mu.Unlock()
	o.SetEnabled(true)
	o.mu.Lock()
	defer o.mu.Unlock()
	if len(o.delivered) != 1 {
		t.Fatal("SetEnabled(true) should not reset guard history")
	}
}

func TestSetModelDoesNotEnable(t *testing.T) {
	o := New(Config{}, nil)
	o.SetModel("anthropic", "claude")
	cfg := o.Config()
	if cfg.Provider != "anthropic" || cfg.Model != "claude" {
		t.Fatalf("SetModel config = %+v", cfg)
	}
	if cfg.Enabled {
		t.Fatal("SetModel should not enable the oracle")
	}
}

func TestAssignModelEnables(t *testing.T) {
	o := New(Config{}, nil)
	o.AssignModel("anthropic", "claude")
	cfg := o.Config()
	if !cfg.Enabled || cfg.Provider != "anthropic" || cfg.Model != "claude" {
		t.Fatalf("AssignModel config = %+v", cfg)
	}
}

func TestAssignModelEmptyDisables(t *testing.T) {
	o := New(Config{Enabled: true, Provider: "p", Model: "m"}, nil)
	o.AssignModel("", "")
	cfg := o.Config()
	if cfg.Enabled || cfg.Provider != "" || cfg.Model != "" {
		t.Fatalf("AssignModel empty config = %+v", cfg)
	}
}

func TestEnabledRequiresManager(t *testing.T) {
	o := New(Config{Enabled: true, Provider: "p", Model: "m"}, nil)
	if o.Enabled() {
		t.Fatal("oracle without provider manager should not be ready")
	}
}

func TestEnabledRequiresProviderAndModel(t *testing.T) {
	o := New(Config{Enabled: true, Provider: "p"}, nil)
	if o.enabledLocked() {
		t.Fatal("enabledLocked should require model")
	}
	o = New(Config{Enabled: true, Model: "m"}, nil)
	if o.enabledLocked() {
		t.Fatal("enabledLocked should require provider")
	}
}

func TestConfigReturnsCopy(t *testing.T) {
	o := New(Config{Provider: "p", Model: "m"}, nil)
	cfg := o.Config()
	cfg.Provider = "changed"
	if o.Config().Provider != "p" {
		t.Fatal("Config should return a copy")
	}
}

func TestConfigStatus(t *testing.T) {
	o := New(Config{Enabled: false}, nil)
	if s := o.Status(); s != "oracle: off" {
		t.Errorf("Status() = %q, want oracle: off", s)
	}
	o.SetEnabled(true)
	if s := o.Status(); s != "oracle: enabled, no model assigned" {
		t.Errorf("Status() = %q, want no-model status", s)
	}
	o.SetModel("anthropic", "claude-sonnet-4-5")
	if s := o.Status(); s != "oracle: on (anthropic/claude-sonnet-4-5)" {
		t.Errorf("Status() = %q, want on status", s)
	}
	o.SetEnabled(false)
	if s := o.Status(); s != "oracle: off" {
		t.Errorf("Status() = %q, want oracle: off", s)
	}
}

func TestConsultSkipsEmptyDelta(t *testing.T) {
	o := New(Config{Enabled: true, Provider: "p", Model: "m"}, nil)
	if advice := o.Consult(nil, "   "); advice != nil {
		t.Fatalf("Consult empty delta = %+v, want nil", advice)
	}
}

func TestConsultSkipsWhenNotReady(t *testing.T) {
	o := New(Config{Enabled: true, Provider: "p", Model: "m"}, nil)
	if advice := o.Consult(nil, "delta"); advice != nil {
		t.Fatalf("Consult without provider manager = %+v, want nil", advice)
	}
}
func TestConsultReturnsAdviceFromProvider(t *testing.T) {
	pm, providerName, modelName, release, started := blockedOracleManager(t, `advise(note="check bounds", severity="concern")`)
	o := New(Config{Enabled: true, Provider: providerName, Model: modelName}, pm)
	result := make(chan *Advice, 1)
	go func() {
		result <- o.Consult(context.Background(), "delta")
	}()

	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("provider request did not start")
	}
	close(release)

	select {
	case advice := <-result:
		if advice == nil || advice.Note != "check bounds" || advice.Severity != SeverityConcern {
			t.Fatalf("Consult returned %+v, want concern advice", advice)
		}
	case <-time.After(time.Second):
		t.Fatal("consult did not return")
	}
}

func TestConsultDropsAdviceAfterDisableWhileProviderBlocked(t *testing.T) {
	pm, providerName, modelName, release, started := blockedOracleManager(t, `advise(note="stale advice", severity="concern")`)
	o := New(Config{Enabled: true, Provider: providerName, Model: modelName}, pm)
	result := make(chan *Advice, 1)

	go func() {
		result <- o.Consult(context.Background(), "delta")
	}()

	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("provider request did not start")
	}
	o.SetEnabled(false)
	close(release)

	select {
	case advice := <-result:
		if advice != nil {
			t.Fatalf("stale advice returned after disable: %+v", advice)
		}
	case <-time.After(time.Second):
		t.Fatal("consult did not return")
	}
	if len(o.Config().Provider) == 0 {
		t.Fatal("disable should not clear assigned model")
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if len(o.delivered) != 0 || o.immuneUntil != 0 {
		t.Fatalf("stale advice repopulated guard state: delivered=%d immune=%d", len(o.delivered), o.immuneUntil)
	}
}

func TestConsultDropsAdviceAfterModelReplacementWhileProviderBlocked(t *testing.T) {
	pm, providerName, modelName, release, started := blockedOracleManager(t, `advise(note="wrong model", severity="concern")`)
	o := New(Config{Enabled: true, Provider: providerName, Model: modelName}, pm)
	result := make(chan *Advice, 1)

	go func() {
		result <- o.Consult(context.Background(), "delta")
	}()

	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("provider request did not start")
	}
	o.SetModel(providerName, "replacement-model")
	close(release)

	select {
	case advice := <-result:
		if advice != nil {
			t.Fatalf("stale advice returned after model replacement: %+v", advice)
		}
	case <-time.After(time.Second):
		t.Fatal("consult did not return")
	}
}

func blockedOracleManager(t *testing.T, response string) (*provider.Manager, string, string, chan struct{}, chan struct{}) {
	t.Helper()
	release := make(chan struct{})
	started := make(chan struct{})
	var startedOnce atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if startedOnce.CompareAndSwap(false, true) {
			close(started)
		}
		<-release
		w.Header().Set("Content-Type", "application/json")
		resp := map[string]any{
			"id":     "chatcmpl-test",
			"object": "chat.completion",
			"choices": []map[string]any{
				{"index": 0, "message": map[string]any{"role": "assistant", "content": response}, "finish_reason": "stop"},
			},
			"usage": map[string]any{"total_tokens": 30},
		}
		if err := json.NewEncoder(w).Encode(resp); err != nil {
			t.Errorf("encode response: %v", err)
		}
	}))
	t.Cleanup(srv.Close)

	pm := provider.NewManager()
	pm.AddLocalModels([]provider.Model{{Provider: srv.URL, Name: "test-model", Local: true}})
	return pm, srv.URL, "test-model", release, started
}
func TestParseAdviseCall(t *testing.T) {
	tests := []struct {
		input string
		want  *Advice
	}{
		{`advise(note="Check for nil pointer in getUser()", severity="concern")`, &Advice{Note: "Check for nil pointer in getUser()", Severity: SeverityConcern}},
		{`advise(note="Add a test for edge case.", severity="nit")`, &Advice{Note: "Add a test for edge case.", Severity: SeverityNit}},
		{`advise(note='Use a mutex here.', severity='blocker')`, &Advice{Note: "Use a mutex here.", Severity: SeverityBlocker}},
		{"The code looks fine. No issues.", nil},
		{"", nil},
	}
	for _, tc := range tests {
		assertAdvice(t, tc.input, tc.want)
	}
}

func TestParseAdviseCallWithProsePrefix(t *testing.T) {
	assertAdvice(t, `One issue: advise(note="Check bounds", severity="concern")`, &Advice{Note: "Check bounds", Severity: SeverityConcern})
}

func TestParseAdviseCallUsesFirstAdvise(t *testing.T) {
	assertAdvice(t, `advise(note="first", severity="nit") advise(note="second", severity="blocker")`, &Advice{Note: "first", Severity: SeverityNit})
}

func TestParseAdviseCallDefaultsSeverityToNit(t *testing.T) {
	assertAdvice(t, `advise(note="Consider a smaller helper.")`, &Advice{Note: "Consider a smaller helper.", Severity: SeverityNit})
}

func TestParseAdviseCallAllowsWhitespaceAroundEquals(t *testing.T) {
	assertAdvice(t, `advise(note = "Check the race", severity = "blocker")`, &Advice{Note: "Check the race", Severity: SeverityBlocker})
}

func TestParseAdviseCallLowercasesSeverity(t *testing.T) {
	assertAdvice(t, `advise(note="Check this", severity="CONCERN")`, &Advice{Note: "Check this", Severity: SeverityConcern})
}

func TestParseAdviseCallRejectsInvalidSeverity(t *testing.T) {
	assertAdvice(t, `advise(note="Check this", severity="warning")`, nil)
}

func TestParseAdviseCallHandlesEscapedQuotes(t *testing.T) {
	assertAdvice(t, `advise(note="Use \"defer close\" here", severity="concern")`, &Advice{Note: `Use "defer close" here`, Severity: SeverityConcern})
}

func TestParseAdviseCallIgnoresFieldNamesInsideQuotedNote(t *testing.T) {
	assertAdvice(t, `advise(note="The word severity='blocker' is just text", severity="concern")`, &Advice{Note: `The word severity='blocker' is just text`, Severity: SeverityConcern})
}

func TestParseAdviseCallHandlesNestedParensInNote(t *testing.T) {
	assertAdvice(t, `advise(note="Check getUser(id) before dereferencing", severity="concern") trailing`, &Advice{Note: "Check getUser(id) before dereferencing", Severity: SeverityConcern})
}

func TestParseAdviseCallRejectsMalformedInput(t *testing.T) {
	for _, input := range []string{
		`advise(note="unterminated, severity="concern")`,
		`advise(severity="concern")`,
		`advise(note=unquoted, severity="concern")`,
		`advise note="missing paren"`,
	} {
		assertAdvice(t, input, nil)
	}
}

func TestBalancedCallBody(t *testing.T) {
	body, ok := balancedCallBody(`note="fn(a) ok", severity="concern") trailing`)
	if !ok || body != `note="fn(a) ok", severity="concern"` {
		t.Fatalf("balancedCallBody returned (%q, %v)", body, ok)
	}
	if _, ok := balancedCallBody(`note="missing close"`); ok {
		t.Fatal("balancedCallBody should reject missing close paren")
	}
}

func TestBalancedCallBodyEscapedQuoteBeforeParen(t *testing.T) {
	body, ok := balancedCallBody(`note="literal \" ) stays quoted", severity="nit")`)
	if !ok || body != `note="literal \" ) stays quoted", severity="nit"` {
		t.Fatalf("balancedCallBody escaped quote returned (%q, %v)", body, ok)
	}
}

func TestFindUnquotedKey(t *testing.T) {
	input := `note="severity='wrong'", severity="right"`
	idx := findUnquotedKey(input, "severity")
	if idx != 25 {
		t.Fatalf("findUnquotedKey = %d, want 25", idx)
	}
}

func TestFindUnquotedKeyRejectsIdentifierSubstring(t *testing.T) {
	if idx := findUnquotedKey(`notebook="x"`, "note"); idx != -1 {
		t.Fatalf("findUnquotedKey matched substring at %d", idx)
	}
}

func TestKeyBoundary(t *testing.T) {
	if !keyBoundary(" note=", 1, 5) {
		t.Fatal("expected standalone key boundary")
	}
	if keyBoundary("notebook=", 0, 4) {
		t.Fatal("expected key boundary to reject identifier suffix")
	}
}

func TestIsIdentByte(t *testing.T) {
	for _, b := range []byte{'a', 'Z', '0', '_'} {
		if !isIdentByte(b) {
			t.Fatalf("%q should be identifier byte", b)
		}
	}
	for _, b := range []byte{'-', ' ', '='} {
		if isIdentByte(b) {
			t.Fatalf("%q should not be identifier byte", b)
		}
	}
}

func TestExtractQuotedValue(t *testing.T) {
	tests := []struct{ input, key, want string }{
		{`note="hello"`, "note", "hello"},
		{`note = 'hello'`, "note", "hello"},
		{`note="a \"quote\""`, "note", `a "quote"`},
		{`notebook="wrong", note="right"`, "note", "right"},
		{`note="severity='wrong'", severity="right"`, "severity", "right"},
		{`severity="concern"`, "note", ""},
		{`note=bare`, "note", ""},
	}
	for _, tc := range tests {
		if got := extractQuotedValue(tc.input, tc.key); got != tc.want {
			t.Fatalf("extractQuotedValue(%q, %q) = %q, want %q", tc.input, tc.key, got, tc.want)
		}
	}
}

func TestExtractQuotedValueRejectsMissingEquals(t *testing.T) {
	if got := extractQuotedValue(`note "hello"`, "note"); got != "" {
		t.Fatalf("extractQuotedValue without equals = %q", got)
	}
}

func TestExtractQuotedValueRejectsUnterminatedQuote(t *testing.T) {
	if got := extractQuotedValue(`note="hello`, "note"); got != "" {
		t.Fatalf("extractQuotedValue unterminated = %q", got)
	}
}

func TestTruncateHeadTailNegativeDoesNotPanic(t *testing.T) {
	got := TruncateHeadTail("hello world", -1)
	if got != "hello world" {
		t.Fatalf("TruncateHeadTail(-1) = %q, want original", got)
	}
}

func TestTruncateHeadTailZeroDoesNotPanic(t *testing.T) {
	got := TruncateHeadTail("hello world", 0)
	if got != "hello world" {
		t.Fatalf("TruncateHeadTail(0) = %q, want original", got)
	}
}

func TestTruncateHeadTailExactLengthReturnsOriginal(t *testing.T) {
	got := TruncateHeadTail("hello", 5)
	if got != "hello" {
		t.Fatalf("TruncateHeadTail(exact) = %q, want original", got)
	}
}

func assertAdvice(t *testing.T, input string, want *Advice) {
	t.Helper()
	got := parseAdviseCall(input)
	if want == nil {
		if got != nil {
			t.Fatalf("parseAdviseCall(%q) = %+v, want nil", input, got)
		}
		return
	}
	if got == nil {
		t.Fatalf("parseAdviseCall(%q) = nil, want %+v", input, want)
	}
	if *got != *want {
		t.Fatalf("parseAdviseCall(%q) = %+v, want %+v", input, got, want)
	}
}

// Package oracle provides a single background advisor model that watches the
// primary agent's transcript and surfaces concise, deduplicated advice.
//
// The oracle is off by default. When enabled, it runs one model call per turn,
// receives only the latest transcript delta, and stays silent unless it finds a
// concrete correctness, design, or verification risk worth raising.
package oracle

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"unicode"

	"spettro/internal/provider"
)

const (
	defaultMaxTokens   = 300
	defaultImmuneTurns = 3
)

// Severity ranks an advice note.
type Severity string

const (
	SeverityNit     Severity = "nit"
	SeverityConcern Severity = "concern"
	SeverityBlocker Severity = "blocker"
)

// Advice is one note from the oracle, ready for display or steering.
type Advice struct {
	Note     string
	Severity Severity
}

// Config holds the user's oracle settings.
type Config struct {
	Enabled  bool   `json:"enabled"`
	Provider string `json:"provider"`
	Model    string `json:"model"`
	// MaxOutputTokens caps the advisor model's response. Default 300.
	MaxOutputTokens int
	// MaxDeltaChars truncates the transcript delta to prevent waste.
	// oracle.New normalizes <=0 to 1000. Direct callers that construct
	// Config{} without New also get safe behaviour from TruncateHeadTail,
	// which returns the input unchanged when max <= 0.
	MaxDeltaChars int
}

// Oracle watches a primary agent transcript and produces advice.
type Oracle struct {
	mu sync.Mutex

	cfg Config
	pm  *provider.Manager

	immuneUntil int
	turnCount   int
	consecFails int
	delivered   map[string]Severity // normalized note → highest severity seen

}

// New creates an oracle. Zero-valued MaxOutputTokens and MaxDeltaChars
// are normalized to sensible defaults (300 and 1000 respectively).
func New(cfg Config, pm *provider.Manager) *Oracle {
	if cfg.MaxOutputTokens <= 0 {
		cfg.MaxOutputTokens = 300
	}
	if cfg.MaxDeltaChars <= 0 {
		cfg.MaxDeltaChars = 1000
	}
	return &Oracle{
		cfg:       cfg,
		pm:        pm,
		delivered: make(map[string]Severity),
	}
}

// Enabled reports whether the oracle is configured and ready.
func (o *Oracle) Enabled() bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.enabledLocked()
}

func (o *Oracle) enabledLocked() bool {
	return o.cfg.Enabled && o.cfg.Provider != "" && o.cfg.Model != "" && o.pm != nil
}

// SetEnabled toggles the oracle on or off.
func (o *Oracle) SetEnabled(on bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.cfg.Enabled = on
	if !on {
		o.resetLocked()
	}
}

// SetModel assigns the oracle's provider and model without changing enabled state.
func (o *Oracle) SetModel(providerName, model string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.cfg.Provider = providerName
	o.cfg.Model = model
}

// AssignModel assigns the oracle role and enables it immediately.
func (o *Oracle) AssignModel(providerName, model string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.cfg.Provider = providerName
	o.cfg.Model = model
	o.cfg.Enabled = providerName != "" && model != ""
}

// Config returns a copy of the current config.
func (o *Oracle) Config() Config {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.cfg
}

// Status returns a human-readable status line.
func (o *Oracle) Status() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	if !o.cfg.Enabled {
		return "oracle: off"
	}
	if o.cfg.Provider == "" || o.cfg.Model == "" {
		return "oracle: enabled, no model assigned"
	}
	return fmt.Sprintf("oracle: on (%s/%s)", o.cfg.Provider, o.cfg.Model)
}

// Consult sends one transcript delta to the oracle model. Callers normally run
// this in a goroutine; it blocks on the model request and invokes steer only
// when the model emits a valid advise(...) call that passes the emission guard.
func (o *Oracle) Consult(ctx context.Context, delta string, steer func(Advice)) {
	if strings.TrimSpace(delta) == "" {
		return
	}

	o.mu.Lock()
	if !o.enabledLocked() {
		o.mu.Unlock()
		return
	}
	o.turnCount++
	if o.immuneUntil > o.turnCount {
		o.mu.Unlock()
		return
	}
	prov, mod := o.cfg.Provider, o.cfg.Model
	outMax := o.cfg.MaxOutputTokens
	deltaMax := o.cfg.MaxDeltaChars
	o.mu.Unlock()
	if outMax <= 0 {
		outMax = 300 // built-in floor
	}
	// Enforce input cap inside Consult as defense-in-depth: even if a
	// caller bypasses oracleDelta the oracle never sends unbounded input.
	text := delta
	if deltaMax > 0 {
		text = TruncateHeadTail(text, deltaMax)
	}
	resp, err := o.pm.Send(ctx, prov, mod, provider.Request{
		Prompt:       oracleSystemPrompt + "\n\n### Session update\n\n" + text,
		MaxTokens:    outMax,
		BudgetTokens: -1, // skip budget validation; delta is pre-truncated
	})

	if err != nil {
		o.recordFailure()
		return
	}
	o.clearFailures()

	advice := parseAdviseCall(strings.TrimSpace(resp.Content))
	if advice == nil {
		return
	}

	o.mu.Lock()
	ok := o.emitLocked(advice.Note, advice.Severity)
	o.mu.Unlock()
	if ok && steer != nil {
		steer(*advice)
	}
}

func (o *Oracle) recordFailure() {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.consecFails++
	if o.consecFails >= 3 {
		o.consecFails = 0
	}
}

func (o *Oracle) clearFailures() {
	o.mu.Lock()
	o.consecFails = 0
	o.mu.Unlock()
}

// emitLocked checks the emission guard and returns true if the advice should be
// delivered. Caller must hold o.mu.
func (o *Oracle) emitLocked(note string, sev Severity) bool {
	if !validSeverity(sev) {
		return false
	}
	norm := normalizeNote(note)
	if norm == "" || isContentFree(norm) {
		return false
	}
	if prev, ok := o.delivered[norm]; ok && rankSeverity(sev) <= rankSeverity(prev) {
		return false
	}
	o.delivered[norm] = sev
	if sev == SeverityConcern || sev == SeverityBlocker {
		o.immuneUntil = o.turnCount + defaultImmuneTurns
	}
	return true
}

func (o *Oracle) resetLocked() {
	o.immuneUntil = 0
	o.turnCount = 0
	o.consecFails = 0
	o.delivered = make(map[string]Severity)
}

func normalizeNote(note string) string {
	var b strings.Builder
	b.Grow(len(note))
	prevSpace := true
	for _, r := range strings.ToLower(note) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			prevSpace = false
		} else if !prevSpace {
			b.WriteByte(' ')
			prevSpace = true
		}
	}
	return strings.TrimSpace(b.String())
}

func validSeverity(s Severity) bool {
	switch s {
	case SeverityNit, SeverityConcern, SeverityBlocker:
		return true
	}
	return false
}

func rankSeverity(s Severity) int {
	switch s {
	case SeverityNit:
		return 1
	case SeverityConcern:
		return 2
	case SeverityBlocker:
		return 3
	}
	return 0
}

func isContentFree(norm string) bool {
	switch norm {
	case "stop", "stop here", "stop now", "halt", "abort",
		"done", "task done", "task complete", "complete", "finished",
		"ok", "okay", "ok done",
		"no issue", "no issues", "no issue continue", "no issues continue",
		"no concerns", "no concern",
		"nothing to add", "nothing to flag", "nothing to report",
		"no notes", "no further input", "no further input needed",
		"no further input required", "no further watcher input",
		"lgtm", "looks good", "looks fine", "all good":
		return true
	}
	return false
}

func parseAdviseCall(text string) *Advice {
	const prefix = "advise("
	idx := strings.Index(strings.ToLower(text), prefix)
	if idx < 0 {
		return nil
	}
	inner, ok := balancedCallBody(text[idx+len(prefix):])
	if !ok {
		return nil
	}
	note := extractQuotedValue(inner, "note")
	if note == "" {
		return nil
	}
	sev := strings.ToLower(strings.TrimSpace(extractQuotedValue(inner, "severity")))
	if sev == "" {
		sev = string(SeverityNit)
	}
	severity := Severity(sev)
	if !validSeverity(severity) {
		return nil
	}
	return &Advice{Note: note, Severity: severity}
}

func balancedCallBody(s string) (string, bool) {
	depth := 1
	inQuote := false
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		if inQuote {
			if c == '\\' && i+1 < len(s) {
				i++
				continue
			}
			if c == quote {
				inQuote = false
			}
			continue
		}
		switch c {
		case '\'', '"':
			inQuote = true
			quote = c
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return s[:i], true
			}
		}
	}
	return "", false
}

func extractQuotedValue(s, key string) string {
	idx := findUnquotedKey(s, key)
	if idx < 0 {
		return ""
	}
	rest := strings.TrimLeftFunc(s[idx+len(key):], unicode.IsSpace)
	if !strings.HasPrefix(rest, "=") {
		return ""
	}
	rest = strings.TrimLeftFunc(rest[1:], unicode.IsSpace)
	if rest == "" || (rest[0] != '\'' && rest[0] != '"') {
		return ""
	}
	quote := rest[0]
	var b strings.Builder
	for i := 1; i < len(rest); i++ {
		c := rest[i]
		if c == '\\' && i+1 < len(rest) {
			i++
			b.WriteByte(rest[i])
			continue
		}
		if c == quote {
			return b.String()
		}
		b.WriteByte(c)
	}
	return ""
}

func findUnquotedKey(s, key string) int {
	inQuote := false
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		if inQuote {
			if c == '\\' && i+1 < len(s) {
				i++
				continue
			}
			if c == quote {
				inQuote = false
			}
			continue
		}
		switch c {
		case '\'', '"':
			inQuote = true
			quote = c
		default:
			if strings.HasPrefix(s[i:], key) && keyBoundary(s, i, i+len(key)) {
				return i
			}
		}
	}
	return -1
}

func keyBoundary(s string, start, end int) bool {
	if start > 0 && isIdentByte(s[start-1]) {
		return false
	}
	return end >= len(s) || !isIdentByte(s[end])
}

func isIdentByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_'
}

const oracleSystemPrompt = `You are an advisor watching a coding agent. Your job is to catch mistakes before they compound.

You receive the agent's transcript incrementally. Call advise() to surface concerns.

Rules:
- At most one advise per update.
- Prefer silence when the agent is on track.
- NEVER repeat advice you already gave.
- NEVER send content-free advice like "stop", "done", "no issues".
- Keep advice concise — 1-3 sentences max.

Severity levels:
- nit: non-urgent cleanup, refactor, missed opportunity.
- concern: agent might be heading wrong or missed something material.
- blocker: stop and reconsider (use sparingly — only when continuing would clearly waste work or produce broken output).

Output format — call advise() with your note and severity:
advise(note="Your concise advice here.", severity="concern")

If you have nothing to say, output nothing. Silence is the correct expression of "no concerns".`

// TruncateHeadTail keeps the head and tail of a string when it exceeds max
// runes, inserting a truncation marker. This preserves context from both the
// beginning (what the agent was asked) and the end (what it decided).
// When max <= 0 the string is returned unchanged (no truncation).
func TruncateHeadTail(s string, max int) string {
	if max <= 0 {
		return s
	}
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	const marker = "\n... (oracle delta truncated) ...\n"
	markerLen := len([]rune(marker))
	if max <= markerLen {
		return string(runes[:max])
	}
	remaining := max - markerLen
	headLen := remaining / 2
	tailLen := remaining - headLen
	return string(runes[:headLen]) + marker + string(runes[len(runes)-tailLen:])
}

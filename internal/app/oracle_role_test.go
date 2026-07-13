package app

import (
	"bytes"
	"strings"
	"testing"

	"spettro/internal/agent"
	"spettro/internal/config"
	"spettro/internal/oracle"
	"spettro/internal/provider"
	"spettro/internal/ui"
)

func TestHandleRoleAssignmentOracleEnablesImmediately(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	pm := provider.NewManager()
	var out bytes.Buffer
	app := newRoleTestApp(&out, pm, provider.Model{Provider: "anthropic", Name: "claude-sonnet-4-5"})

	if err := app.handleRoleAssignment("oracle"); err != nil {
		t.Fatalf("handleRoleAssignment returned error: %v", err)
	}
	if app.modelPicker != nil {
		t.Fatal("model picker should close after oracle assignment")
	}
	if app.cfg.OracleProvider != "anthropic" || app.cfg.OracleModel != "claude-sonnet-4-5" || !app.cfg.OracleEnabled {
		t.Fatalf("app config after oracle assignment = %+v", app.cfg)
	}
	ocfg := app.oracle.Config()
	if ocfg.Provider != "anthropic" || ocfg.Model != "claude-sonnet-4-5" || !ocfg.Enabled {
		t.Fatalf("oracle config after assignment = %+v", ocfg)
	}
	if got := out.String(); !strings.Contains(got, "Oracle enabled with anthropic:claude-sonnet-4-5.") {
		t.Fatalf("output did not report immediate enablement: %q", got)
	}
}

func TestHandleRoleAssignmentOracleAcceptsNumericChoice(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	pm := provider.NewManager()
	var out bytes.Buffer
	app := newRoleTestApp(&out, pm, provider.Model{Provider: "p", Name: "m"})
	if err := app.handleRoleAssignment("2"); err != nil {
		t.Fatalf("numeric oracle role failed: %v", err)
	}
	if !app.cfg.OracleEnabled || app.cfg.OracleProvider != "p" || app.cfg.OracleModel != "m" {
		t.Fatalf("numeric oracle assignment config = %+v", app.cfg)
	}
}

func TestHandleRoleAssignmentDefaultDoesNotEnableOracle(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	pm := provider.NewManager()
	var out bytes.Buffer
	app := newRoleTestApp(&out, pm, provider.Model{Provider: "anthropic", Name: "claude-sonnet-4-5"})

	if err := app.handleRoleAssignment("default"); err != nil {
		t.Fatalf("handleRoleAssignment returned error: %v", err)
	}
	if app.modelPicker != nil {
		t.Fatal("model picker should close after default assignment")
	}
	if app.cfg.ActiveProvider != "anthropic" || app.cfg.ActiveModel != "claude-sonnet-4-5" {
		t.Fatalf("active model after default assignment = %s:%s", app.cfg.ActiveProvider, app.cfg.ActiveModel)
	}
	if app.cfg.OracleEnabled || app.cfg.OracleProvider != "" || app.cfg.OracleModel != "" {
		t.Fatalf("default assignment should not configure oracle: %+v", app.cfg)
	}
}

func TestHandleRoleAssignmentDefaultAcceptsNumericChoice(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	pm := provider.NewManager()
	var out bytes.Buffer
	app := newRoleTestApp(&out, pm, provider.Model{Provider: "p", Name: "m"})
	if err := app.handleRoleAssignment("1"); err != nil {
		t.Fatalf("numeric default role failed: %v", err)
	}
	if app.cfg.ActiveProvider != "p" || app.cfg.ActiveModel != "m" {
		t.Fatalf("numeric default assignment config = %+v", app.cfg)
	}
}

func TestHandleRoleAssignmentCancelClosesPicker(t *testing.T) {
	var out bytes.Buffer
	app := newRoleTestApp(&out, provider.NewManager(), provider.Model{Provider: "p", Name: "m"})
	if err := app.handleRoleAssignment("/cancel"); err != nil {
		t.Fatalf("cancel failed: %v", err)
	}
	if app.modelPicker != nil {
		t.Fatal("cancel should close picker")
	}
	if !strings.Contains(out.String(), "role assignment canceled") {
		t.Fatalf("cancel output = %q", out.String())
	}
}

func TestHandleRoleAssignmentRejectsUnknownRole(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	app := newRoleTestApp(nil, provider.NewManager(), provider.Model{Provider: "p", Name: "m"})
	if err := app.handleRoleAssignment("designer"); err == nil {
		t.Fatal("expected unknown role to fail")
	}
}

func TestHandleModelPickerInputSelectionPromptsForRole(t *testing.T) {
	var out bytes.Buffer
	app := &App{
		out: &out,
		ui:  ui.NewRenderer(),
		modelPicker: &modelPicker{items: []provider.Model{
			{Provider: "p", Name: "m"},
		}},
	}
	if err := app.handleModelPickerInput("1"); err != nil {
		t.Fatalf("selection failed: %v", err)
	}
	if !app.modelPicker.assignRole || app.modelPicker.selected.Provider != "p" || app.modelPicker.selected.Name != "m" {
		t.Fatalf("model picker did not enter role assignment: %+v", app.modelPicker)
	}
	if !strings.Contains(out.String(), "Assign p:m to which role?") {
		t.Fatalf("role prompt output = %q", out.String())
	}
}

func TestHandleModelPickerInputRoleModeDelegates(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	pm := provider.NewManager()
	var out bytes.Buffer
	app := newRoleTestApp(&out, pm, provider.Model{Provider: "p", Name: "m"})
	if err := app.handleModelPickerInput("oracle"); err != nil {
		t.Fatalf("role mode delegation failed: %v", err)
	}
	if !app.cfg.OracleEnabled {
		t.Fatal("role mode should assign oracle")
	}
}

func TestHandleModelPickerInputSelectionOutOfRange(t *testing.T) {
	app := &App{modelPicker: &modelPicker{items: []provider.Model{{Provider: "p", Name: "m"}}}}
	if err := app.handleModelPickerInput("2"); err == nil {
		t.Fatal("expected out-of-range selection to fail")
	}
}

func TestHandleOracleCommandRequiresInitializedOracle(t *testing.T) {
	app := &App{}
	if err := app.handleOracleCommand([]string{"/oracle", "status"}); err == nil {
		t.Fatal("expected uninitialized oracle command to fail")
	}
}

func TestHandleOracleCommandOnRequiresModel(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	pm := provider.NewManager()
	app := &App{
		cfg:       config.Default(),
		providers: pm,
		oracle:    oracle.New(oracle.Config{}, pm),
	}
	if err := app.handleOracleCommand([]string{"/oracle", "on"}); err == nil {
		t.Fatal("expected /oracle on without model to fail")
	}
}

func TestHandleOracleCommandOnPersistsEnabled(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	pm := provider.NewManager()
	var out bytes.Buffer
	app := &App{
		out:       &out,
		cfg:       config.UserConfig{OracleProvider: "p", OracleModel: "m"},
		providers: pm,
		oracle:    oracle.New(oracle.Config{Provider: "p", Model: "m"}, pm),
	}
	if err := app.handleOracleCommand([]string{"/oracle", "on"}); err != nil {
		t.Fatalf("/oracle on failed: %v", err)
	}
	if !app.cfg.OracleEnabled || !app.oracle.Config().Enabled {
		t.Fatalf("/oracle on did not enable: app=%+v oracle=%+v", app.cfg, app.oracle.Config())
	}
}

func TestHandleOracleCommandOffPersistsDisabled(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	pm := provider.NewManager()
	var out bytes.Buffer
	app := &App{
		out: &out,
		cfg: config.UserConfig{
			OracleProvider: "anthropic",
			OracleModel:    "claude-sonnet-4-5",
			OracleEnabled:  true,
		},
		providers: pm,
		oracle: oracle.New(oracle.Config{
			Provider: "anthropic",
			Model:    "claude-sonnet-4-5",
			Enabled:  true,
		}, pm),
	}
	if err := app.handleOracleCommand([]string{"/oracle", "off"}); err != nil {
		t.Fatalf("/oracle off failed: %v", err)
	}
	if app.cfg.OracleEnabled || app.oracle.Config().Enabled {
		t.Fatalf("oracle should be disabled after /oracle off: app=%+v oracle=%+v", app.cfg, app.oracle.Config())
	}
}

func TestHandleOracleCommandStatusPrintsStatus(t *testing.T) {
	var out bytes.Buffer
	pm := provider.NewManager()
	app := &App{
		out:    &out,
		oracle: oracle.New(oracle.Config{Enabled: true, Provider: "p", Model: "m"}, pm),
	}
	if err := app.handleOracleCommand([]string{"/oracle", "status"}); err != nil {
		t.Fatalf("status failed: %v", err)
	}
	if !strings.Contains(out.String(), "oracle: on (p/m)") {
		t.Fatalf("status output = %q", out.String())
	}
}

func TestHandleOracleCommandNoArgsPrintsStatus(t *testing.T) {
	var out bytes.Buffer
	pm := provider.NewManager()
	app := &App{out: &out, oracle: oracle.New(oracle.Config{}, pm)}
	if err := app.handleOracleCommand([]string{"/oracle"}); err != nil {
		t.Fatalf("no-arg status failed: %v", err)
	}
	if !strings.Contains(out.String(), "oracle: off") {
		t.Fatalf("no-arg status output = %q", out.String())
	}
}

func TestHandleOracleCommandRejectsUnknownSubcommand(t *testing.T) {
	app := &App{oracle: oracle.New(oracle.Config{}, provider.NewManager())}
	if err := app.handleOracleCommand([]string{"/oracle", "maybe"}); err == nil {
		t.Fatal("expected unknown oracle subcommand to fail")
	}
}

func TestOracleDeltaIncludesAssistantAndToolSummaries(t *testing.T) {
	delta := oracleDelta(agent.RunResult{
		Content: "final answer",
		Tools: []agent.ToolTrace{
			{Name: "file-read", Status: "success", Output: "read output"},
			{Name: "shell-exec", Status: "error", Output: "boom"},
		},
	}, 0)
	for _, want := range []string{
		"### Assistant",
		"final answer",
		"### Tools",
		"- file-read [success]: read output",
		"- shell-exec [error]: boom",
	} {
		if !strings.Contains(delta, want) {
			t.Fatalf("oracleDelta missing %q in:\n%s", want, delta)
		}
	}
}

func TestOracleDeltaOnlyTools(t *testing.T) {
	delta := oracleDelta(agent.RunResult{Tools: []agent.ToolTrace{{Name: "grep", Status: "success"}}}, 0)
	if strings.Contains(delta, "### Assistant") || !strings.Contains(delta, "### Tools") {
		t.Fatalf("tool-only delta = %q", delta)
	}
}

func TestOracleDeltaToolWithoutStatus(t *testing.T) {
	delta := oracleDelta(agent.RunResult{Tools: []agent.ToolTrace{{Name: "grep"}}}, 0)
	if delta != "### Tools\n- grep" {
		t.Fatalf("delta for tool without status = %q", delta)
	}
}

func TestOracleDeltaReturnsEmptyForEmptyResult(t *testing.T) {
	if got := oracleDelta(agent.RunResult{}, 0); got != "" {
		t.Fatalf("oracleDelta(empty) = %q, want empty", got)
	}
}

func TestCompactOracleOutputTruncatesAndFlattens(t *testing.T) {
	input := strings.Repeat("a", 350) + "\n" + strings.Repeat("b", 20)
	got := compactOracleOutput(input)
	if strings.Contains(got, "\n") {
		t.Fatalf("compactOracleOutput should flatten whitespace: %q", got)
	}
	if len(got) != 303 || !strings.HasSuffix(got, "...") {
		t.Fatalf("compactOracleOutput length/suffix = %d/%q", len(got), got[len(got)-3:])
	}
}

func TestCompactOracleOutputLeavesShortTextUnchangedExceptWhitespace(t *testing.T) {
	if got := compactOracleOutput("hello\nworld"); got != "hello world" {
		t.Fatalf("compactOracleOutput short = %q", got)
	}
}

func TestTruncateHeadTailDoesNotTruncateShort(t *testing.T) {
	got := truncateHeadTail("short", 1000)
	if got != "short" {
		t.Fatalf("truncateHeadTail short = %q", got)
	}
}

func TestTruncateHeadTailPreservesHeadAndTail(t *testing.T) {
	body := "AAAAA" + strings.Repeat("x", 200) + "BBBBB"
	got := truncateHeadTail(body, 50)
	if !strings.HasPrefix(got, "AAAAA") {
		t.Fatalf("truncateHeadTail should preserve head, got: %q", got)
	}
	if !strings.HasSuffix(got, "BBBBB") {
		t.Fatalf("truncateHeadTail should preserve tail, got: %q", got)
	}
	if !strings.Contains(got, "truncated") {
		t.Fatalf("truncateHeadTail should include truncation marker, got: %q", got)
	}
}

func TestOracleDeltaWithTruncation(t *testing.T) {
	// Build content where a unique sentinel sits in the middle, beyond
	// the head portion but before the tail portion.
	middleSentinel := "<<<UNIQUE_MIDDLE_SENTINEL>>>"
	longContent := "HEAD " + strings.Repeat("padding ", 300) + " " + middleSentinel + " " + strings.Repeat("padding ", 300) + " TAIL"
	delta := oracleDelta(agent.RunResult{
		Content: longContent,
		Tools:   []agent.ToolTrace{{Name: "test", Status: "ok", Output: "done"}},
	}, 200)
	if delta == "" {
		t.Fatal("oracleDelta with truncation should not be empty")
	}
	if !strings.Contains(delta, "HEAD") {
		t.Fatal("oracleDelta truncation should preserve head content")
	}
	if !strings.Contains(delta, "TAIL") {
		t.Fatal("oracleDelta truncation should preserve tail content")
	}
	if strings.Contains(delta, middleSentinel) {
		t.Fatal("oracleDelta truncation should remove middle sentinel content")
	}
	if !strings.Contains(delta, "truncated") {
		t.Fatal("oracleDelta truncation should include truncation marker")
	}
	if len([]rune(delta)) > 200 {
		t.Fatalf("oracleDelta truncated delta length = %d, want <= 200", len([]rune(delta)))
	}
}

func TestDeliverOracleAdviceDropsOldGenerationAfterDisable(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	var out bytes.Buffer
	pm := provider.NewManager()
	app := &App{
		out:       &out,
		cfg:       config.UserConfig{OracleProvider: "p", OracleModel: "m", OracleEnabled: true},
		providers: pm,
		oracle:    oracle.New(oracle.Config{Provider: "p", Model: "m", Enabled: true}, pm),
		ui:        ui.NewRenderer(),
	}

	oldGen := app.oracleSnapshot()
	if err := app.updateOracleLifecycle(func(cfg *config.UserConfig) error {
		cfg.OracleEnabled = false
		return nil
	}, func() { app.oracle.SetEnabled(false) }); err != nil {
		t.Fatalf("disable oracle: %v", err)
	}
	app.deliverOracleAdvice(oldGen, &oracle.Advice{Note: "stale advice", Severity: oracle.SeverityConcern})

	if got := out.String(); got != "" {
		t.Fatalf("stale oracle advice was printed after disable: %q", got)
	}
}

func newRoleTestApp(out *bytes.Buffer, pm *provider.Manager, selected provider.Model) *App {
	if out == nil {
		out = &bytes.Buffer{}
	}
	return &App{
		out:       out,
		cfg:       config.Default(),
		providers: pm,
		oracle:    oracle.New(oracle.Config{}, pm),
		ui:        ui.NewRenderer(),
		mode:      ModePlanning,
		modelPicker: &modelPicker{
			assignRole: true,
			selected:   selected,
		},
	}
}

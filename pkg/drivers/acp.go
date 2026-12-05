package drivers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/duinch-ai/agent-runtime/pkg/process"
	"github.com/duinch-ai/agent-runtime/pkg/skills"
	"github.com/duinch-ai/agent-runtime/pkg/types"
)

const (
	acpProtocolVersion = 1
	acpAuthRequired    = -32000
	AcpDefaultModel    = "default"
)

type AcpClientInfo struct {
	Name    string `json:"name"`
	Title   string `json:"title"`
	Version string `json:"version"`
}

type AcpAgent struct {
	Name         string
	Args         []string
	LoginCommand string
	HttpMcp      bool
	WorkingMode  string
}

type AcpSignedOutError struct {
	Message string
}

func (e *AcpSignedOutError) Error() string { return e.Message }

type AcpConnection struct {
	*process.JsonRpcProcess
}

func StartAcpConnection(binaryPath string, agent AcpAgent, cwd string, env map[string]string, handlers process.JsonRpcHandlers) (*AcpConnection, error) {
	rpc, err := process.StartJsonRpcProcess(binaryPath, agent.Args, cwd, env, agent.Name, handlers)
	if err != nil {
		return nil, err
	}
	return &AcpConnection{JsonRpcProcess: rpc}, nil
}

func (c *AcpConnection) Initialize(ctx context.Context, clientInfo AcpClientInfo, timeout time.Duration) (map[string]any, error) {
	res, err := c.Request(ctx, "initialize", map[string]any{
		"protocolVersion": acpProtocolVersion,
		"clientCapabilities": map[string]any{
			"fs":       map[string]bool{"readTextFile": false, "writeTextFile": false},
			"terminal": false,
		},
		"clientInfo": clientInfo,
	}, timeout)
	if err != nil {
		return nil, err
	}
	if types.AsInt(res["protocolVersion"]) != acpProtocolVersion {
		return nil, &types.CompatibilityError{
			Detail:     fmt.Sprintf("%s speaks Agent Client Protocol version %v; expected version %d.", c.Name, res["protocolVersion"], acpProtocolVersion),
			Capability: "Agent Client Protocol version 1",
		}
	}
	caps := types.AsRecord(res["agentCapabilities"])
	if caps == nil {
		caps = map[string]any{}
	}
	return caps, nil
}

type acpChoiceValue struct {
	Value string
	Name  string
}

type acpChoice struct {
	ConfigID string
	Current  string
	Values   []acpChoiceValue
}

type AcpChoices struct {
	Model   *acpChoice
	Thought *acpChoice
	Mode    *acpChoice
}

func ParseAcpChoices(session map[string]any) AcpChoices {
	var choices AcpChoices
	if opts, ok := session["configOptions"].([]any); ok {
		for _, raw := range opts {
			opt := types.AsRecord(raw)
			if opt == nil || types.AsString(opt["type"]) != "select" {
				continue
			}
			id := types.AsString(opt["id"])
			if id == "" {
				continue
			}
			c := &acpChoice{
				ConfigID: id,
				Current:  types.AsString(opt["currentValue"]),
				Values:   selectValues(opt["options"]),
			}
			switch types.AsString(opt["category"]) {
			case "model":
				if choices.Model == nil {
					choices.Model = c
				}
			case "thought_level":
				if choices.Thought == nil {
					choices.Thought = c
				}
			case "mode":
				if choices.Mode == nil {
					choices.Mode = c
				}
			}
		}
	}
	if choices.Model == nil {
		if models := types.AsRecord(session["models"]); models != nil {
			if avail, ok := models["availableModels"].([]any); ok {
				c := &acpChoice{Current: types.AsString(models["currentModelId"])}
				for _, raw := range avail {
					if m := types.AsRecord(raw); m != nil {
						if mid := types.AsString(m["modelId"]); mid != "" {
							name := types.AsString(m["name"])
							if name == "" {
								name = mid
							}
							c.Values = append(c.Values, acpChoiceValue{Value: mid, Name: name})
						}
					}
				}
				choices.Model = c
			}
		}
	}
	if choices.Mode == nil {
		if modes := types.AsRecord(session["modes"]); modes != nil {
			if avail, ok := modes["availableModes"].([]any); ok {
				c := &acpChoice{Current: types.AsString(modes["currentModeId"])}
				for _, raw := range avail {
					if m := types.AsRecord(raw); m != nil {
						if mid := types.AsString(m["id"]); mid != "" {
							name := types.AsString(m["name"])
							if name == "" {
								name = mid
							}
							c.Values = append(c.Values, acpChoiceValue{Value: mid, Name: name})
						}
					}
				}
				choices.Mode = c
			}
		}
	}
	return choices
}

func selectValues(raw any) []acpChoiceValue {
	arr, ok := raw.([]any)
	if !ok {
		return nil
	}
	var out []acpChoiceValue
	for _, entry := range arr {
		item := types.AsRecord(entry)
		if item == nil {
			continue
		}
		if sub, ok := item["options"].([]any); ok {
			out = append(out, selectValues(sub)...)
			continue
		}
		if val := types.AsString(item["value"]); val != "" {
			name := types.AsString(item["name"])
			if name == "" {
				name = val
			}
			out = append(out, acpChoiceValue{Value: val, Name: name})
		}
	}
	return out
}

var planModeRe = regexp.MustCompile(`(?i)^(?:plan|read-?only)$`)

func planningMode(mode *acpChoice) string {
	if mode == nil {
		return ""
	}
	for _, v := range mode.Values {
		if planModeRe.MatchString(v.Value) || planModeRe.MatchString(v.Name) {
			return v.Value
		}
	}
	return ""
}

func defaultWorkingMode(mode *acpChoice) string {
	if mode == nil {
		return ""
	}
	plan := planningMode(mode)
	if mode.Current != "" && mode.Current != plan {
		return mode.Current
	}
	for _, v := range mode.Values {
		if v.Value != plan {
			return v.Value
		}
	}
	return ""
}

func updateChoices(prev AcpChoices, update map[string]any) AcpChoices {
	next := ParseAcpChoices(update)
	if next.Model == nil && prev.Model != nil && prev.Model.ConfigID == "" {
		next.Model = prev.Model
	}
	if next.Thought == nil && prev.Thought != nil && prev.Thought.ConfigID == "" {
		next.Thought = prev.Thought
	}
	if next.Mode == nil && prev.Mode != nil && prev.Mode.ConfigID == "" {
		next.Mode = prev.Mode
	}
	return next
}

func levelsByModel(models []acpChoiceValue, levels []string, session map[string]any) map[string][]string {
	variants := make(map[string]bool)
	if mObj := types.AsRecord(session["models"]); mObj != nil {
		if listed, ok := mObj["availableModels"].([]any); ok {
			for _, raw := range listed {
				if m := types.AsRecord(raw); m != nil {
					if id := types.AsString(m["modelId"]); id != "" {
						variants[id] = true
					}
				}
			}
		}
	}
	offered := make(map[string][]string, len(models))
	anyFound := false
	for _, m := range models {
		var matched []string
		for _, lvl := range levels {
			if variants[m.Value+"-"+lvl] {
				matched = append(matched, lvl)
			}
		}
		if len(matched) > 0 {
			anyFound = true
		}
		offered[m.Value] = matched
	}
	if !anyFound {
		for _, m := range models {
			offered[m.Value] = levels
		}
		return offered
	}
	for _, m := range models {
		if len(offered[m.Value]) == 0 && !variants[m.Value] {
			offered[m.Value] = levels
		}
	}
	return offered
}

type ProbedAcpModel struct {
	ID     string
	Name   string
	Levels []string
}

type ProbedAcpResult struct {
	Models    []ProbedAcpModel
	SignedOut bool
}

func ProbeAcpModels(
	ctx context.Context,
	binaryPath string,
	agent AcpAgent,
	env map[string]string,
	directory string,
	clientInfo AcpClientInfo,
	timeout time.Duration,
) (ProbedAcpResult, error) {
	conn, err := StartAcpConnection(binaryPath, agent, directory, env, process.JsonRpcHandlers{})
	if err != nil {
		return ProbedAcpResult{}, err
	}
	defer func() { _ = conn.Stop() }()

	if _, err := conn.Initialize(ctx, clientInfo, timeout); err != nil {
		return ProbedAcpResult{}, err
	}
	session, err := conn.Request(ctx, "session/new", map[string]any{
		"cwd":        directory,
		"mcpServers": []any{},
	}, timeout)
	if err != nil {
		if code, ok := process.RPCErrorCode(err); ok && code == acpAuthRequired {
			return ProbedAcpResult{SignedOut: true}, nil
		}
		return ProbedAcpResult{}, err
	}
	choices := ParseAcpChoices(session)
	var levels []string
	if choices.Thought != nil {
		for _, v := range choices.Thought.Values {
			levels = append(levels, v.Value)
		}
	}
	var values []acpChoiceValue
	if choices.Model != nil {
		values = choices.Model.Values
	}
	var byModel map[string][]string
	if choices.Model != nil && choices.Model.ConfigID != "" {
		byModel = levelsByModel(values, levels, session)
	}
	if len(values) == 0 {
		return ProbedAcpResult{
			Models: []ProbedAcpModel{{ID: AcpDefaultModel, Name: agent.Name, Levels: levels}},
		}, nil
	}
	models := make([]ProbedAcpModel, 0, len(values))
	for _, v := range values {
		lvls := levels
		if byModel != nil {
			lvls = byModel[v.Value]
		}
		models = append(models, ProbedAcpModel{ID: v.Value, Name: v.Name, Levels: lvls})
	}
	return ProbedAcpResult{Models: models}, nil
}

type acpCall struct {
	id        string
	name      string
	title     string
	kind      string
	status    string
	rawInput  any
	rawOutput any
	locations []string
	content   []any
	announced bool
	bridged   bool
	finished  bool
}

type acpTurn struct {
	ctx         context.Context
	sink        types.NativeTurnSink
	readOnly    bool
	calls       map[string]*acpCall
	bridgeCards map[string]bool
	segment     int
	open        map[string]bool
}

type acpState struct {
	conn         *AcpConnection
	sessionID    string
	capabilities map[string]any
	choices      AcpChoices
	workingMode  string
	lifetimeCtx  context.Context
	lifetimeStop context.CancelFunc
	instruct     string // "new" | "again" | ""
	listSkills   bool
	reported     bool
}

type AcpDriver struct {
	ctx          types.DriverContext
	agent        AcpAgent
	mu           sync.Mutex
	state        *acpState
	connecting   *AcpConnection
	turn         *acpTurn
	loading      bool
	sessionID    string
	stagedOnce   sync.Once
	stagedSkills []string
}

func NewAcpDriver(ctx types.DriverContext, agent AcpAgent) *AcpDriver {
	return &AcpDriver{
		ctx:       ctx,
		agent:     agent,
		sessionID: ctx.Resume,
	}
}

func (d *AcpDriver) RunTurn(ctx context.Context, input types.NativeTurnInput, sink types.NativeTurnSink) (types.NativeTurnOutcome, error) {
	turn := &acpTurn{
		ctx:         ctx,
		sink:        sink,
		readOnly:    input.ReadOnly,
		calls:       make(map[string]*acpCall),
		bridgeCards: make(map[string]bool),
		open:        make(map[string]bool),
	}
	d.mu.Lock()
	d.turn = turn
	d.mu.Unlock()
	defer func() {
		d.mu.Lock()
		if d.turn == turn {
			d.turn = nil
		}
		d.mu.Unlock()
	}()

	state, err := d.ready(ctx)
	if err != nil {
		d.closeText(turn)
		if types.IsNativeSessionExpired(err) {
			return types.NativeTurnOutcome{}, err
		}
		if ctx.Err() != nil {
			return types.NativeTurnOutcome{Status: "aborted"}, nil
		}
		return types.NativeTurnOutcome{Status: "failed", Error: err.Error()}, nil
	}
	if !state.reported {
		state.reported = true
		sink.NativeSession(state.sessionID)
	}
	if ctx.Err() != nil {
		return types.NativeTurnOutcome{Status: "aborted"}, nil
	}
	d.setMode(ctx, state, input.ReadOnly)
	prompt := d.buildPrompt(state, input)
	if ctx.Err() != nil {
		return types.NativeTurnOutcome{Status: "aborted"}, nil
	}
	state.instruct = ""
	state.listSkills = false

	resp, err := state.conn.Request(ctx, "session/prompt", map[string]any{
		"sessionId": state.sessionID,
		"prompt":    prompt,
	}, 0)
	d.closeText(turn)
	if err != nil {
		if ctx.Err() != nil {
			_ = d.Interrupt(context.Background())
			return types.NativeTurnOutcome{Status: "aborted", Resumable: true}, nil
		}
		return types.NativeTurnOutcome{Status: "failed", Error: err.Error()}, nil
	}
	if usage := types.AsRecord(resp["usage"]); usage != nil {
		sink.Spent(types.NativeUsage{
			Input:      nonNeg(types.AsInt(usage["inputTokens"])),
			Output:     nonNeg(types.AsInt(usage["outputTokens"])),
			CacheRead:  nonNeg(types.AsInt(usage["cachedReadTokens"])),
			CacheWrite: nonNeg(types.AsInt(usage["cachedWriteTokens"])),
		})
	}
	switch types.AsString(resp["stopReason"]) {
	case "cancelled":
		return types.NativeTurnOutcome{Status: "aborted", Resumable: true}, nil
	case "refusal":
		return types.NativeTurnOutcome{Status: "failed", Error: d.agent.Name + " refused to continue this request"}, nil
	default:
		if ctx.Err() != nil {
			return types.NativeTurnOutcome{Status: "aborted", Resumable: true}, nil
		}
		return types.NativeTurnOutcome{Status: "completed"}, nil
	}
}

func (d *AcpDriver) Interrupt(_ context.Context) error {
	d.mu.Lock()
	state := d.state
	turn := d.turn
	d.mu.Unlock()
	if state == nil || turn == nil {
		return nil
	}
	_ = state.conn.Notify("session/cancel", map[string]any{"sessionId": state.sessionID})
	return nil
}

func (d *AcpDriver) Dispose(_ context.Context) error {
	d.mu.Lock()
	conn := d.connecting
	state := d.state
	d.state = nil
	d.mu.Unlock()
	if conn != nil {
		_ = conn.Stop()
	}
	if state != nil {
		state.lifetimeStop()
		return state.conn.Stop()
	}
	return nil
}

func (d *AcpDriver) ready(ctx context.Context) (*acpState, error) {
	d.mu.Lock()
	if d.state != nil && d.state.conn.Proc.Running() {
		s := d.state
		d.mu.Unlock()
		return s, nil
	}
	d.mu.Unlock()
	return d.start(ctx)
}

func (d *AcpDriver) start(ctx context.Context) (*acpState, error) {
	lifetimeCtx, lifetimeStop := context.WithCancel(context.Background())
	var conn *AcpConnection
	var err error
	conn, err = StartAcpConnection(d.ctx.BinaryPath, d.agent, d.ctx.WorkspacePath, d.ctx.Env, process.JsonRpcHandlers{
		ProcessDirectory: d.ctx.ProcessDirectory,
		Notification:     d.onNotification,
		Request: func(method string, params map[string]any, _ any) (any, error) {
			return d.onRequest(method, params)
		},
		Exit: func(_ string) {
			lifetimeStop()
			d.mu.Lock()
			if d.state != nil && d.state.conn == conn {
				d.state = nil
			}
			d.mu.Unlock()
		},
	})
	if err != nil {
		lifetimeStop()
		return nil, err
	}
	d.mu.Lock()
	d.connecting = conn
	d.mu.Unlock()
	defer func() {
		d.mu.Lock()
		if d.connecting == conn {
			d.connecting = nil
		}
		d.mu.Unlock()
	}()

	cleanup := func() {
		lifetimeStop()
		_ = conn.Stop()
	}

	caps, err := conn.Initialize(ctx, AcpClientInfo{
		Name:    d.ctx.Host.AppID,
		Title:   d.ctx.Host.AppName,
		Version: d.ctx.Host.AppVersion,
	}, process.DefaultRPCTimeout)
	if err != nil {
		cleanup()
		return nil, err
	}

	mcpCaps := types.AsRecord(caps["mcpCapabilities"])
	mcpHTTP, _ := mcpCaps["http"].(bool)
	mcpServers := []any{}
	if (mcpHTTP || d.agent.HttpMcp) && d.ctx.HttpBridge != nil {
		reg, err := d.ctx.HttpBridge(types.HttpBridgeHandlers{
			Ctx:     lifetimeCtx,
			ListAll: true,
			Active: func() bool {
				d.mu.Lock()
				t := d.turn
				d.mu.Unlock()
				return t != nil && t.ctx.Err() == nil
			},
			CallCtx: func() context.Context {
				d.mu.Lock()
				t := d.turn
				d.mu.Unlock()
				if t != nil {
					return t.ctx
				}
				return lifetimeCtx
			},
			OnStart: d.onBridgeStarted,
			Observe: d.onBridged,
		})
		if err != nil {
			cleanup()
			return nil, err
		}
		mcpServers = append(mcpServers, map[string]any{
			"type": "http",
			"name": d.ctx.Bridge.ServerName(),
			"url":  reg.URL,
			"headers": []map[string]string{
				{"name": "Authorization", "value": "Bearer " + reg.Token},
			},
		})
	}

	d.mu.Lock()
	resume := d.sessionID
	d.mu.Unlock()

	var session map[string]any
	var sessionID string
	if resume != "" {
		sessCaps := types.AsRecord(caps["sessionCapabilities"])
		loadSess, _ := caps["loadSession"].(bool)
		method := ""
		if loadSess {
			method = "session/load"
		} else if types.AsRecord(sessCaps["resume"]) != nil {
			method = "session/resume"
		}
		if method == "" {
			cleanup()
			return nil, &types.NativeSessionExpiredError{Message: d.agent.Name + " cannot continue an earlier session"}
		}
		d.mu.Lock()
		d.loading = true
		d.mu.Unlock()
		session, err = conn.Request(ctx, method, map[string]any{
			"sessionId":  resume,
			"cwd":        d.ctx.WorkspacePath,
			"mcpServers": mcpServers,
		}, process.DefaultRPCTimeout)
		d.mu.Lock()
		d.loading = false
		d.mu.Unlock()
		if err != nil {
			cleanup()
			if code, ok := process.RPCErrorCode(err); ok && code == acpAuthRequired {
				return nil, d.signedOutError()
			}
			return nil, &types.NativeSessionExpiredError{Message: err.Error()}
		}
		sessionID = resume
	} else {
		session, err = conn.Request(ctx, "session/new", map[string]any{
			"cwd":        d.ctx.WorkspacePath,
			"mcpServers": mcpServers,
		}, process.DefaultRPCTimeout)
		if err != nil {
			cleanup()
			if code, ok := process.RPCErrorCode(err); ok && code == acpAuthRequired {
				return nil, d.signedOutError()
			}
			return nil, err
		}
		sessionID = types.AsString(session["sessionId"])
		if sessionID == "" {
			cleanup()
			return nil, errors.New(d.agent.Name + " did not start a session")
		}
	}

	choices := ParseAcpChoices(session)
	workingMode := defaultWorkingMode(choices.Mode)
	if d.agent.WorkingMode != "" && choices.Mode != nil {
		for _, v := range choices.Mode.Values {
			if v.Value == d.agent.WorkingMode {
				workingMode = d.agent.WorkingMode
				break
			}
		}
	}
	instruct := "new"
	if resume != "" {
		instruct = "again"
	}
	state := &acpState{
		conn:         conn,
		sessionID:    sessionID,
		capabilities: caps,
		choices:      choices,
		workingMode:  workingMode,
		lifetimeCtx:  lifetimeCtx,
		lifetimeStop: lifetimeStop,
		instruct:     instruct,
		listSkills:   true,
	}

	_ = d.choose(ctx, state, "model", d.ctx.Model, "session/set_model", "modelId")
	if d.ctx.ReasoningLevel != "" {
		_ = d.choose(ctx, state, "thought", d.ctx.ReasoningLevel, "", "")
	}

	d.mu.Lock()
	d.sessionID = sessionID
	d.state = state
	d.mu.Unlock()
	return state, nil
}

func (d *AcpDriver) signedOutError() error {
	msg := d.agent.Name + " is not signed in."
	if d.agent.LoginCommand != "" {
		msg += fmt.Sprintf(" Run `%s` in a terminal.", d.agent.LoginCommand)
	}
	return &AcpSignedOutError{Message: msg}
}

func (d *AcpDriver) choose(ctx context.Context, state *acpState, key, value, method, field string) error {
	var choice *acpChoice
	switch key {
	case "model":
		choice = state.choices.Model
	case "thought":
		choice = state.choices.Thought
	case "mode":
		choice = state.choices.Mode
	}
	if choice == nil || choice.Current == value {
		return nil
	}
	found := false
	for _, v := range choice.Values {
		if v.Value == value {
			found = true
			break
		}
	}
	if !found {
		return nil
	}
	if choice.ConfigID != "" {
		ans, err := state.conn.Request(ctx, "session/set_config_option", map[string]any{
			"sessionId": state.sessionID,
			"configId":  choice.ConfigID,
			"value":     value,
		}, process.DefaultRPCTimeout)
		if err != nil {
			return err
		}
		if _, ok := ans["configOptions"].([]any); ok {
			state.choices = updateChoices(state.choices, ans)
		}
	} else if method != "" && field != "" {
		if _, err := state.conn.Request(ctx, method, map[string]any{
			"sessionId": state.sessionID,
			field:       value,
		}, process.DefaultRPCTimeout); err != nil {
			return err
		}
	} else {
		return nil
	}
	switch key {
	case "model":
		if state.choices.Model != nil {
			state.choices.Model.Current = value
		}
	case "thought":
		if state.choices.Thought != nil {
			state.choices.Thought.Current = value
		}
	case "mode":
		if state.choices.Mode != nil {
			state.choices.Mode.Current = value
		}
	}
	return nil
}

func (d *AcpDriver) setMode(ctx context.Context, state *acpState, readOnly bool) {
	target := state.workingMode
	if readOnly {
		target = planningMode(state.choices.Mode)
	}
	if target == "" {
		return
	}
	_ = d.choose(ctx, state, "mode", target, "session/set_mode", "modeId")
}

func (d *AcpDriver) buildPrompt(state *acpState, input types.NativeTurnInput) []any {
	prompt := []any{}
	root := filepath.Join(d.ctx.PrivateDirectory, "skills")
	d.stagedOnce.Do(func() {
		if d.ctx.Sealed == nil && len(d.ctx.SkillDirectories) > 0 {
			if st, err := skills.StageSkills(d.ctx.SkillDirectories, root); err == nil {
				d.stagedSkills = st
			}
		}
	})
	listed := ""
	if len(d.stagedSkills) > 0 {
		var lines []string
		for _, name := range d.stagedSkills {
			lines = append(lines, fmt.Sprintf("- %s: %s", name, filepath.Join(root, name, "SKILL.md")))
		}
		listed = "Skills you can read when a request calls for one:\n" + strings.Join(lines, "\n")
	}
	if state.instruct != "" && (d.ctx.Instructions != "" || listed != "") {
		tag := d.ctx.Host.AppID + "-instructions"
		body := d.ctx.Instructions
		if listed != "" {
			if body != "" {
				body += "\n\n"
			}
			body += listed
		}
		suffix := ""
		if state.instruct == "again" {
			suffix = "\n(These instructions replace any given earlier in this session.)"
		}
		prompt = append(prompt, map[string]any{
			"type": "text",
			"text": fmt.Sprintf("<%s>\n%s\n</%s>%s", tag, body, tag, suffix),
		})
	} else if state.listSkills && listed != "" {
		prompt = append(prompt, map[string]any{
			"type": "text",
			"text": listed + "\n(These paths replace any given earlier in this session.)",
		})
	}
	var named []string
	for _, s := range input.Skills {
		if slices.Contains(d.stagedSkills, s) {
			named = append(named, fmt.Sprintf("- %s", filepath.Join(root, s, "SKILL.md")))
		}
	}
	if len(named) > 0 {
		prompt = append(prompt, map[string]any{
			"type": "text",
			"text": "Read and follow these Skills for this request:\n" + strings.Join(named, "\n"),
		})
	}
	if input.ReadOnly && planningMode(state.choices.Mode) == "" {
		prompt = append(prompt, map[string]any{
			"type": "text",
			"text": types.PlanningDenial + " Propose a plan in your reply; the user carries it out in a later turn.",
		})
	}
	prompt = append(prompt, map[string]any{"type": "text", "text": input.Text})
	promptCaps := types.AsRecord(state.capabilities["promptCapabilities"])
	supportsImg, _ := promptCaps["image"].(bool)
	if supportsImg {
		for _, img := range input.Images {
			prompt = append(prompt, map[string]any{
				"type":     "image",
				"data":     img.Data,
				"mimeType": img.MimeType,
			})
		}
	} else if len(input.Images) > 0 {
		noun := "s were"
		if len(input.Images) == 1 {
			noun = " was"
		}
		prompt = append(prompt, map[string]any{
			"type": "text",
			"text": fmt.Sprintf("(%d attached image%s left out: %s does not accept images.)", len(input.Images), noun, d.agent.Name),
		})
	}
	return prompt
}

func (d *AcpDriver) onNotification(method string, params map[string]any) {
	d.mu.Lock()
	if method != "session/update" || d.loading {
		d.mu.Unlock()
		return
	}
	state := d.state
	turn := d.turn
	expectedSID := d.sessionID
	if state != nil {
		expectedSID = state.sessionID
	}
	d.mu.Unlock()

	if types.AsString(params["sessionId"]) != expectedSID {
		return
	}
	update := types.AsRecord(params["update"])
	if update == nil {
		return
	}
	kind := types.AsString(update["sessionUpdate"])
	if kind == "config_option_update" && state != nil {
		if _, ok := update["configOptions"].([]any); ok {
			d.mu.Lock()
			state.choices = updateChoices(state.choices, update)
			d.mu.Unlock()
		}
		return
	}
	if kind == "current_mode_update" && state != nil && state.choices.Mode != nil {
		if mid := types.AsString(update["currentModeId"]); mid != "" {
			d.mu.Lock()
			state.choices.Mode.Current = mid
			d.mu.Unlock()
		}
		return
	}
	if turn == nil || turn.ctx.Err() != nil {
		return
	}
	switch kind {
	case "agent_message_chunk", "agent_thought_chunk":
		content := types.AsRecord(update["content"])
		if content == nil || types.AsString(content["type"]) != "text" {
			return
		}
		text, ok := content["text"].(string)
		if !ok {
			return
		}
		thinking := kind == "agent_thought_chunk"
		d.mu.Lock()
		prefix := "text"
		if thinking {
			prefix = "thought"
		}
		key := fmt.Sprintf("%s-%d", prefix, turn.segment)
		turn.open[key] = true
		d.mu.Unlock()
		if thinking {
			turn.sink.Thinking(key, text)
		} else {
			turn.sink.Text(key, text)
		}
	case "tool_call", "tool_call_update":
		d.handleToolCall(turn, update)
	case "usage_update":
		used := nonNeg(types.AsInt(update["used"]))
		size := nonNeg(types.AsInt(update["size"]))
		turn.sink.Usage(types.NativeUsage{}, size, used)
	}
}

func (d *AcpDriver) closeText(turn *acpTurn) {
	d.mu.Lock()
	keys := make([]string, 0, len(turn.open))
	for k := range turn.open {
		keys = append(keys, k)
	}
	clear(turn.open)
	d.mu.Unlock()
	for _, k := range keys {
		if strings.HasPrefix(k, "thought-") {
			turn.sink.ThinkingDone(k, nil)
		} else {
			turn.sink.TextDone(k, nil)
		}
	}
}

func (d *AcpDriver) mergeCall(turn *acpTurn, update map[string]any) *acpCall {
	id := types.AsString(update["toolCallId"])
	if id == "" {
		return nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	call, ok := turn.calls[id]
	if !ok {
		call = &acpCall{id: id}
		turn.calls[id] = call
	}
	if v := types.AsString(update["title"]); v != "" {
		call.title = v
	}
	if v := types.AsString(update["name"]); v != "" {
		call.name = v
	}
	if v := types.AsString(update["kind"]); v != "" {
		call.kind = v
	}
	if v := types.AsString(update["status"]); v != "" {
		call.status = v
	}
	if v, exists := update["rawInput"]; exists {
		call.rawInput = v
	}
	if v, exists := update["rawOutput"]; exists {
		call.rawOutput = v
	}
	if locs, ok := update["locations"].([]any); ok {
		call.locations = nil
		for _, raw := range locs {
			if lm := types.AsRecord(raw); lm != nil {
				if p := types.AsString(lm["path"]); p != "" {
					call.locations = append(call.locations, p)
				}
			}
		}
	}
	if content, ok := update["content"].([]any); ok {
		call.content = content
	}
	if !call.bridged && d.ctx.Bridge != nil {
		names := d.ctx.Bridge.Names()
		srv := d.ctx.Bridge.ServerName()
		if BridgedToolName(call.title, names, srv) != "" || (call.name != "" && BridgedToolName(call.name, names, srv) != "") {
			call.bridged = true
		}
	}
	return call
}

func (d *AcpDriver) announce(turn *acpTurn, call *acpCall) {
	d.mu.Lock()
	if call.announced || call.bridged {
		d.mu.Unlock()
		return
	}
	call.announced = true
	d.mu.Unlock()

	d.closeText(turn)
	d.mu.Lock()
	turn.segment++
	d.mu.Unlock()
	name, args := shownTool(call)
	turn.sink.ToolCall(call.id, name, args)
}

func (d *AcpDriver) handleToolCall(turn *acpTurn, update map[string]any) {
	call := d.mergeCall(turn, update)
	if call == nil || call.bridged || call.finished {
		return
	}
	done := call.status == "completed" || call.status == "failed"
	unclear := call.kind == "" || call.kind == "other" || call.kind == "think"
	if !unclear || done || len(call.content) > 0 {
		d.announce(turn, call)
	}
	if !call.announced {
		return
	}
	if call.status == "in_progress" {
		turn.sink.ToolStarted(call.id)
	}
	if done {
		call.finished = true
		turn.sink.ToolStarted(call.id)
		turn.sink.ToolResult(call.id, acpToolResult(call), call.status == "failed")
	} else if len(call.content) > 0 {
		turn.sink.ToolUpdate(call.id, acpToolResult(call))
	}
}

func (d *AcpDriver) onBridgeStarted(call types.BridgeCallInfo) {
	d.mu.Lock()
	turn := d.turn
	d.mu.Unlock()
	if turn == nil || turn.ctx.Err() != nil {
		return
	}
	args := types.AsRecord(call.Args)
	if args == nil {
		args = map[string]any{}
	}
	d.mu.Lock()
	for _, pending := range turn.calls {
		if !pending.announced && !pending.bridged && sameInput(pending, args) {
			pending.bridged = true
			break
		}
	}
	id := d.ctx.Bridge.ServerName() + ":" + call.CallID
	if turn.bridgeCards[id] {
		d.mu.Unlock()
		return
	}
	turn.bridgeCards[id] = true
	turn.segment++
	d.mu.Unlock()

	d.closeText(turn)
	turn.sink.ToolCall(id, call.Name, args)
	turn.sink.ToolStarted(id)
}

func (d *AcpDriver) onBridged(call types.BridgeCallInfo, outcome types.ToolOutcome) {
	d.mu.Lock()
	turn := d.turn
	d.mu.Unlock()
	if turn == nil || turn.ctx.Err() != nil {
		return
	}
	d.onBridgeStarted(call)
	id := d.ctx.Bridge.ServerName() + ":" + call.CallID
	turn.sink.ToolResult(id, outcome.Result, outcome.IsError)
}

func (d *AcpDriver) onRequest(method string, params map[string]any) (any, error) {
	if method != "session/request_permission" {
		return nil, &process.RPCError{Err: fmt.Errorf("Method not found: %s", method), Code: -32601}
	}
	cancelled := map[string]any{"outcome": map[string]any{"outcome": "cancelled"}}
	d.mu.Lock()
	turn := d.turn
	state := d.state
	d.mu.Unlock()
	if turn == nil || turn.ctx.Err() != nil || state == nil || types.AsString(params["sessionId"]) != state.sessionID {
		return cancelled, nil
	}

	type permOpt struct {
		optionID string
		name     string
		kind     string
	}
	var options []permOpt
	if rawOpts, ok := params["options"].([]any); ok {
		for _, r := range rawOpts {
			if om := types.AsRecord(r); om != nil {
				if oid := types.AsString(om["optionId"]); oid != "" {
					options = append(options, permOpt{
						optionID: oid,
						name:     types.AsString(om["name"]),
						kind:     types.AsString(om["kind"]),
					})
				}
			}
		}
	}
	pick := func(kinds ...string) *permOpt {
		for _, k := range kinds {
			for i := range options {
				if options[i].kind == k {
					return &options[i]
				}
			}
		}
		return nil
	}
	selectOpt := func(opt *permOpt) any {
		if opt == nil {
			return cancelled
		}
		return map[string]any{"outcome": map[string]any{"outcome": "selected", "optionId": opt.optionID}}
	}

	allow := pick("allow_once", "allow_always")
	reject := pick("reject_once", "reject_always")
	tc := types.AsRecord(params["toolCall"])
	if tc == nil {
		tc = map[string]any{}
	}
	call := d.mergeCall(turn, tc)
	if call != nil && call.bridged && (d.ctx.Sealed == nil || call.kind == "" || call.kind == "other") {
		return selectOpt(allow), nil
	}
	if turn.readOnly || d.ctx.Sealed != nil {
		return selectOpt(reject), nil
	}
	if d.ctx.PermissionMode == "allow" {
		return selectOpt(allow), nil
	}
	if call != nil {
		d.announce(turn, call)
	}
	always := pick("allow_always")
	callID := ""
	if call != nil && call.announced {
		callID = call.id
	}
	alwaysName := ""
	if always != nil {
		alwaysName = always.name
	}
	decision, err := turn.sink.RequestApproval(turn.ctx, approvalDetails(call, alwaysName), callID)
	if err != nil {
		decision = types.DecisionDeny
	}
	d.mu.Lock()
	stillActive := d.turn == turn && turn.ctx.Err() == nil
	d.mu.Unlock()
	if !stillActive {
		return cancelled, nil
	}
	if decision == types.DecisionDeny {
		return selectOpt(reject), nil
	}
	if decision == types.DecisionAllowAlways && always != nil {
		return selectOpt(always), nil
	}
	return selectOpt(allow), nil
}

func BridgedToolName(title string, names []string, server string) string {
	text := strings.TrimSpace(title)
	stripped := stripLeadingWord(text)
	candidates := []string{text, stripped}
	for _, name := range names {
		prefixes := []string{
			"mcp__" + server + "__" + name,
			"mcp_" + server + "_" + name,
			server + "__" + name,
			server + "_" + name,
			server + "." + name,
			server + "/" + name,
			server + ":" + name,
		}
		for _, pref := range prefixes {
			for _, cand := range candidates {
				if cand == pref || strings.HasPrefix(cand, pref+" ") || strings.HasPrefix(cand, pref+"(") {
					return name
				}
			}
		}
		if strings.HasPrefix(text, name+" ("+server) {
			return name
		}
	}
	return ""
}

func stripLeadingWord(s string) string {
	i := 0
	for idx, r := range s {
		if unicode.IsLetter(r) {
			i = idx + len(string(r))
			continue
		}
		break
	}
	if i == 0 || i >= len(s) {
		return s
	}
	rest := s[i:]
	trimmed := strings.TrimLeftFunc(rest, unicode.IsSpace)
	if len(trimmed) == len(rest) {
		return s
	}
	return trimmed
}

func sameInput(call *acpCall, args map[string]any) bool {
	expected, err := json.Marshal(args)
	if err != nil {
		return false
	}
	if call.rawInput != nil {
		if got, err := json.Marshal(call.rawInput); err == nil && string(got) == string(expected) {
			return true
		}
	}
	var parsed any
	if err := json.Unmarshal([]byte(call.title), &parsed); err == nil {
		if got, err := json.Marshal(parsed); err == nil && string(got) == string(expected) {
			return true
		}
	}
	return false
}

func shownTool(call *acpCall) (string, map[string]any) {
	input := types.AsRecord(call.rawInput)
	if input == nil {
		input = map[string]any{}
	}
	file := ""
	if len(call.locations) > 0 {
		file = call.locations[0]
	}
	title := call.title
	if title == "" {
		title = call.kind
	}
	if title == "" {
		title = "tool"
	}
	switch call.kind {
	case "execute":
		cmd := title
		if arr, ok := input["command"].([]any); ok {
			parts := make([]string, 0, len(arr))
			for _, a := range arr {
				parts = append(parts, fmt.Sprint(a))
			}
			cmd = strings.Join(parts, " ")
		} else if s := types.AsString(input["command"]); s != "" {
			cmd = s
		}
		return "bash", map[string]any{"command": cmd, "description": title}
	case "read":
		if file != "" {
			return "read", map[string]any{"path": file}
		}
		return title, input
	case "edit", "delete", "move":
		if file != "" {
			return "edit", map[string]any{"path": file}
		}
		return title, input
	default:
		return title, input
	}
}

func acpToolResult(call *acpCall) types.NativeToolResult {
	var content []types.NativeContentBlock
	for _, raw := range call.content {
		item := types.AsRecord(raw)
		if item == nil {
			continue
		}
		switch types.AsString(item["type"]) {
		case "content":
			block := types.AsRecord(item["content"])
			if block == nil {
				continue
			}
			switch types.AsString(block["type"]) {
			case "text":
				if t, ok := block["text"].(string); ok {
					content = append(content, types.NativeContentBlock{Type: "text", Text: t})
				}
			case "image":
				data, ok1 := block["data"].(string)
				mime, ok2 := block["mimeType"].(string)
				if ok1 && ok2 {
					content = append(content, types.NativeContentBlock{Type: "image", Data: data, MimeType: mime})
				}
			}
		case "diff":
			if p := types.AsString(item["path"]); p != "" {
				content = append(content, types.NativeContentBlock{
					Type: "text",
					Text: p + "\n" + types.AsString(item["newText"]),
				})
			}
		}
	}
	if len(content) == 0 && call.rawOutput != nil {
		if s, ok := call.rawOutput.(string); ok {
			content = append(content, types.NativeContentBlock{Type: "text", Text: s})
		} else if raw, err := json.Marshal(call.rawOutput); err == nil {
			content = append(content, types.NativeContentBlock{Type: "text", Text: string(raw)})
		}
	}
	return types.NativeToolResult{Content: content}
}

func approvalDetails(call *acpCall, alwaysName string) types.ApprovalRequestDetails {
	det := types.ApprovalRequestDetails{Kind: types.ApprovalTool, Tool: "tool"}
	if call == nil {
		return det
	}
	switch call.kind {
	case "execute":
		det.Kind = types.ApprovalCommand
	case "read", "edit", "delete", "move":
		det.Kind = types.ApprovalFile
	}
	if call.title != "" {
		det.Tool = call.title
		det.Title = call.title
	} else if call.kind != "" {
		det.Tool = call.kind
	}
	if input := types.AsRecord(call.rawInput); input != nil {
		if arr, ok := input["command"].([]any); ok {
			parts := make([]string, 0, len(arr))
			for _, a := range arr {
				parts = append(parts, fmt.Sprint(a))
			}
			det.Command = strings.Join(parts, " ")
		} else if s := types.AsString(input["command"]); s != "" {
			det.Command = s
		}
	}
	if len(call.locations) > 0 {
		det.Path = call.locations[0]
	}
	if alwaysName != "" {
		det.Always = &types.ApprovalAlways{Scope: "saved", Rules: []string{alwaysName}}
	}
	return det
}

func nonNeg(v int) int {
	if v < 0 {
		return 0
	}
	return v
}

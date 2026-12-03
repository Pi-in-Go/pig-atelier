package piatelier

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/MichaelKinsy/PiG/extensions/sdk"
)

const (
	excerptMaxTokens   = 1_024
	cacheMissMinTokens = 4_096
	recapErrorMaxChars = 160
	recapErrorMaxDepth = 6
)

// RecapUsage records token and cost metrics reported by the provider for a recap call.
type RecapUsage struct {
	Input      int     `json:"input"`
	Output     int     `json:"output"`
	CacheRead  int     `json:"cacheRead"`
	CacheWrite int     `json:"cacheWrite"`
	Cost       float64 `json:"cost"`
}

// StoredRecapEntry is the payload persisted under the `pi-atelier:recap` custom session entry.
type StoredRecapEntry struct {
	About        string      `json:"about"`
	Status       string      `json:"status"`
	Model        string      `json:"model,omitempty"`
	Mode         string      `json:"mode"`
	Usage        *RecapUsage `json:"usage,omitempty"`
	Subscription bool        `json:"subscription,omitempty"`
}

// RecapCompletionResult is the normalized result of a recap completion call.
type RecapCompletionResult struct {
	Text         string
	StopReason   string
	ErrorMessage string
	ModelLabel   string
	Usage        *RecapUsage
	Subscription bool
}

// CompleteFunc executes a recap LLM completion. It is injectable for deterministic tests
// and defaults to calling sdk.Context's GetModelInfo / ModelRegistry.Find / GetModelAuth / Complete.
type CompleteFunc func(ctx context.Context, req RecapCompletionRequest) (*RecapCompletionResult, error)

// RecapCompletionRequest carries the prompt and model parameters for a single recap call.
type RecapCompletionRequest struct {
	SDKContext   sdk.Context
	ModelSetting string
	SystemPrompt string
	UserMessage  string
	MaxTokens    int
}

// RecapRunRequest describes a request to run a session recap on a branch snapshot.
type RecapRunRequest struct {
	Ctx           sdk.Context
	Branch        []map[string]any
	ModelSetting  string
	ThinkingLevel string
	BlockImages   bool
}

// RecapRunnerOptions configures a RecapRunner.
type RecapRunnerOptions struct {
	// Save persists a completed recap entry; invoked only while the run is still current.
	// If nil and RecapRunRequest.Ctx is usable, defaults to Ctx.AppendEntry(SessionRecapEntry, entry).
	Save func(entry StoredRecapEntry)
	// IsCurrent reports whether the session/run that started this recap is still active.
	// If nil, treated as always true.
	IsCurrent func() bool
	// OnStateChange is called whenever running state transitions (started/finished/cancelled).
	OnStateChange func()
	// OnWarning receives deduplicated human-readable warnings on failure.
	OnWarning func(message string)
	// Complete overrides the LLM completion call; defaults to defaultRecapComplete.
	Complete CompleteFunc
}

// RecapRunner manages single-flight background session recap generation with
// generation-based cancellation and warning deduplication.
type RecapRunner struct {
	opts RecapRunnerOptions

	mu         sync.Mutex
	gen        uint64
	cancelFunc context.CancelFunc
	running    bool
	warned     map[string]struct{}
}

// NewRecapRunner creates a new single-flight RecapRunner.
func NewRecapRunner(opts RecapRunnerOptions) *RecapRunner {
	if opts.Complete == nil {
		opts.Complete = defaultRecapComplete
	}
	return &RecapRunner{
		opts:   opts,
		warned: make(map[string]struct{}),
	}
}

// IsRunning reports whether a recap request is currently in flight.
func (r *RecapRunner) IsRunning() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.running
}

// Cancel aborts any in-flight recap request and notifies OnStateChange if one was active.
func (r *RecapRunner) Cancel() {
	r.mu.Lock()
	if !r.running {
		r.mu.Unlock()
		return
	}
	r.gen++
	cancel := r.cancelFunc
	r.cancelFunc = nil
	r.running = false
	r.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if r.opts.OnStateChange != nil {
		r.opts.OnStateChange()
	}
}

// Request starts a single-flight background recap if none is running and the branch
// has a finished assistant reply not yet covered by a recap entry.
func (r *RecapRunner) Request(input RecapRunRequest) {
	branch := input.Branch
	if branch == nil {
		if fetched, err := input.Ctx.SessionManager().GetBranch(nil); err == nil {
			branch = fetched
		}
	}
	if !NeedsRecap(branch) {
		return
	}

	r.mu.Lock()
	if r.running {
		r.mu.Unlock()
		return
	}
	runCtx, cancel := context.WithCancel(context.Background())
	r.gen++
	myGen := r.gen
	r.cancelFunc = cancel
	r.running = true
	r.mu.Unlock()

	if r.opts.OnStateChange != nil {
		r.opts.OnStateChange()
	}

	go func() {
		defer cancel()
		entry, err := r.execute(runCtx, input, branch)

		r.mu.Lock()
		stillSame := r.gen == myGen
		if stillSame {
			r.running = false
			r.cancelFunc = nil
		}
		r.mu.Unlock()

		if err != nil && stillSame && runCtx.Err() == nil {
			r.warnOnce("error:"+err.Error(), "Session recap failed: "+ReadableRecapError(err.Error()))
		}

		if entry != nil && stillSame && runCtx.Err() == nil && r.isCurrent() {
			if r.opts.Save != nil {
				r.opts.Save(*entry)
			} else {
				_ = input.Ctx.AppendEntry(SessionRecapEntry, *entry)
			}
		}

		if stillSame && r.opts.OnStateChange != nil {
			r.opts.OnStateChange()
		}
	}()
}

func (r *RecapRunner) isCurrent() bool {
	if r.opts.IsCurrent == nil {
		return true
	}
	return r.opts.IsCurrent()
}

func (r *RecapRunner) warnOnce(key, message string) {
	r.mu.Lock()
	if _, exists := r.warned[key]; exists {
		r.mu.Unlock()
		return
	}
	r.warned[key] = struct{}{}
	r.mu.Unlock()

	if r.opts.OnWarning != nil {
		r.opts.OnWarning(message)
	}
}

func (r *RecapRunner) execute(ctx context.Context, input RecapRunRequest, branch []map[string]any) (*StoredRecapEntry, error) {
	transcript := BuildRecapTranscript(branch, recapTranscriptMaxChars)
	if transcript == "" {
		return nil, nil
	}
	goalReq := GoalRequestFor(branch)

	res, err := r.opts.Complete(ctx, RecapCompletionRequest{
		SDKContext:   input.Ctx,
		ModelSetting: strings.TrimSpace(input.ModelSetting),
		SystemPrompt: RecapTranscriptSystem(goalReq),
		UserMessage:  RecapTranscriptMessage(transcript),
		MaxTokens:    excerptMaxTokens,
	})
	if err != nil {
		return nil, err
	}
	if ctx.Err() != nil || res == nil {
		return nil, nil
	}

	label := res.ModelLabel
	if label == "" {
		label = input.ModelSetting
	}

	if res.StopReason == "error" || res.StopReason == "aborted" {
		msg := res.ErrorMessage
		if msg == "" {
			msg = res.StopReason
		}
		r.warnOnce(
			"reply:"+label,
			fmt.Sprintf("Session recap failed (%s): %s", label, ReadableRecapError(msg)),
		)
		return nil, nil
	}

	about, status, ok := ParseRecapReply(res.Text)
	if !ok {
		if res.StopReason == "toolUse" {
			r.warnOnce("unreadable:"+label, fmt.Sprintf("Session recap: %s called a tool instead of answering", label))
		} else {
			r.warnOnce("unreadable:"+label, fmt.Sprintf("Session recap: %s did not answer in the expected format", label))
		}
		return nil, nil
	}

	if goalReq.Kind == GoalRequestNone {
		about = ""
	}
	return &StoredRecapEntry{
		About:        NormalizeGoal(about),
		Status:       NormalizeGoal(status),
		Model:        label,
		Mode:         "transcript",
		Usage:        res.Usage,
		Subscription: res.Subscription,
	}, nil
}

// NeedsRecap reports whether the branch has a finished assistant reply that no
// `pi-atelier:recap` entry describes yet.
func NeedsRecap(branch []map[string]any) bool {
	var lastAssistant map[string]any
	for i := len(branch) - 1; i >= 0; i-- {
		entry := branch[i]
		if entry == nil {
			continue
		}
		if t, _ := entry["type"].(string); t != "message" {
			continue
		}
		msg, _ := entry["message"].(map[string]any)
		if msg != nil && msg["role"] == "assistant" {
			lastAssistant = msg
			break
		}
	}
	if lastAssistant == nil {
		return false
	}
	stopReason, _ := lastAssistant["stopReason"].(string)
	if stopReason == "error" || stopReason == "aborted" {
		return false
	}

	replyIdx := latestReplyIndex(branch)
	if replyIdx < 0 {
		return false
	}
	recapIdx := latestRecapIndex(branch)
	return recapIdx < 0 || recapIdx < replyIdx
}

// GoalRequestFor determines whether the next recap should omit the goal, write an
// initial goal, or regenerate a previously discarded goal.
func GoalRequestFor(branch []map[string]any) GoalRequest {
	var manual string
	var generated string
	var discarded string

	for _, entry := range branch {
		if entry == nil {
			continue
		}
		entryType, _ := entry["type"].(string)
		if entryType != "custom" {
			continue
		}
		customType, _ := entry["customType"].(string)
		data, _ := entry["data"].(map[string]any)
		if data == nil {
			continue
		}
		switch customType {
		case SessionGoalEntry:
			if text, ok := data["text"].(string); ok {
				manual = NormalizeGoal(text)
			} else if _, hasText := data["text"]; hasText && data["text"] == nil {
				manual = ""
			}
			if regen, ok := data["regenerate"].(bool); ok && regen {
				if generated != "" {
					discarded = generated
				}
				generated = ""
			}
		case SessionRecapEntry:
			if generated == "" {
				if about, _ := data["about"].(string); about != "" {
					if norm := NormalizeGoal(about); norm != "" {
						generated = norm
					}
				}
			}
		}
	}

	if manual != "" || generated != "" {
		return GoalRequest{Kind: GoalRequestNone}
	}
	if discarded != "" {
		return GoalRequest{Kind: GoalRequestRegenerate, Previous: discarded}
	}
	return GoalRequest{Kind: GoalRequestInitial}
}

func latestReplyIndex(branch []map[string]any) int {
	for i := len(branch) - 1; i >= 0; i-- {
		entry := branch[i]
		if entry == nil {
			continue
		}
		if t, _ := entry["type"].(string); t != "message" {
			continue
		}
		msg, _ := entry["message"].(map[string]any)
		if msg == nil || msg["role"] != "assistant" {
			continue
		}
		stopReason, _ := msg["stopReason"].(string)
		if stopReason == "error" || stopReason == "aborted" {
			continue
		}
		if strings.TrimSpace(recapAssistantText(msg)) != "" {
			return i
		}
	}
	return -1
}

func latestRecapIndex(branch []map[string]any) int {
	for i := len(branch) - 1; i >= 0; i-- {
		entry := branch[i]
		if entry == nil {
			continue
		}
		if t, _ := entry["type"].(string); t != "custom" {
			continue
		}
		if ct, _ := entry["customType"].(string); ct != SessionRecapEntry {
			continue
		}
		data, _ := entry["data"].(map[string]any)
		if data == nil {
			continue
		}
		status, ok := data["status"].(string)
		if !ok {
			continue
		}
		about, _ := data["about"].(string)
		if NormalizeGoal(about) != "" || NormalizeGoal(status) != "" {
			return i
		}
	}
	return -1
}

// defaultRecapComplete resolves the target model and auth via sdk.Context and runs ctx.Complete.
func defaultRecapComplete(ctx context.Context, req RecapCompletionRequest) (*RecapCompletionResult, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}

	var modelMap map[string]any
	var provider, modelID string

	if req.ModelSetting != "" {
		slash := strings.IndexByte(req.ModelSetting, '/')
		if slash <= 0 || slash >= len(req.ModelSetting)-1 {
			return nil, fmt.Errorf("session recap model %s is invalid (expected provider/model)", req.ModelSetting)
		}
		provider = req.ModelSetting[:slash]
		modelID = req.ModelSetting[slash+1:]
		found, err := req.SDKContext.ModelRegistry().Find(provider, modelID)
		if err != nil {
			return nil, err
		}
		if found == nil {
			return nil, fmt.Errorf("session recap model %s was not found", req.ModelSetting)
		}
		modelMap = found
	} else {
		info, err := req.SDKContext.GetModelInfo()
		if err != nil {
			return nil, err
		}
		if info == nil || info.ID == "" {
			return nil, errors.New("session recap needs a selected model")
		}
		provider = info.Provider
		modelID = info.ID
		modelMap = map[string]any{
			"id":       info.ID,
			"provider": info.Provider,
			"name":     info.Name,
		}
	}

	label := modelID
	if provider != "" {
		label = provider + "/" + modelID
	}

	rawAuth, err := req.SDKContext.GetModelAuth(provider, modelID)
	if err != nil {
		return nil, fmt.Errorf("session recap model %s auth failed: %w", label, err)
	}
	var authMap map[string]any
	if len(rawAuth) > 0 && string(rawAuth) != "null" {
		if err := json.Unmarshal(rawAuth, &authMap); err != nil {
			return nil, fmt.Errorf("session recap model %s invalid auth: %w", label, err)
		}
	}
	if len(authMap) == 0 {
		return nil, fmt.Errorf("session recap model %s has no authentication", label)
	}

	maxTokens := req.MaxTokens
	if maxTokens <= 0 {
		maxTokens = excerptMaxTokens
	}
	completeReq := map[string]any{
		"systemPrompt": req.SystemPrompt,
		"messages": []map[string]any{
			{
				"role":      "user",
				"content":   req.UserMessage,
				"timestamp": time.Now().UnixMilli(),
			},
		},
		"cacheRetention": "none",
		"maxTokens":      maxTokens,
		"maxRetries":     0,
	}

	rawReply, err := req.SDKContext.Complete(modelMap, completeReq, authMap)
	if err != nil {
		return nil, err
	}
	return decodeCompletionReply(rawReply, label, isSubscriptionAuth(authMap))
}

func isSubscriptionAuth(auth map[string]any) bool {
	if auth == nil {
		return false
	}
	if sub, ok := auth["subscription"].(bool); ok && sub {
		return true
	}
	if authType, _ := auth["type"].(string); strings.EqualFold(authType, "oauth") {
		return true
	}
	return false
}

func decodeCompletionReply(raw json.RawMessage, modelLabel string, subscription bool) (*RecapCompletionResult, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, errors.New("empty completion reply")
	}
	var reply map[string]any
	if err := json.Unmarshal(raw, &reply); err != nil {
		return nil, err
	}
	res := &RecapCompletionResult{
		ModelLabel:   modelLabel,
		Subscription: subscription,
	}
	res.StopReason, _ = reply["stopReason"].(string)
	res.ErrorMessage, _ = reply["errorMessage"].(string)

	// Extract text from content blocks or plain string.
	switch c := reply["content"].(type) {
	case string:
		res.Text = c
	case []any:
		var parts []string
		for _, item := range c {
			block, ok := item.(map[string]any)
			if !ok {
				continue
			}
			if t, _ := block["type"].(string); t == "text" {
				if text, ok := block["text"].(string); ok {
					parts = append(parts, text)
				}
			}
		}
		res.Text = strings.Join(parts, "\n")
	}

	if u, ok := reply["usage"].(map[string]any); ok {
		res.Usage = parseRecapUsage(u)
	}
	return res, nil
}

func parseRecapUsage(u map[string]any) *RecapUsage {
	if u == nil {
		return nil
	}
	num := func(v any) float64 {
		f, ok := v.(float64)
		if !ok || math.IsNaN(f) || math.IsInf(f, 0) {
			return 0
		}
		return f
	}
	var cost float64
	if costMap, ok := u["cost"].(map[string]any); ok {
		cost = num(costMap["total"])
	} else if c, ok := u["cost"].(float64); ok && !math.IsNaN(c) && !math.IsInf(c, 0) {
		cost = c
	}
	return &RecapUsage{
		Input:      int(num(u["input"])),
		Output:     int(num(u["output"])),
		CacheRead:  int(num(u["cacheRead"])),
		CacheWrite: int(num(u["cacheWrite"])),
		Cost:       cost,
	}
}

// ReadableRecapError reduces a raw (potentially nested JSON) provider error to a single
// bounded human-readable line with its status code when available.
func ReadableRecapError(raw string) string {
	msg, code, hasCode := innermostRecapError(raw, 0)
	if msg == "" {
		msg = raw
	}
	line := SanitizeInline(msg)
	clipped := TruncateRunes(line, recapErrorMaxChars)
	if !hasCode || strings.Contains(clipped, fmt.Sprintf("%d", code)) {
		return clipped
	}
	return fmt.Sprintf("%s (%d)", clipped, code)
}

func innermostRecapError(value any, depth int) (string, int, bool) {
	if depth > recapErrorMaxDepth || value == nil {
		return "", 0, false
	}
	switch v := value.(type) {
	case string:
		trimmed := strings.TrimSpace(v)
		if strings.HasPrefix(trimmed, "{") {
			var parsed map[string]any
			if err := json.Unmarshal([]byte(trimmed), &parsed); err == nil {
				return innermostRecapError(parsed, depth+1)
			}
		}
		return trimmed, 0, false
	case map[string]any:
		next := v["error"]
		if next == nil {
			next = v["message"]
		}
		msg, code, hasCode := innermostRecapError(next, depth+1)
		if !hasCode {
			if c, ok := v["code"].(float64); ok && !math.IsNaN(c) && !math.IsInf(c, 0) {
				code = int(c)
				hasCode = true
			}
		}
		return msg, code, hasCode
	default:
		return "", 0, false
	}
}

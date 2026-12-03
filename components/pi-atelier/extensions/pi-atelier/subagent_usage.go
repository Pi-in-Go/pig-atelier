package piatelier

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
)

// SubagentMetadataEntry is the custom session entry type used to persist
// subagent artifact references across restarts.
const SubagentMetadataEntry = "pi-atelier:subagent-metadata"

const (
	subagentMaxFiles            = 1_000
	subagentMaxDirectoryEntries = 20_000
	subagentMaxBytes            = 2 * 1024 * 1024
	subagentMaxPathLength       = 4096
	subagentCostTolerance       = 1e-8
)

var (
	subagentRunIDPattern         = regexp.MustCompile(`^[A-Za-z0-9._-]{1,160}$`)
	subagentMetaSuffixPattern    = regexp.MustCompile(`^(_\d+)?_meta\.json$`)
	subagentSafeAgentCharPattern = regexp.MustCompile(`[^\w.-]`)
	subagentSafeUserPattern      = regexp.MustCompile(`[^A-Za-z0-9._-]+`)
	subagentToolsSet             = map[string]struct{}{"subagent": {}, "bg_wait": {}}
	subagentTerminalStatesSet    = map[string]struct{}{
		"complete":    {},
		"completed":   {},
		"failed":      {},
		"aborted":     {},
		"stopped":     {},
		"cancelled":   {},
		"interrupted": {},
		"paused":      {},
	}
)

// MetadataReferences holds bounded, validated artifact references extracted from
// session entries or live tool results.
type MetadataReferences struct {
	RunIDs    []string `json:"runIds"`
	Paths     []string `json:"paths"`
	AsyncDirs []string `json:"asyncDirs"`
}

// SubagentUsageRun represents one parsed subagent metadata file's cost projection.
type SubagentUsageRun struct {
	ID           string  `json:"id"`
	RunID        string  `json:"runId"`
	Agent        string  `json:"agent"`
	MetadataPath string  `json:"metadataPath"`
	Cost         float64 `json:"cost"`
	Priced       bool    `json:"priced"`
}

// SubagentUsageSnapshot is the published snapshot of subagent costs and cost curves.
type SubagentUsageSnapshot struct {
	Runs               []SubagentUsageRun   `json:"runs"`
	Unavailable        int                  `json:"unavailable"`
	Pending            int                  `json:"pending"`
	Limited            bool                 `json:"limited"`
	CostHistory        []SubagentCostSeries `json:"costHistory"`
	HistoryUnavailable int                  `json:"historyUnavailable"`
}

// SubagentSessionIdentity identifies the owning session for status-file validation.
type SubagentSessionIdentity struct {
	SessionFile string
	SessionID   string
}

// SubagentUsageOptions configures RefreshSubagentUsage.
type SubagentUsageOptions struct {
	Entries     []map[string]any
	LiveRefs    []MetadataReferences
	CWD         string
	SessionFile string
	SessionID   string
}

// EmptySubagentUsage returns an initialized empty SubagentUsageSnapshot.
func EmptySubagentUsage() SubagentUsageSnapshot {
	return SubagentUsageSnapshot{
		Runs:        []SubagentUsageRun{},
		CostHistory: []SubagentCostSeries{},
	}
}

func isValidRunID(v any) (string, bool) {
	s, ok := v.(string)
	if !ok || s == "." || s == ".." || !subagentRunIDPattern.MatchString(s) {
		return "", false
	}
	return s, true
}

func isBoundedAbsolutePath(v any) (string, bool) {
	s, ok := v.(string)
	if !ok || len(s) == 0 || len(s) > subagentMaxPathLength || !filepath.IsAbs(s) {
		return "", false
	}
	return s, true
}

func isMetadataPath(v any) (string, bool) {
	s, ok := isBoundedAbsolutePath(v)
	if !ok || !strings.HasSuffix(s, "_meta.json") {
		return "", false
	}
	return s, true
}

// SubagentMetadataReferences projects only validated artifact references from an
// arbitrary tool result or event payload using bounded traversal.
func SubagentMetadataReferences(val any) MetadataReferences {
	runIDs := make([]string, 0)
	runIDSet := make(map[string]struct{})
	paths := make([]string, 0)
	pathSet := make(map[string]struct{})
	asyncDirs := make([]string, 0)
	asyncDirSet := make(map[string]struct{})

	addRunID := func(id string) {
		if _, exists := runIDSet[id]; !exists {
			runIDSet[id] = struct{}{}
			runIDs = append(runIDs, id)
		}
	}
	addPath := func(p string) {
		if _, exists := pathSet[p]; !exists {
			pathSet[p] = struct{}{}
			paths = append(paths, p)
		}
	}
	addAsyncDir := func(d string) {
		if _, exists := asyncDirSet[d]; !exists {
			asyncDirSet[d] = struct{}{}
			asyncDirs = append(asyncDirs, d)
		}
	}

	remaining := 10_000
	var visit func(v any, depth int)
	visit = func(v any, depth int) {
		remaining--
		if depth > 8 || remaining < 0 || v == nil {
			return
		}
		if arr, ok := v.([]any); ok {
			limit := len(arr)
			if limit > subagentMaxFiles {
				limit = subagentMaxFiles
			}
			for i := range limit {
				visit(arr[i], depth+1)
			}
			return
		}
		if arr, ok := v.([]map[string]any); ok {
			limit := len(arr)
			if limit > subagentMaxFiles {
				limit = subagentMaxFiles
			}
			for i := range limit {
				visit(arr[i], depth+1)
			}
			return
		}
		item, ok := asObject(v)
		if !ok {
			return
		}
		for _, key := range []string{"runId", "asyncId", "childRunId"} {
			if id, valid := isValidRunID(item[key]); valid {
				addRunID(id)
			}
		}
		if dir, valid := isBoundedAbsolutePath(item["asyncDir"]); valid {
			addAsyncDir(dir)
		}
		if artifactPaths, ok := asObject(item["artifactPaths"]); ok {
			if p, valid := isMetadataPath(artifactPaths["metadataPath"]); valid {
				addPath(p)
			}
		}
		for _, key := range []string{"results", "completions", "workflowChildren", "children", "result", "details"} {
			if child, exists := item[key]; exists {
				visit(child, depth+1)
			}
		}
	}

	visit(val, 0)
	return MetadataReferences{
		RunIDs:    runIDs,
		Paths:     paths,
		AsyncDirs: asyncDirs,
	}
}

func extractStringList(v any) []any {
	switch list := v.(type) {
	case []any:
		return list
	case []string:
		out := make([]any, len(list))
		for i, s := range list {
			out[i] = s
		}
		return out
	default:
		return nil
	}
}

// SessionSubagentReferences extracts all validated subagent references from session entries.
func SessionSubagentReferences(entries []map[string]any) MetadataReferences {
	runIDs := make([]string, 0)
	runIDSet := make(map[string]struct{})
	paths := make([]string, 0)
	pathSet := make(map[string]struct{})
	asyncDirs := make([]string, 0)
	asyncDirSet := make(map[string]struct{})

	merge := func(refs MetadataReferences) {
		for _, id := range refs.RunIDs {
			if _, exists := runIDSet[id]; !exists {
				runIDSet[id] = struct{}{}
				runIDs = append(runIDs, id)
			}
		}
		for _, p := range refs.Paths {
			if _, exists := pathSet[p]; !exists {
				pathSet[p] = struct{}{}
				paths = append(paths, p)
			}
		}
		for _, d := range refs.AsyncDirs {
			if _, exists := asyncDirSet[d]; !exists {
				asyncDirSet[d] = struct{}{}
				asyncDirs = append(asyncDirs, d)
			}
		}
	}

	for _, entry := range entries {
		if entry == nil {
			continue
		}
		entryType, _ := entry["type"].(string)
		customType, _ := entry["customType"].(string)
		msg, _ := asObject(entry["message"])

		if entryType == "custom" && customType == SubagentMetadataEntry {
			// Saved entries live in the session file, so re-validate them like any other input.
			data, _ := asObject(entry["data"])
			var refs MetadataReferences
			for _, raw := range extractStringList(data["runIds"]) {
				if id, ok := isValidRunID(raw); ok {
					refs.RunIDs = append(refs.RunIDs, id)
				}
			}
			for _, raw := range extractStringList(data["paths"]) {
				if p, ok := isMetadataPath(raw); ok {
					refs.Paths = append(refs.Paths, p)
				}
			}
			for _, raw := range extractStringList(data["asyncDirs"]) {
				if d, ok := isBoundedAbsolutePath(raw); ok {
					refs.AsyncDirs = append(refs.AsyncDirs, d)
				}
			}
			merge(refs)
			continue
		}

		msgRole, _ := msg["role"].(string)
		toolName, _ := msg["toolName"].(string)
		_, isSubagentTool := subagentToolsSet[toolName]
		if (entryType == "message" && msgRole == "toolResult" && isSubagentTool) ||
			(entryType == "custom_message" && customType == "subagent-slash-result") {
			var payload any
			if entryType == "message" {
				payload = msg["details"]
			} else {
				payload = entry["details"]
			}
			merge(SubagentMetadataReferences(payload))
		}
	}

	return MetadataReferences{
		RunIDs:    runIDs,
		Paths:     paths,
		AsyncDirs: asyncDirs,
	}
}

func mergeMetadataReferences(base MetadataReferences, extra ...MetadataReferences) MetadataReferences {
	runIDSet := make(map[string]struct{}, len(base.RunIDs))
	pathSet := make(map[string]struct{}, len(base.Paths))
	asyncDirSet := make(map[string]struct{}, len(base.AsyncDirs))

	out := MetadataReferences{
		RunIDs:    make([]string, 0, len(base.RunIDs)),
		Paths:     make([]string, 0, len(base.Paths)),
		AsyncDirs: make([]string, 0, len(base.AsyncDirs)),
	}
	addAll := func(r MetadataReferences) {
		for _, id := range r.RunIDs {
			if valid, ok := isValidRunID(id); ok {
				if _, exists := runIDSet[valid]; !exists {
					runIDSet[valid] = struct{}{}
					out.RunIDs = append(out.RunIDs, valid)
				}
			}
		}
		for _, p := range r.Paths {
			if valid, ok := isMetadataPath(p); ok {
				if _, exists := pathSet[valid]; !exists {
					pathSet[valid] = struct{}{}
					out.Paths = append(out.Paths, valid)
				}
			}
		}
		for _, d := range r.AsyncDirs {
			if valid, ok := isBoundedAbsolutePath(d); ok {
				if _, exists := asyncDirSet[valid]; !exists {
					asyncDirSet[valid] = struct{}{}
					out.AsyncDirs = append(out.AsyncDirs, valid)
				}
			}
		}
	}
	addAll(base)
	for _, r := range extra {
		addAll(r)
	}
	return out
}

func tempArtifactsDirectory() string {
	if override := strings.TrimSpace(os.Getenv("PI_SUBAGENTS_TEMP_ROOT")); override != "" {
		if abs, err := filepath.Abs(override); err == nil {
			return filepath.Join(abs, "artifacts")
		}
		return filepath.Join(override, "artifacts")
	}
	if runtime.GOOS != "windows" {
		if uid := os.Getuid(); uid >= 0 {
			return filepath.Join(os.TempDir(), "pi-subagents-uid-"+strconv.Itoa(uid), "artifacts")
		}
	}
	user := os.Getenv("USERNAME")
	if user == "" {
		user = os.Getenv("USER")
	}
	if user == "" {
		user = os.Getenv("LOGNAME")
	}
	if user == "" {
		return ""
	}
	safe := strings.Trim(subagentSafeUserPattern.ReplaceAllString(strings.TrimSpace(user), "-"), "-")
	if safe == "" {
		safe = "unknown"
	}
	return filepath.Join(os.TempDir(), "pi-subagents-user-"+safe, "artifacts")
}

func matchesSubagentSession(owner any, session SubagentSessionIdentity) bool {
	s, ok := owner.(string)
	if !ok || s == "" {
		return false
	}
	if session.SessionFile != "" && s == session.SessionFile {
		return true
	}
	if session.SessionID != "" && s == session.SessionID {
		return true
	}
	return false
}

// IsSubagentUsageEventForSession reports whether an event belongs to the current session.
// Ownerless lifecycle hints are accepted only for a run already recorded in this session.
func IsSubagentUsageEventForSession(data any, entries []map[string]any, session SubagentSessionIdentity) bool {
	event, ok := asObject(data)
	if !ok {
		return false
	}
	if sid, exists := event["sessionId"]; exists && sid != nil {
		return matchesSubagentSession(sid, session)
	}
	runID, ok := event["runId"].(string)
	if !ok || runID == "" {
		return false
	}
	refs := SessionSubagentReferences(entries)
	for _, id := range refs.RunIDs {
		if id == runID {
			return true
		}
	}
	return false
}

func readArtifactJSON(ctx context.Context, path string) (map[string]any, error) {
	buf, err := readBoundedFile(ctx, path, subagentMaxBytes)
	if err != nil {
		return nil, err
	}
	var raw any
	if err := json.Unmarshal(buf, &raw); err != nil {
		return nil, err
	}
	obj, ok := asObject(raw)
	if !ok {
		return nil, nil
	}
	return obj, nil
}

type statusExpansion struct {
	runIDs         map[string]struct{}
	paths          []string
	workflowRoots  map[string]struct{}
	pendingRuns    map[string]struct{}
	historySources []SubagentCostSource
}

func expandAsyncStatuses(ctx context.Context, refs MetadataReferences, session SubagentSessionIdentity) (*statusExpansion, bool) {
	exp := &statusExpansion{
		runIDs:        make(map[string]struct{}, len(refs.RunIDs)),
		paths:         append([]string(nil), refs.Paths...),
		workflowRoots: make(map[string]struct{}),
		pendingRuns:   make(map[string]struct{}),
	}
	for _, id := range refs.RunIDs {
		exp.runIDs[id] = struct{}{}
	}

	queue := make([]string, 0, len(refs.AsyncDirs))
	queued := make(map[string]struct{}, len(refs.AsyncDirs))
	for i, dir := range refs.AsyncDirs {
		if i >= subagentMaxFiles {
			break
		}
		if _, exists := queued[dir]; !exists {
			queued[dir] = struct{}{}
			queue = append(queue, dir)
		}
	}

	enqueue := func(asyncDir, rootID, id string) {
		if id == rootID || len(queued) >= subagentMaxFiles {
			return
		}
		next := filepath.Join(filepath.Dir(asyncDir), id)
		if _, exists := queued[next]; !exists {
			queued[next] = struct{}{}
			queue = append(queue, next)
		}
	}

	hasSessionFilter := session.SessionFile != "" || session.SessionID != ""

	for i := 0; i < len(queue); i++ {
		if ctx != nil && ctx.Err() != nil {
			return nil, false
		}
		asyncDir := queue[i]
		status, err := readArtifactJSON(ctx, filepath.Join(asyncDir, "status.json"))
		if err != nil || status == nil {
			// The reference stays unresolved and is counted as unavailable later.
			continue
		}
		runID, ok := status["runId"].(string)
		if !ok {
			continue
		}
		if _, referenced := exp.runIDs[runID]; !referenced {
			continue
		}
		if hasSessionFilter && !matchesSubagentSession(status["sessionId"], session) {
			continue
		}

		rawSteps := extractStringList(status["steps"])
		if len(rawSteps) > subagentMaxFiles {
			rawSteps = rawSteps[:subagentMaxFiles]
		}
		childRefs := SubagentMetadataReferences(map[string]any{
			"results":          rawSteps,
			"workflowChildren": status["workflowChildren"],
		})
		for _, id := range childRefs.RunIDs {
			exp.runIDs[id] = struct{}{}
		}
		exp.paths = append(exp.paths, childRefs.Paths...)

		if state, ok := status["state"].(string); ok {
			if _, terminal := subagentTerminalStatesSet[state]; !terminal {
				exp.pendingRuns[runID] = struct{}{}
				for _, rawStep := range rawSteps {
					step, ok := asObject(rawStep)
					if !ok {
						continue
					}
					stepRunID, ok := step["runId"].(string)
					if !ok || stepRunID == "" {
						continue
					}
					stepStatus, _ := step["status"].(string)
					if _, terminalStep := subagentTerminalStatesSet[stepStatus]; !terminalStep {
						exp.pendingRuns[stepRunID] = struct{}{}
					}
				}
			}
		}

		if status["mode"] != "workflow" {
			startedAt, hasStarted := asNonNegativeInt64(status["startedAt"])
			steps := make([]SubagentCostStep, 0, len(rawSteps))
			for _, rawStep := range rawSteps {
				step, _ := asObject(rawStep)
				agent, _ := step["agent"].(string)
				stepStart, stepHasStart := asNonNegativeInt64(step["startedAt"])
				steps = append(steps, SubagentCostStep{
					Agent:        agent,
					StartedAt:    stepStart,
					HasStartedAt: stepHasStart,
				})
			}
			exp.historySources = append(exp.historySources, SubagentCostSource{
				RunID:        runID,
				Directory:    asyncDir,
				StartedAt:    startedAt,
				HasStartedAt: hasStarted,
				Steps:        steps,
			})
			continue
		}

		// A workflow root coordinates children and has no LLM metadata of its own.
		exp.workflowRoots[runID] = struct{}{}
		for _, childID := range childRefs.RunIDs {
			enqueue(asyncDir, runID, childID)
		}

		// Receipts retain earlier continuation run IDs after status advances to the latest one.
		receipt, err := readArtifactJSON(ctx, filepath.Join(asyncDir, "workflow-receipt.json"))
		if err != nil || receipt == nil || receipt["workflowRunId"] != runID {
			continue
		}
		entriesMap, ok := asObject(receipt["entries"])
		if !ok {
			continue
		}
		count := 0
		for _, rawEntry := range entriesMap {
			if count >= subagentMaxFiles {
				break
			}
			count++
			entry, ok := asObject(rawEntry)
			if !ok {
				continue
			}
			var ids []any
			if latest, exists := entry["latestRunId"]; exists {
				ids = append(ids, latest)
			}
			if cont, ok := asObject(entry["continuation"]); ok {
				ids = append(ids, extractStringList(cont["runIds"])...)
			}
			for _, rawID := range ids {
				if id, valid := isValidRunID(rawID); valid {
					exp.runIDs[id] = struct{}{}
					enqueue(asyncDir, runID, id)
				}
			}
		}
	}

	return exp, true
}

func isReferencedMetadataName(name string, runIDs map[string]struct{}) bool {
	if !strings.HasSuffix(name, "_meta.json") {
		return false
	}
	// Run IDs may themselves contain underscores, so test every prefix that ends at one.
	for idx := strings.IndexByte(name, '_'); idx >= 0; {
		if _, ok := runIDs[name[:idx]]; ok {
			return true
		}
		next := strings.IndexByte(name[idx+1:], '_')
		if next < 0 {
			break
		}
		idx = idx + 1 + next
	}
	return false
}

func findMetadataCandidates(ctx context.Context, exp *statusExpansion, cwd, sessionFile string) ([]string, bool, bool) {
	paths := exp.paths
	limited := len(paths) > subagentMaxFiles
	if limited {
		paths = paths[:subagentMaxFiles]
	}

	candidates := make([]string, 0, len(paths))
	candidateSet := make(map[string]struct{}, len(paths))
	addCandidate := func(p string) {
		if _, exists := candidateSet[p]; !exists {
			candidateSet[p] = struct{}{}
			candidates = append(candidates, p)
		}
	}

	dirs := make([]string, 0, len(paths)+3)
	dirSet := make(map[string]struct{}, len(paths)+3)
	addDir := func(d string) {
		if d == "" {
			return
		}
		if _, exists := dirSet[d]; !exists {
			dirSet[d] = struct{}{}
			dirs = append(dirs, d)
		}
	}

	for _, p := range paths {
		addCandidate(p)
		addDir(filepath.Dir(p))
	}
	if sessionFile != "" {
		addDir(filepath.Join(filepath.Dir(sessionFile), "subagent-artifacts"))
	}
	if cwd != "" {
		addDir(filepath.Join(cwd, ".pi", "subagents", "artifacts"))
	}
	if temp := tempArtifactsDirectory(); temp != "" {
		addDir(temp)
	}

	inspected := 0
	for _, dir := range dirs {
		if ctx != nil && ctx.Err() != nil {
			return nil, false, false
		}
		dirEntries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, de := range dirEntries {
			if ctx != nil && ctx.Err() != nil {
				return nil, false, false
			}
			inspected++
			if inspected > subagentMaxDirectoryEntries || len(candidateSet) >= subagentMaxFiles {
				limited = true
				break
			}
			if de.Type().IsRegular() && isReferencedMetadataName(de.Name(), exp.runIDs) {
				addCandidate(filepath.Join(dir, de.Name()))
			}
		}
		if limited {
			break
		}
	}

	return candidates, limited, true
}

type parseMetaOutcome int

const (
	parseMetaSkip parseMetaOutcome = iota
	parseMetaInvalid
	parseMetaOK
)

func parseMetadataRun(path string, data map[string]any, runIDs map[string]struct{}) (SubagentUsageRun, parseMetaOutcome) {
	if data == nil {
		return SubagentUsageRun{}, parseMetaSkip
	}
	runID, ok := data["runId"].(string)
	if !ok {
		return SubagentUsageRun{}, parseMetaSkip
	}
	if _, referenced := runIDs[runID]; !referenced {
		return SubagentUsageRun{}, parseMetaSkip
	}
	agent, ok := data["agent"].(string)
	if !ok || len(agent) == 0 || len(agent) > 512 {
		return SubagentUsageRun{}, parseMetaInvalid
	}
	name := filepath.Base(path)
	expected := runID + "_" + subagentSafeAgentCharPattern.ReplaceAllString(agent, "_")
	if !strings.HasPrefix(name, expected) || !subagentMetaSuffixPattern.MatchString(name[len(expected):]) {
		return SubagentUsageRun{}, parseMetaSkip
	}

	usage, ok := asObject(data["usage"])
	if !ok {
		return SubagentUsageRun{}, parseMetaInvalid
	}
	for _, field := range []string{"input", "output", "cacheRead", "cacheWrite"} {
		if _, valid := asNonNegativeFloat(usage[field]); !valid {
			return SubagentUsageRun{}, parseMetaInvalid
		}
	}
	cost, priced := asNonNegativeFloat(usage["cost"])
	return SubagentUsageRun{
		ID:           runID + "/" + name,
		RunID:        runID,
		Agent:        agent,
		MetadataPath: path,
		Cost:         cost,
		Priced:       priced,
	}, parseMetaOK
}

// CollectSubagentUsage collects subagent usage from session entries and optional live
// artifact references without requiring a session file or working directory.
func CollectSubagentUsage(ctx context.Context, entries []map[string]any, liveRefs []MetadataReferences) SubagentUsageSnapshot {
	return RefreshSubagentUsage(ctx, SubagentUsageOptions{
		Entries:  entries,
		LiveRefs: liveRefs,
	})
}

// RefreshSubagentUsage reads session-owned metadata and projects numeric usage history
// from native diagnostic events with bounded reads and symlink/path checks.
func RefreshSubagentUsage(ctx context.Context, opts SubagentUsageOptions) SubagentUsageSnapshot {
	snapshot := EmptySubagentUsage()
	refs := mergeMetadataReferences(SessionSubagentReferences(opts.Entries), opts.LiveRefs...)
	if len(refs.RunIDs) == 0 {
		return snapshot
	}

	session := SubagentSessionIdentity{
		SessionFile: opts.SessionFile,
		SessionID:   opts.SessionID,
	}
	exp, ok := expandAsyncStatuses(ctx, refs, session)
	if !ok {
		return snapshot
	}
	snapshot.Pending = len(exp.pendingRuns)

	candidates, limited, ok := findMetadataCandidates(ctx, exp, opts.CWD, opts.SessionFile)
	if !ok {
		return snapshot
	}
	snapshot.Limited = limited

	type stampedRun struct {
		run       SubagentUsageRun
		timestamp float64
	}
	foundRuns := make(map[string]struct{})
	runsByID := make(map[string]stampedRun)
	seenPaths := make(map[string]struct{})

	for _, candidate := range candidates {
		if ctx != nil && ctx.Err() != nil {
			return snapshot
		}
		resolved, err := filepath.EvalSymlinks(candidate)
		if err != nil {
			snapshot.Unavailable++
			continue
		}
		if _, seen := seenPaths[resolved]; seen {
			continue
		}
		if !isReferencedMetadataName(filepath.Base(resolved), exp.runIDs) {
			continue
		}
		seenPaths[resolved] = struct{}{}

		data, err := readArtifactJSON(ctx, resolved)
		if err != nil {
			snapshot.Unavailable++
			continue
		}
		run, outcome := parseMetadataRun(resolved, data, exp.runIDs)
		switch outcome {
		case parseMetaSkip:
			continue
		case parseMetaInvalid:
			snapshot.Unavailable++
			continue
		case parseMetaOK:
			ts, _ := asNonNegativeFloat(data["timestamp"])
			existing, exists := runsByID[run.ID]
			if !exists || ts > existing.timestamp {
				runsByID[run.ID] = stampedRun{run: run, timestamp: ts}
			}
			foundRuns[run.RunID] = struct{}{}
		}
	}

	runs := make([]SubagentUsageRun, 0, len(runsByID))
	for _, entry := range runsByID {
		runs = append(runs, entry.run)
	}
	sort.Slice(runs, func(i, j int) bool {
		return runs[i].ID < runs[j].ID
	})
	snapshot.Runs = runs

	historySeries, historyUnavailable := ReadSubagentCostHistory(ctx, exp.historySources)
	filteredHistory := make([]SubagentCostSeries, 0, len(historySeries))
	for _, series := range historySeries {
		var matches []SubagentUsageRun
		for _, run := range snapshot.Runs {
			if run.RunID == series.RunID && run.Agent == series.Agent {
				matches = append(matches, run)
			}
		}
		var saved *SubagentUsageRun
		if len(matches) == 1 {
			saved = &matches[0]
		} else if len(matches) > 1 {
			suffix := "_" + strconv.Itoa(series.StepIndex) + "_meta.json"
			for i := range matches {
				if strings.HasSuffix(matches[i].MetadataPath, suffix) {
					saved = &matches[i]
					break
				}
			}
		}
		lastCost := 0.0
		if len(series.Points) > 0 {
			lastCost = series.Points[len(series.Points)-1].Cost
		}
		consistent := saved == nil || !saved.Priced || math.Abs(saved.Cost-lastCost) <= subagentCostTolerance
		if !consistent {
			historyUnavailable++
			continue
		}
		filteredHistory = append(filteredHistory, series)
	}
	snapshot.CostHistory = filteredHistory
	snapshot.HistoryUnavailable = historyUnavailable

	// Missing run IDs are not zero-cost runs. This is a reference count, not a child count.
	for id := range exp.runIDs {
		if _, found := foundRuns[id]; found {
			continue
		}
		if _, isRoot := exp.workflowRoots[id]; isRoot {
			continue
		}
		if _, isPending := exp.pendingRuns[id]; isPending {
			continue
		}
		snapshot.Unavailable++
	}

	return snapshot
}

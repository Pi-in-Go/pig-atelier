package piatelier

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
)

const (
	maxSubagentEventsBytes        = 2 * 1024 * 1024
	maxSubagentTotalBytes         = 8 * 1024 * 1024
	maxSubagentCostPoints         = 2048
	maxSubagentEventsCacheEntries = 128
)

// SubagentCostPoint is one observed cumulative-cost point in a subagent run's cost history.
type SubagentCostPoint struct {
	At   int64   `json:"at"`
	Cost float64 `json:"cost"`
}

// SubagentCostSeries holds one child step's cumulative cost history over elapsed time.
type SubagentCostSeries struct {
	ID        string              `json:"id"`
	RunID     string              `json:"runId"`
	StepIndex int                 `json:"stepIndex"`
	Agent     string              `json:"agent"`
	StartedAt int64               `json:"startedAt"`
	Points    []SubagentCostPoint `json:"points"`
	Partial   bool                `json:"partial"`
}

// SubagentCostStep describes a step within a SubagentCostSource.
type SubagentCostStep struct {
	Agent        string
	StartedAt    int64
	HasStartedAt bool
}

// SubagentCostSource locates a session-owned subagent run's events.jsonl directory.
type SubagentCostSource struct {
	RunID        string
	Directory    string
	StartedAt    int64
	HasStartedAt bool
	Steps        []SubagentCostStep
}

// readBoundedFile opens path non-blocking (preventing FIFOs from stalling), checks
// that it is a regular file no larger than maxBytes, and reads up to its opened size.
func readBoundedFile(ctx context.Context, path string, maxBytes int64) ([]byte, error) {
	if maxBytes < 0 {
		return nil, fmt.Errorf("unreadable file: %s", path)
	}
	if ctx != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxBytes {
		return nil, fmt.Errorf("unreadable file: %s", path)
	}
	size := info.Size()
	if size == 0 {
		return nil, nil
	}
	buf := make([]byte, size)
	total := 0
	for total < len(buf) {
		if ctx != nil && ctx.Err() != nil {
			return buf[:total], ctx.Err()
		}
		n, readErr := f.Read(buf[total:])
		if n > 0 {
			total += n
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				break
			}
			return nil, readErr
		}
		if n == 0 {
			break
		}
	}
	return buf[:total], nil
}

func asObject(v any) (map[string]any, bool) {
	if v == nil {
		return nil, false
	}
	m, ok := v.(map[string]any)
	return m, ok
}

func asNonNegativeFloat(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		if !math.IsNaN(n) && !math.IsInf(n, 0) && n >= 0 {
			return n, true
		}
	case int:
		if n >= 0 {
			return float64(n), true
		}
	case int64:
		if n >= 0 {
			return float64(n), true
		}
	case json.Number:
		if f, err := n.Float64(); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) && f >= 0 {
			return f, true
		}
	}
	return 0, false
}

func asNonNegativeInt64(v any) (int64, bool) {
	f, ok := asNonNegativeFloat(v)
	if !ok || f > float64(math.MaxInt64) {
		return 0, false
	}
	return int64(f), true
}

func asExactInt(v any) (int, bool) {
	switch n := v.(type) {
	case int:
		return n, true
	case int64:
		return int(n), true
	case float64:
		if !math.IsNaN(n) && !math.IsInf(n, 0) && math.Trunc(n) == n {
			return int(n), true
		}
	case json.Number:
		if i, err := n.Int64(); err == nil {
			return int(i), true
		}
		if f, err := n.Float64(); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) && math.Trunc(f) == f {
			return int(f), true
		}
	}
	return 0, false
}

type cachedEventsFile struct {
	info      os.FileInfo
	ino       uint64
	size      int64
	mtimeNs   int64
	ctimeNs   int64
	sourceKey string
	runs      []SubagentCostSeries
}

var (
	eventsFileCacheMu    sync.Mutex
	eventsFileCache      = make(map[string]cachedEventsFile)
	eventsFileCacheOrder []string
)

func subagentCostSourceSignature(source SubagentCostSource) string {
	var b strings.Builder
	b.WriteString(source.RunID)
	b.WriteByte(0)
	if source.HasStartedAt {
		b.WriteString(strconv.FormatInt(source.StartedAt, 10))
	}
	b.WriteByte(0)
	for _, step := range source.Steps {
		b.WriteString(step.Agent)
		b.WriteByte(':')
		if step.HasStartedAt {
			b.WriteString(strconv.FormatInt(step.StartedAt, 10))
		}
		b.WriteByte(',')
	}
	return b.String()
}

func cloneSubagentCostSeries(runs []SubagentCostSeries) []SubagentCostSeries {
	cloned := make([]SubagentCostSeries, len(runs))
	for i, run := range runs {
		cp := run
		cp.Points = append([]SubagentCostPoint(nil), run.Points...)
		cloned[i] = cp
	}
	return cloned
}

// fileStatIdentity extracts inode and change time from the platform stat record when
// available; callers also compare os.SameFile so identity checks stay portable.
func fileStatIdentity(info os.FileInfo) (uint64, int64) {
	if info == nil {
		return 0, 0
	}
	v := reflect.ValueOf(info.Sys())
	if !v.IsValid() {
		return 0, 0
	}
	if v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return 0, 0
		}
		v = v.Elem()
	}
	if v.Kind() != reflect.Struct {
		return 0, 0
	}
	var ino uint64
	if f := v.FieldByName("Ino"); f.IsValid() && f.CanUint() {
		ino = f.Uint()
	}
	var ctimeNs int64
	for _, name := range []string{"Ctim", "Ctimespec"} {
		f := v.FieldByName(name)
		if !f.IsValid() || f.Kind() != reflect.Struct {
			continue
		}
		var sec, nsec int64
		if sf := f.FieldByName("Sec"); sf.IsValid() && sf.CanInt() {
			sec = sf.Int()
		}
		if nf := f.FieldByName("Nsec"); nf.IsValid() && nf.CanInt() {
			nsec = nf.Int()
		}
		ctimeNs = sec*1_000_000_000 + nsec
		break
	}
	return ino, ctimeNs
}

func parseSubagentCostEventsText(text string, source SubagentCostSource) []SubagentCostSeries {
	// Ignore an append in progress. Re-reading after the next refresh recovers it.
	var lines []string
	if lastNL := strings.LastIndexByte(text, '\n'); lastNL >= 0 {
		lines = strings.Split(text[:lastNL+1], "\n")
	}

	runs := make(map[int]*SubagentCostSeries, len(source.Steps))
	// Reserve identities before their first reply so curves do not change colors as siblings report.
	for idx, step := range source.Steps {
		var startedAt int64
		hasStart := false
		if step.HasStartedAt && step.StartedAt >= 0 {
			startedAt = step.StartedAt
			hasStart = true
		} else if source.HasStartedAt && source.StartedAt >= 0 {
			startedAt = source.StartedAt
			hasStart = true
		}
		if hasStart {
			runs[idx] = &SubagentCostSeries{
				ID:        fmt.Sprintf("%s:%d", source.RunID, idx),
				RunID:     source.RunID,
				StepIndex: idx,
				Agent:     step.Agent,
				StartedAt: startedAt,
				Points:    []SubagentCostPoint{{At: startedAt, Cost: 0}},
				Partial:   false,
			}
		}
	}

	corrupt := false
	seen := make(map[string]struct{})
	for _, line := range lines {
		if line == "" {
			continue
		}
		var raw any
		if err := json.Unmarshal([]byte(line), &raw); err != nil {
			corrupt = true
			continue
		}
		event, ok := asObject(raw)
		if !ok {
			continue
		}
		// JSON escapes such as "message\u005fend" decode to the same event type here.
		if event["type"] != "message_end" ||
			event["subagentSource"] != "child" ||
			event["subagentRunId"] != source.RunID {
			continue
		}
		idx, ok := asExactInt(event["subagentStepIndex"])
		if !ok || idx < 0 || idx >= len(source.Steps) {
			continue
		}
		step := source.Steps[idx]
		msg, ok := asObject(event["message"])
		if !ok || event["subagentAgent"] != step.Agent || msg["role"] != "assistant" {
			continue
		}
		run := runs[idx]
		if run == nil {
			continue
		}

		// Project accounting fields only. No content, prompt or tool arguments leave this reader.
		at, atOK := asNonNegativeInt64(event["observedAt"])
		usageObj, _ := asObject(msg["usage"])
		costObj, _ := asObject(usageObj["cost"])
		cost, costOK := asNonNegativeFloat(costObj["total"])
		if !atOK || !costOK || at < run.StartedAt {
			run.Partial = true
			continue
		}

		// The same mirrored accounting event must not add cost twice.
		keyBytes, _ := json.Marshal([]any{idx, at, msg["timestamp"], cost})
		key := string(keyBytes)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}

		// Every run starts with its zero-cost baseline, so a previous point always exists.
		prev := run.Points[len(run.Points)-1]
		if at < prev.At || len(run.Points) >= maxSubagentCostPoints {
			run.Partial = true
			continue
		}
		total := prev.Cost + cost
		if math.IsNaN(total) || math.IsInf(total, 0) {
			run.Partial = true
			continue
		}
		// Distinct replies may share a millisecond; keep every observation and the zero baseline.
		run.Points = append(run.Points, SubagentCostPoint{At: at, Cost: total})
	}

	result := make([]SubagentCostSeries, 0, len(runs))
	for _, run := range runs {
		if corrupt {
			run.Partial = true
		}
		result = append(result, *run)
	}
	sort.Slice(result, func(i, j int) bool {
		return result[i].ID < result[j].ID
	})
	return result
}

// ReadSubagentCostHistory reads cumulative cost curves from session-owned subagent
// events.jsonl files with bounded reads, deduplication of mirrored accounting events,
// monotonic timestamp validation, partial/corrupt flagging, a stat-keyed file cache,
// and deterministic sorting. Sources must already have passed the session-owner and
// referenced-run checks.
func ReadSubagentCostHistory(ctx context.Context, sources []SubagentCostSource) ([]SubagentCostSeries, int) {
	var series []SubagentCostSeries
	unavailable := 0
	remainingBytes := int64(maxSubagentTotalBytes)

	for _, source := range sources {
		if ctx != nil && ctx.Err() != nil {
			break
		}
		limit := int64(maxSubagentEventsBytes)
		if remainingBytes < limit {
			limit = remainingBytes
		}
		filePath := filepath.Join(source.Directory, "events.jsonl")
		sourceKey := subagentCostSourceSignature(source)
		info, err := os.Stat(filePath)
		if err != nil {
			if ctx != nil && ctx.Err() != nil {
				break
			}
			unavailable++
			continue
		}
		if ctx != nil && ctx.Err() != nil {
			break
		}
		if !info.Mode().IsRegular() || info.Size() > limit {
			unavailable++
			continue
		}
		ino, ctimeNs := fileStatIdentity(info)
		mtimeNs := info.ModTime().UnixNano()
		eventsFileCacheMu.Lock()
		cached, hit := eventsFileCache[filePath]
		eventsFileCacheMu.Unlock()
		if hit && cached.sourceKey == sourceKey && cached.size == info.Size() && cached.mtimeNs == mtimeNs &&
			cached.ctimeNs == ctimeNs && (cached.ino == 0 || ino == 0 || cached.ino == ino) &&
			(cached.info == nil || os.SameFile(cached.info, info)) {
			remainingBytes -= info.Size()
			series = append(series, cloneSubagentCostSeries(cached.runs)...)
			continue
		}
		buf, err := readBoundedFile(ctx, filePath, limit)
		if err != nil {
			if ctx != nil && ctx.Err() != nil {
				break
			}
			unavailable++
			continue
		}
		remainingBytes -= int64(len(buf))
		if ctx != nil && ctx.Err() != nil {
			break
		}
		parsed := parseSubagentCostEventsText(string(buf), source)
		eventsFileCacheMu.Lock()
		if _, exists := eventsFileCache[filePath]; !exists && len(eventsFileCache) >= maxSubagentEventsCacheEntries && len(eventsFileCacheOrder) > 0 {
			delete(eventsFileCache, eventsFileCacheOrder[0])
			eventsFileCacheOrder = eventsFileCacheOrder[1:]
		}
		if _, exists := eventsFileCache[filePath]; !exists {
			eventsFileCacheOrder = append(eventsFileCacheOrder, filePath)
		}
		eventsFileCache[filePath] = cachedEventsFile{
			info:      info,
			ino:       ino,
			size:      int64(len(buf)),
			mtimeNs:   mtimeNs,
			ctimeNs:   ctimeNs,
			sourceKey: sourceKey,
			runs:      cloneSubagentCostSeries(parsed),
		}
		eventsFileCacheMu.Unlock()
		series = append(series, parsed...)
	}

	unique := make(map[string]SubagentCostSeries, len(series))
	for _, run := range series {
		prev, exists := unique[run.ID]
		runLast := int64(0)
		if len(run.Points) > 0 {
			runLast = run.Points[len(run.Points)-1].At
		}
		prevLast := int64(0)
		if exists && len(prev.Points) > 0 {
			prevLast = prev.Points[len(prev.Points)-1].At
		}
		if !exists || runLast > prevLast {
			unique[run.ID] = run
		}
	}

	out := make([]SubagentCostSeries, 0, len(unique))
	for _, run := range unique {
		out = append(out, run)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].StartedAt != out[j].StartedAt {
			return out[i].StartedAt < out[j].StartedAt
		}
		return out[i].ID < out[j].ID
	})
	return out, unavailable
}

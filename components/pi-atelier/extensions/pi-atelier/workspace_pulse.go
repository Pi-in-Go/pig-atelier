package piatelier

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	gitInspectTimeout = 2 * time.Second
	maxChangedFiles   = 50
)

// emptyTreeHash is Git's well-known empty tree, the diff baseline for an unborn repository.
const emptyTreeHash = "4b825dc642cb6eb9a060e54bf8d69288fbee4904"

type ChangedFileStatus string

const (
	FileStatusModified ChangedFileStatus = "modified"
	FileStatusBinary   ChangedFileStatus = "binary"
	FileStatusNew      ChangedFileStatus = "new"
	FileStatusConflict ChangedFileStatus = "conflict"
)

type ChangedFile struct {
	Path    string            `json:"path"`
	Status  ChangedFileStatus `json:"status"`
	Added   int               `json:"added,omitempty"`
	Removed int               `json:"removed,omitempty"`
}

type WorkspacePulseStatus string

const (
	PulseInspecting  WorkspacePulseStatus = "inspecting"
	PulseClean       WorkspacePulseStatus = "clean"
	PulseChanged     WorkspacePulseStatus = "changed"
	PulseConflict    WorkspacePulseStatus = "conflict"
	PulseNotRepo     WorkspacePulseStatus = "not-repo"
	PulseUnavailable WorkspacePulseStatus = "unavailable"
)

type WorkspacePulse struct {
	Status         WorkspacePulseStatus `json:"status"`
	Branch         string               `json:"branch,omitempty"`
	Dirty          bool                 `json:"dirty"`
	TrackedFiles   int                  `json:"trackedFiles,omitempty"`
	UntrackedFiles int                  `json:"untrackedFiles,omitempty"`
	LinesAdded     int                  `json:"linesAdded,omitempty"`
	LinesRemoved   int                  `json:"linesRemoved,omitempty"`
	Conflicts      int                  `json:"conflicts,omitempty"`
	Files          []ChangedFile        `json:"files,omitempty"`
}

type GitRunner func(ctx context.Context, cwd string, args ...string) (string, error)

func DefaultGitRunner(ctx context.Context, cwd string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = cwd
	out, err := cmd.Output()
	return string(out), err
}

// WorkspacePulseInspection pairs a workspace pulse with the verified repository root.
type WorkspacePulseInspection struct {
	Pulse WorkspacePulse
	Root  string
}

// InspectWorkspacePulse runs read-only git commands to compute branch, dirty state,
// and per-file added/removed line counts.
func InspectWorkspacePulse(parent context.Context, cwd string, run GitRunner) WorkspacePulse {
	return InspectWorkspacePulseWithRoot(parent, cwd, "", run).Pulse
}

// InspectWorkspacePulseWithRoot runs read-only git commands to compute branch, dirty state,
// and per-file added/removed line counts. knownRoot is a previously verified repository root
// for cwd; when its .git marker is intact and no nearer .git marker exists, discovery is skipped.
func InspectWorkspacePulseWithRoot(parent context.Context, cwd, knownRoot string, run GitRunner) WorkspacePulseInspection {
	unavailable := func(branch, root string) WorkspacePulseInspection {
		return WorkspacePulseInspection{
			Pulse: WorkspacePulse{Status: PulseUnavailable, Branch: branch},
			Root:  root,
		}
	}
	if cwd == "" {
		return unavailable("", "")
	}
	if run == nil {
		run = DefaultGitRunner
	}
	ctx, cancel := context.WithTimeout(parent, gitInspectTimeout)
	defer cancel()

	var root string
	var statusOut string
	if knownRoot != "" && canReuseKnownRoot(cwd, knownRoot) {
		out, err := run(ctx, knownRoot, "--no-optional-locks", "status", "--porcelain=v2", "-z", "--branch", "--untracked-files=all")
		if err == nil {
			root = knownRoot
			statusOut = out
		} else if ctx.Err() != nil {
			return unavailable("", "")
		}
		// Repository root may have moved or been deleted; fall back to full discovery.
	}
	if root == "" {
		topOut, err := run(ctx, cwd, "rev-parse", "--show-toplevel")
		if err != nil || strings.TrimSpace(topOut) == "" {
			if ctx.Err() != nil {
				return unavailable("", "")
			}
			return WorkspacePulseInspection{Pulse: WorkspacePulse{Status: PulseNotRepo}}
		}
		root = strings.TrimSpace(topOut)
		out, err := run(ctx, root, "--no-optional-locks", "status", "--porcelain=v2", "-z", "--branch", "--untracked-files=all")
		if err != nil {
			if ctx.Err() != nil {
				return unavailable("", root)
			}
			return unavailable("", root)
		}
		statusOut = out
	}

	status := parseStatusV2(statusOut)
	if !status.valid {
		return unavailable(SanitizeInline(status.branch), root)
	}
	pulse := WorkspacePulse{
		Status:         PulseClean,
		Branch:         SanitizeInline(status.branch),
		TrackedFiles:   status.trackedFiles,
		UntrackedFiles: status.untrackedFiles,
		Conflicts:      status.conflicts,
	}
	var numstatFiles []ChangedFile
	// Untracked files have no HEAD diff. Conflicts and changed submodules count as tracked.
	if status.trackedFiles > 0 {
		// `# branch.oid` already gives the exact HEAD commit OID (or `(initial)` for unborn
		// repos), avoiding a separate `git rev-parse --verify HEAD^{tree}` on every refresh.
		baseline := status.oid
		if status.unborn {
			baseline = emptyTreeHash
		}
		if baseline == "" {
			headOut, err := run(ctx, root, "rev-parse", "--verify", "HEAD^{tree}")
			if err != nil {
				return unavailable(pulse.Branch, root)
			}
			baseline = strings.TrimSpace(headOut)
			if baseline == "" {
				return unavailable(pulse.Branch, root)
			}
		}
		numstatOut, err := run(ctx, root, "--no-optional-locks", "diff", "--numstat", "-z", "--find-renames", baseline, "--")
		if err != nil {
			return unavailable(pulse.Branch, root)
		}
		pulse.LinesAdded, pulse.LinesRemoved, numstatFiles = parseNumstatV2(numstatOut, status.submodulePaths)
	}
	pulse.Files = buildChangedFilesV2(status, numstatFiles)
	pulse.Dirty = pulse.TrackedFiles > 0 || pulse.UntrackedFiles > 0
	if pulse.Conflicts > 0 {
		pulse.Status = PulseConflict
	} else if pulse.Dirty {
		pulse.Status = PulseChanged
	}
	return WorkspacePulseInspection{Pulse: pulse, Root: root}
}

func hasGitMarker(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, ".git"))
	return err == nil
}

// canReuseKnownRoot verifies knownRoot still has its own .git marker and contains cwd
// without any nearer .git marker between them (e.g. a nested `git init`).
func canReuseKnownRoot(cwd, knownRoot string) bool {
	resolvedCwd, err := filepath.Abs(cwd)
	if err != nil {
		return false
	}
	resolvedRoot, err := filepath.Abs(knownRoot)
	if err != nil {
		return false
	}
	resolvedCwd = filepath.Clean(resolvedCwd)
	resolvedRoot = filepath.Clean(resolvedRoot)
	if !hasGitMarker(resolvedRoot) {
		return false
	}
	rel, err := filepath.Rel(resolvedRoot, resolvedCwd)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return false
	}
	current := resolvedCwd
	for current != resolvedRoot {
		if hasGitMarker(current) {
			return false
		}
		parent := filepath.Dir(current)
		if parent == current {
			return false
		}
		current = parent
	}
	return true
}

type parsedStatusV2 struct {
	valid          bool
	branch         string
	oid            string
	unborn         bool
	trackedFiles   int
	untrackedFiles int
	conflicts      int
	submodulePaths map[string]struct{}
	untrackedPaths []string
	conflictPaths  []string
}

func parseStatusV2(output string) parsedStatusV2 {
	parsed := parsedStatusV2{submodulePaths: make(map[string]struct{})}
	var sawBranchOID, sawBranchHead bool
	records := strings.Split(output, "\x00")
	for index := 0; index < len(records); index++ {
		record := records[index]
		if strings.HasPrefix(record, "# branch.oid ") {
			sawBranchOID = true
			oid := strings.TrimSpace(strings.TrimPrefix(record, "# branch.oid "))
			parsed.unborn = oid == "(initial)"
			if oid != "" && !parsed.unborn && !strings.HasPrefix(oid, "(") {
				parsed.oid = oid
			}
			continue
		}
		if strings.HasPrefix(record, "# branch.head ") {
			sawBranchHead = true
			branch := strings.TrimSpace(strings.TrimPrefix(record, "# branch.head "))
			if branch == "(detached)" {
				branch = "detached"
			}
			parsed.branch = branch
			continue
		}
		if strings.HasPrefix(record, "? ") {
			parsed.untrackedFiles++
			if len(parsed.untrackedPaths) < maxChangedFiles {
				parsed.untrackedPaths = append(parsed.untrackedPaths, filepath.ToSlash(record[2:]))
			}
			continue
		}
		if len(record) < 2 || record[1] != ' ' {
			continue
		}
		kind := record[0]
		if kind != '1' && kind != '2' && kind != 'u' {
			continue
		}
		parsed.trackedFiles++
		if kind == 'u' {
			parsed.conflicts++
		}
		fields := strings.Split(record, " ")
		submodule := ""
		if len(fields) > 2 {
			submodule = fields[2]
		}
		pathIndex := 8
		if kind == 'u' {
			pathIndex = 10
		} else if kind == '2' {
			pathIndex = 9
		}
		path := ""
		if len(fields) > pathIndex {
			path = filepath.ToSlash(strings.Join(fields[pathIndex:], " "))
		}
		if strings.HasPrefix(submodule, "S") && path != "" {
			parsed.submodulePaths[path] = struct{}{}
		}
		if kind == 'u' && path != "" && !strings.HasPrefix(submodule, "S") && len(parsed.conflictPaths) < maxChangedFiles {
			parsed.conflictPaths = append(parsed.conflictPaths, path)
		}
		if kind == '2' {
			// In -z output a rename record is followed by the original path record.
			index++
		}
	}
	parsed.valid = sawBranchOID && sawBranchHead
	return parsed
}

func parseNumstatV2(output string, submodulePaths map[string]struct{}) (int, int, []ChangedFile) {
	linesAdded, linesRemoved := 0, 0
	files := make([]ChangedFile, 0)
	records := strings.Split(output, "\x00")
	for index := 0; index < len(records); index++ {
		record := records[index]
		if record == "" {
			continue
		}
		firstTab := strings.IndexByte(record, '\t')
		if firstTab < 0 {
			continue
		}
		secondTab := strings.IndexByte(record[firstTab+1:], '\t')
		if secondTab < 0 {
			continue
		}
		secondTab += firstTab + 1
		addedText := record[:firstTab]
		removedText := record[firstTab+1 : secondTab]
		path := record[secondTab+1:]
		if path == "" {
			index += 2
			if index < len(records) {
				path = records[index]
			}
		}
		path = filepath.ToSlash(path)
		if _, isSubmodule := submodulePaths[path]; isSubmodule {
			continue
		}
		if addedText == "-" && removedText == "-" {
			files = append(files, ChangedFile{Path: path, Status: FileStatusBinary})
			continue
		}
		added, _ := strconv.Atoi(addedText)
		removed, _ := strconv.Atoi(removedText)
		linesAdded += added
		linesRemoved += removed
		files = append(files, ChangedFile{
			Path:    path,
			Status:  FileStatusModified,
			Added:   added,
			Removed: removed,
		})
	}
	return linesAdded, linesRemoved, files
}

func buildChangedFilesV2(status parsedStatusV2, numstatFiles []ChangedFile) []ChangedFile {
	conflicts := make(map[string]struct{}, len(status.conflictPaths))
	for _, path := range status.conflictPaths {
		conflicts[path] = struct{}{}
	}
	tracked := make([]ChangedFile, 0, len(numstatFiles))
	for _, file := range numstatFiles {
		if _, isConflict := conflicts[file.Path]; isConflict {
			file.Status = FileStatusConflict
		}
		tracked = append(tracked, file)
	}
	sort.SliceStable(tracked, func(i, j int) bool {
		ci := tracked[i].Status == FileStatusConflict
		cj := tracked[j].Status == FileStatusConflict
		if ci != cj {
			return ci
		}
		di := tracked[i].Added + tracked[i].Removed
		dj := tracked[j].Added + tracked[j].Removed
		if di != dj {
			return di > dj
		}
		return tracked[i].Path < tracked[j].Path
	})
	listed := make(map[string]struct{}, len(tracked))
	for _, file := range tracked {
		listed[file.Path] = struct{}{}
	}
	files := make([]ChangedFile, 0, len(status.conflictPaths)+len(tracked)+len(status.untrackedPaths))
	for _, path := range status.conflictPaths {
		if _, ok := listed[path]; !ok {
			files = append(files, ChangedFile{Path: path, Status: FileStatusConflict})
		}
	}
	files = append(files, tracked...)
	untracked := append([]string(nil), status.untrackedPaths...)
	sort.Strings(untracked)
	for _, path := range untracked {
		files = append(files, ChangedFile{Path: path, Status: FileStatusNew})
	}
	if len(files) > maxChangedFiles {
		files = files[:maxChangedFiles]
	}
	return files
}

// isReadOnlyPulseTool reports tools whose execution cannot change tracked files, so a
// mid-turn workspace pulse refresh after the tool is unnecessary.
func isReadOnlyPulseTool(name string) bool {
	switch name {
	case "read", "grep", "find", "ls", "todo":
		return true
	default:
		return false
	}
}

// ParseWorkspacePulse parses git status --porcelain=v1 and git diff --numstat outputs.
func ParseWorkspacePulse(branch, porcelain, numstat string) WorkspacePulse {
	pulse := WorkspacePulse{
		Status: PulseClean,
		Branch: SanitizeInline(branch),
	}

	type numstatEntry struct {
		added, removed int
		binary         bool
	}
	numstats := make(map[string]numstatEntry)
	if strings.ContainsRune(numstat, '\x00') {
		records := strings.Split(numstat, "\x00")
		for i := 0; i < len(records); i++ {
			rec := records[i]
			if rec == "" {
				continue
			}
			parts := strings.Split(rec, "\t")
			if len(parts) < 3 {
				continue
			}
			p := parts[2]
			if p == "" {
				// Rename/copy entry in -z mode: <add>\t<rem>\t\0<old>\0<new>\0
				if i+2 < len(records) {
					p = records[i+2]
					i += 2
				} else {
					continue
				}
			}
			p = filepath.ToSlash(p)
			if parts[0] == "-" || parts[1] == "-" {
				numstats[p] = numstatEntry{binary: true}
				continue
			}
			add, _ := strconv.Atoi(parts[0])
			rem, _ := strconv.Atoi(parts[1])
			numstats[p] = numstatEntry{added: add, removed: rem}
		}
	} else {
		for _, line := range strings.Split(numstat, "\n") {
			line = strings.TrimRight(line, "\r")
			if line == "" {
				continue
			}
			parts := strings.Split(line, "\t")
			if len(parts) < 3 {
				continue
			}
			p := filepath.ToSlash(strings.TrimSpace(parts[2]))
			if parts[0] == "-" || parts[1] == "-" {
				numstats[p] = numstatEntry{binary: true}
				continue
			}
			add, _ := strconv.Atoi(parts[0])
			rem, _ := strconv.Atoi(parts[1])
			numstats[p] = numstatEntry{added: add, removed: rem}
		}
	}

	seen := make(map[string]bool)
	var files []ChangedFile
	addEntry := func(xy, pathPart string) {
		if pathPart == "" || seen[pathPart] {
			return
		}
		seen[pathPart] = true

		switch {
		case isConflictCode(xy):
			pulse.Conflicts++
			pulse.TrackedFiles++
			files = append(files, ChangedFile{Path: pathPart, Status: FileStatusConflict})
		case xy == "??":
			pulse.UntrackedFiles++
			files = append(files, ChangedFile{Path: pathPart, Status: FileStatusNew})
		default:
			pulse.TrackedFiles++
			st := numstats[pathPart]
			if st.binary {
				files = append(files, ChangedFile{Path: pathPart, Status: FileStatusBinary})
			} else {
				pulse.LinesAdded += st.added
				pulse.LinesRemoved += st.removed
				files = append(files, ChangedFile{
					Path:    pathPart,
					Status:  FileStatusModified,
					Added:   st.added,
					Removed: st.removed,
				})
			}
		}
	}

	if strings.ContainsRune(porcelain, '\x00') {
		records := strings.Split(porcelain, "\x00")
		for i := 0; i < len(records); i++ {
			rec := records[i]
			if len(rec) < 4 {
				continue
			}
			xy := rec[:2]
			pathPart := filepath.ToSlash(rec[3:])
			// In -z porcelain v1, rename/copy entries are followed by an extra NUL-terminated source path.
			if xy[0] == 'R' || xy[0] == 'C' || xy[1] == 'R' || xy[1] == 'C' {
				i++
			}
			addEntry(xy, pathPart)
		}
	} else {
		for _, line := range strings.Split(porcelain, "\n") {
			line = strings.TrimRight(line, "\r")
			if len(line) < 4 {
				continue
			}
			xy := line[:2]
			pathPart := strings.TrimSpace(line[3:])
			if idx := strings.Index(pathPart, " -> "); idx >= 0 {
				pathPart = pathPart[idx+4:]
			}
			pathPart = filepath.ToSlash(strings.Trim(pathPart, `"`))
			addEntry(xy, pathPart)
		}
	}

	sort.SliceStable(files, func(i, j int) bool {
		ri := fileSortRank(files[i].Status)
		rj := fileSortRank(files[j].Status)
		if ri != rj {
			return ri < rj
		}
		di := files[i].Added + files[i].Removed
		dj := files[j].Added + files[j].Removed
		if di != dj {
			return di > dj
		}
		return files[i].Path < files[j].Path
	})
	if len(files) > maxChangedFiles {
		files = files[:maxChangedFiles]
	}

	pulse.Files = files
	pulse.Dirty = len(files) > 0
	if pulse.Conflicts > 0 {
		pulse.Status = PulseConflict
	} else if pulse.Dirty {
		pulse.Status = PulseChanged
	}
	return pulse
}

func isConflictCode(xy string) bool {
	return xy == "UU" || xy == "AA" || xy == "DD" || xy == "AU" || xy == "UA" || xy == "DU" || xy == "UD"
}

func fileSortRank(s ChangedFileStatus) int {
	switch s {
	case FileStatusConflict:
		return 0
	case FileStatusModified, FileStatusBinary:
		return 1
	default:
		return 2
	}
}

package piatelier

import (
	"context"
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
	fullArgs := make([]string, 0, len(args)+1)
	fullArgs = append(fullArgs, "--no-optional-locks")
	fullArgs = append(fullArgs, args...)
	cmd := exec.CommandContext(ctx, "git", fullArgs...)
	cmd.Dir = cwd
	out, err := cmd.Output()
	return string(out), err
}

// InspectWorkspacePulse runs read-only git commands to compute branch, dirty state,
// and per-file added/removed line counts.
func InspectWorkspacePulse(parent context.Context, cwd string, run GitRunner) WorkspacePulse {
	if cwd == "" {
		return WorkspacePulse{Status: PulseUnavailable}
	}
	if run == nil {
		run = DefaultGitRunner
	}
	ctx, cancel := context.WithTimeout(parent, gitInspectTimeout)
	defer cancel()

	topOut, err := run(ctx, cwd, "rev-parse", "--show-toplevel")
	if err != nil || strings.TrimSpace(topOut) == "" {
		if ctx.Err() != nil {
			return WorkspacePulse{Status: PulseUnavailable}
		}
		return WorkspacePulse{Status: PulseNotRepo}
	}

	branchOut, err := run(ctx, cwd, "symbolic-ref", "--quiet", "--short", "HEAD")
	branch := strings.TrimSpace(branchOut)
	if err != nil || branch == "" {
		if shaOut, shaErr := run(ctx, cwd, "rev-parse", "--short", "HEAD"); shaErr == nil {
			branch = strings.TrimSpace(shaOut)
		}
	}

	statusOut, err := run(ctx, cwd, "status", "--porcelain=v1", "-z", "-uall")
	if err != nil {
		return WorkspacePulse{Status: PulseUnavailable, Branch: branch}
	}

	numstatOut, _ := run(ctx, cwd, "diff", "--numstat", "-z", "HEAD")
	return ParseWorkspacePulse(branch, statusOut, numstatOut)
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

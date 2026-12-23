package main

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type pathCandidate struct {
	Display string // full path string to insert into input buffer
	IsDir   bool
}

// cleanDroppedPath normalizes a file path pasted or dragged into a Windows/POSIX terminal
// (stripping surrounding quotes, PowerShell "& " prefix, and trailing whitespace).
func cleanDroppedPath(raw string) string {
	s := strings.TrimSpace(raw)
	if strings.HasPrefix(s, "& ") {
		s = strings.TrimSpace(s[2:])
	}
	for len(s) >= 2 {
		if (s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'') {
			s = strings.TrimSpace(s[1 : len(s)-1])
		} else {
			break
		}
	}
	return s
}

// isExistingRegularFile checks whether raw (after unquoting) points to an existing regular file.
func isExistingRegularFile(raw string) (string, bool) {
	cleaned := cleanDroppedPath(raw)
	if cleaned == "" {
		return "", false
	}
	info, err := os.Stat(cleaned)
	if err != nil || info.IsDir() {
		return "", false
	}
	return cleaned, true
}

// splitDirPrefix splits a user-typed path into (directory to scan, typed dir prefix, filename prefix).
func splitDirPrefix(input string) (scanDir, dirPrefix, namePrefix string) {
	cleaned := cleanDroppedPath(input)
	if cleaned == "" {
		return ".", "", ""
	}
	lastSep := strings.LastIndexAny(cleaned, `/\`)
	if lastSep < 0 {
		return ".", "", cleaned
	}
	dirPrefix = cleaned[:lastSep+1]
	namePrefix = cleaned[lastSep+1:]
	scanDir = dirPrefix
	// On Windows, "C:\" must keep trailing slash; otherwise trim trailing slash unless root.
	if len(scanDir) > 1 && !(len(scanDir) == 3 && scanDir[1] == ':') {
		scanDir = strings.TrimRight(scanDir, `/\`)
		if scanDir == "" {
			scanDir = string(filepath.Separator)
		}
	}
	return scanDir, dirPrefix, namePrefix
}

// listPathCandidates returns matching files and subdirectories for live autocomplete.
// .txt files are ranked first, followed by directories, then other files.
func listPathCandidates(input string, maxItems int) []pathCandidate {
	scanDir, dirPrefix, namePrefix := splitDirPrefix(input)
	entries, err := os.ReadDir(scanDir)
	if err != nil {
		return nil
	}
	lowerPrefix := strings.ToLower(namePrefix)
	sep := string(filepath.Separator)
	if strings.Contains(dirPrefix, "/") && !strings.Contains(dirPrefix, `\`) {
		sep = "/"
	}

	var txtFiles, dirs, others []pathCandidate
	for _, e := range entries {
		name := e.Name()
		if lowerPrefix == "" && (strings.HasPrefix(name, ".") || strings.HasPrefix(name, "$")) {
			continue
		}
		if lowerPrefix != "" && !strings.HasPrefix(strings.ToLower(name), lowerPrefix) {
			continue
		}
		full := dirPrefix + name
		ext := strings.ToLower(filepath.Ext(name))
		if e.IsDir() {
			dirs = append(dirs, pathCandidate{Display: full + sep, IsDir: true})
		} else if ext == ".c" || ext == ".txt" {
			txtFiles = append(txtFiles, pathCandidate{Display: full, IsDir: false})
		} else if lowerPrefix != "" {
			others = append(others, pathCandidate{Display: full, IsDir: false})
		}
	}

	sortCands := func(list []pathCandidate) {
		sort.Slice(list, func(i, j int) bool {
			return strings.ToLower(list[i].Display) < strings.ToLower(list[j].Display)
		})
	}
	sortCands(txtFiles)
	sortCands(dirs)
	sortCands(others)

	all := make([]pathCandidate, 0, len(txtFiles)+len(dirs)+len(others))
	all = append(all, txtFiles...)
	all = append(all, dirs...)
	all = append(all, others...)
	if maxItems > 0 && len(all) > maxItems {
		all = all[:maxItems]
	}
	return all
}

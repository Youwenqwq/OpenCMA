package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCleanDroppedPath(t *testing.T) {
	cases := map[string]string{
		`"C:\Users\demo\hamming_12_8.txt" `:   `C:\Users\demo\hamming_12_8.txt`,
		`'C:\Users\demo\test file.txt'`:       `C:\Users\demo\test file.txt`,
		`& 'C:\Users\demo\hamming_12_8.txt'`:  `C:\Users\demo\hamming_12_8.txt`,
		`  .\hamming_12_8.txt  `:              `.\hamming_12_8.txt`,
	}
	for in, want := range cases {
		if got := cleanDroppedPath(in); got != want {
			t.Errorf("cleanDroppedPath(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestListPathCandidatesRanksTxtFirst(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"alpha.bin", "hamming_12_8.txt", "complex.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "samples"), 0700); err != nil {
		t.Fatal(err)
	}

	cands := listPathCandidates(dir+string(filepath.Separator), 10)
	if len(cands) != 3 {
		t.Fatalf("got %d candidates (%+v), want 3 (2 txt + 1 dir)", len(cands), cands)
	}
	if cands[0].IsDir || cands[1].IsDir || !cands[2].IsDir {
		t.Fatalf("expected .txt files before dir, got %+v", cands)
	}

	filtered := listPathCandidates(filepath.Join(dir, "HAM"), 10)
	if len(filtered) != 1 || filepath.Base(filtered[0].Display) != "hamming_12_8.txt" {
		t.Fatalf("case-insensitive prefix match failed: %+v", filtered)
	}
}

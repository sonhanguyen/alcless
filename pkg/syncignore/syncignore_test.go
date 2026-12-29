// Copyright The Alcoholless Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.
//
// SPDX-License-Identifier: Apache-2.0

package syncignore

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadGitignore(t *testing.T) {
	dir := t.TempDir()
	content := strings.Join([]string{
		"# a comment",
		"",
		"*.log",
		"build/", // trailing space stripped
		"\\#literal-hash",
		"\\!literal-bang",
		"trailing\\ ", // escaped trailing space preserved
	}, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(dir, ".gitignore"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := LoadGitignore(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"*.log", "build/", "#literal-hash", "!literal-bang", "trailing\\ "}
	if len(got) != len(want) {
		t.Fatalf("patterns = %q, want %q", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("patterns[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestLoadGitignoreMissing(t *testing.T) {
	got, err := LoadGitignore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if got != nil {
		t.Fatalf("patterns = %q, want nil", got)
	}
}

func TestToRsyncFilters(t *testing.T) {
	patterns := []string{"*.log", "build/", "!keep.log", "node_modules/"}
	got := ToRsyncFilters(patterns)
	// Reverse order, negation becomes "+".
	want := []string{"- node_modules/", "+ keep.log", "- build/", "- *.log"}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("filters = %q, want %q", got, want)
	}
	// A bare "!" is not a usable negation and must be dropped.
	if got := ToRsyncFilters([]string{"!"}); len(got) != 0 {
		t.Fatalf("filters = %q, want empty", got)
	}
}

func TestFiltersForIncludesDefaults(t *testing.T) {
	filters, err := FiltersFor(t.TempDir()) // no .gitignore
	if err != nil {
		t.Fatal(err)
	}
	if len(filters) == 0 || !strings.Contains(filters[len(filters)-1], ".git/") {
		t.Fatalf("expected default patterns last (first matched), got %q", filters)
	}
}

// TestRsyncRespectsIgnoreRules is a conformance test: it builds a fixture
// tree, syncs it with plain rsync plus the filters from FiltersFor, and
// compares the transferred set against git's own ignore decision
// (git check-ignore) for every fixture path.
func TestRsyncRespectsIgnoreRules(t *testing.T) {
	rsyncPath, err := exec.LookPath("rsync")
	if err != nil {
		t.Skip("rsync not available")
	}
	gitPath, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not available")
	}

	src := t.TempDir()
	// git must be initialised before the fixture is written: one of the
	// fixture paths lives inside .git, and a stray .git breaks init.
	if out, err := exec.Command(gitPath, "-C", src, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	files := map[string]string{
		"keep.txt":              "x",
		"error.log":             "x",
		"keep.log":              "x", // re-included via !keep.log
		"logs/nested.log":       "x", // *.log matches at any depth
		"node_modules/pkg/js/x": "x", // default pattern
		"__pycache__/a.pyc":     "x", // both __pycache__/ and *.pyc
		"build/out.bin":         "x", // anchored "build/"
		"deep/build/out.bin":    "x", // "build/" is unanchored: matches at any depth
		"vendor/lib.txt":        "x", // kept: not matched by any pattern
	}
	gitignore := strings.Join([]string{
		"# test fixture",
		"*.log",
		"!keep.log",
		"build/",
	}, "\n") + "\n"
	for rel, content := range files {
		p := filepath.Join(src, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(src, ".gitignore"), []byte(gitignore), 0o644); err != nil {
		t.Fatal(err)
	}

	patterns, err := LoadGitignore(src)
	if err != nil {
		t.Fatal(err)
	}
	patterns = append(append([]string{}, DefaultPatterns...), patterns...)
	rules := ToRsyncFilters(patterns)

	dst := t.TempDir()
	args := []string{"-ri", "--delete"}
	for _, r := range rules {
		args = append(args, "--filter="+r)
	}
	args = append(args, src+string(filepath.Separator), dst+"/")
	t.Logf("rsync args: %v", args)
	out, err := exec.Command(rsyncPath, args...).CombinedOutput()
	if err != nil {
		t.Fatalf("rsync failed: %v\n%s", err, out)
	}
	t.Logf("rsync output:\n%s", out)

	synced := map[string]bool{}
	err = filepath.WalkDir(dst, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			rel, err := filepath.Rel(dst, p)
			if err != nil {
				return err
			}
			synced[rel] = true
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	// Expected set from rsync itself (what actually arrived). Paths ignored
	// by the default patterns are asserted directly; the rest are
	// cross-checked against git's own ignore decision, which knows the
	// fixture .gitignore but not our defaults.
	defaultIgnored := map[string]bool{
		"node_modules/pkg/js/x": true, // node_modules/
		"__pycache__/a.pyc":     true, // __pycache__/ and *.pyc
	}
	for rel := range files {
		got := synced[rel]
		wantIgnored := defaultIgnored[rel]
		if !wantIgnored && gitPath != "" {
			wantIgnored = gitCheckIgnore(t, gitPath, src, rel)
		}
		if wantIgnored {
			if got {
				t.Errorf("%s: synced but expected ignored", rel)
			}
			continue
		}
		if !got {
			t.Errorf("%s: not synced but not ignored", rel)
		}
	}
	// .git internals exist (git init created them) and must never sync.
	if synced[".git/HEAD"] {
		t.Errorf(".git/HEAD: synced but the .git/ default pattern excludes it")
	}
}

// gitCheckIgnore asks git whether rel is ignored in src, mirroring how a
// real worktree would treat the file.
func gitCheckIgnore(t *testing.T, gitPath, src, rel string) bool {
	t.Helper()
	cmd := exec.Command(gitPath, "-C", src, "check-ignore", "-q", "--no-index", rel)
	err := cmd.Run()
	switch {
	case err == nil:
		return true
	case cmd.ProcessState.ExitCode() == 1:
		return false
	default:
		t.Fatalf("git check-ignore %s: %v", rel, err)
		return false
	}
}

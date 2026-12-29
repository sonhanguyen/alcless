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

// Package syncignore translates gitignore-style patterns into rsync filter
// rules, so that the file sync respects .gitignore and common ignore
// patterns in both directions (copy in, and copy back after confirmation).
//
// rsync evaluates filter rules during its own traversal, so rules written
// here are applied dynamically: files created after the initial sync are
// still subject to the same rules when they are synced back.
package syncignore

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
)

// DefaultPatterns are always applied, even when the directory has no
// .gitignore. VCS internals and dependency trees are almost never wanted
// inside a sandbox instance, and copying them is slow.
var DefaultPatterns = []string{
	".git/",
	".hg/",
	".svn/",
	"node_modules/",
	"__pycache__/",
	".DS_Store",
	"*.pyc",
}

// LoadGitignore reads the .gitignore in dir and returns its patterns, with
// comments and blank lines removed. A missing .gitignore is not an error.
// Only the root .gitignore is read; nested .gitignore files are not
// interpreted (their most common effect, ignoring dependency trees, is
// covered by DefaultPatterns and the root file).
func LoadGitignore(dir string) ([]string, error) {
	f, err := os.Open(filepath.Join(dir, ".gitignore"))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	defer f.Close()

	var patterns []string
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := scanner.Text()
		line = strings.TrimSuffix(line, "\r") // CRLF files
		if strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "\\#") || strings.HasPrefix(line, "\\!") {
			// Escaped literal "#" or "!": keep the pattern, drop the escape.
			line = line[1:]
		} else {
			line = trimUnescapedTrailingSpace(line)
			if line == "" {
				continue
			}
		}
		patterns = append(patterns, line)
	}
	return patterns, scanner.Err()
}

// trimUnescapedTrailingSpace strips trailing spaces, which gitignore treats
// as insignificant unless they are escaped with a backslash.
func trimUnescapedTrailingSpace(line string) string {
	for len(line) > 0 && (line[len(line)-1] == ' ' || line[len(line)-1] == '\t') {
		if strings.HasSuffix(line, "\\ ") || strings.HasSuffix(line, "\\\t") {
			break
		}
		line = line[:len(line)-1]
	}
	return line
}

// ToRsyncFilters converts gitignore-style patterns into rsync filter rules.
//
// gitignore semantics are last-match-wins while rsync applies the first
// matching rule, so the rules are emitted in reverse order. A negation
// ("!pattern") becomes an include ("+") rule; every other pattern becomes an
// exclude ("-") rule.
//
// The translation relies on the parts of the two pattern languages that
// agree: a pattern containing a slash is anchored to the sync root in both,
// a pattern without one matches at any depth in both, "*", "?" and "**"
// behave alike, and a trailing slash restricts the match to directories in
// both. gitignore can only re-include a file outside a directory that is
// itself excluded, which is also true of rsync traversal, so negations
// under an excluded directory behave the same on both sides.
func ToRsyncFilters(patterns []string) []string {
	filters := make([]string, 0, len(patterns))
	for i := len(patterns) - 1; i >= 0; i-- {
		p := patterns[i]
		if strings.HasPrefix(p, "!") {
			if p = strings.TrimPrefix(p, "!"); p != "" {
				filters = append(filters, "+ "+p)
			}
			continue
		}
		filters = append(filters, "- "+p)
	}
	return filters
}

// FiltersFor combines DefaultPatterns with the .gitignore found in dir and
// returns the resulting rsync filter rules. A missing .gitignore is not an
// error.
func FiltersFor(dir string) ([]string, error) {
	patterns := append([]string{}, DefaultPatterns...)
	gitignorePatterns, err := LoadGitignore(dir)
	if err != nil {
		return nil, err
	}
	patterns = append(patterns, gitignorePatterns...)
	return ToRsyncFilters(patterns), nil
}

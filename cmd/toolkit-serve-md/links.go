package main

import (
	"net/url"
	"path/filepath"
	"strings"
)

const workingDocsPrefix = ".working-docs/"

// rewriteLink resolves a relative link to another .md file, found in the
// Markdown file at the resolved path source, to a percent-encoded absolute
// path. It returns every other destination, and one that doesn't lead to a
// file this server would serve, unchanged. The result never has a scheme, host
// or port, because the browser's port can differ from the server's.
func rewriteLink(roots []string, source, dest string) string {
	if strings.HasPrefix(dest, "/") {
		return dest
	}

	beforeFragment, fragment, hasFragment := strings.Cut(dest, "#")

	link, err := url.Parse(beforeFragment)
	if err != nil || link.Scheme != "" || link.Host != "" || !strings.HasSuffix(link.Path, ".md") {
		return dest
	}

	for _, candidate := range linkCandidates(roots, source, link.Path) {
		resolved, _, err := resolveFile(roots, candidate)
		if err != nil {
			continue
		}

		target := url.URL{Path: resolved, RawQuery: link.RawQuery}

		if hasFragment {
			return target.String() + "#" + fragment
		}

		return target.String()
	}

	return dest
}

// linkCandidates returns the absolute paths that a relative link path can
// refer to, in order of preference.
func linkCandidates(roots []string, source, linkPath string) []string {
	dir := filepath.Dir(source)
	candidates := []string{filepath.Join(dir, linkPath)}

	rest, ok := strings.CutPrefix(filepath.Clean(linkPath), workingDocsPrefix)
	if !ok {
		return candidates
	}

	// .working-docs is normally a symlink from a coding repo to a docs repo.
	// Files inside the docs repo have no .working-docs above them, so also try
	// each level without the prefix.
	top := outermostRoot(roots, source)

	for level := dir; ; level = filepath.Dir(level) {
		candidates = append(candidates, filepath.Join(level, workingDocsPrefix, rest), filepath.Join(level, rest))

		if level == top || level == filepath.Dir(level) {
			return candidates
		}
	}
}

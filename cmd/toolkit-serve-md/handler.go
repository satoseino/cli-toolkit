package main

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	texttemplate "text/template"

	"github.com/satoseino/cli-toolkit/markdown"
)

type (
	// handler serves the Markdown files inside roots, which must be resolved
	// absolute folder paths. It keeps no state between requests.
	handler struct {
		logger *log.Logger
		roots  []string
	}

	// errorPage is the data of errorPageTemplate.
	errorPage struct {
		Title  string
		Path   string
		Reason string
		Script template.JS
	}
)

var (
	errNotFound     = errors.New("the file was not found")
	errNotMarkdown  = errors.New("the path is not a .md file")
	errOutsideRoots = errors.New("the file is outside " + rootsEnvVar)

	//go:embed error.html.tmplt
	errorPageText string

	errorPageTemplate = template.Must(template.New("error").Parse(errorPageText))

	//go:embed refresh.js.tmplt
	refreshScriptText string

	refreshScriptTemplate = texttemplate.Must(texttemplate.New("refresh").Parse(refreshScriptText))
)

// ServeHTTP implements [http.Handler].
func (h *handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)

		return
	}

	if !isLoopbackHost(r.Host) {
		http.Error(w, "forbidden host", http.StatusForbidden)

		return
	}

	path, stat, err := resolveFile(h.roots, r.URL.Path)
	if err != nil {
		h.writeNotFound(w, r, err)

		return
	}

	// stat predates the read, so that a write in between causes an extra
	// reload rather than a missed one.
	etag := fmt.Sprintf(`"%x-%x"`, stat.ModTime().UnixNano(), stat.Size())

	if r.Method == http.MethodHead {
		setPageHeaders(w, etag)

		return
	}

	src, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		h.writeNotFound(w, r, errNotFound)

		return
	}

	script := refreshScript(etag)

	var out []byte

	if err == nil {
		out, err = markdown.Render(
			src,
			markdown.WithHeadingIDs(),
			markdown.WithLinkRewriter(func(dest string) string { return rewriteLink(h.roots, path, dest) }),
			markdown.WithScript(script),
		)
	}

	setPageHeaders(w, etag)

	if err != nil {
		h.logger.Printf("failed to render %q: %s", path, err)
		h.writeErrorPage(w, http.StatusInternalServerError, errorPage{
			Title:  "Failed to render",
			Path:   r.URL.Path,
			Reason: err.Error(),
			Script: template.JS(script),
		})

		return
	}

	_, _ = w.Write(out)
}

func (h *handler) writeNotFound(w http.ResponseWriter, r *http.Request, reason error) {
	setPageHeaders(w, "")
	h.writeErrorPage(w, http.StatusNotFound, errorPage{
		Title:  "Not found",
		Path:   r.URL.Path,
		Reason: reason.Error(),
	})
}

func (h *handler) writeErrorPage(w http.ResponseWriter, status int, data errorPage) {
	var out bytes.Buffer

	if err := errorPageTemplate.Execute(&out, data); err != nil {
		h.logger.Printf("failed to render the error page: %s", err)
	}

	w.WriteHeader(status)

	_, _ = w.Write(out.Bytes())
}

// setPageHeaders sets the headers of an HTML page. An empty etag is left out.
func setPageHeaders(w http.ResponseWriter, etag string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")

	if etag != "" {
		w.Header().Set("ETag", etag)
	}
}

// refreshScript returns the script that reloads a page once the ETag of its
// file differs from etag.
func refreshScript(etag string) string {
	var out strings.Builder

	// Writing a string to a strings.Builder never fails.
	_ = refreshScriptTemplate.Execute(&out, etag)

	return out.String()
}

// isLoopbackHost reports whether the Host header names the local machine, with
// any port, because a port forward can change the port that the browser sees.
// Rejecting other names blocks DNS rebinding.
func isLoopbackHost(host string) bool {
	switch (&url.URL{Host: host}).Hostname() {
	case "localhost", "127.0.0.1", "::1":
		return true
	default:
		return false
	}
}

// resolveFile resolves the symlinks in an absolute path and returns the
// resolved path with its stat. It fails with errNotFound, errNotMarkdown or
// errOutsideRoots unless the resolved path is a regular .md file inside one of
// the roots.
func resolveFile(roots []string, path string) (string, fs.FileInfo, error) {
	resolved, err := filepath.EvalSymlinks(filepath.Clean("/" + path))
	if err != nil {
		return "", nil, errNotFound
	}

	if !strings.HasSuffix(resolved, ".md") {
		return "", nil, errNotMarkdown
	}

	if outermostRoot(roots, resolved) == "" {
		return "", nil, errOutsideRoots
	}

	stat, err := os.Stat(resolved)
	if err != nil {
		return "", nil, errNotFound
	}

	if !stat.Mode().IsRegular() {
		return "", nil, errNotMarkdown
	}

	return resolved, stat, nil
}

// outermostRoot returns the shortest root that contains the resolved path, or
// "" if none does.
func outermostRoot(roots []string, path string) string {
	outermost := ""

	for _, root := range roots {
		// Compare whole path segments: /a/docs doesn't contain /a/docs-private/x.md.
		prefix := strings.TrimSuffix(root, "/") + "/"

		if strings.HasPrefix(path, prefix) && (outermost == "" || len(root) < len(outermost)) {
			outermost = root
		}
	}

	return outermost
}

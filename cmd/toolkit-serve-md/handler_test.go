package main

import (
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// tree is a temp folder with its symlinks resolved (macOS's temp folder is
// behind one), so that expected paths can be compared with served ones.
type tree struct {
	t    *testing.T
	base string
}

func newTree(t *testing.T) tree {
	t.Helper()

	base, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)

	return tree{t: t, base: base}
}

func (tr tree) path(rel string) string {
	return filepath.Join(tr.base, rel)
}

func (tr tree) write(rel, contents string) string {
	tr.t.Helper()

	path := tr.path(rel)
	require.NoError(tr.t, os.MkdirAll(filepath.Dir(path), 0o750))
	require.NoError(tr.t, os.WriteFile(path, []byte(contents), 0o600))

	return path
}

func (tr tree) symlink(target, link string) {
	tr.t.Helper()

	require.NoError(tr.t, os.MkdirAll(filepath.Dir(tr.path(link)), 0o750))
	require.NoError(tr.t, os.Symlink(tr.path(target), tr.path(link)))
}

// serve starts the real handler with the given roots, relative to the tree.
func (tr tree) serve(roots ...string) *httptest.Server {
	tr.t.Helper()

	absolute := make([]string, len(roots))
	for i, root := range roots {
		absolute[i] = tr.path(root)
	}

	resolved, err := parseRoots(strings.Join(absolute, ":"), log.New(io.Discard, "", 0))
	require.NoError(tr.t, err)

	server := httptest.NewServer(&handler{roots: resolved, logger: log.New(io.Discard, "", 0)})
	tr.t.Cleanup(server.Close)

	return server
}

func fixture(t *testing.T, name string) string {
	t.Helper()

	contents, err := os.ReadFile(filepath.Join("testdata", name))
	require.NoError(t, err)

	return string(contents)
}

func request(t *testing.T, server *httptest.Server, method, path, host string) (*http.Response, string) {
	t.Helper()

	req, err := http.NewRequestWithContext(t.Context(), method, server.URL+(&url.URL{Path: path}).EscapedPath(), nil)
	require.NoError(t, err)

	if host != "" {
		req.Host = host
	}

	resp, err := server.Client().Do(req)
	require.NoError(t, err)

	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)

	return resp, string(body)
}

func TestServeDocument(t *testing.T) {
	tr := newTree(t)
	tr.write("docs/other.md", "# Risk\n")
	tr.symlink("docs", "link")

	for _, rel := range []string{"docs/a.md", "docs/with spaces/a b%20c.md"} {
		t.Run(rel, func(t *testing.T) {
			path := tr.write(rel, fixture(t, "document.md"))
			server := tr.serve("link")

			resp, body := request(t, server, http.MethodGet, path, "")
			assert.Equal(t, http.StatusOK, resp.StatusCode)
			assert.Equal(t, "text/html; charset=utf-8", resp.Header.Get("Content-Type"))
			assert.Equal(t, "no-cache", resp.Header.Get("Cache-Control"))
			assert.Contains(t, body, "<tr><td>title</td><td>Served document</td></tr>")
			assert.Contains(t, body, `<h1 id="some-title">Some Title</h1>`)

			etag := resp.Header.Get("ETag")
			require.Regexp(t, `^"[0-9a-f]+-[0-9a-f]+"$`, etag)
			assert.Contains(t, body, `const etag = "\"`+strings.Trim(etag, `"`)+`\"";`)

			head, headBody := request(t, server, http.MethodHead, path, "")
			assert.Equal(t, http.StatusOK, head.StatusCode)
			assert.Empty(t, headBody)

			for _, name := range []string{"ETag", "Content-Type", "Cache-Control"} {
				assert.Equal(t, resp.Header.Get(name), head.Header.Get(name), name)
			}
		})
	}

	t.Run("path with a double slash", func(t *testing.T) {
		resp, body := request(t, tr.serve("docs"), http.MethodGet, "/"+tr.path("docs/other.md"), "")
		assert.Equal(t, http.StatusOK, resp.StatusCode)
		// The path alone would be a protocol-relative URL to another host.
		assert.Contains(t, body, "fetch(location.origin + location.pathname,")
	})

	t.Run("through a symlink", func(t *testing.T) {
		resp, _ := request(t, tr.serve("docs"), http.MethodGet, tr.path("link/other.md"), "")
		assert.Equal(t, http.StatusOK, resp.StatusCode)
	})
}

func TestETagChangesWithFile(t *testing.T) {
	tr := newTree(t)
	path := tr.write("docs/a.md", "one")
	server := tr.serve("docs")

	before, _ := request(t, server, http.MethodHead, path, "")

	// Same size, so only the modification time differs.
	tr.write("docs/a.md", "two")
	require.NoError(t, os.Chtimes(path, time.Time{}, time.Now().Add(time.Microsecond)))

	after, body := request(t, server, http.MethodGet, path, "")
	assert.NotEqual(t, before.Header.Get("ETag"), after.Header.Get("ETag"))
	assert.Contains(t, body, "<p>two</p>")
}

func TestNotFound(t *testing.T) {
	tr := newTree(t)
	tr.write("docs/a.md", "a")
	tr.write("docs/a.txt", "secret")
	tr.write("docs/folder.md/a.md", "a")
	tr.write("docs-private/x.md", "secret")
	tr.write("outside/x.md", "secret")
	tr.symlink("outside/x.md", "docs/escape.md")
	tr.symlink("outside", "docs/escape")
	tr.symlink("docs/a.txt", "docs/disguised.md")

	server := tr.serve("docs")

	cases := []struct {
		reason error
		name   string
		path   string
	}{
		{name: "missing file", path: "docs/missing.md", reason: errNotFound},
		{name: "folder", path: "docs", reason: errNotMarkdown},
		{name: "folder named like a Markdown file", path: "docs/folder.md", reason: errNotMarkdown},
		{name: "other extension", path: "docs/a.txt", reason: errNotMarkdown},
		{name: "symlink to another extension", path: "docs/disguised.md", reason: errNotMarkdown},
		{name: "outside the roots", path: "outside/x.md", reason: errOutsideRoots},
		{name: "sibling with the root's name as prefix", path: "docs-private/x.md", reason: errOutsideRoots},
		{name: "symlinked file that leaves the roots", path: "docs/escape.md", reason: errOutsideRoots},
		{name: "symlinked folder that leaves the roots", path: "docs/escape/x.md", reason: errOutsideRoots},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp, body := request(t, server, http.MethodGet, tr.path(tc.path), "")
			assert.Equal(t, http.StatusNotFound, resp.StatusCode)
			assert.Equal(t, "text/html; charset=utf-8", resp.Header.Get("Content-Type"))
			assert.Contains(t, body, "<code>"+tr.path(tc.path)+"</code>")
			assert.Contains(t, body, tc.reason.Error())
			assert.NotContains(t, body, "secret")
		})
	}

	t.Run("dot segments that leave the roots", func(t *testing.T) {
		resp, body := request(t, server, http.MethodGet, tr.path("docs")+"/../outside/x.md", "")
		assert.Equal(t, http.StatusNotFound, resp.StatusCode)
		assert.Contains(t, body, errOutsideRoots.Error())
	})

	t.Run("path is escaped", func(t *testing.T) {
		_, body := request(t, server, http.MethodGet, "/<script>alert(1)</script>.md", "")
		assert.Contains(t, body, "/&lt;script&gt;alert(1)&lt;/script&gt;.md")
		assert.NotContains(t, body, "<script>")
	})
}

func TestHostAndMethod(t *testing.T) {
	tr := newTree(t)
	path := tr.write("docs/a.md", "a")
	server := tr.serve("docs")

	cases := []struct {
		method string
		host   string
		want   int
	}{
		{method: http.MethodGet, host: "localhost", want: http.StatusOK},
		{method: http.MethodGet, host: "localhost:54181", want: http.StatusOK},
		{method: http.MethodGet, host: "127.0.0.1:1", want: http.StatusOK},
		{method: http.MethodGet, host: "[::1]", want: http.StatusOK},
		{method: http.MethodGet, host: "[::1]:18090", want: http.StatusOK},
		{method: http.MethodGet, host: "evil.example", want: http.StatusForbidden},
		{method: http.MethodHead, host: "evil.example:18090", want: http.StatusForbidden},
		{method: http.MethodGet, host: "localhost.evil.example", want: http.StatusForbidden},
		{method: http.MethodPost, host: "localhost", want: http.StatusMethodNotAllowed},
		{method: http.MethodDelete, host: "evil.example", want: http.StatusMethodNotAllowed},
	}

	for _, tc := range cases {
		t.Run(tc.method+" "+tc.host, func(t *testing.T) {
			resp, _ := request(t, server, tc.method, path, tc.host)
			assert.Equal(t, tc.want, resp.StatusCode)
		})
	}
}

func TestMalformedFrontMatterRecovers(t *testing.T) {
	tr := newTree(t)
	path := tr.write("docs/a.md", fixture(t, "malformed.md"))
	server := tr.serve("docs")

	resp, body := request(t, server, http.MethodGet, path, "")
	assert.Equal(t, http.StatusInternalServerError, resp.StatusCode)
	assert.Equal(t, "text/html; charset=utf-8", resp.Header.Get("Content-Type"))
	assert.Contains(t, body, "failed to parse Markdown front matter: front matter starts with &#34;---&#34;")
	assert.Contains(t, body, "const etag = ")

	head, _ := request(t, server, http.MethodHead, path, "")
	assert.Equal(t, http.StatusOK, head.StatusCode)
	assert.Equal(t, resp.Header.Get("ETag"), head.Header.Get("ETag"))

	tr.write("docs/a.md", fixture(t, "document.md"))

	resp, _ = request(t, server, http.MethodGet, path, "")
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.NotEqual(t, head.Header.Get("ETag"), resp.Header.Get("ETag"))
}

func TestLinks(t *testing.T) {
	tr := newTree(t)
	tr.write("docs-repo/spec/007.md", "# Risk")
	tr.write("docs-repo/spec/with space#.md", "a")
	tr.write("docs-repo/session/nested/007.md", "a")
	tr.write("docs-repo/a.txt", "a")
	tr.write("code/docs/b.md", "a")
	tr.write("outside/x.md", "a")
	tr.symlink("docs-repo", "code/.working-docs")
	// A nested docs repo with its own .working-docs folder.
	tr.write("docs-repo/sub/.working-docs/only-nested.md", "a")
	tr.write("docs-repo/sub/.working-docs/both.md", "a")
	tr.write("docs-repo/sub/both.md", "a")

	server := tr.serve("docs-repo/sub", "docs-repo", "code")
	spec := tr.path("docs-repo/spec/007.md")

	// An empty want means that the destination stays unchanged.
	cases := []struct {
		name   string
		source string
		link   string
		want   string
	}{
		{name: "prefix inside the docs repo", source: "docs-repo/session/a.md", link: ".working-docs/spec/007.md", want: spec},
		{name: "prefix inside the coding repo", source: "code/docs/a.md", link: ".working-docs/spec/007.md", want: spec},
		{name: "relative with fragment", source: "docs-repo/spec/a.md", link: "./007.md#risk", want: spec + "#risk"},
		{name: "parent folder", source: "docs-repo/session/a.md", link: "../spec/007.md", want: spec},
		{name: "prefix that needs cleaning", source: "docs-repo/session/a.md", link: "./.working-docs/./spec/007.md", want: spec},
		{name: "walks past a nested root", source: "docs-repo/sub/a.md", link: ".working-docs/spec/007.md", want: spec},
		{name: "keeps the query", source: "docs-repo/spec/a.md", link: "007.md?x=1#risk", want: spec + "?x=1#risk"},
		{
			name: "percent-encoded", source: "docs-repo/spec/a.md", link: "with%20space%23.md",
			want: tr.path("docs-repo/spec/with%20space%23.md"),
		},
		{
			name: "nested .working-docs", source: "docs-repo/sub/a.md", link: ".working-docs/only-nested.md",
			want: tr.path("docs-repo/sub/.working-docs/only-nested.md"),
		},
		{
			name: "level with prefix wins over level without", source: "docs-repo/sub/x/a.md", link: ".working-docs/both.md",
			want: tr.path("docs-repo/sub/.working-docs/both.md"),
		},
		{name: "external", source: "docs-repo/spec/a.md", link: "https://example.com/007.md"},
		{name: "scheme without host", source: "docs-repo/spec/a.md", link: "mailto:007.md"},
		{name: "host without scheme", source: "docs-repo/spec/a.md", link: "//example.com/007.md"},
		{name: "fragment", source: "docs-repo/spec/a.md", link: "#007.md"},
		{name: "query", source: "docs-repo/spec/a.md", link: "?007.md"},
		{name: "absolute", source: "docs-repo/spec/a.md", link: "/spec/007.md"},
		{name: "other extension", source: "docs-repo/spec/a.md", link: "../a.txt"},
		{name: "missing", source: "docs-repo/spec/a.md", link: "./missing.md#risk"},
		{name: "missing with prefix", source: "docs-repo/spec/a.md", link: ".working-docs/spec/missing.md"},
		{name: "outside the roots", source: "docs-repo/spec/a.md", link: "../../outside/x.md"},
		{name: "invalid percent-encoding", source: "docs-repo/spec/a.md", link: "100%.md"},
	}

	href := regexp.MustCompile(`<a href="([^"]*)">`)

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := tr.write(tc.source, "[link]("+tc.link+")\n")

			resp, body := request(t, server, http.MethodGet, path, "localhost:54181")
			require.Equal(t, http.StatusOK, resp.StatusCode)

			match := href.FindStringSubmatch(body)
			require.Len(t, match, 2)

			if tc.want == "" {
				// goldmark itself encodes a "%" that doesn't start an escape.
				assert.Equal(t, strings.ReplaceAll(tc.link, "%.", "%25."), match[1])

				return
			}

			assert.Equal(t, tc.want, match[1])

			target, err := url.Parse(match[1])
			require.NoError(t, err)

			resp, _ = request(t, server, http.MethodGet, target.Path, "")
			assert.Equal(t, http.StatusOK, resp.StatusCode)
		})
	}
}

// Package markdown renders Markdown documents as GitHub style HTML pages.
package markdown

import (
	"bytes"
	_ "embed"
	"fmt"
	"strings"
	"text/template"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

type (
	// Option customizes the output of [Render].
	Option func(*config)

	config struct {
		script        string
		parserOptions []parser.Option
	}

	// page is the data of pageTemplate.
	page struct {
		Body   string
		Script string
	}

	// linkRewriter is a goldmark AST transformer that applies rewrite to links.
	linkRewriter struct {
		rewrite func(dest string) string
	}
)

var (
	//go:embed .github.style.tmplt
	pageTemplateText string

	pageTemplate = template.Must(template.New("github.style").Parse(pageTemplateText))

	// destinationEscaper protects a rewritten link destination from the
	// backslash and entity resolution that goldmark applies when rendering.
	destinationEscaper = strings.NewReplacer(`\`, `\\`, `&`, `&amp;`)
)

// WithHeadingIDs gives every heading an id attribute, so that "#fragment" links work.
func WithHeadingIDs() Option {
	return func(c *config) {
		c.parserOptions = append(c.parserOptions, parser.WithAutoHeadingID())
	}
}

// WithLinkRewriter replaces each link destination with the result of rewrite.
// It covers inline and reference links, but not images and autolinks. rewrite
// receives the destination with Markdown escapes and HTML entities resolved,
// and any percent-encoding intact.
func WithLinkRewriter(rewrite func(dest string) string) Option {
	return func(c *config) {
		c.parserOptions = append(c.parserOptions, parser.WithASTTransformers(
			util.Prioritized(&linkRewriter{rewrite: rewrite}, 1000),
		))
	}
}

// WithScript adds an inline script at the end of <body>. js is inserted as is,
// so it must be trusted and must not contain "</script>". If the option is
// given more than once, the last one wins.
func WithScript(js string) Option {
	return func(c *config) {
		c.script = js
	}
}

// Render converts a Markdown document, with optional YAML front matter, to a full GitHub style HTML page.
func Render(src []byte, opts ...Option) ([]byte, error) {
	var cfg config

	for _, opt := range opts {
		opt(&cfg)
	}

	yamlPart, body, err := splitFrontmatter(src)
	if err != nil {
		return nil, fmt.Errorf("failed to parse Markdown front matter: %s", err.Error())
	}

	var frontmatterHTML string

	if yamlPart != nil {
		frontmatterHTML, err = renderFrontmatter(yamlPart)
		if err != nil {
			return nil, fmt.Errorf("failed to parse YAML front matter: %s", err.Error())
		}
	}

	md := goldmark.New(goldmark.WithExtensions(extension.GFM), goldmark.WithParserOptions(cfg.parserOptions...))

	var htmlBuf, out bytes.Buffer

	if err = md.Convert(body, &htmlBuf); err != nil {
		return nil, fmt.Errorf("encountered error while converting Markdown to HTML: %s", err.Error())
	}

	err = pageTemplate.Execute(&out, page{Body: frontmatterHTML + htmlBuf.String(), Script: cfg.script})
	if err != nil {
		return nil, fmt.Errorf("failed to insert converted HTML into template: %s", err.Error())
	}

	return out.Bytes(), nil
}

// Transform implements [parser.ASTTransformer].
func (l *linkRewriter) Transform(doc *ast.Document, _ text.Reader, _ parser.Context) {
	// The walker never returns an error, so neither does Walk.
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		link, ok := n.(*ast.Link)
		if !ok || !entering {
			return ast.WalkContinue, nil
		}

		dest := resolveDestination(link.Destination)
		if rewritten := l.rewrite(dest); rewritten != dest {
			link.Destination = []byte(destinationEscaper.Replace(rewritten))
		}

		return ast.WalkContinue, nil
	})
}

// resolveDestination resolves the backslash escapes and HTML entities that
// goldmark keeps in the AST until it renders a link.
func resolveDestination(raw []byte) string {
	return string(util.ResolveEntityNames(util.ResolveNumericReferences(util.UnescapePunctuations(raw))))
}

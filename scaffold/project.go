package scaffold

import (
	"bytes"
	"context"
	"embed"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"text/template"
	"time"

	"golang.org/x/mod/modfile"
	"golang.org/x/mod/module"

	"github.com/satoseino/cli-toolkit/jsonstream"
)

type (
	// GoProjectCmd scaffolds a Go project in the current directory.
	GoProjectCmd struct {
		out                 io.Writer
		rootDir             string
		ModulePath          string          `arg:"" required:"" name:"ModulePath" help:"Module path for the project."`
		GoVersion           string          `name:"go-version" default:"1.26.0" help:"Will appear in go.mod and GitHub Actions workflow."`
		GolangcilintVersion SemVer          `name:"golangci-lint-version" default:"LATEST" help:"Version of golangci-lint, a pre-commit hook."`
		GelatoVersion       SemVer          `name:"gelato-version" default:"LATEST" help:"Version of gelato, a pre-commit hook. Must be 0.2.1 or later."`
		HomebrewTap         HomebrewTap     `name:"homebrew-tap" and:"cli" help:"Homebrew tap that releases update, in the owner/repo format. Needs --cli."`
		VersionSetters      []VersionSetter `kong:"-"`
		TimeoutSeconds      int             `name:"timeout-seconds" default:"10" help:"Timeout scaffolding after this many seconds."`
		CLI                 bool            `name:"cli" and:"cli" help:"Add release tooling and conventions for a CLI program. Needs --homebrew-tap."`
	}

	// PythonProjectCmd scaffolds a Python project in the current directory.
	PythonProjectCmd struct {
		out                     io.Writer
		rootDir                 string
		ProjectName             string          `arg:"" required:"" name:"ProjectName" help:"Python project name."`
		Description             string          `name:"description" default:"PLACEHOLDER" help:"Short description of the project"`
		GelatoVersion           SemVer          `name:"gelato-version" default:"LATEST" help:"Version of gelato, a pre-commit hook. Must be 0.2.1 or later."`
		ShellCmdOnChangeVersion SemVer          `name:"shell-cmd-on-change-version" default:"LATEST" help:"Version of shell-cmd-on-change, a post-merge hook."`
		RuffVersion             SemVer          `name:"ruff-version" default:"LATEST" help:"Version of ruff, a linting dependency."`
		MypyVersion             SemVer          `name:"mypy-version" default:"LATEST" help:"Version of mypy, a linting dependency."`
		PytestVersion           SemVer          `name:"pytest-version" default:"LATEST" help:"Version of pytest, a test dependency."`
		PytestAsyncioVersion    SemVer          `name:"pytest-asyncio-version" default:"LATEST" help:"Version of pytest-asyncio, a test dependency."`
		PytestCovVersion        SemVer          `name:"pytest-cov-version" default:"LATEST" help:"Version of pytest-cov, a test dependency."`
		PoethepoetVersion       SemVer          `name:"poethepoet-version" default:"LATEST" help:"Version of poethepoet, a dev dependency."`
		PreCommitVersion        SemVer          `name:"pre-commit-version" default:"LATEST" help:"Version of pre-commit, a dev dependency."`
		PreCommitHooksVersion   SemVer          `name:"pre-commit-hooks-version" default:"LATEST" help:"Version of pre-commit-hooks, a set of pre-commit hooks."`
		PythonVersion           PythonVersion   `name:"python-version" required:"" help:"Python 3 interpreter version. Only accept major and minor version, i.e. the 3.Y format."`
		VersionSetters          []VersionSetter `kong:"-"`
		TimeoutSeconds          int             `name:"timeout-seconds" default:"10" help:"Timeout scaffolding after this many seconds."`
	}

	// TsCdkProjectCmd scaffolds a TypeScript CDK project in the current directory.
	TsCdkProjectCmd struct {
		out                     io.Writer
		rootDir                 string
		ProjectName             string          `arg:"" required:"" name:"ProjectName" help:"TypeScript CDK project name."`
		EslintVersion           SemVer          `name:"eslint-version" default:"LATEST" help:"Version of eslint, a dev dependency."`
		EslintJsVersion         SemVer          `name:"eslint-js-version" default:"LATEST" help:"Version of eslint-js, a dev dependency."`
		TypeScriptEslintVersion SemVer          `name:"typescript-eslint-version" default:"LATEST" help:"Version of typescript-eslint, a dev dependency."`
		VitestVersion           SemVer          `name:"vitest-version" default:"LATEST" help:"Version of vitest, a test dependency."`
		VitestCoverageV8Version SemVer          `name:"vitest-coverage-v8-version" default:"LATEST" help:"Version of vitest-coverage, a test dependency."`
		AwsCdkCliVersion        SemVer          `name:"aws-cdk-cli-version" default:"LATEST" help:"Version of the AWS CDK CLI."`
		AwsCdkLibVersion        SemVer          `name:"aws-cdk-lib-version" default:"LATEST" help:"Version of the AWS CDK library."`
		ConstructsVersion       SemVer          `name:"constructs-version" default:"LATEST" help:"Version of the constructs library."`
		EsbuildVersion          SemVer          `name:"esbuild-version" default:"LATEST" help:"Version of esbuild, a dev dependency."`
		PrettierVersion         SemVer          `name:"prettier-version" default:"LATEST" help:"Version of prettier, a dev dependency."`
		TsxVersion              SemVer          `name:"tsx-version" default:"LATEST" help:"Version of tsx, a dev dependency."`
		TypeScriptVersion       SemVer          `name:"typescript-version" default:"LATEST" help:"Version of typescript."`
		AwsCdkAssertVersion     SemVer          `name:"aws-cdk-assert-version" default:"LATEST" help:"Version of aws-cdk-assert, a test dependency."`
		YamlVersion             SemVer          `name:"yaml-version" default:"LATEST" help:"Version of yaml, a test dependency."`
		GelatoVersion           SemVer          `name:"gelato-version" default:"LATEST" help:"Version of gelato, a pre-commit hook. Must be 0.2.1 or later."`
		NodejsVersion           NodejsVersion   `name:"nodejs-version" required:"" help:"Only accept major and minor version, i.e. the X.Y format."`
		VersionSetters          []VersionSetter `kong:"-"`
		TimeoutSeconds          int             `name:"timeout-seconds" default:"10" help:"Timeout scaffolding after this many seconds."`
	}

	// outputFile is one file or symlink to create, relative to the project root.
	outputFile struct {
		path       string // slash-separated
		linkTarget string // when set, path becomes a symlink to it and contents is ignored
		contents   []byte
	}

	PythonVersion struct {
		Major string
		Minor string
	}

	NodejsVersion struct {
		Major string
		Minor string
	}

	// HomebrewTap is the GitHub repository of a Homebrew tap.
	HomebrewTap struct {
		Owner string
		Name  string
	}

	SemVer struct {
		major  string
		minor  string
		bugfix string
		set    bool
	}

	Registry byte

	VersionSetter struct {
		Indirect *SemVer
		Scope    string
		Name     string
		Registry Registry
	}

	setterFunc func(context.Context) error
)

const (
	GitHub Registry = iota
	PyPI
	NPM

	tmpltExt = ".tmplt"

	claudeFile = "CLAUDE.md"
	agentsFile = "AGENTS.md"

	closingMessage = `Project scaffolded. Review the generated files, then run the setup commands your project needs (install dependencies and git hooks, commit lock files).
GitHub Actions are referenced by version; pin them to commit SHAs if you want.`

	// cliClosingMessage follows closingMessage for CLI projects. It is a format
	// string whose only argument is the project name.
	cliClosingMessage = `Before the first release, add cmd/%[1]s/main.go, completions/%[1]s.{bash,zsh,fish} and the HOMEBREW_TAP_TOKEN repository secret. See CLAUDE.md for details.`
)

var (
	//go:embed "all:.go/*"
	goFS embed.FS

	// goCLIFS is rendered on top of goFS for CLI projects.
	//go:embed "all:.go.cli/*"
	goCLIFS embed.FS

	//go:embed "all:.ts.cdk/*"
	tsCdkFS embed.FS

	//go:embed "all:.python/*"
	pythonFS embed.FS

	githubAPIURLPrefix = "https://api.github.com/repos"

	npmAPIBURLPrefix = "https://registry.npmjs.org"

	pypiURLPrefix = "https://pypi.org/pypi"

	semVerRegex = regexp.MustCompile(`^(\d+)\.(\d+)(\..+)?$`)
)

func (pv *PythonVersion) UnmarshalText(text []byte) error {
	regex := regexp.MustCompile(`^3\.(\d+)$`)

	m := regex.FindStringSubmatch(string(text))
	if len(m) == 0 {
		return fmt.Errorf(`%s is not of the %s format`, string(text), regex)
	}

	pv.Major = "3"
	pv.Minor = m[1]

	return nil
}

func (pv *PythonVersion) String() string {
	return pv.Major + "." + pv.Minor
}

func (pv *PythonVersion) NumsOnly() string {
	return pv.Major + pv.Minor
}

func (nv *NodejsVersion) UnmarshalText(text []byte) error {
	regex := regexp.MustCompile(`^(\d+)\.(\d+)$`)

	m := regex.FindStringSubmatch(string(text))
	if len(m) == 0 {
		return fmt.Errorf(`%s is not of the %s format`, string(text), regex)
	}

	nv.Major = m[1]
	nv.Minor = m[2]

	return nil
}

func (nv *NodejsVersion) String() string {
	return nv.Major + "." + nv.Minor
}

// UnmarshalText accepts only the owner/repo format.
func (ht *HomebrewTap) UnmarshalText(text []byte) error {
	regex := regexp.MustCompile(`^([\w-]+)/([\w.-]+)$`)

	m := regex.FindStringSubmatch(string(text))
	if len(m) == 0 {
		return fmt.Errorf(`%q is not of the owner/repo format`, string(text))
	}

	ht.Owner = m[1]
	ht.Name = m[2]

	return nil
}

func (sv *SemVer) String() string {
	return fmt.Sprintf("%s.%s.%s", sv.major, sv.minor, sv.bugfix)
}

func (sv *SemVer) MajorMinor() string {
	return fmt.Sprintf("%s.%s", sv.major, sv.minor)
}

func (sv *SemVer) UnmarshalText(text []byte) error {
	textStr := string(text)

	if strings.EqualFold(textStr, "LATEST") {
		return nil
	}

	m := semVerRegex.FindStringSubmatch(textStr)
	if len(m) == 0 {
		return fmt.Errorf(`%s is not of the %s format`, textStr, semVerRegex)
	}

	sv.major = m[1]
	sv.minor = m[2]
	sv.bugfix = "0"

	if m[3] != "" {
		sv.bugfix = strings.TrimPrefix(m[3], ".")
	}

	sv.set = true

	return nil
}

func (sv *SemVer) SetFromString(raw string) error {
	raw = strings.TrimPrefix(raw, "v")

	return sv.UnmarshalText([]byte(raw))
}

func (sv *SemVer) Set() bool {
	return sv.set
}

// ToModFile returns the contents of a starter go.mod file.
func ToModFile(modulePath, goVersion string) ([]byte, error) {
	goModFile := new(modfile.File)

	err := goModFile.AddModuleStmt(modulePath)
	if err != nil {
		return nil, fmt.Errorf("failed to add module statement to go.mod file: %w", err)
	}

	err = goModFile.AddGoStmt(goVersion)
	if err != nil {
		return nil, fmt.Errorf("failed to add go statement to go.mod file: %w", err)
	}

	contents, err := goModFile.Format()
	if err != nil {
		return nil, fmt.Errorf("failed to format starter go.mod file: %w", err)
	}

	return contents, nil
}

func landFromPublicEndpoint(ctx context.Context, url, path string) (value string, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", fmt.Errorf("failed to prepare GET request to endpoint %s: %w", url, err)
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("failed to GET from endpoint %q: %w", url, err)
	}

	defer func() {
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}()

	if rc := resp.StatusCode; rc != 200 {
		return "", fmt.Errorf("failed to GET from endpoint %q, status code %d", url, rc)
	}

	angler, err := jsonstream.NewAngler(resp.Body, path)
	if err != nil {
		return "", fmt.Errorf("error from jsonstream.NewAngler: %w", err)
	}

	v, err := angler.Land(ctx)
	if err != nil {
		return "", fmt.Errorf(`failed to get the value at the %q path from the response body: %w`, path, err)
	}

	value, ok := v.(string)
	if !ok {
		return "", fmt.Errorf(`the value at the %q path is not string`, path)
	}

	return value, nil
}

func GitHubProjectLatestReleaseTag(ctx context.Context, owner, repo string) (tag string, err error) {
	return landFromPublicEndpoint(ctx, fmt.Sprintf("%s/%s/%s/releases/latest", githubAPIURLPrefix, owner, repo), ".tag_name")
}

func PyPIPackageLatestVersion(ctx context.Context, name string) (version string, err error) {
	return landFromPublicEndpoint(ctx, fmt.Sprintf("%s/%s/json", pypiURLPrefix, name), ".info.version")
}

func NPMPackageLatestVersion(ctx context.Context, name string) (version string, err error) {
	return landFromPublicEndpoint(ctx, fmt.Sprintf("%s/%s", npmAPIBURLPrefix, name), ".dist-tags.latest")
}

func dashLower(s string) string {
	return strings.ReplaceAll(s, "-", "_")
}

// renderTree renders every template under root in srcFS into memory. It adds an
// AGENTS.md symlink next to each rendered CLAUDE.md, because go:embed rejects
// symlinks in the template trees themselves.
func renderTree(srcFS fs.FS, root string, data any) ([]outputFile, error) {
	var files []outputFile

	err := fs.WalkDir(srcFS, root, func(srcPath string, entry fs.DirEntry, err error) error {
		if err != nil {
			return fmt.Errorf("failed to walk template tree at %q: %s", srcPath, err.Error())
		}

		if entry.IsDir() {
			return nil
		}

		contents, err := renderTemplate(srcFS, srcPath, data)
		if err != nil {
			return err
		}

		destPath := strings.TrimSuffix(strings.TrimPrefix(srcPath, root+"/"), tmpltExt)
		files = append(files, outputFile{path: destPath, contents: contents})

		if path.Base(destPath) == claudeFile {
			files = append(files, outputFile{path: path.Join(path.Dir(destPath), agentsFile), linkTarget: claudeFile})
		}

		return nil
	})
	if err != nil {
		return nil, err
	}

	return files, nil
}

// renderTemplate parses one template under its full path, so that templates
// sharing a base name stay apart and errors point to the right file.
func renderTemplate(srcFS fs.FS, srcPath string, data any) ([]byte, error) {
	text, err := fs.ReadFile(srcFS, srcPath)
	if err != nil {
		return nil, fmt.Errorf("failed to read template %q: %s", srcPath, err.Error())
	}

	tmplt, err := template.New(srcPath).Delims("{%", "%}").Funcs(template.FuncMap{"DashLower": dashLower}).Parse(string(text))
	if err != nil {
		return nil, fmt.Errorf("failed to parse template %q: %s", srcPath, err.Error())
	}

	var buf bytes.Buffer

	if err = tmplt.Execute(&buf, data); err != nil {
		return nil, fmt.Errorf("failed to render template %q: %s", srcPath, err.Error())
	}

	return buf.Bytes(), nil
}

// writeAll creates files under dest. It refuses to overwrite: if any path
// already exists, it writes nothing and returns an error listing them all.
func writeAll(dest string, files []outputFile) error {
	if err := checkConflicts(dest, files); err != nil {
		return err
	}

	for _, file := range files {
		if err := writeOutputFile(filepath.Join(dest, filepath.FromSlash(file.path)), file); err != nil {
			return err
		}
	}

	return nil
}

func checkConflicts(dest string, files []outputFile) error {
	var conflicts []string

	for _, file := range files {
		// Lstat, unlike Stat, also finds dangling symlinks.
		_, err := os.Lstat(filepath.Join(dest, filepath.FromSlash(file.path)))

		switch {
		case err == nil:
			conflicts = append(conflicts, file.path)
		case !errors.Is(err, fs.ErrNotExist):
			return fmt.Errorf("failed to check whether %q exists: %s", file.path, err.Error())
		}
	}

	if len(conflicts) == 0 {
		return nil
	}

	slices.Sort(conflicts)

	return fmt.Errorf("refusing to overwrite existing files, nothing was written:\n%s", strings.Join(conflicts, "\n"))
}

func writeOutputFile(target string, file outputFile) error {
	if err := os.MkdirAll(filepath.Dir(target), 0750); err != nil {
		return fmt.Errorf("failed to create the parent directory of %q: %s", file.path, err.Error())
	}

	if file.linkTarget != "" {
		if err := os.Symlink(file.linkTarget, target); err != nil {
			return fmt.Errorf("failed to create symlink %q: %s", file.path, err.Error())
		}

		return nil
	}

	fd, err := os.Create(filepath.Clean(target))
	if err != nil {
		return fmt.Errorf("failed to create file %q: %s", file.path, err.Error())
	}

	_, err = fd.Write(file.contents)
	if err = errors.Join(err, fd.Close()); err != nil {
		return fmt.Errorf("failed to write file %q: %s", file.path, err.Error())
	}

	return nil
}

// writeProject writes files under dest, then prints message to out.
func writeProject(out io.Writer, dest string, files []outputFile, message string) error {
	if err := writeAll(dest, files); err != nil {
		return err
	}

	if _, err := fmt.Fprintln(out, message); err != nil {
		return fmt.Errorf("failed to print the closing message: %s", err.Error())
	}

	return nil
}

func (vs VersionSetter) Func(ctx context.Context) (err error) {
	var rawSpecifier string

	switch vs.Registry {
	case GitHub:
		rawSpecifier, err = GitHubProjectLatestReleaseTag(ctx, vs.Scope, vs.Name)
		if err != nil {
			return fmt.Errorf("failed to fetch the latest tag of %s/%s from GitHub: %w", vs.Scope, vs.Name, err)
		}
	case PyPI:
		rawSpecifier, err = PyPIPackageLatestVersion(ctx, vs.Name)
		if err != nil {
			return fmt.Errorf("failed to fetch the latest version of %s from PyPI: %w", vs.Name, err)
		}
	case NPM:
		rawSpecifier, err = NPMPackageLatestVersion(ctx, vs.Name)
		if err != nil {
			return fmt.Errorf("failed to fetch the latest version of %s from NPM: %w", vs.Name, err)
		}
	}

	err = vs.Indirect.SetFromString(rawSpecifier)
	if err != nil {
		return fmt.Errorf("failed to parse %q as a semantic version specifier: %s", rawSpecifier, err.Error())
	}

	return nil
}

func getSetterFuncs(vss []VersionSetter) []setterFunc {
	setterFuncs := make([]setterFunc, 0, len(vss))

	for i := range vss {
		if !vss[i].Indirect.Set() {
			setterFuncs = append(setterFuncs, vss[i].Func)
		}
	}

	return setterFuncs
}

func setVersions(ctx context.Context, fns []setterFunc) error {
	var wg sync.WaitGroup

	semaphore := make(chan struct{}, 5)
	errs := make([]error, len(fns))

	for i, fn := range fns {
		wg.Add(1)

		go func() {
			defer wg.Done()

			semaphore <- struct{}{}
			defer func() { <-semaphore }()

			errs[i] = fn(ctx)
		}()
	}

	wg.Wait()

	return errors.Join(errs...)
}

// BeforeReset sets the defaults that do not depend on parsed flags.
func (c *GoProjectCmd) BeforeReset() error {
	c.out = os.Stdout
	c.VersionSetters = []VersionSetter{
		{Registry: GitHub, Scope: "golangci", Name: "golangci-lint", Indirect: &c.GolangcilintVersion},
		{Registry: GitHub, Scope: "satoseino", Name: "gelato", Indirect: &c.GelatoVersion},
	}

	return nil
}

func (c *GoProjectCmd) AfterApply() (err error) {
	c.rootDir, err = os.Getwd()
	if err != nil {
		return fmt.Errorf("failed to get current working directory: %w", err)
	}

	setterFuncs := getSetterFuncs(c.VersionSetters)

	ctx, cancelFunc := context.WithTimeout(context.Background(), time.Duration(c.TimeoutSeconds)*time.Second)

	defer cancelFunc()

	return setVersions(ctx, setterFuncs)
}

// ProjectName returns the last element of the module path, ignoring a
// major-version suffix such as /v2.
func (c *GoProjectCmd) ProjectName() string {
	return path.Base(c.unversionedModulePath())
}

// RepositoryURL returns the https URL of the module path, ignoring a
// major-version suffix such as /v2.
func (c *GoProjectCmd) RepositoryURL() string {
	return "https://" + c.unversionedModulePath()
}

func (c *GoProjectCmd) unversionedModulePath() string {
	prefix, _, ok := module.SplitPathVersion(c.ModulePath)
	if !ok {
		return c.ModulePath
	}

	return prefix
}

// Run renders the Go project and writes it to the current directory.
func (c *GoProjectCmd) Run() error {
	files, err := renderTree(goFS, ".go", c)
	if err != nil {
		return err
	}

	message := closingMessage

	if c.CLI {
		cliFiles, cliErr := renderTree(goCLIFS, ".go.cli", c)
		if cliErr != nil {
			return cliErr
		}

		files = append(files, cliFiles...)
		message += "\n" + fmt.Sprintf(cliClosingMessage, c.ProjectName())
	}

	goMod, err := ToModFile(c.ModulePath, c.GoVersion)
	if err != nil {
		return err
	}

	files = append(files, outputFile{path: "go.mod", contents: goMod})

	return writeProject(c.out, c.rootDir, files, message)
}

// BeforeReset sets the defaults that do not depend on parsed flags.
func (c *PythonProjectCmd) BeforeReset() error {
	c.out = os.Stdout
	c.VersionSetters = []VersionSetter{
		{Registry: PyPI, Name: "ruff", Indirect: &c.RuffVersion},
		{Registry: PyPI, Name: "mypy", Indirect: &c.MypyVersion},
		{Registry: PyPI, Name: "pytest", Indirect: &c.PytestVersion},
		{Registry: PyPI, Name: "pytest-asyncio", Indirect: &c.PytestAsyncioVersion},
		{Registry: PyPI, Name: "pytest-cov", Indirect: &c.PytestCovVersion},
		{Registry: PyPI, Name: "poethepoet", Indirect: &c.PoethepoetVersion},
		{Registry: PyPI, Name: "pre-commit", Indirect: &c.PreCommitVersion},
		{Registry: GitHub, Scope: "pre-commit", Name: "pre-commit-hooks", Indirect: &c.PreCommitHooksVersion},
		{Registry: GitHub, Scope: "satoseino", Name: "gelato", Indirect: &c.GelatoVersion},
		{Registry: GitHub, Scope: "satoseino", Name: "shell-cmd-on-change", Indirect: &c.ShellCmdOnChangeVersion},
	}

	return nil
}

func (c *PythonProjectCmd) AfterApply() (err error) {
	c.rootDir, err = os.Getwd()
	if err != nil {
		return fmt.Errorf("failed to get current working directory: %w", err)
	}

	setterFuncs := getSetterFuncs(c.VersionSetters)

	ctx, cancelFunc := context.WithTimeout(context.Background(), time.Duration(c.TimeoutSeconds)*time.Second)

	defer cancelFunc()

	return setVersions(ctx, setterFuncs)
}

// Run renders the Python project and writes it to the current directory.
func (c *PythonProjectCmd) Run() error {
	files, err := renderTree(pythonFS, ".python", c)
	if err != nil {
		return err
	}

	packageDir := path.Join("src", dashLower(c.ProjectName))
	files = append(files,
		outputFile{path: path.Join(packageDir, "__init__.py")},
		outputFile{path: path.Join(packageDir, "py.typed")},
	)

	return writeProject(c.out, c.rootDir, files, closingMessage)
}

// BeforeReset sets the defaults that do not depend on parsed flags.
func (c *TsCdkProjectCmd) BeforeReset() error {
	c.out = os.Stdout
	c.VersionSetters = []VersionSetter{
		{Registry: NPM, Name: "eslint", Indirect: &c.EslintVersion},
		{Registry: NPM, Name: "@eslint/js", Indirect: &c.EslintJsVersion},
		{Registry: NPM, Name: "typescript-eslint", Indirect: &c.TypeScriptEslintVersion},
		{Registry: NPM, Name: "vitest", Indirect: &c.VitestVersion},
		{Registry: NPM, Name: "@vitest/coverage-v8", Indirect: &c.VitestCoverageV8Version},
		{Registry: NPM, Name: "aws-cdk", Indirect: &c.AwsCdkCliVersion},
		{Registry: NPM, Name: "esbuild", Indirect: &c.EsbuildVersion},
		{Registry: NPM, Name: "prettier", Indirect: &c.PrettierVersion},
		{Registry: NPM, Name: "tsx", Indirect: &c.TsxVersion},
		{Registry: NPM, Name: "typescript", Indirect: &c.TypeScriptVersion},
		{Registry: NPM, Name: "@aws-cdk/assert", Indirect: &c.AwsCdkAssertVersion},
		{Registry: NPM, Name: "aws-cdk-lib", Indirect: &c.AwsCdkLibVersion},
		{Registry: NPM, Name: "constructs", Indirect: &c.ConstructsVersion},
		{Registry: NPM, Name: "yaml", Indirect: &c.YamlVersion},
		{Registry: GitHub, Scope: "satoseino", Name: "gelato", Indirect: &c.GelatoVersion},
	}

	return nil
}

func (c *TsCdkProjectCmd) AfterApply() (err error) {
	c.rootDir, err = os.Getwd()
	if err != nil {
		return fmt.Errorf("failed to get current working directory: %w", err)
	}

	setterFuncs := getSetterFuncs(c.VersionSetters)

	ctx, cancelFunc := context.WithTimeout(context.Background(), time.Duration(c.TimeoutSeconds)*time.Second)

	defer cancelFunc()

	return setVersions(ctx, setterFuncs)
}

// Run renders the TypeScript CDK project and writes it to the current directory.
func (c *TsCdkProjectCmd) Run() error {
	files, err := renderTree(tsCdkFS, ".ts.cdk", c)
	if err != nil {
		return err
	}

	return writeProject(c.out, c.rootDir, files, closingMessage)
}

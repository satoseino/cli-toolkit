package scaffold

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"text/template"

	"github.com/BurntSushi/toml"
	"github.com/alecthomas/kong"
	"github.com/goccy/go-yaml"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type (
	Workflow struct {
		Jobs map[string]struct {
			RunsOn string `yaml:"runs-on"`
			Steps  []struct {
				With map[string]string `yaml:"with"`
				Env  map[string]string `yaml:"env"`
				Name string            `yaml:"name"`
				Uses string            `yaml:"uses"`
				Run  string            `yaml:"run"`
			}
		} `yaml:"jobs"`
	}

	PreCommitConfig struct {
		Repos []struct {
			Repo  string `yaml:"repo"`
			Rev   string `yaml:"rev"`
			Hooks []struct {
				Id   string `yaml:"id"`
				Name string `yaml:"name"`
			} `yaml:"hooks"`
		} `yaml:"repos"`
	}

	GoReleaserConfig struct {
		ProjectName string `yaml:"project_name"`
		Builds      []struct {
			Main    string   `yaml:"main"`
			Binary  string   `yaml:"binary"`
			Ldflags []string `yaml:"ldflags"`
		} `yaml:"builds"`
		Brews []struct {
			Repository struct {
				Owner string `yaml:"owner"`
				Name  string `yaml:"name"`
				Token string `yaml:"token"`
			} `yaml:"repository"`
			Name     string `yaml:"name"`
			Homepage string `yaml:"homepage"`
		} `yaml:"brews"`
	}

	PyProjectToml struct {
		DepGroups map[string][]string `toml:"dependency-groups"`
		Project   struct {
			Name           string `toml:"name"`
			Description    string `toml:"description"`
			RequiresPython string `toml:"requires-python"`
		} `toml:"project"`
		Tool struct {
			SetupTools struct {
				PackageData map[string][]string `toml:"package-data"`
			} `toml:"setuptools"`
			Uv struct {
				DefaultGroups []string `toml:"default-groups"`
			} `toml:"uv"`
			Ruff struct {
				TargetVersion string `toml:"target-version"`
			} `toml:"ruff"`
			Coverage struct {
				Run struct {
					Source []string `toml:"source"`
				} `toml:"run"`
			} `toml:"coverage"`
		} `toml:"tool"`
	}

	PackageJson struct {
		DevDependencies map[string]string `json:"devDependencies"`
		Dependencies    map[string]string `json:"dependencies"`
		Engines         map[string]string `json:"engines"`
		Name            string            `json:"name"`
		Private         bool              `json:"private"`
	}
)

func TestProjects(t *testing.T) {
	handlerFactory := func(tmplt, specifier string) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			t.Helper()

			body := fmt.Sprintf(tmplt, specifier)

			_, err := w.Write([]byte(body))
			require.NoError(t, err)
		})
	}

	mux := http.NewServeMux()

	genericGithubTag := "v1.2.3"
	shellCmdOnChangeTag := "2.1.0"
	gelatoTag := "v0.9.8"
	pypiVersion := "4.5.6"
	npmVersion := "7.8.9"

	mux.Handle("GET /satoseino/shell-cmd-on-change/releases/latest", handlerFactory(`{"tag_name": %q}`, shellCmdOnChangeTag))
	mux.Handle("GET /satoseino/gelato/releases/latest", handlerFactory(`{"tag_name": %q}`, gelatoTag))
	mux.Handle("GET /{owner}/{repo}/releases/latest", handlerFactory(`{"tag_name": %q}`, genericGithubTag))
	mux.Handle("GET /{name}/json", handlerFactory(`{"info": {"version": %q}}`, pypiVersion))

	npmHandler := handlerFactory(`{"dist-tags": {"latest": %q}}`, npmVersion)

	mux.Handle("GET /{name}", npmHandler)
	mux.Handle("GET /@eslint/js", npmHandler)

	ts := httptest.NewServer(mux)
	defer ts.Close()

	t.Run("GoProject", func(t *testing.T) {
		tempDir, err := os.MkdirTemp("", "go")
		require.NoError(t, err)

		defer func() { _ = os.RemoveAll(tempDir) }()

		original := githubAPIURLPrefix
		githubAPIURLPrefix = ts.URL

		defer func() { githubAPIURLPrefix = original }()

		cmd := GoProjectCmd{
			ModulePath:          "module-path",
			GoVersion:           "1.24.5",
			GolangcilintVersion: SemVer{},
			GelatoVersion:       SemVer{},
			TimeoutSeconds:      5,
		}

		err = cmd.BeforeReset()
		require.NoError(t, err)

		err = cmd.AfterApply()
		require.NoError(t, err)

		var out bytes.Buffer

		cmd.rootDir = tempDir
		cmd.out = &out

		err = cmd.Run()
		require.NoError(t, err)

		assert.Equal(t, closingMessage+"\n", out.String())

		contents, err := os.ReadFile(filepath.Clean(filepath.Join(tempDir, ".github", "workflows", "test-and-lint.yaml")))
		require.NoError(t, err)

		var workflow Workflow

		err = yaml.Unmarshal(contents, &workflow)
		require.NoError(t, err)

		steps := workflow.Jobs["test-and-lint"].Steps

		assert.Equal(t, "^"+cmd.GoVersion, steps[1].With["go-version"])
		assert.Equal(t, "make lint", steps[len(steps)-1].Run, "CI should lint through pre-commit, which skips gelato")
		assert.Equal(t, "make verify", steps[len(steps)-2].Run, "CI should verify the golangci-lint config, as golangci-lint-action did")

		for _, step := range steps {
			assert.NotContains(t, step.Uses, "golangci-lint-action", "golangci-lint's version should be pinned only in .pre-commit-config.yaml")

			if strings.HasPrefix(step.Uses, "actions/cache@") {
				assert.Contains(t, step.With["key"], "steps.setup-go.outputs.go-version", "a cached golangci-lint build must not outlive the Go version it was built with")
			}
		}

		contents, err = os.ReadFile(filepath.Clean(filepath.Join(tempDir, ".pre-commit-config.yaml")))
		require.NoError(t, err)

		var preCommitConfig PreCommitConfig

		err = yaml.Unmarshal(contents, &preCommitConfig)
		require.NoError(t, err)

		assert.Equal(t, genericGithubTag, preCommitConfig.Repos[0].Rev)
		assert.Equal(t, "https://github.com/satoseino/gelato", preCommitConfig.Repos[1].Repo)
		assert.Equal(t, gelatoTag, preCommitConfig.Repos[1].Rev)
		assert.Equal(t, "gelato", preCommitConfig.Repos[1].Hooks[0].Id)

		for _, hook := range preCommitConfig.Repos[0].Hooks {
			assert.True(t, strings.HasPrefix(hook.Id, "golangci-lint-"))
		}

		files := []string{".golangci.yaml", "gelato.toml"}
		for _, name := range files {
			contents, err = os.ReadFile(filepath.Clean(filepath.Join(tempDir, name)))
			require.NoError(t, err)

			contents1, readErr := os.ReadFile(filepath.Clean(filepath.Join(".go", name+tmpltExt)))
			require.NoError(t, readErr)

			assert.Equal(t, contents1, contents)
		}

		contents, err = os.ReadFile(filepath.Clean(filepath.Join(tempDir, "CLAUDE.md")))
		require.NoError(t, err)

		assert.True(t, strings.HasPrefix(string(contents), "# module-path\n"))
		assert.NotContains(t, string(contents), "{%")
		assert.Contains(t, string(contents), "Edit `CLAUDE.md`.\n\n## Package layout and naming\n")
		assert.NotContains(t, string(contents), "## Commands (kong)")
		assert.NotContains(t, string(contents), "## Release and distribution")
		assert.True(t, strings.HasSuffix(string(contents), "godoc-style comments.\n"))

		linkTarget, err := os.Readlink(filepath.Join(tempDir, "AGENTS.md"))
		require.NoError(t, err)
		assert.Equal(t, "CLAUDE.md", linkTarget)

		contents, err = os.ReadFile(filepath.Clean(filepath.Join(tempDir, "Makefile")))
		require.NoError(t, err)

		assert.NotRegexp(t, `(?m)^gelato:`, string(contents), "agents and users should leave the scanner to the git hook")
		assert.True(t, strings.HasPrefix(string(contents), ".DEFAULT_GOAL := all\n\ntest:\n"))
		assert.True(t, strings.HasSuffix(string(contents), "all: test lint\n.PHONY: all\n"))
		assert.NotContains(t, string(contents), "build")

		contents, err = os.ReadFile(filepath.Clean(filepath.Join(tempDir, ".gitignore")))
		require.NoError(t, err)

		assert.Equal(t, ".DS_Store\n/bin/\n/coverage.out\n/adhoc/\n/.working-docs\n.idea/\n.vscode/\n", string(contents))

		assert.NoFileExists(t, filepath.Join(tempDir, ".goreleaser.yaml"))
		assert.NoFileExists(t, filepath.Join(tempDir, ".github", "workflows", "release.yaml"))
		assert.NoDirExists(t, filepath.Join(tempDir, "scripts"))

		assertRefusesToOverwrite(t, &cmd, &out, tempDir)
	})

	t.Run("GoCLIProject", func(t *testing.T) {
		tempDir := t.TempDir()

		original := githubAPIURLPrefix
		githubAPIURLPrefix = ts.URL

		defer func() { githubAPIURLPrefix = original }()

		cmd := GoProjectCmd{
			ModulePath:     "github.com/me/tool/v2",
			GoVersion:      "1.24.5",
			CLI:            true,
			HomebrewTap:    HomebrewTap{Owner: "acme", Name: "homebrew-tap"},
			TimeoutSeconds: 5,
		}

		require.NoError(t, cmd.BeforeReset())
		require.NoError(t, cmd.AfterApply())

		var out bytes.Buffer

		cmd.rootDir = tempDir
		cmd.out = &out

		require.NoError(t, cmd.Run())
		assert.Equal(t, closingMessage+"\n"+
			"Before the first release, add cmd/tool/main.go, completions/tool.{bash,zsh,fish} and the HOMEBREW_TAP_TOKEN repository secret. See CLAUDE.md for details.\n",
			out.String())

		files := snapshot(t, tempDir)

		for name, contents := range files {
			assert.NotContains(t, contents, "{%", name)
		}

		var goReleaser GoReleaserConfig

		require.NoError(t, yaml.Unmarshal([]byte(files[".goreleaser.yaml"]), &goReleaser))

		assert.Equal(t, "tool", goReleaser.ProjectName)
		require.Len(t, goReleaser.Builds, 1)
		assert.Equal(t, "./cmd/tool", goReleaser.Builds[0].Main)
		assert.Equal(t, "tool", goReleaser.Builds[0].Binary)
		assert.Equal(t, []string{"-s -w -X main.version={{ .Version }}"}, goReleaser.Builds[0].Ldflags)
		require.Len(t, goReleaser.Brews, 1)
		assert.Equal(t, "tool", goReleaser.Brews[0].Name)
		assert.Equal(t, "acme", goReleaser.Brews[0].Repository.Owner)
		assert.Equal(t, "homebrew-tap", goReleaser.Brews[0].Repository.Name)
		assert.Equal(t, "{{ .Env.HOMEBREW_TAP_TOKEN }}", goReleaser.Brews[0].Repository.Token)
		assert.Equal(t, "https://github.com/me/tool", goReleaser.Brews[0].Homepage)

		var workflow Workflow

		require.Contains(t, files, ".github/workflows/release.yaml")
		require.NoError(t, yaml.Unmarshal([]byte(files[".github/workflows/release.yaml"]), &workflow))

		steps := workflow.Jobs["release"].Steps
		require.Len(t, steps, 3)
		assert.Equal(t, "^"+cmd.GoVersion, steps[1].With["go-version"])
		assert.Equal(t, "~> v2", steps[2].With["version"], "GoReleaser v3 drops brews")
		assert.Equal(t, "${{ secrets.HOMEBREW_TAP_TOKEN }}", steps[2].Env["HOMEBREW_TAP_TOKEN"])

		require.Contains(t, files, "scripts/third-party-licenses.sh")
		assert.Contains(t, files["scripts/third-party-licenses.sh"], "\t./cmd/tool\n")

		assert.Contains(t, files["CLAUDE.md"], "Edit `CLAUDE.md`.\n\n## Commands (kong)\n")
		assert.Contains(t, files["CLAUDE.md"], "before the first release.\n\n## Package layout and naming\n")
		assert.Contains(t, files["CLAUDE.md"], "godoc-style comments.\n\n## Release and distribution (GoReleaser / Homebrew)\n")
		assert.Contains(t, files["CLAUDE.md"], "`acme/homebrew-tap`")

		assert.Contains(t, files["Makefile"], "CLI_OUTPUT ?= bin/tool\n")
		assert.Contains(t, files["Makefile"], "\nbuild:\n\t@CGO_ENABLED=0 go build -o \"$(CLI_OUTPUT)\" ./cmd/tool\n.PHONY: build\n\ntest:\n")
		assert.Contains(t, files[".gitignore"], "/bin/\n/dist/\n/THIRD_PARTY_LICENSES\n/coverage.out\n")

		assertRefusesToOverwrite(t, &cmd, &out, tempDir)
	})

	t.Run("PythonProject", func(t *testing.T) {
		tempDir, err := os.MkdirTemp("", "python")
		require.NoError(t, err)

		defer func() { _ = os.RemoveAll(tempDir) }()

		o1 := githubAPIURLPrefix
		o2 := pypiURLPrefix
		githubAPIURLPrefix = ts.URL
		pypiURLPrefix = ts.URL

		defer func() {
			githubAPIURLPrefix = o1
			pypiURLPrefix = o2
		}()

		pythonVersion := PythonVersion{}
		err = pythonVersion.UnmarshalText([]byte("3.12"))
		require.NoError(t, err)

		assert.Equal(t, "3", pythonVersion.Major)
		assert.Equal(t, "12", pythonVersion.Minor)

		mypyVersion := SemVer{}
		err = mypyVersion.UnmarshalText([]byte("1.2"))
		require.NoError(t, err)

		assert.Equal(t, "1", mypyVersion.major)
		assert.Equal(t, "2", mypyVersion.minor)
		assert.Equal(t, "0", mypyVersion.bugfix)
		assert.True(t, mypyVersion.Set())

		cmd := PythonProjectCmd{
			ProjectName:             "fs-walk",
			Description:             "description",
			GelatoVersion:           SemVer{},
			ShellCmdOnChangeVersion: SemVer{},
			MypyVersion:             mypyVersion,
			PytestVersion:           SemVer{},
			PytestAsyncioVersion:    SemVer{},
			PytestCovVersion:        SemVer{},
			PoethepoetVersion:       SemVer{},
			PreCommitVersion:        SemVer{},
			PreCommitHooksVersion:   SemVer{},
			PythonVersion:           pythonVersion,
			TimeoutSeconds:          5,
		}

		err = cmd.BeforeReset()
		require.NoError(t, err)

		err = cmd.AfterApply()
		require.NoError(t, err)

		var out bytes.Buffer

		cmd.rootDir = tempDir
		cmd.out = &out

		err = cmd.Run()
		require.NoError(t, err)

		assert.Equal(t, closingMessage+"\n", out.String())

		var contents []byte

		contents, err = os.ReadFile(filepath.Clean(filepath.Join(tempDir, ".pre-commit-config.yaml")))
		require.NoError(t, err)

		var preCommitConfig PreCommitConfig

		err = yaml.Unmarshal(contents, &preCommitConfig)
		require.NoError(t, err)

		revs := map[string]string{}
		hookIds := map[string][]string{}

		for _, repo := range preCommitConfig.Repos {
			revs[repo.Repo] = repo.Rev

			for _, hook := range repo.Hooks {
				hookIds[repo.Repo] = append(hookIds[repo.Repo], hook.Id)
			}
		}

		assert.Equal(t, map[string]string{
			"https://github.com/astral-sh/ruff-pre-commit":   "v" + pypiVersion,
			"https://github.com/pre-commit/pre-commit-hooks": genericGithubTag,
			"local": "",
			"https://github.com/satoseino/shell-cmd-on-change": shellCmdOnChangeTag,
			"https://github.com/satoseino/gelato":              gelatoTag,
		}, revs)
		assert.Equal(t, []string{"mypy"}, hookIds["local"])

		contents, err = os.ReadFile(filepath.Clean(filepath.Join(tempDir, ".github", "workflows", "python-lint-on-pr.yaml")))
		require.NoError(t, err)

		var workflow Workflow

		err = yaml.Unmarshal(contents, &workflow)
		require.NoError(t, err)

		steps := workflow.Jobs["lint"].Steps
		lastStep := steps[len(steps)-1]

		assert.True(t, strings.HasPrefix(lastStep.Run, "uv run pre-commit run "), "the mypy hook needs the project environment")
		assert.Equal(t, "gelato", lastStep.Env["SKIP"], "gelato should not run in CI")

		contents, err = os.ReadFile(filepath.Clean(filepath.Join(tempDir, "pyproject.toml")))
		require.NoError(t, err)

		var pyProjectToml PyProjectToml

		err = toml.Unmarshal(contents, &pyProjectToml)
		require.NoError(t, err)

		assert.Equal(t, cmd.ProjectName, pyProjectToml.Project.Name)
		assert.Equal(t, cmd.Description, pyProjectToml.Project.Description)
		assert.Equal(t, fmt.Sprintf("~=%s.0", cmd.PythonVersion.String()), pyProjectToml.Project.RequiresPython)
		assert.Equal(t, "py.typed", pyProjectToml.Tool.SetupTools.PackageData[dashLower(cmd.ProjectName)][0])

		assert.NotContains(t, string(contents), "pytest-mock", "the generated CLAUDE.md bans it")
		assert.Equal(t, "py312", pyProjectToml.Tool.Ruff.TargetVersion)
		assert.Equal(t, []string{"fs_walk"}, pyProjectToml.Tool.Coverage.Run.Source)
		assert.ElementsMatch(t, slices.Collect(maps.Keys(pyProjectToml.DepGroups)), pyProjectToml.Tool.Uv.DefaultGroups, "every group should be installed by default")

		pypiSemVer := &SemVer{}
		err = pypiSemVer.SetFromString(pypiVersion)
		require.NoError(t, err)

		latest := pypiSemVer.MajorMinor()
		expectedDeps := map[string]map[string]string{
			"dev":     {"poethepoet": latest, "pre-commit": latest},
			"linting": {"ruff": latest, "mypy": mypyVersion.MajorMinor()},
			"test":    {"pytest": latest, "pytest-asyncio": latest, "pytest-cov": latest},
		}

		deps := map[string]map[string]string{}

		for group, specifiers := range pyProjectToml.DepGroups {
			deps[group] = map[string]string{}

			for _, specifier := range specifiers {
				name, version, found := strings.Cut(specifier, "~=")
				require.True(t, found, specifier)

				deps[group][name] = version
			}
		}

		assert.Equal(t, expectedDeps, deps)

		files := snapshot(t, tempDir)

		assert.Contains(t, files["mypy.ini"], "\npython_version = 3.12\n")
		assert.Contains(t, files["mypy.ini"], "\nstrict = True\n")

		for _, name := range []string{"tests/__init__.py", "src/fs_walk/__init__.py"} {
			require.Contains(t, files, name)
			assert.Empty(t, files[name], name)
		}

		assert.Equal(t, "-> CLAUDE.md", files["AGENTS.md"])
		assert.True(t, strings.HasPrefix(files["CLAUDE.md"], "# fs-walk\n"))

		for _, unwanted := range []string{"TODO", "FastAPI", "MongoDB", "Docker"} {
			assert.NotContains(t, files["CLAUDE.md"], unwanted)
		}

		for name, text := range files {
			assert.NotContains(t, text, "{%", name)
			assert.NotRegexp(t, `(?m)[ \t]+$`, text, "%s should pass the trailing-whitespace hook", name)

			if text != "" && !strings.HasPrefix(text, "-> ") {
				assert.Regexp(t, `[^\n]\n\z`, text, "%s should pass the end-of-file-fixer hook", name)
			}
		}

		var contents1 []byte

		constantFiles := []string{
			".gitignore",
			"gelato.toml",
			"pytest.ini",
			"tests/conftest.py",
			"tests/pytest_output.py",
		}
		for _, name := range constantFiles {
			contents, err = os.ReadFile(filepath.Clean(filepath.Join(tempDir, name)))
			require.NoError(t, err)

			contents1, err = os.ReadFile(filepath.Clean(filepath.Join(".python", name+tmpltExt)))
			require.NoError(t, err)

			assert.Equal(t, contents1, contents)
		}

		assertRefusesToOverwrite(t, &cmd, &out, tempDir)
	})

	t.Run("TsCdkProject", func(t *testing.T) {
		tempDir, err := os.MkdirTemp("", "ts-cdk")
		require.NoError(t, err)

		defer func() { _ = os.RemoveAll(tempDir) }()

		o1 := githubAPIURLPrefix
		o2 := npmAPIBURLPrefix
		githubAPIURLPrefix = ts.URL
		npmAPIBURLPrefix = ts.URL

		defer func() {
			githubAPIURLPrefix = o1
			npmAPIBURLPrefix = o2
		}()

		nodejsVersion := NodejsVersion{}
		err = nodejsVersion.UnmarshalText([]byte("20.19"))

		require.NoError(t, err)

		assert.Equal(t, "20", nodejsVersion.Major)
		assert.Equal(t, "19", nodejsVersion.Minor)

		cmd := TsCdkProjectCmd{
			ProjectName:             "adhoc",
			EslintVersion:           SemVer{},
			EslintJsVersion:         SemVer{},
			TypeScriptEslintVersion: SemVer{},
			VitestVersion:           SemVer{},
			AwsCdkCliVersion:        SemVer{},
			GlobalsVersion:          SemVer{},
			PrettierVersion:         SemVer{},
			TsxVersion:              SemVer{},
			TypeScriptVersion:       SemVer{},
			AwsCdkLibVersion:        SemVer{},
			ConstructsVersion:       SemVer{},
			YamlVersion:             SemVer{},
			GelatoVersion:           SemVer{},
			ShellCmdOnChangeVersion: SemVer{},
			NodejsVersion:           nodejsVersion,
			TimeoutSeconds:          5,
		}

		err = cmd.BeforeReset()
		require.NoError(t, err)

		err = cmd.AfterApply()
		require.NoError(t, err)

		var out bytes.Buffer

		cmd.rootDir = tempDir
		cmd.out = &out

		err = cmd.Run()
		require.NoError(t, err)

		assert.Equal(t, closingMessage+"\n", out.String())

		var contents, contents1 []byte

		constantFiles := []string{
			".gitignore",
			".prettierignore",
			".prettierrc.json",
			"cdk.json",
			"eslint.config.js",
			"gelato.toml",
			"tsconfig.json",
			"vitest.config.ts",
			filepath.Join("src", "main.ts"),
			filepath.Join("test", "utils.ts"),
		}
		for _, name := range constantFiles {
			contents, err = os.ReadFile(filepath.Clean(filepath.Join(tempDir, name)))
			require.NoError(t, err)

			contents1, err = os.ReadFile(filepath.Clean(filepath.Join(".ts.cdk", name+tmpltExt)))
			require.NoError(t, err)

			assert.Equal(t, contents1, contents)
		}

		var packageJson PackageJson

		contents, err = os.ReadFile(filepath.Clean(filepath.Join(tempDir, "package.json")))
		require.NoError(t, err)

		err = json.Unmarshal(contents, &packageJson)
		require.NoError(t, err)

		assert.Equal(t, cmd.ProjectName, packageJson.Name)
		assert.True(t, packageJson.Private)
		assert.Equal(t, ">=20.19.0", packageJson.Engines["node"])

		for _, vs := range cmd.VersionSetters {
			if vs.Registry != NPM {
				continue
			}

			if version, ok := packageJson.DevDependencies[vs.Name]; ok {
				assert.Equal(t, "^"+npmVersion, version)
			} else {
				assert.Equal(t, "^"+npmVersion, packageJson.Dependencies[vs.Name])
			}
		}

		assert.Equal(t, "^20.0.0", packageJson.DevDependencies["@types/node"], "minor versions of @types/node don't track Node's")
		assert.Contains(t, packageJson.DevDependencies, "yaml", "only tests use it")

		files := snapshot(t, tempDir)

		for name, text := range files {
			assert.NotContains(t, text, "{%", name)

			for _, removed := range []string{"@aws-cdk/assert", "@vitest/coverage-v8", "esbuild"} {
				assert.NotContains(t, text, removed, name)
			}
		}

		var cdkJson struct {
			Context map[string]any `json:"context"`
		}

		require.NoError(t, json.Unmarshal([]byte(files["cdk.json"]), &cdkJson))
		assert.NotEmpty(t, cdkJson.Context, "createTestApp reads the feature flags from it")

		assert.Equal(t, "-> CLAUDE.md", files["AGENTS.md"])
		assert.True(t, strings.HasPrefix(files["CLAUDE.md"], "# adhoc\n"))
		assert.Contains(t, files["CLAUDE.md"], "start with `adhoc-`")
		assert.NotContains(t, files["CLAUDE.md"], "TODO")

		var preCommitConfig PreCommitConfig

		require.NoError(t, yaml.Unmarshal([]byte(files[".pre-commit-config.yaml"]), &preCommitConfig))
		require.Len(t, preCommitConfig.Repos, 3)

		revs := map[string]string{}
		hookNames := make([]string, 0, len(preCommitConfig.Repos))

		for _, repo := range preCommitConfig.Repos {
			revs[repo.Repo] = repo.Rev

			for _, hook := range repo.Hooks {
				hookNames = append(hookNames, hook.Id+":"+hook.Name)
			}
		}

		assert.Equal(t, map[string]string{
			"local": "",
			"https://github.com/satoseino/shell-cmd-on-change": shellCmdOnChangeTag,
			"https://github.com/satoseino/gelato":              gelatoTag,
		}, revs)
		assert.Equal(t, []string{"cdk-check:cdk-check", "shell-cmd-on-change:npm-ci", "gelato:"}, hookNames)

		var workflow Workflow

		require.NoError(t, yaml.Unmarshal([]byte(files[".github/workflows/test-and-lint.yaml"]), &workflow))

		var commands []string

		for _, step := range workflow.Jobs["test-and-lint"].Steps {
			if step.Run != "" {
				commands = append(commands, step.Run)
			}

			if strings.HasPrefix(step.Uses, "actions/setup-node@") {
				assert.Equal(t, "20", step.With["node-version"])
			}
		}

		assert.Equal(t, []string{"npm ci", "npm run check", "npm test"}, commands)

		assertRefusesToOverwrite(t, &cmd, &out, tempDir)
	})
}

// assertRefusesToOverwrite reruns cmd in the project it has just scaffolded in
// dir, after removing one file. The rerun must list every remaining file, and
// neither restore the removed one nor print the closing message again.
func assertRefusesToOverwrite(t *testing.T, cmd interface{ Run() error }, out *bytes.Buffer, dir string) {
	t.Helper()

	require.NoError(t, os.Remove(filepath.Join(dir, "gelato.toml")))

	before := snapshot(t, dir)

	out.Reset()

	err := cmd.Run()
	require.Error(t, err)

	_, listing, found := strings.Cut(err.Error(), "\n")
	require.True(t, found)

	assert.Equal(t, slices.Sorted(maps.Keys(before)), strings.Split(listing, "\n"))
	assert.Equal(t, before, snapshot(t, dir))
	assert.Empty(t, out.String())
}

// snapshot maps the slash-separated path of every non-directory under dir to
// its contents, or to its target for a symlink.
func snapshot(t *testing.T, dir string) map[string]string {
	t.Helper()

	found := map[string]string{}

	tree := os.DirFS(dir)

	err := fs.WalkDir(tree, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}

		if entry.Type()&fs.ModeSymlink != 0 {
			target, linkErr := os.Readlink(filepath.Join(dir, name))
			found[name] = "-> " + target

			return linkErr
		}

		contents, err := fs.ReadFile(tree, name)
		found[name] = string(contents)

		return err
	})
	require.NoError(t, err)

	return found
}

func TestGoProjectName(t *testing.T) {
	testCases := []struct {
		name       string
		modulePath string
		expected   string
	}{
		{name: "plain name", modulePath: "tool", expected: "tool"},
		{name: "GitHub path", modulePath: "github.com/a/tool", expected: "tool"},
		{name: "major-version suffix", modulePath: "github.com/a/tool/v2", expected: "tool"},
		{name: "invalid major-version suffix", modulePath: "github.com/a/tool/v1", expected: "v1"},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			cmd := GoProjectCmd{ModulePath: tc.modulePath}

			assert.Equal(t, tc.expected, cmd.ProjectName())
		})
	}
}

func TestGoProjectRepositoryURL(t *testing.T) {
	testCases := []struct {
		name       string
		modulePath string
		expected   string
	}{
		{name: "GitHub path", modulePath: "github.com/a/tool", expected: "https://github.com/a/tool"},
		{name: "major-version suffix", modulePath: "github.com/a/tool/v2", expected: "https://github.com/a/tool"},
		{name: "invalid major-version suffix", modulePath: "github.com/a/tool/v1", expected: "https://github.com/a/tool/v1"},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			cmd := GoProjectCmd{ModulePath: tc.modulePath}

			assert.Equal(t, tc.expected, cmd.RepositoryURL())
		})
	}
}

func TestHomebrewTapUnmarshalText(t *testing.T) {
	testCases := []struct {
		name     string
		text     string
		expected HomebrewTap
		wantErr  bool
	}{
		{name: "valid", text: "me/homebrew-tap", expected: HomebrewTap{Owner: "me", Name: "homebrew-tap"}},
		{name: "no slash", text: "homebrew-tap", wantErr: true},
		{name: "two slashes", text: "github.com/me/homebrew-tap", wantErr: true},
		{name: "empty owner", text: "/homebrew-tap", wantErr: true},
		{name: "empty repo", text: "me/", wantErr: true},
		{name: "whitespace", text: "me/homebrew tap", wantErr: true},
		{name: "empty", text: "", wantErr: true},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			var tap HomebrewTap

			err := tap.UnmarshalText([]byte(tc.text))
			if tc.wantErr {
				require.ErrorContains(t, err, "owner/repo")
			} else {
				require.NoError(t, err)
			}

			assert.Equal(t, tc.expected, tap)
		})
	}
}

// TestGoProjectCLIFlags covers only rejected flags: kong validates before it
// calls AfterApply, so no case reaches the network.
func TestGoProjectCLIFlags(t *testing.T) {
	testCases := []struct {
		name     string
		expected string
		args     []string
	}{
		{name: "--cli alone", args: []string{"--cli"}, expected: "--homebrew-tap"},
		{name: "--homebrew-tap alone", args: []string{"--homebrew-tap", "a/b"}, expected: "--cli"},
		{name: "malformed tap", args: []string{"--cli", "--homebrew-tap", "tap"}, expected: "owner/repo"},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			parser, err := kong.New(&GoProjectCmd{})
			require.NoError(t, err)

			_, err = parser.Parse(append(tc.args, "github.com/me/tool"))
			require.ErrorContains(t, err, tc.expected)
		})
	}
}

func TestRenderTree(t *testing.T) {
	data := struct{ Name string }{Name: "my-project"}

	testCases := []struct {
		name     string
		tree     fstest.MapFS
		expected []outputFile
	}{
		{
			name: "same base name in two directories",
			tree: fstest.MapFS{
				".tree/a/__init__.py.tmplt": {Data: []byte("a")},
				".tree/b/__init__.py.tmplt": {Data: []byte("b")},
			},
			expected: []outputFile{
				{path: "a/__init__.py", contents: []byte("a")},
				{path: "b/__init__.py", contents: []byte("b")},
			},
		},
		{
			name:     "empty template",
			tree:     fstest.MapFS{".tree/py.typed.tmplt": {}},
			expected: []outputFile{{path: "py.typed"}},
		},
		{
			name: "substitution next to a GitHub Actions expression",
			tree: fstest.MapFS{
				".tree/.github/ci.yaml.tmplt": {Data: []byte("{% .Name %} {% DashLower .Name %} ${{ github.ref }}")},
			},
			expected: []outputFile{
				{path: ".github/ci.yaml", contents: []byte("my-project my_project ${{ github.ref }}")},
			},
		},
		{
			name: "AGENTS.md link next to every CLAUDE.md",
			tree: fstest.MapFS{
				".tree/CLAUDE.md.tmplt":            {Data: []byte("root")},
				".tree/docs/guide/CLAUDE.md.tmplt": {Data: []byte("nested")},
			},
			expected: []outputFile{
				{path: "CLAUDE.md", contents: []byte("root")},
				{path: "AGENTS.md", linkTarget: "CLAUDE.md"},
				{path: "docs/guide/CLAUDE.md", contents: []byte("nested")},
				{path: "docs/guide/AGENTS.md", linkTarget: "CLAUDE.md"},
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			files, err := renderTree(tc.tree, ".tree", data)
			require.NoError(t, err)

			require.Len(t, files, len(tc.expected))

			for i, expected := range tc.expected {
				assert.Equal(t, expected.path, files[i].path)
				assert.Equal(t, expected.linkTarget, files[i].linkTarget)
				assert.Equal(t, string(expected.contents), string(files[i].contents))
			}
		})
	}

	t.Run("error names the full template path", func(t *testing.T) {
		tree := fstest.MapFS{
			".tree/a/same.txt.tmplt": {Data: []byte("fine")},
			".tree/b/same.txt.tmplt": {Data: []byte("{% .Missing %}")},
		}

		files, err := renderTree(tree, ".tree", data)
		require.ErrorContains(t, err, ".tree/b/same.txt.tmplt")
		assert.Nil(t, files)
	})
}

func TestWriteAll(t *testing.T) {
	t.Run("files and links", func(t *testing.T) {
		dir := t.TempDir()

		// An existing directory is not a conflict.
		require.NoError(t, os.Mkdir(filepath.Join(dir, "docs"), 0750))

		err := writeAll(dir, []outputFile{
			{path: "docs/CLAUDE.md", contents: []byte("instructions")},
			{path: "docs/AGENTS.md", linkTarget: "CLAUDE.md"},
			{path: "src/pkg/py.typed"},
		})
		require.NoError(t, err)

		assert.Equal(t, map[string]string{
			"docs/CLAUDE.md":   "instructions",
			"docs/AGENTS.md":   "-> CLAUDE.md",
			"src/pkg/py.typed": "",
		}, snapshot(t, dir))

		contents, err := os.ReadFile(filepath.Clean(filepath.Join(dir, "docs", "AGENTS.md")))
		require.NoError(t, err)
		assert.Equal(t, "instructions", string(contents))
	})

	t.Run("conflicts", func(t *testing.T) {
		dir := t.TempDir()

		require.NoError(t, os.WriteFile(filepath.Join(dir, "b.txt"), []byte("mine"), 0600))
		require.NoError(t, os.Symlink("nowhere", filepath.Join(dir, "a.txt")))

		before := snapshot(t, dir)

		err := writeAll(dir, []outputFile{
			{path: "new/c.txt", contents: []byte("c")},
			{path: "b.txt", contents: []byte("b")},
			{path: "a.txt", contents: []byte("a")},
		})
		require.ErrorContains(t, err, ":\na.txt\nb.txt")
		assert.NotContains(t, err.Error(), "c.txt")
		assert.Equal(t, before, snapshot(t, dir))
		assert.NoDirExists(t, filepath.Join(dir, "new"))
	})

	t.Run("parent path is a regular file", func(t *testing.T) {
		dir := t.TempDir()

		require.NoError(t, os.WriteFile(filepath.Join(dir, "src"), nil, 0600))

		err := writeAll(dir, []outputFile{
			{path: "a.txt", contents: []byte("a")},
			{path: "src/b.txt", contents: []byte("b")},
		})
		require.ErrorContains(t, err, "src/b.txt")
		assert.NoFileExists(t, filepath.Join(dir, "a.txt"))
	})
}

func TestGetVersions(t *testing.T) {
	handlerFactory := func(registry, name, version string) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			t.Helper()

			contents, err := os.ReadFile(fmt.Sprintf("testdata/%s.%s.resp.json", registry, name))
			require.NoError(t, err)

			tmplt, err := template.New("response").Parse(string(contents))
			require.NoError(t, err)

			err = tmplt.Execute(w, version)
			require.NoError(t, err)
		})
	}

	blackVersion := "25.1.0"
	golangciLintVersion := "v2.2.2"
	shellCmdOnChangeVersion := "2.1.0"
	awsCdkLibVersion := "2.204.0"

	mux := http.NewServeMux()

	mux.Handle("GET /black/json", handlerFactory("pypi", "black", blackVersion))
	mux.Handle("GET /golangci/golangci-lint/releases/latest", handlerFactory("github", "golangci-lint", golangciLintVersion))
	mux.Handle("GET /satoseino/shell-cmd-on-change/releases/latest", handlerFactory("github", "shell-cmd-on-change", shellCmdOnChangeVersion))
	mux.Handle("GET /aws-cdk-lib", handlerFactory("npm", "aws-cdk-lib", awsCdkLibVersion))

	ts := httptest.NewServer(mux)

	defer ts.Close()

	t.Run("PyPIPackageLatestVersion", func(t *testing.T) {
		original := pypiURLPrefix
		pypiURLPrefix = ts.URL

		defer func() {
			pypiURLPrefix = original
		}()

		v, err1 := PyPIPackageLatestVersion(context.Background(), "black")

		require.NoError(t, err1)
		assert.Equal(t, blackVersion, v)
	})

	t.Run("GitHubProjectLatestReleaseTag", func(t *testing.T) {
		original := githubAPIURLPrefix
		githubAPIURLPrefix = ts.URL

		defer func() {
			githubAPIURLPrefix = original
		}()

		v, err1 := GitHubProjectLatestReleaseTag(context.Background(), "golangci", "golangci-lint")

		require.NoError(t, err1)
		assert.Equal(t, golangciLintVersion, v)

		v, err1 = GitHubProjectLatestReleaseTag(context.Background(), "satoseino", "shell-cmd-on-change")

		require.NoError(t, err1)
		assert.Equal(t, shellCmdOnChangeVersion, v)
	})

	t.Run("NPMPackageLatestVersion", func(t *testing.T) {
		original := npmAPIBURLPrefix
		npmAPIBURLPrefix = ts.URL

		defer func() {
			npmAPIBURLPrefix = original
		}()

		v, err1 := NPMPackageLatestVersion(context.Background(), "aws-cdk-lib")

		require.NoError(t, err1)
		assert.Equal(t, awsCdkLibVersion, v)
	})
}

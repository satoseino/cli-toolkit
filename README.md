# Personal CLI Toolkit

Various CLI programs that aid my own workflows.

## Installation

With [Homebrew](https://brew.sh) (macOS and Linux), one formula installs all four binaries below, plus bash, zsh and fish completions for `toolkit`:

```bash
brew install satoseino/tap/cli-toolkit
```

Restart the shell after the first install so the completions load. zsh picks them up only if `$(brew --prefix)/share/zsh/site-functions` is on `FPATH` before `compinit` runs. bash needs `bash-completion@2` installed and sourced. fish needs nothing.

Alternatively, install each binary with `go install`, as shown below. This doesn't install any completions.

- `toolkit` provides starter templates for Go, Python or AWS CDK projects.

  ```bash
  go install github.com/satoseino/cli-toolkit/cmd/toolkit@latest
  ```

  For a Go project that is a CLI program, `--cli` and `--homebrew-tap` (always used together) add a GoReleaser and Homebrew release setup, plus conventions for [kong](https://github.com/alecthomas/kong) commands and shell completions:

  ```bash
  toolkit start-go-project --cli --homebrew-tap me/homebrew-tap github.com/me/tool
  ```

- `toolkit-assume-role` performs the AWS CLI credential process.
  It prompts for the MFA code on the terminal itself (`/dev/tty`, or the console on Windows), so it needs an interactive terminal.

  ```bash
  go install github.com/satoseino/cli-toolkit/cmd/toolkit-assume-role@latest
  ```

  This is the only binary that supports Windows, where `go install` is the only way to install it. Use Windows Terminal. Git Bash's default window (mintty) gives Windows programs a console only with pseudo-console support
  enabled (`MSYS=enable_pcon`) or through `winpty`. Inside WSL, use the Linux binary.

- `toolkit-show-md` takes a Markdown file, converts it to a GitHub style HTML and displays the HTML in user's default browser.

  ```bash
  go install github.com/satoseino/cli-toolkit/cmd/toolkit-show-md@latest
  ```

- `toolkit-serve-md` serves the Markdown files inside a set of folders as GitHub style HTML pages. It listens on `127.0.0.1` only
  and runs in the foreground until terminated. The URL path is the absolute path of the file, e.g.
  `http://localhost:18090/home/me/docs/spec.md`. Links between `.md` files work, and an open page reloads itself when its file changes.

  ```bash
  go install github.com/satoseino/cli-toolkit/cmd/toolkit-serve-md@latest
  ```

  It reads two environment variables at startup, so restart it after changing them:

  - `TOOLKIT_SERVE_MD_ROOTS` (required): `:`-separated absolute paths of the folders to serve. Files outside them are never served.
  - `TOOLKIT_SERVE_MD_PORT`: the port to listen on, `18090` by default. The `-port` flag takes precedence.

  ```bash
  TOOLKIT_SERVE_MD_ROOTS="$HOME/docs:$HOME/projects/notes" toolkit-serve-md
  ```

## Version

`toolkit --version` (or `-V`) prints the installed version. The other three binaries take `-version`, e.g. `toolkit-assume-role -version`, and print it to stderr.

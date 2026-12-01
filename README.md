# ReviewBot

[![Tests](https://github.com/loveRyujin/ReviewBot/actions/workflows/test.yml/badge.svg)](https://github.com/loveRyujin/ReviewBot/actions/workflows/test.yml)
[![codecov](https://codecov.io/gh/loveRyujin/ReviewBot/branch/master/graph/badge.svg)](https://codecov.io/gh/loveRyujin/ReviewBot)
[![Go Report Card](https://goreportcard.com/badge/github.com/loveRyujin/ReviewBot)](https://goreportcard.com/report/github.com/loveRyujin/ReviewBot)
[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](https://opensource.org/licenses/MIT)
[![Go Version](https://img.shields.io/github/go-mod/go-version/loveRyujin/ReviewBot)](https://github.com/loveRyujin/ReviewBot)
[![GitHub release](https://img.shields.io/github/release/loveRyujin/ReviewBot.svg)](https://github.com/loveRyujin/ReviewBot/releases)
[![Ask DeepWiki](https://deepwiki.com/badge.svg)](https://deepwiki.com/loveRyujin/ReviewBot)

English | [简体中文](./README_zh-cn.md)

An AI-powered command-line tool that helps developers generate commit messages, perform code reviews, and streamline daily development tasks based on Git repository changes.

## Installation

- **Download Pre-built Binaries**: Get the latest release from [Releases](https://github.com/loveRyujin/ReviewBot/releases) and add the directory to your `PATH`.
- **Build from Source** (requires Go >= 1.24.0):
  ```sh
  git clone https://github.com/loveRyujin/ReviewBot.git
  cd ReviewBot
  make install
  ```
  The `make install` command will compile and install the executable to `GOBIN` (or `GOPATH/bin`). If you only want to build the binary in the repository, run `make build`, which places the executable at `bin/reviewbot` (`bin/reviewbot.exe` on Windows).

To verify the installation:
```sh
reviewbot --help
```
You should see the following output:
```
  ____                   _                     ____            _
 |  _ \    ___  __   __ (_)   ___  __      __ | __ )    ___   | _
 | |_) |  / _ \ \ \ / / | |  / _ \ \ \ /\ / / |  _ \   / _ \  | __|
 |  _ <  |  __/  \ V /  | | |  __/  \ V  V /  | |_) | | (_) | | _
 |_| \_\  \___|   \_/   |_|  \___|   \_/\_/   |____/   \___/   \__|

A command-line tool that helps generate git commit messages, code reviews, etc.

Usage:
  reviewbot [flags]
  reviewbot [command]

Available Commands:
  commit      Automically generate commit message
  config      Manage configuration settings
  help        Help about any command
  init        Initialize ReviewBot configuration
  review      Auto review code changes in git stage

Flags:
  -c, --config string            config file path
  -h, --help                     help for reviewbot
      --version version[=true]   Print version information and quit.

Use "reviewbot [command] --help" for more information about a command.
```
![reviewbot](./images/reviewbot.gif)

## Features

- Generate git commit messages following Conventional Commits specification
- Automatically review code changes and provide suggestions
- Support for multiple output languages with translation
- Stream output support for real-time feedback
- Read external git diff from stdin, file, or command-line arguments
- Customize git diff context lines
- Configure ignore file patterns
- Custom prompt template directory via configuration or environment variables
- Network configuration including proxy, base_url, and request timeout
- Flexible AI provider and model selection via configuration or command-line arguments

## Usage

### Configuration Methods

ReviewBot uses the file selected by `--config`. Without that flag it searches `./config/`, the current directory, and the user configuration directory, in that order, for `reviewbot.yaml`. Run `reviewbot init` to create a configuration interactively. Its default location is the `reviewbot` subdirectory of the OS user configuration directory.

Environment variables override file settings. For example, `REVIEWBOT_AI_BASE_URL` sets `ai.base_url`. Explicit CLI flags such as `--ai-provider` and `--ai-model` take precedence. Set `runtime.commit.preview`, `runtime.review.mode`, or `runtime.review.stream` to change command defaults. Use `--preview=false` or `--stream=false` to disable an enabled setting for one invocation. The `--output_lang` flag overrides the command's `output_lang` setting and the shared `git.lang` fallback.

`config list` shows the effective settings and masks the API key and custom headers. `config set` updates the selected file and leaves environment overrides out of the file. On first use, `reviewbot --config ./reviewbot.yaml config set ai.api_key "<your-api-key>"` creates the file if needed.

#### Custom Prompt Templates

To customize prompts, set `prompt.folder` in the configuration file (or use the `REVIEWBOT_PROMPT_FOLDER` environment variable). Templates in this directory will override built-in templates (keep the same filename). Currently customizable templates include:
- `code_review_file_diff.tmpl`
- `conventional_commit.tmpl`
- `summarize_file_diff.tmpl`
- `summarize_title.tmpl`
- `translation.tmpl`

All templates use Go `text/template` syntax and rely on predefined placeholders (e.g., `{{ .file_diffs }}`, `{{ .summary_points }}`, `{{ .output_language }}`).
You can copy templates from the `prompt/template/` directory to your custom directory and modify them, for example:
```text
Below is the code patch, please provide feedback:

{{ .file_diffs }}
```
As long as you maintain the placeholder names, the system will populate them with the appropriate data during prompt generation.

Common placeholder descriptions:
- `{{ .file_diffs }}`: The complete Git diff or individual file diff text
- `{{ .summary_points }}`: List of file-level summaries generated by the model, commonly used for subsequent commit message refinement
- `{{ .output_language }}`: Target output language identifier (e.g., `en`, `zh-cn`)
- `{{ .output_message }}`: Original text content to be translated

### Anthropic (Claude)

Save the following as `reviewbot.yaml`, choose a model available to your account, and set `REVIEWBOT_AI_API_KEY` in your environment. Keep the `api_key` entry so the configuration loader can apply the environment override.

```yaml
ai:
  provider: anthropic
  api_key: ""
  model: claude-sonnet-4-6
  max_tokens: 2048
```

Run a regular review or stream the text as it arrives.

```sh
reviewbot --config reviewbot.yaml review
reviewbot --config reviewbot.yaml review --stream
```

The default endpoint is `https://api.anthropic.com/v1/messages`. For a Messages-compatible gateway, set `ai.base_url` to its base URL (an optional trailing `/v1` is supported). The client uses the shared `proxy` settings. Sampling uses the model defaults for compatibility across Claude models. [Anthropic Messages API](https://platform.claude.com/docs/en/build-with-claude/working-with-messages)

### Check Version

Display semantic version:
```sh
reviewbot --version
```
Display detailed version information:
```sh
reviewbot --version=raw
```

### Initialize Configuration

```sh
reviewbot init
```
![reviewbot_init](./images/reviewbot_init.gif)

### Generate Git Commit Message

```sh
git add .
reviewbot commit
```
![commit](./images/commit.gif)

Preview mode:
```sh
git add .
reviewbot commit --preview
```
![commit_preview](./images/commit_preview.gif)

### Perform Code Review

```sh
git add .
reviewbot review
```
![review](./images/review_spinner.gif)

### List Available Configuration Options

```sh
reviewbot config list
```
Configuration list display:
![review_config_list](./images/review_config_list.gif)

### Update Configuration

```sh
reviewbot config set ai.api_key xxxxxx
```
Successful update example:
![config_set](./images/config_set.png)
![review_config_set](./images/review_config_set.gif)

### Enable Stream Output (review command)

```sh
reviewbot review --stream
```
![review_stream](./images/review_stream.gif)

### Specify Output Language (review & commit commands)

```sh
reviewbot review --output_lang=zh-cn
reviewbot commit --output_lang=zh-cn
```
![review_translation](./images/review_spinner_translation.gif)

### Get Git Diff from External Sources

Specify `--mode=external`:
- Standard input (pipe, redirection):
  ```sh
  git add .
  git diff --staged | reviewbot review --mode=external
  ```
  ![review_external_pipe](./images/review_external_pipe.gif)
- File:
  ```sh
  git add .
  git diff --staged > git_diff.txt
  reviewbot review --mode=external --diff_file=git_diff.txt
  ```
  ![review_external_file](./images/review_external_file.gif)
- Command-line arguments:
  ```sh
  reviewbot review --mode=external your_git_diff_content
  ```
  ![review_external_args](./images/review_external_args.gif)

## Additional Notes

If your network environment cannot directly access certain LLM APIs, you can configure a custom `base_url` as shown in the `config/reviewbot.yaml` example.

We recommend using [openrouter](https://openrouter.ai/).

## Roadmap

Check out [TODO.md](./TODO.md) to learn about the project's improvement plans and development roadmap. Contributions and suggestions are welcome!

## Acknowledgments

This project is inspired by and references [appleboy/CodeGPT](https://github.com/appleboy/CodeGPT). CodeGPT is a command-line tool written in Go that uses ChatGPT AI (such as gpt-4o, gpt-4-turbo, gpt-3.5-turbo models) to automatically generate Git commit messages or perform code review summaries, and automatically installs git prepare-commit-msg hooks.

## License

This project is licensed under the MIT License. See the [LICENSE](./LICENSE) file for details.


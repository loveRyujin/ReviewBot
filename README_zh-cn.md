# ReviewBot

[![Tests](https://github.com/loveRyujin/ReviewBot/actions/workflows/test.yml/badge.svg)](https://github.com/loveRyujin/ReviewBot/actions/workflows/test.yml)
[![codecov](https://codecov.io/gh/loveRyujin/ReviewBot/branch/master/graph/badge.svg)](https://codecov.io/gh/loveRyujin/ReviewBot)
[![Go Report Card](https://goreportcard.com/badge/github.com/loveRyujin/ReviewBot)](https://goreportcard.com/report/github.com/loveRyujin/ReviewBot)
[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](https://opensource.org/licenses/MIT)
[![Go Version](https://img.shields.io/github/go-mod/go-version/loveRyujin/ReviewBot)](https://github.com/loveRyujin/ReviewBot)
[![GitHub release](https://img.shields.io/github/release/loveRyujin/ReviewBot.svg)](https://github.com/loveRyujin/ReviewBot/releases)
[![Ask DeepWiki](https://deepwiki.com/badge.svg)](https://deepwiki.com/loveRyujin/ReviewBot)

[English](./README.md) | 简体中文 

一个人工智能驱动的命令行工具，根据 Git 仓库里的变更帮助开发人员生成 commit message、执行 code review 等日常工作。

## 安装方式
- **下载发布包**：从 [Release](https://github.com/loveRyujin/ReviewBot/releases) 获取预编译二进制，并将所在目录加入 `PATH`。
- **源码安装**（需要 Go >= 1.25.0）：
  ```sh
  git clone https://github.com/loveRyujin/ReviewBot.git
  cd ReviewBot
  make install
  ```
  `make install` 会编译并把可执行文件安装到 `GOBIN`（或 `GOPATH/bin`）。若只想在仓库内生成二进制，可执行 `make build`，文件会位于 `bin/reviewbot`（Windows 下为 `bin/reviewbot.exe`）。

安装后执行以下命令进行验证：
```sh
reviewbot --help
```
输出以下信息即代表安装成功：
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

## 功能
- 帮助生成符合 Conventional Commits 规范的 git commit message。
- 自动审查代码变更并给出建议。
- 支持输出指定翻译语言。
- 支持流式输出。
- 支持从标准输入、文件或命令行参数读取外部 git diff。
- 支持自定义 git diff 的上下文行数。
- 支持配置需要忽略的文件列表。
- 支持通过配置或环境变量指定自定义 Prompt 模板目录。
- 支持 proxy、base_url、请求超时等网络相关配置。
- 支持通过配置或命令行参数自定义 AI provider / model。
- 支持使用 ChatGPT 套餐（Sign in with ChatGPT）或 Cursor 订阅代替 API 密钥。

## 使用方法
### 配置方式
使用 `--config` 可指定配置文件。省略时，ReviewBot 依次在 `./config/`、当前目录和用户配置目录中查找 `reviewbot.yaml`，使用首个匹配文件。运行 `reviewbot init` 可交互创建配置，其默认位置是操作系统用户配置目录下的 `reviewbot` 子目录。

环境变量会覆盖文件值，例如 `REVIEWBOT_AI_BASE_URL` 对应 `ai.base_url`。显式传入的命令行参数优先级最高，包括 `--ai-provider` 和 `--ai-model`。可在配置中设置 `runtime.commit.preview`、`runtime.review.mode` 和 `runtime.review.stream`，也可通过 `--preview=false` 或 `--stream=false` 临时关闭相应选项。输出语言按 `--output_lang`、当前命令的 `output_lang`、通用的 `git.lang` 依次取值。`gemini` 和 `anthropic` 没有默认模型：请将 `ai.model` 设为账号可用的模型，否则 ReviewBot 会在发送请求前报错并给出提示。

`config list` 显示生效的配置，并隐藏 API 密钥和自定义请求头。`config set` 更新选中的文件，环境变量覆盖值仅在运行时生效。首次配置时，可运行 `reviewbot --config ./reviewbot.yaml config set ai.api_key "<你的 API 密钥>"`，文件不存在时会自动创建。

若需要自定义 Prompt，可在配置文件中设置 `prompt.folder`（或通过环境变量 `REVIEWBOT_PROMPT_FOLDER`），该目录中的模板会覆盖内置模板（文件名保持一致）。当前可覆盖的模板文件包括：
- `code_review_file_diff.tmpl`
- `conventional_commit.tmpl`
- `summarize_file_diff.tmpl`
- `summarize_title.tmpl`
- `translation.tmpl`

各模板使用 Go `text/template` 语法并依赖既定的占位符（如 `{{ .file_diffs }}`、`{{ .summary_points }}`、`{{ .output_language }}` 等）。
可以从 `prompt/template/` 目录复制同名文件到自定义目录后进行修改，例如：
```text
Below is the code patch, please provide feedback:

{{ .file_diffs }}
```
只需保持占位符名称不变，就能在生成提示语时按既有数据填充。
常见占位符说明：
- `{{ .file_diffs }}`：传入的完整 Git diff 或单个文件 diff 文本。
- `{{ .summary_points }}`：模型生成的文件级摘要列表，常用于后续提炼 commit 信息。
- `{{ .output_language }}`：由 `git.lang` / `--output_lang` 换算出的目标语言名称（例如 `English`、`Simplified Chinese`、`Traditional Chinese`、`Japanese`）。
- `{{ .output_message }}`：待翻译的原始文本内容。

### Anthropic（Claude）

将以下内容保存为 `reviewbot.yaml`，选择账户可用的模型，并在环境变量 `REVIEWBOT_AI_API_KEY` 中设置密钥。请保留 YAML 中的 `api_key` 字段，以便配置加载器读取环境变量的覆盖值。

```yaml
ai:
  provider: anthropic
  api_key: ""
  model: claude-sonnet-4-6
  max_tokens: 2048
```

以下命令分别运行普通审查和流式审查。

```sh
reviewbot --config reviewbot.yaml review
reviewbot --config reviewbot.yaml review --stream
```

默认端点为 `https://api.anthropic.com/v1/messages`。使用兼容 Messages API 的网关时，将 `ai.base_url` 设置为网关基础地址，末尾可带 `/v1`。客户端复用现有的 `proxy` 配置，并使用模型默认的采样参数，以兼容不同 Claude 模型。[Anthropic Messages API 文档](https://platform.claude.com/docs/en/build-with-claude/working-with-messages)

### DeepSeek

使用 `provider: deepseek` 时，若未设置 `ai.base_url` 或 `ai.model`，请求默认发往 `https://api.deepseek.com` 并使用 `deepseek-chat` 模型。内置默认模型 `gpt-3.5-turbo` 视为未设置。

### 使用订阅代替 API 密钥

`ai.auth` 决定以何种方式访问 provider：`api_key`（使用 `ai.api_key`）或 `subscription`（订阅）。留空时使用该 provider 的默认方式，现有的 API 密钥配置无需任何修改。也可用 `--ai-auth` 或 `REVIEWBOT_AI_AUTH` 临时指定。

| Provider | 默认方式 | 支持的方式 |
|---|---|---|
| `openai` | `api_key` | `api_key`、`subscription`（ChatGPT 套餐） |
| `deepseek`、`gemini`、`anthropic` | `api_key` | `api_key` |
| `cursor` | `subscription` | `subscription`（cursor-agent 登录）、`api_key`（Cursor API 密钥） |

使用订阅时，`temperature`、`top_p`、`max_tokens` 及各项 penalty 设置不生效。

#### ChatGPT 套餐（`openai`）

ReviewBot 使用 OpenAI 官方的 [Sign in with ChatGPT](https://developers.openai.com/siwc/token-sharing-open-source) 套餐额度，适用于 ChatGPT Plus 和 Pro。

```sh
reviewbot auth login openai        # 在浏览器中 Continue with ChatGPT
reviewbot config set ai.provider openai
reviewbot config set ai.auth subscription
reviewbot review                   # Using ChatGPT plan · <模型> · Manage usage: …
reviewbot auth status openai       # 当前账号、令牌有效期，以及套餐可用的模型
reviewbot auth logout openai       # 吊销登录
```

- 登录会打开浏览器，并在 `http://127.0.0.1:1455/auth/callback` 接收回调（1455 被占用时改用其他空闲端口）。在远程机器上，先转发端口（`ssh -L 1455:127.0.0.1:1455 <主机>`），在远程运行 `reviewbot auth login openai --port 1455`，再在本地浏览器打开输出的链接。
- 令牌保存在配置目录下的 `auth/chatgpt.json`，仅当前用户可读，并会自动续期；只有连续 30 天未使用或登录被吊销后才需要重新登录。
- 未设置 `ai.model`（或仍为内置默认值 `gpt-3.5-turbo`）时，使用套餐列出的第一个模型；`auth status openai` 可查看其余模型。
- 套餐请求始终发往 `https://api.openai.com/v1`，会忽略 `ai.base_url`，确保登录凭证不会发往其他服务器；`proxy` 代理配置仍然生效（但不会发送自定义 `proxy.headers`）。
- 达到套餐额度时，ReviewBot 会提示 "Usage limit reached"，可在 https://chatgpt.com/settings/usage 查看用量。Plus 套餐的 5 小时额度由所有应用共享。

#### Cursor（`cursor`）

ReviewBot 通过 Cursor 官方命令行 `cursor-agent` 的只读 ask 模式调用。安装后登录一次即可：

```sh
reviewbot auth login cursor        # 运行 cursor-agent login
reviewbot config set ai.provider cursor
reviewbot review
reviewbot auth status cursor       # cursor-agent status，以及账号可用的模型
```

- `cursor-agent` 不在 `PATH` 中时，设置 `ai.cli_path`。`ai.model` 留空使用账号默认模型，或从 `auth status cursor` 中选择（生成 commit message 适合 `composer-2.5` 这类快速模型）。
- 设置 `ai.auth: api_key` 时，`ai.api_key` 填 Cursor API 密钥，会以 `CURSOR_API_KEY` 环境变量传给命令行。
- 命令行在 ReviewBot 缓存目录下的空工作目录中运行，不会读取你的仓库；diff 作为提示词发送。
- Cursor 会把账号上设置的用户规则应用到每次请求；`cursor-agent` 还会在 `~/.cursor/projects/` 下保存每次请求的本地记录（包括 diff）。
- 每次请求耗时数秒或更长，取决于模型。`auth logout cursor` 不会退出 Cursor 命令行的登录，如需退出请运行 `cursor-agent logout`。

### 网络代理与超时

未配置 `proxy.proxy_url` 和 `proxy.socks_url` 时，ReviewBot 会默认读取标准代理环境变量（`HTTP_PROXY`、`HTTPS_PROXY`、`NO_PROXY` 及对应小写形式；其中 `NO_PROXY` 仅在该环境变量代理模式下生效，用于让匹配目标直连）。显式配置 `proxy.proxy_url` 时优先使用该 HTTP 代理；显式配置 `proxy.socks_url` 时走 SOCKS5 代理并忽略 `HTTP_PROXY` / `HTTPS_PROXY`。若同时配置了 `proxy.proxy_url` 与 `proxy.socks_url`，则优先使用 `proxy.proxy_url`。

`proxy.timeout`（默认 30 秒）限制的是建立连接，以及接收响应时每两次收到数据之间的间隔，而不是整个请求的时长，因此较长的流式审查不会被中途切断。非流式请求最长会等待 10 分钟（若 `proxy.timeout` 更长则以其为准）让模型生成完毕。

### 查看版本
展示语义化版本：
```sh
reviewbot --version
```
展示详细版本信息：
```sh
reviewbot --version=raw
```

### 初始化配置
```sh
reviewbot init
```
![reviewbot_init](./images/reviewbot_init.gif)

### 生成 git commit message
```sh
git add .
reviewbot commit
```
![commit](./images/commit.gif)

```sh
git add .
reviewbot commit --preview
```
![commit_preview](./images/commit_preview.gif)

### 进行 code review
```sh
git add .
reviewbot review
```
![review](./images/review_spinner.gif)

### 列出可选配置
```sh
reviewbot config list
```
可选配置展示：
![review_config_list](./images/review_config_list.gif)

### 更新配置
```sh
reviewbot config set ai.api_key xxxxxx
```
更新成功示例：
![config_set](./images/config_set.png)
![review_config_set](./images/review_config_set.gif)

### 启用流式输出（review 命令支持）
```sh
reviewbot review --stream
```
![review_stream](./images/review_stream.gif)

### 指定输出语言（review、commit 命令支持）
```sh
reviewbot review --output_lang=zh-cn
reviewbot commit --output_lang=zh-cn
```

`commit` 只翻译标题和摘要，Conventional Commits 前缀（如 `feat(cli):`）不会交给模型翻译，始终保留英文。

![review_translation](./images/review_spinner_translation.gif)

### 从外部来源获取 git diff
指定 `--mode=external`：
- 标准输入（管道、重定向）：
  ```sh
  git add .
  git diff --staged | reviewbot review --mode=external
  ```
  ![review_external_pipe](./images/review_external_pipe.gif)
- 文件：
  ```sh
  git add .
  git diff --staged > git_diff.txt
  reviewbot review --mode=external --diff_file=git_diff.txt
  ```
  ![review_external_file](./images/review_external_file.gif)
- 命令行参数：
  ```sh
  reviewbot review --mode=external your_git_diff_content
  ```
  ![review_external_args](./images/review_external_args.gif)

## 其它
如果网络环境无法直接访问某些大模型的 API，可参考 `config/reviewbot.yaml` 的示例，在对应路径配置自定义 `base_url`。

推荐使用 [openrouter](https://openrouter.ai/)。

## 项目改进计划
查看 [TODO.md](./TODO.md) 了解项目的改进计划和开发路线图。欢迎贡献代码或提出建议！

## 致谢

本项目参考了 [appleboy/CodeGPT](https://github.com/appleboy/CodeGPT) 的设计和实现。CodeGPT 是一个使用 Go 语言编写的命令行工具，利用 ChatGPT AI（如 gpt-4o、gpt-4-turbo、gpt-3.5-turbo 模型）自动生成 Git 提交信息或进行代码审查摘要，并自动安装 git prepare-commit-msg 钩子。

## 许可证
本项目采用 MIT 许可证。详情请查看 [LICENSE](./LICENSE) 文件。

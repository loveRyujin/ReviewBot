package ai

type Provider string

const (
	OpenAI    Provider = "openai"
	Anthropic Provider = "anthropic"
	DeepSeek  Provider = "deepseek"
	Gemini    Provider = "gemini"
	Cursor    Provider = "cursor"
)

func (p Provider) String() string {
	return string(p)
}

package openai

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/fatih/color"
	"github.com/loveRyujin/ReviewBot/ai"
	"github.com/loveRyujin/ReviewBot/proxy"
	"github.com/sashabaranov/go-openai"
)

// PlanAPI is the only base URL ChatGPT plan tokens are sent to. ai.base_url
// is ignored for plan usage so a sign-in never reaches a third party.
const PlanAPI = "https://api.openai.com/v1"

// planUsageURL is where users review and limit their plan usage.
const planUsageURL = "https://chatgpt.com/settings/usage"

const instructions = "You are a helpful assistant."

var _ ai.TextGenerator = (*PlanClient)(nil)

// TokenFunc returns a current access token for ChatGPT plan requests.
type TokenFunc func(ctx context.Context) (string, error)

// PlanConfig configures requests on the user's ChatGPT plan.
type PlanConfig struct {
	// BaseURL is PlanAPI outside tests.
	BaseURL string
	Model   string
	Token   TokenFunc
}

// PlanClient talks to the Responses API with a "Sign in with ChatGPT"
// access token. Plan requests must stream, must not be stored, and take no
// sampling parameters (temperature, top_p, max_output_tokens).
type PlanClient struct {
	baseURL string
	model   string
	token   TokenFunc
	http    *http.Client
}

// New builds a plan client using the shared proxy settings.
func (cfg *PlanConfig) New(proxyCfg *proxy.Config) (*PlanClient, error) {
	httpClient, err := proxyCfg.New()
	if err != nil {
		return nil, err
	}
	base := cfg.BaseURL
	if base == "" {
		base = PlanAPI
	}
	if cfg.Token == nil {
		return nil, errors.New("plan client needs a token source")
	}
	return &PlanClient{baseURL: strings.TrimRight(base, "/"), model: cfg.Model, token: cfg.Token, http: httpClient}, nil
}

// Model is the model requests are sent to.
func (c *PlanClient) Model() string { return c.model }

// ChatCompletion collects the streamed answer.
func (c *PlanClient) ChatCompletion(ctx context.Context, text string) (*ai.Response, error) {
	var out strings.Builder
	usage, err := c.stream(ctx, text, func(chunk string) error {
		out.WriteString(chunk)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &ai.Response{Text: out.String(), TokenUsage: usage}, nil
}

// StreamChatCompletion prints the answer as it arrives, framed the way the
// other providers frame a streamed review.
func (c *PlanClient) StreamChatCompletion(ctx context.Context, text string, handler ai.ChunkHandler) error {
	color.Yellow("================Review Summary====================\n\n")
	usage, err := c.stream(ctx, text, handler)
	if err != nil {
		return err
	}
	color.Yellow("\n==================================================")
	color.Magenta(usage.String())
	return nil
}

type planRequest struct {
	Model        string        `json:"model"`
	Instructions string        `json:"instructions"`
	Input        []planMessage `json:"input"`
	Stream       bool          `json:"stream"`
	Store        bool          `json:"store"`
}

type planMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

func (c *PlanClient) stream(ctx context.Context, text string, handler ai.ChunkHandler) (ai.TokenUsage, error) {
	body, err := json.Marshal(planRequest{
		Model:        c.model,
		Instructions: instructions,
		Input:        []planMessage{{Role: "user", Content: text}},
		Stream:       true,
		Store:        false,
	})
	if err != nil {
		return ai.TokenUsage{}, err
	}
	resp, err := c.do(ctx, http.MethodPost, "/responses", body)
	if err != nil {
		return ai.TokenUsage{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	return readPlanStream(resp.Body, resp.Header.Get("x-request-id"), handler)
}

// do sends an authorized request and turns a refused one into an ai.Error.
func (c *PlanClient) do(ctx context.Context, method, path string, body []byte) (*http.Response, error) {
	tok, err := c.token(ctx)
	if err != nil {
		return nil, err
	}
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, reader)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "text/event-stream")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, &ai.Error{Kind: ai.ErrTransient, Message: "Could not reach the OpenAI API", Err: err}
	}
	if resp.StatusCode/100 != 2 {
		defer func() { _ = resp.Body.Close() }()
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		return nil, planHTTPError(resp.StatusCode, resp.Header.Get("x-request-id"), data)
	}
	return resp, nil
}

// readPlanStream reads Responses API server-sent events. Only
// response.completed means success; a stream that ends without it failed.
func readPlanStream(body io.Reader, requestID string, handler ai.ChunkHandler) (ai.TokenUsage, error) {
	reader := bufio.NewReader(body)
	var data []string
	for {
		line, err := reader.ReadString('\n')
		if err != nil && (!errors.Is(err, io.EOF) || line == "") {
			if errors.Is(err, io.EOF) {
				err = io.ErrUnexpectedEOF
			}
			return ai.TokenUsage{}, &ai.Error{Kind: ai.ErrTransient, Message: "The ChatGPT plan response ended before it completed", RequestID: requestID, Err: err}
		}
		line = strings.TrimRight(line, "\r\n")
		if field, value, ok := strings.Cut(line, ":"); ok && field == "data" {
			data = append(data, strings.TrimPrefix(value, " "))
		}
		if line != "" || len(data) == 0 {
			continue
		}
		payload := strings.Join(data, "\n")
		data = data[:0]
		if payload == "[DONE]" {
			continue
		}
		usage, done, err := planEvent([]byte(payload), requestID, handler)
		if err != nil || done {
			return usage, err
		}
	}
}

type planError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Param   string `json:"param"`
}

type planEventBody struct {
	Type     string     `json:"type"`
	Delta    string     `json:"delta"`
	Code     string     `json:"code"`
	Message  string     `json:"message"`
	Param    string     `json:"param"`
	Error    *planError `json:"error"`
	Response struct {
		Error             *planError `json:"error"`
		IncompleteDetails *struct {
			Reason string `json:"reason"`
		} `json:"incomplete_details"`
		Usage *struct {
			InputTokens        int `json:"input_tokens"`
			OutputTokens       int `json:"output_tokens"`
			TotalTokens        int `json:"total_tokens"`
			InputTokensDetails struct {
				CachedTokens int `json:"cached_tokens"`
			} `json:"input_tokens_details"`
			OutputTokensDetails struct {
				ReasoningTokens int `json:"reasoning_tokens"`
			} `json:"output_tokens_details"`
		} `json:"usage"`
	} `json:"response"`
}

// planEvent handles one event; done is true at the stream's terminal event.
func planEvent(payload []byte, requestID string, handler ai.ChunkHandler) (ai.TokenUsage, bool, error) {
	var ev planEventBody
	if err := json.Unmarshal(payload, &ev); err != nil {
		return ai.TokenUsage{}, true, fmt.Errorf("decode ChatGPT plan stream event: %w", err)
	}
	switch ev.Type {
	case "response.output_text.delta":
		if ev.Delta != "" {
			if err := handler(ev.Delta); err != nil {
				return ai.TokenUsage{}, true, err
			}
		}
	case "response.completed":
		var usage ai.TokenUsage
		if u := ev.Response.Usage; u != nil {
			usage = ai.TokenUsage{
				PromptTokens:     u.InputTokens,
				CompletionTokens: u.OutputTokens,
				TotalTokens:      u.TotalTokens,
			}
			if u.InputTokensDetails.CachedTokens > 0 {
				usage.PromptTokensDetails = &openai.PromptTokensDetails{CachedTokens: u.InputTokensDetails.CachedTokens}
			}
			if u.OutputTokensDetails.ReasoningTokens > 0 {
				usage.CompletionTokensDetails = &openai.CompletionTokensDetails{ReasoningTokens: u.OutputTokensDetails.ReasoningTokens}
			}
		}
		return usage, true, nil
	case "response.failed":
		e := ev.Response.Error
		if e == nil {
			e = &planError{Message: "the response failed"}
		}
		return ai.TokenUsage{}, true, planCodeError(0, requestID, *e)
	case "response.incomplete":
		reason := "unknown reason"
		if d := ev.Response.IncompleteDetails; d != nil && d.Reason != "" {
			reason = d.Reason
		}
		return ai.TokenUsage{}, true, &ai.Error{Kind: ai.ErrFailed, Message: "The ChatGPT plan response is incomplete: " + reason, RequestID: requestID}
	case "error":
		e := planError{Code: ev.Code, Message: ev.Message, Param: ev.Param}
		if ev.Error != nil {
			e = *ev.Error
		}
		return ai.TokenUsage{}, true, planCodeError(0, requestID, e)
	}
	return ai.TokenUsage{}, false, nil
}

// planHTTPError reads a refused request: a structured Responses error, or a
// {"detail": "..."} admission failure whose text is diagnostic only.
func planHTTPError(status int, requestID string, body []byte) error {
	var parsed struct {
		Error  *planError `json:"error"`
		Detail string     `json:"detail"`
	}
	_ = json.Unmarshal(body, &parsed)
	e := planError{Message: parsed.Detail}
	if parsed.Error != nil {
		e = *parsed.Error
	}
	if e.Message == "" && e.Code == "" {
		e.Message = strings.TrimSpace(string(body))
	}
	return planCodeError(status, requestID, e)
}

// planCodeError maps OpenAI's plan-usage error codes (and, without one, the
// HTTP status) to what the user should do.
func planCodeError(status int, requestID string, e planError) error {
	detail := e.Message
	if e.Code != "" {
		detail = strings.TrimSpace(e.Code + ": " + e.Message)
	}
	cause := fmt.Errorf("OpenAI: %s", detail)
	if status != 0 {
		cause = fmt.Errorf("OpenAI HTTP %d: %s", status, detail)
	}
	mk := func(kind ai.ErrorKind, msg, hint string) error {
		return &ai.Error{Kind: kind, Message: msg, Hint: hint, RequestID: requestID, Err: cause}
	}
	switch e.Code {
	case "subscription_sharing_usage_limit_exceeded":
		return mk(ai.ErrQuotaExceeded, "Usage limit reached",
			"Review your plan or this app's limit in ChatGPT settings. Manage usage: "+planUsageURL)
	case "subscription_sharing_user_not_eligible":
		return mk(ai.ErrNotEligible, "This ChatGPT account cannot use its plan in ReviewBot",
			"Use an API key instead: set ai.auth to api_key.")
	case "subscription_sharing_usage_unavailable", "subscription_sharing_user_unavailable":
		return mk(ai.ErrTransient, "ChatGPT plan usage is temporarily unavailable", "Try again later.")
	case "subscription_sharing_unsupported_capability":
		msg := "The ChatGPT plan does not support this request"
		if e.Param != "" {
			msg += " (" + e.Param + ")"
		}
		return mk(ai.ErrInvalidRequest, msg, "Check ai.model: `reviewbot auth status openai` lists the models your plan offers.")
	case "subscription_sharing_invalid_user":
		return mk(ai.ErrAuthRequired, "OpenAI did not accept this ChatGPT sign-in", "Run `reviewbot auth login openai` to sign in again.")
	case "subscription_sharing_route_not_supported", "chatpass_v2_scope_not_authorized", "chatpass_v2_invalid_authorization_context":
		return mk(ai.ErrFailed, "OpenAI refused the ChatGPT plan request ("+e.Code+")", "")
	}
	switch {
	case status == http.StatusUnauthorized:
		return mk(ai.ErrAuthRequired, "OpenAI did not accept this ChatGPT sign-in", "Run `reviewbot auth login openai` to sign in again.")
	case status == http.StatusTooManyRequests:
		return mk(ai.ErrQuotaExceeded, "Usage limit reached", "Manage usage: "+planUsageURL)
	case status == http.StatusForbidden:
		return mk(ai.ErrNotEligible, "OpenAI refused the ChatGPT plan request: "+detail, "")
	case status >= 500:
		return mk(ai.ErrTransient, "The OpenAI API is temporarily unavailable", "Try again later.")
	case status >= 400:
		return mk(ai.ErrInvalidRequest, "OpenAI refused the request: "+detail, "")
	}
	return mk(ai.ErrFailed, "The ChatGPT plan request failed: "+detail, "")
}

// PlanModel is a model the plan offers.
type PlanModel struct {
	Slug        string `json:"slug"`
	DisplayName string `json:"display_name"`
	Visibility  string `json:"visibility"`
}

// Models lists the models to offer, in the server's order: those with
// visibility "list".
func (c *PlanClient) Models(ctx context.Context) ([]PlanModel, error) {
	resp, err := c.do(ctx, http.MethodGet, "/models", nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	var page struct {
		Models []PlanModel `json:"models"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&page); err != nil {
		return nil, fmt.Errorf("decode ChatGPT plan models: %w", err)
	}
	var listed []PlanModel
	for _, m := range page.Models {
		if m.Visibility == "list" && m.Slug != "" {
			listed = append(listed, m)
		}
	}
	return listed, nil
}

// UseDefaultModel switches to the plan's first listed model.
func (c *PlanClient) UseDefaultModel(ctx context.Context) error {
	models, err := c.Models(ctx)
	if err != nil {
		return err
	}
	if len(models) == 0 {
		return &ai.Error{Kind: ai.ErrNotEligible, Message: "The ChatGPT plan offers no models to ReviewBot"}
	}
	c.model = models[0].Slug
	return nil
}

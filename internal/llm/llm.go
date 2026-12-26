// Package llm 封装 OpenAI 兼容的 Chat Completions 调用（直连，不走代理）。
package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"ytstudy/internal/config"
	"ytstudy/internal/util"
)

// Message 是一条对话消息。
type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// Options 是单次调用参数。
type Options struct {
	JSON        bool
	MaxTokens   int
	Temperature float64
}

// Client 是 LLM 客户端。
type Client struct {
	cfg  config.LLMConfig
	http *http.Client
}

// New 创建客户端；显式关闭代理以保持直连（与旧版 Node fetch 行为一致）。
func New(cfg config.LLMConfig) *Client {
	return &Client{
		cfg: cfg,
		http: &http.Client{
			Transport: &http.Transport{Proxy: nil},
		},
	}
}

// ErrNotConfigured 表示未配置 LLM。
var ErrNotConfigured = errors.New("未配置 LLM：设置 LLM_BASE_URL/LLM_API_KEY/LLM_MODEL，或在 ~/.omp/agent/models.yml 配置 open-design")

var (
	reFenceStart = regexp.MustCompile("(?i)^```(?:json)?\\s*")
	reFenceEnd   = regexp.MustCompile("```\\s*$")
)

// ParseLooseJSON 从模型输出中提取 JSON（容忍 markdown 代码块与前后说明文字）。
func ParseLooseJSON(raw string) (json.RawMessage, error) {
	s := strings.TrimSpace(raw)
	s = reFenceStart.ReplaceAllString(s, "")
	s = reFenceEnd.ReplaceAllString(s, "")
	s = strings.TrimSpace(s)
	if json.Valid([]byte(s)) {
		return json.RawMessage(s), nil
	}
	start := strings.Index(s, "{")
	end := strings.LastIndex(s, "}")
	if start >= 0 && end > start {
		sub := s[start : end+1]
		if json.Valid([]byte(sub)) {
			return json.RawMessage(sub), nil
		}
	}
	return nil, fmt.Errorf("LLM 返回的不是有效 JSON: %s", util.TruncRunes(s, 120))
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

type chatRequest struct {
	Model          string          `json:"model"`
	Messages       []Message       `json:"messages"`
	Temperature    float64         `json:"temperature"`
	MaxTokens      int             `json:"max_tokens"`
	ResponseFormat *responseFormat `json:"response_format,omitempty"`
}

type responseFormat struct {
	Type string `json:"type"`
}

type chatResponse struct {
	Choices []struct {
		Message struct {
			Content *string `json:"content"`
		} `json:"message"`
	} `json:"choices"`
}

// Chat 发送对话请求并返回助手消息文本；网络错误与 429/5xx 自动重试 3 次。
func (c *Client) Chat(ctx context.Context, messages []Message, opts Options) (string, error) {
	if c.cfg.BaseURL == "" || c.cfg.APIKey == "" || c.cfg.Model == "" {
		return "", ErrNotConfigured
	}
	maxTokens := opts.MaxTokens
	if maxTokens == 0 {
		maxTokens = 8000
	}
	body := chatRequest{
		Model:       c.cfg.Model,
		Messages:    messages,
		Temperature: opts.Temperature,
		MaxTokens:   maxTokens,
	}
	if opts.JSON {
		body.ResponseFormat = &responseFormat{Type: "json_object"}
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return "", err
	}
	url := strings.TrimRight(c.cfg.BaseURL, "/") + "/chat/completions"

	const maxAttempts = 3
	var lastErr error
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		reqCtx, cancel := context.WithTimeout(ctx, 300*time.Second)
		req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, url, bytes.NewReader(payload))
		if err != nil {
			cancel()
			return "", err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+c.cfg.APIKey)

		var status int
		var text string
		var reqErr error
		func() {
			defer cancel()
			resp, err := c.http.Do(req)
			if err != nil {
				reqErr = err
				return
			}
			defer resp.Body.Close()
			status = resp.StatusCode
			b, err := io.ReadAll(resp.Body)
			if err != nil {
				reqErr = err
				return
			}
			text = string(b)
		}()

		if reqErr != nil {
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			timeoutHit := errors.Is(reqErr, context.DeadlineExceeded)
			if timeoutHit {
				lastErr = fmt.Errorf("LLM 请求超时（%s，300s）", url)
				return "", lastErr
			}
			lastErr = fmt.Errorf("LLM 请求网络失败（%s）: %v", url, reqErr)
			if attempt >= maxAttempts {
				return "", lastErr
			}
			fmt.Printf("[llm] %s；%d/%d 次，重试中\n", lastErr.Error(), attempt, maxAttempts)
			if err := sleepCtx(ctx, time.Duration(attempt)*1500*time.Millisecond); err != nil {
				return "", err
			}
			continue
		}
		if status == 429 || status >= 500 {
			lastErr = fmt.Errorf("LLM 请求失败 %d: %s", status, util.TruncRunes(text, 200))
			if attempt >= maxAttempts {
				return "", lastErr
			}
			fmt.Printf("[llm] %s；%d/%d 次，重试中\n", lastErr.Error(), attempt, maxAttempts)
			if err := sleepCtx(ctx, time.Duration(attempt)*1500*time.Millisecond); err != nil {
				return "", err
			}
			continue
		}
		if status < 200 || status >= 300 {
			return "", fmt.Errorf("LLM 请求失败 %d: %s", status, util.TruncRunes(text, 200))
		}
		var data chatResponse
		if err := json.Unmarshal([]byte(text), &data); err != nil {
			return "", errors.New("LLM 返回无法解析")
		}
		if len(data.Choices) == 0 || data.Choices[0].Message.Content == nil {
			return "", errors.New("LLM 未返回内容")
		}
		content := *data.Choices[0].Message.Content
		if strings.TrimSpace(content) == "" {
			return "", errors.New("LLM 未返回内容")
		}
		return content, nil
	}
	if lastErr == nil {
		lastErr = errors.New("LLM 请求失败")
	}
	return "", lastErr
}

// ChatJSON 要求模型输出 JSON 并解析返回。
func (c *Client) ChatJSON(ctx context.Context, messages []Message, opts Options) (json.RawMessage, error) {
	opts.JSON = true
	content, err := c.Chat(ctx, messages, opts)
	if err != nil {
		return nil, err
	}
	return ParseLooseJSON(content)
}

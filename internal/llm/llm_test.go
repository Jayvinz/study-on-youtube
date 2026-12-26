package llm

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"ytstudy/internal/config"
)

func TestParseLooseJSON(t *testing.T) {
	cases := []struct {
		in   string
		want string
		ok   bool
	}{
		{`{"a":1}`, `{"a":1}`, true},
		{"```json\n{\"a\":[1,2]}\n```", `{"a":[1,2]}`, true},
		{"好的，结果如下：\n{\"a\":\"中\"}\n希望有帮助", `{"a":"中"}`, true},
		{"```\n{\"a\":true}\n```", `{"a":true}`, true},
		{"这不是 JSON", "", false},
		{"", "", false},
	}
	for _, c := range cases {
		got, err := ParseLooseJSON(c.in)
		if c.ok {
			if err != nil {
				t.Errorf("ParseLooseJSON(%q) 期望成功，得到 %v", c.in, err)
				continue
			}
			if string(got) != c.want {
				t.Errorf("ParseLooseJSON(%q) = %s，期望 %s", c.in, got, c.want)
			}
		} else if err == nil {
			t.Errorf("ParseLooseJSON(%q) 期望失败，得到 %s", c.in, got)
		}
	}
}

func newTestServer(t *testing.T, handler http.HandlerFunc) (*Client, *httptest.Server) {
	t.Helper()
	ts := httptest.NewServer(handler)
	t.Cleanup(ts.Close)
	return New(config.LLMConfig{BaseURL: ts.URL + "/v1", APIKey: "test-key", Model: "test-model"}), ts
}

func TestChatSuccess(t *testing.T) {
	var gotReq chatRequest
	var gotAuth, gotPath string
	c, _ := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotPath = r.URL.Path
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &gotReq)
		w.Header().Set("content-type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"ok\":true}"}}]}`))
	})
	out, err := c.ChatJSON(context.Background(), []Message{{Role: "user", Content: "hi"}}, Options{MaxTokens: 123, Temperature: 0.2})
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != `{"ok":true}` {
		t.Fatalf("返回内容不对: %s", out)
	}
	if gotAuth != "Bearer test-key" || gotPath != "/v1/chat/completions" {
		t.Fatalf("请求头/路径不对: %q %q", gotAuth, gotPath)
	}
	if gotReq.Model != "test-model" || gotReq.MaxTokens != 123 || gotReq.ResponseFormat == nil || gotReq.ResponseFormat.Type != "json_object" {
		t.Fatalf("请求体不对: %+v", gotReq)
	}
}

func TestChatRetryOn500(t *testing.T) {
	var calls atomic.Int32
	c, _ := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			w.WriteHeader(500)
			_, _ = w.Write([]byte("server error"))
			return
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"ok"}}]}`))
	})
	start := time.Now()
	out, err := c.Chat(context.Background(), []Message{{Role: "user", Content: "hi"}}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if out != "ok" || calls.Load() != 2 {
		t.Fatalf("应重试一次后成功: out=%q calls=%d", out, calls.Load())
	}
	if time.Since(start) < time.Second {
		t.Fatal("重试前应等待退避时间")
	}
}

func TestChatNoRetryOn4xx(t *testing.T) {
	var calls atomic.Int32
	c, _ := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(400)
		_, _ = w.Write([]byte(`{"error":"bad request"}`))
	})
	_, err := c.Chat(context.Background(), []Message{{Role: "user", Content: "hi"}}, Options{})
	if err == nil || !strings.Contains(err.Error(), "LLM 请求失败 400") {
		t.Fatalf("4xx 应直接报错: %v", err)
	}
	if calls.Load() != 1 {
		t.Fatalf("4xx 不应重试: calls=%d", calls.Load())
	}
}

func TestChatEmptyAndNotConfigured(t *testing.T) {
	c, _ := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"choices":[]}`))
	})
	if _, err := c.Chat(context.Background(), []Message{{Role: "user", Content: "hi"}}, Options{}); err == nil || err.Error() != "LLM 未返回内容" {
		t.Fatalf("空内容应报错: %v", err)
	}
	empty := New(config.LLMConfig{})
	if _, err := empty.Chat(context.Background(), nil, Options{}); err != ErrNotConfigured {
		t.Fatalf("未配置应返回 ErrNotConfigured: %v", err)
	}
}

func TestChatCancelled(t *testing.T) {
	release := make(chan struct{})
	c, _ := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	})
	defer close(release)
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(100 * time.Millisecond)
		cancel()
	}()
	start := time.Now()
	_, err := c.Chat(ctx, []Message{{Role: "user", Content: "hi"}}, Options{})
	if err == nil {
		t.Fatal("取消后应返回错误")
	}
	if time.Since(start) > 3*time.Second {
		t.Fatal("取消应立即生效")
	}
}

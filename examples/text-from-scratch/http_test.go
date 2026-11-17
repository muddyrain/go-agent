package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"mime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/common/ut"
)

func TestTextHTTPValidation(t *testing.T) {
	h := newTextServer()
	for _, tc := range []struct {
		name, contentType, body, want string
		status                        int
	}{
		{"missing_type", "", `{"text":"A"}`, "Content-Type must be application/json\n", 415},
		{"wrong_type", "text/plain", `{"text":"A"}`, "Content-Type must be application/json\n", 415},
		{"malformed_type", "application/json; charset", `{}`, "Content-Type must be application/json\n", 415},
		{"type_before_size", "text/plain", strings.Repeat("x", 4097), "Content-Type must be application/json\n", 415},
		{"too_large", "application/json", strings.Repeat("x", 4097), "request body too large\n", 413},
		{"unicode_body_bytes", "application/json", `{"text":"` + strings.Repeat("中", 1400) + `"}`, "request body too large\n", 413},
		{"empty_body", "application/json", "", "invalid JSON request\n", 400},
		{"malformed_json", "application/json", `{"text":`, "invalid JSON request\n", 400},
		{"wrong_field_type", "application/json", `{"text":1}`, "invalid JSON request\n", 400},
		{"array_body", "application/json", `[]`, "invalid JSON request\n", 400},
		{"two_values", "application/json", `{"text":"A"}{}`, "invalid JSON request\n", 400},
		{"missing_text", "application/json", `{}`, "text must contain at least one non-empty line\n", 400},
		{"empty_text", "application/json", `{"text":""}`, "text must contain at least one non-empty line\n", 400},
		{"blank_text", "application/json", `{"text":" \n\t "}`, "text must contain at least one non-empty line\n", 400},
		{"unicode_blank", "application/json", `{"text":"\u3000\n\u00a0"}`, "text must contain at least one non-empty line\n", 400},
		{"null_field", "application/json", `{"text":null}`, "text must contain at least one non-empty line\n", 400},
		{"null_body", "application/json", `null`, "text must contain at least one non-empty line\n", 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := ut.PerformRequest(h.Engine, "POST", "/text/process", &ut.Body{
				Body: strings.NewReader(tc.body), Len: len(tc.body),
			}, ut.Header{Key: "Content-Type", Value: tc.contentType}).Result()
			if r.StatusCode() != tc.status || string(r.Body()) != tc.want || string(r.Header.Peek("Content-Type")) != "text/plain; charset=utf-8" {
				t.Fatalf("status=%d body=%q type=%q", r.StatusCode(), r.Body(), r.Header.Peek("Content-Type"))
			}
		})
	}
}

func TestTextHTTPResults(t *testing.T) {
	h := newTextServer()
	for _, tc := range []struct {
		name, body, contentType string
		want                    textHTTPResponse
	}{
		{"example", `{"text":"  你好 Go  \n\n\t学习 Go\t\n"}`, "application/json", textHTTPResponse{"你好 Go\n学习 Go", 10, 2}},
		{"internal_spaces", `{"text":" A  B\tC \n D "}`, "application/json; charset=utf-8", textHTTPResponse{"A  B\tC\nD", 7, 2}},
		{"windows", `{"text":" A\r\n\r\n B \r\n"}`, "application/json", textHTTPResponse{"A\nB", 2, 2}},
		{"codepoints", `{"text":" e\u0301 \n 👨‍👩‍👧‍👦 "}`, "application/json", textHTTPResponse{"e\u0301\n👨‍👩‍👧‍👦", 9, 2}},
		{"duplicates", `{"text":" A \n A \n B "}`, "application/json", textHTTPResponse{"A\nA\nB", 3, 3}},
		{"escaping", `{"text":" A\"\\B "}`, "application/json", textHTTPResponse{"A\"\\B", 4, 1}},
		{"boundary", `{"text":"A"}` + strings.Repeat(" ", 4096-len(`{"text":"A"}`)), "application/json", textHTTPResponse{"A", 1, 1}},
		{"unknown_field", `{"text":"A","extra":true}`, "application/json", textHTTPResponse{"A", 1, 1}},
		{"duplicate_field", `{"text":"old","text":"new"}`, "application/json", textHTTPResponse{"new", 3, 1}},
		{"case_insensitive_key", `{"TEXT":"A"}`, "application/json", textHTTPResponse{"A", 1, 1}},
		{"case_insensitive_type", `{"text":"A"}`, "Application/JSON; charset=utf-8", textHTTPResponse{"A", 1, 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := ut.PerformRequest(h.Engine, "POST", "/text/process", &ut.Body{
				Body: strings.NewReader(tc.body), Len: len(tc.body),
			}, ut.Header{Key: "Content-Type", Value: tc.contentType}).Result()
			mediaType, _, err := mime.ParseMediaType(string(r.Header.Peek("Content-Type")))
			if r.StatusCode() != 200 || err != nil || mediaType != "application/json" {
				t.Fatalf("status=%d body=%q mediaType=%q err=%v", r.StatusCode(), r.Body(), mediaType, err)
			}
			// 精确检查三个对外键，避免结构体解码对大小写的宽容掩盖标签错误。
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(r.Body(), &fields); err != nil {
				t.Fatal(err)
			}
			if len(fields) != 3 || fields["cleaned_text"] == nil || fields["characters"] == nil || fields["lines"] == nil {
				t.Fatalf("unexpected response fields=%v", fields)
			}
			var got textHTTPResponse
			if err := json.Unmarshal(r.Body(), &got); err != nil || got != tc.want {
				t.Fatalf("got=%+v want=%+v err=%v", got, tc.want, err)
			}
		})
	}
}

func TestTextHTTPRouting(t *testing.T) {
	h := newTextServer()
	opts := h.GetOptions()
	if opts.Addr != "127.0.0.1:8093" || !opts.HandleMethodNotAllowed || !opts.SenseClientDisconnection {
		t.Fatal("unexpected server options")
	}
	for _, method := range []string{"GET", "HEAD", "PUT"} {
		if r := ut.PerformRequest(h.Engine, method, "/text/process", nil).Result(); r.StatusCode() != 405 {
			t.Fatalf("method=%s status=%d", method, r.StatusCode())
		}
	}
	if r := ut.PerformRequest(h.Engine, "POST", "/missing", nil).Result(); r.StatusCode() != 404 {
		t.Fatalf("unknown route status=%d", r.StatusCode())
	}
}

func TestTextHTTPRequestCancellation(t *testing.T) {
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	expired, release := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer release()
	for _, ctx := range []context.Context{canceled, expired} {
		for _, body := range []string{`{"text":"A"}`, `{"text":" "}`} {
			c := app.NewContext(0)
			c.Request.Header.Set("Content-Type", "application/json")
			c.Request.SetBodyString(body)
			textHandler(ctx, c)
			if c.Response.StatusCode() != 503 || string(c.Response.Body()) != "text processing interrupted\n" {
				t.Fatalf("status=%d body=%q", c.Response.StatusCode(), c.Response.Body())
			}
		}
	}
	// 在核心开始处理第二行时取消，确保错误后不会继续写200或部分结果。
	base, finish := context.WithCancel(context.Background())
	defer finish()
	ctx := &textCheckpointContext{Context: base, cancel: finish, cancelAt: 3}
	c := app.NewContext(0)
	c.Request.Header.Set("Content-Type", "application/json")
	c.Request.SetBodyString(`{"text":"A\nB"}`)
	textHandler(ctx, c)
	if ctx.checks != 3 || c.Response.StatusCode() != 503 || string(c.Response.Body()) != "text processing interrupted\n" {
		t.Fatalf("checks=%d status=%d body=%q", ctx.checks, c.Response.StatusCode(), c.Response.Body())
	}
}

// 仅测试分支注入：真实Context.Err只会返回取消/期限；此替身触发未知内部错误，
// 不给正式Handler增加可变函数、接口或全局测试开关。
type textHTTPFailureContext struct {
	context.Context
	err error
}

func (c textHTTPFailureContext) Err() error { return c.err }

func TestTextHTTPInternalErrorBoundary(t *testing.T) {
	var logs bytes.Buffer
	old := log.Writer()
	log.SetOutput(&logs)
	defer log.SetOutput(old)
	for _, inner := range []error{
		errors.New("private diagnostic"),
		errors.New(errEmptyText.Error()),
	} {
		logs.Reset()
		ctx := textHTTPFailureContext{Context: context.Background(), err: fmt.Errorf("test source: %w", inner)}
		c := app.NewContext(0)
		c.Request.Header.Set("Content-Type", "application/json")
		c.Request.SetBodyString(`{"text":"A"}`)
		textHandler(ctx, c)
		if c.Response.StatusCode() != 500 || string(c.Response.Body()) != "text processing failed\n" {
			t.Fatalf("status=%d body=%q", c.Response.StatusCode(), c.Response.Body())
		}
		if !strings.Contains(logs.String(), "process text failed: process text: test source: "+inner.Error()) || strings.Contains(string(c.Response.Body()), inner.Error()) {
			t.Fatalf("logs=%q body=%q", logs.String(), c.Response.Body())
		}
	}
}

func TestTextHTTPConcurrentAndSubsequentRequests(t *testing.T) {
	h := newTextServer()
	var wg sync.WaitGroup
	for _, text := range []string{"A", "B", "中文", "Go", "A  B", "Gopher", "", " \n\t "} {
		wg.Add(1)
		go func(text string) {
			defer wg.Done()
			body, err := json.Marshal(map[string]string{"text": text})
			if err != nil {
				t.Error(err)
				return
			}
			r := ut.PerformRequest(h.Engine, "POST", "/text/process", &ut.Body{
				Body: strings.NewReader(string(body)), Len: len(body),
			}, ut.Header{Key: "Content-Type", Value: "application/json"}).Result()
			if strings.TrimSpace(text) == "" {
				if r.StatusCode() != 400 || string(r.Body()) != "text must contain at least one non-empty line\n" {
					t.Errorf("empty status=%d body=%q", r.StatusCode(), r.Body())
				}
				return
			}
			var got textHTTPResponse
			if err := json.Unmarshal(r.Body(), &got); err != nil || r.StatusCode() != 200 || got.CleanedText != text || got.Lines != 1 {
				t.Errorf("input=%q status=%d body=%q err=%v", text, r.StatusCode(), r.Body(), err)
			}
		}(text)
	}
	wg.Wait()
	r := ut.PerformRequest(h.Engine, "POST", "/text/process", &ut.Body{
		Body: strings.NewReader(`{"text":"Next"}`), Len: len(`{"text":"Next"}`),
	}, ut.Header{Key: "Content-Type", Value: "application/json"}).Result()
	if r.StatusCode() != 200 || string(r.Body()) != `{"cleaned_text":"Next","characters":4,"lines":1}` {
		t.Fatalf("subsequent status=%d body=%q", r.StatusCode(), r.Body())
	}
}

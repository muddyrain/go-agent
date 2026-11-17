package main

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

func TestProcessTextRules(t *testing.T) {
	for _, tc := range []struct {
		name  string
		input string
		want  textResult
	}{
		{"example", "  你好 Go  \n\n\t学习 Go\t\n", textResult{"你好 Go\n学习 Go", 10, 2}},
		{"windows", "  A\r\n\r\n B \r\n", textResult{"A\nB", 2, 2}},
		{"internal_spaces", "  A  B\tC  \n D ", textResult{"A  B\tC\nD", 7, 2}},
		{"duplicates", " A \n A \n B ", textResult{"A\nA\nB", 3, 3}},
		{"unicode_space", "\u3000你好\u00a0\n\u3000\n Go\u3000", textResult{"你好\nGo", 4, 2}},
		{"codepoints_not_glyphs", " e\u0301 \n 👨‍👩‍👧‍👦 ", textResult{"e\u0301\n👨‍👩‍👧‍👦", 9, 2}},
		{"blank_lines_before_content", "\n \n A \n\n B \n", textResult{"A\nB", 2, 2}},
		{"lone_carriage_return_not_delimiter", "A\rB", textResult{"A\rB", 3, 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := processText(context.Background(), tc.input)
			if err != nil || got != tc.want {
				t.Fatalf("got=%+v want=%+v err=%v", got, tc.want, err)
			}
			again, err := processText(context.Background(), got.CleanedText)
			if err != nil || again != got {
				t.Fatalf("not idempotent: again=%+v got=%+v err=%v", again, got, err)
			}
		})
	}
}

func TestProcessTextEmptyInput(t *testing.T) {
	for _, input := range []string{"", " \t\n\r\n", "\u3000\n\u00a0"} {
		result, err := processText(context.Background(), input)
		if result != (textResult{}) || !errors.Is(err, errEmptyText) || err == errEmptyText {
			t.Fatalf("result=%+v err=%v", result, err)
		}
		if !strings.HasPrefix(err.Error(), "process text: ") {
			t.Fatalf("missing stage prefix: %v", err)
		}
	}
	if errors.Is(errors.New(errEmptyText.Error()), errEmptyText) {
		t.Fatal("matching text does not mean matching error identity")
	}
}

func TestProcessTextAlreadyCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, input := range []string{"A", ""} {
		result, err := processText(ctx, input)
		if result != (textResult{}) || !errors.Is(err, context.Canceled) || errors.Is(err, errEmptyText) {
			t.Fatalf("result=%+v err=%v", result, err)
		}
	}
}

func TestProcessTextExpiredDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), time.Millisecond)
		defer cancel()
		time.Sleep(2 * time.Millisecond)
		result, err := processText(ctx, " A ")
		if result != (textResult{}) || !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, errEmptyText) {
			t.Fatalf("result=%+v err=%v", result, err)
		}
	})
}

// 测试专用Context：在指定Err检查点取消，不向业务核心加入计时或探针。
// 仅在当前同步调用使用，不并发共享此计数器。
type textCheckpointContext struct {
	context.Context
	cancel   context.CancelFunc
	checks   int
	cancelAt int
}

func (c *textCheckpointContext) Err() error {
	c.checks++
	if c.checks == c.cancelAt {
		c.cancel()
	}
	return c.Context.Err()
}

func TestProcessTextCancellationDuringProcessing(t *testing.T) {
	for _, at := range []int{3, 4} {
		base, cancel := context.WithCancel(context.Background())
		ctx := &textCheckpointContext{Context: base, cancel: cancel, cancelAt: at}
		result, err := processText(ctx, "A\nB")
		cancel()
		if result != (textResult{}) || !errors.Is(err, context.Canceled) || ctx.checks != at {
			t.Fatalf("at=%d result=%+v err=%v checks=%d", at, result, err, ctx.checks)
		}
	}
}

func TestProcessTextIndependentConcurrentCalls(t *testing.T) {
	var wg sync.WaitGroup
	wg.Add(8)
	for i := 0; i < 8; i++ {
		go func(index int) {
			defer wg.Done()
			if index%2 == 0 {
				result, err := processText(context.Background(), " A \n B ")
				if err != nil || result != (textResult{"A\nB", 2, 2}) {
					t.Errorf("independent result=%+v err=%v", result, err)
				}
				return
			}
			result, err := processText(context.Background(), " \n\t ")
			if result != (textResult{}) || !errors.Is(err, errEmptyText) {
				t.Errorf("independent empty result=%+v err=%v", result, err)
			}
		}(i)
	}
	wg.Wait()
	result, err := processText(context.Background(), " C ")
	if err != nil || result != (textResult{"C", 1, 1}) {
		t.Fatalf("subsequent result=%+v err=%v", result, err)
	}
}

func TestTextDemoOutput(t *testing.T) {
	// 不t.Parallel：stdout是进程级状态；本演示同步返回后才恢复。
	original := os.Stdout
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	defer writer.Close()
	os.Stdout = writer
	defer func() { os.Stdout = original }()
	// 直接验证离线演示；main负责进程级flag解析，交给真实入口验证。
	runTextDemo()
	os.Stdout = original
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	want := "整理后文本：\n你好 Go\n学习 Go\n统计：字符数 10，非空行数 2\n空文本：请至少提供一行非空内容\n"
	if string(data) != want {
		t.Fatalf("output=%q", data)
	}
}

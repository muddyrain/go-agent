package main

import (
	"context"
	"errors"
	"io"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/cloudwego/eino/compose"
)

const workflowDemoWant = "Eino：两个流程已构建，节点尚未执行\n" +
	"节点：执行前缀 \"Go\"\n" +
	"Eino：Go流程结果： Go, Gopher\n" +
	"节点：执行前缀 \"Ja\"\n" +
	"Eino：Ja流程结果： Java\n" +
	"节点：执行前缀 \"Go\"\n" +
	"Eino：复用Go流程： Golang\n"

func captureWorkflowOutput(t *testing.T, run func()) string {
	// 不t.Parallel；所有Invoke及夹具内并发调用返回后才恢复stdout。
	t.Helper()
	original := os.Stdout
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	defer writer.Close()
	os.Stdout = writer
	defer func() { os.Stdout = original }()
	run()
	os.Stdout = original
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestWorkflowDemoOutput(t *testing.T) {
	if output := captureWorkflowOutput(t, main); output != workflowDemoWant {
		t.Fatalf("output=%q want=%q", output, workflowDemoWant)
	}
}

func TestPrefixWorkflowBuildDoesNotRunNode(t *testing.T) {
	var runnable compose.Runnable[[]string, string]
	output := captureWorkflowOutput(t, func() {
		var err error
		runnable, err = newPrefixWorkflow(context.Background(), "Go")
		if err != nil {
			t.Fatal(err)
		}
	})
	if runnable == nil || output != "" {
		t.Fatalf("build executed node: %q", output)
	}
	output = captureWorkflowOutput(t, func() {
		answer, err := runnable.Invoke(context.Background(), []string{"Go", "Gopher"})
		if err != nil || answer != "Go, Gopher" {
			t.Fatalf("answer=%q error=%v", answer, err)
		}
	})
	if output != "节点：执行前缀 \"Go\"\n" {
		t.Fatal(output)
	}
}

func TestPrefixWorkflowIndependentConfigurationAndReuse(t *testing.T) {
	ctx := context.Background()
	prefix := "Go"
	goFlow, err := newPrefixWorkflow(ctx, prefix)
	if err != nil {
		t.Fatal(err)
	}
	prefix = "Ja"
	javaFlow, err := newPrefixWorkflow(ctx, prefix)
	if err != nil {
		t.Fatal(err)
	}
	items := []string{"Go", "Java", "Gopher", "go", "Go"}
	before := append([]string(nil), items...)
	output := captureWorkflowOutput(t, func() {
		for _, tc := range []struct {
			flow  compose.Runnable[[]string, string]
			input []string
			want  string
		}{
			{goFlow, items, "Go, Gopher, Go"},
			{javaFlow, items, "Java"},
			{goFlow, []string{"Golang", "Rust"}, "Golang"},
			{goFlow, nil, ""},
			{javaFlow, []string{"go", "Rust"}, ""},
		} {
			answer, err := tc.flow.Invoke(ctx, tc.input)
			if err != nil || answer != tc.want {
				t.Fatalf("answer=%q want=%q err=%v", answer, tc.want, err)
			}
		}
	})
	if !reflect.DeepEqual(items, before) || strings.Count(output, "节点：执行前缀") != 5 {
		t.Fatalf("input=%v output=%q", items, output)
	}
}

func TestPrefixWorkflowEmptyPrefix(t *testing.T) {
	flow, err := newPrefixWorkflow(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	captureWorkflowOutput(t, func() {
		answer, err := flow.Invoke(context.Background(), []string{"a", "", "b"})
		if err != nil || answer != "a, , b" {
			t.Fatalf("answer=%q err=%v", answer, err)
		}
	})
}

func TestPrefixWorkflowCancellationDoesNotReplaceConfiguration(t *testing.T) {
	flow, err := newPrefixWorkflow(context.Background(), "Go")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	output := captureWorkflowOutput(t, func() {
		answer, err := flow.Invoke(ctx, []string{"Go"})
		if answer != "" || !errors.Is(err, context.Canceled) {
			t.Fatalf("answer=%q err=%v", answer, err)
		}
		answer, err = flow.Invoke(context.Background(), []string{"Gopher"})
		if err != nil || answer != "Gopher" {
			t.Fatalf("after canceled call answer=%q err=%v", answer, err)
		}
	})
	if output != "节点：执行前缀 \"Go\"\n" {
		t.Fatal(output)
	}
}

func TestPrefixWorkflowUsesInvocationContext(t *testing.T) {
	buildCtx, cancelBuild := context.WithCancel(context.Background())
	defer cancelBuild()
	flow, err := newPrefixWorkflow(buildCtx, "Go")
	if err != nil {
		t.Fatal(err)
	}
	// 构建ctx已取消，不意味着后续独立调用的ctx也取消；节点用本次Invoke的ctx。
	cancelBuild()
	output := captureWorkflowOutput(t, func() {
		answer, err := flow.Invoke(context.Background(), []string{"Gopher"})
		if err != nil || answer != "Gopher" {
			t.Fatalf("node used build context instead of invocation context: answer=%q err=%v", answer, err)
		}
	})
	if output != "节点：执行前缀 \"Go\"\n" {
		t.Fatal(output)
	}
}

func TestPrefixWorkflowIndependentConcurrentCalls(t *testing.T) {
	flow, err := newPrefixWorkflow(context.Background(), "Go")
	if err != nil {
		t.Fatal(err)
	}
	output := captureWorkflowOutput(t, func() {
		var wg sync.WaitGroup
		wg.Add(8)
		for i := 0; i < 8; i++ {
			go func(index int) {
				defer wg.Done()
				items := []string{"Go", "Rust"}
				want := "Go"
				if index%2 == 1 {
					items = []string{"Gopher", "Java"}
					want = "Gopher"
				}
				answer, err := flow.Invoke(context.Background(), items)
				if err != nil || answer != want {
					t.Errorf("answer=%q want=%q err=%v", answer, want, err)
				}
			}(i)
		}
		wg.Wait()
	})
	if strings.Count(output, "节点：执行前缀 \"Go\"\n") != 8 {
		t.Fatal(output)
	}
}

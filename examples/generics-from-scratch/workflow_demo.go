package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/cloudwego/eino/compose"
)

func newPrefixWorkflow(ctx context.Context, prefix string) (compose.Runnable[[]string, string], error) {
	workflow := compose.NewWorkflow[[]string, string]()

	// 保存本次构造的prefix；创建函数值不执行筛选，Invoke时才调用。
	selectAndJoin := func(ctx context.Context, words []string) (string, error) {
		if err := ctx.Err(); err != nil {
			return "", fmt.Errorf("select words: %w", err)
		}
		fmt.Printf("节点：执行前缀 %q\n", prefix)
		selected := filter(words, func(word string) bool {
			return strings.HasPrefix(word, prefix)
		})
		return strings.Join(selected, ", "), nil
	}

	workflow.AddLambdaNode(
		"select_words",
		compose.InvokableLambda[[]string, string](selectAndJoin),
	).AddInput(compose.START)
	workflow.End().AddInput("select_words")
	runnable, err := workflow.Compile(ctx)
	if err != nil {
		return nil, fmt.Errorf("compile prefix workflow: %w", err)
	}
	return runnable, nil
}

func runWorkflowDemo() {
	ctx := context.Background()
	goFlow, err := newPrefixWorkflow(ctx, "Go")
	if err != nil {
		fmt.Println("Eino：初始化失败：", err)
		return
	}
	javaFlow, err := newPrefixWorkflow(ctx, "Ja")
	if err != nil {
		fmt.Println("Eino：初始化失败：", err)
		return
	}
	fmt.Println("Eino：两个流程已构建，节点尚未执行")

	words := []string{"Go", "Java", "Gopher", "go"}
	answer, err := goFlow.Invoke(ctx, words)
	if err != nil {
		fmt.Println("Eino：执行失败：", err)
		return
	}
	fmt.Println("Eino：Go流程结果：", answer)

	answer, err = javaFlow.Invoke(ctx, words)
	if err != nil {
		fmt.Println("Eino：执行失败：", err)
		return
	}
	fmt.Println("Eino：Ja流程结果：", answer)

	answer, err = goFlow.Invoke(ctx, []string{"Golang", "Rust"})
	if err != nil {
		fmt.Println("Eino：执行失败：", err)
		return
	}
	fmt.Println("Eino：复用Go流程：", answer)
}

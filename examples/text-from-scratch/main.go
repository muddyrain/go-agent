package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
)

func main() {
	serve := flag.Bool("serve", false, "启动文本 HTTP 服务，监听 127.0.0.1:8093")
	flag.Parse()

	if *serve {
		h := newTextServer()
		h.Spin()
		return
	}
	// 不混合两种入口的输出；不启动服务时保留上一节离线演示。
	runTextDemo()
}

func runTextDemo() {
	ctx := context.Background()
	raw := "  你好 Go  \n\n\t学习 Go\t\n"

	result, err := processText(ctx, raw)
	if err != nil {
		fmt.Println("文本处理失败：", err)
		return
	}

	fmt.Println("整理后文本：")
	fmt.Println(result.CleanedText)
	fmt.Printf("统计：字符数 %d，非空行数 %d\n", result.Characters, result.Lines)

	_, err = processText(ctx, " \n\t ")
	if errors.Is(err, errEmptyText) {
		fmt.Println("空文本：请至少提供一行非空内容")
		return
	}
	if err != nil {
		fmt.Println("文本处理失败：", err)
		return
	}
	fmt.Println("空文本：意外通过")
}

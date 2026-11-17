package main

import (
	"context"
	"errors"
	"fmt"
)

func main() {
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

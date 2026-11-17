package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

// 同一错误值供调用方用errors.Is识别空文本，不依赖错误文字。
var errEmptyText = errors.New("text must contain at least one non-empty line")

type textResult struct {
	CleanedText string
	Characters  int
	Lines       int
}

func processText(ctx context.Context, text string) (textResult, error) {
	if err := ctx.Err(); err != nil {
		return textResult{}, fmt.Errorf("process text: %w", err)
	}

	var cleanedLines []string
	characters := 0
	for _, line := range strings.Split(text, "\n") {
		if err := ctx.Err(); err != nil {
			return textResult{}, fmt.Errorf("process text: %w", err)
		}
		line = strings.TrimSpace(line)

		if line == "" {
			continue
		}

		cleanedLines = append(cleanedLines, line)

		// 在每条保留行上计码点，保留行内空白，不把连接用的换行算入。
		characters += utf8.RuneCountInString(line)
	}
	if err := ctx.Err(); err != nil {
		return textResult{}, fmt.Errorf("process text: %w", err)
	}
	if len(cleanedLines) == 0 {
		return textResult{}, fmt.Errorf("process text: %w", errEmptyText)
	}
	return textResult{
		CleanedText: strings.Join(cleanedLines, "\n"),
		Characters:  characters,
		Lines:       len(cleanedLines),
	}, nil
}

package main

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"mime"
	"net/http"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/app/middlewares/server/recovery"
	"github.com/cloudwego/hertz/pkg/app/server"
)

type textHTTPRequest struct {
	Text string `json:"text"`
}

type textHTTPResponse struct {
	CleanedText string `json:"cleaned_text"`
	Characters  int    `json:"characters"`
	Lines       int    `json:"lines"`
}

func textHandler(ctx context.Context, c *app.RequestContext) {
	mediaType, _, err := mime.ParseMediaType(string(c.GetHeader("Content-Type")))
	if err != nil || mediaType != "application/json" {
		c.String(http.StatusUnsupportedMediaType, "Content-Type must be application/json\n")
		return
	}
	body := c.Request.Body()
	// 正文已由Hertz接收；这里检查的是本接口的业务大小，不是读取过程限内存。
	if len(body) > 4*1024 {
		c.String(http.StatusRequestEntityTooLarge, "request body too large\n")
		return
	}

	var req textHTTPRequest
	if err := json.Unmarshal(body, &req); err != nil {
		c.String(http.StatusBadRequest, "invalid JSON request\n")
		return
	}
	// 不在Handler重复整理文本；把原始字段和本次请求ctx交给同一业务核心。
	result, err := processText(ctx, req.Text)
	if err != nil {
		switch {
		case errors.Is(err, errEmptyText):
			c.String(http.StatusBadRequest, "text must contain at least one non-empty line\n")
		case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
			// 本接口将取消/期限导致的未完成映射为503；断开后不保证客户端收到响应。
			c.String(http.StatusServiceUnavailable, "text processing interrupted\n")
		default:
			log.Printf("process text failed: %v", err)
			c.String(http.StatusInternalServerError, "text processing failed\n")
		}
		return
	}
	c.JSON(http.StatusOK, textHTTPResponse{
		CleanedText: result.CleanedText,
		Characters:  result.Characters,
		Lines:       result.Lines,
	})
}

func newTextServer() *server.Hertz {
	h := server.New(
		server.WithHostPorts("127.0.0.1:8093"),
		server.WithHandleMethodNotAllowed(true),
		server.WithSenseClientDisconnection(true),
	)
	h.Use(recovery.Recovery())
	h.POST("/text/process", textHandler)
	return h
}

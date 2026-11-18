package httpapi

import (
	"bytes"
	"context"
	"log"
	"net/http"
	"strconv"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/common/expfmt"
)

// 每个HTTP服务持有自己的指标对象；请求更新和/metrics读取同一Registry。
type requestMetrics struct {
	registry *prometheus.Registry
	requests *prometheus.CounterVec
}

func newRequestMetrics() *requestMetrics {
	registry := prometheus.NewRegistry()
	requests := prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: "agenthub_proposal_requests_total",
			Help: "Number of POST /tech-proposal responses handled by this server.",
		},
		[]string{"status"},
	)
	registry.MustRegister(requests)
	return &requestMetrics{registry: registry, requests: requests}
}

func (m *requestMetrics) middleware(ctx context.Context, c *app.RequestContext) {
	// 放在Recovery外层：下游普通返回或恢复panic后，再读取最终响应状态。
	c.Next(ctx)
	if string(c.Method()) != http.MethodPost || c.FullPath() != "/tech-proposal" {
		return
	}
	// 只统计匹配端点的处理次数；不是模型成功次数，也不保证客户端已收到。
	m.requests.WithLabelValues(strconv.Itoa(c.Response.StatusCode())).Inc()
}

func (m *requestMetrics) handler(_ context.Context, c *app.RequestContext) {
	families, err := m.registry.Gather()
	if err != nil {
		log.Printf("gather request metrics: %v", err)
		c.String(http.StatusInternalServerError, "metrics unavailable\n")
		return
	}

	// 先在内存完成编码，避免发出部分成功正文后才遇到编码错误。
	var body bytes.Buffer
	for _, family := range families {
		if _, err := expfmt.MetricFamilyToText(&body, family); err != nil {
			log.Printf("encode request metrics: %v", err)
			c.String(http.StatusInternalServerError, "metrics unavailable\n")
			return
		}
	}
	format := expfmt.NewFormat(expfmt.TypeTextPlain)
	c.Data(http.StatusOK, string(format), body.Bytes())
}

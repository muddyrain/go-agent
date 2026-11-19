package httpapi

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"agenthub/internal/techproposal"
	"github.com/cloudwego/eino/compose"
	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/app/server"
	"github.com/cloudwego/hertz/pkg/common/ut"
	"github.com/prometheus/client_golang/prometheus"
)

// 本地Workflow替身：测试仍经过正式路由和Handler，不调用模型、工具或数据库。
type productionMetricsWorkflow struct {
	compose.Runnable[techproposal.ProposalRequest, techproposal.ProposalResult]
}

func (productionMetricsWorkflow) Invoke(_ context.Context, in techproposal.ProposalRequest, _ ...compose.Option) (techproposal.ProposalResult, error) {
	switch in.Task {
	case "fail":
		return techproposal.ProposalResult{}, errors.New("test workflow failure")
	case "panic":
		panic("test workflow panic")
	default:
		return techproposal.ProposalResult{Content: "done: " + in.Task}, nil
	}
}

func productionMetricsTestServer() *server.Hertz {
	// nil依赖仅用于不进入聊天/文档业务的测试；不会启动数据库清理任务。
	return NewServer(nil, "", nil, "127.0.0.1:0", nil, productionMetricsWorkflow{})
}

func productionMetricsPost(h *server.Hertz, path, body string) int {
	return ut.PerformRequest(h.Engine, "POST", path, &ut.Body{
		Body: strings.NewReader(body), Len: len(body),
	}, ut.Header{Key: "Content-Type", Value: "application/json"}).Result().StatusCode()
}

func productionMetricsRead(t *testing.T, h *server.Hertz) string {
	t.Helper()
	r := ut.PerformRequest(h.Engine, "GET", "/metrics", nil).Result()
	if r.StatusCode() != 200 || string(r.Header.Peek("Content-Type")) != "text/plain; version=0.0.4; charset=utf-8" {
		t.Fatalf("metrics status=%d type=%q body=%q", r.StatusCode(), r.Header.Peek("Content-Type"), r.Body())
	}
	return string(r.Body())
}

func TestProductionMetricsResultsAndExclusions(t *testing.T) {
	h := productionMetricsTestServer()
	// 新Histogram会暴露零值；这里仅断言Counter尚无标签组。
	if got := productionMetricsRead(t, h); strings.Contains(got, "agenthub_proposal_requests_total{") {
		t.Fatalf("fresh counter has samples=%q", got)
	}
	for _, tc := range []struct {
		body   string
		status int
	}{
		{`{"task":"A"}`, 200}, {`{"task":"B"}`, 200}, {`{}`, 400}, {`{"task":"fail"}`, 502},
	} {
		if got := productionMetricsPost(h, "/tech-proposal", tc.body); got != tc.status {
			t.Fatalf("status=%d want=%d", got, tc.status)
		}
	}
	body := productionMetricsRead(t, h)
	for _, line := range []string{
		"# HELP agenthub_proposal_requests_total Number of POST /tech-proposal responses handled by this server.",
		"# TYPE agenthub_proposal_requests_total counter",
		`agenthub_proposal_requests_total{status="200"} 2`,
		`agenthub_proposal_requests_total{status="400"} 1`,
		`agenthub_proposal_requests_total{status="502"} 1`,
	} {
		if !strings.Contains(body, line+"\n") {
			t.Fatalf("missing=%q body=%q", line, body)
		}
	}
	for _, tc := range []struct{ method, path string }{
		{"GET", "/"}, {"GET", "/tech-proposal"}, {"HEAD", "/tech-proposal"},
		{"PUT", "/tech-proposal"}, {"POST", "/missing"},
	} {
		ut.PerformRequest(h.Engine, tc.method, tc.path, nil)
	}
	productionMetricsPost(h, "/chat", `{}`)
	productionMetricsPost(h, "/documents", `{}`)
	productionMetricsRead(t, h)
	if got := productionMetricsRead(t, h); got != body {
		t.Fatalf("unrelated request changed counts: %q", got)
	}
}

func TestProductionMetricsRecoveryCount(t *testing.T) {
	h := productionMetricsTestServer()
	if got := productionMetricsPost(h, "/tech-proposal", `{"task":"panic"}`); got != 500 {
		t.Fatalf("panic status=%d", got)
	}
	body := productionMetricsRead(t, h)
	if !strings.Contains(body, "agenthub_proposal_requests_total{status=\"500\"} 1\n") {
		t.Fatalf("recovery missing count=%q", body)
	}
	if got := productionMetricsPost(h, "/tech-proposal", `{"task":"Next"}`); got != 200 {
		t.Fatalf("subsequent status=%d", got)
	}
	if got := productionMetricsRead(t, h); !strings.Contains(got, "status=\"500\"} 1\n") || !strings.Contains(got, "status=\"200\"} 1\n") {
		t.Fatalf("subsequent counts=%q", got)
	}
}

func TestProductionMetricsIndependentServers(t *testing.T) {
	a, b := productionMetricsTestServer(), productionMetricsTestServer()
	productionMetricsPost(a, "/tech-proposal", `{"task":"A"}`)
	if got := productionMetricsRead(t, b); strings.Contains(got, "agenthub_proposal_requests_total{") {
		t.Fatalf("shared counter=%q", got)
	}
	if got := productionMetricsRead(t, a); !strings.Contains(got, "status=\"200\"} 1\n") {
		t.Fatalf("a=%q", got)
	}
	productionMetricsPost(b, "/tech-proposal", `{}`)
	if got := productionMetricsRead(t, b); !strings.Contains(got, "status=\"400\"} 1\n") || strings.Contains(got, "status=\"200\"") {
		t.Fatalf("b=%q", got)
	}
}

func TestProductionMetricsConcurrentRequests(t *testing.T) {
	h := productionMetricsTestServer()
	var wg sync.WaitGroup
	for i := 0; i < 24; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if got := productionMetricsPost(h, "/tech-proposal", `{"task":"A"}`); got != 200 {
				t.Errorf("status=%d", got)
			}
		}()
	}
	wg.Wait()
	if got := productionMetricsRead(t, h); !strings.Contains(got, "agenthub_proposal_requests_total{status=\"200\"} 24\n") {
		t.Fatalf("counts=%q", got)
	}
}

// 有意注册错误Collector，只验证Gather失败不输出诊断或部分成功响应。
type productionMetricsBadCollector struct{}

func (productionMetricsBadCollector) Describe(ch chan<- *prometheus.Desc) {
	ch <- prometheus.NewDesc("bad_test_metric", "test failure", nil, nil)
}
func (productionMetricsBadCollector) Collect(ch chan<- prometheus.Metric) {
	ch <- prometheus.NewInvalidMetric(prometheus.NewDesc("bad_test_metric", "test failure", nil, nil), errors.New("private collector diagnostic"))
}

func TestProductionMetricsGatherFailure(t *testing.T) {
	// 不t.Parallel：标准日志输出是进程级设置，验证后恢复。
	var logs bytes.Buffer
	old := log.Writer()
	log.SetOutput(&logs)
	defer log.SetOutput(old)
	m := newRequestMetrics()
	m.requests.WithLabelValues("200").Inc()
	m.registry.MustRegister(productionMetricsBadCollector{})
	c := app.NewContext(0)
	m.handler(context.Background(), c)
	if c.Response.StatusCode() != 500 || string(c.Response.Body()) != "metrics unavailable\n" || string(c.Response.Header.Peek("Content-Type")) != "text/plain; charset=utf-8" {
		t.Fatalf("status=%d body=%q", c.Response.StatusCode(), c.Response.Body())
	}
	if !strings.Contains(logs.String(), "gather request metrics:") || !strings.Contains(logs.String(), "private collector diagnostic") {
		t.Fatalf("missing server diagnostic: %q", logs.String())
	}
}

func TestProductionMetricsRealHTTP(t *testing.T) {
	// 只监听临时本地地址；不操作已运行的应用，不需要真实模型或数据库。
	probe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := probe.Addr().String()
	if err := probe.Close(); err != nil {
		t.Fatal(err)
	}
	h := NewServer(nil, "", nil, addr, nil, productionMetricsWorkflow{})
	finished := make(chan error, 1)
	go func() { finished <- h.Run() }()
	t.Cleanup(func() {
		// netpoll的Close使用零超时；测试正常收尾改用有期限的Shutdown，
		// 并等待Run真正返回，而不是忽略Close的错误。
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := h.Shutdown(shutdownCtx); err != nil {
			t.Errorf("shutdown owned server: %v", err)
		}
		select {
		case err := <-finished:
			if err != nil {
				t.Errorf("owned server returned: %v", err)
			}
		case <-time.After(3 * time.Second):
			t.Error("owned server did not stop")
		}
	})
	client := &http.Client{Timeout: time.Second}
	defer client.CloseIdleConnections()
	deadline := time.Now().Add(5 * time.Second)
	base := "http://" + addr
	ready := false
	for time.Now().Before(deadline) {
		r, e := client.Get(base + "/metrics")
		if e == nil {
			_, readErr := io.Copy(io.Discard, r.Body)
			r.Body.Close()
			if readErr != nil || r.StatusCode != 200 {
				t.Fatalf("initial metrics status=%d err=%v", r.StatusCode, readErr)
			}
			ready = true
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !ready {
		t.Fatal("owned server did not start")
	}
	for _, tc := range []struct {
		body   string
		status int
	}{
		{`{"task":"Live"}`, 200}, {`{}`, 400}, {`{"task":"fail"}`, 502},
	} {
		resp, err := client.Post(base+"/tech-proposal", "application/json", strings.NewReader(tc.body))
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil || resp.StatusCode != tc.status {
			t.Fatalf("status=%d body=%q err=%v", resp.StatusCode, data, err)
		}
	}
	resp, err := client.Get(base + "/metrics")
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil || resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "text/plain; version=0.0.4; charset=utf-8" {
		t.Fatalf("status=%d body=%q err=%v", resp.StatusCode, data, err)
	}
	if got := readProductionDuration(t, h); got.GetSampleCount() != 3 {
		t.Fatalf("real HTTP duration sample count=%d", got.GetSampleCount())
	}
	for _, status := range []string{"200", "400", "502"} {
		if !strings.Contains(string(data), "agenthub_proposal_requests_total{status=\""+status+"\"} 1\n") {
			t.Fatalf("status=%s missing in body=%q", status, data)
		}
	}
}

package httpapi

import (
	"bytes"
	"context"
	"math"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/app/middlewares/server/recovery"
	"github.com/cloudwego/hertz/pkg/app/server"
	"github.com/cloudwego/hertz/pkg/common/ut"
	dto "github.com/prometheus/client_model/go"
	"github.com/prometheus/common/expfmt"
	"github.com/prometheus/common/model"
)

// 从实际HTTP指标文本独立解析，不依赖业务计算期望值。
func readProductionDuration(t *testing.T, h *server.Hertz) *dto.Histogram {
	t.Helper()
	body := productionMetricsRead(t, h)
	parser := expfmt.NewTextParser(model.LegacyValidation)
	families, err := parser.TextToMetricFamilies(bytes.NewBufferString(body))
	if err != nil {
		t.Fatal(err)
	}
	family := families["agenthub_proposal_request_duration_seconds"]
	if family == nil || family.GetType() != dto.MetricType_HISTOGRAM || len(family.Metric) != 1 || family.Metric[0].Histogram == nil || len(family.Metric[0].Label) != 0 {
		t.Fatalf("unexpected duration family=%v", family)
	}
	histogram := family.Metric[0].Histogram
	bounds := []float64{0.001, 0.01, 0.1, 1, 5, 10, 30, math.Inf(1)}
	if len(histogram.Bucket) != len(bounds) || math.IsNaN(histogram.GetSampleSum()) || math.IsInf(histogram.GetSampleSum(), 0) || histogram.GetSampleSum() < 0 {
		t.Fatalf("unexpected histogram=%v", histogram)
	}
	var previous uint64
	for i, bucket := range histogram.Bucket {
		if bucket.GetUpperBound() != bounds[i] || bucket.GetCumulativeCount() < previous || bucket.GetCumulativeCount() > histogram.GetSampleCount() {
			t.Fatalf("unexpected bucket=%v", bucket)
		}
		previous = bucket.GetCumulativeCount()
	}
	if previous != histogram.GetSampleCount() {
		t.Fatalf("+Inf and sample count disagree: %v", histogram)
	}
	return histogram
}

func TestProductionDurationBucketsAndIndependentInstances(t *testing.T) {
	m := newRequestMetrics()
	h := server.New()
	h.GET("/metrics", m.handler)
	initial := readProductionDuration(t, h)
	if initial.GetSampleCount() != 0 || initial.GetSampleSum() != 0 {
		t.Fatalf("initial histogram=%v", initial)
	}
	// 秒单位精确边界、较长样本和大于最大有限桶的样本。
	samples := []float64{0.0005, 0.01, 0.2, 2, 6, 20, 35}
	var sum float64
	for _, sample := range samples {
		m.duration.Observe(sample)
		sum += sample
	}
	got := readProductionDuration(t, h)
	wantCounts := []uint64{1, 2, 2, 3, 4, 5, 6, 7}
	if got.GetSampleCount() != 7 || math.Abs(got.GetSampleSum()-sum) > 1e-10 {
		t.Fatalf("histogram=%v want sum=%v", got, sum)
	}
	for i, bucket := range got.Bucket {
		if bucket.GetCumulativeCount() != wantCounts[i] {
			t.Fatalf("bucket=%v want=%d", bucket, wantCounts[i])
		}
	}
	if next := readProductionDuration(t, h); next.GetSampleCount() != got.GetSampleCount() || next.GetSampleSum() != got.GetSampleSum() {
		t.Fatal("scraping changed observations")
	}
	other := productionMetricsTestServer()
	if got := readProductionDuration(t, other); got.GetSampleCount() != 0 || got.GetSampleSum() != 0 {
		t.Fatalf("new server shares samples=%v", got)
	}
}

func TestProductionDurationScopeRecoveryAndConcurrency(t *testing.T) {
	h := productionMetricsTestServer()
	for _, tc := range []struct {
		body   string
		status int
	}{
		{`{"task":"A"}`, 200}, {`{}`, 400}, {`{"task":"fail"}`, 502}, {`{"task":"panic"}`, 500},
	} {
		if got := productionMetricsPost(h, "/tech-proposal?ignored=yes", tc.body); got != tc.status {
			t.Fatalf("status=%d want=%d", got, tc.status)
		}
	}
	got := readProductionDuration(t, h)
	if got.GetSampleCount() != 4 {
		t.Fatalf("all outcomes not observed=%v", got)
	}
	for _, pair := range []struct{ method, path string }{
		{"GET", "/metrics"}, {"GET", "/"}, {"GET", "/tech-proposal"}, {"POST", "/missing"},
	} {
		ut.PerformRequest(h.Engine, pair.method, pair.path, nil)
	}
	productionMetricsPost(h, "/chat", `{}`)
	productionMetricsPost(h, "/documents", `{}`)
	if next := readProductionDuration(t, h); next.GetSampleCount() != 4 || next.GetSampleSum() != got.GetSampleSum() {
		t.Fatalf("excluded requests observed=%v", next)
	}
	var wg sync.WaitGroup
	wg.Add(24)
	for i := 0; i < 24; i++ {
		go func() {
			defer wg.Done()
			if status := productionMetricsPost(h, "/tech-proposal", `{"task":"A"}`); status != 200 {
				t.Errorf("status=%d", status)
			}
		}()
	}
	wg.Wait()
	if got := readProductionDuration(t, h); got.GetSampleCount() != 28 {
		t.Fatalf("concurrent observations=%v", got)
	}
	body := productionMetricsRead(t, h)
	if !strings.Contains(body, "agenthub_proposal_requests_total{status=\"200\"} 25\n") {
		t.Fatalf("counter changed=%q", body)
	}
}

func TestProductionDurationMeasuresDownstreamInSeconds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newRequestMetrics()
		h := server.New()
		h.Use(m.middleware, recovery.Recovery())
		h.GET("/metrics", m.handler)
		h.POST("/tech-proposal", func(_ context.Context, c *app.RequestContext) {
			// 仅测试下游耗时，不在正式业务中加入Sleep。
			time.Sleep(20 * time.Millisecond)
			c.String(200, "ok")
		})
		ut.PerformRequest(h.Engine, "POST", "/tech-proposal", nil)
		got := readProductionDuration(t, h)
		if got.GetSampleCount() != 1 || got.GetSampleSum() != 0.02 {
			t.Fatalf("downstream elapsed must be 0.02 seconds: %v", got)
		}
		for i, bucket := range got.Bucket {
			want := uint64(1)
			if i < 2 {
				want = 0
			}
			if bucket.GetCumulativeCount() != want {
				t.Fatalf("bucket=%v want=%d", bucket, want)
			}
		}
	})
}

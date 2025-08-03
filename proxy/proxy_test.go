package proxy_test

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/signal"
	"syscall"
	"testing"
	"time"

	"github.com/gogo/protobuf/proto"
	"github.com/golang/snappy"
	"github.com/ory/dockertest/v3"
	"github.com/ory/dockertest/v3/docker"
	"github.com/prometheus/prometheus/prompb"

	"github.com/juliusmh/promql-alias/proxy"
	"github.com/juliusmh/promql-alias/proxy/middleware"
)

func TestProxyServe(t *testing.T) {
	addr := os.Getenv("PROXY_ADDR")
	if addr == "" {
		t.Skip("PROXY_ADDR flag is required")
	}

	prometheusAddr, err := url.Parse(setupPrometheus(t))
	if err != nil {
		t.Fatal(err)
	}
	utf8Alias := middleware.Alias(middleware.UTF8Compat())
	p, err := proxy.NewProxy(prometheusAddr, utf8Alias)
	if err != nil {
		t.Fatal(err)
	}

	now := time.Now()
	{
		rec := httptest.NewRecorder()
		p.ServeHTTP(rec, writeTimeSeriesRequest(t, prompb.TimeSeries{
			Labels: []prompb.Label{
				{Name: "__name__", Value: "test.metric"},
				{Name: "job", Value: "test"},
			},
			Samples: []prompb.Sample{
				{Value: 500, Timestamp: now.Add(-5 * time.Minute).UnixMilli()},
				{Value: 400, Timestamp: now.Add(-4 * time.Minute).UnixMilli()},
				{Value: 300, Timestamp: now.Add(-3 * time.Minute).UnixMilli()},
				{Value: 200, Timestamp: now.Add(-2 * time.Minute).UnixMilli()},
				{Value: 100, Timestamp: now.Add(-1 * time.Minute).UnixMilli()},
			},
		}))
	}

	srv := http.Server{
		Addr:    addr,
		Handler: p,
	}
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()
	go func() {
		<-ctx.Done()
		_ = srv.Shutdown(ctx)
	}()
	_ = srv.ListenAndServe()
}

func TestProxy(t *testing.T) {
	prometheusAddr, err := url.Parse(setupPrometheus(t))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()

	utf8Alias := middleware.Alias(middleware.UTF8Compat())
	p, err := proxy.NewProxy(prometheusAddr, utf8Alias)
	if err != nil {
		t.Fatal(err)
	}
	{
		rec := httptest.NewRecorder()
		p.ServeHTTP(rec, writeTimeSeriesRequest(t, prompb.TimeSeries{
			Labels: []prompb.Label{
				{Name: "__name__", Value: "test.metric"},
				{Name: "job", Value: "test"},
			},
			Samples: []prompb.Sample{
				{Value: 500, Timestamp: now.Add(-5 * time.Minute).UnixMilli()},
				{Value: 400, Timestamp: now.Add(-4 * time.Minute).UnixMilli()},
				{Value: 300, Timestamp: now.Add(-3 * time.Minute).UnixMilli()},
				{Value: 200, Timestamp: now.Add(-2 * time.Minute).UnixMilli()},
				{Value: 100, Timestamp: now.Add(-1 * time.Minute).UnixMilli()},
			},
		}))
	}
	{
		query := `/api/v1/query?query={"test.metric"}`
		rec := httptest.NewRecorder()
		p.ServeHTTP(rec, httptest.NewRequest("GET", query, nil))
		fmt.Println("Proxied:", rec.Body.String())
	}
	{
		query := fmt.Sprintf(
			`/api/v1/query_range?query={"test.metric"}&start=%d&end=%d&step=60`,
			now.Add(-10*time.Minute).Unix(),
			now.Unix(),
		)
		rec := httptest.NewRecorder()
		p.ServeHTTP(rec, httptest.NewRequest("GET", query, nil))
		fmt.Println("Proxied:", rec.Body.String())
	}
}

func writeTimeSeriesRequest(t testing.TB, ts prompb.TimeSeries) *http.Request {
	wr := &prompb.WriteRequest{Timeseries: []prompb.TimeSeries{ts}}
	data, err := proto.Marshal(wr)
	if err != nil {
		t.Fatalf("marshal error: %v", err)
	}
	compressed := snappy.Encode(nil, data)
	req, err := http.NewRequest("POST", "/api/v1/write", bytes.NewReader(compressed))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-protobuf")
	return req
}

func setupPrometheus(t testing.TB) string {
	pool, err := dockertest.NewPool("")
	if err != nil {
		t.Fatalf("Could not connect to docker: %s", err)
	}
	if err := pool.Client.Ping(); err != nil {
		t.Fatalf("Could not connect to docker: %s", err)
	}
	tmpFile, err := os.CreateTemp("", "prometheus-*.yml")
	if err != nil {
		t.Fatalf("failed to create temp config: %v", err)
	}
	t.Cleanup(func() {
		_ = os.Remove(tmpFile.Name())
	})
	if _, err := tmpFile.Write([]byte("")); err != nil {
		t.Fatalf("failed to write temp config: %v", err)
	}
	tmpFile.Close()

	resource, err := pool.RunWithOptions(&dockertest.RunOptions{
		Repository: "prom/prometheus",
		Tag:        "v2.54.1", // pick latest stable
		ExposedPorts: []string{
			"9090/tcp",
		},
		Mounts: []string{
			fmt.Sprintf("%s:/etc/prometheus/prometheus.yml", tmpFile.Name()),
		},
		Cmd: []string{
			"--config.file=/etc/prometheus/prometheus.yml",
			"--storage.tsdb.path=/prometheus",
			"--web.enable-remote-write-receiver",
		},
	}, func(config *docker.HostConfig) {
		config.AutoRemove = true
		config.RestartPolicy = docker.RestartPolicy{Name: "no"}
	})
	if err != nil {
		t.Fatalf("Could not start Prometheus: %s", err)
	}
	t.Cleanup(func() {
		if err := pool.Purge(resource); err != nil {
			t.Fatalf("Could not purge resource: %s", err)
		}
	})
	prometheusURL := "http://" + resource.GetHostPort("9090/tcp")

	// Wait until Prometheus is ready
	if err := pool.Retry(func() error {
		resp, err := http.Get(prometheusURL + "/-/ready")
		if err != nil {
			return err
		}
		if resp.StatusCode != 200 {
			return fmt.Errorf("prometheus not ready: %d", resp.StatusCode)
		}
		return nil
	}); err != nil {
		t.Fatalf("Could not connect to Prometheus: %s", err)
	}

	t.Logf("prometheus listening on: %s", prometheusURL)
	return prometheusURL
}

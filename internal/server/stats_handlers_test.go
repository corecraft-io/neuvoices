package server

import (
	"net/http"
	"testing"

	pb "github.com/corecraft-io/neuvoices/gen/go/neuvoices/v1"
)

func TestStatsAndVisitEndpoints(t *testing.T) {
	env := newTestEnv(t)

	readStats := func() int64 {
		t.Helper()
		status, _, raw := env.doHeader(http.MethodGet, "/api/v1/stats", nil, "", "")
		if status != 200 {
			t.Fatalf("GET /stats status=%d body=%s", status, raw)
		}
		var resp pb.SiteStatsResponse
		if err := pbUnmarshal.Unmarshal(raw, &resp); err != nil {
			t.Fatalf("decode stats response: %v (%s)", err, raw)
		}
		return resp.PageViews
	}

	if got := readStats(); got != 0 {
		t.Fatalf("initial page views=%d, want 0", got)
	}

	for want := int64(1); want <= 2; want++ {
		status, _, raw := env.doHeader(http.MethodPost, "/api/v1/stats/visit", nil, "", "")
		if status != 200 {
			t.Fatalf("POST /stats/visit status=%d body=%s", status, raw)
		}
		var resp pb.SiteStatsResponse
		if err := pbUnmarshal.Unmarshal(raw, &resp); err != nil {
			t.Fatalf("decode visit response: %v (%s)", err, raw)
		}
		if resp.PageViews != want {
			t.Fatalf("visit response=%d, want %d", resp.PageViews, want)
		}
	}
	if got := readStats(); got != 2 {
		t.Fatalf("page views after visits=%d, want 2", got)
	}
}

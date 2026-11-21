package proxy

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"example.com/kibana-victorialogs-adapter/internal/tenant"
)

func TestMSearchResolvesEachHeader(t *testing.T) {
	a := tenant.Tenant{AccountID: 1}
	b := tenant.Tenant{AccountID: 2}
	vl := &tenantVL{}
	p, _ := newTestProxy(t)
	p.vl = vl
	p.tenants = tenant.NewResolver([]tenant.Rule{
		{Pattern: "a", Tenant: a}, {Pattern: "b", Tenant: b},
	})
	for _, index := range []string{"a", "b"} {
		rec := httptest.NewRecorder()
		p.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/"+index, strings.NewReader("{}")))
		if rec.Code != http.StatusOK {
			t.Fatalf("declare index %s: %s", index, rec.Body.String())
		}
	}
	var body strings.Builder
	for _, header := range []string{`{}`, `{"index":["b"]}`, `{"index":"unmapped"}`, `{"index":"a,b"}`, `{}`} {
		body.WriteString(header + "\n" + `{"track_total_hits":false}` + "\n")
	}
	req := httptest.NewRequest(http.MethodPost, "/a/_msearch", strings.NewReader(body.String()))
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, req)
	var result struct {
		Responses []struct{ Status int } `json:"responses"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil || rec.Code != http.StatusOK || len(result.Responses) != 5 {
		t.Fatalf("unexpected response %d: %s", rec.Code, rec.Body.String())
	}
	for i, want := range []int{0, 0, 0, http.StatusBadRequest, 0} {
		if got := result.Responses[i].Status; got != want {
			t.Errorf("item %d status = %d, want %d", i, got, want)
		}
	}
	if !slices.Equal(vl.tenants, []tenant.Tenant{a, b, {}, a}) || !slices.Equal(vl.present, []bool{true, true, false, true}) {
		t.Fatalf("tenant calls = %v, explicit = %v", vl.tenants, vl.present)
	}
}

func TestMSearchMissingRoutedIndex(t *testing.T) {
	p, _ := newTestProxy(t)
	vl := &msearchExistenceVL{t: t}
	p.vl = vl
	p.tenants = tenant.NewResolver([]tenant.Rule{
		{Pattern: "populated", Tenant: tenant.Tenant{AccountID: 1}},
		{Pattern: "absent", Tenant: tenant.Tenant{AccountID: 2}},
		{Pattern: "declared", Tenant: tenant.Tenant{AccountID: 3}},
		{Pattern: "unavailable", Tenant: tenant.Tenant{AccountID: 4}},
		{Pattern: "prefix-*", Tenant: tenant.Tenant{AccountID: 5}},
	})
	declared := httptest.NewRecorder()
	p.ServeHTTP(declared, httptest.NewRequest(http.MethodPut, "/declared", strings.NewReader("{}")))
	if declared.Code != http.StatusOK {
		t.Fatalf("declare empty index: %s", declared.Body.String())
	}
	var body strings.Builder
	for _, header := range []string{
		`{"index":"populated"}`, `{"index":"absent"}`, `{"index":"declared"}`,
		`{"index":"absent","ignore_unavailable":true}`, `{"index":"unavailable"}`,
		`{"index":"prefix-*"}`, `{"index":"unmapped"}`, `{}`,
	} {
		body.WriteString(header + "\n" + `{"query":{"match_none":{}}}` + "\n")
	}
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/_msearch", strings.NewReader(body.String())))
	var result struct {
		Responses []struct {
			Status int
			Error  struct {
				RootCause []struct{ Type, Reason, Index string } `json:"root_cause"`
			}
		}
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil || rec.Code != http.StatusOK || len(result.Responses) != 8 {
		t.Fatalf("unexpected response %d: %s", rec.Code, rec.Body.String())
	}
	for i, want := range []int{0, http.StatusNotFound, 0, 0, http.StatusBadGateway, 0, 0, 0} {
		if got := result.Responses[i].Status; got != want {
			t.Errorf("item %d status = %d, want %d", i, got, want)
		}
	}
	cause := result.Responses[1].Error.RootCause
	if len(cause) != 1 || cause[0].Type != "index_not_found_exception" || cause[0].Index != "absent" || cause[0].Reason != "no such index [absent]" {
		t.Errorf("unexpected root cause: %+v", cause)
	}
	if !slices.Equal(vl.probes, []int{1, 2, 4}) {
		t.Errorf("probed tenants = %v, want [1 2 4]", vl.probes)
	}
}

type msearchExistenceVL struct {
	t      *testing.T
	probes []int
}

func (v *msearchExistenceVL) Query(ctx context.Context, logsQL string, start, end time.Time, limit int) (io.ReadCloser, error) {
	if logsQL != "* | fields _time" || !start.IsZero() || !end.IsZero() || limit != 1 {
		v.t.Fatalf("unexpected existence query: %q, %v, %v, %d", logsQL, start, end, limit)
	}
	selected, _ := tenant.FromContext(ctx)
	v.probes = append(v.probes, selected.AccountID)
	switch selected.AccountID {
	case 1:
		return io.NopCloser(strings.NewReader("{\"_time\":\"2026-01-01T00:00:00Z\"}\n")), nil
	case 4:
		return nil, errors.New("VictoriaLogs unavailable")
	default:
		return io.NopCloser(strings.NewReader("")), nil
	}
}

package health

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

type testReadyBody struct {
	Status string `json:"status"`
	Checks []struct {
		Name   string `json:"name"`
		Status string `json:"status"`
		Detail string `json:"detail"`
	} `json:"checks"`
}

func decodeReadyBody(t *testing.T, rr *httptest.ResponseRecorder) testReadyBody {
	t.Helper()
	var body testReadyBody
	if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
		t.Fatalf("failed to decode ready body: %v", err)
	}
	return body
}

func TestReadyHandler_NoServices(t *testing.T) {
	h := ReadyHandler(func() []string { return nil }, nil, time.Second)
	req := httptest.NewRequest(http.MethodGet, "/ready", nil)
	rr := httptest.NewRecorder()
	h(rr, req)
	if rr.Code != http.StatusServiceUnavailable {
		t.Errorf("no services: code = %d, want 503", rr.Code)
	}
	body := decodeReadyBody(t, rr)
	if body.Status != "fail" {
		t.Errorf("status = %q", body.Status)
	}
	if len(body.Checks) == 0 || body.Checks[0].Detail != "no services discovered" {
		t.Errorf("checks = %+v", body.Checks)
	}
}

func TestReadyHandler_EmptyServiceList(t *testing.T) {
	h := ReadyHandler(func() []string { return []string{} }, nil, time.Second)
	req := httptest.NewRequest(http.MethodGet, "/ready", nil)
	rr := httptest.NewRecorder()
	h(rr, req)
	if rr.Code != http.StatusServiceUnavailable {
		t.Errorf("empty services: code = %d, want 503", rr.Code)
	}
}

func TestReadyHandler_ServicesNoBackends(t *testing.T) {
	h := ReadyHandler(func() []string { return []string{"user.v1.UserService"} }, nil, time.Second)
	req := httptest.NewRequest(http.MethodGet, "/ready", nil)
	rr := httptest.NewRecorder()
	h(rr, req)
	if rr.Code != http.StatusOK {
		t.Errorf("services + no backend URLs: code = %d, want 200", rr.Code)
	}
	body := decodeReadyBody(t, rr)
	if body.Status != "ok" {
		t.Errorf("status = %q", body.Status)
	}
}

func TestReadyHandler_ServicesEmptyBackendList(t *testing.T) {
	h := ReadyHandler(func() []string { return []string{"user.v1.UserService"} }, []string{}, time.Second)
	req := httptest.NewRequest(http.MethodGet, "/ready", nil)
	rr := httptest.NewRecorder()
	h(rr, req)
	if rr.Code != http.StatusOK {
		t.Errorf("services + empty backend list: code = %d, want 200", rr.Code)
	}
}

func TestReadyHandler_BackendsUnreachable(t *testing.T) {
	// Backend URL that nothing listens on (and fast timeout so test is quick)
	h := ReadyHandler(
		func() []string { return []string{"user.v1.UserService"} },
		[]string{"http://127.0.0.1:61999"},
		50*time.Millisecond,
	)
	req := httptest.NewRequest(http.MethodGet, "/ready", nil)
	rr := httptest.NewRecorder()
	h(rr, req)
	if rr.Code != http.StatusServiceUnavailable {
		t.Errorf("unreachable backends: code = %d, want 503", rr.Code)
	}
	body := decodeReadyBody(t, rr)
	if body.Status != "fail" {
		t.Errorf("status = %q", body.Status)
	}
	if len(body.Checks) < 2 || body.Checks[1].Detail != "no backend reachable" {
		t.Errorf("checks = %+v", body.Checks)
	}
}

func TestReadyHandler_OneBackendReachable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	h := ReadyHandler(
		func() []string { return []string{"user.v1.UserService"} },
		[]string{srv.URL},
		2*time.Second,
	)
	req := httptest.NewRequest(http.MethodGet, "/ready", nil)
	rr := httptest.NewRecorder()
	h(rr, req)
	if rr.Code != http.StatusOK {
		t.Errorf("one reachable backend: code = %d, want 200", rr.Code)
	}
	body := decodeReadyBody(t, rr)
	if body.Status != "ok" {
		t.Errorf("status = %q", body.Status)
	}
}

func TestReadyHandler_BackendHealthPath(t *testing.T) {
	var path string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	h := ReadyHandler(
		func() []string { return []string{"x"} },
		[]string{srv.URL + "/"},
		2*time.Second,
	)
	req := httptest.NewRequest(http.MethodGet, "/ready", nil)
	rr := httptest.NewRecorder()
	h(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("code = %d", rr.Code)
	}
	// CheckBackendsReachable appends /health to TrimRight(u,"/")
	// srv.URL + "/" -> TrimRight -> "" -> healthURL = "/health? no, TrimRight(srv.URL+"/","/") = srv.URL, so healthURL = srv.URL + "/health"
	if path != "/health" {
		t.Errorf("backend was called with path %q, want /health", path)
	}
}

func TestCheckBackendsReachable_Empty(t *testing.T) {
	if !CheckBackendsReachable(nil, time.Second) {
		t.Error("nil URLs should be considered reachable (no backends to check)")
	}
	if !CheckBackendsReachable([]string{}, time.Second) {
		t.Error("empty URLs should be considered reachable")
	}
}

func TestCheckBackendsReachable_Timeout(t *testing.T) {
	// No server listening; should return false within timeout
	got := CheckBackendsReachable([]string{"http://127.0.0.1:61998"}, 100*time.Millisecond)
	if got {
		t.Error("unreachable backend should give false")
	}
}

func TestCheckBackendsReachable_OneOK(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	got := CheckBackendsReachable([]string{srv.URL}, 2*time.Second)
	if !got {
		t.Error("reachable backend should give true")
	}
}

func TestCheckBackendsReachable_OneOKOneFail(t *testing.T) {
	ok := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer ok.Close()

	got := CheckBackendsReachable([]string{"http://127.0.0.1:61997", ok.URL}, 2*time.Second)
	if !got {
		t.Error("at least one reachable should give true")
	}
}

func TestCheckBackendsReachable_NonOKStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	got := CheckBackendsReachable([]string{srv.URL}, 2*time.Second)
	if got {
		t.Error("non-200 health should not be considered reachable")
	}
}

func TestWaitForServices_Empty(t *testing.T) {
	err := WaitForServices(nil, time.Minute)
	if err != nil {
		t.Errorf("WaitForServices(nil) = %v", err)
	}
	err = WaitForServices([]string{}, time.Minute)
	if err != nil {
		t.Errorf("WaitForServices([]) = %v", err)
	}
}

func TestWaitForServices_AllReady(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	err := WaitForServices([]string{srv.URL}, 5*time.Second)
	if err != nil {
		t.Errorf("WaitForServices(ready) = %v", err)
	}
}

func TestWaitForServices_Timeout(t *testing.T) {
	// No server; should timeout
	err := WaitForServices([]string{"http://127.0.0.1:61996"}, 200*time.Millisecond)
	if err == nil {
		t.Error("WaitForServices(unreachable) expected error")
	}
}

func TestWaitForServices_OneFailOneOK(t *testing.T) {
	ok := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer ok.Close()

	// One unreachable, one reachable: WaitForServices expects *all* to be ready, so should fail
	err := WaitForServices([]string{"http://127.0.0.1:61995", ok.URL}, 300*time.Millisecond)
	if err == nil {
		t.Error("WaitForServices(one fail, one ok) expected error")
	}
}

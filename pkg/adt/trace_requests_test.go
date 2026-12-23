package adt

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestParseTraceRequestsFeed_v758(t *testing.T) {
	reqs, err := parseTraceRequestsFeed(readTraceFixture(t, "abaptraces-requests.v758.xml"))
	if err != nil {
		t.Fatal(err)
	}
	if len(reqs) != 1 {
		t.Fatalf("got %d requests, want 1", len(reqs))
	}
	got := reqs[0]
	if got.ID != "8,20261216104203" {
		t.Errorf("ID = %q, want %q", got.ID, "8,20261216104203")
	}
	if got.URI != "/sap/bc/adt/runtime/traces/abaptraces/requests/8%2c20261216104203" {
		t.Errorf("URI = %q", got.URI)
	}
	if got.Title != "vsp odata & order" {
		t.Errorf("Title = %q", got.Title)
	}
	if got.Author != "ADMINUSER" || got.User != "TESTUSER" || got.Client != "080" {
		t.Errorf("author=%q user=%q client=%q, want ADMINUSER/TESTUSER/080", got.Author, got.User, got.Client)
	}
	if got.ObjectName != "/sap/opu/odata/sap/ZDEMO_SRV" || got.ObjectType != "url" || got.ProcessType != "http" {
		t.Errorf("object=%q type=%q proc=%q", got.ObjectName, got.ObjectType, got.ProcessType)
	}
	if got.Server != "apphost_DEV_00" || got.MaxExecutions != 2 || got.CompletedExecutions != 1 || got.Aggregated {
		t.Errorf("server=%q max=%d completed=%d agg=%v", got.Server, got.MaxExecutions, got.CompletedExecutions, got.Aggregated)
	}
	if got.Expires != "2026-12-16T10:47:02Z" || got.Published != "2026-12-16T10:42:03Z" {
		t.Errorf("expires=%q published=%q", got.Expires, got.Published)
	}
	if len(got.TraceIDs) != 1 || got.TraceIDs[0] != "6B952F02C3D211F1B8A20242AC110011" {
		t.Errorf("TraceIDs = %v, want [6B952F02C3D211F1B8A20242AC110011]", got.TraceIDs)
	}
}

func TestCreateListDeleteTraceRequest(t *testing.T) {
	fixture := readTraceFixture(t, "abaptraces-requests.v758.xml")
	var seenParamsXML string
	var seenReqQuery string
	var seenListQuery string
	var deletedPaths []string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.EqualFold(r.Header.Get("X-CSRF-Token"), "fetch") {
			w.Header().Set("X-CSRF-Token", "tok-1")
			w.WriteHeader(http.StatusOK)
			return
		}
		switch {
		case r.Method == http.MethodPost && r.URL.Path == abapTracesPath+"/parameters":
			b, _ := io.ReadAll(r.Body)
			seenParamsXML = string(b)
			w.Header().Set("Location", "/sap/bc/adt/runtime/traces/abaptraces/parameters/PARAM_99")
			w.WriteHeader(http.StatusCreated)
		case r.Method == http.MethodPost && r.URL.Path == abapTracesPath+"/requests":
			seenReqQuery = r.URL.RawQuery
			w.Header().Set("Content-Type", "application/atom+xml;type=feed")
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write(fixture)
		case r.Method == http.MethodGet && r.URL.Path == abapTracesPath+"/requests":
			seenListQuery = r.URL.RawQuery
			w.Header().Set("Content-Type", "application/atom+xml;type=feed")
			_, _ = w.Write(fixture)
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, abapTracesPath+"/"):
			deletedPaths = append(deletedPaths, r.URL.EscapedPath())
			w.WriteHeader(http.StatusOK)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.String())
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	client := NewClient(srv.URL, "testuser", "pw", WithClient("080"))
	exp := time.Date(2026, 12, 16, 10, 47, 2, 0, time.UTC)

	created, err := client.CreateTraceRequest(context.Background(), TraceRequestOptions{
		Description: "vsp odata & order",
		ObjectType:  "url",
		ObjectName:  "/sap/opu/odata/sap/ZDEMO_SRV",
		ProcessType: "http",
		MaxRuns:     2,
		Expires:     exp,
	})
	if err != nil {
		t.Fatalf("CreateTraceRequest: %v", err)
	}
	if !strings.Contains(seenParamsXML, `<trc:aggregate value="false"/>`) {
		t.Errorf("expected aggregate=false in params XML, got:\n%s", seenParamsXML)
	}
	if !strings.Contains(seenParamsXML, `<trc:maxSizeForTraceFile value="30720"/>`) {
		t.Errorf("expected maxSizeForTraceFile in KB (30720 for 30 MB) in params XML, got:\n%s", seenParamsXML)
	}
	if !strings.Contains(seenParamsXML, `<trc:maxTimeForTracing value="1800"/>`) {
		t.Errorf("expected maxTimeForTracing in seconds (1800 for 30 min) in params XML, got:\n%s", seenParamsXML)
	}
	if !strings.Contains(seenParamsXML, `value="vsp odata &amp; order"`) {
		t.Errorf("expected XML-escaped description in params XML, got:\n%s", seenParamsXML)
	}
	if !strings.Contains(seenReqQuery, "objectName=%2Fsap%2Fopu%2Fodata%2Fsap%2FZDEMO_SRV") {
		t.Errorf("expected URL case preserved in query, got %s", seenReqQuery)
	}
	if !strings.Contains(seenReqQuery, "traceUser=TESTUSER") || !strings.Contains(seenReqQuery, "traceClient=080") {
		t.Errorf("expected defaulted user & client in query, got %s", seenReqQuery)
	}
	if !strings.Contains(seenReqQuery, "parametersId=%2Fsap%2Fbc%2Fadt%2Fruntime%2Ftraces%2Fabaptraces%2Fparameters%2FPARAM_99") {
		t.Errorf("expected parametersId in query, got %s", seenReqQuery)
	}
	if created.ID != "8,20261216104203" || created.ObjectType != "url" || created.ProcessType != "http" || created.Aggregated {
		t.Errorf("unexpected created request: %+v", created)
	}

	reqs, err := client.ListTraceRequests(context.Background(), "ADMIN*")
	if err != nil {
		t.Fatalf("ListTraceRequests: %v", err)
	}
	if !strings.Contains(seenListQuery, "user=ADMIN%2A") {
		t.Errorf("expected user query param in ListTraceRequests, got %s", seenListQuery)
	}
	if len(reqs) != 1 || reqs[0].ID != "8,20261216104203" || reqs[0].User != "TESTUSER" {
		t.Fatalf("unexpected requests list: %+v", reqs)
	}

	// Both full encoded URI and bare comma ID should work identically.
	if err := client.DeleteTraceRequest(context.Background(), "/sap/bc/adt/runtime/traces/abaptraces/requests/8%2c20261216104203"); err != nil {
		t.Fatalf("DeleteTraceRequest(encoded URI): %v", err)
	}
	if err := client.DeleteTraceRequest(context.Background(), "8,20261216104203"); err != nil {
		t.Fatalf("DeleteTraceRequest(bare comma): %v", err)
	}
	if err := client.DeleteTrace(context.Background(), "F1A2CE30F5B411F180000050568B2BDA"); err != nil {
		t.Fatalf("DeleteTrace: %v", err)
	}
	if len(deletedPaths) != 3 ||
		!strings.EqualFold(deletedPaths[0], abapTracesPath+"/requests/8%2c20261216104203") ||
		!strings.EqualFold(deletedPaths[1], abapTracesPath+"/requests/8%2c20261216104203") ||
		deletedPaths[2] != abapTracesPath+"/F1A2CE30F5B411F180000050568B2BDA" {
		t.Errorf("unexpected deleted paths: %+v", deletedPaths)
	}
}

func TestTraceRequestSafetyAndValidation(t *testing.T) {
	called := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	ro := NewClient(srv.URL, "TESTUSER", "pw", WithReadOnly())
	if _, err := ro.CreateTraceRequest(context.Background(), TraceRequestOptions{}); err == nil {
		t.Fatal("expected CreateTraceRequest to fail under ReadOnly")
	}
	if err := ro.DeleteTraceRequest(context.Background(), "8,20261216104203"); err == nil {
		t.Fatal("expected DeleteTraceRequest to fail under ReadOnly")
	}
	if err := ro.DeleteTrace(context.Background(), "TRACE1"); err == nil {
		t.Fatal("expected DeleteTrace to fail under ReadOnly")
	}
	if called {
		t.Fatal("ReadOnly safety gate must block before any HTTP request is sent")
	}

	// DisallowedOps must also refuse trace create/delete before any HTTP call.
	disallowed := NewClient(srv.URL, "TESTUSER", "pw", WithSafety(SafetyConfig{DisallowedOps: "CD", AllowedPackages: []string{"$TMP"}}))
	if _, err := disallowed.CreateTraceParameters(context.Background(), DefaultCallTreeTraceParameters("x")); err == nil {
		t.Fatal("expected CreateTraceParameters to fail under DisallowedOps")
	}
	if _, err := disallowed.CreateTraceRequest(context.Background(), TraceRequestOptions{}); err == nil {
		t.Fatal("expected CreateTraceRequest to fail under DisallowedOps")
	}
	if err := disallowed.DeleteTraceRequest(context.Background(), "8,20261216104203"); err == nil {
		t.Fatal("expected DeleteTraceRequest to fail under DisallowedOps")
	}
	if err := disallowed.DeleteTrace(context.Background(), "TRACE1"); err == nil {
		t.Fatal("expected DeleteTrace to fail under DisallowedOps")
	}
	if called {
		t.Fatal("DisallowedOps gate must block trace mutations before any HTTP request is sent")
	}

	// AllowedPackages alone must NOT block SAT trace mutations (runtime profiling
	// sessions have no package ownership and do not mutate repository objects).
	fixture := readTraceFixture(t, "abaptraces-requests.v758.xml")
	traceSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.EqualFold(r.Header.Get("X-CSRF-Token"), "fetch") {
			w.Header().Set("X-CSRF-Token", "tok-1")
			w.WriteHeader(http.StatusOK)
			return
		}
		switch {
		case r.Method == http.MethodPost && r.URL.Path == abapTracesPath+"/parameters":
			w.Header().Set("Location", "/sap/bc/adt/runtime/traces/abaptraces/parameters/PARAM_99")
			w.WriteHeader(http.StatusCreated)
		case r.Method == http.MethodPost && r.URL.Path == abapTracesPath+"/requests":
			w.Header().Set("Content-Type", "application/atom+xml;type=feed")
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write(fixture)
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, abapTracesPath+"/"):
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer traceSrv.Close()

	for _, pkgs := range [][]string{{"$TMP"}, {"*"}} {
		pkgClient := NewClient(traceSrv.URL, "TESTUSER", "pw", WithAllowedPackages(pkgs...))
		if _, err := pkgClient.CreateTraceParameters(context.Background(), DefaultCallTreeTraceParameters("x")); err != nil {
			t.Fatalf("expected CreateTraceParameters to succeed under AllowedPackages=%v, got: %v", pkgs, err)
		}
		if _, err := pkgClient.CreateTraceRequest(context.Background(), TraceRequestOptions{}); err != nil {
			t.Fatalf("expected CreateTraceRequest to succeed under AllowedPackages=%v, got: %v", pkgs, err)
		}
		if err := pkgClient.DeleteTraceRequest(context.Background(), "8,20261216104203"); err != nil {
			t.Fatalf("expected DeleteTraceRequest to succeed under AllowedPackages=%v, got: %v", pkgs, err)
		}
		if err := pkgClient.DeleteTrace(context.Background(), "TRACE1"); err != nil {
			t.Fatalf("expected DeleteTrace to succeed under AllowedPackages=%v, got: %v", pkgs, err)
		}
	}

	rw := NewClient(srv.URL, "TESTUSER", "pw")
	if _, err := rw.CreateTraceRequest(context.Background(), TraceRequestOptions{ObjectType: "../bad"}); err == nil {
		t.Fatal("expected invalid object_type error")
	}
	if _, err := rw.CreateTraceRequest(context.Background(), TraceRequestOptions{ProcessType: "weird"}); err == nil {
		t.Fatal("expected invalid process_type error")
	}
	if _, err := NormalizeTraceRequestID("../../etc/passwd"); err == nil {
		t.Fatal("expected NormalizeTraceRequestID to reject traversal")
	}
	if _, err := NormalizeTraceRequestID("bad%2fslash"); err == nil {
		t.Fatal("expected NormalizeTraceRequestID to reject percent-encoded slash")
	}
}

func TestSelectCreatedTraceRequest(t *testing.T) {
	reqs := []TraceRequestInfo{
		{ID: "9,20261216105000", Published: "2026-12-16T10:50:00Z", ParametersID: "P_NEW"},
		{ID: "8,20261216104203", Published: "2026-12-16T10:42:03Z", ParametersID: "P_OLD"},
	}

	// Location header wins when present.
	got, err := selectCreatedTraceRequest(reqs, "/sap/bc/adt/runtime/traces/abaptraces/requests/8%2c20261216104203", "P_NEW")
	if err != nil || got.ID != "8,20261216104203" {
		t.Errorf("by Location: got (%q, %v), want (8,20261216104203, nil)", got.ID, err)
	}

	// Location pointing to an absent ID fails closed rather than guessing.
	if _, err := selectCreatedTraceRequest(reqs, "/sap/bc/adt/runtime/traces/abaptraces/requests/7%2c20261216100000", "P_NEW"); err == nil {
		t.Error("expected error when Location ID is absent from feed")
	}

	// Unique ParametersID suffix match succeeds even without Location.
	got, err = selectCreatedTraceRequest(reqs, "", "/sap/bc/adt/runtime/traces/abaptraces/parameters/P_OLD")
	if err != nil || got.ID != "8,20261216104203" {
		t.Errorf("by ParametersID: got (%q, %v), want (8,20261216104203, nil)", got.ID, err)
	}

	// Single-entry feed without Location or ParametersID is unambiguous.
	got, err = selectCreatedTraceRequest(reqs[:1], "", "")
	if err != nil || got.ID != "9,20261216105000" {
		t.Errorf("single entry: got (%q, %v), want (9,20261216105000, nil)", got.ID, err)
	}

	// Multi-entry feed without Location and without matching ParametersID must error (no timestamp guessing).
	if _, err := selectCreatedTraceRequest(reqs, "", ""); err == nil {
		t.Error("expected error on multi-entry feed with missing Location and no ParametersID match")
	}

	// Timestamp tie: two concurrent requests sharing the exact same Published timestamp.
	tied := []TraceRequestInfo{
		{ID: "10,20261216105000", Published: "2026-12-16T10:50:00Z", ParametersID: "P_OTHER"},
		{ID: "11,20261216105000", Published: "2026-12-16T10:50:00Z", ParametersID: "P_MINE"},
	}
	// Tied timestamps with no Location and no ParametersID must fail closed instead of returning someone else's request.
	if _, err := selectCreatedTraceRequest(tied, "", ""); err == nil {
		t.Error("expected error on tied timestamps with missing Location and no ParametersID")
	}
	// Tied timestamps resolved unambiguously via ParametersID.
	got, err = selectCreatedTraceRequest(tied, "", "/sap/bc/adt/runtime/traces/abaptraces/parameters/P_MINE")
	if err != nil || got.ID != "11,20261216105000" {
		t.Errorf("tied resolved by ParametersID: got (%q, %v), want (11,20261216105000, nil)", got.ID, err)
	}
	// Tied timestamps where two entries also share ParametersID must still fail closed.
	dupParam := []TraceRequestInfo{
		{ID: "10,20261216105000", Published: "2026-12-16T10:50:00Z", ParametersID: "P_SHARED"},
		{ID: "11,20261216105000", Published: "2026-12-16T10:50:00Z", ParametersID: "P_SHARED"},
	}
	if _, err := selectCreatedTraceRequest(dupParam, "", "/sap/bc/adt/runtime/traces/abaptraces/parameters/P_SHARED"); err == nil {
		t.Error("expected error when multiple tied entries match the same ParametersID")
	}
}

// traceRequestFeed renders a minimal requests feed with one entry per id
// (ids in "index,timestamp" form).
func traceRequestFeed(ids ...string) []byte {
	var sb strings.Builder
	sb.WriteString(`<?xml version="1.0" encoding="utf-8"?><atom:feed xmlns:atom="http://www.w3.org/2005/Atom">`)
	for _, id := range ids {
		sb.WriteString(`<atom:entry><atom:id>` + abapTracesPath + `/requests/` + strings.ReplaceAll(id, ",", "%2c") + `</atom:id></atom:entry>`)
	}
	sb.WriteString(`</atom:feed>`)
	return []byte(sb.String())
}

// traceRequestServer answers the parameters POST, a requests GET with the
// current pre-POST feed and the requests POST with postFeed (no Location).
func traceRequestServer(t *testing.T, getFeeds [][]byte, postFeed []byte) (*httptest.Server, *int) {
	t.Helper()
	gets := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.EqualFold(r.Header.Get("X-CSRF-Token"), "fetch") {
			w.Header().Set("X-CSRF-Token", "tok-1")
			w.WriteHeader(http.StatusOK)
			return
		}
		switch {
		case r.Method == http.MethodPost && r.URL.Path == abapTracesPath+"/parameters":
			w.Header().Set("Location", abapTracesPath+"/parameters/PARAM_1")
			w.WriteHeader(http.StatusCreated)
		case r.Method == http.MethodGet && r.URL.Path == abapTracesPath+"/requests":
			feed := getFeeds[len(getFeeds)-1]
			if gets < len(getFeeds) {
				feed = getFeeds[gets]
			}
			gets++
			w.Header().Set("Content-Type", "application/atom+xml;type=feed")
			_, _ = w.Write(feed)
		case r.Method == http.MethodPost && r.URL.Path == abapTracesPath+"/requests":
			w.Header().Set("Content-Type", "application/atom+xml;type=feed")
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write(postFeed)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.String())
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &gets
}

// E1: polling the requests feed after a workload ran must reach SAP even with
// the response cache on, or the new trace IDs stay invisible for the TTL.
func TestListTraceRequestsRaw_BypassesResponseCache(t *testing.T) {
	srv, gets := traceRequestServer(t, [][]byte{
		traceRequestFeed("1,20261216100000"),
		traceRequestFeed("1,20261216100000", "2,20261216100100"),
	}, nil)
	client := NewClient(srv.URL, "TESTUSER", "pw", WithCache(time.Hour))

	first, err := client.ListTraceRequests(context.Background(), "")
	if err != nil || len(first) != 1 {
		t.Fatalf("first list = %+v, %v; want 1 entry", first, err)
	}
	second, err := client.ListTraceRequests(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if *gets != 2 {
		t.Errorf("server saw %d GETs, want 2 (second list must not be served from cache)", *gets)
	}
	if len(second) != 2 || second[1].ID != "2,20261216100100" {
		t.Errorf("second list = %+v, want the fresh 2-entry feed", second)
	}
}

// E2: no Location and no parametersId echo, other requests already armed --
// the single ID absent from the pre-POST snapshot is the created one.
func TestCreateTraceRequest_PicksSingleNewIDFromPrePOSTSnapshot(t *testing.T) {
	srv, gets := traceRequestServer(t,
		[][]byte{traceRequestFeed("1,20261216100000", "2,20261216100100")},
		traceRequestFeed("1,20261216100000", "3,20261216100200", "2,20261216100100"))
	// The cache must not hand the snapshot a stale feed either.
	client := NewClient(srv.URL, "TESTUSER", "pw", WithCache(time.Hour))

	created, err := client.CreateTraceRequest(context.Background(), TraceRequestOptions{ObjectType: "url", ObjectName: "/x", ProcessType: "http"})
	if err != nil {
		t.Fatalf("CreateTraceRequest: %v", err)
	}
	if created.ID != "3,20261216100200" {
		t.Errorf("created.ID = %q, want the one new ID 3,20261216100200", created.ID)
	}
	if *gets != 1 {
		t.Errorf("expected exactly one pre-POST snapshot GET, got %d", *gets)
	}
}

// E2: when even the snapshot diff is ambiguous, the error must say the POST
// went through and the request may already be armed on SAP.
func TestCreateTraceRequest_AmbiguousErrorSaysRequestMayBeArmed(t *testing.T) {
	srv, _ := traceRequestServer(t,
		[][]byte{traceRequestFeed("1,20261216100000")},
		traceRequestFeed("1,20261216100000", "2,20261216100100", "3,20261216100200"))
	client := NewClient(srv.URL, "TESTUSER", "pw")

	created, err := client.CreateTraceRequest(context.Background(), TraceRequestOptions{ObjectType: "url", ObjectName: "/x", ProcessType: "http"})
	if err == nil {
		t.Fatalf("expected an ambiguity error, got %+v", created)
	}
	for _, want := range []string{"may already be armed on SAP", "ListTraceRequests"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not contain %q", err, want)
		}
	}
}

func TestSingleNewTraceRequest(t *testing.T) {
	reqs := []TraceRequestInfo{{ID: "1,A"}, {ID: "2,B"}}
	if _, ok := singleNewTraceRequest(reqs, nil); ok {
		t.Error("no snapshot must not select anything")
	}
	if got, ok := singleNewTraceRequest(reqs, map[string]struct{}{"1,A": {}}); !ok || got.ID != "2,B" {
		t.Errorf("one new ID: got (%q, %v), want (2,B, true)", got.ID, ok)
	}
	if _, ok := singleNewTraceRequest(reqs, map[string]struct{}{}); ok {
		t.Error("two new IDs must be ambiguous")
	}
	if _, ok := singleNewTraceRequest(reqs, map[string]struct{}{"1,A": {}, "2,B": {}}); ok {
		t.Error("zero new IDs must not select anything")
	}
}

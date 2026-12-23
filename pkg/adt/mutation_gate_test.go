package adt

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCheckMutation_NoPolicy_Passes(t *testing.T) {
	cfg := NewConfig("https://sap.example.com:44300", "user", "pass")
	client := NewClientWithTransport(cfg, NewTransportWithClient(cfg, &mockTransportClient{
		responses: map[string]*http.Response{"discovery": newTestResponse("OK")},
	}))

	err := client.checkMutation(context.Background(), MutationContext{
		Op:        OpUpdate,
		OpName:    "TestOp",
		ObjectURL: "/sap/bc/adt/programs/programs/ZTEST",
	})
	if err != nil {
		t.Fatalf("expected no error when no policy configured, got: %v", err)
	}
}

func TestCheckMutation_OpType_Blocked(t *testing.T) {
	cfg := NewConfig("https://sap.example.com:44300", "user", "pass", WithReadOnly())
	client := NewClientWithTransport(cfg, NewTransportWithClient(cfg, &mockTransportClient{
		responses: map[string]*http.Response{"discovery": newTestResponse("OK")},
	}))

	err := client.checkMutation(context.Background(), MutationContext{
		Op:     OpUpdate,
		OpName: "TestOp",
	})
	if err == nil {
		t.Fatal("expected read-only mode to block OpUpdate")
	}
}

func TestCheckMutation_ExplicitPackage_NotInWhitelist(t *testing.T) {
	cfg := NewConfig("https://sap.example.com:44300", "user", "pass", WithAllowedPackages("$TMP"))
	client := NewClientWithTransport(cfg, NewTransportWithClient(cfg, &mockTransportClient{
		responses: map[string]*http.Response{"discovery": newTestResponse("OK")},
	}))

	err := client.checkMutation(context.Background(), MutationContext{
		Op:      OpCreate,
		OpName:  "CreateObject",
		Package: "ZOTHER",
	})
	if err == nil {
		t.Fatal("expected explicit package outside whitelist to be blocked")
	}
	if !strings.Contains(err.Error(), "ZOTHER") {
		t.Fatalf("expected error to mention blocked package, got: %v", err)
	}
}

func TestCheckMutation_ObjectURL_ResolvesADTPackage(t *testing.T) {
	mock := &mockTransportClient{
		responses: map[string]*http.Response{
			"search":    newSearchResponse("/sap/bc/adt/programs/programs/ztest", "PROG/P", "ZTEST", "ZOTHER"),
			"discovery": newTestResponse("OK"),
		},
	}
	cfg := NewConfig("https://sap.example.com:44300", "user", "pass", WithAllowedPackages("$TMP"))
	client := NewClientWithTransport(cfg, NewTransportWithClient(cfg, mock))

	err := client.checkMutation(context.Background(), MutationContext{
		Op:        OpUpdate,
		OpName:    "UpdateSource",
		ObjectURL: "/sap/bc/adt/programs/programs/ZTEST/source/main",
	})
	if err == nil {
		t.Fatal("expected object URL resolution to block non-whitelisted package")
	}
	if !strings.Contains(err.Error(), "ZOTHER") {
		t.Fatalf("expected error to mention resolved package, got: %v", err)
	}
}

func TestCheckMutation_UI5Surface_BlockedWhenPolicyActive(t *testing.T) {
	cfg := NewConfig("https://sap.example.com:44300", "user", "pass", WithAllowedPackages("$TMP"))
	client := NewClientWithTransport(cfg, NewTransportWithClient(cfg, &mockTransportClient{
		responses: map[string]*http.Response{"discovery": newTestResponse("OK")},
	}))

	err := client.checkMutation(context.Background(), MutationContext{
		Op:        OpUpdate,
		OpName:    "UI5UploadFile",
		ObjectURL: "MYAPP",
		Surface:   SurfaceUI5,
	})
	if err == nil {
		t.Fatal("expected UI5 surface to be blocked until app→package resolution lands")
	}
	if !strings.Contains(err.Error(), "UI5") {
		t.Fatalf("expected error to mention UI5, got: %v", err)
	}
}

func TestCheckMutation_UI5Surface_AllowedWhenNoPolicy(t *testing.T) {
	cfg := NewConfig("https://sap.example.com:44300", "user", "pass")
	client := NewClientWithTransport(cfg, NewTransportWithClient(cfg, &mockTransportClient{
		responses: map[string]*http.Response{"discovery": newTestResponse("OK")},
	}))

	err := client.checkMutation(context.Background(), MutationContext{
		Op:        OpUpdate,
		OpName:    "UI5UploadFile",
		ObjectURL: "MYAPP",
		Surface:   SurfaceUI5,
	})
	if err != nil {
		t.Fatalf("expected UI5 surface to pass when no package policy, got: %v", err)
	}
}

func TestCheckMutation_MissingObjectURLAndPackage_FailsClosed(t *testing.T) {
	cfg := NewConfig("https://sap.example.com:44300", "user", "pass", WithAllowedPackages("$TMP"))
	client := NewClientWithTransport(cfg, NewTransportWithClient(cfg, &mockTransportClient{
		responses: map[string]*http.Response{"discovery": newTestResponse("OK")},
	}))

	err := client.checkMutation(context.Background(), MutationContext{
		Op:     OpUpdate,
		OpName: "MysteryOp",
	})
	if err == nil {
		t.Fatal("expected gate to fail closed when neither ObjectURL nor Package is provided under policy")
	}
	if !strings.Contains(err.Error(), "MysteryOp") {
		t.Fatalf("expected error to mention op name, got: %v", err)
	}
}

func TestClient_UI5UploadFile_BlockedUnderAllowedPackages(t *testing.T) {
	cfg := NewConfig("https://sap.example.com:44300", "user", "pass", WithAllowedPackages("$TMP"))
	client := NewClientWithTransport(cfg, NewTransportWithClient(cfg, &mockTransportClient{
		responses: map[string]*http.Response{"discovery": newTestResponse("OK")},
	}))

	err := client.UI5UploadFile(context.Background(), "MYAPP", "/index.html", []byte("x"), "text/html")
	if err == nil {
		t.Fatal("expected UI5UploadFile to be blocked under AllowedPackages policy")
	}
}

func TestClient_UI5DeleteFile_BlockedUnderAllowedPackages(t *testing.T) {
	cfg := NewConfig("https://sap.example.com:44300", "user", "pass", WithAllowedPackages("$TMP"))
	client := NewClientWithTransport(cfg, NewTransportWithClient(cfg, &mockTransportClient{
		responses: map[string]*http.Response{"discovery": newTestResponse("OK")},
	}))

	err := client.UI5DeleteFile(context.Background(), "MYAPP", "/index.html")
	if err == nil {
		t.Fatal("expected UI5DeleteFile to be blocked under AllowedPackages policy")
	}
}

func TestClient_UI5DeleteApp_BlockedUnderAllowedPackages(t *testing.T) {
	cfg := NewConfig("https://sap.example.com:44300", "user", "pass", WithAllowedPackages("$TMP"))
	client := NewClientWithTransport(cfg, NewTransportWithClient(cfg, &mockTransportClient{
		responses: map[string]*http.Response{"discovery": newTestResponse("OK")},
	}))

	err := client.UI5DeleteApp(context.Background(), "MYAPP", "")
	if err == nil {
		t.Fatal("expected UI5DeleteApp to be blocked under AllowedPackages policy")
	}
}

func TestCheckMutation_UI5Surface_AllowedWhenWildcardPolicy(t *testing.T) {
	for _, allowed := range [][]string{{"*"}, {" * "}, {"$TMP", "*"}} {
		cfg := NewConfig("https://sap.example.com:44300", "user", "pass", WithAllowedPackages(allowed...))
		client := NewClientWithTransport(cfg, NewTransportWithClient(cfg, &mockTransportClient{
			responses: map[string]*http.Response{"discovery": newTestResponse("OK")},
		}))

		err := client.checkMutation(context.Background(), MutationContext{
			Op:        OpUpdate,
			OpName:    "UI5UploadFile",
			ObjectURL: "MYAPP",
			Surface:   SurfaceUI5,
		})
		if err != nil {
			t.Fatalf("expected UI5 surface to pass under wildcard AllowedPackages=%v, got: %v", allowed, err)
		}
	}
}

func TestCheckMutation_ADTSurface_WildcardPolicySkipsPackageLookup(t *testing.T) {
	lookups := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lookups++
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	client := NewClient(srv.URL, "user", "pass", WithAllowedPackages("*"))
	err := client.checkMutation(context.Background(), MutationContext{
		Op:        OpUpdate,
		OpName:    "UpdateSource",
		ObjectURL: "/sap/bc/adt/programs/programs/ZTEST/source/main",
	})
	if err != nil {
		t.Fatalf("expected ADT surface to pass under AllowedPackages=*, got: %v", err)
	}
	if lookups != 0 {
		t.Fatalf("expected AllowedPackages=* to skip package lookup HTTP calls, got %d", lookups)
	}
}

func TestClient_TraceMutations_AllowedUnderAllowedPackages(t *testing.T) {
	fixture := readTraceFixture(t, "abaptraces-requests.v758.xml")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.EqualFold(r.Header.Get("X-CSRF-Token"), "fetch") {
			w.Header().Set("X-CSRF-Token", "tok-1")
			w.WriteHeader(http.StatusOK)
			return
		}
		switch {
		case r.Method == http.MethodPost && r.URL.Path == abapTracesPath+"/parameters":
			w.Header().Set("Location", "/sap/bc/adt/runtime/traces/abaptraces/parameters/PARAM_1")
			w.WriteHeader(http.StatusCreated)
		case r.Method == http.MethodPost && r.URL.Path == abapTracesPath+"/requests":
			w.Header().Set("Content-Type", "application/atom+xml;type=feed")
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write(fixture)
		case r.Method == http.MethodGet && r.URL.Path == abapTracesPath+"/requests":
			// CreateTraceRequest's pre-POST snapshot of armed request IDs.
			w.Header().Set("Content-Type", "application/atom+xml;type=feed")
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, abapTracesPath+"/"):
			w.WriteHeader(http.StatusOK)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.String())
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	for _, tc := range []struct {
		name     string
		packages []string
	}{
		{name: "restrictive $TMP", packages: []string{"$TMP"}},
		{name: "restrictive Z*,$TMP", packages: []string{"Z*", "$TMP"}},
		{name: "wildcard *", packages: []string{"*"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := NewClient(srv.URL, "TESTUSER", "pass", WithAllowedPackages(tc.packages...))

			if _, err := client.CreateTraceParameters(context.Background(), DefaultCallTreeTraceParameters("x")); err != nil {
				t.Fatalf("expected CreateTraceParameters to succeed under AllowedPackages=%v, got: %v", tc.packages, err)
			}
			if _, err := client.CreateTraceRequest(context.Background(), TraceRequestOptions{}); err != nil {
				t.Fatalf("expected CreateTraceRequest to succeed under AllowedPackages=%v, got: %v", tc.packages, err)
			}
			if err := client.DeleteTraceRequest(context.Background(), "8,20261216104203"); err != nil {
				t.Fatalf("expected DeleteTraceRequest to succeed under AllowedPackages=%v, got: %v", tc.packages, err)
			}
			if err := client.DeleteTrace(context.Background(), "6B952F02C3D211F1B8A20242AC110011"); err != nil {
				t.Fatalf("expected DeleteTrace to succeed under AllowedPackages=%v, got: %v", tc.packages, err)
			}
		})
	}
}

func TestClient_TraceMutations_BlockedUnderReadOnlyAndDisallowedOps(t *testing.T) {
	called := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called++
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	for _, tc := range []struct {
		name string
		opts []Option
	}{
		{
			name: "ReadOnly",
			opts: []Option{WithReadOnly()},
		},
		{
			name: "ReadOnly with AllowedPackages=*",
			opts: []Option{WithReadOnly(), WithAllowedPackages("*")},
		},
		{
			name: "DisallowedOps CD",
			opts: []Option{WithSafety(SafetyConfig{DisallowedOps: "CD", AllowedPackages: []string{"$TMP"}})},
		},
		{
			name: "AllowedOps RS",
			opts: []Option{WithSafety(SafetyConfig{AllowedOps: "RS", AllowedPackages: []string{"*"}})},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			called = 0
			client := NewClient(srv.URL, "TESTUSER", "pass", tc.opts...)

			if _, err := client.CreateTraceParameters(context.Background(), DefaultCallTreeTraceParameters("x")); err == nil {
				t.Fatal("expected CreateTraceParameters to be blocked")
			}
			if _, err := client.CreateTraceRequest(context.Background(), TraceRequestOptions{}); err == nil {
				t.Fatal("expected CreateTraceRequest to be blocked")
			}
			if err := client.DeleteTraceRequest(context.Background(), "8,20261216104203"); err == nil {
				t.Fatal("expected DeleteTraceRequest to be blocked")
			}
			if err := client.DeleteTrace(context.Background(), "6B952F02C3D211F1B8A20242AC110011"); err == nil {
				t.Fatal("expected DeleteTrace to be blocked")
			}
			if called != 0 {
				t.Fatalf("blocked trace mutations must not hit SAP, got %d HTTP calls", called)
			}
		})
	}
}

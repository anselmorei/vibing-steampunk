package adt

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestTransportGETSendsNoCacheHeaders(t *testing.T) {
	var mu sync.Mutex
	var recorded []*http.Request
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		recorded = append(recorded, r.Clone(context.Background()))
		mu.Unlock()
		w.Header().Set("X-CSRF-Token", "TOKEN")
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	cfg := NewConfig(srv.URL, "TESTUSER", "secret")
	tr := NewTransport(cfg)
	ctx := context.Background()

	// Default GET sends no-cache headers.
	if _, err := tr.Request(ctx, "/sap/bc/adt/oo/classes/zcl_demo/source/main", nil); err != nil {
		t.Fatalf("GET failed: %v", err)
	}
	// Explicit caller header overrides default.
	if _, err := tr.Request(ctx, "/sap/bc/adt/oo/classes/zcl_demo/source/main", &RequestOptions{
		Method:  http.MethodGet,
		Headers: map[string]string{"Cache-Control": "max-age=0"},
	}); err != nil {
		t.Fatalf("GET with override failed: %v", err)
	}
	// POST does not get GET cache-busting headers.
	if _, err := tr.Request(ctx, "/sap/bc/adt/activation", &RequestOptions{
		Method: http.MethodPost,
		Body:   []byte("<ok/>"),
	}); err != nil {
		t.Fatalf("POST failed: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(recorded) < 3 {
		t.Fatalf("expected at least 3 requests, got %d", len(recorded))
	}
	getReq := recorded[0]
	if got := getReq.Header.Get("Cache-Control"); got != "no-cache" {
		t.Errorf("GET Cache-Control = %q, want %q", got, "no-cache")
	}
	if got := getReq.Header.Get("Pragma"); got != "no-cache" {
		t.Errorf("GET Pragma = %q, want %q", got, "no-cache")
	}
	overrideReq := recorded[1]
	if got := overrideReq.Header.Get("Cache-Control"); got != "max-age=0" {
		t.Errorf("override Cache-Control = %q, want %q", got, "max-age=0")
	}
	// Find the POST /activation request (ignoring CSRF probe if any).
	var postReq *http.Request
	for _, r := range recorded {
		if r.Method == http.MethodPost && strings.Contains(r.URL.Path, "/activation") {
			postReq = r
			break
		}
	}
	if postReq == nil {
		t.Fatal("POST /activation request not recorded")
	}
	if got := postReq.Header.Get("Cache-Control"); got != "" {
		t.Errorf("POST Cache-Control = %q, want empty", got)
	}
	if got := postReq.Header.Get("Pragma"); got != "" {
		t.Errorf("POST Pragma = %q, want empty", got)
	}
}

// Reproduces SAP S/4HANA stale read-back where an unversioned GET .../source/main
// returns the pre-write working-area/==CS copy even after activation, while
// GET .../source/main?version=active with Cache-Control: no-cache returns the
// newly activated active version.
func TestUpdateFromFilePostWriteVerificationRequestsActiveNoCache(t *testing.T) {
	const oldSrc = "CLASS zcl_i_smr_constants DEFINITION PUBLIC.\n  PUBLIC SECTION.\n    CONSTANTS c_old TYPE i VALUE 1.\nENDCLASS.\nCLASS zcl_i_smr_constants IMPLEMENTATION.\nENDCLASS.\n"
	const newSrc = "CLASS zcl_i_smr_constants DEFINITION PUBLIC.\n  PUBLIC SECTION.\n    CONSTANTS c_old TYPE i VALUE 1.\n    CONSTANTS c_new TYPE i VALUE 2.\nENDCLASS.\nCLASS zcl_i_smr_constants IMPLEMENTATION.\nENDCLASS.\n"

	var (
		mu             sync.Mutex
		activeSrc      = oldSrc
		verifyVersion  string
		verifyCacheCtl string
		verifyPragma   string
		verifyStateles bool
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		w.Header().Set("X-CSRF-Token", "TOKEN")
		switch {
		case strings.Contains(r.URL.Path, "/checkruns"):
			w.Header().Set("Content-Type", "application/vnd.sap.adt.checkmessages+xml")
			_, _ = io.WriteString(w, `<?xml version="1.0" encoding="UTF-8"?><chkl:messages xmlns:chkl="http://www.sap.com/adt/checklist"/>`)
		case r.Method == http.MethodPost && r.URL.Query().Get("_action") == "LOCK":
			w.Header().Set("Content-Type", "application/vnd.sap.as+xml")
			_, _ = io.WriteString(w, `<?xml version="1.0" encoding="UTF-8"?><asx:abap xmlns:asx="http://www.sap.com/abapxml" version="1.0"><asx:values><DATA><LOCK_HANDLE>H-1</LOCK_HANDLE><MODIFICATION_SUPPORT>Modification</MODIFICATION_SUPPORT></DATA></asx:values></asx:abap>`)
		case r.Method == http.MethodPut && strings.HasSuffix(r.URL.Path, "/source/main"):
			body, _ := io.ReadAll(r.Body)
			activeSrc = string(body)
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodPost && r.URL.Query().Get("_action") == "UNLOCK":
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodPost && strings.Contains(r.URL.Path, "/activation"):
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/source/main"):
			if r.Header.Get("X-sap-adt-sessiontype") == "stateful" {
				// Pre-write optimistic concurrency check inside the lock window.
				_, _ = io.WriteString(w, oldSrc)
				return
			}
			// Post-write verification GET: simulate stale unversioned working-area/==CS
			// copy when version=active is not requested, and fresh active source when it is.
			verifyVersion = r.URL.Query().Get("version")
			verifyCacheCtl = r.Header.Get("Cache-Control")
			verifyPragma = r.Header.Get("Pragma")
			verifyStateles = r.Header.Get("X-sap-adt-sessiontype") == "stateless"
			if verifyVersion == "active" && verifyCacheCtl == "no-cache" {
				_, _ = io.WriteString(w, activeSrc)
				return
			}
			_, _ = io.WriteString(w, oldSrc)
		default:
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	file := filepath.Join(dir, "zcl_i_smr_constants.clas.abap")
	if err := os.WriteFile(file, []byte(newSrc), 0o600); err != nil {
		t.Fatal(err)
	}

	client := NewClient(srv.URL, "TESTUSER", "secret")
	result, err := client.UpdateFromFileWithOptions(context.Background(), file, "", &DeployFromFileOptions{
		ExpectedSourceHash: SourceHash(oldSrc),
	})
	if err != nil {
		t.Fatalf("UpdateFromFileWithOptions: %v", err)
	}
	if !result.Success {
		t.Fatalf("UpdateFromFileWithOptions failed: %s", result.Message)
	}
	if result.VerifiedSourceHash != SourceHash(newSrc) {
		t.Fatalf("VerifiedSourceHash = %s, want %s", result.VerifiedSourceHash, SourceHash(newSrc))
	}

	mu.Lock()
	defer mu.Unlock()
	if verifyVersion != "active" {
		t.Errorf("post-write verification query version = %q, want %q", verifyVersion, "active")
	}
	if verifyCacheCtl != "no-cache" {
		t.Errorf("post-write verification Cache-Control = %q, want %q", verifyCacheCtl, "no-cache")
	}
	if verifyPragma != "no-cache" {
		t.Errorf("post-write verification Pragma = %q, want %q", verifyPragma, "no-cache")
	}
	if !verifyStateles {
		t.Error("post-write verification must run stateless")
	}
}

func TestUpdateFromFilePostWriteVerificationFallsBackWhenVersionUnsupported(t *testing.T) {
	for _, rejectStatus := range []int{http.StatusBadRequest, http.StatusNotFound} {
		t.Run(http.StatusText(rejectStatus), func(t *testing.T) {
			const oldSrc = "REPORT zfallback.\nWRITE 'old'.\n"
			const newSrc = "REPORT zfallback.\nWRITE 'new'.\n"

			var mu sync.Mutex
			var written string
			var versionedCalls, unversionedCalls int

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				w.Header().Set("X-CSRF-Token", "TOKEN")
				switch {
				case strings.Contains(r.URL.Path, "/checkruns"):
					_, _ = io.WriteString(w, `<?xml version="1.0" encoding="UTF-8"?><chkl:messages xmlns:chkl="http://www.sap.com/adt/checklist"/>`)
				case r.Method == http.MethodPost && r.URL.Query().Get("_action") == "LOCK":
					_, _ = io.WriteString(w, `<?xml version="1.0" encoding="UTF-8"?><asx:abap xmlns:asx="http://www.sap.com/abapxml" version="1.0"><asx:values><DATA><LOCK_HANDLE>H-1</LOCK_HANDLE><MODIFICATION_SUPPORT>Modification</MODIFICATION_SUPPORT></DATA></asx:values></asx:abap>`)
				case r.Method == http.MethodPut && strings.HasSuffix(r.URL.Path, "/source/main"):
					body, _ := io.ReadAll(r.Body)
					written = string(body)
					w.WriteHeader(http.StatusOK)
				case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/source/main"):
					if r.Header.Get("X-sap-adt-sessiontype") == "stateful" {
						_, _ = io.WriteString(w, oldSrc)
						return
					}
					if r.URL.Query().Get("version") == "active" {
						versionedCalls++
						w.WriteHeader(rejectStatus)
						_, _ = io.WriteString(w, "version parameter not supported")
						return
					}
					unversionedCalls++
					_, _ = io.WriteString(w, written)
				default:
					w.WriteHeader(http.StatusOK)
				}
			}))
			defer srv.Close()

			dir := t.TempDir()
			file := filepath.Join(dir, "zfallback.prog.abap")
			if err := os.WriteFile(file, []byte(newSrc), 0o600); err != nil {
				t.Fatal(err)
			}

			client := NewClient(srv.URL, "TESTUSER", "secret")
			result, err := client.UpdateFromFileWithOptions(context.Background(), file, "", &DeployFromFileOptions{
				ExpectedSourceHash: SourceHash(oldSrc),
			})
			if err != nil {
				t.Fatalf("UpdateFromFileWithOptions: %v", err)
			}
			if !result.Success {
				t.Fatalf("fallback verification should succeed: %s", result.Message)
			}
			mu.Lock()
			defer mu.Unlock()
			if versionedCalls != 1 || unversionedCalls != 1 {
				t.Fatalf("want 1 versioned attempt and 1 unversioned fallback, got %d and %d", versionedCalls, unversionedCalls)
			}
		})
	}
}

// A genuine silent no-write (even version=active with no-cache returns old source)
// must still fail closed and must not leave stale bytes in the response cache.
func TestUpdateFromFilePostWriteVerificationFailsClosedOnGenuineMismatchAndClearsCache(t *testing.T) {
	const oldSrc = "REPORT zsilent.\nWRITE 'old'.\n"
	const newSrc = "REPORT zsilent.\nWRITE 'new'.\n"

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-CSRF-Token", "TOKEN")
		switch {
		case strings.Contains(r.URL.Path, "/checkruns"):
			_, _ = io.WriteString(w, `<?xml version="1.0" encoding="UTF-8"?><chkl:messages xmlns:chkl="http://www.sap.com/adt/checklist"/>`)
		case r.Method == http.MethodPost && r.URL.Query().Get("_action") == "LOCK":
			_, _ = io.WriteString(w, `<?xml version="1.0" encoding="UTF-8"?><asx:abap xmlns:asx="http://www.sap.com/abapxml" version="1.0"><asx:values><DATA><LOCK_HANDLE>H-1</LOCK_HANDLE><MODIFICATION_SUPPORT>Modification</MODIFICATION_SUPPORT></DATA></asx:values></asx:abap>`)
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/source/main"):
			// Always returns oldSrc (simulating a silent no-write).
			_, _ = io.WriteString(w, oldSrc)
		default:
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	file := filepath.Join(dir, "zsilent.prog.abap")
	if err := os.WriteFile(file, []byte(newSrc), 0o600); err != nil {
		t.Fatal(err)
	}

	client := NewClient(srv.URL, "TESTUSER", "secret", WithCache(time.Minute))
	result, err := client.UpdateFromFileWithOptions(context.Background(), file, "", &DeployFromFileOptions{
		ExpectedSourceHash: SourceHash(oldSrc),
	})
	if err != nil {
		t.Fatalf("UpdateFromFileWithOptions: %v", err)
	}
	if result.Success {
		t.Fatal("genuine silent no-write must fail closed")
	}
	if !strings.Contains(result.Message, "post-write verification differs") {
		t.Fatalf("unexpected message: %s", result.Message)
	}
	if result.VerifiedSourceHash != SourceHash(oldSrc) {
		t.Fatalf("VerifiedSourceHash = %s, want %s", result.VerifiedSourceHash, SourceHash(oldSrc))
	}
	if entries := client.CacheStats().Entries; entries != 0 {
		t.Errorf("cache retained %d entries after post-write mismatch, want 0", entries)
	}
}

func TestWriteSourceAndEditSourcePostWriteVerificationRequestActiveVersion(t *testing.T) {
	const oldSrc = "REPORT zverify.\nWRITE 'old'.\n"
	const newSrc = "REPORT zverify.\nWRITE 'new'.\n"

	makeServer := func(t *testing.T) (*httptest.Server, *string) {
		t.Helper()
		var mu sync.Mutex
		var stored = oldSrc
		var lastVerifyVersion string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			defer mu.Unlock()
			w.Header().Set("X-CSRF-Token", "TOKEN")
			switch {
			case strings.Contains(r.URL.Path, "/checkruns"):
				_, _ = io.WriteString(w, `<?xml version="1.0" encoding="UTF-8"?><chkl:messages xmlns:chkl="http://www.sap.com/adt/checklist"/>`)
			case r.Method == http.MethodPost && r.URL.Query().Get("_action") == "LOCK":
				_, _ = io.WriteString(w, `<?xml version="1.0" encoding="UTF-8"?><asx:abap xmlns:asx="http://www.sap.com/abapxml" version="1.0"><asx:values><DATA><LOCK_HANDLE>H-1</LOCK_HANDLE><MODIFICATION_SUPPORT>Modification</MODIFICATION_SUPPORT></DATA></asx:values></asx:abap>`)
			case r.Method == http.MethodPut && strings.HasSuffix(r.URL.Path, "/source/main"):
				body, _ := io.ReadAll(r.Body)
				stored = string(body)
				w.WriteHeader(http.StatusOK)
			case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/source/main"):
				if r.Header.Get("X-sap-adt-sessiontype") == "stateful" {
					_, _ = io.WriteString(w, oldSrc)
					return
				}
				if v := r.URL.Query().Get("version"); v != "" {
					lastVerifyVersion = v
				}
				if r.URL.Query().Get("version") == "active" {
					_, _ = io.WriteString(w, stored)
					return
				}
				_, _ = io.WriteString(w, oldSrc)
			default:
				w.WriteHeader(http.StatusOK)
			}
		}))
		t.Cleanup(srv.Close)
		return srv, &lastVerifyVersion
	}

	t.Run("WriteSource", func(t *testing.T) {
		srv, verifyVer := makeServer(t)
		client := NewClient(srv.URL, "TESTUSER", "secret")
		res, err := client.WriteSource(context.Background(), "PROG", "ZVERIFY", newSrc, &WriteSourceOptions{
			Mode:               WriteModeUpdate,
			ExpectedSourceHash: SourceHash(oldSrc),
		})
		if err != nil {
			t.Fatalf("WriteSource: %v", err)
		}
		if !res.Success {
			t.Fatalf("WriteSource failed: %s", res.Message)
		}
		if *verifyVer != "active" {
			t.Fatalf("WriteSource verification version = %q, want active", *verifyVer)
		}
	})

	t.Run("EditSource", func(t *testing.T) {
		srv, verifyVer := makeServer(t)
		client := NewClient(srv.URL, "TESTUSER", "secret")
		res, err := client.EditSourceWithOptions(context.Background(), "/sap/bc/adt/programs/programs/ZVERIFY", "'old'", "'new'", &EditSourceOptions{
			SyntaxCheck:        true,
			ExpectedSourceHash: SourceHash(oldSrc),
		})
		if err != nil {
			t.Fatalf("EditSourceWithOptions: %v", err)
		}
		if !res.Success {
			t.Fatalf("EditSourceWithOptions failed: %s", res.Message)
		}
		if *verifyVer != "active" {
			t.Fatalf("EditSource verification version = %q, want active", *verifyVer)
		}
	})
}

func TestSaveToFileBypassesResponseCacheAndSendsNoCache(t *testing.T) {
	var mu sync.Mutex
	current := "CLASS zcl_export DEFINITION PUBLIC. ENDCLASS.\n* v1\n"
	var cacheHeader string
	var hits int

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		hits++
		cacheHeader = r.Header.Get("Cache-Control")
		_, _ = io.WriteString(w, current)
	}))
	defer srv.Close()

	client := NewClient(srv.URL, "TESTUSER", "secret", WithCache(time.Minute))
	dir := t.TempDir()

	// Warm the response cache with v1 using the exact same URL/Accept as SaveToFile.
	if _, err := client.transport.Request(context.Background(), "/sap/bc/adt/oo/classes/zcl_export/source/main", &RequestOptions{
		Method: http.MethodGet,
		Accept: "text/plain",
	}); err != nil {
		t.Fatalf("warm cache: %v", err)
	}

	// Simulate an external update on SAP (e.g. activated outside the local cache).
	mu.Lock()
	current = "CLASS zcl_export DEFINITION PUBLIC. ENDCLASS.\n* v2\n"
	mu.Unlock()

	res, err := client.SaveToFile(context.Background(), ObjectTypeClass, "ZCL_EXPORT", "", dir)
	if err != nil {
		t.Fatalf("SaveToFile: %v", err)
	}
	if !res.Success {
		t.Fatalf("SaveToFile failed: %s", res.Message)
	}
	got, err := os.ReadFile(res.FilePath)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if !strings.Contains(string(got), "* v2") {
		t.Fatalf("SaveToFile returned stale cached source:\n%s", string(got))
	}
	mu.Lock()
	defer mu.Unlock()
	if hits != 2 {
		t.Errorf("upstream hits = %d, want 2 (cache bypassed for SaveToFile)", hits)
	}
	if cacheHeader != "no-cache" {
		t.Errorf("SaveToFile Cache-Control = %q, want no-cache", cacheHeader)
	}
}

func TestResponseCacheDoesNotStoreStaleConcurrentGETAfterWriteInvalidation(t *testing.T) {
	getStarted := make(chan struct{})
	releaseGET := make(chan struct{})
	var mu sync.Mutex
	getCount := 0

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-CSRF-Token", "TOKEN")
		switch r.Method {
		case http.MethodGet:
			mu.Lock()
			getCount++
			n := getCount
			mu.Unlock()
			if n == 1 {
				close(getStarted)
				<-releaseGET
				_, _ = io.WriteString(w, "STALE_PRE_WRITE")
				return
			}
			_, _ = io.WriteString(w, "FRESH_POST_WRITE")
		case http.MethodPut:
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer srv.Close()

	client := NewClient(srv.URL, "TESTUSER", "secret", WithCache(time.Minute))
	// Pre-populate CSRF token so the stateless PUT below does not trigger an
	// unmarked CSRF probe that waits on contextGate while the GET is blocked.
	client.transport.setCSRFToken("TOKEN")
	const path = "/sap/bc/adt/oo/classes/zcl_race/source/main"

	// Start a slow GET before the write.
	getDone := make(chan string, 1)
	go func() {
		resp, err := client.transport.Request(context.Background(), path, &RequestOptions{
			Method: http.MethodGet,
			Accept: "text/plain",
		})
		if err != nil {
			t.Errorf("concurrent GET: %v", err)
			getDone <- ""
			return
		}
		getDone <- string(resp.Body)
	}()

	<-getStarted

	// Perform a write while the GET is in flight; this invalidates the cache.
	if _, err := client.transport.Request(context.Background(), path, &RequestOptions{
		Method: http.MethodPut,
		Body:   []byte("FRESH_POST_WRITE"),
	}); err != nil {
		t.Fatalf("PUT: %v", err)
	}

	// Let the pre-write GET finish and verify it does not poison the cache.
	close(releaseGET)
	if got := <-getDone; got != "STALE_PRE_WRITE" {
		t.Fatalf("first GET = %q, want STALE_PRE_WRITE", got)
	}

	// A follow-up GET must fetch fresh bytes from SAP, not the stale in-flight response.
	resp, err := client.transport.Request(context.Background(), path, &RequestOptions{
		Method: http.MethodGet,
		Accept: "text/plain",
	})
	if err != nil {
		t.Fatalf("post-write GET: %v", err)
	}
	if string(resp.Body) != "FRESH_POST_WRITE" {
		t.Fatalf("post-write GET returned %q, want FRESH_POST_WRITE (in-flight GET poisoned cache)", string(resp.Body))
	}
}

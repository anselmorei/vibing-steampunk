package mcp

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/oisee/vibing-steampunk/pkg/adt"
)

func newRAPTestServer(t *testing.T, handler http.HandlerFunc, configure ...func(*Config)) *Server {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.EqualFold(r.Header.Get("X-CSRF-Token"), "fetch") {
			w.Header().Set("X-CSRF-Token", "MOCK-CSRF")
		}
		handler(w, r)
	}))
	t.Cleanup(ts.Close)
	cfg := &Config{
		BaseURL:            ts.URL,
		Username:           "TESTUSER",
		Password:           "secret",
		Client:             "001",
		Language:           "EN",
		Mode:               "expert",
		InsecureSkipVerify: true,
	}
	for _, fn := range configure {
		fn(cfg)
	}
	s := NewServer(cfg)
	if s == nil {
		t.Fatal("NewServer returned nil")
	}
	return s
}

func TestMCP_GetSource_SummaryAndRaw_ForDCLS_DDLX_TABL_STRU(t *testing.T) {
	// Every source URL is now consistently lowercase with Accept: text/plain; charset=utf-8.
	sources := map[string]string{
		"/sap/bc/adt/acm/dcl/sources/zdemo_dcls/source/main":   "@MappingRole: true\ndefine role zdemo_dcls { grant select on zdemo_entity; }\n",
		"/sap/bc/adt/ddic/ddlx/sources/zdemo_ddlx/source/main": "@Metadata.layer: #CUSTOMER\nannotate entity zdemo_entity with {};\n",
		"/sap/bc/adt/ddic/tables/zdemo_tab/source/main":        "@EndUserText.label : 'T'\ndefine table zdemo_tab { key client : abap.clnt not null; }\n",
		"/sap/bc/adt/ddic/structures/zdemo_str/source/main":    "@EndUserText.label : 'S'\ndefine structure zdemo_str { id : abap.char(10); }\n",
	}

	s := newRAPTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		if src, ok := sources[r.URL.Path]; ok {
			if accept := r.Header.Get("Accept"); !strings.Contains(accept, "text/plain") {
				t.Errorf("GET %s sent Accept=%q, want text/plain", r.URL.Path, accept)
			}
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			_, _ = io.WriteString(w, src)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	})

	cases := []struct {
		objType string
		name    string
		wantURI string
	}{
		{"DCLS", "ZDEMO_DCLS", "/sap/bc/adt/acm/dcl/sources/zdemo_dcls/source/main"},
		{"DDLX", "ZDEMO_DDLX", "/sap/bc/adt/ddic/ddlx/sources/zdemo_ddlx/source/main"},
		{"TABL", "ZDEMO_TAB", "/sap/bc/adt/ddic/tables/zdemo_tab/source/main"},
		{"STRU", "ZDEMO_STR", "/sap/bc/adt/ddic/structures/zdemo_str/source/main"},
	}

	for _, tc := range cases {
		t.Run(tc.objType, func(t *testing.T) {
			wantSrc := sources[tc.wantURI]
			// summary: true -> SHA-256 JSON envelope
			sumRes, err := s.handleGetSource(context.Background(), newRequest(map[string]any{
				"object_type": tc.objType,
				"name":        tc.name,
				"summary":     true,
			}))
			if err != nil || sumRes.IsError {
				t.Fatalf("GetSource(%s, summary=true) failed: err=%v text=%s", tc.objType, err, uploadResultText(sumRes))
			}
			var sum adt.SourceSummary
			if err := json.Unmarshal([]byte(uploadResultText(sumRes)), &sum); err != nil {
				t.Fatalf("unmarshal summary JSON: %v", err)
			}
			if sum.ObjectType != tc.objType || sum.Name != tc.name || sum.SHA256 != adt.SourceSHA256(wantSrc) || sum.SourceHash == "" || sum.URI != tc.wantURI {
				t.Errorf("unexpected summary for %s: %+v", tc.objType, sum)
			}

			// summary: false -> raw text
			rawRes, err := s.handleGetSource(context.Background(), newRequest(map[string]any{
				"object_type":     tc.objType,
				"name":            tc.name,
				"summary":         false,
				"include_context": false,
			}))
			if err != nil || rawRes.IsError {
				t.Fatalf("GetSource(%s, summary=false) failed: err=%v text=%s", tc.objType, err, uploadResultText(rawRes))
			}
			if got := uploadResultText(rawRes); got != wantSrc {
				t.Errorf("raw source mismatch for %s:\ngot:  %q\nwant: %q", tc.objType, got, wantSrc)
			}
		})
	}
}

func TestMCP_CreateObject_SRVB_And_CreatePackage_AbapLanguageVersion(t *testing.T) {
	var mu sync.Mutex
	var srvbBody, pkgBody string

	s := newRAPTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		if r.Method == http.MethodPost {
			mu.Lock()
			switch r.URL.Path {
			case "/sap/bc/adt/businessservices/bindings":
				srvbBody = string(raw)
			case "/sap/bc/adt/packages":
				pkgBody = string(raw)
			}
			mu.Unlock()
			w.WriteHeader(http.StatusCreated)
			return
		}
		w.WriteHeader(http.StatusOK)
	})

	// CreateObject SRVB/SVB with V4 Web API + abap_language_version
	res, err := s.handleCreateObject(context.Background(), newRequest(map[string]any{
		"object_type":           "SRVB/SVB",
		"name":                  "ZAPI_DEMO_O4",
		"description":           "Demo V4 Web API",
		"package_name":          "$TMP",
		"service_definition":    "ZAPI_DEMO",
		"binding_type":          "ODATA",
		"binding_version":       "V4",
		"binding_category":      "1",
		"abap_language_version": "5",
	}))
	if err != nil || res.IsError {
		t.Fatalf("CreateObject(SRVB): err=%v text=%s", err, uploadResultText(res))
	}

	// CreatePackage with abap_language_version="5"
	pkgRes, err := s.handleCreatePackage(context.Background(), newRequest(map[string]any{
		"name":                  "$ZDEMO_CLOUD",
		"description":           "Cloud Package",
		"abap_language_version": "5",
	}))
	if err != nil || pkgRes.IsError {
		t.Fatalf("CreatePackage: err=%v text=%s", err, uploadResultText(pkgRes))
	}

	mu.Lock()
	defer mu.Unlock()
	if srvbBody == "" || pkgBody == "" {
		t.Fatalf("missing POST bodies: srvb=%q pkg=%q", srvbBody, pkgBody)
	}
	for _, want := range []string{
		`adtcore:name="ZAPI_DEMO"`,
		`srvb:category="1"`,
		`srvb:type="ODATA"`,
		`srvb:version="V4"`,
		`adtcore:abapLanguageVersion="5"`,
	} {
		if !strings.Contains(srvbBody, want) {
			t.Errorf("SRVB POST body missing %q:\n%s", want, srvbBody)
		}
	}
	if !strings.Contains(pkgBody, `adtcore:abapLanguageVersion="5"`) {
		t.Errorf("Package POST body missing abapLanguageVersion:\n%s", pkgBody)
	}
}

func TestMCP_CreateTable_RawDDLSource_And_Safety(t *testing.T) {
	const draftDDL = "@EndUserText.label : 'Draft'\n@AbapCatalog.tableCategory : #TRANSPARENT\ndefine table zdemo_draft {\n  key client : abap.clnt not null;\n  %admin : include sych_bdl_draft_admin_inc;\n}\n"
	var putBody, postBody string
	var calls int
	s := newRAPTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		raw, _ := io.ReadAll(r.Body)
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/sap/bc/adt/ddic/tables":
			postBody = string(raw)
			w.WriteHeader(http.StatusCreated)
		case r.Method == http.MethodPost && r.URL.Query().Get("_action") == "LOCK":
			w.Header().Set("Content-Type", "application/vnd.sap.as+xml")
			_, _ = io.WriteString(w, fakeLockResult)
		case r.Method == http.MethodPut && strings.HasSuffix(r.URL.Path, "/source/main"):
			putBody = string(raw)
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusOK)
		}
	})

	res, err := s.handleCreateTable(context.Background(), newRequest(map[string]any{
		"name":                  "ZDEMO_DRAFT",
		"description":           "Draft",
		"package":               "$TMP",
		"ddl_source":            draftDDL,
		"abap_language_version": "5",
	}))
	if err != nil || res.IsError {
		t.Fatalf("CreateTable(ddl_source): err=%v text=%s", err, uploadResultText(res))
	}
	if putBody != draftDDL {
		t.Errorf("PUT DDL mismatch:\ngot:  %q\nwant: %q", putBody, draftDDL)
	}
	if !strings.Contains(postBody, `adtcore:abapLanguageVersion="5"`) {
		t.Errorf("expected abapLanguageVersion in CreateTable XML:\n%s", postBody)
	}
	if !strings.Contains(uploadResultText(res), `"ddl_source": true`) {
		t.Errorf("expected ddl_source:true in response: %s", uploadResultText(res))
	}

	// Refused under --read-only (0 SAP calls)
	roCalls := 0
	ro := newRAPTestServer(t, func(w http.ResponseWriter, _ *http.Request) { roCalls++; w.WriteHeader(http.StatusOK) }, func(c *Config) { c.ReadOnly = true })
	roRes, _ := ro.handleCreateTable(context.Background(), newRequest(map[string]any{
		"name": "ZDEMO_DRAFT", "description": "Draft", "package": "$TMP", "ddl_source": draftDDL,
	}))
	if !roRes.IsError || roCalls != 0 {
		t.Fatalf("read-only CreateTable(ddl_source): isErr=%v calls=%d text=%s", roRes.IsError, roCalls, uploadResultText(roRes))
	}

	// Refused under --allowed-packages (0 SAP calls)
	pkgCalls := 0
	pkgSrv := newRAPTestServer(t, func(w http.ResponseWriter, _ *http.Request) { pkgCalls++; w.WriteHeader(http.StatusOK) }, func(c *Config) { c.AllowedPackages = []string{"ZALLOWED*"} })
	pkgRes, _ := pkgSrv.handleCreateTable(context.Background(), newRequest(map[string]any{
		"name": "ZDEMO_DRAFT", "description": "Draft", "package": "$TMP", "ddl_source": draftDDL,
	}))
	if !pkgRes.IsError || pkgCalls != 0 {
		t.Fatalf("allowed-packages CreateTable(ddl_source): isErr=%v calls=%d text=%s", pkgRes.IsError, pkgCalls, uploadResultText(pkgRes))
	}

	// Refused when combining ddl_source with fields or client_dependent
	badCombo, _ := s.handleCreateTable(context.Background(), newRequest(map[string]any{
		"name": "ZDEMO_DRAFT", "description": "Draft", "package": "$TMP", "ddl_source": draftDDL, "client_dependent": false,
	}))
	if !badCombo.IsError {
		t.Fatalf("expected error combining ddl_source + client_dependent, got: %s", uploadResultText(badCombo))
	}
}

func TestMCP_ExportAndDeploy_DCLS_DDLX_TABL_STRU(t *testing.T) {
	dir := t.TempDir()
	exists := map[string]bool{}
	stored := map[string]string{
		"/sap/bc/adt/acm/dcl/sources/zdemo_dcls/source/main":   "@EndUserText.label: 'DCL'\ndefine role zdemo_dcls { grant select on zdemo_entity; }\n",
		"/sap/bc/adt/ddic/ddlx/sources/zdemo_ddlx/source/main": "@Metadata.layer: #CUSTOMER\nannotate entity zdemo_entity with {};\n",
		"/sap/bc/adt/ddic/tables/zdemo_tab/source/main":        "@EndUserText.label: 'Tab'\ndefine table zdemo_tab { key client : abap.clnt not null; }\n",
		"/sap/bc/adt/ddic/structures/zdemo_str/source/main":    "@EndUserText.label: 'Str'\ndefine structure zdemo_str { id : abap.char(10); }\n",
	}

	var mu sync.Mutex
	s := newRAPTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/source/main"):
			if body, ok := stored[r.URL.Path]; ok {
				_, _ = io.WriteString(w, body)
				return
			}
			w.WriteHeader(http.StatusNotFound)
		case r.Method == http.MethodGet && (strings.HasPrefix(r.URL.Path, "/sap/bc/adt/acm/dcl/sources/") ||
			strings.HasPrefix(r.URL.Path, "/sap/bc/adt/ddic/ddlx/sources/") ||
			strings.HasPrefix(r.URL.Path, "/sap/bc/adt/ddic/tables/") ||
			strings.HasPrefix(r.URL.Path, "/sap/bc/adt/ddic/structures/")):
			if !exists[r.URL.Path] {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodPost && strings.Contains(r.URL.Path, "/checkruns"):
			w.Header().Set("Content-Type", "application/vnd.sap.adt.checkmessages+xml")
			_, _ = io.WriteString(w, `<?xml version="1.0" encoding="utf-8"?><chkrun:checkRunReports xmlns:chkrun="http://www.sap.com/adt/checkrun"><chkrun:checkReport><chkrun:checkMessageList/></chkrun:checkReport></chkrun:checkRunReports>`)
		case r.Method == http.MethodPost && r.URL.Query().Get("_action") == "LOCK":
			w.Header().Set("Content-Type", "application/vnd.sap.as+xml")
			_, _ = io.WriteString(w, fakeLockResult)
		case r.Method == http.MethodPost && (r.URL.Path == "/sap/bc/adt/acm/dcl/sources" ||
			r.URL.Path == "/sap/bc/adt/ddic/ddlx/sources" ||
			r.URL.Path == "/sap/bc/adt/ddic/tables" ||
			r.URL.Path == "/sap/bc/adt/ddic/structures"):
			w.WriteHeader(http.StatusCreated)
		case r.Method == http.MethodPut && strings.HasSuffix(r.URL.Path, "/source/main"):
			stored[r.URL.Path] = string(raw)
			exists[strings.TrimSuffix(r.URL.Path, "/source/main")] = true
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusOK)
		}
	})

	for _, tc := range []struct {
		typ  string
		name string
		file string
	}{
		{"DCLS", "ZDEMO_DCLS", "zdemo_dcls.dcls.asdcls"},
		{"DDLX", "ZDEMO_DDLX", "zdemo_ddlx.ddlx.asddlxs"},
		{"TABL", "ZDEMO_TAB", "zdemo_tab.tabl.astablds"},
		{"STRU", "ZDEMO_STR", "zdemo_str.stru.asstruds"},
	} {
		// 1. Export SAP -> file
		res, err := s.handleSaveToFile(context.Background(), newRequest(map[string]any{
			"object_type": tc.typ,
			"object_name": tc.name,
			"output_dir":  dir,
		}))
		if err != nil || res.IsError {
			t.Fatalf("ExportToFile(%s): err=%v text=%s", tc.typ, err, uploadResultText(res))
		}
		p := filepath.Join(dir, tc.file)
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("expected exported file %s: %v", p, err)
		}

		// 2. Deploy file -> SAP via handleDeployFromFile (404 -> create -> lock -> PUT -> unlock -> activate)
		depRes, err := s.handleDeployFromFile(context.Background(), newRequest(map[string]any{
			"file_path":    p,
			"package_name": "$TMP",
		}))
		if err != nil || depRes.IsError {
			t.Fatalf("DeployFromFile(%s): err=%v text=%s", tc.file, err, uploadResultText(depRes))
		}
		if !strings.Contains(uploadResultText(depRes), `"success": true`) || !strings.Contains(uploadResultText(depRes), `"created": true`) {
			t.Errorf("DeployFromFile(%s) did not report created+success:\n%s", tc.file, uploadResultText(depRes))
		}
	}
}

func TestMCP_FocusedModeIncludesDeployFromFileAndCreateObject(t *testing.T) {
	focused := serverForMode(t, "focused").mcpServer.ListTools()
	for _, want := range []string{"DeployFromFile", "ImportFromFile", "ExportToFile", "CreateObject", "CreatePackage", "CreateTable", "GetSource", "WriteSource"} {
		if _, ok := focused[want]; !ok {
			t.Errorf("focused mode missing expected tool %q", want)
		}
	}
}

func TestMCP_ToolsListAdvertisesNewTypes(t *testing.T) {
	s := serverForMode(t, "expert")
	tools := s.mcpServer.ListTools()
	checks := map[string][]string{
		"GetSource":      {"DCLS", "DDLX", "TABL", "STRU", "SRVB"},
		"CreateObject":   {"DCLS/DL", "DDLX/EX", "TABL/DT", "TABL/DS", "SRVB/SVB", "binding_type", "abap_language_version"},
		"CreatePackage":  {"abap_language_version"},
		"CreateTable":    {"ddl_source", "abap_language_version"},
		"WriteSource":    {"DCLS", "DDLX", "TABL", "STRU", "SRVB"},
		"UpdateSource":   {"DCLS", "DDLX", "TABL", "STRU"},
		"DeployFromFile": {".dcls.asdcls", ".ddlx.asddlxs", ".tabl.astablds", ".stru.asstruds"},
		"ExportToFile":   {"DCLS", "DDLX", "TABL", "STRU"},
	}
	for toolName, tokens := range checks {
		st, ok := tools[toolName]
		if !ok {
			t.Fatalf("tool %s not registered", toolName)
		}
		raw, _ := json.Marshal(st.Tool)
		text := string(raw)
		for _, tok := range tokens {
			if !strings.Contains(text, tok) {
				t.Errorf("tool %s schema missing %q", toolName, tok)
			}
		}
	}
}

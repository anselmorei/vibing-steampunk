package mcp

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func TestZeeModeAllowlistMatchesRegisteredTools(t *testing.T) {
	srv := serverForMode(t, "zee")
	gotList := toolNames(srv)
	got := make(map[string]bool, len(gotList))
	for _, n := range gotList {
		got[n] = true
	}

	want := zeeToolSet()
	var missing []string
	for name := range want {
		if !got[name] {
			missing = append(missing, name)
		}
	}
	var extra []string
	for name := range got {
		if !want[name] {
			extra = append(extra, name)
		}
	}
	sort.Strings(missing)
	sort.Strings(extra)

	if len(missing) > 0 {
		t.Errorf("zeeToolSet() names tools that failed to register: %s", strings.Join(missing, ", "))
	}
	if len(extra) > 0 {
		t.Errorf("--mode zee registered unexpected tools outside zeeToolSet(): %s", strings.Join(extra, ", "))
	}
	if len(gotList) != 82 {
		t.Errorf("--mode zee registered %d tools, want 82", len(gotList))
	}
}

func TestZeeModeExcludesRouterAndZADTVSP(t *testing.T) {
	srv := serverForMode(t, "zee")
	got := make(map[string]bool)
	for _, n := range toolNames(srv) {
		got[n] = true
	}

	forbidden := []string{
		// Universal router
		"SAP",
		// ZADT_VSP WebSocket / RFC-proxy / installer
		"CallRFC",
		"MoveObject",
		"GetAbapHelp",
		"InstallZADTVSP",
		// ZADT_VSP abapGit
		"GitTypes",
		"GitExport",
		// ZADT_VSP AMDP WebSocket
		"AMDPDebuggerStart",
		"AMDPDebuggerResume",
		"AMDPDebuggerStop",
		"AMDPDebuggerStep",
		"AMDPGetVariables",
		"AMDPSetBreakpoint",
		"AMDPGetBreakpoints",
		// ZADT_VSP Report / Spool / arbitrary execution
		"RunReport",
		"RunReportAsync",
		"GetAsyncResult",
		"GetVariants",
		"GetTextElements",
		"SetTextElements",
		"ExecuteABAP",
		"RunClass",
		// Stepper & manual locks
		"DebuggerStep",
		"LockObject",
		"UnlockObject",
		// Dropped gCTS
		"GctsListRepositories",
		"GctsGetRepository",
		"GctsCreateRepository",
		"GctsDeleteRepository",
		"GctsCloneRepository",
		"GctsPull",
		"GctsCommit",
		"GctsListBranches",
		"GctsSwitchBranch",
		"GctsGetHistory",
	}

	for _, name := range forbidden {
		if got[name] {
			t.Errorf("--mode zee must NOT register %q", name)
		}
	}
}

func TestZeeModeIncludesCollabReadToolsAndZeeRequiredTools(t *testing.T) {
	srv := serverForMode(t, "zee")
	got := make(map[string]bool)
	for _, n := range toolNames(srv) {
		got[n] = true
	}

	// All 26 Collab VSP_READ_TOOLS that exist in vsp's registry
	// (WhereUsed, GetDomain, GetDataElement are Collab-side aliases not registered in vsp).
	collabVspReadTools := []string{
		"SearchObject", "GetSource", "GetProgram", "GetFunction", "GetInclude",
		"GetFunctionGroup", "GetClassInfo", "GetObjectStructure", "GetTable",
		"GetTableContents", "GetRevisions", "GetRevisionSource", "CompareVersions",
		"GetCallGraph", "GetPackage", "GetTransaction", "ListDumps", "GetDump",
		"GetApplicationLog", "ListTraces", "GetTrace", "ListTraceRequests",
		"GetSQLTraceState", "ListSQLTraces", "RunQuery", "GetMessages",
	}

	// Zee hooks, agents, clean-core additions, pure-ADT abapGit, UI5, and ADT-native AMDP.
	zeeRequired := []string{
		// deploy-sap / deployer / builder / mcp-routing
		"DeployFromFile", "ImportFromFile", "ExportToFile",
		"CreateObject", "CreateTable", "CreateTestInclude",
		"UpdateSource", "UpdateClassInclude", "EditSource",
		"Activate", "ActivateMultiple", "DeleteObject", "GetInactiveObjects",
		"SyntaxCheck", "RunATCCheck", "GetCheckRunResults",
		"RunUnitTests", "GetCodeCoverage", "GetAPIReleaseState",
		"PublishServiceBinding", "UnpublishServiceBinding",
		"GetClassInclude", "GrepPackages", "FindReferences", "GetCallersOf",
		// sap-trace / sap-flight / system
		"GetSystemInfo", "GetConnectionInfo",
		"CreateTraceRequest", "DeleteTraceRequest", "DeleteTrace",
		"SetBreakpoint", "GetBreakpoints", "DeleteBreakpoint",
		"DebuggerListen", "DebuggerAttach", "DebuggerDetach",
		"DebuggerGetStack", "DebuggerGetVariables",
		// Transports
		"ListTransports", "GetTransport", "GetUserTransports",
		"GetTransportInfo", "ReleaseTransport",
		// Pure-ADT abapGit
		"DeployZip", "ListDependencies",
		// UI5 / Fiori BSP
		"UI5ListApps", "UI5GetApp", "UI5GetFileContent",
		"UI5UploadFile", "UI5DeleteFile", "UI5CreateApp", "UI5DeleteApp",
		// ADT-native AMDP
		"AMDPADTStart", "AMDPADTSetBreakpoint", "AMDPADTAwait", "AMDPADTStop",
	}

	for _, name := range append(collabVspReadTools, zeeRequired...) {
		if !got[name] {
			t.Errorf("--mode zee is missing required tool %q", name)
		}
	}
}

func TestZeeOnlyAMDPADTToolsAbsentInOtherModes(t *testing.T) {
	zeeOnly := []string{"AMDPADTStart", "AMDPADTSetBreakpoint", "AMDPADTAwait", "AMDPADTStop"}
	for _, mode := range []string{"hyperfocused", "focused", "expert"} {
		got := make(map[string]bool)
		for _, n := range toolNames(serverForMode(t, mode)) {
			got[n] = true
		}
		for _, name := range zeeOnly {
			if got[name] {
				t.Errorf("mode %q must not register Zee-only tool %q", mode, name)
			}
		}
	}
}

func TestZeeModeHonorsDisabledGroups(t *testing.T) {
	cases := []struct {
		name   string
		groups string
		hidden []string
		kept   []string
	}{
		{
			name:   "D hides all ABAP debugger, breakpoint, and AMDPADT tools",
			groups: "D",
			hidden: []string{
				"SetBreakpoint", "GetBreakpoints", "DeleteBreakpoint",
				"DebuggerListen", "DebuggerAttach", "DebuggerDetach",
				"DebuggerGetStack", "DebuggerGetVariables",
				"AMDPADTStart", "AMDPADTSetBreakpoint", "AMDPADTAwait", "AMDPADTStop",
			},
			kept: []string{"GetSource", "GetApplicationLog", "RunUnitTests", "UI5ListApps"},
		},
		{
			name:   "H hides AMDPADT tools while keeping ABAP debugger tools",
			groups: "H",
			hidden: []string{"AMDPADTStart", "AMDPADTSetBreakpoint", "AMDPADTAwait", "AMDPADTStop"},
			kept:   []string{"SetBreakpoint", "DebuggerListen", "GetSource"},
		},
		{
			name:   "5 hides all UI5 read and write tools",
			groups: "5",
			hidden: []string{
				"UI5ListApps", "UI5GetApp", "UI5GetFileContent",
				"UI5UploadFile", "UI5DeleteFile", "UI5CreateApp", "UI5DeleteApp",
			},
			kept: []string{"GetSource", "GetApplicationLog"},
		},
		{
			name:   "U hides all UI5 read and write tools",
			groups: "U",
			hidden: []string{
				"UI5ListApps", "UI5GetApp", "UI5GetFileContent",
				"UI5UploadFile", "UI5DeleteFile", "UI5CreateApp", "UI5DeleteApp",
			},
			kept: []string{"GetSource", "GetApplicationLog"},
		},
		{
			name:   "T hides unit tests, ATC, and code coverage",
			groups: "T",
			hidden: []string{"RunUnitTests", "RunATCCheck", "GetCodeCoverage"},
			kept:   []string{"GetSource", "SyntaxCheck"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := NewServer(&Config{
				BaseURL:        "https://example.invalid",
				Username:       "tester",
				Password:       "unused",
				Client:         "000",
				Language:       "EN",
				Mode:           "zee",
				DisabledGroups: tc.groups,
			})
			got := make(map[string]bool)
			for _, n := range toolNames(srv) {
				got[n] = true
			}
			for _, hidden := range tc.hidden {
				if got[hidden] {
					t.Errorf("--mode zee --disabled-groups %s should hide %q", tc.groups, hidden)
				}
			}
			for _, kept := range tc.kept {
				if !got[kept] {
					t.Errorf("--mode zee --disabled-groups %s should keep %q", tc.groups, kept)
				}
			}
		})
	}
}

func TestZeeModeCannotBeWidenedByToolsConfig(t *testing.T) {
	srv := NewServer(&Config{
		BaseURL:  "https://example.invalid",
		Username: "tester",
		Password: "unused",
		Client:   "000",
		Language: "EN",
		Mode:     "zee",
		ToolsConfig: map[string]bool{
			"SAP":               true,
			"CallRFC":           true,
			"GetAbapHelp":       true,
			"RunReport":         true,
			"AMDPDebuggerStart": true,
			"GetSource":         false, // narrowing must still work
		},
	})
	got := make(map[string]bool)
	for _, n := range toolNames(srv) {
		got[n] = true
	}
	for _, forbidden := range []string{"SAP", "CallRFC", "GetAbapHelp", "RunReport", "AMDPDebuggerStart"} {
		if got[forbidden] {
			t.Errorf("--mode zee must not be widened by .vsp.json ToolsConfig[%q]=true", forbidden)
		}
	}
	if got["GetSource"] {
		t.Errorf("--mode zee should still allow .vsp.json ToolsConfig[GetSource]=false narrowing")
	}
}

func TestAMDPADTReadOnlyAndIdleStop(t *testing.T) {
	var hits atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer ts.Close()

	srv := NewServer(&Config{
		BaseURL:  ts.URL,
		Username: "tester",
		Password: "unused",
		Client:   "000",
		Language: "EN",
		Mode:     "zee",
		ReadOnly: true,
	})

	for _, tc := range []struct {
		name string
		fn   func(context.Context, map[string]any) (string, bool)
		args map[string]any
	}{
		{
			name: "AMDPADTStart",
			fn: func(ctx context.Context, args map[string]any) (string, bool) {
				res, err := srv.handleAMDPADTStart(ctx, newRequest(args))
				if err != nil {
					t.Fatalf("AMDPADTStart unexpected err: %v", err)
				}
				return resultText(res), res.IsError
			},
			args: map[string]any{},
		},
		{
			name: "AMDPADTSetBreakpoint",
			fn: func(ctx context.Context, args map[string]any) (string, bool) {
				res, err := srv.handleAMDPADTSetBreakpoint(ctx, newRequest(args))
				if err != nil {
					t.Fatalf("AMDPADTSetBreakpoint unexpected err: %v", err)
				}
				return resultText(res), res.IsError
			},
			args: map[string]any{"class": "ZCL_AMDP", "line": float64(42)},
		},
		{
			name: "AMDPADTAwait",
			fn: func(ctx context.Context, args map[string]any) (string, bool) {
				res, err := srv.handleAMDPADTAwait(ctx, newRequest(args))
				if err != nil {
					t.Fatalf("AMDPADTAwait unexpected err: %v", err)
				}
				return resultText(res), res.IsError
			},
			args: map[string]any{},
		},
		{
			name: "AMDPADTStop",
			fn: func(ctx context.Context, args map[string]any) (string, bool) {
				res, err := srv.handleAMDPADTStop(ctx, newRequest(args))
				if err != nil {
					t.Fatalf("AMDPADTStop unexpected err: %v", err)
				}
				return resultText(res), res.IsError
			},
			args: map[string]any{},
		},
	} {
		text, isErr := tc.fn(t.Context(), tc.args)
		if !isErr || !strings.Contains(text, "blocked by safety configuration") {
			t.Errorf("%s under --read-only: got isError=%v text=%q, want safety block", tc.name, isErr, text)
		}
	}

	// Writable server: idle AMDPADTStop answers cleanly without dialing SAP.
	writableSrv := NewServer(&Config{
		BaseURL:  ts.URL,
		Username: "tester",
		Password: "unused",
		Client:   "000",
		Language: "EN",
		Mode:     "zee",
	})
	stopRes, err := writableSrv.handleAMDPADTStop(t.Context(), newRequest(map[string]any{}))
	if err != nil {
		t.Fatalf("AMDPADTStop unexpected err: %v", err)
	}
	if stopRes.IsError || !strings.Contains(resultText(stopRes), "No AMDP debug session is open") {
		t.Errorf("AMDPADTStop when idle: got isError=%v text=%q", stopRes.IsError, resultText(stopRes))
	}
	if hits.Load() != 0 {
		t.Errorf("refused/idle AMDPADT calls contacted SAP %d time(s)", hits.Load())
	}
}

func TestAMDPADTClassValidationMaxEventsHintsAndSessionLifecycle(t *testing.T) {
	var mu sync.Mutex
	var lastBPBody string
	var resumeHits atomic.Int32
	var terminateHits atomic.Int32

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.EqualFold(r.Header.Get("X-CSRF-Token"), "fetch") {
			w.Header().Set("X-CSRF-Token", "FAKE-CSRF")
			w.WriteHeader(http.StatusOK)
			return
		}
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/sap/bc/adt/amdp/debugger/main":
			w.Header().Set("Location", "/sap/bc/adt/amdp/debugger/main/MAIN123")
			w.Header().Set("Content-Type", "application/xml")
			_, _ = w.Write([]byte(`<params><parameter key="HANA_SESSION_ID" value="hana:30015:42"/></params>`))
		case r.Method == http.MethodPost && r.URL.Path == "/sap/bc/adt/amdp/debugger/main/MAIN123/breakpoints":
			b, _ := io.ReadAll(r.Body)
			mu.Lock()
			lastBPBody = string(b)
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodGet && r.URL.Path == "/sap/bc/adt/amdp/debugger/main/MAIN123":
			resumeHits.Add(1)
			w.Header().Set("Content-Type", "application/xml")
			_, _ = w.Write([]byte(`<responses><mainResponse kind="SYNC_BREAKPOINTS"/></responses>`))
		case r.Method == http.MethodDelete && r.URL.Path == "/sap/bc/adt/amdp/debugger/main/MAIN123":
			terminateHits.Add(1)
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodPost && r.URL.Path == "/sap/bc/adt/debugger":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`<dbg:attach/>`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer ts.Close()

	srv := NewServer(&Config{
		BaseURL:  ts.URL,
		Username: "tester",
		Password: "unused",
		Client:   "001",
		Language: "EN",
		Mode:     "zee",
	})
	defer srv.closeDebugSession(t.Context())

	// 1. Start in --mode zee emits standalone tool names, never blocked SAP sub-actions.
	startRes, err := srv.handleAMDPADTStart(t.Context(), newRequest(map[string]any{}))
	if err != nil {
		t.Fatalf("AMDPADTStart err: %v", err)
	}
	if startRes.IsError {
		t.Fatalf("AMDPADTStart failed: %s", resultText(startRes))
	}
	startText := resultText(startRes)
	if !strings.Contains(startText, "AMDPADTSetBreakpoint") || !strings.Contains(startText, "AMDPADTAwait") {
		t.Errorf("AMDPADTStart in --mode zee should name standalone tools, got: %q", startText)
	}
	if strings.Contains(startText, "AMDP_ADT_BREAKPOINT") || strings.Contains(startText, "AMDP_ADT_AWAIT") {
		t.Errorf("AMDPADTStart in --mode zee must not name blocked SAP sub-actions, got: %q", startText)
	}

	// 2. Class validation rejects traversal, bad slashes, whitespace, and control chars.
	for _, bad := range []string{"..", "../zcl_evil", "ZCL_A/B", "ZCL A", "ZCL_A\nB", "/TOO_LONG_NAMESPACE/CL_X", "123BAD"} {
		res, err := srv.handleAMDPADTSetBreakpoint(t.Context(), newRequest(map[string]any{"class": bad, "line": float64(10)}))
		if err != nil {
			t.Fatalf("AMDPADTSetBreakpoint(%q) unexpected err: %v", bad, err)
		}
		if !res.IsError || !strings.Contains(resultText(res), "invalid ABAP class name") {
			t.Errorf("AMDPADTSetBreakpoint(%q): got isError=%v text=%q, want invalid ABAP class name error", bad, res.IsError, resultText(res))
		}
	}

	// 3. Namespaced class /NS/CL_TEST is accepted, URL-escaped in URI, and uses zee hint text.
	bpRes, err := srv.handleAMDPADTSetBreakpoint(t.Context(), newRequest(map[string]any{"class": "/ns/cl_test", "line": float64(42)}))
	if err != nil {
		t.Fatalf("AMDPADTSetBreakpoint(/ns/cl_test) err: %v", err)
	}
	if bpRes.IsError {
		t.Fatalf("AMDPADTSetBreakpoint(/ns/cl_test) failed: %s", resultText(bpRes))
	}
	bpText := resultText(bpRes)
	if !strings.Contains(bpText, "AMDPADTAwait") || strings.Contains(bpText, "AMDP_ADT_AWAIT") {
		t.Errorf("AMDPADTSetBreakpoint in --mode zee hint mismatch: %q", bpText)
	}
	mu.Lock()
	gotBody := lastBPBody
	mu.Unlock()
	if !strings.Contains(gotBody, "/sap/bc/adt/oo/classes/%2Fns%2Fcl_test/source/main#start=42") {
		t.Errorf("expected URL-escaped namespaced class URI in breakpoint body, got: %s", gotBody)
	}

	// 4. max_events=1000000 is capped at 100.
	awaitRes, err := srv.handleAMDPADTAwait(t.Context(), newRequest(map[string]any{"max_events": float64(1000000)}))
	if err != nil {
		t.Fatalf("AMDPADTAwait err: %v", err)
	}
	if !awaitRes.IsError || !strings.Contains(resultText(awaitRes), "within 100 answers") {
		t.Errorf("AMDPADTAwait(max_events=1000000): got isError=%v text=%q, want cap at 100", awaitRes.IsError, resultText(awaitRes))
	}
	if got := resumeHits.Load(); got != 100 {
		t.Errorf("AMDPADTAwait(max_events=1000000) polled %d times, want 100", got)
	}

	// 5. AMDPADTStop terminates AMDP and closes s.debugSess when no ABAP debuggee is engaged.
	stopRes, err := srv.handleAMDPADTStop(t.Context(), newRequest(map[string]any{}))
	if err != nil {
		t.Fatalf("AMDPADTStop err: %v", err)
	}
	if stopRes.IsError {
		t.Fatalf("AMDPADTStop failed: %s", resultText(stopRes))
	}
	if terminateHits.Load() != 1 {
		t.Errorf("expected 1 AMDPTerminate call, got %d", terminateHits.Load())
	}
	srv.debugMu.Lock()
	sessAfterStop := srv.debugSess
	srv.debugMu.Unlock()
	if sessAfterStop != nil {
		t.Errorf("AMDPADTStop should close unengaged s.debugSess, but s.debugSess is still non-nil")
	}

	// 6. When an ABAP debuggee IS engaged on s.debugSess, AMDPADTStop keeps s.debugSess alive.
	startRes2, err := srv.handleAMDPADTStart(t.Context(), newRequest(map[string]any{}))
	if err != nil || startRes2.IsError {
		t.Fatalf("second AMDPADTStart failed: err=%v text=%q", err, resultText(startRes2))
	}
	srv.debugMu.Lock()
	sess := srv.debugSess
	srv.debugMu.Unlock()
	if _, err := sess.dbg.ADTAttach(t.Context(), "DBG1", "tester"); err != nil {
		t.Fatalf("ADTAttach err: %v", err)
	}
	stopRes2, err := srv.handleAMDPADTStop(t.Context(), newRequest(map[string]any{}))
	if err != nil || stopRes2.IsError {
		t.Fatalf("AMDPADTStop with engaged ABAP session failed: err=%v text=%q", err, resultText(stopRes2))
	}
	srv.debugMu.Lock()
	stillOpen := srv.debugSess != nil
	srv.debugMu.Unlock()
	if !stillOpen {
		t.Errorf("AMDPADTStop must preserve s.debugSess while an ABAP debuggee is engaged")
	}

	// 7. Non-zee mode keeps legacy SAP sub-action names in guidance text.
	hfSrv := NewServer(&Config{
		BaseURL:  ts.URL,
		Username: "tester",
		Password: "unused",
		Client:   "001",
		Language: "EN",
		Mode:     "hyperfocused",
	})
	defer hfSrv.closeDebugSession(t.Context())
	hfStart, _, err := hfSrv.routeAMDPADTAction(t.Context(), "debug", "AMDP_ADT_START", "", map[string]any{})
	if err != nil || hfStart.IsError {
		t.Fatalf("hyperfocused AMDP_ADT_START failed: err=%v text=%q", err, resultText(hfStart))
	}
	if !strings.Contains(resultText(hfStart), "AMDP_ADT_BREAKPOINT") || !strings.Contains(resultText(hfStart), "AMDP_ADT_AWAIT") {
		t.Errorf("hyperfocused AMDP_ADT_START should keep legacy sub-action hints, got: %q", resultText(hfStart))
	}
	hfBP, _, err := hfSrv.routeAMDPADTAction(t.Context(), "debug", "AMDP_ADT_BREAKPOINT", "", map[string]any{"class": "ZCL_AMDP", "line": float64(12)})
	if err != nil || hfBP.IsError {
		t.Fatalf("hyperfocused AMDP_ADT_BREAKPOINT failed: err=%v text=%q", err, resultText(hfBP))
	}
	if !strings.Contains(resultText(hfBP), "AMDP_ADT_AWAIT") {
		t.Errorf("hyperfocused AMDP_ADT_BREAKPOINT should keep legacy sub-action hint, got: %q", resultText(hfBP))
	}
}

func TestZeeModeDebuggerNeverDialsRFC(t *testing.T) {
	gw := newFakeRFCGateway(t)
	dir := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	t.Chdir(dir)

	baseURL := "https://zee-rfc-guard.invalid"
	conf := fmt.Sprintf(`{"systems": {"own": {"url": %q, "client": "001", "rfc_host": "127.0.0.1", "rfc_sysnr": "00", "rfc_port": %d}}}`, baseURL, gw.port)
	if err := os.WriteFile(filepath.Join(dir, ".vsp.json"), []byte(conf), 0o600); err != nil {
		t.Fatal(err)
	}

	srv := NewServer(&Config{
		BaseURL:  baseURL,
		Username: "tester",
		Password: "unused",
		Client:   "001",
		Language: "EN",
		Mode:     "zee",
	})
	defer srv.closeDebugSession(t.Context())

	sess, err := srv.debugger(t.Context())
	if err != nil {
		t.Fatalf("debugger in --mode zee: %v", err)
	}
	if sess.route != "https" || sess.conn != nil {
		t.Fatalf("want pure ADT HTTPS debug session in --mode zee, got route=%q conn=%v", sess.route, sess.conn)
	}
	if dials := gw.dials.Load(); dials != 0 {
		t.Errorf("--mode zee debugger dialed RFC gateway %d time(s), want 0", dials)
	}
}

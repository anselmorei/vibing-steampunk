package adt

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

const (
	fugrMainIncludePath = "/sap/bc/adt/programs/includes/SAPLZFG"
	fugrMainGroupPath   = "/sap/bc/adt/functions/groups/ZFG"
)

// fugrMainSAP serves SAPLZFG only through its function group, as systems do
// whose /programs/includes does not expose a function group main program.
type fugrMainSAP struct {
	mu      sync.Mutex
	source  string
	touched []string // method + path of every request that addressed SAPLZFG
	putPath string
	lockURL string
	actBody string
}

func (s *fugrMainSAP) route(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	// ADT paths are case-insensitive; some builders lower-case the name.
	upper := strings.ToUpper(r.URL.Path)
	if strings.Contains(upper, "SAPLZFG") || strings.Contains(upper, "/FUNCTIONS/GROUPS/") {
		s.touched = append(s.touched, r.Method+" "+upper)
	}
	switch {
	case strings.HasPrefix(upper, strings.ToUpper(fugrMainIncludePath)):
		w.WriteHeader(http.StatusNotFound)
	case strings.Contains(r.URL.Path, "/checkruns"):
		w.Header().Set("Content-Type", "application/vnd.sap.adt.checkmessages+xml")
		_, _ = io.WriteString(w, testEmptyCheckXML)
	case r.Method == http.MethodPost && r.URL.Query().Get("_action") == "LOCK":
		s.lockURL = r.URL.Path
		w.Header().Set("Content-Type", "application/vnd.sap.as+xml")
		_, _ = io.WriteString(w, testLockXML)
	case r.Method == http.MethodGet && r.URL.Path == fugrMainGroupPath+"/source/main":
		w.Header().Set("Content-Type", "text/plain")
		_, _ = io.WriteString(w, s.source)
	case r.Method == http.MethodPut && r.URL.Path == fugrMainGroupPath+"/source/main":
		b, _ := io.ReadAll(r.Body)
		s.source = string(b)
		s.putPath = r.URL.Path
		w.WriteHeader(http.StatusOK)
	case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/sap/bc/adt/activation"):
		b, _ := io.ReadAll(r.Body)
		s.actBody = string(b)
		w.WriteHeader(http.StatusOK)
	default:
		w.WriteHeader(http.StatusOK)
	}
}

func (s *fugrMainSAP) mutatedIncludeURL() bool {
	for _, c := range s.touched {
		if strings.Contains(c, strings.ToUpper(fugrMainIncludePath)) && !strings.HasPrefix(c, http.MethodGet) {
			return true
		}
	}
	return false
}

// E3: upsert with expected_source_hash on SAPL<fugr> must probe, lock, write,
// activate and verify through /functions/groups/<fg>, as reads do.
func TestWriteSource_FugrMainProgramFallsBackToFunctionGroupURL(t *testing.T) {
	const oldSrc = "FUNCTION-POOL zfg.\n"
	const newSrc = "FUNCTION-POOL zfg MESSAGE-ID 00.\n"
	sap := &fugrMainSAP{source: oldSrc}
	client := newStubbedClient(t, &adtRecorder{}, sap.route)

	result, err := client.WriteSource(context.Background(), "INCL", "SAPLZFG", newSrc, &WriteSourceOptions{
		Mode:               WriteModeUpsert,
		ExpectedSourceHash: SourceHash(oldSrc),
	})
	if err != nil {
		t.Fatalf("WriteSource: %v", err)
	}
	if !result.Success || result.Mode != "updated" {
		t.Fatalf("WriteSource = %+v, want updated+success", result)
	}
	if result.ObjectURL != fugrMainGroupPath {
		t.Errorf("ObjectURL = %q, want %q", result.ObjectURL, fugrMainGroupPath)
	}
	if sap.lockURL != fugrMainGroupPath {
		t.Errorf("locked %q, want %q", sap.lockURL, fugrMainGroupPath)
	}
	if sap.putPath != fugrMainGroupPath+"/source/main" || sap.source != newSrc {
		t.Errorf("PUT %q left source %q, want the group's source/main updated", sap.putPath, sap.source)
	}
	if !strings.Contains(sap.actBody, `adtcore:uri="`+fugrMainGroupPath+`"`) || !strings.Contains(sap.actBody, `adtcore:name="ZFG"`) {
		t.Errorf("activation must reference the function group, got %s", sap.actBody)
	}
	if result.VerifiedSourceHash != SourceHash(newSrc) {
		t.Errorf("VerifiedSourceHash = %q, want %q", result.VerifiedSourceHash, SourceHash(newSrc))
	}
	if sap.mutatedIncludeURL() {
		t.Errorf("no mutation may target %s: %v", fugrMainIncludePath, sap.touched)
	}
}

// E3: a stale expected_source_hash is still enforced on the group route.
func TestWriteSource_FugrMainProgramExpectedHashDrift(t *testing.T) {
	sap := &fugrMainSAP{source: "FUNCTION-POOL zfg.\n"}
	client := newStubbedClient(t, &adtRecorder{}, sap.route)

	result, err := client.WriteSource(context.Background(), "INCL", "SAPLZFG", "x.\n", &WriteSourceOptions{
		Mode:               WriteModeUpdate,
		ExpectedSourceHash: SourceHash("something else\n"),
	})
	if err != nil {
		t.Fatalf("WriteSource: %v", err)
	}
	if result.Success || sap.putPath != "" {
		t.Fatalf("drifted source must not be overwritten: result=%+v put=%q", result, sap.putPath)
	}
}

// E3: with the parent naming the group, reads go straight to the group, and
// so must writes -- without ever probing /programs/includes.
func TestWriteSource_FugrMainProgramWithParentGoesStraightToGroup(t *testing.T) {
	sap := &fugrMainSAP{source: "FUNCTION-POOL zfg.\n"}
	client := newStubbedClient(t, &adtRecorder{}, sap.route)

	result, err := client.WriteSource(context.Background(), "INCL", "SAPLZFG", "FUNCTION-POOL zfg.\n* x\n", &WriteSourceOptions{
		Mode:   WriteModeUpdate,
		Parent: "ZFG",
	})
	if err != nil || !result.Success {
		t.Fatalf("WriteSource = %+v, %v", result, err)
	}
	for _, c := range sap.touched {
		if strings.Contains(c, strings.ToUpper(fugrMainIncludePath)) {
			t.Errorf("parent-exact write must not touch %s, saw %s", fugrMainIncludePath, c)
			continue
		}
	}
}

func TestResolveFugrMainInclude_IncludeRouteWhenIncludeExists(t *testing.T) {
	client := newStubbedClient(t, &adtRecorder{}, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = io.WriteString(w, "PROGRAM.\n")
	})
	group, err := client.resolveFugrMainInclude(context.Background(), "SAPLZFG", "")
	if err != nil || group != "" {
		t.Errorf("resolveFugrMainInclude = (%q, %v), want the include route", group, err)
	}
	group, err = client.resolveFugrMainInclude(context.Background(), "ZINCL_TOP", "")
	if err != nil || group != "" {
		t.Errorf("non-SAPL include: (%q, %v), want the include route", group, err)
	}
}

// E3: ExportToFile (SaveToFile) follows the same fallback.
func TestSaveToFile_FugrMainProgramFallsBackToFunctionGroupURL(t *testing.T) {
	const src = "FUNCTION-POOL zfg.\n"
	for _, parent := range []string{"", "ZFG"} {
		sap := &fugrMainSAP{source: src}
		client := newStubbedClient(t, &adtRecorder{}, sap.route)
		dir := t.TempDir()

		result, err := client.SaveToFile(context.Background(), ObjectTypeInclude, "SAPLZFG", parent, dir)
		if err != nil || !result.Success {
			t.Fatalf("parent=%q: SaveToFile = %+v, %v", parent, result, err)
		}
		got, err := os.ReadFile(filepath.Join(dir, "saplzfg.incl.abap"))
		if err != nil {
			t.Fatalf("parent=%q: %v", parent, err)
		}
		if string(got) != src {
			t.Errorf("parent=%q: exported %q, want %q", parent, got, src)
		}
		if parent != "" {
			for _, c := range sap.touched {
				if strings.Contains(c, strings.ToUpper(fugrMainIncludePath)) {
					t.Errorf("parent-exact export must not touch %s, saw %s", fugrMainIncludePath, c)
				}
			}
		}
	}
}

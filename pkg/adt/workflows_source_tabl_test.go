package adt

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestATableHasASourceAddress(t *testing.T) {
	got := GetObjectURL(ObjectTypeTable, "ZDEMO_ORDERS", "")
	if got != "/sap/bc/adt/ddic/tables/zdemo_orders" {
		t.Fatalf("unexpected object URL %q", got)
	}
	if src := GetSourceURL(ObjectTypeTable, "ZDEMO_ORDERS", ""); src != got+"/source/main" {
		t.Errorf("the source hangs off the object URL like every other type, got %q", src)
	}
}

func TestANamespacedTableIsEscaped(t *testing.T) {
	got := GetObjectURL(ObjectTypeTable, "/DMO/BOOKING", "")
	if strings.Contains(got, "//dmo/") {
		t.Errorf("a namespaced name must be escaped, not pasted: %q", got)
	}
	if !strings.Contains(got, "/ddic/tables/") {
		t.Errorf("still a table: %q", got)
	}
}

func TestCreatingATableFromSourceWorks(t *testing.T) {
	rec := &adtRecorder{}
	const ddl = "@EndUserText.label : 'Orders'\n@AbapCatalog.tableCategory : #TRANSPARENT\ndefine table zdemo_orders {\n  key client : abap.clnt not null;\n  key order_id : abap.char(10) not null;\n}\n"
	client := newStubbedClient(t, rec, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/source/main"):
			w.WriteHeader(http.StatusNotFound)
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/packages/"):
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodPost && r.URL.Path == "/sap/bc/adt/ddic/tables":
			w.WriteHeader(http.StatusCreated)
		case strings.Contains(r.URL.Path, "/checkruns"):
			w.Header().Set("Content-Type", "application/vnd.sap.adt.checkmessages+xml")
			_, _ = io.WriteString(w, testEmptyCheckXML)
		case r.Method == http.MethodPost && r.URL.Query().Get("_action") == "LOCK":
			w.Header().Set("Content-Type", "application/vnd.sap.as+xml")
			_, _ = io.WriteString(w, testLockXML)
		default:
			w.WriteHeader(http.StatusOK)
		}
	})
	result, err := client.WriteSource(context.Background(), "TABL", "ZDEMO_ORDERS", ddl,
		&WriteSourceOptions{Mode: WriteModeUpsert, Package: "$ZDEMO", Description: "Orders"})
	if err != nil {
		t.Fatalf("WriteSource(TABL): %v", err)
	}
	if result == nil || !result.Success || result.Mode != "created" {
		t.Fatalf("WriteSource(TABL) = %#v, want created+success", result)
	}
}

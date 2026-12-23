package adt

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

// S/4HANA ADT endpoints for DDLX, DCLS, TABL, and STRU reject
// `Accept: text/plain; charset=utf-8` with HTTP 406 ExceptionResourceNotAcceptable.
func TestSourceReadsUsePlainTextAccept(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Accept"); got != "text/plain" {
			w.WriteHeader(http.StatusNotAcceptable)
			_, _ = io.WriteString(w, "406 not acceptable: "+got)
			return
		}
		switch r.URL.Path {
		case "/sap/bc/adt/ddic/ddlx/sources/zc_demo/source/main":
			_, _ = io.WriteString(w, "@Metadata.layer: #CUSTOMER\nannotate view ZC_DEMO with {};")
		case "/sap/bc/adt/acm/dcl/sources/zi_demo/source/main":
			_, _ = io.WriteString(w, "define role ZI_DEMO { grant select on ZI_DEMO; }")
		case "/sap/bc/adt/ddic/tables/ztab_demo/source/main":
			_, _ = io.WriteString(w, "define table ztab_demo { key client : abap.clnt; }")
		case "/sap/bc/adt/ddic/structures/zstr_demo/source/main":
			_, _ = io.WriteString(w, "define structure zstr_demo { id : abap.char(10); }")
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})

	rec := &adtRecorder{}
	client := newStubbedClient(t, rec, handler)
	ctx := context.Background()

	cases := []struct {
		typ, name, wantSub string
	}{
		{"DDLX", "ZC_DEMO", "annotate view ZC_DEMO"},
		{"DCLS", "ZI_DEMO", "define role ZI_DEMO"},
		{"TABL", "ZTAB_DEMO", "define table ztab_demo"},
		{"STRU", "ZSTR_DEMO", "define structure zstr_demo"},
	}
	for _, tc := range cases {
		src, err := client.GetSource(ctx, tc.typ, tc.name, nil)
		if err != nil {
			t.Fatalf("GetSource(%s, %s) failed: %v", tc.typ, tc.name, err)
		}
		if !strings.Contains(src, tc.wantSub) {
			t.Errorf("GetSource(%s, %s) = %q, want %q", tc.typ, tc.name, src, tc.wantSub)
		}
	}
}

func TestGetSourceFunctionGroupMainProgram(t *testing.T) {
	const fgMain = "INCLUDE LZFGTOP.\nINCLUDE LZFGUXX.\n"
	const nsMain = "INCLUDE /NS/LZFGTOP.\n"
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/sap/bc/adt/functions/groups/ZFG/source/main":
			_, _ = io.WriteString(w, fgMain)
		case "/sap/bc/adt/functions/groups/%2FNS%2FZFG/source/main",
			"/sap/bc/adt/functions/groups//NS/ZFG/source/main":
			_, _ = io.WriteString(w, nsMain)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})

	rec := &adtRecorder{}
	client := newStubbedClient(t, rec, handler)
	ctx := context.Background()

	// Explicit parent routes directly to /functions/groups/ZFG/source/main.
	src, uri, err := client.GetSourceWithURI(ctx, "INCL", "SAPLZFG", &GetSourceOptions{Parent: "ZFG"})
	if err != nil {
		t.Fatalf("GetSourceWithURI(INCL, SAPLZFG, parent=ZFG) failed: %v", err)
	}
	if src != fgMain || uri != "/sap/bc/adt/functions/groups/ZFG/source/main" {
		t.Fatalf("got (%q, %q), want (%q, /sap/bc/adt/functions/groups/ZFG/source/main)", src, uri, fgMain)
	}

	// Without parent, falls back from 404 /programs/includes to /functions/groups/ZFG/source/main.
	src2, uri2, err := client.GetSourceWithURI(ctx, "INCL", "SAPLZFG", nil)
	if err != nil {
		t.Fatalf("GetSourceWithURI(INCL, SAPLZFG, no parent) failed: %v", err)
	}
	if src2 != fgMain || uri2 != "/sap/bc/adt/functions/groups/ZFG/source/main" {
		t.Fatalf("fallback got (%q, %q)", src2, uri2)
	}

	// Namespaced function group main program.
	src3, uri3, err := client.GetSourceWithURI(ctx, "INCL", "/NS/SAPLZFG", &GetSourceOptions{Parent: "/NS/ZFG"})
	if err != nil {
		t.Fatalf("GetSourceWithURI(INCL, /NS/SAPLZFG) failed: %v", err)
	}
	if src3 != nsMain || uri3 != "/sap/bc/adt/functions/groups/%2FNS%2FZFG/source/main" {
		t.Fatalf("namespaced got (%q, %q)", src3, uri3)
	}
}

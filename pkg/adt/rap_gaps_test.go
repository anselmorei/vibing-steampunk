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
)

const (
	testDCLSSource = "@EndUserText.label: 'Demo Access Control'\n@MappingRole: true\ndefine role zdemo_dcls {\n  grant select on zdemo_entity;\n}\n"
	testDDLXSource = "@Metadata.layer: #CUSTOMER\nannotate entity zdemo_entity with {\n  @UI.lineItem: [{ position: 10 }]\n  OrderId;\n}\n"
	testDraftTable = "@EndUserText.label : 'Demo RAP Draft Table'\n@AbapCatalog.enhancement.category : #EXTENSIBLE_ANY\n@AbapCatalog.tableCategory : #TRANSPARENT\n@AbapCatalog.deliveryClass : #A\n@AbapCatalog.dataMaintenance : #RESTRICTED\ndefine table zdemo_draft {\n  key mandt : abap.clnt not null;\n  key uuid  : sysuuid_x16 not null;\n  %admin    : include sych_bdl_draft_admin_inc;\n}\n"
	testStruSource = "@EndUserText.label : 'Demo Structure'\n@AbapCatalog.enhancement.category : #NOT_EXTENSIBLE\ndefine structure zdemo_stru {\n  id   : abap.char(10);\n  name : abap.char(40);\n}\n"
)

type recordedReq struct {
	Method      string
	Path        string
	Query       string
	ContentType string
	Accept      string
	SessionType string
	Body        string
}

func newMockADTServer(t *testing.T, handler func(w http.ResponseWriter, r *http.Request, body string)) (*Client, *[]recordedReq, *sync.Mutex) {
	t.Helper()
	var mu sync.Mutex
	var reqs []recordedReq
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		body := string(raw)
		mu.Lock()
		reqs = append(reqs, recordedReq{
			Method:      r.Method,
			Path:        r.URL.Path,
			Query:       r.URL.RawQuery,
			ContentType: r.Header.Get("Content-Type"),
			Accept:      r.Header.Get("Accept"),
			SessionType: r.Header.Get("X-sap-adt-sessiontype"),
			Body:        body,
		})
		mu.Unlock()
		if strings.EqualFold(r.Header.Get("X-CSRF-Token"), "fetch") {
			w.Header().Set("X-CSRF-Token", "MOCK-CSRF-TOKEN")
		}
		handler(w, r, body)
	}))
	t.Cleanup(srv.Close)
	client := NewClient(srv.URL, "TESTUSER", "secret", WithClient("001"), WithLanguage("EN"), WithInsecureSkipVerify())
	return client, &reqs, &mu
}

func TestDCLS_CreateXML_415Fallback_AndAbapLanguageVersion(t *testing.T) {
	t.Run("primary media type and abapLanguageVersion", func(t *testing.T) {
		client, reqs, mu := newMockADTServer(t, func(w http.ResponseWriter, r *http.Request, _ string) {
			if r.Method == http.MethodPost && r.URL.Path == "/sap/bc/adt/acm/dcl/sources" {
				w.WriteHeader(http.StatusCreated)
				return
			}
			w.WriteHeader(http.StatusOK)
		})

		err := client.CreateObject(context.Background(), CreateObjectOptions{
			ObjectType:          "DCLS", // short alias must normalize to DCLS/DL
			Name:                "zdemo_dcls",
			Description:         "Demo Role",
			PackageName:         "$TMP",
			AbapLanguageVersion: "5",
		})
		if err != nil {
			t.Fatalf("CreateObject(DCLS): %v", err)
		}

		mu.Lock()
		defer mu.Unlock()
		var post *recordedReq
		for i := range *reqs {
			if (*reqs)[i].Method == http.MethodPost && (*reqs)[i].Path == "/sap/bc/adt/acm/dcl/sources" {
				post = &(*reqs)[i]
				break
			}
		}
		if post == nil {
			t.Fatalf("expected POST /sap/bc/adt/acm/dcl/sources, got %+v", *reqs)
		}
		if post.ContentType != "application/vnd.sap.adt.acm.dcl.source.v1+xml" {
			t.Errorf("Content-Type = %q", post.ContentType)
		}
		for _, want := range []string{
			`<dcl:dclSource xmlns:dcl="http://www.sap.com/adt/acm/dcl"`,
			`adtcore:type="DCLS/DL"`,
			`adtcore:name="ZDEMO_DCLS"`,
			`adtcore:description="Demo Role"`,
			`adtcore:masterLanguage="EN"`,
			`adtcore:abapLanguageVersion="5"`,
			`<adtcore:packageRef adtcore:name="$TMP"/>`,
		} {
			if !strings.Contains(post.Body, want) {
				t.Errorf("DCLS XML missing %q:\n%s", want, post.Body)
			}
		}
	})

	t.Run("415 falls back via discovery filtering non-XML types", func(t *testing.T) {
		const discoveryXML = `<?xml version="1.0" encoding="utf-8"?>
<app:service xmlns:app="http://www.w3.org/2007/app" xmlns:atom="http://www.w3.org/2005/Atom">
  <app:workspace>
    <app:collection href="/sap/bc/adt/acm/dcl/sources">
      <atom:category scheme="http://www.sap.com/adt/categories/acm/dclsources" term="dclsources"/>
      <app:accept>text/plain</app:accept>
      <app:accept>application/*</app:accept>
      <app:accept>application/vnd.sap.adt.acm.dcl.custom.v2+xml</app:accept>
    </app:collection>
  </app:workspace>
</app:service>`
		var triedCTs []string
		client, _, _ := newMockADTServer(t, func(w http.ResponseWriter, r *http.Request, _ string) {
			switch {
			case r.Method == http.MethodGet && r.URL.Path == "/sap/bc/adt/core/discovery":
				w.Header().Set("Content-Type", "application/atomsvc+xml")
				_, _ = io.WriteString(w, discoveryXML)
			case r.Method == http.MethodPost && r.URL.Path == "/sap/bc/adt/acm/dcl/sources":
				ct := r.Header.Get("Content-Type")
				triedCTs = append(triedCTs, ct)
				if ct != "application/vnd.sap.adt.acm.dcl.custom.v2+xml" {
					w.WriteHeader(http.StatusUnsupportedMediaType)
					_, _ = io.WriteString(w, "Unsupported Media Type")
					return
				}
				w.WriteHeader(http.StatusCreated)
			default:
				w.WriteHeader(http.StatusOK)
			}
		})

		err := client.CreateObject(context.Background(), CreateObjectOptions{
			ObjectType:  ObjectTypeDCLS,
			Name:        "ZDEMO_DCLS_415",
			Description: "Fallback test",
			PackageName: "$TMP",
		})
		if err != nil {
			t.Fatalf("CreateObject(DCLS 415 discovery fallback): %v", err)
		}
		if len(triedCTs) != 2 || triedCTs[0] != "application/vnd.sap.adt.acm.dcl.source.v1+xml" || triedCTs[1] != "application/vnd.sap.adt.acm.dcl.custom.v2+xml" {
			t.Fatalf("tried content types = %v (non-XML types should be skipped)", triedCTs)
		}
	})

	t.Run("415 falls back statically when discovery returns 404", func(t *testing.T) {
		var triedCTs []string
		client, _, _ := newMockADTServer(t, func(w http.ResponseWriter, r *http.Request, _ string) {
			switch {
			case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/discovery"):
				w.WriteHeader(http.StatusNotFound)
			case r.Method == http.MethodPost && r.URL.Path == "/sap/bc/adt/acm/dcl/sources":
				ct := r.Header.Get("Content-Type")
				triedCTs = append(triedCTs, ct)
				if ct == "application/vnd.sap.adt.acm.dcl.source.v1+xml" {
					w.WriteHeader(http.StatusUnsupportedMediaType)
					return
				}
				w.WriteHeader(http.StatusCreated)
			default:
				w.WriteHeader(http.StatusOK)
			}
		})

		if err := client.CreateObject(context.Background(), CreateObjectOptions{
			ObjectType:  ObjectTypeDCLS,
			Name:        "ZDEMO_DCLS_STATIC",
			Description: "Static fallback",
			PackageName: "$TMP",
		}); err != nil {
			t.Fatalf("CreateObject(DCLS static fallback): %v", err)
		}
		if len(triedCTs) != 2 || triedCTs[1] != "application/vnd.sap.adt.acm.dcl.sources+xml" {
			t.Fatalf("tried content types = %v", triedCTs)
		}
	})
}

func TestDDLS_And_SRVD_415MediaTypeFallback(t *testing.T) {
	t.Run("DDLS primary content type and 415 static fallback chain", func(t *testing.T) {
		var triedCTs []string
		client, _, _ := newMockADTServer(t, func(w http.ResponseWriter, r *http.Request, _ string) {
			switch {
			case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/discovery"):
				w.WriteHeader(http.StatusNotFound)
			case r.Method == http.MethodPost && r.URL.Path == "/sap/bc/adt/ddic/ddl/sources":
				ct := r.Header.Get("Content-Type")
				triedCTs = append(triedCTs, ct)
				if ct != "application/vnd.sap.adt.ddl.source.v1+xml" {
					w.WriteHeader(http.StatusUnsupportedMediaType)
					return
				}
				w.WriteHeader(http.StatusCreated)
			default:
				w.WriteHeader(http.StatusOK)
			}
		})

		if err := client.CreateObject(context.Background(), CreateObjectOptions{
			ObjectType:  ObjectTypeDDLS,
			Name:        "ZDEMO_CDS_415",
			Description: "Demo CDS",
			PackageName: "$TMP",
		}); err != nil {
			t.Fatalf("CreateObject(DDLS 415 fallback): %v", err)
		}
		want := []string{
			"application/vnd.sap.adt.ddl.source+xml",
			"application/vnd.sap.adt.ddl.sources+xml",
			"application/vnd.sap.adt.ddl.source.v1+xml",
		}
		if strings.Join(triedCTs, ",") != strings.Join(want, ",") {
			t.Fatalf("DDLS tried content types = %v, want %v", triedCTs, want)
		}
	})

	t.Run("DDLS 415 discovery fallback", func(t *testing.T) {
		const discoveryXML = `<?xml version="1.0" encoding="utf-8"?>
<app:service xmlns:app="http://www.w3.org/2007/app" xmlns:atom="http://www.w3.org/2005/Atom">
  <app:workspace>
    <app:collection href="/sap/bc/adt/ddic/ddl/sources">
      <atom:category scheme="http://www.sap.com/adt/categories/ddic/ddlsources" term="ddlsources"/>
      <app:accept>application/vnd.sap.adt.ddl.source.v2+xml</app:accept>
    </app:collection>
  </app:workspace>
</app:service>`
		var triedCTs []string
		client, _, _ := newMockADTServer(t, func(w http.ResponseWriter, r *http.Request, _ string) {
			switch {
			case r.Method == http.MethodGet && r.URL.Path == "/sap/bc/adt/core/discovery":
				w.Header().Set("Content-Type", "application/atomsvc+xml")
				_, _ = io.WriteString(w, discoveryXML)
			case r.Method == http.MethodPost && r.URL.Path == "/sap/bc/adt/ddic/ddl/sources":
				ct := r.Header.Get("Content-Type")
				triedCTs = append(triedCTs, ct)
				if ct != "application/vnd.sap.adt.ddl.source.v2+xml" {
					w.WriteHeader(http.StatusUnsupportedMediaType)
					return
				}
				w.WriteHeader(http.StatusCreated)
			default:
				w.WriteHeader(http.StatusOK)
			}
		})

		if err := client.CreateObject(context.Background(), CreateObjectOptions{
			ObjectType:  ObjectTypeDDLS,
			Name:        "ZDEMO_CDS_DISC",
			Description: "Demo CDS",
			PackageName: "$TMP",
		}); err != nil {
			t.Fatalf("CreateObject(DDLS discovery fallback): %v", err)
		}
		if len(triedCTs) != 2 || triedCTs[1] != "application/vnd.sap.adt.ddl.source.v2+xml" {
			t.Fatalf("DDLS discovery tried = %v", triedCTs)
		}
	})

	t.Run("SRVD primary content type and 415 fallback", func(t *testing.T) {
		var triedCTs []string
		client, _, _ := newMockADTServer(t, func(w http.ResponseWriter, r *http.Request, _ string) {
			switch {
			case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/discovery"):
				w.WriteHeader(http.StatusNotFound)
			case r.Method == http.MethodPost && r.URL.Path == "/sap/bc/adt/ddic/srvd/sources":
				ct := r.Header.Get("Content-Type")
				triedCTs = append(triedCTs, ct)
				if ct == "application/vnd.sap.adt.ddic.srvd.v1+xml" {
					w.WriteHeader(http.StatusUnsupportedMediaType)
					return
				}
				w.WriteHeader(http.StatusCreated)
			default:
				w.WriteHeader(http.StatusOK)
			}
		})

		if err := client.CreateObject(context.Background(), CreateObjectOptions{
			ObjectType:  ObjectTypeSRVD,
			Name:        "ZDEMO_SRVD_415",
			Description: "Demo SRVD",
			PackageName: "$TMP",
		}); err != nil {
			t.Fatalf("CreateObject(SRVD 415 fallback): %v", err)
		}
		if len(triedCTs) != 2 || triedCTs[0] != "application/vnd.sap.adt.ddic.srvd.v1+xml" || triedCTs[1] != "application/vnd.sap.adt.ddic.srvdsources+xml" {
			t.Fatalf("SRVD tried content types = %v", triedCTs)
		}
	})
}

func TestDDLX_415FallbackViaDiscovery(t *testing.T) {
	const discoveryXML = `<?xml version="1.0" encoding="utf-8"?>
<app:service xmlns:app="http://www.w3.org/2007/app" xmlns:atom="http://www.w3.org/2005/Atom">
  <app:workspace>
    <app:collection href="/sap/bc/adt/ddic/ddlx/sources">
      <atom:category scheme="http://www.sap.com/adt/categories/ddic/ddlxsources" term="ddlxsources"/>
      <app:accept>application/vnd.sap.adt.ddic.ddlx.source.v1+xml</app:accept>
    </app:collection>
  </app:workspace>
</app:service>`
	var triedCTs []string
	client, _, _ := newMockADTServer(t, func(w http.ResponseWriter, r *http.Request, _ string) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/sap/bc/adt/core/discovery":
			w.Header().Set("Content-Type", "application/atomsvc+xml")
			_, _ = io.WriteString(w, discoveryXML)
		case r.Method == http.MethodPost && r.URL.Path == "/sap/bc/adt/ddic/ddlx/sources":
			ct := r.Header.Get("Content-Type")
			triedCTs = append(triedCTs, ct)
			if ct == "application/vnd.sap.adt.ddic.ddlx.v1+xml" {
				w.WriteHeader(http.StatusUnsupportedMediaType)
				return
			}
			w.WriteHeader(http.StatusCreated)
		default:
			w.WriteHeader(http.StatusOK)
		}
	})

	if err := client.CreateObject(context.Background(), CreateObjectOptions{
		ObjectType:  "DDLX", // short alias
		Name:        "ZDEMO_DDLX_415",
		Description: "DDLX Fallback",
		PackageName: "$TMP",
	}); err != nil {
		t.Fatalf("CreateObject(DDLX 415 fallback): %v", err)
	}
	if len(triedCTs) != 2 || triedCTs[1] != "application/vnd.sap.adt.ddic.ddlx.source.v1+xml" {
		t.Fatalf("tried content types = %v", triedCTs)
	}
}

func TestClassicDDLS_DDLNameDiffersFromEntity(t *testing.T) {
	dir := t.TempDir()

	// Classic DDIC-based view with @AbapCatalog.sqlViewName: DDLNAME != entity is legal.
	classicCases := []struct {
		file    string
		content string
	}{
		{
			file: "zdemo_ddl_file.ddls.asddls",
			content: "@AbapCatalog.sqlViewName: 'ZDEMOSQL'\n@EndUserText.label: 'Classic View'\n" +
				"define view ZDEMO_OTHER_ENTITY as select from sflight { key carrid }\n",
		},
		{
			file: "zdemo_root_ddl.ddls.asddls",
			content: "@AbapCatalog.sqlViewName: 'ZDEMORSQL'\n@EndUserText.label: 'Classic Root View'\n" +
				"define root view ZDEMO_OTHER_ROOT as select from sflight { key carrid }\n",
		},
	}
	for _, tc := range classicCases {
		p := filepath.Join(dir, tc.file)
		if err := os.WriteFile(p, []byte(tc.content), 0o600); err != nil {
			t.Fatal(err)
		}
		info, err := ParseABAPFile(p)
		if err != nil {
			t.Fatalf("classic DDLS %s unexpectedly refused: %v", tc.file, err)
		}
		if info.ObjectType != ObjectTypeDDLS {
			t.Errorf("ObjectType = %s, want DDLS/DF", info.ObjectType)
		}
	}

	// Modern entities (view entity, custom entity, abstract entity, table function)
	// and classic view WITHOUT @AbapCatalog.sqlViewName must still enforce strict name matching.
	strictRefusals := []struct {
		file    string
		content string
	}{
		{
			file:    "zdemo_ve.ddls.asddls",
			content: "@AbapCatalog.sqlViewName: 'ZIGNORED'\ndefine root view entity ZDEMO_OTHER as select from sflight { key carrid }\n",
		},
		{
			file:    "zdemo_ce.ddls.asddls",
			content: "define custom entity ZDEMO_OTHER { key id : abap.char(10); }\n",
		},
		{
			file:    "zdemo_ae.ddls.asddls",
			content: "define abstract entity ZDEMO_OTHER { id : abap.char(10); }\n",
		},
		{
			file:    "zdemo_tf.ddls.asddls",
			content: "define table function ZDEMO_OTHER returns { client : abap.clnt; } implemented by method zcl=>m;\n",
		},
		{
			file:    "zdemo_no_sqlview.ddls.asddls",
			content: "@EndUserText.label: 'No sqlViewName'\ndefine view ZDEMO_OTHER as select from sflight { key carrid }\n",
		},
	}
	for _, tc := range strictRefusals {
		p := filepath.Join(dir, tc.file)
		if err := os.WriteFile(p, []byte(tc.content), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := ParseABAPFile(p); err == nil {
			t.Errorf("expected strict name mismatch refusal for %s", tc.file)
		}
	}
}

func TestDCLS_WriteSource_Upsert_LifecycleAndSafetyGates(t *testing.T) {
	exists := false
	stored := ""
	client, reqs, mu := newMockADTServer(t, func(w http.ResponseWriter, r *http.Request, body string) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/sap/bc/adt/acm/dcl/sources/zdemo_dcls/source/main":
			if !exists {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_, _ = io.WriteString(w, stored)
		case r.Method == http.MethodPost && r.URL.Path == "/sap/bc/adt/acm/dcl/sources":
			exists = true
			w.WriteHeader(http.StatusCreated)
		case strings.Contains(r.URL.Path, "/checkruns"):
			w.Header().Set("Content-Type", "application/vnd.sap.adt.checkmessages+xml")
			_, _ = io.WriteString(w, testEmptyCheckXML)
		case r.Method == http.MethodPost && r.URL.Query().Get("_action") == "LOCK":
			w.Header().Set("Content-Type", "application/vnd.sap.as+xml")
			_, _ = io.WriteString(w, testLockXML)
		case r.Method == http.MethodPut && r.URL.Path == "/sap/bc/adt/acm/dcl/sources/zdemo_dcls/source/main":
			stored = body
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusOK)
		}
	})

	// 404 -> create -> syntax check -> lock -> PUT -> unlock -> activate
	res, err := client.WriteSource(context.Background(), "DCLS", "ZDEMO_DCLS", testDCLSSource, &WriteSourceOptions{
		Mode:        WriteModeUpsert,
		Package:     "$TMP",
		Description: "Demo Access Control",
	})
	if err != nil {
		t.Fatalf("WriteSource(DCLS create): %v", err)
	}
	if !res.Success || res.Mode != "created" || res.ObjectURL != "/sap/bc/adt/acm/dcl/sources/zdemo_dcls" {
		t.Fatalf("unexpected create result: %+v", res)
	}

	// Read back via GetSource + SummarizeSource (also test canonical "DCLS/DL" alias)
	got, uri, err := client.GetSourceWithURI(context.Background(), "DCLS/DL", "ZDEMO_DCLS", nil)
	if err != nil {
		t.Fatalf("GetSourceWithURI(DCLS/DL): %v", err)
	}
	if got != testDCLSSource || uri != "/sap/bc/adt/acm/dcl/sources/zdemo_dcls/source/main" {
		t.Fatalf("read back mismatch: uri=%q got=%q", uri, got)
	}
	sum := SummarizeSource("DCLS", "ZDEMO_DCLS", nil, uri, got)
	if sum.SHA256 != SourceSHA256(testDCLSSource) || sum.SourceHash == "" || sum.SourceHashNote != "" {
		t.Fatalf("unexpected DCLS summary: %+v", sum)
	}

	// Verify full lifecycle sequence + stateful lock-window session affinity (#91)
	mu.Lock()
	var hasPost, hasLock, hasPut, hasUnlock, hasActivate, putStateful bool
	for _, r := range *reqs {
		switch {
		case r.Method == http.MethodPost && r.Path == "/sap/bc/adt/acm/dcl/sources":
			hasPost = true
		case r.Method == http.MethodPost && strings.Contains(r.Query, "_action=LOCK"):
			hasLock = true
		case r.Method == http.MethodPut && r.Path == "/sap/bc/adt/acm/dcl/sources/zdemo_dcls/source/main":
			hasPut = true
			putStateful = strings.EqualFold(r.SessionType, "stateful")
		case r.Method == http.MethodPost && strings.Contains(r.Query, "_action=UNLOCK"):
			hasUnlock = true
		case r.Method == http.MethodPost && r.Path == "/sap/bc/adt/activation":
			hasActivate = true
		}
	}
	mu.Unlock()
	if !hasPost || !hasLock || !hasPut || !hasUnlock || !hasActivate || !putStateful {
		t.Fatalf("incomplete lifecycle/affinity: post=%v lock=%v put=%v putStateful=%v unlock=%v activate=%v",
			hasPost, hasLock, hasPut, putStateful, hasUnlock, hasActivate)
	}

	// Read-only refusal sends zero writes
	roClient := NewClient(client.config.BaseURL, "TESTUSER", "secret", WithClient("001"), WithReadOnly())
	if _, err := roClient.WriteSource(context.Background(), "DCLS", "ZDEMO_DCLS", testDCLSSource, &WriteSourceOptions{Mode: WriteModeCreate, Package: "$TMP", Description: "Demo"}); err == nil {
		t.Fatal("expected --read-only refusal for DCLS WriteSource")
	}
	if err := roClient.CreateObject(context.Background(), CreateObjectOptions{ObjectType: ObjectTypeDCLS, Name: "ZDEMO_DCLS", Description: "Demo", PackageName: "$TMP"}); err == nil {
		t.Fatal("expected --read-only refusal for DCLS CreateObject")
	}

	// AllowedPackages enforcement
	pkgClient := NewClient(client.config.BaseURL, "TESTUSER", "secret", WithClient("001"), WithAllowedPackages("ZALLOWED*"))
	if err := pkgClient.CreateObject(context.Background(), CreateObjectOptions{ObjectType: ObjectTypeDCLS, Name: "ZDEMO_DCLS", Description: "Demo", PackageName: "$TMP"}); err == nil {
		t.Fatal("expected --allowed-packages refusal for DCLS in $TMP")
	}
}

func TestTABL_DraftTable_And_STRU_Lifecycle_And_DBSettings(t *testing.T) {
	var dbSettingsBody, dbSettingsCT, dbSettingsCorrNr string
	var createdTable, createdStru bool
	var writtenTableDDL, writtenStruDDL string
	var tableCreateBody string

	// Include #STRUCTURE in a comment to verify ddlCode stripping does not skip dbsettings!
	draftWithComment := "// Not a #STRUCTURE — transparent draft table\n" + testDraftTable

	client, _, _ := newMockADTServer(t, func(w http.ResponseWriter, r *http.Request, body string) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/sap/bc/adt/ddic/tables/zdemo_draft/source/main":
			if !createdTable {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_, _ = io.WriteString(w, writtenTableDDL)
		case r.Method == http.MethodGet && r.URL.Path == "/sap/bc/adt/ddic/structures/zdemo_stru/source/main":
			if !createdStru {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_, _ = io.WriteString(w, writtenStruDDL)
		case r.Method == http.MethodPost && r.URL.Path == "/sap/bc/adt/ddic/tables":
			createdTable = true
			tableCreateBody = body
			w.WriteHeader(http.StatusCreated)
		case r.Method == http.MethodGet && r.URL.Path == "/sap/bc/adt/ddic/dbsettings/zdemo_draft":
			if dbSettingsBody == "" {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodPost && r.URL.Path == "/sap/bc/adt/ddic/dbsettings":
			dbSettingsBody = body
			dbSettingsCT = r.Header.Get("Content-Type")
			dbSettingsCorrNr = r.URL.Query().Get("corrNr")
			w.WriteHeader(http.StatusCreated)
		case r.Method == http.MethodPost && r.URL.Path == "/sap/bc/adt/ddic/structures":
			createdStru = true
			w.WriteHeader(http.StatusCreated)
		case strings.Contains(r.URL.Path, "/checkruns"):
			w.Header().Set("Content-Type", "application/vnd.sap.adt.checkmessages+xml")
			_, _ = io.WriteString(w, testEmptyCheckXML)
		case r.Method == http.MethodPost && r.URL.Query().Get("_action") == "LOCK":
			w.Header().Set("Content-Type", "application/vnd.sap.as+xml")
			_, _ = io.WriteString(w, testLockXML)
		case r.Method == http.MethodPut && r.URL.Path == "/sap/bc/adt/ddic/tables/zdemo_draft/source/main":
			writtenTableDDL = body
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodPut && r.URL.Path == "/sap/bc/adt/ddic/structures/zdemo_stru/source/main":
			writtenStruDDL = body
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusOK)
		}
	})

	// 1. RAP Draft table via WriteSource(upsert) -> creates TABL/DT + dbsettings + PUT raw DDL + activate
	res, err := client.WriteSource(context.Background(), "TABL", "ZDEMO_DRAFT", draftWithComment, &WriteSourceOptions{
		Mode:        WriteModeUpsert,
		Package:     "$TMP",
		Description: "Demo RAP Draft Table",
	})
	if err != nil {
		t.Fatalf("WriteSource(TABL draft): %v", err)
	}
	if !res.Success || res.Mode != "created" {
		t.Fatalf("TABL draft result = %+v", res)
	}
	if dbSettingsBody == "" || dbSettingsCT != "application/vnd.sap.adt.dbsettings.v1+xml" ||
		!strings.Contains(dbSettingsBody, `adtcore:name="ZDEMO_DRAFT"`) || !strings.Contains(dbSettingsBody, `<dbsettings:dataClass>APPL0</dbsettings:dataClass>`) {
		t.Errorf("unexpected dbsettings POST: ct=%q corrNr=%q body=%s", dbSettingsCT, dbSettingsCorrNr, dbSettingsBody)
	}
	if !strings.Contains(writtenTableDDL, "%admin    : include sych_bdl_draft_admin_inc;") {
		t.Errorf("written draft DDL mismatch:\n%s", writtenTableDDL)
	}

	// Read back TABL via GetSource + summary (verifying lowercase URL match)
	gotTabl, uriTabl, err := client.GetSourceWithURI(context.Background(), "TABL", "ZDEMO_DRAFT", nil)
	if err != nil || gotTabl != draftWithComment {
		t.Fatalf("GetSource(TABL) = %q, %v", gotTabl, err)
	}
	sumTabl := SummarizeSource("TABL", "ZDEMO_DRAFT", nil, uriTabl, gotTabl)
	if sumTabl.SHA256 != SourceSHA256(draftWithComment) || sumTabl.SourceHash == "" || sumTabl.URI != "/sap/bc/adt/ddic/tables/zdemo_draft/source/main" {
		t.Fatalf("unexpected TABL summary: %+v", sumTabl)
	}

	// 2. STRU via WriteSource(upsert) -> creates TABL/DS + PUT raw DDL + activate
	sres, err := client.WriteSource(context.Background(), "STRU", "ZDEMO_STRU", testStruSource, &WriteSourceOptions{
		Mode:        WriteModeUpsert,
		Package:     "$TMP",
		Description: "Demo Structure",
	})
	if err != nil {
		t.Fatalf("WriteSource(STRU): %v", err)
	}
	if !sres.Success || sres.Mode != "created" {
		t.Fatalf("STRU result = %+v", sres)
	}
	gotStru, uriStru, err := client.GetSourceWithURI(context.Background(), "STRU", "ZDEMO_STRU", nil)
	if err != nil || gotStru != testStruSource {
		t.Fatalf("GetSource(STRU) = %q, %v", gotStru, err)
	}
	sumStru := SummarizeSource("STRU", "ZDEMO_STRU", nil, uriStru, gotStru)
	if sumStru.SHA256 != SourceSHA256(testStruSource) || sumStru.SourceHash == "" || sumStru.URI != "/sap/bc/adt/ddic/structures/zdemo_stru/source/main" {
		t.Fatalf("unexpected STRU summary: %+v", sumStru)
	}

	// 3. CreateTable with raw DDLSource + lowercase package gets uppercased in XML
	if err := client.CreateTable(context.Background(), CreateTableOptions{
		Name:                "ZDEMO_DRAFT",
		Description:         "Demo RAP Draft Table",
		Package:             "$tmp",
		DDLSource:           testDraftTable,
		AbapLanguageVersion: "5",
	}); err != nil {
		t.Fatalf("CreateTable(DDLSource): %v", err)
	}
	if !strings.Contains(tableCreateBody, `<adtcore:packageRef adtcore:name="$TMP"/>`) {
		t.Errorf("expected uppercased packageRef in CreateTable XML:\n%s", tableCreateBody)
	}

	// 4. CreateTable refuses combining ddl_source with client_dependent
	f := false
	if err := client.CreateTable(context.Background(), CreateTableOptions{
		Name:            "ZDEMO_DRAFT",
		Description:     "Bad combo",
		Package:         "$TMP",
		DDLSource:       testDraftTable,
		ClientDependent: &f,
	}); err == nil || !strings.Contains(err.Error(), "client_dependent cannot be combined with ddl_source") {
		t.Fatalf("expected ddl_source+client_dependent refusal, got %v", err)
	}
}

func TestDeployAndExport_DCLS_DDLX_TABL_STRU_AndAbapGitFM(t *testing.T) {
	dir := t.TempDir()

	// Test ParseABAPFile + description extraction + ExportFilePath round-trip
	cases := []struct {
		file     string
		content  string
		wantType CreatableObjectType
		wantName string
		wantDesc string
		wantExt  string
	}{
		{
			file:     "zdemo_dcls.dcls.asdcls",
			content:  testDCLSSource,
			wantType: ObjectTypeDCLS,
			wantName: "ZDEMO_DCLS",
			wantDesc: "Demo Access Control",
			wantExt:  ".dcls.asdcls",
		},
		{
			// Comment containing "Authorization" (contains substring "author") must NOT be skipped;
			// commented-out @EndUserText.label must NOT be picked up!
			file:     "#ns#zdemo_dcls.dcls.asdcls",
			content:  "// @EndUserText.label: 'Commented Out Label'\n// Authorization check role\n@MappingRole: true\ndefine role /ns/zdemo_dcls { grant select on /ns/entity; }\n",
			wantType: ObjectTypeDCLS,
			wantName: "/NS/ZDEMO_DCLS",
			wantDesc: "Authorization check role",
			wantExt:  ".dcls.asdcls",
		},
		{
			// DDLX with field-level @EndUserText.label inside { ... } must NOT steal the field label!
			file:     "#ns#zdemo_ddlx.ddlx.asddlxs",
			content:  "@Metadata.layer: #CUSTOMER\nannotate entity zdemo_entity with {\n  @EndUserText.label: 'Field Label Should Not Be Stolen'\n  OrderId;\n}\n",
			wantType: ObjectTypeDDLX,
			wantName: "/NS/ZDEMO_DDLX",
			wantDesc: "Generated from #ns#zdemo_ddlx.ddlx.asddlxs",
			wantExt:  ".ddlx.asddlxs",
		},
		{
			file:     "zdemo_draft.tabl.astablds",
			content:  testDraftTable,
			wantType: ObjectTypeTable,
			wantName: "ZDEMO_DRAFT",
			wantDesc: "Demo RAP Draft Table",
			wantExt:  ".tabl.astablds",
		},
		{
			file:     "zdemo_stru.stru.asstruds",
			content:  testStruSource,
			wantType: ObjectTypeStructure,
			wantName: "ZDEMO_STRU",
			wantDesc: "Demo Structure",
			wantExt:  ".stru.asstruds",
		},
	}

	for _, tc := range cases {
		t.Run(tc.file, func(t *testing.T) {
			p := filepath.Join(dir, tc.file)
			if err := os.WriteFile(p, []byte(tc.content), 0o600); err != nil {
				t.Fatal(err)
			}
			info, err := ParseABAPFile(p)
			if err != nil {
				t.Fatalf("ParseABAPFile(%s): %v", tc.file, err)
			}
			if info.ObjectType != tc.wantType || info.ObjectName != tc.wantName {
				t.Errorf("got (%s, %s), want (%s, %s)", info.ObjectType, info.ObjectName, tc.wantType, tc.wantName)
			}
			if tc.wantDesc != "" && info.Description != tc.wantDesc {
				t.Errorf("Description = %q, want %q", info.Description, tc.wantDesc)
			}
			out, err := ExportFilePath(tc.wantType, tc.wantName, "", dir)
			if err != nil {
				t.Fatalf("ExportFilePath: %v", err)
			}
			if !strings.HasSuffix(out, tc.wantExt) {
				t.Errorf("ExportFilePath = %q, want suffix %q", out, tc.wantExt)
			}
			if filepath.Base(out) != tc.file {
				t.Errorf("ExportFilePath base = %q, want %q", filepath.Base(out), tc.file)
			}
		})
	}

	// Verify short alias normalization in ExportFilePath
	if out, err := ExportFilePath("DCLS", "ZDEMO_DCLS", "", dir); err != nil || !strings.HasSuffix(out, ".dcls.asdcls") {
		t.Errorf("ExportFilePath short alias DCLS = %q, err=%v", out, err)
	}
	if out, err := ExportFilePath("STRU", "ZDEMO_STRU", "", dir); err != nil || !strings.HasSuffix(out, ".stru.asstruds") {
		t.Errorf("ExportFilePath short alias STRU = %q, err=%v", out, err)
	}

	// Verify abapGit FM filename compatibility (including an FM whose name starts with L<fg>)
	for _, tc := range []struct {
		file   string
		group  string
		module string
	}{
		{"zdemo_fg.fugr.zdemo_fm.abap", "ZDEMO_FG", "ZDEMO_FM"},
		{"zfg.fugr.lzfg_calc.abap", "ZFG", "LZFG_CALC"},
	} {
		fmPath := filepath.Join(dir, tc.file)
		if err := os.WriteFile(fmPath, []byte("FUNCTION "+strings.ToLower(tc.module)+".\nENDFUNCTION.\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		fmInfo, err := ParseABAPFile(fmPath)
		if err != nil || fmInfo.ObjectType != ObjectTypeFunctionMod || fmInfo.ParentName != tc.group || fmInfo.ObjectName != tc.module {
			t.Fatalf("abapGit FM parse %s = %+v, err=%v", tc.file, fmInfo, err)
		}
	}

	// Function group includes L<fg>* / SAPL<fg> are refused clearly
	for _, incFile := range []string{"zdemo_fg.fugr.lzdemo_fgtop.abap", "zdemo_fg.fugr.saplzdemo_fg.abap"} {
		incPath := filepath.Join(dir, incFile)
		if err := os.WriteFile(incPath, []byte("FUNCTION-POOL zdemo_fg.\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := ParseABAPFile(incPath); err == nil {
			t.Errorf("expected function group include %s to be refused", incFile)
		}
	}
}

func TestPublishServiceBinding_ODataV4_V2_LinksAndSafety(t *testing.T) {
	publishRespXML := `<?xml version="1.0" encoding="utf-8"?>
<asx:abap xmlns:asx="http://www.sap.com/abapxml" version="1.0">
  <asx:values><DATA><SEVERITY>OK</SEVERITY><SHORT_TEXT>Published</SHORT_TEXT><LONG_TEXT>OK</LONG_TEXT></DATA></asx:values>
</asx:abap>`

	t.Run("OData V4 UI via atom:link ignores publishstate and preserves literal description", func(t *testing.T) {
		var postPath, postQuery, postBody string
		client, _, _ := newMockADTServer(t, func(w http.ResponseWriter, r *http.Request, body string) {
			switch {
			case r.Method == http.MethodGet && r.URL.Path == "/sap/bc/adt/businessservices/bindings/zui_demo_o4":
				_, _ = io.WriteString(w, `<?xml version="1.0" encoding="utf-8"?>
<srvb:serviceBinding xmlns:srvb="http://www.sap.com/adt/ddic/ServiceBindings" xmlns:adtcore="http://www.sap.com/adt/core" xmlns:atom="http://www.w3.org/2005/Atom" adtcore:name="ZUI_DEMO_O4" adtcore:type="SRVB/SVB" adtcore:description="Note srvb:v4" srvb:published="false">
  <atom:link rel="http://www.sap.com/adt/categories/businessservices/bindings/publishstate" href="/sap/bc/adt/businessservices/odatav4/publishstate"/>
  <atom:link rel="http://www.sap.com/adt/categories/businessservices/bindings/publish" href="/sap/bc/adt/businessservices/odatav4/publishjobs"/>
  <atom:link rel="http://www.sap.com/adt/categories/businessservices/bindings/unpublish" href="/sap/bc/adt/businessservices/odatav4/unpublishjobs"/>
  <srvb:services srvb:name="ZUI_DEMO_O4"><srvb:content srvb:version="0001"><srvb:serviceDefinition adtcore:name="ZUI_DEMO"/><atom:link rel="http://www.sap.com/adt/categories/businessservices/bindings/service" href="/sap/opu/odata4/sap/zui_demo_o4/srvd/sap/zui_demo/0001/"/></srvb:content></srvb:services>
  <srvb:binding srvb:category="0" srvb:type="ODATA" srvb:version="V4"/>
</srvb:serviceBinding>`)
			case r.Method == http.MethodPost:
				postPath = r.URL.Path
				postQuery = r.URL.RawQuery
				postBody = body
				w.WriteHeader(http.StatusOK)
				_, _ = io.WriteString(w, publishRespXML)
			default:
				w.WriteHeader(http.StatusOK)
			}
		})

		sb, err := client.GetSRVB(context.Background(), "zui_demo_o4")
		if err != nil {
			t.Fatalf("GetSRVB: %v", err)
		}
		if sb.Description != "Note srvb:v4" {
			t.Errorf("Description was corrupted by prefix stripping: %q", sb.Description)
		}
		if sb.BindingVersion != "V4" || sb.BindingCategory != "0" || sb.PublishLink != "/sap/bc/adt/businessservices/odatav4/publishjobs" || sb.ServiceURL == "" {
			t.Fatalf("unexpected GetSRVB metadata: %+v", sb)
		}

		// Pass lowercase serviceName to verify uppercasing in query and XML body
		res, err := client.PublishServiceBinding(context.Background(), "zui_demo_o4", "0001")
		if err != nil || res.Severity != "OK" {
			t.Fatalf("PublishServiceBinding(V4 UI): %+v, err=%v", res, err)
		}
		if postPath != "/sap/bc/adt/businessservices/odatav4/publishjobs" || !strings.Contains(postQuery, "servicename=ZUI_DEMO_O4") || !strings.Contains(postBody, `adtcore:name="ZUI_DEMO_O4"`) {
			t.Fatalf("unexpected V4 UI publish target: %s?%s body=%s", postPath, postQuery, postBody)
		}

		// Unpublish resolves unpublish link
		ures, err := client.UnpublishServiceBinding(context.Background(), "zui_demo_o4", "0001")
		if err != nil || ures.Severity != "OK" {
			t.Fatalf("UnpublishServiceBinding(V4 UI): %+v, err=%v", ures, err)
		}
		if postPath != "/sap/bc/adt/businessservices/odatav4/unpublishjobs" {
			t.Fatalf("unexpected unpublish target: %s", postPath)
		}
	})

	t.Run("untrusted atom:link hrefs are rejected and safe protocol fallback runs", func(t *testing.T) {
		for _, badHref := range []string{
			"https://evil.example/sap/bc/adt/businessservices/odatav4/publishjobs",
			"?action=pub",
			"/sap/bc/adt/programs/programs/zprod",
			"/sap/bc/adt/businessservices/../../programs/programs/zprod",
		} {
			targets := buildPublishTargets("publishjobs", "/sap/bc/adt/businessservices/bindings/zui_demo_o4", "ZUI_DEMO_O4", "0001", &ServiceBinding{
				BindingVersion: "V4",
				PublishLink:    badHref,
			})
			for _, tgt := range targets {
				if !strings.HasPrefix(tgt.path, "/sap/bc/adt/businessservices/") || strings.Contains(tgt.path, "..") || strings.Contains(tgt.path, "zprod") {
					t.Errorf("bad href %q produced unsafe target %+v", badHref, tgt)
				}
			}
		}
	})

	t.Run("GetSRVB 500 error fails closed instead of guessing V2", func(t *testing.T) {
		var postCalls int
		client, _, _ := newMockADTServer(t, func(w http.ResponseWriter, r *http.Request, _ string) {
			if r.Method == http.MethodPost {
				postCalls++
			}
			if r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/businessservices/bindings/") {
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = io.WriteString(w, "SAP internal error")
				return
			}
			w.WriteHeader(http.StatusOK)
		})
		if _, err := client.PublishServiceBinding(context.Background(), "ZUI_DEMO_O4", "0001"); err == nil {
			t.Fatal("expected PublishServiceBinding to fail closed on GetSRVB 500")
		}
		if postCalls != 0 {
			t.Fatalf("expected 0 POST calls on GetSRVB 500, got %d", postCalls)
		}
	})

	t.Run("OData V4 Web API without atom:link falls back to odatav4", func(t *testing.T) {
		var postPath string
		client, _, _ := newMockADTServer(t, func(w http.ResponseWriter, r *http.Request, _ string) {
			switch {
			case r.Method == http.MethodGet && r.URL.Path == "/sap/bc/adt/businessservices/bindings/zapi_demo_o4":
				_, _ = io.WriteString(w, `<?xml version="1.0" encoding="utf-8"?>
<srvb:serviceBinding xmlns:srvb="http://www.sap.com/adt/ddic/ServiceBindings" xmlns:adtcore="http://www.sap.com/adt/core" adtcore:name="ZAPI_DEMO_O4" adtcore:type="SRVB/SVB">
  <srvb:services srvb:name="ZAPI_DEMO_O4"><srvb:content srvb:version="0001"><srvb:serviceDefinition adtcore:name="ZAPI_DEMO"/></srvb:content></srvb:services>
  <srvb:binding srvb:category="1" srvb:type="ODATA" srvb:version="V4"/>
</srvb:serviceBinding>`)
			case r.Method == http.MethodPost:
				postPath = r.URL.Path
				w.WriteHeader(http.StatusNoContent) // empty body tolerated
			default:
				w.WriteHeader(http.StatusOK)
			}
		})

		res, err := client.PublishServiceBinding(context.Background(), "ZAPI_DEMO_O4", "0001")
		if err != nil || res.Severity != "OK" {
			t.Fatalf("PublishServiceBinding(V4 Web API): %+v, err=%v", res, err)
		}
		if postPath != "/sap/bc/adt/businessservices/odatav4/publishjobs" {
			t.Fatalf("got path %q, want odatav4/publishjobs", postPath)
		}
	})

	t.Run("OData V2 uses odatav2", func(t *testing.T) {
		var postPath string
		client, _, _ := newMockADTServer(t, func(w http.ResponseWriter, r *http.Request, _ string) {
			switch {
			case r.Method == http.MethodGet && r.URL.Path == "/sap/bc/adt/businessservices/bindings/zui_demo_o2":
				_, _ = io.WriteString(w, `<?xml version="1.0" encoding="utf-8"?>
<srvb:serviceBinding xmlns:srvb="http://www.sap.com/adt/ddic/ServiceBindings" xmlns:adtcore="http://www.sap.com/adt/core" adtcore:name="ZUI_DEMO_O2" adtcore:type="SRVB/SVB">
  <srvb:binding srvb:category="0" srvb:type="ODATA" srvb:version="V2"/>
</srvb:serviceBinding>`)
			case r.Method == http.MethodPost:
				postPath = r.URL.Path
				_, _ = io.WriteString(w, publishRespXML)
			default:
				w.WriteHeader(http.StatusOK)
			}
		})

		res, err := client.PublishServiceBinding(context.Background(), "ZUI_DEMO_O2", "0001")
		if err != nil || res.Severity != "OK" {
			t.Fatalf("PublishServiceBinding(V2): %+v, err=%v", res, err)
		}
		if postPath != "/sap/bc/adt/businessservices/odatav2/publishjobs" {
			t.Fatalf("got path %q, want odatav2/publishjobs", postPath)
		}
	})

	t.Run("AllowedPackages blocks PublishServiceBinding and UnpublishServiceBinding on foreign package", func(t *testing.T) {
		var postCalls int
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPost {
				postCalls++
			}
			if strings.Contains(r.URL.Path, "informationsystem/search") {
				_, _ = io.WriteString(w, `<?xml version="1.0" encoding="utf-8"?><adtcore:objectReferences xmlns:adtcore="http://www.sap.com/adt/core"><adtcore:objectReference adtcore:uri="/sap/bc/adt/businessservices/bindings/zui_demo_o4" adtcore:type="SRVB/SVB" adtcore:name="ZUI_DEMO_O4" adtcore:packageName="$TMP"/></adtcore:objectReferences>`)
				return
			}
			w.WriteHeader(http.StatusOK)
		}))
		defer srv.Close()

		c := NewClient(srv.URL, "TESTUSER", "secret", WithClient("001"), WithAllowedPackages("ZALLOWED*"))
		if _, err := c.PublishServiceBinding(context.Background(), "ZUI_DEMO_O4", "0001"); err == nil {
			t.Fatal("expected AllowedPackages refusal on PublishServiceBinding")
		}
		if _, err := c.UnpublishServiceBinding(context.Background(), "ZUI_DEMO_O4", "0001"); err == nil {
			t.Fatal("expected AllowedPackages refusal on UnpublishServiceBinding")
		}
		if postCalls != 0 {
			t.Fatalf("blocked Publish/UnpublishServiceBinding sent %d POST(s)", postCalls)
		}
	})
}

func TestAbapLanguageVersion_OmittedWhenEmpty_SetWhenProvided(t *testing.T) {
	// Package without abap_language_version must NOT emit adtcore:abapLanguageVersion
	pkgDefault := buildCreateObjectBody(CreateObjectOptions{
		ObjectType:  ObjectTypePackage,
		Name:        "$ZDEMO",
		Description: "Classic package",
	}, objectTypes[ObjectTypePackage], "TESTUSER")
	if strings.Contains(pkgDefault, "abapLanguageVersion") {
		t.Errorf("omitted AbapLanguageVersion leaked into package XML:\n%s", pkgDefault)
	}

	// Package with abap_language_version="5" MUST emit adtcore:abapLanguageVersion="5"
	pkgCloud := buildCreateObjectBody(CreateObjectOptions{
		ObjectType:          ObjectTypePackage,
		Name:                "$ZDEMO_CLOUD",
		Description:         "Cloud package",
		AbapLanguageVersion: "5",
	}, objectTypes[ObjectTypePackage], "TESTUSER")
	if !strings.Contains(pkgCloud, `adtcore:abapLanguageVersion="5"`) {
		t.Errorf("expected abapLanguageVersion=\"5\" in package XML:\n%s", pkgCloud)
	}

	// Standard object (CLAS) without abap_language_version omits attribute
	clasDefault := buildCreateObjectBody(CreateObjectOptions{
		ObjectType:  ObjectTypeClass,
		Name:        "ZCL_DEMO",
		Description: "Demo class",
		PackageName: "$TMP",
	}, objectTypes[ObjectTypeClass], "TESTUSER")
	if strings.Contains(clasDefault, "abapLanguageVersion") {
		t.Errorf("omitted AbapLanguageVersion leaked into class XML:\n%s", clasDefault)
	}

	// Standard object (CLAS) with abap_language_version="2" emits attribute
	clasKeyUser := buildCreateObjectBody(CreateObjectOptions{
		ObjectType:          ObjectTypeClass,
		Name:                "ZCL_DEMO",
		Description:         "Demo class",
		PackageName:         "$TMP",
		AbapLanguageVersion: "2",
	}, objectTypes[ObjectTypeClass], "TESTUSER")
	if !strings.Contains(clasKeyUser, `adtcore:abapLanguageVersion="2"`) {
		t.Errorf("expected abapLanguageVersion=\"2\" in class XML:\n%s", clasKeyUser)
	}
}

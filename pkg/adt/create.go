package adt

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// --- Create Object Operations ---

// CreatableObjectType defines types of ABAP objects that can be created.
type CreatableObjectType string

const (
	ObjectTypeProgram       CreatableObjectType = "PROG/P"
	ObjectTypeInclude       CreatableObjectType = "PROG/I"
	ObjectTypeClass         CreatableObjectType = "CLAS/OC"
	ObjectTypeInterface     CreatableObjectType = "INTF/OI"
	ObjectTypeFunctionGroup CreatableObjectType = "FUGR/F"
	ObjectTypeFunctionMod   CreatableObjectType = "FUGR/FF"
	ObjectTypeTable         CreatableObjectType = "TABL/DT"
	ObjectTypeStructure     CreatableObjectType = "TABL/DS"
	ObjectTypePackage       CreatableObjectType = "DEVC/K"
	ObjectTypeMessageClass  CreatableObjectType = "MSAG/N"
	// RAP / CDS object types
	ObjectTypeDCLS CreatableObjectType = "DCLS/DL"  // CDS Access Control Role
	ObjectTypeDDLX CreatableObjectType = "DDLX/EX"  // CDS Metadata Extension
	ObjectTypeDDLS CreatableObjectType = "DDLS/DF"  // CDS DDL Source
	ObjectTypeBDEF CreatableObjectType = "BDEF/BDO" // Behavior Definition
	ObjectTypeSRVD CreatableObjectType = "SRVD/SRV" // Service Definition
	ObjectTypeSRVB CreatableObjectType = "SRVB/SVB" // Service Binding
)

// NormalizeCreatableObjectType maps short aliases (e.g. "DCLS", "DDLX", "TABL", "STRU")
// to their canonical ADT CreatableObjectType values while preserving unknown values
// so callers still reject unsupported types.
func NormalizeCreatableObjectType(t CreatableObjectType) CreatableObjectType {
	switch strings.ToUpper(strings.TrimSpace(string(t))) {
	case "DCLS", "DCLS/DL":
		return ObjectTypeDCLS
	case "DDLX", "DDLX/EX":
		return ObjectTypeDDLX
	case "DDLS", "DDLS/DF":
		return ObjectTypeDDLS
	case "BDEF", "BDEF/BDO":
		return ObjectTypeBDEF
	case "SRVD", "SRVD/SRV":
		return ObjectTypeSRVD
	case "SRVB", "SRVB/SVB":
		return ObjectTypeSRVB
	case "TABL", "TABL/DT":
		return ObjectTypeTable
	case "STRU", "STRUCT", "TABL/DS":
		return ObjectTypeStructure
	default:
		return t
	}
}

// CreateObjectOptions contains options for creating a new ABAP object.
type CreateObjectOptions struct {
	ObjectType  CreatableObjectType `json:"objectType"`
	Name        string              `json:"name"`
	Description string              `json:"description"`
	PackageName string              `json:"packageName"`
	Transport   string              `json:"transport,omitempty"`
	// Chosen, when given, receives the request picked for a transportable
	// object created with no Transport named — reused or created — and why.
	Chosen      *TransportChoice `json:"-"`
	Responsible string           `json:"responsible,omitempty"`
	// For function modules - the function group name
	ParentName string `json:"parentName,omitempty"`
	// For packages - the software component (required for transportable packages)
	SoftwareComponent string `json:"softwareComponent,omitempty"`

	// RAP-specific options
	// For BDEF: the root CDS entity name (e.g., "ZTRAVEL" for define behavior for ZTRAVEL)
	RootEntity string `json:"rootEntity,omitempty"`
	// For BDEF: implementation type (managed, unmanaged, projection, interface, abstract)
	ImplementationType string `json:"implementationType,omitempty"`
	// For SRVB: the service definition name to bind
	ServiceDefinition string `json:"serviceDefinition,omitempty"`
	// For SRVB: binding type ("ODATA" for both V2 and V4)
	BindingType string `json:"bindingType,omitempty"`
	// For SRVB: binding version ("V2" or "V4")
	BindingVersion string `json:"bindingVersion,omitempty"`

	// IAM options
	// For SIA6: application type, e.g. "EXT" (external app) or "IBS"
	// (generated business service). Defaults to EXT.
	AppType string `json:"appType,omitempty"`
	// For SIA6: the object the app stands for, e.g. the generated communication
	// scenario on an IBS app. Empty for a plain external app.
	SecondaryID string `json:"secondaryID,omitempty"`
	// For SIA7: the business catalog receiving the app.
	BusinessCatalogID string `json:"businessCatalogID,omitempty"`
	// For SIA7: the IAM app being assigned.
	AppID string `json:"appID,omitempty"`

	// leavePartialObject is for the workflows that create a throwaway object
	// under a generated name (CheckABAP, ExecuteABAP). When the create fails
	// with anything but "already exists" and the probe then finds an object of
	// that name, nothing shows that this call created it: the name could have
	// been taken already, with the failure hiding the conflict. Such a caller
	// must never delete a stranger's object to tidy up after itself, so with
	// this set the object is left in place and reported, not deleted.
	leavePartialObject bool

	// For SRVB: category per SAP domain SRVB_BND_CATEGORY:
	// "0" = UI (User Interface), "1" = A2X (Application to X users, i.e. Web API)
	BindingCategory string `json:"bindingCategory,omitempty"`

	// For BDEF: source code (required for creation - ADT API embeds source in creation request)
	Source string `json:"source,omitempty"`

	// For MSAG/DCLS/DDLX/TABL/STRU: the original language as an ISO code ("EN", "DE");
	// the session language when empty.
	MasterLanguage string `json:"masterLanguage,omitempty"`

	// Optional ABAP language version (e.g. "5" for ABAP for Cloud Development,
	// "2" for Key User). Omitted from XML when empty to inherit from package TDEVC.
	AbapLanguageVersion string `json:"abapLanguageVersion,omitempty"`
}

// objectTypeInfo contains metadata for creating object types.
type objectTypeInfo struct {
	creationPath string
	rootName     string
	namespace    string
	// bodyBuilder, when set, replaces the generic create payload for this type.
	// Types whose ADT resource needs a nested <content> block register one from
	// their own file, so a new type is additive rather than another branch in
	// buildCreateObjectBody.
	bodyBuilder func(opts CreateObjectOptions, typeInfo objectTypeInfo, responsible string) string
}

var objectTypes = map[CreatableObjectType]objectTypeInfo{
	ObjectTypeProgram: {
		creationPath: "/sap/bc/adt/programs/programs",
		rootName:     "program:abapProgram",
		namespace:    `xmlns:program="http://www.sap.com/adt/programs/programs"`,
	},
	ObjectTypeInclude: {
		creationPath: "/sap/bc/adt/programs/includes",
		rootName:     "include:abapInclude",
		namespace:    `xmlns:include="http://www.sap.com/adt/programs/includes"`,
	},
	ObjectTypeClass: {
		creationPath: "/sap/bc/adt/oo/classes",
		rootName:     "class:abapClass",
		namespace:    `xmlns:class="http://www.sap.com/adt/oo/classes"`,
	},
	ObjectTypeInterface: {
		creationPath: "/sap/bc/adt/oo/interfaces",
		rootName:     "intf:abapInterface",
		namespace:    `xmlns:intf="http://www.sap.com/adt/oo/interfaces"`,
	},
	ObjectTypeFunctionGroup: {
		creationPath: "/sap/bc/adt/functions/groups",
		rootName:     "group:abapFunctionGroup",
		namespace:    `xmlns:group="http://www.sap.com/adt/functions/groups"`,
	},
	ObjectTypeFunctionMod: {
		creationPath: "/sap/bc/adt/functions/groups/%s/fmodules",
		rootName:     "fmodule:abapFunctionModule",
		namespace:    `xmlns:fmodule="http://www.sap.com/adt/functions/fmodules"`,
	},
	ObjectTypeMessageClass: {
		creationPath: "/sap/bc/adt/messageclass",
		rootName:     "mc:messageClass",
		namespace:    `xmlns:mc="http://www.sap.com/adt/MessageClass"`,
		bodyBuilder:  messageClassCreateBody,
	},
	ObjectTypePackage: {
		creationPath: "/sap/bc/adt/packages",
		rootName:     "pack:package",
		namespace:    `xmlns:pack="http://www.sap.com/adt/packages"`,
	},
	// RAP / CDS object types
	ObjectTypeDCLS: {
		creationPath: "/sap/bc/adt/acm/dcl/sources",
		rootName:     "dcl:dclSource",
		namespace:    `xmlns:dcl="http://www.sap.com/adt/acm/dcl"`,
	},
	ObjectTypeDDLX: {
		creationPath: "/sap/bc/adt/ddic/ddlx/sources",
		rootName:     "ddlx:ddlxSource",
		namespace:    `xmlns:ddlx="http://www.sap.com/adt/ddic/ddlxsources"`,
	},
	ObjectTypeDDLS: {
		creationPath: "/sap/bc/adt/ddic/ddl/sources",
		rootName:     "ddl:ddlSource",
		namespace:    `xmlns:ddl="http://www.sap.com/adt/ddic/ddlsources"`,
	},
	ObjectTypeBDEF: {
		creationPath: "/sap/bc/adt/bo/behaviordefinitions",
		rootName:     "bdef:behaviorDefinition",
		namespace:    `xmlns:bdef="http://www.sap.com/adt/bo/behaviordefinitions"`,
	},
	ObjectTypeSRVD: {
		creationPath: "/sap/bc/adt/ddic/srvd/sources",
		rootName:     "srvd:srvdSource",
		namespace:    `xmlns:srvd="http://www.sap.com/adt/ddic/srvdsources"`,
	},
	ObjectTypeSRVB: {
		creationPath: "/sap/bc/adt/businessservices/bindings",
		rootName:     "srvb:serviceBinding",
		namespace:    `xmlns:srvb="http://www.sap.com/adt/ddic/ServiceBindings"`,
	},
	ObjectTypeTable: {
		creationPath: "/sap/bc/adt/ddic/tables",
		rootName:     "blue:blueSource",
		namespace:    `xmlns:blue="http://www.sap.com/wbobj/blue"`,
	},
	ObjectTypeStructure: {
		creationPath: "/sap/bc/adt/ddic/structures",
		rootName:     "blue:blueSource",
		namespace:    `xmlns:blue="http://www.sap.com/wbobj/blue"`,
	},
}

// CreateObject creates a new ABAP object.
// IMPORTANT: This function validates package existence BEFORE calling SAP ADT CreateObject API.
// This prevents orphan ENQUEUE locks that SAP creates internally during CreateObject
// before validating the request. These orphan locks can only be cleared via SM12.
func (c *Client) CreateObject(ctx context.Context, opts CreateObjectOptions) error {
	opts.ObjectType = NormalizeCreatableObjectType(opts.ObjectType)
	typeInfo, ok := objectTypes[opts.ObjectType]
	if !ok {
		return fmt.Errorf("unsupported object type: %s", opts.ObjectType)
	}

	opts.Name = strings.ToUpper(opts.Name)
	opts.PackageName = strings.ToUpper(opts.PackageName)

	// For package creation, check the package being created (opts.Name), not the parent (opts.PackageName)
	packageToCheck := opts.PackageName
	if opts.ObjectType == ObjectTypePackage {
		packageToCheck = opts.Name
	}

	// Unified mutation policy gate (op type + package + transport)
	if err := c.checkMutation(ctx, MutationContext{
		Op:        OpCreate,
		OpName:    "CreateObject",
		Package:   packageToCheck,
		Transport: opts.Transport,
	}); err != nil {
		return err
	}

	// A function module is created inside its function group, and the group
	// is the object SAP writes to: the module's own PackageName is only what
	// the caller says. Check the group's package too, so a module cannot be
	// added to a group in a foreign package. Fails closed when the group has
	// no name or its package does not resolve.
	if err := c.checkCreateParentPackage(ctx, opts); err != nil {
		return err
	}

	// A transportable object with no request named: pick one the way the
	// editor would, rather than let SAP generate a request per write.
	if opts.Transport == "" && opts.ObjectType != ObjectTypePackage && opts.PackageName != "" && !strings.HasPrefix(opts.PackageName, "$") && c.config.Safety.TransportChoice != "off" {
		if objectURL, uerr := c.buildObjectURLWithParent(opts.ObjectType, opts.Name, opts.ParentName); uerr == nil {
			choice := c.planTransport(ctx, "", objectURL, opts.PackageName)
			if choice.Err != nil {
				return choice.Err
			}
			if choice.Transport != "" {
				if err := c.checkTransportableEdit(choice.Transport, "CreateObject"); err != nil {
					return err
				}
				opts.Transport = choice.Transport
			}
			if opts.Chosen != nil {
				*opts.Chosen = *choice
			}
		}
	}

	// Package creation validation: local packages always allowed, transportable requires opt-in
	if opts.ObjectType == ObjectTypePackage && !strings.HasPrefix(opts.Name, "$") {
		// Transportable package - check if transports are enabled
		if !c.config.Safety.EnableTransports && !c.config.Safety.AllowTransportableEdits {
			return fmt.Errorf("creating transportable packages requires --enable-transports or --allow-transportable-edits flag. Package: %s", opts.Name)
		}
		// Transportable package requires a transport request
		if opts.Transport == "" {
			return fmt.Errorf("transport request is required for creating transportable package %s", opts.Name)
		}
	}

	// CRITICAL: Validate package exists BEFORE calling SAP ADT CreateObject API.
	// SAP ADT creates ENQUEUE locks internally BEFORE validating the request.
	// If package doesn't exist, SAP fails but leaves the lock orphaned.
	// These orphan locks can only be cleared via SM12 transaction.
	// By checking first, we prevent this scenario entirely.
	if opts.ObjectType != ObjectTypePackage && opts.PackageName != "" {
		if !c.packageExists(ctx, opts.PackageName) {
			return fmt.Errorf("package %s does not exist - create it first to avoid orphan locks", opts.PackageName)
		}
	}

	// Build creation URL
	creationURL := creationURLFor(opts, typeInfo)

	// Build request body with current user as default responsible
	defaultResponsible := c.config.Username
	if defaultResponsible == "" {
		defaultResponsible = "DDIC" // Fallback to standard development user
	}

	params := url.Values{}
	if opts.Transport != "" {
		params.Set("corrNr", opts.Transport)
	}

	// Type-specific content types, accept headers, master language defaults, and 415 fallbacks.
	contentType := "application/*"
	acceptHeader := ""
	var fallbackCTs []string
	var discoveryCategory string

	switch opts.ObjectType {
	case ObjectTypeDDLS:
		contentType = "application/vnd.sap.adt.ddl.source+xml"
		fallbackCTs = []string{
			"application/vnd.sap.adt.ddl.sources+xml",
			"application/vnd.sap.adt.ddl.source.v1+xml",
			"application/*",
		}
		discoveryCategory = "http://www.sap.com/adt/categories/ddic/ddlsources"
		if opts.MasterLanguage == "" {
			opts.MasterLanguage = c.config.Language
		}
	case ObjectTypeSRVD:
		contentType = "application/vnd.sap.adt.ddic.srvd.v1+xml"
		fallbackCTs = []string{
			"application/vnd.sap.adt.ddic.srvdsources+xml",
			"application/*",
		}
		discoveryCategory = "http://www.sap.com/adt/categories/ddic/srvdsources"
		if opts.MasterLanguage == "" {
			opts.MasterLanguage = c.config.Language
		}
	case ObjectTypeDCLS:
		contentType = "application/vnd.sap.adt.acm.dcl.source.v1+xml"
		fallbackCTs = []string{"application/vnd.sap.adt.acm.dcl.sources+xml"}
		discoveryCategory = "http://www.sap.com/adt/categories/acm/dclsources"
		if opts.MasterLanguage == "" {
			opts.MasterLanguage = c.config.Language
		}
	case ObjectTypeDDLX:
		contentType = "application/vnd.sap.adt.ddic.ddlx.v1+xml"
		fallbackCTs = []string{"application/vnd.sap.adt.ddic.ddlx.source.v1+xml"}
		discoveryCategory = "http://www.sap.com/adt/categories/ddic/ddlxsources"
		if opts.MasterLanguage == "" {
			opts.MasterLanguage = c.config.Language
		}
	case ObjectTypeBDEF:
		contentType = "application/vnd.sap.adt.blues.v1+xml"
	case ObjectTypeMessageClass:
		contentType = "application/vnd.sap.adt.mc.messageclass+xml"
		if opts.MasterLanguage == "" {
			opts.MasterLanguage = c.config.Language
		}
	case ObjectTypeTable:
		contentType = "application/vnd.sap.adt.tables.v2+xml"
		acceptHeader = "application/vnd.sap.adt.tables.v2+xml"
		fallbackCTs = []string{"application/vnd.sap.adt.tables.v1+xml", "application/*"}
		if opts.MasterLanguage == "" {
			opts.MasterLanguage = c.config.Language
		}
	case ObjectTypeStructure:
		contentType = "application/vnd.sap.adt.structures.v2+xml"
		acceptHeader = "application/vnd.sap.adt.structures.v2+xml"
		fallbackCTs = []string{"application/vnd.sap.adt.structures.v1+xml", "application/*"}
		if opts.MasterLanguage == "" {
			opts.MasterLanguage = c.config.Language
		}
	}

	body := buildCreateObjectBody(opts, typeInfo, defaultResponsible)

	postCreate := func(ct string) error {
		accept := acceptHeader
		// When falling back to another media type on 415, don't pin an
		// incompatible v2 Accept header.
		if accept != "" && !strings.EqualFold(ct, contentType) {
			accept = ct
		}
		_, reqErr := c.transport.Request(ctx, creationURL, &RequestOptions{
			Method:      http.MethodPost,
			Query:       params,
			Body:        []byte(body),
			ContentType: ct,
			Accept:      accept,
		})
		return reqErr
	}

	// First attempt
	usedCT := contentType
	err := postCreate(usedCT)

	// On 415 Unsupported Media Type, consult ADT discovery and try release-specific fallbacks.
	if isUnsupportedMediaType(err) && (len(fallbackCTs) > 0 || discoveryCategory != "") {
		tried := map[string]bool{strings.ToLower(usedCT): true}
		var candidates []string
		if discoveryCategory != "" {
			for _, discovered := range c.discoverCollectionAcceptTypes(ctx, creationURL, discoveryCategory) {
				if !tried[strings.ToLower(discovered)] {
					tried[strings.ToLower(discovered)] = true
					candidates = append(candidates, discovered)
				}
			}
		}
		for _, fb := range fallbackCTs {
			if !tried[strings.ToLower(fb)] {
				tried[strings.ToLower(fb)] = true
				candidates = append(candidates, fb)
			}
		}
		for _, cand := range candidates {
			usedCT = cand
			err = postCreate(usedCT)
			if !isUnsupportedMediaType(err) {
				break
			}
		}
	}

	// If we hit a lock conflict, try to clean up orphan lock and retry once
	if isLockConflictError(err) {
		// Get the object URL for lock cleanup
		objectURL := GetObjectURL(opts.ObjectType, opts.Name, opts.ParentName)
		if objectURL != "" {
			c.tryCleanupOrphanLock(ctx, objectURL)

			// Retry creation
			err = postCreate(usedCT)
		}
	}

	if err != nil {
		// reconcileFailedCreate probes whether SAP persisted the object
		// before the request failed and runs best-effort compensating
		// cleanup if so. On a clean pre-persistence failure it returns
		// the original error unchanged; on partial persistence it
		// returns a *PartialCreateError wrapping the original error and
		// describing what cleanup was attempted.
		recErr := c.reconcileFailedCreate(ctx, opts, fmt.Errorf("creating object: %w", err))
		return recErr
	}

	return nil
}

// checkCreateParentPackage checks, under a package whitelist, the package of
// the existing object a new one is created inside. Only function modules are
// created that way through CreateObject; class includes are gated on their
// class by CreateTestInclude. Without a whitelist it does nothing and sends
// nothing.
func (c *Client) checkCreateParentPackage(ctx context.Context, opts CreateObjectOptions) error {
	if len(c.config.Safety.AllowedPackages) == 0 || opts.ObjectType != ObjectTypeFunctionMod {
		return nil
	}
	parent := strings.TrimSpace(opts.ParentName)
	if parent == "" {
		return fmt.Errorf("CreateObject: function module %s names no function group, so its package cannot be checked against the allowed packages", opts.Name)
	}
	if err := c.CheckObjectPackageByName(ctx, "FUGR", parent); err != nil {
		return fmt.Errorf("CreateObject: function group %s of function module %s: %w", strings.ToUpper(parent), opts.Name, err)
	}
	return nil
}

// creationURLFor is the collection a new object is POSTed to. A function
// module's is inside its group, and a namespaced group ("/NS/GROUP") has to be
// escaped like every other object URL, or the POST goes to
// .../groups//NS/GROUP/fmodules and comes back 404.
func creationURLFor(opts CreateObjectOptions, typeInfo objectTypeInfo) string {
	if opts.ObjectType == ObjectTypeFunctionMod && opts.ParentName != "" {
		return fmt.Sprintf(typeInfo.creationPath, url.PathEscape(strings.ToLower(opts.ParentName)))
	}
	return typeInfo.creationPath
}

func abapLanguageVersionAttr(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return ""
	}
	return fmt.Sprintf("\n  adtcore:abapLanguageVersion=\"%s\"", escapeXML(v))
}

func isUnsupportedMediaType(err error) bool {
	if err == nil {
		return false
	}
	var apiErr *APIError
	return errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusUnsupportedMediaType
}

// discoverCollectionAcceptTypes reads ADT discovery and returns concrete XML
// <accept> media types advertised for the collection matching category or collectionPath.
func (c *Client) discoverCollectionAcceptTypes(ctx context.Context, collectionPath, category string) []string {
	var out []string
	seen := map[string]bool{}
	for _, discPath := range []string{"/sap/bc/adt/core/discovery", "/sap/bc/adt/discovery"} {
		resp, err := c.transport.Request(ctx, discPath, &RequestOptions{
			Method: http.MethodGet,
			Accept: "application/atomsvc+xml, application/xml;q=0.9, */*;q=0.8",
		})
		if err != nil || resp == nil || len(resp.Body) == 0 {
			continue
		}
		for _, ct := range parseDiscoveryAcceptTypes(resp.Body, collectionPath, category) {
			if !seen[strings.ToLower(ct)] {
				seen[strings.ToLower(ct)] = true
				out = append(out, ct)
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	return out
}

func isConcreteXMLMediaType(mt string) bool {
	if i := strings.Index(mt, ";"); i >= 0 {
		mt = mt[:i]
	}
	mt = strings.ToLower(strings.TrimSpace(mt))
	if mt == "" || strings.Contains(mt, "*") {
		return false
	}
	return mt == "application/xml" || mt == "text/xml" || strings.HasSuffix(mt, "+xml")
}

func parseDiscoveryAcceptTypes(data []byte, collectionPath, category string) []string {
	type discCategory struct {
		Scheme string `xml:"scheme,attr"`
		Term   string `xml:"term,attr"`
	}
	type discCollection struct {
		Href       string         `xml:"href,attr"`
		Accept     []string       `xml:"accept"`
		Categories []discCategory `xml:"category"`
	}
	type discWorkspace struct {
		Collections []discCollection `xml:"collection"`
	}
	type discService struct {
		Workspaces []discWorkspace `xml:"workspace"`
	}
	var svc discService
	if err := xml.Unmarshal(data, &svc); err != nil {
		return nil
	}
	normPath := func(href string) string {
		if u, err := url.Parse(strings.TrimSpace(href)); err == nil && u.Path != "" {
			href = u.Path
		}
		return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(href)), "/")
	}
	wantPath := normPath(collectionPath)
	var out []string
	seen := map[string]bool{}
	for _, ws := range svc.Workspaces {
		for _, col := range ws.Collections {
			matched := false
			if wantPath != "" {
				gotPath := normPath(col.Href)
				if gotPath == wantPath || strings.HasSuffix(gotPath, wantPath) {
					matched = true
				}
			}
			if !matched && category != "" {
				for _, cat := range col.Categories {
					if strings.EqualFold(cat.Scheme, category) || strings.EqualFold(cat.Term, category) ||
						strings.EqualFold(strings.TrimSuffix(cat.Scheme, "/")+"/"+strings.TrimPrefix(cat.Term, "/"), category) {
						matched = true
						break
					}
				}
			}
			if !matched {
				continue
			}
			for _, a := range col.Accept {
				a = strings.TrimSpace(a)
				if isConcreteXMLMediaType(a) && !seen[strings.ToLower(a)] {
					seen[strings.ToLower(a)] = true
					out = append(out, a)
				}
			}
		}
	}
	return out
}

func buildCreateObjectBody(opts CreateObjectOptions, typeInfo objectTypeInfo, defaultResponsible string) string {
	responsible := opts.Responsible
	if responsible == "" {
		responsible = defaultResponsible
	}
	langVerAttr := abapLanguageVersionAttr(opts.AbapLanguageVersion)

	// A type that registered its own builder owns its whole payload.
	if typeInfo.bodyBuilder != nil {
		return typeInfo.bodyBuilder(opts, typeInfo, responsible)
	}

	// For packages, use special structure with attributes element
	// Local packages use "LOCAL" software component, transportable packages need explicit component
	if opts.ObjectType == ObjectTypePackage {
		// Determine software component based on package type
		softwareComponent := "LOCAL"
		transportLayer := ""
		if !strings.HasPrefix(opts.Name, "$") {
			// Transportable package - use provided software component or empty
			// SAP requires explicit software component for transportable packages
			softwareComponent = opts.SoftwareComponent
		}
		return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<%s %s xmlns:adtcore="http://www.sap.com/adt/core"
  adtcore:description="%s"
  adtcore:name="%s"
  adtcore:type="%s"
  adtcore:responsible="%s"%s>
  <pack:attributes pack:packageType="development"/>
  <pack:superPackage adtcore:name="%s" adtcore:type="DEVC/K"/>
  <pack:applicationComponent/>
  <pack:transport>
    <pack:softwareComponent pack:name="%s"/>
    <pack:transportLayer pack:name="%s"/>
  </pack:transport>
  <pack:translation/>
  <pack:useAccesses/>
  <pack:packageInterfaces/>
  <pack:subPackages/>
</%s>`,
			typeInfo.rootName, typeInfo.namespace,
			escapeXML(opts.Description),
			escapeXML(opts.Name),
			escapeXML(string(opts.ObjectType)),
			escapeXML(responsible),
			langVerAttr,
			escapeXML(opts.PackageName),
			escapeXML(softwareComponent),
			escapeXML(transportLayer),
			typeInfo.rootName)
	}

	// For function modules, reference the function group
	if opts.ObjectType == ObjectTypeFunctionMod {
		return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<%s %s xmlns:adtcore="http://www.sap.com/adt/core"
  adtcore:description="%s"
  adtcore:name="%s"
  adtcore:type="%s"
  adtcore:responsible="%s"%s>
  <adtcore:containerRef adtcore:name="%s" adtcore:type="FUGR/F"
    adtcore:uri="/sap/bc/adt/functions/groups/%s"/>
</%s>`,
			typeInfo.rootName, typeInfo.namespace,
			escapeXML(opts.Description),
			escapeXML(opts.Name),
			escapeXML(string(opts.ObjectType)),
			escapeXML(responsible),
			langVerAttr,
			escapeXML(strings.ToUpper(opts.ParentName)),
			escapeXML(url.PathEscape(strings.ToLower(opts.ParentName))),
			typeInfo.rootName)
	}

	// For SRVD (Service Definition), include the srvdSourceType attribute
	if opts.ObjectType == ObjectTypeSRVD {
		langAttr := ""
		if lang := strings.ToUpper(strings.TrimSpace(opts.MasterLanguage)); lang != "" {
			langAttr = fmt.Sprintf("\n  adtcore:masterLanguage=\"%s\"", escapeXML(lang))
		}
		return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<%s %s xmlns:adtcore="http://www.sap.com/adt/core"
  adtcore:description="%s"
  adtcore:name="%s"
  adtcore:type="%s"
  adtcore:responsible="%s"
  srvd:srvdSourceType="S"%s%s>
  <adtcore:packageRef adtcore:name="%s"/>
</%s>`,
			typeInfo.rootName, typeInfo.namespace,
			escapeXML(opts.Description),
			escapeXML(opts.Name),
			escapeXML(string(opts.ObjectType)),
			escapeXML(responsible),
			langAttr,
			langVerAttr,
			escapeXML(opts.PackageName),
			typeInfo.rootName)
	}

	// For SRVB (Service Binding), include service definition and binding info
	if opts.ObjectType == ObjectTypeSRVB {
		bindingType := strings.ToUpper(strings.TrimSpace(opts.BindingType))
		if bindingType == "" {
			bindingType = "ODATA"
		}
		bindingVersion := strings.ToUpper(strings.TrimSpace(opts.BindingVersion))
		if bindingVersion == "" {
			bindingVersion = "V2"
		}
		bindingCategory := strings.TrimSpace(opts.BindingCategory)
		if bindingCategory == "" {
			bindingCategory = "0" // UI (SRVB_BND_CATEGORY: 0=UI, 1=A2X/Web API)
		}
		serviceDef := strings.ToUpper(strings.TrimSpace(opts.ServiceDefinition))
		return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<%s %s xmlns:adtcore="http://www.sap.com/adt/core"
  adtcore:description="%s"
  adtcore:name="%s"
  adtcore:type="%s"
  adtcore:responsible="%s"%s>
  <adtcore:packageRef adtcore:name="%s"/>
  <srvb:services srvb:name="%s">
    <srvb:content srvb:version="0001">
      <srvb:serviceDefinition adtcore:name="%s"/>
    </srvb:content>
  </srvb:services>
  <srvb:binding srvb:category="%s" srvb:type="%s" srvb:version="%s">
    <srvb:implementation adtcore:name=""/>
  </srvb:binding>
</%s>`,
			typeInfo.rootName, typeInfo.namespace,
			escapeXML(opts.Description),
			escapeXML(opts.Name),
			escapeXML(string(opts.ObjectType)),
			escapeXML(responsible),
			langVerAttr,
			escapeXML(opts.PackageName),
			escapeXML(opts.Name),
			escapeXML(serviceDef),
			escapeXML(bindingCategory),
			escapeXML(bindingType),
			escapeXML(bindingVersion),
			typeInfo.rootName)
	}

	// For BDEF (Behavior Definition), use blue:blueSource as root element
	// ADT API expects this specific format (discovered from existing BDEFs)
	if opts.ObjectType == ObjectTypeBDEF {
		// BDEF creation uses blue:blueSource as root, source is set separately via PUT
		return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<blue:blueSource xmlns:blue="http://www.sap.com/wbobj/blue" xmlns:adtcore="http://www.sap.com/adt/core"
  adtcore:description="%s"
  adtcore:name="%s"
  adtcore:type="%s"
  adtcore:responsible="%s"%s>
  <adtcore:packageRef adtcore:name="%s"/>
</blue:blueSource>`,
			escapeXML(opts.Description),
			escapeXML(opts.Name),
			escapeXML(string(opts.ObjectType)),
			escapeXML(responsible),
			langVerAttr,
			escapeXML(opts.PackageName))
	}

	// DCLS (CDS Access Control Role)
	if opts.ObjectType == ObjectTypeDCLS {
		language := strings.ToUpper(strings.TrimSpace(opts.MasterLanguage))
		if language == "" {
			language = "EN"
		}
		return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<%s %s xmlns:adtcore="http://www.sap.com/adt/core"
  adtcore:type="%s"
  adtcore:name="%s"
  adtcore:description="%s"
  adtcore:masterLanguage="%s"%s>
  <adtcore:packageRef adtcore:name="%s"/>
</%s>`,
			typeInfo.rootName, typeInfo.namespace,
			escapeXML(string(opts.ObjectType)),
			escapeXML(opts.Name),
			escapeXML(opts.Description),
			escapeXML(language),
			langVerAttr,
			escapeXML(opts.PackageName),
			typeInfo.rootName)
	}

	// DDLX requires a language and a fully qualified package reference.
	if opts.ObjectType == ObjectTypeDDLX {
		language := strings.ToUpper(strings.TrimSpace(opts.MasterLanguage))
		if language == "" {
			language = "EN"
		}
		return fmt.Sprintf(`<?xml version="1.0" encoding="utf-8"?>
<%s %s xmlns:adtcore="http://www.sap.com/adt/core"
  adtcore:name="%s"
  adtcore:type="%s"
  adtcore:description="%s"
  adtcore:language="%s"%s>
  <adtcore:packageRef
      adtcore:uri="/sap/bc/adt/packages/%s"
      adtcore:type="DEVC/K"
      adtcore:name="%s"/>
</%s>`, typeInfo.rootName, typeInfo.namespace, escapeXML(opts.Name), escapeXML(string(opts.ObjectType)),
			escapeXML(opts.Description), escapeXML(language), langVerAttr,
			escapeXML(url.PathEscape(strings.ToLower(opts.PackageName))), escapeXML(opts.PackageName), typeInfo.rootName)
	}

	// DDIC tables (TABL/DT) and structures (TABL/DS) use blue:blueSource.
	if opts.ObjectType == ObjectTypeTable || opts.ObjectType == ObjectTypeStructure {
		langAttr := ""
		if lang := strings.ToUpper(strings.TrimSpace(opts.MasterLanguage)); lang != "" {
			langAttr = fmt.Sprintf("\n  adtcore:masterLanguage=\"%s\"", escapeXML(lang))
		}
		return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<%s %s xmlns:adtcore="http://www.sap.com/adt/core"
  adtcore:name="%s"
  adtcore:type="%s"
  adtcore:description="%s"%s%s>
  <adtcore:packageRef adtcore:name="%s"/>
</%s>`,
			typeInfo.rootName, typeInfo.namespace,
			escapeXML(opts.Name),
			escapeXML(string(opts.ObjectType)),
			escapeXML(opts.Description),
			langAttr,
			langVerAttr,
			escapeXML(opts.PackageName),
			typeInfo.rootName)
	}

	// Standard object creation (DDLS uses standard body, plus optional masterLanguage)
	langAttr := ""
	if opts.ObjectType == ObjectTypeDDLS {
		if lang := strings.ToUpper(strings.TrimSpace(opts.MasterLanguage)); lang != "" {
			langAttr = fmt.Sprintf("\n  adtcore:masterLanguage=\"%s\"", escapeXML(lang))
		}
	}
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<%s %s xmlns:adtcore="http://www.sap.com/adt/core"
  adtcore:description="%s"
  adtcore:name="%s"
  adtcore:type="%s"
  adtcore:responsible="%s"%s%s>
  <adtcore:packageRef adtcore:name="%s"/>
</%s>`,
		typeInfo.rootName, typeInfo.namespace,
		escapeXML(opts.Description),
		escapeXML(opts.Name),
		escapeXML(string(opts.ObjectType)),
		escapeXML(responsible),
		langAttr,
		langVerAttr,
		escapeXML(opts.PackageName),
		typeInfo.rootName)
}

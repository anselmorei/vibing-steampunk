// Package mcp provides the MCP server implementation for ABAP ADT tools.
// tools_zee.go defines the --mode zee clean-core ADT HTTP toolset allowlist
// and the Zee-only standalone wrappers for ADT-native AMDP debugging.
package mcp

import (
	"context"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/oisee/vibing-steampunk/pkg/adt"
)

// zeeToolSet returns the allowlist of pure ADT HTTP tools exposed in --mode zee.
//
// Design invariants:
//   - Zero universal SAP router (blocked by Collab & Zee Dev security gates).
//   - Zero ZADT_VSP WebSocket / RFC-proxy / custom-ABAP tools (CallRFC, MoveObject,
//     GetAbapHelp, InstallZADTVSP, GitTypes, GitExport, ZADT_VSP AMDP*, Report/Spool).
//   - Zero embedded Lua scripting, ExecuteABAP, RunClass, DebuggerStep, or manual Lock/Unlock.
//   - Covers 100% of Collab VSP_READ_TOOLS that exist in vsp, all Zee Dev hooks/agents
//     (deploy-sap, sap-trace, sap-async, sap-slice, sap-auth, sap-flight, capture-mcp),
//     pure-ADT abapGit ZIP deploy, UI5/Fiori BSP, and ADT-native AMDP debugging.
func zeeToolSet() map[string]bool {
	return map[string]bool{
		// Source, DDIC & Object Reads (15)
		"GetSource":          true,
		"GetProgram":         true,
		"GetFunction":        true,
		"GetInclude":         true,
		"GetFunctionGroup":   true,
		"GetClassInfo":       true,
		"GetClassInclude":    true,
		"GetObjectStructure": true,
		"GetTable":           true,
		"GetTableContents":   true,
		"RunQuery":           true,
		"GetPackage":         true,
		"GetTransaction":     true,
		"GetMessages":        true,
		"ExportToFile":       true,

		// Search, Code Intelligence & Clean Core Analysis (6)
		"SearchObject":       true,
		"GrepPackages":       true,
		"FindReferences":     true,
		"GetCallersOf":       true,
		"GetCallGraph":       true,
		"GetAPIReleaseState": true,

		// Version History & System Info (5)
		"GetRevisions":      true,
		"GetRevisionSource": true,
		"CompareVersions":   true,
		"GetSystemInfo":     true,
		"GetConnectionInfo": true,

		// Runtime Diagnostics: ST22 Dumps, SLG1 Logs, SAT & ST05 Traces (11)
		"ListDumps":          true,
		"GetDump":            true,
		"GetApplicationLog":  true,
		"ListTraces":         true,
		"GetTrace":           true,
		"CreateTraceRequest": true,
		"ListTraceRequests":  true,
		"DeleteTraceRequest": true,
		"DeleteTrace":        true,
		"GetSQLTraceState":   true,
		"ListSQLTraces":      true,

		// DEV Deployment, Checks, Activation, Unit Tests, ATC, Coverage & SRVB (19)
		"DeployFromFile":          true,
		"ImportFromFile":          true,
		"CreateObject":            true,
		"CreateTable":             true,
		"CreateTestInclude":       true,
		"UpdateSource":            true,
		"UpdateClassInclude":      true,
		"EditSource":              true,
		"Activate":                true,
		"ActivateMultiple":        true,
		"DeleteObject":            true,
		"GetInactiveObjects":      true,
		"SyntaxCheck":             true,
		"RunATCCheck":             true,
		"GetCheckRunResults":      true,
		"RunUnitTests":            true,
		"GetCodeCoverage":         true,
		"PublishServiceBinding":   true,
		"UnpublishServiceBinding": true,

		// Pure-ADT abapGit (2)
		"DeployZip":        true,
		"ListDependencies": true,

		// ABAP Flight Recorder / Stateful ADT HTTP Debugger (8; no DebuggerStep)
		"SetBreakpoint":        true,
		"GetBreakpoints":       true,
		"DeleteBreakpoint":     true,
		"DebuggerListen":       true,
		"DebuggerAttach":       true,
		"DebuggerDetach":       true,
		"DebuggerGetStack":     true,
		"DebuggerGetVariables": true,

		// Transports — Pure ADT HTTP (5)
		"ListTransports":    true,
		"GetTransport":      true,
		"GetUserTransports": true,
		"GetTransportInfo":  true,
		"ReleaseTransport":  true,

		// UI5 / Fiori BSP — Pure ADT HTTP (7)
		"UI5ListApps":       true,
		"UI5GetApp":         true,
		"UI5GetFileContent": true,
		"UI5UploadFile":     true,
		"UI5DeleteFile":     true,
		"UI5CreateApp":      true,
		"UI5DeleteApp":      true,

		// AMDP (HANA SQLScript) Debugger — Pure ADT HTTP, Zee-only standalone wrappers (4)
		"AMDPADTStart":         true,
		"AMDPADTSetBreakpoint": true,
		"AMDPADTAwait":         true,
		"AMDPADTStop":          true,
	}
}

// registerZeeOnlyTools registers pure-ADT standalone tools that are exposed
// exclusively in --mode zee so upstream focused/expert/hyperfocused tool
// registries and golden snapshots remain untouched.
func (s *Server) registerZeeOnlyTools(shouldRegister func(string) bool) {
	if shouldRegister("AMDPADTStart") {
		s.mcpServer.AddTool(mcp.NewTool("AMDPADTStart",
			mcp.WithDescription("Start an ADT-native AMDP (HANA SQLScript) debug session over standard SAP ADT HTTP (/sap/bc/adt/amdp/debugger/*) with no ZADT_VSP required."),
			mcp.WithString("user",
				mcp.Description("SAP user to debug (defaults to the connected logon user)"),
			),
		), s.handleAMDPADTStart)
	}

	if shouldRegister("AMDPADTSetBreakpoint") {
		s.mcpServer.AddTool(mcp.NewTool("AMDPADTSetBreakpoint",
			mcp.WithDescription("Set a line breakpoint inside an AMDP method body over standard SAP ADT HTTP (requires an active AMDPADTStart session; no ZADT_VSP required)."),
			mcp.WithString("class",
				mcp.Required(),
				mcp.Description("ABAP class name containing the AMDP method (e.g., 'ZCL_MY_AMDP')"),
			),
			mcp.WithNumber("line",
				mcp.Required(),
				mcp.Description("1-based line number inside the AMDP method body"),
			),
		), s.handleAMDPADTSetBreakpoint)
	}

	if shouldRegister("AMDPADTAwait") {
		s.mcpServer.AddTool(mcp.NewTool("AMDPADTAwait",
			mcp.WithDescription("Wait for an ADT-native AMDP breakpoint stop or acknowledgement event over standard SAP ADT HTTP (no ZADT_VSP required)."),
			mcp.WithNumber("max_events",
				mcp.Description("Maximum number of debugger events to poll before returning (default: 12)"),
			),
		), s.handleAMDPADTAwait)
	}

	if shouldRegister("AMDPADTStop") {
		s.mcpServer.AddTool(mcp.NewTool("AMDPADTStop",
			mcp.WithDescription("Terminate the active ADT-native AMDP debug session over standard SAP ADT HTTP (no ZADT_VSP required)."),
		), s.handleAMDPADTStop)
	}
}

func (s *Server) handleAMDPADTStart(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	if err := s.adtClient.Safety().CheckOperation(adt.OpWorkflow, "AMDPADTStart"); err != nil {
		return newToolResultError(err.Error()), nil
	}
	res, _, err := s.wrapAMDP(ctx, request.GetArguments(), s.amdpADTStart)
	return res, err
}

func (s *Server) handleAMDPADTSetBreakpoint(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	if err := s.adtClient.Safety().CheckOperation(adt.OpUpdate, "AMDPADTSetBreakpoint"); err != nil {
		return newToolResultError(err.Error()), nil
	}
	res, _, err := s.wrapAMDP(ctx, request.GetArguments(), s.amdpADTBreakpoint)
	return res, err
}

func (s *Server) handleAMDPADTAwait(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	if err := s.adtClient.Safety().CheckOperation(adt.OpWorkflow, "AMDPADTAwait"); err != nil {
		return newToolResultError(err.Error()), nil
	}
	res, _, err := s.wrapAMDP(ctx, request.GetArguments(), s.amdpADTAwait)
	return res, err
}

func (s *Server) handleAMDPADTStop(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	if err := s.adtClient.Safety().CheckOperation(adt.OpWorkflow, "AMDPADTStop"); err != nil {
		return newToolResultError(err.Error()), nil
	}
	s.debugMu.Lock()
	sess := s.debugSess
	s.debugMu.Unlock()
	if sess == nil {
		return mcp.NewToolResultText("No AMDP debug session is open."), nil
	}
	res, err := s.amdpADTStop(ctx, sess.dbg, request.GetArguments())
	if !sess.dbg.Engaged() {
		s.closeDebugSession(ctx)
	}
	return res, err
}

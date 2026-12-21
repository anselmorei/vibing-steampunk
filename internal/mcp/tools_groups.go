// Package mcp provides the MCP server implementation for ABAP ADT tools.
// tools_groups.go defines tool group definitions for selective disablement.
package mcp

// toolGroups defines groups of tools that can be selectively disabled.
// Short codes: 5/U=UI5, T=Tests, H=HANA, D=Debug, C=CTS, G=Git, R=Reports, I=Install, N=i18N, X=Experimental
func toolGroups() map[string][]string {
	groups := map[string][]string{
		"5": { // UI5/BSP tools (also mapped as "U")
			"UI5ListApps", "UI5GetApp", "UI5GetFileContent",
			"UI5UploadFile", "UI5DeleteFile", "UI5CreateApp", "UI5DeleteApp",
		},
		"T": { // Test tools
			"RunUnitTests", "RunATCCheck", "GetCodeCoverage",
		},
		"H": { // HANA/AMDP debugger (ZADT_VSP + ADT-native in --mode zee)
			"AMDPDebuggerStart", "AMDPDebuggerResume", "AMDPDebuggerStop",
			"AMDPDebuggerStep", "AMDPGetVariables", "AMDPSetBreakpoint", "AMDPGetBreakpoints",
			"AMDPADTStart", "AMDPADTSetBreakpoint", "AMDPADTAwait", "AMDPADTStop",
		},
		"D": { // ABAP & ADT-native AMDP debugger tools
			"SetBreakpoint", "GetBreakpoints", "DeleteBreakpoint",
			"DebuggerListen", "DebuggerAttach", "DebuggerDetach",
			"DebuggerStep", "DebuggerGetStack", "DebuggerGetVariables",
			"AMDPADTStart", "AMDPADTSetBreakpoint", "AMDPADTAwait", "AMDPADTStop",
		},
		"C": { // CTS/Transport tools
			"ListTransports", "GetTransport",
			"CreateTransport", "ReleaseTransport", "DeleteTransport",
		},
		"G": { // Git/abapGit tools (via ZADT_VSP WebSocket)
			"GitTypes", "GitExport",
		},
		"GC": { // gCTS tools (git-enabled Change Transport System)
			"GctsListRepositories", "GctsGetRepository", "GctsCreateRepository",
			"GctsDeleteRepository", "GctsCloneRepository", "GctsPull",
			"GctsCommit", "GctsListBranches", "GctsSwitchBranch", "GctsGetHistory",
		},
		"R": { // Report execution tools (via ZADT_VSP WebSocket)
			"RunReport", "GetVariants", "GetTextElements", "SetTextElements",
		},
		"I": { // Install/Setup tools
			"InstallZADTVSP",
			"ListDependencies",
			"DeployZip",
		},
		"X": { // EXPERIMENTAL - Tools requiring special setup or with known limitations
			// ABAP Debugger - requires ZADT_VSP WebSocket handler
			"SetBreakpoint", "GetBreakpoints", "DeleteBreakpoint",
			"DebuggerListen", "DebuggerAttach", "DebuggerDetach",
			"DebuggerStep", "DebuggerGetStack", "DebuggerGetVariables",
			// AMDP/HANA Debugger - experimental, session management issues
			"AMDPDebuggerStart", "AMDPDebuggerResume", "AMDPDebuggerStop",
			"AMDPDebuggerStep", "AMDPGetVariables", "AMDPSetBreakpoint", "AMDPGetBreakpoints",
			// RunReport - requires ZADT_VSP, APC context limitations
			"RunReport",
		},
		"N": { // i18n/Translation tools
			"GetObjectTextsInLanguage", "GetDataElementLabels", "GetMessageClassTexts",
			"WriteMessageClassTexts",
			"GetTextPool", "CompareLanguages",
		},
	}
	// Map "U" to same tools as "5"
	groups["U"] = groups["5"]
	return groups
}

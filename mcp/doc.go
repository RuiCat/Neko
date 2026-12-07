// Package mcp is the MCP transport framework: it owns tool registration,
// capability groups and the response conventions, and nothing else.
//
// It deliberately does not import any Neko domain package. Whatever the tools
// are about (entities, scripts, memory, emotes) is invisible here — a tool
// arrives as a closure that registers itself into an SDK server. That keeps
// this package reusable for any domain, and keeps the domain free of transport
// concerns.
//
// Shape, mirroring net/http:
//
//	reg := mcp.NewRegistry()
//	reg.AddGroup(mcp.GroupEngine, myEngineTools)
//	reg.AddGroup(mcp.GroupScript, myScriptTools)
//	srv := reg.Bind(nil, mcp.GroupEngine, mcp.GroupScript)   // 只装这两组
//	srv.Run(ctx, &sdk.StdioTransport{})
//
// The framework never starts a listener: like http.ServeMux, choosing the
// transport is the caller's job.
package mcp

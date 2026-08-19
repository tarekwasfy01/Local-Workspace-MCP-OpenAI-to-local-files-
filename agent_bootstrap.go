package main

import _ "embed"

//go:embed AGENT-BUS-INSTRUCTIONS.txt
var embeddedAgentBusInstructions string

const agentBusResourceURI = "mcp://local-workspace/AGENT-BUS-INSTRUCTIONS.txt"

func agentBusInstructions() string { return embeddedAgentBusInstructions }

func agentBusResource() map[string]any {
	return map[string]any{
		"uri":         agentBusResourceURI,
		"name":        "AGENT-BUS-INSTRUCTIONS.txt",
		"title":       "Local Workspace MCP Turbo Agent Bus bootstrap",
		"description": "Bootstrap instructions for the main ChatGPT and worker chats: job creation, worker launch, claiming, result collection, and validation.",
		"mimeType":    "text/plain",
	}
}

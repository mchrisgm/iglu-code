package agentapi

// SocketPath is the agent's local socket for in-igloo clients: the Iglu
// editor extensions (spec §12.20). It is mode 0660, group dev.
const SocketPath = WindowsRun + `\agent.sock`

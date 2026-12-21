package agentapi

// CodeQualityDir is where the agent writes the firm's code-quality files
// (spec §12.21): the pre-commit config, ruff.toml and prettierrc.json.
// It is root-owned and readable by everyone, so the hook dispatcher reads
// the firm's rules and the igloo's user cannot change them.
const CodeQualityDir = "/etc/iglu/code-quality"

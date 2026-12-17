package bootstrap

import _ "embed"

// codexDeepSeekModels is the model catalog DeepSeek publishes for Codex
// (deepseek-flash and deepseek-v4-pro), extracted verbatim from the DeepSeek
// Codex setup script (version 1.7.0). The bootstrap installs it as
// ~/.codex/models.json so Codex knows the DeepSeek models' context window,
// reasoning levels and tool settings.
//
//go:embed codex_deepseek_models.json
var codexDeepSeekModels string

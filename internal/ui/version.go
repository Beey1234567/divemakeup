package ui

// AppVersion is the semantic release version displayed in About and diagnostics.
// Release builds can override it via -ldflags "-X github.com/web-casa/divemakeup/internal/ui.AppVersion=...".
var AppVersion = "0.5.1"

const (
	// OfficialWebsiteURL is the canonical Dive Makeup product website.
	OfficialWebsiteURL = "https://dive.makeup"
	// GitHubRepoURL is the public Apache-2.0 source repository.
	GitHubRepoURL = "https://github.com/web-casa/divemakeup"
)

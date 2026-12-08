// Package providers provides explicit registration of all credential and agent providers.
//
// Import this package to ensure all providers are registered with the registry.
// Each provider's init() function handles its own registration.
package providers

import (
	// Import all providers to trigger their init() registration.
	_ "go.majorcontext.com/moat/internal/providers/aws"       // registers AWS provider
	_ "go.majorcontext.com/moat/internal/providers/claude"    // registers Claude/Anthropic provider
	_ "go.majorcontext.com/moat/internal/providers/codex"     // registers Codex/OpenAI provider
	_ "go.majorcontext.com/moat/internal/providers/copilot"   // registers GitHub Copilot CLI provider
	_ "go.majorcontext.com/moat/internal/providers/gemini"    // registers Gemini/Google provider
	_ "go.majorcontext.com/moat/internal/providers/github"    // registers GitHub provider
	_ "go.majorcontext.com/moat/internal/providers/graphite"  // registers Graphite provider
	_ "go.majorcontext.com/moat/internal/providers/lunaroute" // registers LunaRoute provider
	_ "go.majorcontext.com/moat/internal/providers/meta"      // registers Meta provider
	_ "go.majorcontext.com/moat/internal/providers/npm"       // registers npm provider
	_ "go.majorcontext.com/moat/internal/providers/oauth"     // registers OAuth provider
	_ "go.majorcontext.com/moat/internal/providers/openai"    // registers OpenAI API-key provider
	_ "go.majorcontext.com/moat/internal/providers/pi"        // registers Pi provider
	_ "go.majorcontext.com/moat/internal/providers/supabase"  // registers Supabase provider

	"go.majorcontext.com/moat/internal/providers/configprovider"
)

// RegisterAll registers all credential providers.
// Go providers self-register via init() when this package is imported.
// Config-driven providers are loaded after, so Go providers take precedence.
func RegisterAll() {
	// Go providers already registered via init() on import.
	// Config-driven providers loaded after, so Go providers take precedence.
	configprovider.RegisterAll()
}

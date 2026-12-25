package agent

import (
	"github.com/Autumn-27/artex/internal/webfetch"
	"github.com/Autumn-27/norma/agentcore"
	actool "github.com/Autumn-27/norma/tool"
)

// WebFetchTargetGuard, when set, vets every WebFetch destination before the
// request is sent and on each redirect hop. The server installs it once at
// construction, before any session starts, so it is only read afterwards.
// Without it WebFetch connects directly and the operator's egress policy — which
// the recording proxy enforces — does not apply.
var WebFetchTargetGuard webfetch.TargetGuard

// newAgentSession installs ARTEX's resource-guarded Bash tool and configurable
// WebFetch before the SDK builds the registry, so every agent role gets the
// same memory/timeout guards and proxy/TLS settings.
func newAgentSession(opts agentcore.Options) *agentcore.Session {
	if opts.Tools == nil {
		opts.Tools = guardedDefaultTools()
	} else if opts.EnableWebFetch {
		opts.Tools = append([]actool.CoreTool{}, opts.Tools...)
	}
	if opts.EnableWebFetch {
		opts.EnableWebFetch = false
		opts.Tools = append(opts.Tools, webfetch.NewGuarded(actool.WebFetchConfig{
			Proxy:       opts.WebFetchProxy,
			CACert:      opts.WebFetchCACert,
			InsecureTLS: opts.WebFetchInsecureTLS,
		}, WebFetchTargetGuard))
	}
	return agentcore.NewSession(opts)
}

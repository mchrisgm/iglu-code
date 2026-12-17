package registry

// definitions is the registry. Each setting is added by the feature that reads
// it, with its key in the spec's matching category (spec §5.7).
var definitions = []Definition{
	{
		Key:         "system.auto_migrate",
		Label:       "Apply database migrations on startup",
		Help:        "When on, Iglu brings its database schema up to date each time it starts. Turn it off to apply migrations yourself; Iglu then refuses to start while the schema is behind.",
		Type:        TypeBool,
		Default:     true,
		Category:    "system",
		Subcategory: "Database",
		Scopes:      []Scope{ScopeGlobal},
		Control:     ControlHard,
		Restart:     RestartServer,
		Since:       "0.1.0",
	},
	{
		Key:         "system.trusted_proxy_cidrs",
		Label:       "Trusted reverse proxies",
		Help:        "Networks of the reverse proxies in front of Iglu. Only from these does Iglu believe the X-Forwarded-For header when it works out a client's address, which feeds rate limits, audit and login checks. Leave empty when clients connect directly.",
		Type:        TypeList,
		Elem:        TypeCIDR,
		Default:     []string{},
		Category:    "system",
		Subcategory: "Reverse proxy",
		Scopes:      []Scope{ScopeGlobal},
		Control:     ControlHard,
		Restart:     RestartNone,
		FourEyes:    &yes, // a wrong value lets clients forge their address
		Since:       "0.1.0",
	},
	{
		Key:         "identity.login_providers",
		Label:       "Sign-in providers",
		Help:        "Which providers people may sign in with. A provider is offered only if it is listed here and has been configured.",
		Type:        TypeList,
		Elem:        TypeEnum,
		Allowed:     []string{"microsoft", "github"},
		Default:     []string{"microsoft", "github"},
		Category:    "identity_sessions",
		Subcategory: "Login providers",
		Scopes:      []Scope{ScopeGlobal},
		Control:     ControlHard,
		Restart:     RestartNone,
		Since:       "0.1.0",
		EnvSeed:     "LOGIN_PROVIDERS",
	},
	{
		Key:         "identity.session_lifetime",
		Label:       "Session lifetime",
		Help:        "How long after signing in a session ends, however active it is. The person then signs in again.",
		Type:        TypeDuration,
		Default:     "8h",
		Min:         seconds(5 * 60),
		Max:         seconds(7 * 24 * 3600),
		Category:    "identity_sessions",
		Subcategory: "Sessions",
		Scopes:      []Scope{ScopeGlobal},
		Control:     ControlHard,
		Restart:     RestartNone,
		Since:       "0.1.0",
	},
	{
		Key:         "identity.session_idle_timeout",
		Label:       "Session idle timeout",
		Help:        "How long a session may go unused before it ends. Applies to sessions that already exist as soon as it is changed.",
		Type:        TypeDuration,
		Default:     "30m",
		Min:         seconds(60),
		Max:         seconds(24 * 3600),
		Category:    "identity_sessions",
		Subcategory: "Sessions",
		Scopes:      []Scope{ScopeGlobal},
		Control:     ControlHard,
		Restart:     RestartNone,
		Since:       "0.1.0",
	},
}

var yes = true

func seconds(n float64) *float64 { return &n }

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
}

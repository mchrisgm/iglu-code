package audit

import (
	"context"
	"maps"
)

type sourceKey struct{}

// WithSource tags every event recorded under ctx with where the action came
// from, such as "editor" for an editor's deep link (spec §12.20).
func WithSource(ctx context.Context, source string) context.Context {
	return context.WithValue(ctx, sourceKey{}, source)
}

// SourceOf is the source WithSource put in ctx, if any.
func SourceOf(ctx context.Context) string {
	source, _ := ctx.Value(sourceKey{}).(string)
	return source
}

// tagged adds ctx's source to e's details, if it has one.
func tagged(ctx context.Context, e Event) Event {
	source := SourceOf(ctx)
	if _, has := e.Details["source"]; source == "" || has {
		return e // an event's own source, such as an enrolling agent's address, stays
	}
	details := maps.Clone(e.Details)
	if details == nil {
		details = map[string]any{}
	}
	details["source"] = source
	e.Details = details
	return e
}

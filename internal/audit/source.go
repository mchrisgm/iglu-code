package audit

import (
	"context"
	"maps"
)

type (
	sourceKey struct{}
	clientKey struct{}
)

// WithSource tags every event recorded under ctx with where the action came
// from, such as "editor" for an editor's deep link (spec §12.20).
func WithSource(ctx context.Context, source string) context.Context {
	return context.WithValue(ctx, sourceKey{}, source)
}

// WithClient tags every event recorded under ctx with the program that acts
// for the person, such as "mcp" for an AI assistant's tool call (spec §26.4).
func WithClient(ctx context.Context, client string) context.Context {
	return context.WithValue(ctx, clientKey{}, client)
}

// SourceOf is the source WithSource put in ctx, if any.
func SourceOf(ctx context.Context) string {
	source, _ := ctx.Value(sourceKey{}).(string)
	return source
}

// tagged adds ctx's source and client to e's details, if it has them. An
// event's own, such as an enrolling agent's address, stay.
func tagged(ctx context.Context, e Event) Event {
	client, _ := ctx.Value(clientKey{}).(string)
	tags := map[string]string{"source": SourceOf(ctx), "client": client}
	details := maps.Clone(e.Details)
	for key, tag := range tags {
		if _, has := details[key]; tag == "" || has {
			continue
		}
		if details == nil {
			details = map[string]any{}
		}
		details[key] = tag
	}
	e.Details = details
	return e
}

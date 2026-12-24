package scim

import (
	"context"
	"net/http"
	"slices"
)

// fixed answers with something that never changes.
func (s *Service) fixed(body func(s *Service) any) handler {
	return func(context.Context, *request) (reply, error) {
		return reply{status: http.StatusOK, body: body(s)}, nil
	}
}

// serviceProviderConfig says what Iglu can do (RFC 7643 §5).
func serviceProviderConfig(s *Service) any {
	no := map[string]any{"supported": false}
	return map[string]any{
		"schemas":        []string{"urn:ietf:params:scim:schemas:core:2.0:ServiceProviderConfig"},
		"patch":          map[string]any{"supported": true},
		"bulk":           map[string]any{"supported": false, "maxOperations": 0, "maxPayloadSize": 0},
		"filter":         map[string]any{"supported": true, "maxResults": pageMax},
		"changePassword": no, "sort": no, "etag": no,
		"authenticationSchemes": []any{map[string]any{"type": "oauthbearertoken", "name": "Bearer token",
			"description": "A token an Iglu admin makes under Settings, Identity & sessions.", "primary": true}},
		"meta": map[string]any{"resourceType": "ServiceProviderConfig", "location": s.Base + Prefix + "/ServiceProviderConfig"},
	}
}

func resourceTypes(*Service) any {
	kind := func(name, path, schema string, extensions ...any) any {
		out := map[string]any{"schemas": []string{"urn:ietf:params:scim:schemas:core:2.0:ResourceType"}, "id": name, "name": name, "endpoint": "/" + path, "schema": schema,
			"meta": map[string]any{"resourceType": "ResourceType"}}
		if len(extensions) > 0 {
			out["schemaExtensions"] = extensions
		}
		return out
	}
	return listed(2, 0, []any{
		kind("User", "Users", userSchema, map[string]any{"schema": enterpriseSchema, "required": false}),
		kind("Group", "Groups", groupSchema),
	}).body
}

// schemas describes the attributes Iglu keeps (RFC 7643 §7); it drops all others.
func schemas(*Service) any {
	attr := func(name, kind string, more ...any) map[string]any {
		out := map[string]any{"name": name, "type": kind, "multiValued": false, "required": false, "caseExact": false, "mutability": "readWrite", "returned": "default", "uniqueness": "none"}
		for pair := range slices.Chunk(more, 2) {
			out[pair[0].(string)] = pair[1]
		}
		return out
	}
	schema := func(id, name, description string, attributes ...any) any {
		return map[string]any{"schemas": []string{"urn:ietf:params:scim:schemas:core:2.0:Schema"}, "id": id, "name": name, "description": description, "attributes": attributes,
			"meta": map[string]any{"resourceType": "Schema"}}
	}
	return listed(3, 0, []any{
		schema(userSchema, "User", "A person",
			attr("userName", "string", "required", true, "uniqueness", "server"),
			attr("externalId", "string", "caseExact", true),
			attr("displayName", "string"),
			attr("name", "complex", "subAttributes", []any{attr("givenName", "string"), attr("familyName", "string")}),
			attr("emails", "complex", "multiValued", true, "subAttributes", []any{attr("value", "string"), attr("type", "string"), attr("primary", "boolean")}),
			attr("title", "string"), attr("userType", "string"), attr("active", "boolean"),
			attr("groups", "complex", "multiValued", true, "mutability", "readOnly", "subAttributes", []any{attr("value", "string", "mutability", "readOnly"), attr("display", "string", "mutability", "readOnly")})),
		schema(enterpriseSchema, "EnterpriseUser", "A person's place in the firm",
			attr("department", "string"), attr("costCenter", "string"),
			attr("manager", "complex", "subAttributes", []any{attr("value", "string")})),
		schema(groupSchema, "Group", "A group of people",
			attr("displayName", "string", "required", true), attr("externalId", "string", "caseExact", true),
			attr("members", "complex", "multiValued", true, "subAttributes", []any{attr("value", "string", "mutability", "immutable"), attr("display", "string", "mutability", "readOnly")})),
	}).body
}

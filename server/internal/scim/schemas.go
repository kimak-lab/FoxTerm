package scim

import (
	"net/http"
	"strings"

	"foxterm/server/internal/orgs"
)

func (s *server) config(r request) (answer, error) {
	no := object{"supported": false}
	m := meta("ServiceProviderConfig", s.address(r.by, "ServiceProviderConfig"))
	return answer{status: http.StatusOK, body: object{
		"schemas":        []string{"urn:ietf:params:scim:schemas:core:2.0:ServiceProviderConfig"},
		"patch":          object{"supported": true},
		"bulk":           object{"supported": false, "maxOperations": 0, "maxPayloadSize": 0},
		"filter":         object{"supported": true, "maxResults": orgs.MaxDirectoryPage},
		"changePassword": no, "sort": no, "etag": no,
		"authenticationSchemes": []object{{"type": "oauthbearertoken", "name": "Token", "description": "The token that an Owner of the organization makes in FoxTerm", "primary": true}},
		"meta":                  m,
	}}, nil
}

func (s *server) allTypes(r request) (out []object) {
	for _, t := range []struct{ name, path, schema string }{{"User", "Users", userSchema}, {"Group", "Groups", groupSchema}} {
		out = append(out, object{"schemas": []string{"urn:ietf:params:scim:schemas:core:2.0:ResourceType"}, "id": t.name, "name": t.name, "endpoint": "/" + t.path,
			"description": t.name, "schema": t.schema, "meta": meta("ResourceType", s.address(r.by, "ResourceTypes", t.name))})
	}
	return out
}

func (s *server) allSchemas(r request) []object {
	attribute := func(name, kind string, more ...object) object {
		o := object{"name": name, "type": kind, "multiValued": false, "description": name, "required": false, "mutability": "readWrite", "returned": "default"}
		if kind == "string" {
			o["caseExact"], o["uniqueness"] = false, "none"
		}
		for _, m := range more {
			for k, v := range m {
				o[k] = v
			}
		}
		return o
	}
	many := func(parts ...object) object { return object{"multiValued": true, "subAttributes": parts} }
	schema := func(id, name string, attributes ...object) object {
		return object{"schemas": []string{"urn:ietf:params:scim:schemas:core:2.0:Schema"}, "id": id, "name": name, "description": name, "attributes": attributes,
			"meta": meta("Schema", s.address(r.by, "Schemas", id))}
	}
	// externalId, id, and meta belong to every resource, and to no schema.
	return []object{
		schema(userSchema, "User",
			attribute("userName", "string", object{"required": true, "uniqueness": "server"}),
			attribute("name", "complex", object{"subAttributes": []object{attribute("givenName", "string"), attribute("familyName", "string")}}),
			attribute("displayName", "string"),
			attribute("active", "boolean"),
			attribute("emails", "complex", many(attribute("value", "string"), attribute("type", "string", object{"canonicalValues": []string{"work"}}), attribute("primary", "boolean")))),
		schema(groupSchema, "Group",
			attribute("displayName", "string", object{"required": true, "uniqueness": "server"}),
			attribute("members", "complex", many(attribute("value", "string", object{"mutability": "immutable", "caseExact": true}), attribute("display", "string", object{"mutability": "readOnly"})))),
	}
}

func (s *server) types(r request) (answer, error) {
	l := s.allTypes(r)
	return list(len(l), 1, l), nil
}

func (s *server) schemas(r request) (answer, error) {
	l := s.allSchemas(r)
	return list(len(l), 1, l), nil
}

func (s *server) oneType(r request) (answer, error)   { return one(r, s.allTypes(r)) }
func (s *server) oneSchema(r request) (answer, error) { return one(r, s.allSchemas(r)) }

func one(r request, l []object) (answer, error) {
	for _, o := range l {
		if strings.EqualFold(o["id"].(string), r.PathValue("id")) {
			return answer{status: http.StatusOK, body: o}, nil
		}
	}
	return answer{}, errNotFound
}
